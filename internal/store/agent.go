package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/chussenot/a2p/internal/capacity"
)

// The states of an agent. Revoked is final.
const (
	Active    = "active"
	Suspended = "suspended"
	Revoked   = "revoked"
)

// MaxOverlap is the longest time two tokens of a rotation work together.
const MaxOverlap = 7 * 24 * time.Hour

const (
	agentPrefix      = "agt-"
	credentialPrefix = "crd-"
	tokenPrefix      = "a2p_" // lets secret scanners find one
)

// ErrUnauthenticated is the answer to a token without a valid credential.
var ErrUnauthenticated = errors.New("no valid credential has this token")

// Agent is who may use a2p. Its ID never changes; Policy is the version in force. One recovered
// from Git is suspended, and has no Profile and no Policy until an administrator gives them.
type Agent struct {
	ID            string           `json:"id"`
	Name          string           `json:"name"`
	Owner         string           `json:"owner"`
	Description   string           `json:"description"`
	Profile       string           `json:"profile"`
	Status        string           `json:"status"`
	PolicyVersion int              `json:"policy_version"`
	Policy        *capacity.Policy `json:"policy"`
	CreatedAt     time.Time        `json:"created_at"`
	CreatedBy     string           `json:"created_by"`
	UpdatedAt     time.Time        `json:"updated_at"`
}

// Credential is what is known of a token, which is not the token nor its digest.
type Credential struct {
	ID         string     `json:"id"`
	CreatedAt  time.Time  `json:"created_at"`
	CreatedBy  string     `json:"created_by"`
	ExpiresAt  *time.Time `json:"expires_at"`
	RevokedAt  *time.Time `json:"revoked_at"`
	LastUsedAt *time.Time `json:"last_used_at"` // to the minute
}

// PolicyVersion is one version of an agent's policy.
type PolicyVersion struct {
	Version   int              `json:"version"`
	Document  *capacity.Policy `json:"document"`
	CreatedAt time.Time        `json:"created_at"`
	CreatedBy string           `json:"created_by"`
}

// AgentRecord is all that is kept of an agent.
type AgentRecord struct {
	Agent
	Credentials []Credential    `json:"credentials"`
	Policies    []PolicyVersion `json:"policies"`
	Events      []Event         `json:"events"`
}

// AgentChanges are the fields to change; nil leaves one as it is.
type AgentChanges struct {
	Name, Owner, Description, Profile *string
	Policy                            *capacity.Policy
}

// FormerAgent is an agent of a configuration file, from before the registry.
type FormerAgent struct {
	Name, Profile string
	TokenSHA256   [sha256.Size]byte
	Policy        *capacity.Policy
}

const (
	agentColumns = `a.id, a.name, a.owner, a.description, coalesce(a.profile, '') AS profile, a.status,
		coalesce(a.policy_version, 0) AS policy_version, p.document AS policy, a.created_at, a.created_by, a.updated_at`
	agentTables       = `agent a LEFT JOIN policy p ON p.agent_id = a.id AND p.version = a.policy_version`
	credentialColumns = `c.id, c.created_at, c.created_by, c.expires_at, c.revoked_at, u.last_used_at`
	credentialTables  = `credential c LEFT JOIN credential_use u ON u.credential_id = c.id`
	credentialValid   = `c.revoked_at IS NULL AND (c.expires_at IS NULL OR c.expires_at > now())`
)

