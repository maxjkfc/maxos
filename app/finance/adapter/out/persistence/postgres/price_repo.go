package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/maxjkfc/maxos/app/finance/adapter/out/persistence/postgres/dbgen"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
	pkgpostgres "github.com/maxjkfc/maxos/pkg/postgres"
)

// readOnlyTransaction is what PostgreSQL answers a write with on a connection that may only
// read, as that of `maxos view` is.
const readOnlyTransaction = "25006"

// PriceRepo implements rate.Store on the fin_price table.
type PriceRepo struct{ q *dbgen.Queries }

var _ rate.Store = (*PriceRepo)(nil)

// NewPriceRepo returns a repo that reads and writes through pool.
func NewPriceRepo(pool *pgxpool.Pool) *PriceRepo {
	return &PriceRepo{q: dbgen.New(pkgpostgres.NewDB(pool))}
}

// Keep implements rate.Store. A connection that may only read keeps nothing, and that is no
// failure: the program that may write keeps them.
func (r *PriceRepo) Keep(ctx context.Context, code string, prices []rate.Rate) error {
	if len(prices) == 0 {
		return nil
	}
	days, values := make([]time.Time, len(prices)), make([]string, len(prices))
	for i, p := range prices {
		days[i], values[i] = p.On, p.Value.String()
	}
	err := r.q.UpsertPrices(ctx, dbgen.UpsertPricesParams{Days: days, Prices: values, Code: code})
	if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) && pgErr.Code == readOnlyTransaction {
		return nil
	}
	return err
}

// Kept implements rate.Store.
func (r *PriceRepo) Kept(ctx context.Context, code string, from, to time.Time) ([]rate.Rate, error) {
	rows, err := r.q.ListPrices(ctx, dbgen.ListPricesParams{Code: code, FromDay: from, ToDay: to})
	if err != nil {
		return nil, err
	}
	prices := make([]rate.Rate, len(rows))
	for i, row := range rows {
		prices[i] = rate.Rate{Value: row.Price, On: row.OnDay}
	}
	return prices, nil
}
