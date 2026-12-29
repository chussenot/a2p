package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/chussenot/a2p/internal/capacity"
)

// The states of a request. It is open while it is queued or submitted.
const (
	Queued       = "queued"
	Submitted    = "submitted"
	Rejected     = "rejected"
	NotSubmitted = "not_submitted"
	Merged       = "merged"
	Succeeded    = "succeeded"
	Failed       = "failed"
	Superseded   = "superseded"
)

const (
	capacityPrefix = "cap-"
	requestPrefix  = "req-"
)

var (
	// ErrKeyReused is the answer to a key that was used for another request.
	ErrKeyReused = errors.New("the key was used for another request")
	// ErrAgentChanged means that the agent is not active any more, or has another policy: what was
	// checked before does not count.
	ErrAgentChanged = errors.New("the agent or its policy changed meanwhile")
	// ErrReadAgain means that what was read of the Capacity can be older than its latest request.
	ErrReadAgain = errors.New("the Capacity changed meanwhile")
	// ErrOutcomeUnknown means that the connection failed during the commit: the request may be
	// recorded, and the same key finds out.
	ErrOutcomeUnknown = errors.New("the request may be recorded")
	// ErrLeaseLost means that another attempt took the request, or that it is not queued any more.
	ErrLeaseLost = errors.New("the request is not leased to this attempt any more")
)

// Refused says why a request was not recorded. It rests on the state of the requests in Open,
// which GitLab may have decided since; they can be another agent's. The refusals about
// what names another Capacity have none: they rest on the registry alone.
type Refused struct {
	Reason string
	Open   []Request
	// Parameter is the one that InvalidParameters is about: a reference, or what one of Users has too.
	Parameter string
	// Users are the ids of the Capacities of the agent that InUse rests on.
	Users []string
}

// The reasons of a refusal, as the API names them.
const (
	NotFound          = "not_found"
	NameUnavailable   = "name_unavailable"
	ChangeInProgress  = "change_in_progress"
	InUse             = "in_use"
	InvalidParameters = "invalid_parameters"
	TooManyChanges    = "too_many_changes"
	LimitExceeded     = "limit_exceeded" // the number of Capacities of the kind
)

func (r *Refused) Error() string { return "refused: " + r.Reason }

// Request is what was asked for a Capacity, and what became of it.
type Request struct {
	ID                 string              `json:"id"`
	CapacityUID        string              `json:"-"`
	Kind               string              `json:"-"` // of the Capacity, like the next two
	Name               string              `json:"-"`
	EndedAt            *time.Time          `json:"-"`
	capacity.Way       `json:"-"`          // of the Capacity too
	AgentID            string              `json:"-"` // the owner of the Capacity
	AgentName          string              `json:"-"` // as it is now, like the next one
	AgentStatus        string              `json:"-"`
	ActorType          string              `json:"actor_type"`
	ActorID            string              `json:"actor_id"`
	Action             string              `json:"action"`
	Parameters         capacity.Parameters `json:"parameters,omitzero"`
	PreviousParameters capacity.Parameters `json:"previous_parameters,omitzero"`
	Settings           *capacity.Settings  `json:"settings,omitzero"` // what an agent does not see
	PolicyVersion      int                 `json:"policy_version,omitzero"`
	CorrelationID      string              `json:"correlation_id,omitzero"`
	KeyDigest          []byte              `json:"-"`
	Fingerprint        []byte              `json:"-"`
	Status             string              `json:"status"`
	Reason             string              `json:"reason,omitzero"`
	ProjectID          int64               `json:"project_id,omitzero"`
	Branch             string              `json:"branch"`
	CommitSHA          string              `json:"commit_sha,omitzero"`
	MergeRequest       int                 `json:"merge_request,omitzero"` // the first one that was seen, as in the receipt; 0: none
	MergeRequestURL    string              `json:"merge_request_url,omitzero"`
	SubmittedAt        *time.Time          `json:"submitted_at,omitzero"`
	GitLabUpdatedAt    *time.Time          `json:"-"`
	DecidedAt          *time.Time          `json:"decided_at,omitzero"`
	DecidedBy          string              `json:"decided_by,omitzero"`
	MergedSHA          string              `json:"merged_sha,omitzero"`
	PipelineID         int                 `json:"pipeline_id,omitzero"` // whose job made or removed the resources, when Terraform does
	PipelineURL        string              `json:"pipeline_url,omitzero"`
	Run
	Attempts     int        `json:"-"` // of delivery, and the proof of the lease
	Refusals     int        `json:"-"` // of the merge request
	RefusedSince *time.Time `json:"-"`
	LastError    string     `json:"last_error,omitzero"`
	CreatedAt    time.Time  `json:"created_at"`
}

// madeBy is the module that made a Capacity. One without it was recorded by a server from before the
// record, which has a module for each kind: this list of its kinds is complete, and is never changed.
const madeBy = `coalesce(c.module, CASE c.kind WHEN 'namespace' THEN 'terraform' WHEN 'gitlab-group' THEN 'crossplane' ELSE 'argocd' END)`

const wayColumns = madeBy + ` AS module, coalesce(c.format, 1) AS format, c.placement`

// readable is the condition that a program can read a Capacity whose Ways are this parameter of the
// statement. Work on another one is left to a server that can: this one would look where the file is not,
// and take the Capacity for released. One without a record of its placement is in that of the code.
func readable(parameter int) string {
	return fmt.Sprintf(`coalesce(c.format, 1) <= ($%[1]d::jsonb -> 'formats' ->> %[2]s)::integer AND ($%[1]d::jsonb -> 'placements') ? c.placement
		AND NOT EXISTS (SELECT FROM placement p WHERE p.name = c.placement AND ($%[1]d::jsonb -> 'placements' -> p.name) IS DISTINCT FROM
			jsonb_build_object('provider', p.provider, 'cluster', p.cluster, 'account', p.account, 'region', p.region))`, parameter, madeBy)
}

