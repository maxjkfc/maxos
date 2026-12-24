package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/maxjkfc/maxos/app/finance/adapter/out/persistence/postgres/dbgen"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
	pkgpostgres "github.com/maxjkfc/maxos/pkg/postgres"
)

// PriceRepo keeps the prices that the sources gave, on the fin_price table: it is the store
// of the history that keeps them (adapter/out/rate.Store), which cmd binds it to.
type PriceRepo struct{ q *dbgen.Queries }

// NewPriceRepo returns a repo that reads and writes through pool.
func NewPriceRepo(pool *pgxpool.Pool) *PriceRepo {
	return &PriceRepo{q: dbgen.New(pkgpostgres.NewDB(pool))}
}

// Keep stores the prices of the instrument of that code, each in place of that of the same
// day, of which there may be one. An instrument that there is none of keeps nothing.
func (r *PriceRepo) Keep(ctx context.Context, code string, prices []rate.Rate) error {
	if len(prices) == 0 {
		return nil
	}
	days, values := make([]time.Time, len(prices)), make([]string, len(prices))
	for i, p := range prices {
		days[i], values[i] = p.On, p.Value.String()
	}
	return r.q.UpsertPrices(ctx, dbgen.UpsertPricesParams{Days: days, Prices: values, Code: code})
}

// Kept returns what was stored of the days from the first to the last, oldest first.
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
