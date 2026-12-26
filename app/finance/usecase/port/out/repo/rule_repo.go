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
	// Delete removes the rule of the account, or returns model.ErrNotFound.
	Delete(ctx context.Context, accountID uuid.UUID) error
	// Spent returns what the account paid of the instrument for expenses and for parties
	// in the days from and to, both included, less what it was given back of them: the
	// transaction but is not counted, nor is one that is void or that a rule noted.
	Spent(ctx context.Context, accountID, instrumentID uuid.UUID, from, to time.Time, but uuid.UUID) (decimal.Decimal, error)
	// Follow keeps that a transaction was noted because its origin was. Keeping it
	// again changes nothing.
	Follow(ctx context.Context, f model.FollowOn) error
	// FollowOns returns those that any of the transactions is one of, or the origin of.
	FollowOns(ctx context.Context, ids []uuid.UUID) ([]model.FollowOn, error)
}