const (
	requestColumns = `r.id, r.capacity_uid, c.kind, c.name, c.ended_at, ` + wayColumns + `, r.agent_id, a.name AS agent_name, a.status AS agent_status,
		r.actor_type, r.actor_id, r.action, r.parameters, r.previous_parameters, r.settings, coalesce(r.policy_version, 0) AS policy_version,
		coalesce(r.correlation_id, '') AS correlation_id, r.key_digest, r.fingerprint, r.status, coalesce(r.reason, '') AS reason, coalesce(r.project_id, 0) AS project_id,
		r.branch, coalesce(r.commit_sha, '') AS commit_sha, coalesce(r.merge_request, 0) AS merge_request,
		coalesce(r.merge_request_url, '') AS merge_request_url, r.submitted_at, r.gitlab_updated_at, r.decided_at,
		coalesce(r.decided_by, '') AS decided_by, coalesce(r.merged_sha, '') AS merged_sha,
		coalesce(r.pipeline_id, 0) AS pipeline_id, coalesce(r.pipeline_url, '') AS pipeline_url,
		coalesce(r.run_id, '') AS run_id, coalesce(r.run_url, '') AS run_url, coalesce(r.run_revision, '') AS run_revision, r.run_began_at, r.run_ended_at, r.attempts, r.refusals, r.refused_since,
		coalesce(r.last_error, '') AS last_error, r.created_at`
	requestTables = `request r JOIN capacity c ON c.uid = r.capacity_uid JOIN agent a ON a.id = r.agent_id`
	requestIsOpen = `r.status IN ('queued', 'submitted')`
	// The open one first: it can be an old one that was opened again.
	latestFirst = requestIsOpen + ` DESC, coalesce(r.decided_at, r.created_at) DESC, r.created_at DESC`
)

func requests(ctx context.Context, db querier, conditions string, args ...any) ([]Request, error) {
	return collect[Request](ctx, db, "SELECT "+requestColumns+" FROM "+requestTables+" "+conditions, args...)
}

// firstRequest returns nil when there is none.
func firstRequest(ctx context.Context, db querier, conditions string, args ...any) (*Request, error) {
	found, err := requests(ctx, db, conditions+" LIMIT 1", args...)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	return &found[0], nil
}

// Replay returns the request that this agent made with a key, or nil. The key can have several
// digests: before the registry it was made with the agent's name.
func Replay(ctx context.Context, pool *pgxpool.Pool, agentID string, keys [][]byte, fingerprint []byte) (*Request, error) {
	return replay(ctx, pool, agentID, keys, fingerprint)
}

func replay(ctx context.Context, db querier, agentID string, keys [][]byte, fingerprint []byte) (*Request, error) {
	found, err := firstRequest(ctx, db, `
		WHERE r.agent_id = $1 AND r.key_digest = ANY($2) AND r.status <> 'not_submitted'
		ORDER BY r.created_at`, agentID, keys)
	if err != nil || found == nil {
		return nil, err
	}
	if !bytes.Equal(found.Fingerprint, fingerprint) {
		return nil, ErrKeyReused
	}
	return found, nil
}

// LatestRequest returns the open request, else the latest one, of the living Capacity of this
// name, or nil. The Capacity can be another agent's.
func LatestRequest(ctx context.Context, pool *pgxpool.Pool, kind, name string) (*Request, error) {
	return latest(ctx, pool, kind, name)
}

func latest(ctx context.Context, db querier, kind, name string) (*Request, error) {
	return firstRequest(ctx, db, "WHERE c.kind = $1 AND c.name = $2 AND c.ended_at IS NULL ORDER BY "+latestFirst, kind, name)
}

// RequestsOf returns the requests of a project that have these branches, by branch.
func RequestsOf(ctx context.Context, pool *pgxpool.Pool, projectID int64, branches []string) (map[string]Request, error) {
	found, err := requests(ctx, pool, "WHERE r.project_id = $1 AND r.branch = ANY($2) ORDER BY r.created_at", projectID, branches)
	byBranch := map[string]Request{}
	for _, r := range found {
		byBranch[r.Branch] = r // the last, as in RecordDecisions
	}
	return byBranch, err
}

// Acceptance is a request that passed every check outside the database.
type Acceptance struct {
	Agent                *Agent // as it was when its policy was checked
	Kind, Name, Action   string
	Parameters, Previous capacity.Parameters
	Settings             *capacity.Settings // what the file will say beside them
	Keys                 [][]byte           // the digests to look for; the first is recorded
	Fingerprint          []byte
	CorrelationID        string
	ProjectID            int64
	Module               string // of what a creation makes, like the next three
	Format               int
	Placement            capacity.Placement
	Named                map[string]string // the uid of what each reference named, by its parameter
	Seen                 *Request          // what LatestRequest said before GitLab and the provider were read
	NameIsFree           bool              // what these said then, for a creation
}

// Accept records a request as queued, leased to the caller, before GitLab is asked for anything.
// When the key is found it returns the request it was used for, and false. Otherwise the error is
// a *Refused, ErrKeyReused, ErrAgentChanged, ErrReadAgain or ErrOutcomeUnknown, or the database's
// own: then nothing was recorded.
func Accept(ctx context.Context, pool *pgxpool.Pool, a Acceptance) (r *Request, accepted bool, err error) {
	for range 3 {
		r, accepted, err = accept(ctx, pool, &a)
		// Another server was first. What it recorded is visible now, and says why this is refused.
		if !violates(err, "capacity_living") {
			return r, accepted, err
		}
	}
	return nil, false, ErrReadAgain
}

