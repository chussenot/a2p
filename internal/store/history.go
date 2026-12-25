package store

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

// AgentHistory returns the latest 100 requests of this agent for its Capacities of this name, and
// their events with an id below before, limit of them: both the newest first. It has nothing of
// another agent that had the name, nor what administrators did.
func AgentHistory(ctx context.Context, pool *pgxpool.Pool, agentID, kind, name string, before int64, limit int) ([]Request, []Event, error) {
	asked, err := requests(ctx, pool, "WHERE c.agent_id = $1 AND c.kind = $2 AND c.name = $3 ORDER BY r.created_at DESC, r.id LIMIT 100", agentID, kind, name)
	if err != nil {
		return nil, nil, err
	}
	events, err := collect[Event](ctx, pool, "SELECT "+eventColumns+` FROM event
		WHERE capacity_uid = ANY (ARRAY(SELECT uid FROM capacity WHERE agent_id = $1 AND kind = $2 AND name = $3))
		  AND category <> 'administration' AND id < $4 ORDER BY id DESC LIMIT $5`, agentID, kind, name, before, limit)
	return asked, events, err
}
