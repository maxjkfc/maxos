package bookkeeping

import (
	"context"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

var _ usecase.SetNamedCost = (*Service)(nil)

// SetNamedCost turns the cost into the base currency, without rounding it: a unit may be
// worth less than the ledger can hold.
func (s *Service) SetNamedCost(ctx context.Context, in usecase.SetNamedCostInput) (usecase.SetNamedCostOutput, error) {
	dir, err := s.directory(ctx)
	if err != nil {
		return usecase.SetNamedCostOutput{}, err
	}
	var look lookUp
	cost := usecase.SetCostBasisInput{InstrumentID: look.id("instrument", in.Instrument, dir.instruments), AsOf: in.AsOf, UnitCost: in.UnitCost}
	currency := model.BaseCurrencyID
	if in.UnitCost != nil {
		currency = look.id("currency", in.Currency, dir.currencies)
	}
	if err := look.err(); err != nil {
		return usecase.SetNamedCostOutput{}, err
	}
	conv := &converter{s: s, dir: dir, day: in.AsOf}
	if in.UnitCost != nil && currency != model.BaseCurrencyID && !in.AsOf.IsZero() {
		rate, err := conv.rate(ctx, nameOf(currency, dir.instruments))
		if err != nil {
			return usecase.SetNamedCostOutput{}, err
		}
		cost.UnitCost = new(in.UnitCost.Mul(rate))
	}
	out, err := s.d.SetCostBasis.SetCostBasis(ctx, cost)
	if err != nil {
		return usecase.SetNamedCostOutput{}, err
	}
	return usecase.SetNamedCostOutput{Investment: out, Rates: conv.used}, nil
}