func accept(ctx context.Context, pool *pgxpool.Pool, a *Acceptance) (r *Request, accepted bool, err error) {
	committing := false
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if err := lock(ctx, tx, a.Agent.ID); err != nil {
			return err
		}
		if r, err = replay(ctx, tx, a.Agent.ID, a.Keys, a.Fingerprint); err != nil || r != nil {
			return err
		}
		now, err := collect[Agent](ctx, tx, "SELECT "+agentColumns+" FROM "+agentTables+" WHERE a.id = $1", a.Agent.ID)
		if err != nil {
			return err
		}
		if len(now) == 0 || now[0].Status != Active || now[0].PolicyVersion != a.Agent.PolicyVersion {
			return ErrAgentChanged
		}
		uid, err := a.capacity(ctx, tx)
		if err != nil {
			return err
		}
		if err := a.references(ctx, tx); err != nil {
			return err
		}
		// An administrator's release does not count.
		open, err := requests(ctx, tx, "WHERE r.agent_id = $1 AND r.actor_type <> 'administrator' AND "+requestIsOpen+" ORDER BY r.created_at", a.Agent.ID)
		if err != nil {
			return err
		}
		if len(open) >= now[0].Policy.MaxOpenChanges {
			return &Refused{Reason: TooManyChanges, Open: open}
		}
		if r, err = a.insert(ctx, tx, uid); err != nil {
			return err
		}
		accepted, committing = true, true
		return nil
	})
	if err == nil {
		return r, accepted, nil
	}
	if committing {
		err = fmt.Errorf("%w: %w", ErrOutcomeUnknown, err)
	}
	return nil, false, err
}

// capacity returns the Capacity that the request is for, and makes it for a creation.
func (a *Acceptance) capacity(ctx context.Context, tx pgx.Tx) (string, error) {
	// Whoever changes the state of a request locks its Capacity first.
	if _, err := tx.Exec(ctx, "SELECT FROM capacity WHERE kind = $1 AND name = $2 AND ended_at IS NULL FOR NO KEY UPDATE", a.Kind, a.Name); err != nil {
		return "", err
	}
	last, err := latest(ctx, tx, a.Kind, a.Name)
	if err != nil {
		return "", err
	}
	mine := last != nil && last.AgentID == a.Agent.ID
	if a.Action != capacity.Create && !mine {
		if a.Seen != nil && a.Seen.AgentID == a.Agent.ID {
			return "", ErrReadAgain
		}
		return "", &Refused{Reason: NotFound}
	}
	if last != nil && last.isOpen() {
		if a.Action == capacity.Create && (!mine || last.Action != capacity.Create) {
			return "", &Refused{Reason: NameUnavailable, Open: []Request{*last}}
		}
		return "", &Refused{Reason: ChangeInProgress, Open: []Request{*last}}
	}
	if (last == nil) != (a.Seen == nil) || last != nil && (last.ID != a.Seen.ID || last.Status != a.Seen.Status) {
		return "", ErrReadAgain
	}
	if a.Action != capacity.Create {
		return last.CapacityUID, nil
	}
	if !a.NameIsFree {
		return "", &Refused{Reason: NameUnavailable}
	}
	if a.Kind == namespaceKind {
		granted, err := a.granted(ctx, tx)
		if err != nil {
			return "", err
		}
		if granted {
			return "", &Refused{Reason: NameUnavailable}
		}
	}
	if last != nil {
		if err := last.end(ctx, tx, nameFree); err != nil {
			return "", err
		}
	}
	// Under the lock of the agent, so that two at once cannot both take the last place.
	if most := a.Agent.Policy.Kinds[a.Kind].MaxCapacities; most != nil {
		var living int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM capacity WHERE agent_id = $1 AND kind = $2 AND ended_at IS NULL", a.Agent.ID, a.Kind).Scan(&living); err != nil {
			return "", err
		}
		if living >= *most {
			return "", &Refused{Reason: LimitExceeded}
		}
	}
	uid := newID(capacityPrefix)
	if err := use(ctx, tx, a.Placement); err != nil {
		return "", err
	}
	_, err = tx.Exec(ctx, "INSERT INTO capacity (uid, kind, name, agent_id, module, format, placement) VALUES ($1, $2, $3, $4, $5, $6, $7)",
		uid, a.Kind, a.Name, a.Agent.ID, a.Module, a.Format, a.Placement.Name)
	return uid, err
}

const namespaceKind, accessKind = "namespace", "access"

// lockGrants makes the creation of a namespace and that of an access to it wait for each other, which can be
// of two agents.
func lockGrants(ctx context.Context, tx pgx.Tx, namespace string) error {
	return lock(ctx, tx, "grants "+capacity.ID(namespaceKind, namespace))
}

