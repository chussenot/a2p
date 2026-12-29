package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/chussenot/a2p/internal/capacity"
)

// place is what the name of a placement stands for since its first Capacity.
type place struct{ Name, Provider, Cluster, Account, Region string }

// is fails when a configuration gives the name to another place.
func (p place) is(declared capacity.Placement) error {
	if p == (place{declared.Name, declared.Provider, declared.Cluster, declared.Account, declared.Region}) {
		return nil
	}
	return fmt.Errorf("the name of the placement %s stands for %s, for ever: another place needs another name", p.Name, p)
}

func (p place) String() string {
	said := "the provider " + p.Provider
	if p.Account != "" {
		said += fmt.Sprintf(", account %s, region %s", p.Account, p.Region)
	}
	if p.Cluster != "" {
		said += ", cluster " + p.Cluster
	}
	return said
}

// CheckPlacements fails when the name of a placement that was ever used stands for another place in the
// configuration.
func CheckPlacements(ctx context.Context, pool *pgxpool.Pool, declared map[string]capacity.Placement) error {
	used, err := collect[place](ctx, pool, "SELECT name, provider, cluster, account, region FROM placement ORDER BY name")
	faults := []error{err}
	for _, p := range used {
		if d, ok := declared[p.Name]; ok {
			faults = append(faults, p.is(d))
		}
	}
	return errors.Join(faults...)
}

// use records what a placement is, with the first Capacity in it, and fails when it is another place by now:
// a server with another configuration can have been first.
func use(ctx context.Context, tx pgx.Tx, p capacity.Placement) error {
	if _, err := tx.Exec(ctx, "INSERT INTO placement (name, provider, cluster, account, region) VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING", p.Name, p.Provider, p.Cluster, p.Account, p.Region); err != nil {
		return err
	}
	used, err := collect[place](ctx, tx, "SELECT name, provider, cluster, account, region FROM placement WHERE name = $1", p.Name)
	if err != nil {
		return err
	}
	return used[0].is(p)
}