// Authenticate returns the agent that has this token, as it is now, or ErrUnauthenticated. The
// agent can be suspended.
func Authenticate(ctx context.Context, pool *pgxpool.Pool, token string) (*Agent, error) {
	digest := sha256.Sum256([]byte(token))
	rows, err := pool.Query(ctx, `
		SELECT `+agentColumns+`, c.id AS credential_id, c.digest,
		       coalesce(u.last_used_at, '-infinity') < date_trunc('minute', now()) AS stale
		  FROM `+credentialTables+` JOIN (`+agentTables+`) ON a.id = c.agent_id
		 WHERE c.digest = $1 AND a.status <> 'revoked' AND `+credentialValid, digest[:])
	if err != nil {
		return nil, err
	}
	found, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[struct {
		Agent
		CredentialID string
		Digest       []byte
		Stale        bool
	}])
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrUnauthenticated
	}
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare(found.Digest, digest[:]) != 1 {
		return nil, ErrUnauthenticated
	}
	if found.Stale {
		// Apart, and its error is left: a database that only reads still authenticates.
		// Of several requests at once, the first writes.
		_, _ = pool.Exec(ctx, `UPDATE credential_use SET last_used_at = now()
			WHERE credential_id = $1 AND coalesce(last_used_at, '-infinity') < date_trunc('minute', now())`, found.CredentialID)
	}
	return &found.Agent, nil
}

// Agents returns every agent, by name.
func Agents(ctx context.Context, pool *pgxpool.Pool) ([]Agent, error) {
	return collect[Agent](ctx, pool, "SELECT "+agentColumns+" FROM "+agentTables+" ORDER BY a.name")
}

// InspectAgent returns all that is kept of an agent, given by its id or its name.
func InspectAgent(ctx context.Context, pool *pgxpool.Pool, agent string) (*AgentRecord, error) {
	var r AgentRecord
	// One snapshot, so that the parts agree.
	snapshot := pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	err := pgx.BeginTxFunc(ctx, pool, snapshot, func(tx pgx.Tx) error {
		found, err := collect[Agent](ctx, tx, "SELECT "+agentColumns+" FROM "+agentTables+" WHERE a.id = $1 OR a.name = $1", agent)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return fmt.Errorf("there is no agent %q", agent)
		}
		r.Agent = found[0]
		r.Credentials, err = collect[Credential](ctx, tx, "SELECT "+credentialColumns+" FROM "+credentialTables+" WHERE c.agent_id = $1 ORDER BY c.created_at, c.id", r.ID)
		if err != nil {
			return err
		}
		r.Policies, err = collect[PolicyVersion](ctx, tx, "SELECT version, document, created_at, created_by FROM policy WHERE agent_id = $1 ORDER BY version", r.ID)
		if err != nil {
			return err
		}
		r.Events, err = collect[Event](ctx, tx, "SELECT "+eventColumns+" FROM event WHERE agent_id = $1 ORDER BY id", r.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// CreateAgent records an active agent with the name, the owner, the description, the profile
// and the policy of a. It returns the agent and its token, which nothing can show again.
func CreateAgent(ctx context.Context, pool *pgxpool.Pool, a Agent) (*Agent, string, error) {
	token, digest := newToken(tokenPrefix)
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		return insertAgent(ctx, tx, &a, digest, AgentCreated)
	})
	if err != nil {
		return nil, "", err
	}
	return &a, token, nil
}

// ImportAgents records the agents of a former configuration, all or none, and returns the names
// of those it added. One whose token is known was imported before and is left alone.
func ImportAgents(ctx context.Context, pool *pgxpool.Pool, agents []FormerAgent) ([]string, error) {
	var added []string
	seen := map[[sha256.Size]byte]bool{}
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		for _, former := range agents {
			if seen[former.TokenSHA256] {
				return fmt.Errorf("agent %q: another agent has the same token", former.Name)
			}
			seen[former.TokenSHA256] = true
			var known bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM credential WHERE digest = $1)", former.TokenSHA256[:]).Scan(&known); err != nil {
				return err
			}
			if known {
				continue
			}
			a := Agent{Name: former.Name, Owner: "imported", Profile: former.Profile, Policy: former.Policy}
			if err := insertAgent(ctx, tx, &a, former.TokenSHA256, AgentImported); err != nil {
				return fmt.Errorf("agent %q: %w", former.Name, err)
			}
			added = append(added, a.Name)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return added, nil
}