// granted says whether a living access of another agent names the namespace that is to be made. Its workloads
// would have that agent's service: the file of the former namespace can have been removed by hand. One of
// which the registry has no parameters is left to the engine, which looks at the owner of the namespace: it would
// keep every name from everybody.
func (a *Acceptance) granted(ctx context.Context, tx pgx.Tx) (found bool, err error) {
	if err := lockGrants(ctx, tx, a.Name); err != nil {
		return false, err
	}
	err = tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT FROM capacity c JOIN request r ON r.capacity_uid = c.uid
		                WHERE c.kind = $1 AND c.agent_id <> $2 AND c.ended_at IS NULL AND r.parameters @> $3::jsonb)`,
		accessKind, a.Agent.ID, capacity.NamedBy(a.Kind, a.Name)).Scan(&found)
	return found, err
}

// references refuses what the registry says of the Capacities that connect, under the lock of the agent,
// which owns all that is compared: the release of what a living one names, and the creation of
// one that names what is not a living Capacity of the agent, or one that is being
// released, or that would be the same thing as another one. GitLab is not asked.
func (a *Acceptance) references(ctx context.Context, tx pgx.Tx) error {
	if a.Action == capacity.Release {
		users, err := usersWith(ctx, tx, a.Agent.ID, capacity.Connecting(), capacity.NamedBy(a.Kind, a.Name))
		if err != nil || len(users) == 0 {
			return err
		}
		return &Refused{Reason: InUse, Users: users}
	}
	kind := capacity.Lookup(a.Kind)
	references := kind.References(a.Parameters)
	if a.Action != capacity.Create || len(references) == 0 {
		return nil
	}
	if a.Kind == accessKind {
		namespace, _ := a.Parameters["namespace"].(string)
		if err := lockGrants(ctx, tx, namespace); err != nil {
			return err
		}
	}
	for _, reference := range references {
		if reference.Kind == nil {
			return &Refused{Reason: InvalidParameters, Parameter: reference.Parameter}
		}
		last, err := latest(ctx, tx, reference.Kind.Name, reference.Name)
		if err != nil {
			return err
		}
		// A release that was merged, however it went on, as one that is open: only a rejected one
		// leaves the Capacity to be named.
		if last == nil || last.AgentID != a.Agent.ID || last.Action == capacity.Release && (last.isOpen() || last.wasMerged()) {
			return &Refused{Reason: InvalidParameters, Parameter: reference.Parameter}
		}
		if last.CapacityUID != a.Named[reference.Parameter] { // another one, which can be in another placement
			return ErrReadAgain
		}
	}
	with := capacity.Parameters{}
	for _, name := range kind.Once {
		with[name] = a.Parameters[name]
	}
	users, err := usersWith(ctx, tx, a.Agent.ID, []string{a.Kind}, with)
	if err != nil || len(users) == 0 {
		return err
	}
	return &Refused{Reason: InvalidParameters, Parameter: kind.Once[len(kind.Once)-1], Users: users}
}

// usersWith returns the ids of the living Capacities of an agent, of these kinds, that were requested
// with these parameters among theirs. The first request that the registry has of one decides:
// its creation, or after an import what main had; a change cannot change what these name. One
// whose requests have none, as an import records it when GitLab lost its creation, can name
// anything: it counts. The one being created has no request yet, and does not.
func usersWith(ctx context.Context, db querier, agentID string, kinds []string, with capacity.Parameters) ([]string, error) {
	found, err := collect[struct{ Kind, Name string }](ctx, db, `
		SELECT c.kind, c.name FROM capacity c
		 WHERE c.kind = ANY($1) AND c.agent_id = $2 AND c.ended_at IS NULL
		   AND EXISTS (SELECT FROM request r WHERE r.capacity_uid = c.uid)
		   AND coalesce((SELECT r.parameters FROM request r WHERE r.capacity_uid = c.uid AND r.parameters IS NOT NULL
		                  ORDER BY r.created_at LIMIT 1) @> $3::jsonb, true)
		 ORDER BY c.kind, c.name`, kinds, agentID, with)
	ids := make([]string, len(found))
	for i := range found {
		ids[i] = capacity.ID(found[i].Kind, found[i].Name)
	}
	return ids, err
}

func (a *Acceptance) insert(ctx context.Context, tx pgx.Tx, uid string) (*Request, error) {
	id := newID(requestPrefix)
	// The clock and not the start of the transaction, which may have waited since. The rest of the
	// row, as who asks and when, is PostgreSQL's: the server's role may not write it.
	_, err := tx.Exec(ctx, `
		INSERT INTO request (id, capacity_uid, agent_id, actor_id, action, parameters, previous_parameters, policy_version,
		                     correlation_id, key_digest, fingerprint, status, project_id, branch, attempts, lease_until, settings)
		VALUES ($1, $2, $3, $3, $4, $5, $6, $7, $8, $9, $10, 'queued', $11, $12, 1, clock_timestamp() + $13::interval, $14)`,
		id, uid, a.Agent.ID, a.Action, a.Parameters, a.Previous, a.Agent.PolicyVersion, a.CorrelationID, a.Keys[0], a.Fingerprint,
		a.ProjectID, "a2p/"+a.Kind+"/"+a.Name+"/"+id, lease, a.Settings)
	if err != nil {
		return nil, err
	}
	r, err := firstRequest(ctx, tx, "WHERE r.id = $1", id)
	if err != nil {
		return nil, err
	}
	err = r.accepted(ctx, tx)
	if err == nil && r.Action == capacity.Create {
		err = r.project(ctx, tx, capacity.Open)
	}
	return r, err
}

func (r *Request) accepted(ctx context.Context, tx pgx.Tx) error {
	return r.recorded(ctx, tx, act{eventType: RequestAccepted, category: intent, to: Queued, data: struct {
		Kind          string              `json:"kind"`
		Name          string              `json:"name"`
		Action        string              `json:"action"`
		Parameters    capacity.Parameters `json:"parameters"`
		Previous      capacity.Parameters `json:"previous_parameters"`
		PolicyVersion int                 `json:"policy_version,omitempty"`
	}{r.Kind, r.Name, r.Action, r.Parameters, r.PreviousParameters, r.PolicyVersion}})
}

// ReleaseCapacity records a release in the name of the administrator who is connected, for a server
// to deliver, whatever the state of the owner. It says the id of the request.
func ReleaseCapacity(ctx context.Context, pool *pgxpool.Pool, id string) (request string, err error) {
	k, name := capacity.ParseID(id)
	if k == nil {
		return "", fmt.Errorf("%q is not the id of a Capacity", id)
	}
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		defer clearWay(ctx, pool, tx.Conn())()
		var administrator string
		if err := tx.QueryRow(ctx, "SELECT session_user").Scan(&administrator); err != nil {
			return err
		}
		if !capacity.ValidAdministrator(administrator) {
			return fmt.Errorf("the login %q cannot be the author of a commit: use one of letters, digits, '_', '.' and '-'", administrator)
		}
		// The lock of the owner, then the Capacity, as a server takes them: a release and an
		// attachment that names the Capacity cannot both pass.
		var owner string
		switch err := tx.QueryRow(ctx, "SELECT agent_id FROM capacity WHERE kind = $1 AND name = $2 AND ended_at IS NULL", k.Name, name).Scan(&owner); {
		case errors.Is(err, pgx.ErrNoRows):
			return fmt.Errorf("there is no living Capacity %s", id)
		case err != nil:
			return err
		}
		if err := lock(ctx, tx, owner); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "SELECT FROM capacity WHERE kind = $1 AND name = $2 AND ended_at IS NULL FOR NO KEY UPDATE", k.Name, name); err != nil {
			return err
		}
		last, err := latest(ctx, tx, k.Name, name)
		if err != nil {
			return err
		}
		if last == nil || last.AgentID != owner {
			return fmt.Errorf("there is no living Capacity %s of the agent %s any more: it changed meanwhile", id, owner)
		}
		if last.isOpen() {
			return fmt.Errorf("%s has an open request, %q, to %s it, merge request %d (0: none yet). This is what the registry knows: GitLab was not asked", id, last.ID, last.Action, last.MergeRequest)
		}
		users, err := usersWith(ctx, tx, owner, capacity.Connecting(), capacity.NamedBy(k.Name, name))
		if err != nil {
			return err
		}
		if len(users) > 0 {
			return fmt.Errorf("%s is in use: these Capacities of its agent name it: %s. Release them first. This is what the registry knows: GitLab was not asked",
				id, strings.Join(users, ", "))
		}
		request = newID(requestPrefix)
		if _, err := tx.Exec(ctx, `
			INSERT INTO request (id, capacity_uid, agent_id, actor_type, actor_id, action, previous_parameters, settings, status, branch)
			SELECT $1, $2, $3, 'administrator', session_user, 'release', main.parameters, main.settings, 'queued', $4
			  FROM (SELECT) one LEFT JOIN (SELECT parameters, settings FROM request WHERE capacity_uid = $2 AND status IN ('merged', 'succeeded', 'failed')
			        AND action <> 'release' ORDER BY decided_at DESC LIMIT 1) main ON true`,
			request, last.CapacityUID, last.AgentID, "a2p/"+k.Name+"/"+name+"/"+request); err != nil {
			return err
		}
		r, err := firstRequest(ctx, tx, "WHERE r.id = $1", request)
		if err != nil {
			return err
		}
		return r.accepted(ctx, tx)
	})
	return request, err
}

// lease is how long an attempt has the request for itself. Its work must end well before.
const lease = 60 * time.Second

// Lease takes a queued request for one attempt to deliver it, or returns nil when there is none to
// take: with an id that one, as soon as nobody has it, otherwise the one that is due first. Only
// those of this project are taken, and those without one, which get it, and only when the program can read
// the Capacity.
func Lease(ctx context.Context, pool *pgxpool.Pool, projectID int64, id string, ways capacity.Ways) (*Request, error) {
	taken, err := collect[Request](ctx, pool, `
		UPDATE request r SET lease_until = now() + $3::interval, attempts = r.attempts + 1, project_id = $1, updated_at = now()
		  FROM capacity c, agent a
		 WHERE c.uid = r.capacity_uid AND a.id = r.agent_id AND r.id = (
		       SELECT q.id FROM request q JOIN capacity c ON c.uid = q.capacity_uid
		        WHERE q.status = 'queued' AND `+readable(4)+`
		          AND q.attempts < 1000000000 AND (q.project_id = $1 OR q.project_id IS NULL)
		          AND (q.lease_until IS NULL OR q.lease_until <= now())
		          AND (q.id = $2 OR $2 = '' AND (q.next_attempt_at IS NULL OR q.next_attempt_at <= now()))
		        ORDER BY coalesce(q.next_attempt_at, q.created_at) LIMIT 1 FOR UPDATE OF q SKIP LOCKED)
		RETURNING `+requestColumns, projectID, id, lease, ways)
	if err != nil || len(taken) == 0 {
		return nil, err
	}
	return &taken[0], nil
}

// RecordCommit records that the branch of a leased request has its commit.
func RecordCommit(ctx context.Context, pool *pgxpool.Pool, leased *Request, sha string) error {
	return withLease(ctx, pool, leased, func(tx pgx.Tx, r *Request) error {
		if r.CommitSHA == sha {
			return nil
		}
		if _, err := tx.Exec(ctx, "UPDATE request SET commit_sha = $2, updated_at = now() WHERE id = $1", r.ID, sha); err != nil {
			return err
		}
		return r.recorded(ctx, tx, act{eventType: RequestBranchCreated, category: gitlabWrite, data: details{Branch: r.Branch, Commit: sha}})
	})
}

// RetryLater ends the lease of an attempt that failed, and sets the next one after 5, 10, 20, 40,
// then 60 seconds. refused says that GitLab refused the merge request, which is counted.
func RetryLater(ctx context.Context, pool *pgxpool.Pool, leased *Request, errorClass string, refused bool) error {
	return withLease(ctx, pool, leased, func(tx pgx.Tx, r *Request) error {
		_, err := tx.Exec(ctx, `
			UPDATE request SET lease_until = NULL, last_error = $2, updated_at = now(),
			       next_attempt_at = now() + least(60, 5 * 2 ^ least(attempts - 1, 4)) * interval '1 second',
			       refusals = refusals + $3::boolean::integer, refused_since = CASE WHEN $3 THEN coalesce(refused_since, now()) ELSE refused_since END
			 WHERE id = $1`, r.ID, errorClass, refused)
		if err != nil || r.LastError == errorClass {
			return err
		}
		return r.recorded(ctx, tx, act{eventType: RequestDeliveryFailed, category: gitlabWrite, errorClass: errorClass, data: details{Branch: r.Branch, Commit: r.CommitSHA}})
	})
}

// GiveUp ends a leased request that GitLab refused for good, which frees its key and its Capacity.
func GiveUp(ctx context.Context, pool *pgxpool.Pool, leased *Request, reason string) error {
	return withLease(ctx, pool, leased, func(tx pgx.Tx, r *Request) error {
		_, err := tx.Exec(ctx, `
			UPDATE request SET status = 'not_submitted', reason = $2, lease_until = NULL, next_attempt_at = NULL, updated_at = now()
			 WHERE id = $1`, r.ID, reason)
		if err != nil {
			return err
		}
		if err := r.recorded(ctx, tx, act{eventType: RequestNotSubmitted, category: lifecycle, from: r.Status, to: NotSubmitted, data: details{Branch: r.Branch, Commit: r.CommitSHA, Reason: reason}}); err != nil {
			return err
		}
		return r.neverWas(ctx, tx, NotSubmitted)
	})
}

// RecordDelivery records the merge request of a leased request, and its state when it was decided
// already. It returns the request as it is then. It is no error when the follower was first.
func RecordDelivery(ctx context.Context, pool *pgxpool.Pool, leased *Request, m MergeRequest) (*Request, error) {
	var r *Request
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) (err error) {
		if r, err = lockRequest(ctx, tx, leased.ID); err != nil {
			return err
		}
		if r.Attempts != leased.Attempts {
			return ErrLeaseLost
		}
		if _, err = r.follow(ctx, tx, &m); err != nil {
			return err
		}
		r, err = firstRequest(ctx, tx, "WHERE r.id = $1", leased.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return r, nil
}

func withLease(ctx context.Context, pool *pgxpool.Pool, leased *Request, f func(pgx.Tx, *Request) error) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		r, err := lockRequest(ctx, tx, leased.ID)
		if err != nil {
			return err
		}
		if r.Attempts != leased.Attempts || r.Status != Queued {
			return ErrLeaseLost
		}
		return f(tx, r)
	})
}

// MergeRequest is what GitLab says of the merge request of a branch: of the one that counts, when
// it has several.
type MergeRequest struct {
	Branch      string
	Number      int // 0 when only its commit is known, from main, or when it is gone
	URL         string
	SubmittedAt time.Time
	State       capacity.ChangeState
	UpdatedAt   time.Time // zero when GitLab has no merge request to say it
	DecidedAt   time.Time // zero when unknown, and so are the next two when empty
	DecidedBy   string
	MergedSHA   string // the commit on main
	Reason      string // why it counts as closed, when nobody closed it
}

// Unsettled is a merge request that could not be recorded as it is, for the log.
type Unsettled struct {
	MergeRequest
	Known bool // false: no request has this branch; true: another request or agent took its place
}

// FollowFrom returns the time from which the merge requests of a project are still to be read. The
// first time it is by the clock of the database, and that of GitLab can be behind: hence the hour.
func FollowFrom(ctx context.Context, pool *pgxpool.Pool, projectID int64) (time.Time, error) {
	var since time.Time
	err := pool.QueryRow(ctx, `
		SELECT coalesce((SELECT since FROM follower WHERE project_id = $1),
		       coalesce((SELECT min(r.created_at) FROM request r WHERE r.project_id = $1 AND `+requestIsOpen+`), now()) - interval '1 hour')`,
		projectID).Scan(&since)
	return since, err
}

// RecordDecisions records what GitLab says of merge requests, in this order, all or none. An older
// answer than the one recorded changes nothing. next is where to follow from after them; the place
// never goes back, and zero leaves it.
func RecordDecisions(ctx context.Context, pool *pgxpool.Pool, projectID int64, next time.Time, seen ...MergeRequest) ([]Unsettled, error) {
	var unsettled []Unsettled
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		// One at a time: two pages in another order would wait for each other.
		if err := lock(ctx, tx, fmt.Sprint("project ", projectID)); err != nil {
			return err
		}
		for _, m := range seen {
			found, err := firstRequest(ctx, tx, "WHERE r.project_id = $1 AND r.branch = $2 ORDER BY r.created_at DESC", projectID, m.Branch)
			if err != nil {
				return err
			}
			if found == nil {
				unsettled = append(unsettled, Unsettled{m, false})
				continue
			}
			r, err := lockRequest(ctx, tx, found.ID)
			if err != nil {
				return err
			}
			conflict, err := r.follow(ctx, tx, &m)
			if err != nil {
				return err
			}
			if conflict {
				unsettled = append(unsettled, Unsettled{m, true})
			}
		}
		if next.IsZero() {
			return nil
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO follower (project_id, since) VALUES ($1, $2)
			ON CONFLICT (project_id) DO UPDATE SET since = greatest(follower.since, excluded.since)`, projectID, next)
		return err
	})
	if err != nil {
		return nil, err
	}
	return unsettled, nil
}

