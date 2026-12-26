package store

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/chussenot/a2p/internal/capacity"
)

const (
	readerPrefix      = "rdr-"
	readerTokenPrefix = "a2pr_" // not an agent's: a token in a wrong place is recognised
)

// Reader is who may read the catalog, and nothing else (ADR-0017): neither an agent nor an
// administrator. Its ID and its Name never change; it is Active or Revoked, which is final.
type Reader struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
	CreatedBy   string    `json:"created_by"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// ReaderCredential is what is known of a reader's token, which is not the token nor its digest.
// Nothing says when it was used: the authentication of a reader writes nothing.
type ReaderCredential struct {
	ID        string     `json:"id"`
	CreatedAt time.Time  `json:"created_at"`
	CreatedBy string     `json:"created_by"`
	ExpiresAt *time.Time `json:"expires_at"`
	RevokedAt *time.Time `json:"revoked_at"`
}

// ReaderRecord is all that is kept of a reader.
type ReaderRecord struct {
	Reader
	Credentials []ReaderCredential `json:"credentials"`
	Events      []Event            `json:"events"`
}

const (
	readerColumns           = `r.id, r.name, r.description, r.status, r.created_at, r.created_by, r.updated_at`
	readerCredentialColumns = `c.id, c.created_at, c.created_by, c.expires_at, c.revoked_at`
	// As in the index event_reader.
	readerEvents = `type IN ('reader.created', 'reader.credential_created', 'reader.revoked') AND data->>'reader_id' = $1`
)

// AsReader runs read for the reader that has this token, as it is now, or returns
// ErrUnauthenticated. The reader is looked up, and read runs, in one transaction that PostgreSQL
// holds read-only: whatever read asks for, a statement that writes fails there with the SQLSTATE
// 25006. A token is looked up among the credentials of readers and nowhere else.
func AsReader(ctx context.Context, pool *pgxpool.Pool, token string, read func(*Reader, pgx.Tx) error) error {
	digest := sha256.Sum256([]byte(token))
	return snapshot(ctx, pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT `+readerColumns+`, c.digest FROM reader_credential c JOIN reader r ON r.id = c.reader_id
			 WHERE c.digest = $1 AND r.status = 'active' AND `+credentialValid, digest[:])
		if err != nil {
			return err
		}
		found, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[struct {
			Reader
			Digest []byte
		}])
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnauthenticated
		}
		if err != nil {
			return err
		}
		if subtle.ConstantTimeCompare(found.Digest, digest[:]) != 1 {
			return ErrUnauthenticated
		}
		return read(&found.Reader, tx)
	})
}

// Readers returns every reader, revoked ones too, by name.
func Readers(ctx context.Context, pool *pgxpool.Pool) ([]Reader, error) {
	return collect[Reader](ctx, pool, "SELECT "+readerColumns+" FROM reader r ORDER BY r.name")
}

// InspectReader returns all that is kept of a reader, given by its id or its name.
func InspectReader(ctx context.Context, pool *pgxpool.Pool, reader string) (*ReaderRecord, error) {
	var r ReaderRecord
	// One snapshot, so that the parts agree.
	err := snapshot(ctx, pool, func(tx pgx.Tx) error {
		found, err := collect[Reader](ctx, tx, "SELECT "+readerColumns+" FROM reader r WHERE r.id = $1 OR r.name = $1", reader)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return fmt.Errorf("there is no reader %q", reader)
		}
		r.Reader = found[0]
		r.Credentials, err = collect[ReaderCredential](ctx, tx, "SELECT "+readerCredentialColumns+" FROM reader_credential c WHERE c.reader_id = $1 ORDER BY c.created_at, c.id", r.ID)
		if err != nil {
			return err
		}
		r.Events, err = collect[Event](ctx, tx, "SELECT "+eventColumns+" FROM event WHERE "+readerEvents+" ORDER BY id", r.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// readerAct is the data of an event of the administration of a reader: an event has no column
// for a reader, and none of these has an agent.
type readerAct struct {
	ReaderID     string            `json:"reader_id"`
	CredentialID string            `json:"credential_id,omitempty"` // the one that was made
	Name         string            `json:"name,omitempty"`
	Description  string            `json:"description,omitempty"`
	Ended        []endedCredential `json:"ended,omitempty"`
}

// endedCredential is a credential that an act ended, and when it stops working.
type endedCredential struct {
	CredentialID string    `json:"credential_id"`
	At           time.Time `json:"at"`
}

// CreateReader records an active reader with the name and the description of r. It returns the
// reader and its token, which nothing can show again.
func CreateReader(ctx context.Context, pool *pgxpool.Pool, r Reader) (*Reader, string, error) {
	if !capacity.ValidAgent(r.Name) {
		return nil, "", errors.New("the name must have 1 to 39 lower-case letters, digits and hyphens, and start with a letter")
	}
	if strings.HasPrefix(r.Name, readerPrefix) || strings.HasPrefix(r.Name, agentPrefix) {
		return nil, "", fmt.Errorf("the name must begin with neither %s nor %s, as an id does", readerPrefix, agentPrefix)
	}
	if !isText(r.Description) {
		return nil, "", errors.New("the description must have at most 200 characters, on one line")
	}
	token, digest := newToken(readerTokenPrefix)
	r.ID, r.Status = newID(readerPrefix), Active
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `INSERT INTO reader (id, name, description, status) VALUES ($1, $2, $3, $4) RETURNING created_at, created_by, updated_at`,
			r.ID, r.Name, r.Description, r.Status).Scan(&r.CreatedAt, &r.CreatedBy, &r.UpdatedAt)
		if violates(err, "reader_name_key") {
			return fmt.Errorf("the name %s belongs to another reader", r.Name)
		}
		if err != nil {
			return err
		}
		credential, err := insertReaderCredential(ctx, tx, r.ID, digest)
		if err != nil {
			return err
		}
		return readerAdministered(ctx, tx, ReaderCreated, "", Active, readerAct{ReaderID: r.ID, CredentialID: credential, Name: r.Name, Description: r.Description})
	})
	if err != nil {
		return nil, "", err
	}
	return &r, token, nil
}

