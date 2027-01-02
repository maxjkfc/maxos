package repo

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
)

// ModelSpend is what some calls of a model took. Cost is in USD and of those whose price is
// known; Unpriced is how many are not among them.
type ModelSpend struct {
	Calls    int
	Cost     decimal.Decimal
	Unpriced int
}

// ModelSpendOfSpan is what the calls for one purpose took in one span of time.
type ModelSpendOfSpan struct {
	// Span is the place of the span among those that were asked for, from 0.
	Span    int
	Purpose model.ModelPurpose
	ModelSpend
}

// ModelCallRepo stores what the calls of a model took.
type ModelCallRepo interface {
	Put(ctx context.Context, c model.ModelCall) error
	// Recent returns the last calls, the latest first.
	Recent(ctx context.Context, limit int) ([]model.ModelCall, error)
	// Spans returns what the calls took in the spans that begin at the moments given, the
	// earliest first, each up to where the next begins and the last without an end. A span
	// and a purpose without a call are left out.
	Spans(ctx context.Context, begins []time.Time) ([]ModelSpendOfSpan, error)
	// Of returns what the calls for one subject took.
	Of(ctx context.Context, subject uuid.UUID) (ModelSpend, error)
}