// details are those of an event about GitLab.
type details struct {
	Branch       string `json:"branch,omitempty"`
	Commit       string `json:"commit,omitempty"`
	MergeRequest int    `json:"merge_request,omitempty"`
	URL          string `json:"url,omitempty"`
	Reason       string `json:"reason,omitempty"`
}

// follow records what GitLab says of the merge request of a locked request, and what follows of a
// merge for its Capacity.
func (r *Request) follow(ctx context.Context, tx pgx.Tx, m *MergeRequest) (conflict bool, err error) {
	before := r.Status
	if conflict, err = r.decide(ctx, tx, m); err != nil || r.Status != Merged || before == Merged {
		return conflict, err
	}
	return conflict, r.projectMerge(ctx, tx)
}

// decide brings a locked request to what GitLab says of its merge request, and says whether
// something else has its place.
func (r *Request) decide(ctx context.Context, tx pgx.Tx, m *MergeRequest) (conflict bool, err error) {
	known := r.GitLabUpdatedAt != nil && !m.UpdatedAt.IsZero()
	if known && m.UpdatedAt.Before(*r.GitLabUpdatedAt) {
		return false, nil
	}
	again := known && m.UpdatedAt.Equal(*r.GitLabUpdatedAt)
	// The time also when the state is the same: an answer from between two changes can still come.
	_, err = tx.Exec(ctx, `
		UPDATE request SET gitlab_updated_at = coalesce($2, gitlab_updated_at), merge_request = coalesce(merge_request, NULLIF($3, 0)),
		       merge_request_url = coalesce(merge_request_url, NULLIF($4, '')), submitted_at = coalesce(submitted_at, $5)
		 WHERE id = $1`, r.ID, orNull(m.UpdatedAt), m.Number, m.URL, orNull(m.SubmittedAt))
	if err != nil {
		return false, err
	}
	about := details{Branch: r.Branch, MergeRequest: m.Number, URL: m.URL, Reason: m.Reason}

	if r.Status == Queued && m.Number != 0 {
		if err := r.move(ctx, tx, Submitted, act{eventType: RequestSubmitted, category: gitlabWrite, data: about}); err != nil {
			return false, err
		}
	}
	switch {
	case r.Status == Rejected && m.State != capacity.Closed:
		if err := r.takePlace(ctx, tx, m); err != nil {
			return false, err
		}
		if conflict, err = r.reopen(ctx, tx, about); err != nil {
			return false, err
		}
	case r.Status == NotSubmitted && m.State != capacity.Closed:
		conflict = true
	}
	if conflict {
		if again {
			conflict = false // said before
		} else if err := r.recorded(ctx, tx, act{eventType: RequestConflict, category: gitlabObservation, data: about}); err != nil {
			return false, err
		}
	}

	switch {
	case m.State == capacity.Merged && (r.Status == Queued || r.Status == Submitted || r.Status == Rejected):
		about.Commit = m.MergedSHA
		if err := r.decided(ctx, tx, Merged, m, act{eventType: RequestMerged, category: gitlabObservation, data: about}); err != nil {
			return false, err
		}
		return conflict, r.supersede(ctx, tx)
	case m.State == capacity.Closed && r.Status == Submitted:
		if err := r.decided(ctx, tx, Rejected, m, act{eventType: RequestRejected, category: gitlabObservation, data: about}); err != nil {
			return false, err
		}
		return false, r.neverWas(ctx, tx, Rejected)
	}
	return conflict, nil
}