// RotateReaderToken gives a reader a new token, which nothing can show again. The former ones
// end after the overlap, at once when it is 0. A revoked reader gets none.
func RotateReaderToken(ctx context.Context, pool *pgxpool.Pool, reader string, overlap time.Duration) (string, error) {
	if overlap < 0 || overlap > MaxOverlap {
		return "", fmt.Errorf("the overlap must be from 0 to %v", MaxOverlap)
	}
	token, digest := newToken(readerTokenPrefix)
	err := changeReader(ctx, pool, reader, func(tx pgx.Tx, r *Reader) error {
		// Before the new one, which is valid too.
		ended, err := endReaderCredentials(ctx, tx, r.ID, overlap)
		if err != nil {
			return err
		}
		credential, err := insertReaderCredential(ctx, tx, r.ID, digest)
		if err != nil {
			return err
		}
		return readerAdministered(ctx, tx, ReaderCredentialCreated, "", "", readerAct{ReaderID: r.ID, CredentialID: credential, Ended: ended})
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

// RevokeReader ends a reader and its credentials at once, for ever.
func RevokeReader(ctx context.Context, pool *pgxpool.Pool, reader string) error {
	return changeReader(ctx, pool, reader, func(tx pgx.Tx, r *Reader) error {
		if _, err := tx.Exec(ctx, "UPDATE reader SET status = $2, updated_at = now() WHERE id = $1", r.ID, Revoked); err != nil {
			return err
		}
		ended, err := endReaderCredentials(ctx, tx, r.ID, 0)
		if err != nil {
			return err
		}
		return readerAdministered(ctx, tx, ReaderRevoked, Active, Revoked, readerAct{ReaderID: r.ID, Ended: ended})
	})
}

// changeReader makes a change to a reader that is not revoked, given by its id or its name, in
// one transaction. Other changes to it wait, so that each sees the result of the one before.
func changeReader(ctx context.Context, pool *pgxpool.Pool, reader string, f func(pgx.Tx, *Reader) error) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		found, err := collect[Reader](ctx, tx, "SELECT "+readerColumns+" FROM reader r WHERE r.id = $1 OR r.name = $1 FOR NO KEY UPDATE", reader)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return fmt.Errorf("there is no reader %q", reader)
		}
		if found[0].Status == Revoked {
			return fmt.Errorf("reader %s is revoked, which is final", found[0].Name)
		}
		return f(tx, &found[0])
	})
}

func insertReaderCredential(ctx context.Context, tx pgx.Tx, readerID string, digest [sha256.Size]byte) (id string, err error) {
	id = newID(credentialPrefix)
	_, err = tx.Exec(ctx, "INSERT INTO reader_credential (id, reader_id, digest) VALUES ($1, $2, $3)", id, readerID, digest[:])
	return id, err
}

// endReaderCredentials ends the valid credentials of a reader after the overlap, or at their own
// end if that is sooner, and returns them with the time at which each stops working.
func endReaderCredentials(ctx context.Context, tx pgx.Tx, readerID string, overlap time.Duration) ([]endedCredential, error) {
	set := "revoked_at = now() + $2"
	if overlap > 0 {
		set = "expires_at = least(expires_at, now() + $2)"
	}
	return collect[endedCredential](ctx, tx, `
		WITH ended AS (UPDATE reader_credential c SET `+set+` WHERE c.reader_id = $1 AND `+credentialValid+`
		               RETURNING c.id, c.created_at, coalesce(c.revoked_at, c.expires_at) AS at)
		SELECT id AS credential_id, at FROM ended ORDER BY created_at, id`, readerID, overlap)
}

// readerAdministered records an act of the administrator who is connected on a reader, in its
// transaction. A state that did not change is empty.
func readerAdministered(ctx context.Context, tx pgx.Tx, eventType, from, to string, data readerAct) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO event (type, category, actor_type, actor_id, source, previous_state, new_state, data)
		VALUES ($1, 'administration', 'administrator', session_user, 'a2p', NULLIF($2, ''), NULLIF($3, ''), $4)`,
		eventType, from, to, data)
	return err
}
