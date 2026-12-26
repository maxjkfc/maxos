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

// RuleRepo implements repo.RuleRepo on the fin_account_rule, fin_reward_tier and
// fin_follow_on tables.
type RuleRepo struct{ q *dbgen.Queries }

var _ repo.RuleRepo = (*RuleRepo)(nil)

// NewRuleRepo returns a repo that reads and writes through pool.
func NewRuleRepo(pool *pgxpool.Pool) *RuleRepo {
	return &RuleRepo{q: dbgen.New(pkgpostgres.NewDB(pool))}
}

// Set implements repo.RuleRepo.
func (r *RuleRepo) Set(ctx context.Context, rule model.AccountRule) error {
	arg := dbgen.UpsertAccountRuleParams{AccountID: rule.AccountID, FeeOff: rule.FeeOff}
	if rule.RewardInstrumentID != nil {
		arg.RewardInstrumentID = uuid.NullUUID{UUID: *rule.RewardInstrumentID, Valid: true}
	}
	if rule.FeePct != nil && rule.FeeCategoryID != nil {
		arg.FeePct = decimal.NullDecimal{Decimal: *rule.FeePct, Valid: true}
		arg.FeeCategoryID = uuid.NullUUID{UUID: *rule.FeeCategoryID, Valid: true}
	}
	if err := r.q.UpsertAccountRule(ctx, arg); err != nil {
		return err
	}
	if err := r.q.DeleteRewardTiers(ctx, rule.AccountID); err != nil {
		return err
	}
	for _, t := range rule.Tiers {
		if err := r.q.InsertRewardTier(ctx, dbgen.InsertRewardTierParams{AccountID: rule.AccountID, Above: t.Above, RatePct: t.RatePct}); err != nil {
			return err
		}
	}
	return nil
}

// List implements repo.RuleRepo.
func (r *RuleRepo) List(ctx context.Context) ([]model.AccountRule, error) {
	rows, err := r.q.ListAccountRules(ctx)
	if err != nil {
		return nil, err
	}
	tiers, err := r.q.ListRewardTiers(ctx)
	if err != nil {
		return nil, err
	}
	rules := make([]model.AccountRule, len(rows))
	for i, row := range rows {
		rule := model.AccountRule{AccountID: row.AccountID, FeeOff: row.FeeOff}
		if row.RewardInstrumentID.Valid {
			rule.RewardInstrumentID = &row.RewardInstrumentID.UUID
		}
		if row.FeePct.Valid && row.FeeCategoryID.Valid {
			rule.FeePct, rule.FeeCategoryID = &row.FeePct.Decimal, &row.FeeCategoryID.UUID
		}
		for _, t := range tiers {
			if t.AccountID == row.AccountID {
				rule.Tiers = append(rule.Tiers, model.RewardTier{Above: t.Above, RatePct: t.RatePct})
			}
		}
		rules[i] = rule
	}
	return rules, nil
}

// SwitchFee implements repo.RuleRepo.
func (r *RuleRepo) SwitchFee(ctx context.Context, accountID uuid.UUID, off bool) error {
	n, err := r.q.SwitchAccountRuleFee(ctx, dbgen.SwitchAccountRuleFeeParams{AccountID: accountID, FeeOff: off})
	if err == nil && n == 0 {
		return model.ErrNotFound
	}
	return err
}

// Delete implements repo.RuleRepo.
func (r *RuleRepo) Delete(ctx context.Context, accountID uuid.UUID) error {
	n, err := r.q.DeleteAccountRule(ctx, accountID)
	if err == nil && n == 0 {
		return model.ErrNotFound
	}
	return err
}

// Spent implements repo.RuleRepo.
func (r *RuleRepo) Spent(ctx context.Context, accountID, instrumentID uuid.UUID, from, to time.Time, but ...uuid.UUID) (decimal.Decimal, error) {
	if but == nil {
		but = []uuid.UUID{}
	}
	return r.q.SumAccountSpend(ctx, dbgen.SumAccountSpendParams{
		AccountID: uuid.NullUUID{UUID: accountID, Valid: true}, InstrumentID: instrumentID, FromDay: from, ToDay: to, But: but,
	})
}

// FollowOns implements repo.RuleRepo.
func (r *RuleRepo) FollowOns(ctx context.Context, ids []uuid.UUID) ([]model.FollowOn, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := r.q.ListFollowOns(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]model.FollowOn, len(rows))
	for i, row := range rows {
		out[i] = model.FollowOn{TransactionID: row.TransactionID, OriginID: row.OriginID, What: model.FollowKind(row.What)}
	}
	return out, nil
}
