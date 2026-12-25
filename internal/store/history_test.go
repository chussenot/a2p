package store_test

import (
	"math"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/store"
)

// An agent's page costs what the agent did, not what everybody did.
func TestHistoryReadsOnlyItsOwnEvents(t0 *testing.T) {
	t := newRequestTest(t0)
	t.merged(t.ask(t.alice, capacity.Create, "team-a"), 1)
	t.sql("INSERT INTO capacity (uid, kind, name, agent_id, ended_at) SELECT 'cap-x'||n, 'namespace', 'x'||n, '" + t.bob.ID + "', now() FROM generate_series(1, 100) n")
	t.sql("INSERT INTO event (type, category, actor_type, actor_id, source, capacity_uid) SELECT 'capacity.observed', 'provider_observation', 'server', 'x', 'kubernetes', 'cap-x'||(1 + n % 100) FROM generate_series(1, 50000) n")
	t.sql("ANALYZE")
	rows, err := t.server.Query(t.Context(), "EXPLAIN "+store.AgentEvents, t.alice.ID, "namespace", "team-a", int64(math.MaxInt64), 51)
	if err != nil {
		t.Fatal(err)
	}
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if plan := strings.Join(lines, "\n"); !strings.Contains(plan, "event_capacity") || strings.Contains(plan, "event_pkey") || strings.Contains(plan, "Seq Scan on event") {
		t.Error(plan)
	}
}
