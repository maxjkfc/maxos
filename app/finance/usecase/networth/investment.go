package networth

import (
	"bytes"
	"context"
	"fmt"
	"slices"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

// GetInvestments works the holdings out of the whole history, at the prices of its days.
func (s *Service) GetInvestments(ctx context.Context) (usecase.GetInvestmentsOutput, error) {
	today := model.DateOf(s.clock.Now())
	postings, err := s.transactions.InvestmentPostings(ctx, today)
	if err != nil {
		return usecase.GetInvestmentsOutput{}, fmt.Errorf("get the postings of investments: %w", err)
	}
	out := usecase.GetInvestmentsOutput{Day: today}
	if len(postings) == 0 {
		return out, nil
	}
	moved := make(movedInstruments)
	for _, p := range postings {
		moved[p.InstrumentID] = true
	}
	book, err := s.priceBook(ctx, moved, postings[0].Day, today)
	if err != nil {
		return usecase.GetInvestmentsOutput{}, err
	}

	for _, h := range model.HoldingsOf(postings, book) {
		i := usecase.Investment{InstrumentID: h.InstrumentID, Quantity: h.Quantity, Estimated: h.Estimated}
		if !h.Unknown {
			i.Cost, i.Realised = new(h.Cost.Round(book.places)), new(h.Realised.Round(book.places))
			i.AverageCost = new(h.AverageCost())
		}
		if price, ok := book.priceOn(h.InstrumentID, today); ok {
			i.Price, i.PriceOn = &price.Value, &price.On
		}
		if value, ok := book.Value(h.InstrumentID, h.Quantity, today); ok {
			i.Value = &value
		}
		if i.Value != nil && i.Cost != nil {
			i.Unrealised = new(i.Value.Sub(*i.Cost))
			out.Cost, out.Value = out.Cost.Add(*i.Cost), out.Value.Add(*i.Value)
			out.Unrealised, out.Realised = out.Unrealised.Add(*i.Unrealised), out.Realised.Add(*i.Realised)
		} else {
			out.Incomplete = true
		}
		out.Investments = append(out.Investments, i)
	}
	slices.SortStableFunc(out.Investments, func(a, b usecase.Investment) int {
		switch {
		case a.Value == nil && b.Value == nil:
			return bytes.Compare(a.InstrumentID[:], b.InstrumentID[:])
		case a.Value == nil:
			return 1
		case b.Value == nil:
			return -1
		}
		return b.Value.Abs().Cmp(a.Value.Abs())
	})
	return out, nil
}
