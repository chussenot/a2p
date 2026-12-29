package store

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Figures count what the registry has, with the name of no agent and of no Capacity. An age is in seconds.
type Figures struct {
	Phases []struct {
		Kind, Module, Placement, Phase string
		Capacities                     int
		Oldest                         float64
	}
	// Seen is how old the oldest observation of a module is.
	Seen []struct {
		Module string
		Age    float64
	}
	// Evidence is how old the oldest word of an engine is, where a2p reads no other.
	Evidence []struct {
		Module, Placement string
		Age               float64
	}
	// Waiting are the accepted requests that GitLab does not have yet.
	Waiting     int
	LongestWait float64
	// Password is how long that of the login is still valid, nil when it does not end.
	Password *float64
}

// ReadFigures reads them as they were at one time.
func ReadFigures(ctx context.Context, pool *pgxpool.Pool) (*Figures, error) {
	var f Figures
	err := snapshot(ctx, pool, func(tx pgx.Tx) error {
		const living = " FROM capacity c WHERE c.ended_at IS NULL "
		// From the events: phase_since begins again with another reason, and one that changes its reason for ever is stuck too.
		if err := into(ctx, tx, &f.Phases, "SELECT c.kind, "+madeBy+" AS module, c.placement, coalesce(c.phase, 'unknown') AS phase, count(*) AS capacities, "+
			`extract(epoch FROM now() - min(coalesce((SELECT e.at FROM event e WHERE e.capacity_uid = c.uid AND e.type = '`+CapacityPhaseChanged+`'
				AND e.new_state = c.phase AND e.previous_state IS DISTINCT FROM e.new_state ORDER BY e.id DESC LIMIT 1), c.created_at)))::float8 AS oldest`+
			living+"GROUP BY 1, 2, 3, 4 ORDER BY 1, 2, 3, 4"); err != nil {
			return err
		}
		if err := into(ctx, tx, &f.Seen, "SELECT "+madeBy+" AS module, extract(epoch FROM now() - min(coalesce(c.observed_at, c.created_at)))::float8 AS age"+
			living+"AND c.next_observation_at IS NOT NULL GROUP BY 1 ORDER BY 1"); err != nil {
			return err
		}
		if err := into(ctx, tx, &f.Evidence, "SELECT "+madeBy+" AS module, c.placement, extract(epoch FROM now() - min((c.observation ->> 'evidence_at')::timestamptz))::float8 AS age"+
			living+"AND c.observation ->> 'evidence_at' IS NOT NULL GROUP BY 1, 2 ORDER BY 1, 2"); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "SELECT count(*), coalesce(extract(epoch FROM now() - min(created_at)), 0)::float8 FROM request WHERE status = 'queued'").
			Scan(&f.Waiting, &f.LongestWait); err != nil {
			return err
		}
		return tx.QueryRow(ctx, "SELECT (SELECT extract(epoch FROM rolvaliduntil - now())::float8 FROM pg_roles WHERE rolname = session_user AND isfinite(rolvaliduntil))").Scan(&f.Password)
	})
	return &f, err
}

func into[T any](ctx context.Context, db querier, rows *[]T, sql string) (err error) {
	*rows, err = collect[T](ctx, db, sql)
	return err
}