func (r *Request) decided(ctx context.Context, tx pgx.Tx, status string, m *MergeRequest, e act) error {
	_, err := tx.Exec(ctx, `
		UPDATE request SET decided_at = coalesce($2, now()), decided_by = NULLIF($3, ''), merged_sha = NULLIF($4, ''), reason = NULLIF($5, '')
		 WHERE id = $1`, r.ID, orNull(m.DecidedAt), m.DecidedBy, m.MergedSHA, m.Reason)
	if err != nil {
		return err
	}
	e.user = m.DecidedBy
	return r.move(ctx, tx, status, e)
}

// move changes the state, which ends a lease and makes the Capacity due to be observed: also one that
// was released, when the merge of its release is recorded after its end.
func (r *Request) move(ctx context.Context, tx pgx.Tx, status string, e act) error {
	_, err := tx.Exec(ctx, "UPDATE request SET status = $2, lease_until = NULL, next_attempt_at = NULL, last_error = NULL, updated_at = now() WHERE id = $1", r.ID, status)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE capacity SET next_observation_at = now() WHERE uid = $1 AND (ended_at IS NULL OR phase = 'released' AND reason <> $2)", r.CapacityUID, placeTaken); err != nil {
		return err
	}
	e.from, e.to = r.Status, status
	r.Status = status
	if err := r.recorded(ctx, tx, e); err != nil || r.Action != capacity.Create {
		return err
	}
	switch {
	case status == Rejected:
		return r.project(ctx, tx, capacity.Closed)
	case status == Submitted && e.from == Rejected:
		return r.project(ctx, tx, capacity.Open)
	}
	return nil
}

