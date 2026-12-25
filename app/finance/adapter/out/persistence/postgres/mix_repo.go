package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/adapter/out/persistence/postgres/dbgen"
	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/repo"
	pkgpostgres "github.com/maxjkfc/maxos/pkg/postgres"
)

// MixRepo implements repo.MixRepo on the fin_target_mix table.
type MixRepo struct{ q *dbgen.Queries }

var _ repo.MixRepo = (*MixRepo)(nil)

// NewMixRepo returns a repo that reads and writes through pool.
func NewMixRepo(pool *pgxpool.Pool) *MixRepo {
	return &MixRepo{q: dbgen.New(pkgpostgres.NewDB(pool))}
}

// Set implements repo.MixRepo.
func (r *MixRepo) Set(ctx context.Context, m model.TargetMix, band decimal.Decimal) error {
	return r.q.UpsertTargetMix(ctx, dbgen.UpsertTargetMixParams{
		BasePct: m[model.MixBase], ForeignPct: m[model.MixForeign], CryptoPct: m[model.MixCrypto], StockPct: m[model.MixStock], FundPct: m[model.MixFund],
		BandPct: band,
	})
}

// Get implements repo.MixRepo.
func (r *MixRepo) Get(ctx context.Context) (model.TargetMix, decimal.Decimal, error) {
	row, err := r.q.GetTargetMix(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, decimal.Decimal{}, model.ErrNotFound
	}
	if err != nil {
		return nil, decimal.Decimal{}, err
	}
	mix := make(model.TargetMix)
	for class, share := range map[model.MixClass]decimal.Decimal{
		model.MixBase: row.BasePct, model.MixForeign: row.ForeignPct, model.MixCrypto: row.CryptoPct, model.MixStock: row.StockPct, model.MixFund: row.FundPct,
	} {
		if !share.IsZero() {
			mix[class] = share
		}
	}
	return mix, row.BandPct, nil
}

// Delete implements repo.MixRepo.
func (r *MixRepo) Delete(ctx context.Context) error {
	n, err := r.q.DeleteTargetMix(ctx)
	if err == nil && n == 0 {
		return model.ErrNotFound
	}
	return err
}
