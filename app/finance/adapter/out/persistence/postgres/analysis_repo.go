package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/maxjkfc/maxos/app/finance/adapter/out/persistence/postgres/dbgen"
	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/repo"
	pkgpostgres "github.com/maxjkfc/maxos/pkg/postgres"
)

// AnalysisRepo implements repo.AnalysisRepo on the fin_analysis table.
type AnalysisRepo struct{ q *dbgen.Queries }

var _ repo.AnalysisRepo = (*AnalysisRepo)(nil)

// NewAnalysisRepo returns a repo that reads and writes through pool.
func NewAnalysisRepo(pool *pgxpool.Pool) *AnalysisRepo {
	return &AnalysisRepo{q: dbgen.New(pkgpostgres.NewDB(pool))}
}

// Lock implements repo.AnalysisRepo.
func (r *AnalysisRepo) Lock(ctx context.Context) error {
	return r.q.LockAnalyses(ctx)
}

// Create implements repo.AnalysisRepo.
func (r *AnalysisRepo) Create(ctx context.Context, a model.Analysis) error {
	return r.q.InsertAnalysis(ctx, dbgen.InsertAnalysisParams{
		ID: a.ID, Month: a.Month, Question: a.Question, Actor: a.Actor, RequestedAt: a.RequestedAt,
	})
}

// Finish implements repo.AnalysisRepo.
func (r *AnalysisRepo) Finish(ctx context.Context, id uuid.UUID, answer model.AnalysisAnswer, at time.Time) (bool, error) {
	n, err := r.q.FinishAnalysis(ctx, dbgen.FinishAnalysisParams{
		ID: id, Answer: answer.Text, Model: answer.Model,
		InputTokens: int32(answer.InputTokens), OutputTokens: int32(answer.OutputTokens), FinishedAt: &at, //nolint:gosec // The counts of one answer are far below what an int32 holds.
		Truncated: answer.Truncated,
	})
	return n > 0, err
}

// Fail implements repo.AnalysisRepo.
func (r *AnalysisRepo) Fail(ctx context.Context, id uuid.UUID, why model.AnalysisFailure, at time.Time) (bool, error) {
	n, err := r.q.FailAnalysis(ctx, dbgen.FailAnalysisParams{ID: id, Failure: string(why), FinishedAt: &at})
	return n > 0, err
}

// Get implements repo.AnalysisRepo.
func (r *AnalysisRepo) Get(ctx context.Context, id uuid.UUID) (model.Analysis, error) {
	row, err := r.q.GetAnalysis(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Analysis{}, model.ErrNotFound
	}
	if err != nil {
		return model.Analysis{}, err
	}
	return analysisOf(row), nil
}

// List implements repo.AnalysisRepo.
func (r *AnalysisRepo) List(ctx context.Context, limit int) ([]model.Analysis, error) {
	rows, err := r.q.ListAnalyses(ctx, int32(limit)) //nolint:gosec // The use case asks for a few.
	if err != nil {
		return nil, err
	}
	out := make([]model.Analysis, len(rows))
	for i, row := range rows {
		out[i] = analysisOf(row)
	}
	return out, nil
}

// CountSince implements repo.AnalysisRepo.
func (r *AnalysisRepo) CountSince(ctx context.Context, since time.Time) (int, error) {
	n, err := r.q.CountAnalysesSince(ctx, since)
	return int(n), err
}

// PendingSince implements repo.AnalysisRepo.
func (r *AnalysisRepo) PendingSince(ctx context.Context, since time.Time) (*uuid.UUID, error) {
	id, err := r.q.GetPendingAnalysisSince(ctx, since)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &id, nil
}

func analysisOf(row dbgen.FinAnalysis) model.Analysis {
	return model.Analysis{
		ID: row.ID, Month: row.Month, Question: row.Question,
		Status: model.AnalysisStatus(row.Status), Answer: row.Answer, Truncated: row.Truncated, Failure: model.AnalysisFailure(row.Failure),
		Model: row.Model, InputTokens: int(row.InputTokens), OutputTokens: int(row.OutputTokens),
		Actor: row.Actor, RequestedAt: row.RequestedAt, FinishedAt: row.FinishedAt,
	}
}
