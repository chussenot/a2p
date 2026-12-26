package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// CatalogPage returns the living Capacities of every agent that come after the one of this kind
// and name, in the order of kind, then name, limit of them at most, each with its latest request alone. It
// is for the transaction of a reader (AsReader), whose snapshot makes the page one selection.
// A request that was never submitted counts as never made, as for its owner.
func CatalogPage(ctx context.Context, tx pgx.Tx, afterKind, afterName string, limit int) ([]Observed, error) {
	// shortcut: sorted for each page, since the index capacity_living has the collation of the
	// database; an index with "C" when the living Capacities are tens of thousands.
	living, err := collect[Observed](ctx, tx, "SELECT "+observedColumns+` FROM capacity c JOIN agent a ON a.id = c.agent_id
		WHERE c.ended_at IS NULL AND (c.kind COLLATE "C", c.name COLLATE "C") > ($1, $2)
		ORDER BY c.kind COLLATE "C", c.name COLLATE "C" LIMIT $3`, afterKind, afterName, limit)
	if err != nil || len(living) == 0 {
		return nil, err
	}
	of, uids := map[string]*Observed{}, make([]string, len(living))
	for i := range living {
		of[living[i].UID], uids[i] = &living[i], living[i].UID
	}
	// Not all of them, which are as many as were ever made.
	all, err := requests(ctx, tx, `WHERE r.id IN (SELECT DISTINCT ON (r.capacity_uid) r.id FROM request r
		WHERE r.capacity_uid = ANY($1) AND r.status <> 'not_submitted' ORDER BY r.capacity_uid, `+latestFirst+")", uids)
	for _, r := range all {
		of[r.CapacityUID].Requests = append(of[r.CapacityUID].Requests, r)
	}
	return living, err
}