// reopen makes a rejected request the open one again, and its Capacity a living one. When another
// request or another Capacity has the place, which the indexes tell, nothing changes.
func (r *Request) reopen(ctx context.Context, tx pgx.Tx, about details) (conflict bool, err error) {
	before := *r
	err = pgx.BeginFunc(ctx, tx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE request SET decided_at = NULL, decided_by = NULL, reason = NULL WHERE id = $1", r.ID); err != nil {
			return err
		}
		// GitLab does not say who.
		if err := r.move(ctx, tx, Submitted, act{eventType: RequestReopened, category: gitlabObservation, user: "unknown", data: about}); err != nil {
			return err
		}
		ended, err := tx.Exec(ctx, "UPDATE capacity SET ended_at = NULL, next_observation_at = now() WHERE uid = $1 AND ended_at IS NOT NULL", r.CapacityUID)
		if err != nil || ended.RowsAffected() == 0 {
			return err
		}
		return r.recorded(ctx, tx, act{eventType: CapacityRevived, category: lifecycle, from: "ended", to: "living"})
	})
	if violates(err, "capacity_living", "request_open") {
		*r = before
		return true, nil
	}
	return false, err
}

// takePlace ends another Capacity that has the name of a creation that was opened again, when that
// one was released, or when GitLab merged the creation after anything of that one: there was no file
// on main any more.
func (r *Request) takePlace(ctx context.Context, tx pgx.Tx, m *MergeRequest) error {
	if r.Action != capacity.Create || r.EndedAt == nil {
		return nil
	}
	if _, err := tx.Exec(ctx, "SELECT FROM capacity WHERE kind = $1 AND name = $2 AND ended_at IS NULL FOR NO KEY UPDATE", r.Kind, r.Name); err != nil {
		return err
	}
	last, err := firstRequest(ctx, tx, `
		WHERE c.kind = $1 AND c.name = $2 AND c.ended_at IS NULL AND r.status IN ('merged', 'succeeded', 'failed')
		ORDER BY r.decided_at DESC`, r.Kind, r.Name)
	if err != nil || last == nil {
		return err
	}
	order := 0 // unknown. That of what was merged without a merge request is when the commit was made.
	if m.State == capacity.Merged && !m.DecidedAt.IsZero() && last.DecidedAt != nil {
		order = m.DecidedAt.Compare(*last.DecidedAt)
	}
	if order > 0 || last.Action == capacity.Release {
		return last.end(ctx, tx, placeTaken)
	}
	return nil
}

