package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/maxjkfc/maxos/app/finance/adapter/out/persistence/postgres/dbgen"
	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/repo"
	pkgpostgres "github.com/maxjkfc/maxos/pkg/postgres"
)

// GoalRepo implements repo.GoalRepo on the fin_goal table.
type GoalRepo struct{ q *dbgen.Queries }

var _ repo.GoalRepo = (*GoalRepo)(nil)

// NewGoalRepo returns a repo that reads and writes through pool.
func NewGoalRepo(pool *pgxpool.Pool) *GoalRepo {
	return &GoalRepo{q: dbgen.New(pkgpostgres.NewDB(pool))}
}

// Set implements repo.GoalRepo.
func (r *GoalRepo) Set(ctx context.Context, g model.Goal) error {
	return r.q.UpsertGoal(ctx, dbgen.UpsertGoalParams{Amount: g.Amount, ReachBy: g.ReachBy})
}

// Get implements repo.GoalRepo.
func (r *GoalRepo) Get(ctx context.Context) (model.Goal, error) {
	row, err := r.q.GetGoal(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Goal{}, model.ErrNotFound
	}
	if err != nil {
		return model.Goal{}, err
	}
	return model.Goal{Amount: row.Amount, ReachBy: row.ReachBy}, nil
}

// Delete implements repo.GoalRepo.
func (r *GoalRepo) Delete(ctx context.Context) error {
	n, err := r.q.DeleteGoal(ctx)
	if err == nil && n == 0 {
		return model.ErrNotFound
	}
	return err
}
