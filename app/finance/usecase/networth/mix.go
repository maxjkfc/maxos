package networth

import (
	"context"
	"errors"
	"fmt"

	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

// mix sets the mix that the owner wants, when there is one, beside what the net worth of
// today is made of. book is nil when nothing is confirmed, and then there are no lines.
func (s *Service) mix(ctx context.Context, out *usecase.GetNetWorthOutput, book *priceBook) error {
	target, band, err := s.mixes.Get(ctx)
	if errors.Is(err, model.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("get the target mix: %w", err)
	}
	values := make(map[model.MixClass]decimal.Decimal)
	var places int32
	if book != nil {
		places = book.places
	}
	for _, l := range out.Lines {
		if l.Value != nil {
			class := model.MixClass(book.class(l.InstrumentID))
			values[class] = values[class].Add(*l.Value)
		}
	}
	mix := &usecase.NetWorthMix{Compared: out.Total.IsPositive(), Band: band}
	for _, sh := range target.Compare(values, out.Total, places, band) {
		mix.Shares = append(mix.Shares, usecase.NetWorthMixShare{
			Class: usecase.NetWorthClass(sh.Class), Target: sh.Target, Value: sh.Value,
			Percent: sh.Percent, TargetValue: sh.TargetValue, Move: sh.Move, Off: sh.Off,
		})
	}
	out.Mix = mix
	return nil
}

// SetTargetMix stores the mix, or takes it away, and sets it beside the net worth of today.
func (s *Service) SetTargetMix(ctx context.Context, in usecase.SetTargetMixInput) (usecase.SetTargetMixOutput, error) {
	if in.Shares == nil {
		// Taking away what is not there is done: asking again after a failure is safe.
		if err := s.mixes.Delete(ctx); err != nil && !errors.Is(err, model.ErrNotFound) {
			return usecase.SetTargetMixOutput{}, fmt.Errorf("take the target mix away: %w", err)
		}
	} else {
		shares := make(map[model.MixClass]decimal.Decimal, len(in.Shares))
		for class, share := range in.Shares {
			shares[model.MixClass(class)] = share
		}
		mix, err := model.NewTargetMix(shares)
		if err != nil {
			return usecase.SetTargetMixOutput{}, err
		}
		band, err := model.NewRebalanceBand(in.Band)
		if err != nil {
			return usecase.SetTargetMixOutput{}, err
		}
		if err := s.mixes.Set(ctx, mix, band); err != nil {
			return usecase.SetTargetMixOutput{}, fmt.Errorf("set the target mix: %w", err)
		}
	}
	worth, err := s.GetNetWorth(ctx, usecase.GetNetWorthInput{Months: 1, Mix: true})
	if err != nil {
		return usecase.SetTargetMixOutput{}, err
	}
	out := usecase.SetTargetMixOutput{Total: worth.Total, Mix: worth.Mix}
	for _, l := range worth.Lines {
		if l.Value == nil {
			out.Without = append(out.Without, l.Code)
		}
	}
	return out, nil
}