func insertAgent(ctx context.Context, tx pgx.Tx, a *Agent, digest [sha256.Size]byte, eventType string) error {
	if err := a.check(); err != nil {
		return err
	}
	if err := checkProfile(a.Profile); err != nil {
		return err
	}
	if a.Policy == nil {
		return errors.New("the policy is missing")
	}
	if err := a.Policy.Check(); err != nil {
		return err
	}
	a.ID, a.Status, a.PolicyVersion = newID(agentPrefix), Active, 1
	err := tx.QueryRow(ctx, `
		INSERT INTO agent (id, name, owner, description, profile, status, policy_version)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING created_at, created_by, updated_at`,
		a.ID, a.Name, a.Owner, a.Description, a.Profile, a.Status, a.PolicyVersion).Scan(&a.CreatedAt, &a.CreatedBy, &a.UpdatedAt)
	if err != nil {
		return a.explain(err)
	}
	if err := administered(ctx, tx, a.ID, eventType, "", Active, &change{After: a.fields()}); err != nil {
		return err
	}
	if err := insertPolicy(ctx, tx, a, nil); err != nil {
		return err
	}
	return insertCredential(ctx, tx, a.ID, digest)
}

// UpdateAgent changes the fields that are given, and says whether that changed anything.
func UpdateAgent(ctx context.Context, pool *pgxpool.Pool, agent string, c AgentChanges) (changed bool, err error) {
	err = changeAgent(ctx, pool, agent, func(tx pgx.Tx, a *Agent) error {
		before := *a
		for _, f := range []struct{ field, value *string }{
			{&a.Name, c.Name}, {&a.Owner, c.Owner}, {&a.Description, c.Description}, {&a.Profile, c.Profile},
		} {
			if f.value != nil {
				*f.field = *f.value
			}
		}
		newPolicy := c.Policy != nil && !samePolicy(c.Policy, a.Policy)
		if newPolicy {
			a.Policy = c.Policy
			if err := a.Policy.Check(); err != nil {
				return err
			}
		}
		if err := a.check(); err != nil {
			return err
		}
		if c.Profile != nil {
			if err := checkProfile(a.Profile); err != nil {
				return err
			}
		}
		if a.fields() != before.fields() {
			changed = true
			if err := administered(ctx, tx, a.ID, AgentUpdated, "", "", &change{Before: before.fields(), After: a.fields()}); err != nil {
				return err
			}
		}
		if !newPolicy {
			return nil
		}
		changed = true
		a.PolicyVersion++
		return insertPolicy(ctx, tx, a, &before)
	})
	return changed, err
}

// SetAgentStatus suspends, reactivates or revokes an agent. Revoking ends its credentials.
func SetAgentStatus(ctx context.Context, pool *pgxpool.Pool, agent, status string) error {
	return changeAgent(ctx, pool, agent, func(tx pgx.Tx, a *Agent) error {
		eventType := map[string]string{Active: AgentReactivated, Suspended: AgentSuspended, Revoked: AgentRevoked}[status]
		if eventType == "" {
			return fmt.Errorf("there is no state %q", status)
		}
		if a.Status == status {
			return fmt.Errorf("agent %s is already %s", a.Name, status)
		}
		if status == Active && (a.Profile == "" || a.Policy == nil) {
			return fmt.Errorf("agent %s needs a profile and a policy first: a2p agent update --profile and --policy", a.Name)
		}
		before := a.Status
		a.Status = status
		if err := administered(ctx, tx, a.ID, eventType, before, status, nil); err != nil {
			return err
		}
		if status != Revoked {
			return nil
		}
		valid, err := validCredentials(ctx, tx, a.ID)
		if err != nil {
			return err
		}
		return endCredentials(ctx, tx, a.ID, valid, 0)
	})
}

