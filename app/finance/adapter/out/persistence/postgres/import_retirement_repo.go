package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/maxjkfc/maxos/app/finance/adapter/out/persistence/postgres/dbgen"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/repo"
	pkgpostgres "github.com/maxjkfc/maxos/pkg/postgres"
)

// ImportRetirementRepo implements repo.ImportRetirementRepo on the fin_import_retired table.
type ImportRetirementRepo struct{ q *dbgen.Queries }

var _ repo.ImportRetirementRepo = (*ImportRetirementRepo)(nil)

// NewImportRetirementRepo returns a repo that reads and writes through pool.
func NewImportRetirementRepo(pool *pgxpool.Pool) *ImportRetirementRepo {
	return &ImportRetirementRepo{q: dbgen.New(pkgpostgres.NewDB(pool))}
}

// Retire implements repo.ImportRetirementRepo.
func (r *ImportRetirementRepo) Retire(ctx context.Context) (bool, error) {
	n, err := r.q.InsertImportRetired(ctx)
	return n > 0, err
}

// RetiredAt implements repo.ImportRetirementRepo.
func (r *ImportRetirementRepo) RetiredAt(ctx context.Context) (*time.Time, error) {
	at, err := r.q.GetImportRetired(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &at, nil
}
