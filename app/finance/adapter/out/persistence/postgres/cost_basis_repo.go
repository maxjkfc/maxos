package postgres

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/maxjkfc/maxos/app/finance/adapter/out/persistence/postgres/dbgen"
	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/repo"
	pkgpostgres "github.com/maxjkfc/maxos/pkg/postgres"
)

// CostBasisRepo implements repo.CostBasisRepo on the fin_cost_basis table.
type CostBasisRepo struct{ q *dbgen.Queries }

var _ repo.CostBasisRepo = (*CostBasisRepo)(nil)

// NewCostBasisRepo returns a repo that reads and writes through pool.
func NewCostBasisRepo(pool *pgxpool.Pool) *CostBasisRepo {
	return &CostBasisRepo{q: dbgen.New(pkgpostgres.NewDB(pool))}
}

// Set implements repo.CostBasisRepo.
func (r *CostBasisRepo) Set(ctx context.Context, b model.CostBasis) error {
	return r.q.UpsertCostBasis(ctx, dbgen.UpsertCostBasisParams{InstrumentID: b.InstrumentID, AsOf: b.AsOf, UnitCost: b.UnitCost})
}

// Delete implements repo.CostBasisRepo.
func (r *CostBasisRepo) Delete(ctx context.Context, instrumentID uuid.UUID, asOf time.Time) error {
	n, err := r.q.DeleteCostBasis(ctx, dbgen.DeleteCostBasisParams{InstrumentID: instrumentID, AsOf: asOf})
	if err == nil && n == 0 {
		return model.ErrNotFound
	}
	return err
}

// List implements repo.CostBasisRepo.
func (r *CostBasisRepo) List(ctx context.Context, day time.Time) ([]model.CostBasis, error) {
	rows, err := r.q.ListCostBases(ctx, day)
	if err != nil {
		return nil, err
	}
	bases := make([]model.CostBasis, len(rows))
	for i, row := range rows {
		bases[i] = model.CostBasis{InstrumentID: row.InstrumentID, AsOf: row.AsOf, UnitCost: row.UnitCost}
	}
	return bases, nil
}