// RotateToken gives an agent a new token, which nothing can show again. The former ones end
// after the overlap, at once when it is 0.
func RotateToken(ctx context.Context, pool *pgxpool.Pool, agent string, overlap time.Duration) (string, error) {
	if overlap < 0 || overlap > MaxOverlap {
		return "", fmt.Errorf("the overlap must be from 0 to %v", MaxOverlap)
	}
	token, digest := newToken(tokenPrefix)
	err := changeAgent(ctx, pool, agent, func(tx pgx.Tx, a *Agent) error {
		former, err := validCredentials(ctx, tx, a.ID)
		if err != nil {
			return err
		}
		if err := insertCredential(ctx, tx, a.ID, digest); err != nil {
			return err
		}
		return endCredentials(ctx, tx, a.ID, former, overlap)
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

// RevokeToken ends one credential of an agent at once.
func RevokeToken(ctx context.Context, pool *pgxpool.Pool, agent, credential string) error {
	return changeAgent(ctx, pool, agent, func(tx pgx.Tx, a *Agent) error {
		valid, err := validCredentials(ctx, tx, a.ID)
		if err != nil {
			return err
		}
		for _, c := range valid {
			if c.ID == credential {
				return endCredentials(ctx, tx, a.ID, []Credential{c}, 0)
			}
		}
		return fmt.Errorf("agent %s has no valid credential %q", a.Name, credential)
	})
}

// changeAgent makes a change to an agent, given by its id or its name, in one transaction. Other
// changes to it wait, so that each sees the result of the one before.
func changeAgent(ctx context.Context, pool *pgxpool.Pool, agent string, f func(pgx.Tx, *Agent) error) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		var id string
		err := tx.QueryRow(ctx, "SELECT id FROM agent WHERE id = $1 OR name = $1 FOR NO KEY UPDATE", agent).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("there is no agent %q", agent)
		}
		if err != nil {
			return err
		}
		// Read once locked: the statement that waited joins the policy of before.
		found, err := collect[Agent](ctx, tx, "SELECT "+agentColumns+" FROM "+agentTables+" WHERE a.id = $1", id)
		if err != nil {
			return err
		}
		a := found[0]
		if a.Status == Revoked {
			return fmt.Errorf("agent %s is revoked, which is final", a.Name)
		}
		before := a
		if err := f(tx, &a); err != nil || a == before {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE agent SET name = $2, owner = $3, description = $4, profile = NULLIF($5, ''), status = $6,
			       policy_version = NULLIF($7, 0), updated_at = now()
			 WHERE id = $1`, a.ID, a.Name, a.Owner, a.Description, a.Profile, a.Status, a.PolicyVersion)
		return a.explain(err)
	})
}

// insertPolicy records the policy of a as its version. before is the agent with the former one.
func insertPolicy(ctx context.Context, tx pgx.Tx, a, before *Agent) error {
	if _, err := tx.Exec(ctx, "INSERT INTO policy (agent_id, version, document) VALUES ($1, $2, $3)", a.ID, a.PolicyVersion, a.Policy); err != nil {
		return err
	}
	type version struct {
		Version  int              `json:"version"`
		Document *capacity.Policy `json:"document"`
	}
	data := change{After: version{a.PolicyVersion, a.Policy}}
	if before != nil && before.Policy != nil {
		data.Before = version{before.PolicyVersion, before.Policy}
	}
	return administered(ctx, tx, a.ID, PolicyChanged, "", "", &data)
}

// ends says until when a credential is valid.
type ends struct {
	ExpiresAt *time.Time `json:"expires_at"`
	RevokedAt *time.Time `json:"revoked_at"`
}

func insertCredential(ctx context.Context, tx pgx.Tx, agentID string, digest [sha256.Size]byte) error {
	id := newID(credentialPrefix)
	if _, err := tx.Exec(ctx, "INSERT INTO credential (id, agent_id, digest) VALUES ($1, $2, $3)", id, agentID, digest[:]); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "INSERT INTO credential_use (credential_id) VALUES ($1)", id); err != nil {
		return err
	}
	return administered(ctx, tx, agentID, CredentialCreated, "", "", &change{CredentialID: id, After: ends{}})
}

// validCredentials leaves out when they were last used: the server writes that, and no act of an
// administrator reads what the server writes.
func validCredentials(ctx context.Context, tx pgx.Tx, agentID string) ([]Credential, error) {
	return collect[Credential](ctx, tx, `SELECT c.id, c.created_at, c.created_by, c.expires_at, c.revoked_at, NULL::timestamptz AS last_used_at
		FROM credential c WHERE c.agent_id = $1 AND `+credentialValid, agentID)
}

// endCredentials ends them after the overlap, or at their own end if that is sooner.
func endCredentials(ctx context.Context, tx pgx.Tx, agentID string, credentials []Credential, overlap time.Duration) error {
	eventType, set := CredentialRevoked, "revoked_at = now() + $2"
	if overlap > 0 {
		eventType, set = CredentialExpiring, "expires_at = least(expires_at, now() + $2)"
	}
	for _, c := range credentials {
		var after ends
		if err := tx.QueryRow(ctx, "UPDATE credential SET "+set+" WHERE id = $1 RETURNING expires_at, revoked_at", c.ID, overlap).Scan(&after.ExpiresAt, &after.RevokedAt); err != nil {
			return err
		}
		if err := administered(ctx, tx, agentID, eventType, "", "", &change{CredentialID: c.ID, Before: ends{c.ExpiresAt, c.RevokedAt}, After: after}); err != nil {
			return err
		}
	}
	return nil
}

// fields are those of an agent that an event repeats.
type fields struct {
	Name        string `json:"name"`
	Owner       string `json:"owner"`
	Description string `json:"description"`
	Profile     string `json:"profile"`
}

func (a *Agent) fields() fields { return fields{a.Name, a.Owner, a.Description, a.Profile} }

// check leaves the profile and the policy out: an agent recovered from Git has neither, and can
// be renamed.
func (a *Agent) check() error {
	if !capacity.ValidAgent(a.Name) {
		return errors.New("the name must have 1 to 39 lower-case letters, digits and hyphens, and start with a letter")
	}
	if strings.HasPrefix(a.Name, agentPrefix) {
		return fmt.Errorf("the name must not begin with %s, as an id does", agentPrefix)
	}
	if a.Owner == "" || !isText(a.Owner) {
		return errors.New("the owner must have 1 to 200 characters, on one line")
	}
	if !isText(a.Description) {
		return errors.New("the description must have at most 200 characters, on one line")
	}
	return nil
}

func checkProfile(profile string) error {
	if u, err := url.Parse(profile); err != nil || u.Scheme != "https" || u.Host == "" {
		return errors.New("profile must be an https address")
	}
	return nil
}

func isText(s string) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= 200 && !strings.ContainsFunc(s, unicode.IsControl)
}

// samePolicy compares a policy with the one in force, which can be missing.
func samePolicy(a, b *capacity.Policy) bool {
	return b != nil && a.MaxOpenChanges == b.MaxOpenChanges && slices.Equal(a.Placements, b.Placements) &&
		maps.EqualFunc(a.Kinds, b.Kinds, func(x, y capacity.Limits) bool {
			return (x.MaxCapacities == nil) == (y.MaxCapacities == nil) && (x.MaxCapacities == nil || *x.MaxCapacities == *y.MaxCapacities) &&
				maps.Equal(x.Max, y.Max) && maps.EqualFunc(x.Values, y.Values, slices.Equal[[]string])
		})
}

// explain says in words that the name or the profile is in use.
func (a *Agent) explain(err error) error {
	if refused, ok := errors.AsType[*pgconn.PgError](err); ok {
		switch refused.ConstraintName {
		case "agent_name":
			return fmt.Errorf("the name %s belongs to another agent", a.Name)
		case "agent_profile":
			return fmt.Errorf("the profile %s belongs to another agent", a.Profile)
		}
	}
	return err
}

func newID(prefix string) string {
	return prefix + strings.ReplaceAll(uuid.New().String(), "-", "")
}

// newToken makes a token of 256 random bits after the prefix, and its digest, which alone is kept.
func newToken(prefix string) (string, [sha256.Size]byte) {
	var secret [32]byte
	_, _ = rand.Read(secret[:]) // never fails
	token := prefix + hex.EncodeToString(secret[:])
	return token, sha256.Sum256([]byte(token))
}

// querier is a pool, a connection or a transaction.
type querier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

// collect reads each row into a T, by the names of its fields.
func collect[T any](ctx context.Context, db querier, sql string, args ...any) ([]T, error) {
	rows, err := db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[T])
}
