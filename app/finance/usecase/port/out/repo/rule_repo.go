package repo

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
)

// RuleRepo stores the rules of the accounts, and which drafts were noted by them.
type RuleRepo interface {
	// Set stores the rule in place of the one its account has. It makes more than one
	// write: the caller has them in one transaction.
	Set(ctx context.Context, r model.AccountRule) error
	// List returns the rules, each with its tiers in the order they begin in.
	List(ctx context.Context) ([]model.AccountRule, error)
	// SwitchFee switches the fee of the rule of the account off or on and leaves the
	// rest of the rule as it is, or returns model.ErrNotFound when the account has no
	// rule with a fee.
	SwitchFee(ctx context.Context, accountID uuid.UUID, off bool) error
	// Delete removes the rule of the account, or returns model.ErrNotFound.
	Delete(ctx context.Context, accountID uuid.UUID) error
	// Spent returns what the account paid of the instrument for expenses and for parties
	// in the days from and to, both included. The transactions but are not counted, nor
	// is one that is void or that a rule noted. A refund, which is an income, takes
	// nothing off it.
	Spent(ctx context.Context, accountID, instrumentID uuid.UUID, from, to time.Time, but ...uuid.UUID) (decimal.Decimal, error)
	// FollowOns returns what was noted by a rule (TransactionRepo.Follow keeps it) and
	// is, or is the origin of, any of the transactions: for an origin the reward first.
	FollowOns(ctx context.Context, ids []uuid.UUID) ([]model.FollowOn, error)
}