// neverWas ends the Capacity of a creation that did not get to main. The name goes back to the one
// that was merged last, if that was not a release: its file can be on main.
func (r *Request) neverWas(ctx context.Context, tx pgx.Tx, reason string) error {
	if r.Action != capacity.Create {
		return nil
	}
	if reason == NotSubmitted { // as if nobody had asked for it
		if _, err := tx.Exec(ctx, "UPDATE capacity SET phase = NULL, reason = NULL WHERE uid = $1", r.CapacityUID); err != nil {
			return err
		}
	}
	if err := r.end(ctx, tx, reason); err != nil {
		return err
	}
	merged, err := firstRequest(ctx, tx, `
		WHERE c.kind = $1 AND c.name = $2 AND r.status IN ('merged', 'succeeded', 'failed')
		ORDER BY r.decided_at DESC`, r.Kind, r.Name)
	if err != nil || merged == nil || merged.Action == capacity.Release || merged.EndedAt == nil {
		return err
	}
	if err := merged.revive(ctx, tx); err != nil {
		return err
	}
	return merged.recorded(ctx, tx, act{eventType: CapacityRevived, category: lifecycle, from: "ended", to: "living"})
}

// revive makes the Capacity of a request a living one again. What was seen of it is from before its
// end.
func (r *Request) revive(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `
		UPDATE capacity SET ended_at = NULL, phase = 'unknown', reason = $2, observation = NULL, observed_at = NULL, next_observation_at = now()
		 WHERE uid = $1`, r.CapacityUID, NotObserved)
	return err
}

// supersede marks the requests of the Capacity after which another one was merged.
func (r *Request) supersede(ctx context.Context, tx pgx.Tx) error {
	earlier, err := requests(ctx, tx, `
		WHERE r.capacity_uid = $1 AND r.status IN ('merged', 'failed') AND EXISTS (
		      SELECT FROM request later
		       WHERE later.capacity_uid = $1 AND later.status IN ('merged', 'succeeded', 'failed', 'superseded')
		         AND (later.decided_at, later.created_at) > (r.decided_at, r.created_at))`, r.CapacityUID)
	if err != nil {
		return err
	}
	for i := range earlier {
		if err := earlier[i].move(ctx, tx, Superseded, act{eventType: RequestSuperseded, category: lifecycle}); err != nil {
			return err
		}
	}
	return nil
}

// nameFree is the reason of an end that no observation saw: whoever asked for the name next looked,
// and found nothing left.
const nameFree = "name_free"

// end ends the Capacity of a request, which frees its name. It is not observed any more, unless its
// phase does not say yet how it ended.
func (r *Request) end(ctx context.Context, tx pgx.Tx, reason string) error {
	if _, err := tx.Exec(ctx, `
		UPDATE capacity SET ended_at = now(), observation_lease_until = NULL, next_observation_at = CASE WHEN $2 THEN now() END
		 WHERE uid = $1`, r.CapacityUID, reason == nameFree); err != nil {
		return err
	}
	switch reason {
	case placeTaken:
		if err := r.losePlace(ctx, tx); err != nil {
			return err
		}
	case nameFree:
		if err := r.leaveName(ctx, tx); err != nil {
			return err
		}
	}
	return r.recorded(ctx, tx, act{eventType: CapacityEnded, category: lifecycle, from: "living", to: "ended", data: details{Reason: reason}})
}

func (r *Request) isOpen() bool { return r.Status == Queued || r.Status == Submitted }

// lockRequest reads a request that nobody else can change until the end of the transaction. The
// Capacity comes first, everywhere, so that two transactions cannot wait for each other.
func lockRequest(ctx context.Context, tx pgx.Tx, id string) (*Request, error) {
	if _, err := tx.Exec(ctx, "SELECT FROM capacity WHERE uid = (SELECT capacity_uid FROM request WHERE id = $1) FOR NO KEY UPDATE", id); err != nil {
		return nil, err
	}
	found, err := requests(ctx, tx, "WHERE r.id = $1 FOR NO KEY UPDATE OF r", id)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, fmt.Errorf("there is no request %q", id)
	}
	return &found[0], nil
}

// lock makes the transactions that name the same thing wait for each other. Any login can take
// it, and keep it: an administrator who needs it, as for a release, which must not cross an
// attachment, ends the connections of the server's role that are in the way (clearWay).
func lock(ctx context.Context, tx pgx.Tx, name string) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", name)
	return err
}

func violates(err error, constraints ...string) bool {
	refused, ok := errors.AsType[*pgconn.PgError](err)
	return ok && slices.Contains(constraints, refused.ConstraintName)
}

// orNull returns nil for a time that is not known.
func orNull(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}
