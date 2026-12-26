package store_test

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/store"
	"github.com/chussenot/a2p/internal/store/storetest"
)

func createReader(t *testing.T, admin *pgxpool.Pool, name string) (*store.Reader, string) {
	t.Helper()
	r, token, err := store.CreateReader(t.Context(), admin, store.Reader{Name: name, Description: "shows the Capacities"})
	if err != nil {
		t.Fatal(err)
	}
	return r, token
}

func inspectReader(t *testing.T, admin *pgxpool.Pool, reader string) *store.ReaderRecord {
	t.Helper()
	r, err := store.InspectReader(t.Context(), admin, reader)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func rotateReader(t *testing.T, admin *pgxpool.Pool, reader string, overlap time.Duration) string {
	t.Helper()
	token, err := store.RotateReaderToken(t.Context(), admin, reader, overlap)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// reads authenticates with the server's role, and returns nil when the token is refused.
func reads(t *testing.T, server *pgxpool.Pool, token string) *store.Reader {
	t.Helper()
	var found *store.Reader
	err := store.AsReader(t.Context(), server, token, func(r *store.Reader, _ pgx.Tx) error {
		found = r
		return nil
	})
	if err != nil && !errors.Is(err, store.ErrUnauthenticated) {
		t.Fatal(err)
	}
	return found
}

// readerAct is the data of an event of the administration of a reader.
type readerAct struct {
	ReaderID     string `json:"reader_id"`
	CredentialID string `json:"credential_id"`
	Name         string `json:"name"`
	Ended        []struct {
		CredentialID string    `json:"credential_id"`
		At           time.Time `json:"at"`
	} `json:"ended"`
}

// actOf checks what every event of a reader has, and returns its data.
func actOf(t *testing.T, db *storetest.Database, readerID string, e store.Event) (data readerAct) {
	t.Helper()
	if e.Category != "administration" || e.ActorType != "administrator" || e.ActorID != db.AdminName || e.RecordedBy != db.AdminName ||
		e.Source != "a2p" || e.AgentID != nil || e.CapacityUID != nil || e.RequestID != nil {
		t.Errorf("event = %+v", e)
	}
	if err := json.Unmarshal(e.Data, &data); err != nil || data.ReaderID != readerID {
		t.Errorf("data = %s, %v", e.Data, err)
	}
	return data
}

func TestReaderCreated(t *testing.T) {
	db, admin, server := registry(t)
	_, agentToken := create(t, admin, "alice")
	r, token := createReader(t, admin, "backstage")
	if !strings.HasPrefix(r.ID, "rdr-") || len(r.ID) != 36 {
		t.Errorf("id = %q", r.ID)
	}
	if secret, err := hex.DecodeString(strings.TrimPrefix(token, "a2pr_")); err != nil || len(secret) != 32 {
		t.Errorf("the token is not a2pr_ and 256 bits: %v", err)
	}
	record := inspectReader(t, admin, "backstage")
	if record.ID != r.ID || record.Name != "backstage" || record.Status != store.Active || record.Description != "shows the Capacities" ||
		record.CreatedBy != db.AdminName || time.Since(record.CreatedAt) > time.Minute || len(record.Credentials) != 1 {
		t.Errorf("record = %+v", record)
	}
	if byID := inspectReader(t, admin, r.ID); byID.Name != "backstage" {
		t.Errorf("by its id: %+v", byID)
	}
	if got := types(record.Events); !slices.Equal(got, []string{store.ReaderCreated}) {
		t.Errorf("events = %v", got)
	}
	e := record.Events[0]
	if data := actOf(t, db, r.ID, e); data.CredentialID != record.Credentials[0].ID || data.Name != "backstage" || len(data.Ended) != 0 ||
		e.NewState == nil || *e.NewState != store.Active {
		t.Errorf("event = %+v, %s", e, e.Data)
	}

	if got := reads(t, server, token); got == nil || got.ID != r.ID || got.Name != "backstage" {
		t.Errorf("authenticated = %+v", got)
	}
	for _, other := range []string{"", "a2pr_", token[:len(token)-1], token + "0", record.Credentials[0].ID, digest(token), agentToken} {
		if reads(t, server, other) != nil {
			t.Errorf("%q was accepted as a reader's", other)
		}
	}
	// No query for agents returns a reader.
	if accepted(t, server, token) != nil {
		t.Error("a reader's token was accepted as an agent's")
	}
	if agents, err := store.Agents(t.Context(), admin); err != nil || len(agents) != 1 {
		t.Errorf("agents = %+v, %v", agents, err)
	}
	if _, err := store.InspectAgent(t.Context(), admin, "backstage"); err == nil {
		t.Error("a reader was inspected as an agent")
	}
	if readers, err := store.Readers(t.Context(), admin); err != nil || len(readers) != 1 || readers[0].ID != r.ID {
		t.Errorf("readers = %+v, %v", readers, err)
	}
}

func TestReaderRefused(t *testing.T) {
	_, admin, _ := registry(t)
	createReader(t, admin, "backstage")
	gone, _ := createReader(t, admin, "gone")
	if err := store.RevokeReader(t.Context(), admin, gone.ID); err != nil {
		t.Fatal(err)
	}
	before := everything(t, admin)
	for want, r := range map[string]store.Reader{
		"the name backstage belongs":               {Name: "backstage"},
		"the name gone belongs":                    {Name: "gone"},
		"must begin with neither rdr- nor agt-":    {Name: "rdr-1"},
		"begin with neither rdr- nor agt-":         {Name: "agt-1"},
		"lower-case":                               {Name: "Backstage"},
		"1 to 39 lower-case":                       {Name: ""},
		"1 to 39":                                  {Name: strings.Repeat("a", 40)},
		"the description must have at most 200 ch": {Name: "other", Description: strings.Repeat("a", 201)},
		"on one line":                              {Name: "other", Description: "a\nb"},
	} {
		if _, _, err := store.CreateReader(t.Context(), admin, r); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: error = %v, want %q", r, err, want)
		}
	}
	if _, err := store.InspectReader(t.Context(), admin, "nobody"); err == nil || !strings.Contains(err.Error(), `there is no reader "nobody"`) {
		t.Errorf("error = %v", err)
	}
	if after := everything(t, admin); after != before {
		t.Errorf("something was recorded:\n%s\nbefore:\n%s", after, before)
	}
	// A name with the rules of an agent's name can be that of an agent too: the tables are apart.
	create(t, admin, "backstage")
	if !capacity.ValidAgent("backstage") {
		t.Error("the name of a reader is not one an agent can have")
	}
}

func TestReaderTokenRotated(t *testing.T) {
	db, admin, server := registry(t)
	r, first := createReader(t, admin, "backstage")
	second := rotateReader(t, admin, "backstage", 0)
	if reads(t, server, first) != nil || reads(t, server, second) == nil {
		t.Error("without an overlap, the new token alone must work")
	}
	third := rotateReader(t, admin, r.ID, time.Hour)
	if reads(t, server, second) == nil || reads(t, server, third) == nil {
		t.Error("with an overlap, both tokens must work")
	}
	record := inspectReader(t, admin, "backstage")
	if record.ID != r.ID || len(record.Credentials) != 3 {
		t.Fatalf("record = %+v", record)
	}
	c := record.Credentials
	if c[0].RevokedAt == nil || c[1].RevokedAt != nil || c[1].ExpiresAt == nil || c[2].ExpiresAt != nil || c[2].RevokedAt != nil {
		t.Errorf("credentials = %+v", c)
	}
	if left := time.Until(*c[1].ExpiresAt); left < 59*time.Minute || left > time.Hour {
		t.Errorf("the former token ends in %v", left)
	}
	if got, want := types(record.Events), []string{store.ReaderCreated, store.ReaderCredentialCreated, store.ReaderCredentialCreated}; !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	// Each rotation names the new credential, and the one that ends with its time.
	atOnce, later := actOf(t, db, r.ID, record.Events[1]), actOf(t, db, r.ID, record.Events[2])
	if atOnce.CredentialID != c[1].ID || len(atOnce.Ended) != 1 || atOnce.Ended[0].CredentialID != c[0].ID || !atOnce.Ended[0].At.Equal(*c[0].RevokedAt) {
		t.Errorf("at once: %s", record.Events[1].Data)
	}
	if later.CredentialID != c[2].ID || len(later.Ended) != 1 || later.Ended[0].CredentialID != c[1].ID || !later.Ended[0].At.Equal(*c[1].ExpiresAt) {
		t.Errorf("with an overlap: %s", record.Events[2].Data)
	}

	// A later rotation does not give time back, and names the end that stays.
	fourth := rotateReader(t, admin, "backstage", 2*time.Hour)
	after := inspectReader(t, admin, "backstage")
	if !after.Credentials[1].ExpiresAt.Equal(*c[1].ExpiresAt) {
		t.Errorf("the end moved to %v", after.Credentials[1].ExpiresAt)
	}
	if data := actOf(t, db, r.ID, after.Events[3]); len(data.Ended) != 2 || !data.Ended[0].At.Equal(*c[1].ExpiresAt) || data.Ended[1].CredentialID != c[2].ID {
		t.Errorf("the third rotation: %s", after.Events[3].Data)
	}
	storetest.Exec(t, db.URL, "UPDATE reader_credential SET expires_at = now() WHERE id = '"+c[1].ID+"'")
	if reads(t, server, second) != nil || reads(t, server, third) == nil || reads(t, server, fourth) == nil {
		t.Error("only the token whose overlap is over must be refused")
	}
	for _, overlap := range []time.Duration{-time.Second, store.MaxOverlap + time.Second} {
		if _, err := store.RotateReaderToken(t.Context(), admin, "backstage", overlap); err == nil || !strings.Contains(err.Error(), "the overlap must be") {
			t.Errorf("an overlap of %v: %v", overlap, err)
		}
	}
	if _, err := store.RotateReaderToken(t.Context(), admin, "backstage", store.MaxOverlap); err != nil {
		t.Errorf("an overlap of 7 days: %v", err)
	}

	// Nothing that is kept has a token or its digest, but the digest in the credential.
	rows := everything(t, admin)
	for _, token := range []string{first, second, third, fourth} {
		if strings.Contains(rows, strings.TrimPrefix(token, "a2pr_")) {
			t.Error("a token is kept")
		}
		if n := strings.Count(rows, digest(token)); n != 1 {
			t.Errorf("the digest of a token is kept %d times, want once, in its credential", n)
		}
	}
}

func TestReaderRevoked(t *testing.T) {
	db, admin, server := registry(t)
	r, first := createReader(t, admin, "backstage")
	second := rotateReader(t, admin, "backstage", time.Hour)
	other, kept := createReader(t, admin, "other")
	if err := store.RevokeReader(t.Context(), admin, "backstage"); err != nil {
		t.Fatal(err)
	}
	if reads(t, server, first) != nil || reads(t, server, second) != nil {
		t.Error("a token of a revoked reader works")
	}
	if got := reads(t, server, kept); got == nil || got.ID != other.ID {
		t.Error("the revocation of a reader ended the token of another")
	}

	before := everything(t, admin)
	_, rotated := store.RotateReaderToken(t.Context(), admin, "backstage", 0)
	_, byID := store.RotateReaderToken(t.Context(), admin, r.ID, time.Hour)
	for _, err := range []error{rotated, byID, store.RevokeReader(t.Context(), admin, "backstage")} {
		if err == nil || !strings.Contains(err.Error(), "reader backstage is revoked, which is final") {
			t.Errorf("error = %v", err)
		}
	}
	if err := store.RevokeReader(t.Context(), admin, "nobody"); err == nil || !strings.Contains(err.Error(), `there is no reader "nobody"`) {
		t.Errorf("error = %v", err)
	}
	if everything(t, admin) != before {
		t.Error("a refused act left something")
	}

	// What is kept of a revoked reader, which a list still has.
	record := inspectReader(t, admin, r.ID)
	if record.Status != store.Revoked || len(record.Credentials) != 2 || !record.UpdatedAt.After(record.CreatedAt) {
		t.Errorf("record = %+v", record)
	}
	if got, want := types(record.Events), []string{store.ReaderCreated, store.ReaderCredentialCreated, store.ReaderRevoked}; !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	e := record.Events[2]
	data := actOf(t, db, r.ID, e)
	if e.PreviousState == nil || *e.PreviousState != store.Active || e.NewState == nil || *e.NewState != store.Revoked || data.CredentialID != "" || len(data.Ended) != 2 {
		t.Fatalf("event = %+v, %s", e, e.Data)
	}
	for i, c := range record.Credentials {
		if c.RevokedAt == nil || data.Ended[i].CredentialID != c.ID || !data.Ended[i].At.Equal(*c.RevokedAt) {
			t.Errorf("credential %+v, ended %+v", c, data.Ended[i])
		}
	}
	readers, err := store.Readers(t.Context(), admin)
	if err != nil || len(readers) != 2 || readers[0].Name != "backstage" || readers[0].Status != store.Revoked || readers[1].Status != store.Active {
		t.Errorf("readers = %+v, %v", readers, err)
	}
	// The name stays that of the revoked reader.
	if _, _, err := store.CreateReader(t.Context(), admin, store.Reader{Name: "backstage"}); err == nil {
		t.Error("the name of a revoked reader was given again")
	}
}

// The server's role reads the readers and their digests, and can make or change neither.
func TestServerCannotManageReaders(t *testing.T) {
	_, admin, server := registry(t)
	r, token := createReader(t, admin, "backstage")
	credential := inspectReader(t, admin, r.ID).Credentials[0].ID
	for _, sql := range []string{
		"INSERT INTO reader (id, name, description, status) VALUES ('rdr-x', 'x', '', 'active')",
		"UPDATE reader SET status = 'active'", "UPDATE reader SET name = 'x'", "UPDATE reader SET updated_at = now()", "DELETE FROM reader",
		"INSERT INTO reader_credential (id, reader_id, digest) VALUES ('crd-x', '" + r.ID + "', sha256('x'))",
		"UPDATE reader_credential SET expires_at = NULL", "UPDATE reader_credential SET revoked_at = now()",
		"UPDATE reader_credential SET digest = sha256('x')", "UPDATE reader_credential SET reader_id = '" + r.ID + "'",
		"DELETE FROM reader_credential", "TRUNCATE reader CASCADE", "ALTER TABLE reader_credential DISABLE TRIGGER ALL",
		// Nor a lock that would hold up a revocation.
		"SELECT FROM reader FOR KEY SHARE", "SELECT FROM reader_credential FOR KEY SHARE",
		"DO $$ BEGIN LOCK TABLE reader IN ROW EXCLUSIVE MODE; END $$", "DO $$ BEGIN LOCK TABLE reader_credential IN ROW EXCLUSIVE MODE; END $$",
		// Nor an act of their administration in the trail.
		`INSERT INTO event (type, category, actor_type, actor_id, recorded_by, source, data)
		 VALUES ('reader.revoked', 'administration', 'administrator', 'x', 'x', 'a2p', '{"reader_id": "` + r.ID + `"}')`,
	} {
		refused(t, "server", server, sql)
	}
	if _, err := server.Exec(t.Context(), `INSERT INTO event (type, category, actor_type, actor_id, recorded_by, source, data)
		VALUES ('reader.revoked', 'lifecycle', 'server', 'x', 'x', 'a2p', '{"reader_id": "`+r.ID+`"}')`); err == nil {
		t.Error("the server recorded a revocation under another category")
	}
	// Nor does an administrator record one that names no reader.
	for _, data := range []string{"'{}'", "NULL", "DEFAULT"} {
		if _, err := admin.Exec(t.Context(), `INSERT INTO event (type, category, actor_type, actor_id, recorded_by, source, data)
			VALUES ('reader.revoked', 'administration', 'administrator', 'x', 'x', 'a2p', `+data+")"); err == nil {
			t.Errorf("an event of no reader was recorded, with the data %s", data)
		}
	}
	// The functions of the store meet the same refusal.
	if _, _, err := store.CreateReader(t.Context(), server, store.Reader{Name: "other"}); err == nil {
		t.Error("the server created a reader")
	}
	if _, err := store.RotateReaderToken(t.Context(), server, "backstage", 0); err == nil {
		t.Error("the server rotated the token of a reader")
	}
	if err := store.RevokeReader(t.Context(), server, "backstage"); err == nil {
		t.Error("the server revoked a reader")
	}
	if got := reads(t, server, token); got == nil || got.ID != r.ID {
		t.Error("the reader changed")
	}
	if got := value(t, server, "SELECT encode(digest, 'hex') FROM reader_credential WHERE id = $1", credential); got != digest(token) {
		t.Errorf("the server reads the digest %s", got)
	}

	// While the server reads them in a transaction, an administrator revokes.
	tx, err := server.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
	if _, err := tx.Exec(t.Context(), "SELECT FROM reader_credential JOIN reader ON true"); err != nil {
		t.Fatal(err)
	}
	if err := store.RevokeReader(t.Context(), admin, "backstage"); err != nil {
		t.Error(err)
	}
}

// What a reader's request does is in a transaction that PostgreSQL holds read-only: whatever
// the rights of the login, a statement that writes is refused there, and nothing was written
// to find the reader.
func TestReaderOnlyReads(t *testing.T) {
	_, admin, server := registry(t)
	r, token := createReader(t, admin, "backstage")
	a, _ := create(t, admin, "alice")
	before := everything(t, admin)
	for name, pool := range map[string]*pgxpool.Pool{"server": server, "administrator": admin} {
		for _, sql := range []string{
			"INSERT INTO reader (id, name, description, status) VALUES ('rdr-x', 'x', '', 'active')",
			"UPDATE reader SET status = 'revoked'", "DELETE FROM reader_credential",
			"UPDATE credential_use SET last_used_at = now()", "INSERT INTO follower VALUES (1, now())",
			"INSERT INTO event (type, category, actor_type, actor_id, recorded_by, source, agent_id) VALUES ('request.accepted', 'intent', 'agent', '" + a.ID + "', 'x', 'a2p', '" + a.ID + "')",
			"CREATE TABLE mine (id int)", "SET TRANSACTION READ WRITE",
		} {
			ran := false
			err := store.AsReader(t.Context(), pool, token, func(found *store.Reader, tx pgx.Tx) error {
				ran = found.ID == r.ID
				_, err := tx.Exec(t.Context(), sql)
				return err
			})
			// 25006 is read_only_sql_transaction; 25001, that the access mode cannot change any more.
			if refused, ok := errors.AsType[*pgconn.PgError](err); !ran || !ok || refused.Code != "25006" && refused.Code != "25001" {
				t.Errorf("%s: %s: %v, want read_only_sql_transaction", name, sql, err)
			}
		}
	}
	if after := everything(t, admin); after != before {
		t.Errorf("a reader's request wrote:\n%s\nbefore:\n%s", after, before)
	}
}

// An act and its event are one: when the event cannot be written, the act does not happen.
func TestReaderActWithoutEvent(t *testing.T) {
	db, admin, _ := registry(t)
	createReader(t, admin, "backstage")
	before := everything(t, admin)
	storetest.Exec(t, db.URL, "ALTER TABLE event ADD CONSTRAINT full_disk CHECK (false) NOT VALID")
	_, _, created := store.CreateReader(t.Context(), admin, store.Reader{Name: "other"})
	_, rotated := store.RotateReaderToken(t.Context(), admin, "backstage", 0)
	for i, err := range []error{created, rotated, store.RevokeReader(t.Context(), admin, "backstage")} {
		if err == nil || !strings.Contains(err.Error(), "full_disk") {
			t.Errorf("act %d: %v", i, err)
		}
	}
	if after := everything(t, admin); after != before {
		t.Errorf("an act without its event:\n%s\nbefore:\n%s", after, before)
	}
}
