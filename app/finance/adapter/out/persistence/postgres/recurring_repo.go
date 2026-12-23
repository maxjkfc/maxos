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

// RecurringRepo implements repo.RecurringRepo on the fin_recurring tables.
type RecurringRepo struct{ q *dbgen.Queries }

var _ repo.RecurringRepo = (*RecurringRepo)(nil)

// NewRecurringRepo returns a repo that reads and writes through pool.
func NewRecurringRepo(pool *pgxpool.Pool) *RecurringRepo {
	return &RecurringRepo{q: dbgen.New(pkgpostgres.NewDB(pool))}
}

// Save implements repo.RecurringRepo.
func (r *RecurringRepo) Save(ctx context.Context, c model.RecurringCharge) error {
	return mapError(r.q.UpsertRecurringCharge(ctx, dbgen.UpsertRecurringChargeParams{
		ID: c.ID, Name: c.Name, AccountID: c.AccountID, InstrumentID: c.InstrumentID, CategoryID: c.CategoryID, AreaID: nullUUID(c.AreaID),
		Amount: nullDecimal(c.Amount), EveryMonths: int16(c.EveryMonths), StartsOn: c.StartsOn, EndsOn: c.EndsOn,
	}))
}

// List implements repo.RecurringRepo.
func (r *RecurringRepo) List(ctx context.Context) ([]model.RecurringCharge, error) {
	rows, err := r.q.ListRecurringCharges(ctx)
	if err != nil {
		return nil, err
	}
	charges := make([]model.RecurringCharge, len(rows))
	for i, row := range rows {
		charges[i] = model.RecurringCharge{
			ID: row.ID, Name: row.Name, AccountID: row.AccountID, InstrumentID: row.InstrumentID, CategoryID: row.CategoryID,
			AreaID: optionalUUID(row.AreaID), EveryMonths: int(row.EveryMonths), StartsOn: row.StartsOn, EndsOn: row.EndsOn,
		}
		if row.Amount.Valid {
			charges[i].Amount = &row.Amount.Decimal
		}
	}
	return charges, nil
}

// Settled implements repo.RecurringRepo.
func (r *RecurringRepo) Settled(ctx context.Context) ([]model.RecurringSettled, error) {
	rows, err := r.q.ListRecurringSettled(ctx)
	if err != nil {
		return nil, err
	}
	settled := make([]model.RecurringSettled, len(rows))
	for i, row := range rows {
		settled[i] = model.RecurringSettled{ChargeID: row.ChargeID, DueOn: row.DueOn, TransactionID: optionalUUID(row.TransactionID), Void: row.Void}
	}
	return settled, nil
}

// Settle implements repo.RecurringRepo.
func (r *RecurringRepo) Settle(ctx context.Context, s model.RecurringSettled) error {
	return mapError(r.q.UpsertRecurringSettled(ctx, dbgen.UpsertRecurringSettledParams{
		ChargeID: s.ChargeID, DueOn: s.DueOn, TransactionID: nullUUID(s.TransactionID),
	}))
}

// Unsettle implements repo.RecurringRepo.
func (r *RecurringRepo) Unsettle(ctx context.Context, chargeID uuid.UUID, dueOn time.Time) error {
	return r.q.DeleteRecurringSettled(ctx, dbgen.DeleteRecurringSettledParams{ChargeID: chargeID, DueOn: dueOn})
}
