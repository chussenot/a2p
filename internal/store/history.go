package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/chussenot/a2p/internal/capacity"
)

// agentEvents takes each Capacity by itself: with an array PostgreSQL may read everybody's events, the newest first.
const agentEvents = `SELECT e.* FROM capacity c CROSS JOIN LATERAL (
		SELECT ` + eventColumns + ` FROM event WHERE capacity_uid = c.uid AND category <> 'administration' AND id < $4 ORDER BY id DESC LIMIT $5) e
	WHERE c.agent_id = $1 AND c.kind = $2 AND c.name = $3 ORDER BY e.id DESC LIMIT $5`

// AgentHistory returns the latest 100 requests of this agent for its Capacities of this name, and
// their events with an id below before, limit of them: both the newest first. It has nothing of
// another agent that had the name, nor what administrators did.
func AgentHistory(ctx context.Context, pool *pgxpool.Pool, agentID, kind, name string, before int64, limit int) ([]Request, []Event, error) {
	asked, err := requests(ctx, pool, "WHERE c.agent_id = $1 AND c.kind = $2 AND c.name = $3 ORDER BY r.created_at DESC, r.id LIMIT 100", agentID, kind, name)
	if err != nil || len(asked) == 0 {
		return nil, nil, err
	}
	events, err := collect[Event](ctx, pool, agentEvents, agentID, kind, name, before, limit)
	return asked, events, err
}

// CapacityRecord is a Capacity as it was last seen, for an administrator.
type CapacityRecord struct {
	ID          string     `json:"id"`
	UID         string     `json:"uid"`
	Module      string     `json:"module"` // that made it, and in which format
	Format      int        `json:"format"`
	Placement   string     `json:"placement"`
	Agent       string     `json:"agent"` // as it is now, like the rest of it
	AgentID     string     `json:"agent_id"`
	AgentOwner  string     `json:"agent_owner"`
	AgentStatus string     `json:"agent_status"`
	Phase       string     `json:"phase,omitzero"`
	Reason      string     `json:"reason,omitzero"`
	PhaseSince  *time.Time `json:"phase_since,omitzero"`
	ObservedAt  *time.Time `json:"observed_at,omitzero"`
	OpenRequest string     `json:"open_request,omitzero"`
	CreatedAt   time.Time  `json:"created_at"`
	EndedAt     *time.Time `json:"ended_at,omitzero"`
	Now         time.Time  `json:"-"` // when this was read
	// The oldest first. Only InspectCapacity reads them.
	Requests []RequestRecord `json:"requests,omitzero" db:"-"`
	Events   []Event         `json:"events,omitzero" db:"-"`
}

// RequestRecord is a request with the policy that allowed it, which one of an administrator has not.
type RequestRecord struct {
	Request
	Policy *capacity.Policy `json:"policy,omitzero"`
}

func capacities(ctx context.Context, db querier, conditions string, args ...any) ([]CapacityRecord, error) {
	return collect[CapacityRecord](ctx, db, `
		SELECT c.kind || '.' || c.name AS id, c.uid, `+wayColumns+`, a.name AS agent, a.id AS agent_id, a.owner AS agent_owner, a.status AS agent_status,
		       coalesce(c.phase, '') AS phase, coalesce(c.reason, '') AS reason, c.phase_since, c.observed_at,
		       coalesce((SELECT r.id FROM request r WHERE r.capacity_uid = c.uid AND `+requestIsOpen+`), '') AS open_request,
		       c.created_at, c.ended_at, now() AS now
		  FROM capacity c JOIN agent a ON a.id = c.agent_id
		 WHERE `+conditions+` ORDER BY c.kind COLLATE "C", c.name COLLATE "C", c.created_at, c.uid`, args...)
}

// Capacities returns the living ones, or with all also those that ended, of every agent or of the
// one with this id or name.
func Capacities(ctx context.Context, pool *pgxpool.Pool, agent string, all bool) ([]CapacityRecord, error) {
	return capacities(ctx, pool, "($1 = '' OR a.id = $1 OR a.name = $1) AND ($2 OR c.ended_at IS NULL)", agent, all)
}

// InspectCapacity returns all that is kept of each Capacity that had this id, the oldest first.
func InspectCapacity(ctx context.Context, pool *pgxpool.Pool, id string) (found []CapacityRecord, err error) {
	// One snapshot, so that the parts agree.
	snapshot := pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	err = pgx.BeginTxFunc(ctx, pool, snapshot, func(tx pgx.Tx) error {
		if found, err = capacities(ctx, tx, "c.kind || '.' || c.name = $1", id); err != nil {
			return err
		}
		for i := range found {
			c := &found[i]
			c.Requests, err = collect[RequestRecord](ctx, tx, "SELECT "+requestColumns+", p.document AS policy FROM "+requestTables+`
				LEFT JOIN policy p ON p.agent_id = r.agent_id AND p.version = r.policy_version WHERE r.capacity_uid = $1 ORDER BY r.created_at, r.id`, c.UID)
			if err != nil {
				return err
			}
			if c.Events, err = collect[Event](ctx, tx, "SELECT "+eventColumns+" FROM event WHERE capacity_uid = $1 ORDER BY id", c.UID); err != nil {
				return err
			}
		}
		return nil
	})
	return found, err
}

// EventFilter says which events to read. An empty field leaves none out.
type EventFilter struct {
	Agent    string // its id or its name
	Capacity string // its id, whoever had it
	Request  string
	Type     string
	Since    *time.Time
	Limit    int
}

// Events returns the latest events that pass the filter, the newest last.
func Events(ctx context.Context, pool *pgxpool.Pool, f EventFilter) ([]Event, error) {
	return collect[Event](ctx, pool, "SELECT * FROM (SELECT "+eventColumns+` FROM event
		 WHERE ($1 = '' OR agent_id = (SELECT id FROM agent WHERE id = $1 OR name = $1))
		   AND ($2 = '' OR capacity_uid IN (SELECT uid FROM capacity WHERE kind || '.' || name = $2))
		   AND ($3 = '' OR request_id = $3) AND ($4 = '' OR type = $4) AND ($5::timestamptz IS NULL OR at >= $5)
		 ORDER BY id DESC LIMIT $6) latest ORDER BY id`, f.Agent, f.Capacity, f.Request, f.Type, f.Since, f.Limit)
}
