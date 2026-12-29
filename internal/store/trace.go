package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/chussenot/a2p/internal/upstream"
)

// timed counts each statement and each new connection.
type timed struct{}

type beganKey struct{}

func (timed) began(ctx context.Context) context.Context {
	return context.WithValue(ctx, beganKey{}, time.Now())
}

func (timed) ended(ctx context.Context, err error) {
	if _, answered := errors.AsType[*pgconn.PgError](err); answered {
		err = upstream.ErrRefused
	} else if err != nil {
		err = upstream.ErrUnavailable
	}
	if began, ok := ctx.Value(beganKey{}).(time.Time); ok {
		upstream.Observe("database", began, err)
	}
}

func (t timed) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	return t.began(ctx)
}

func (t timed) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryEndData) {
	t.ended(ctx, d.Err)
}

func (t timed) TraceConnectStart(ctx context.Context, _ pgx.TraceConnectStartData) context.Context {
	return t.began(ctx)
}

func (t timed) TraceConnectEnd(ctx context.Context, d pgx.TraceConnectEndData) { t.ended(ctx, d.Err) }
