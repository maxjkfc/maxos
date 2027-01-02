package postgres

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/adapter/out/persistence/postgres/dbgen"
	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/repo"
	pkgpostgres "github.com/maxjkfc/maxos/pkg/postgres"
)

// ModelCallRepo implements repo.ModelCallRepo on the fin_model_call table.
type ModelCallRepo struct{ q *dbgen.Queries }

var _ repo.ModelCallRepo = (*ModelCallRepo)(nil)

// NewModelCallRepo returns a repo that reads and writes through pool.
func NewModelCallRepo(pool *pgxpool.Pool) *ModelCallRepo {
	return &ModelCallRepo{q: dbgen.New(pkgpostgres.NewDB(pool))}
}

// Put implements repo.ModelCallRepo.
func (r *ModelCallRepo) Put(ctx context.Context, c model.ModelCall) error {
	var cost decimal.NullDecimal
	if c.Cost != nil {
		cost = decimal.NewNullDecimal(*c.Cost)
	}
	return r.q.InsertModelCall(ctx, dbgen.InsertModelCallParams{
		ID: c.ID, Purpose: string(c.Purpose), SubjectID: c.SubjectID, Model: c.Model,
		InputTokens: int32(c.InputTokens), OutputTokens: int32(c.OutputTokens), CostUsd: cost, AskedAt: c.AskedAt, //nolint:gosec // The counts of one answer are far below what an int32 holds.
	})
}

// Recent implements repo.ModelCallRepo.
func (r *ModelCallRepo) Recent(ctx context.Context, limit int) ([]model.ModelCall, error) {
	rows, err := r.q.ListModelCalls(ctx, int32(limit)) //nolint:gosec // A limit of a list is small.
	if err != nil {
		return nil, err
	}
	out := make([]model.ModelCall, len(rows))
	for i, row := range rows {
		out[i] = model.ModelCall{
			ID: row.ID, Purpose: model.ModelPurpose(row.Purpose), SubjectID: row.SubjectID, Model: row.Model,
			InputTokens: int(row.InputTokens), OutputTokens: int(row.OutputTokens), AskedAt: row.AskedAt,
		}
		if row.CostUsd.Valid {
			out[i].Cost = &row.CostUsd.Decimal
		}
	}
	return out, nil
}

// Spans implements repo.ModelCallRepo.
func (r *ModelCallRepo) Spans(ctx context.Context, begins []time.Time) ([]repo.ModelSpendOfSpan, error) {
	if len(begins) == 0 {
		return nil, nil
	}
	rows, err := r.q.SumModelCalls(ctx, dbgen.SumModelCallsParams{Begins: begins, Since: begins[0]})
	if err != nil {
		return nil, err
	}
	out := make([]repo.ModelSpendOfSpan, len(rows))
	for i, row := range rows {
		out[i] = repo.ModelSpendOfSpan{
			Span: int(row.Span) - 1, Purpose: model.ModelPurpose(row.Purpose),
			ModelSpend: repo.ModelSpend{Calls: int(row.Calls), Cost: row.Cost, Unpriced: int(row.Unpriced)},
		}
	}
	return out, nil
}

// Of implements repo.ModelCallRepo.
func (r *ModelCallRepo) Of(ctx context.Context, subject uuid.UUID) (repo.ModelSpend, error) {
	row, err := r.q.SumModelCallsOf(ctx, subject)
	return repo.ModelSpend{Calls: int(row.Calls), Cost: row.Cost, Unpriced: int(row.Unpriced)}, err
}
