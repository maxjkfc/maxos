package networth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
)

// GetInvestments works the holdings out of the whole history, at the prices of its days.
func (s *Service) GetInvestments(ctx context.Context) (usecase.GetInvestmentsOutput, error) {
	return s.investments(ctx, true)
}

// marketPrices are the prices of the benchmark, or why there are none.
type marketPrices struct {
	prices []rate.Rate
	err    error
}

// investments is GetInvestments, with the market beside it when that is asked for, which takes
// the prices of one more instrument.
func (s *Service) investments(ctx context.Context, withMarket bool) (usecase.GetInvestmentsOutput, error) {
	today := model.DateOf(s.clock.Now())
	postings, err := s.transactions.InvestmentPostings(ctx, today)
	if err != nil {
		return usecase.GetInvestmentsOutput{}, fmt.Errorf("get the postings of investments: %w", err)
	}
	bases, err := s.bases.List(ctx, today)
	if err != nil {
		return usecase.GetInvestmentsOutput{}, fmt.Errorf("list the costs that were set: %w", err)
	}
	paid, err := s.transactions.Dividends(ctx, today)
	if err != nil {
		return usecase.GetInvestmentsOutput{}, fmt.Errorf("get the dividends: %w", err)
	}
	out := usecase.GetInvestmentsOutput{Day: today}
	if len(postings) == 0 && len(paid) == 0 {
		return out, nil
	}
	since := make(map[uuid.UUID]time.Time)
	first := today
	if len(postings) > 0 {
		first = postings[0].Day
	}
	moved := make(movedInstruments)
	for _, p := range postings {
		moved[p.InstrumentID] = true
		if _, seen := since[p.InstrumentID]; !seen {
			since[p.InstrumentID] = p.Day // the oldest come first
		}
	}
	// The market is asked while the others are, and not after them.
	market := make(chan marketPrices, 1)
	if withMarket {
		go func() {
			prices, err := s.prices.Prices(ctx, rate.Instrument{Code: usecase.BenchmarkCode, Kind: string(model.InstrumentKindStock), Adjusted: true}, first.Add(-maxPriceAge), today)
			market <- marketPrices{prices, err}
		}()
	}
	book, err := s.priceBook(ctx, moved, first, today)
	if err != nil {
		return usecase.GetInvestmentsOutput{}, err
	}

	dividends := make(map[uuid.UUID]decimal.Decimal, len(paid))
	holdings := model.HoldingsOf(postings, bases, book)
	for _, d := range paid { // the oldest come first
		dividends[d.InstrumentID] = dividends[d.InstrumentID].Add(d.Amount)
		out.Dividends = out.Dividends.Add(d.Amount)
		day, held := since[d.InstrumentID]
		if !held {
			holdings = append(holdings, model.Holding{InstrumentID: d.InstrumentID})
		}
		if !held || d.Day.Before(day) {
			since[d.InstrumentID] = d.Day
		}
	}

	var cost, value decimal.Decimal
	known := false
	// payments and worth are of all whose return can be told, and returns is whether that is
	// every one that is held or was paid for. held is whether anything is left of them.
	var payments [][]model.Payment
	var worth decimal.Decimal
	returns, held := true, false
	// compared are those of them that the market can be given the same payments as, and
	// apart the codes of those that are held and cannot.
	var compared struct {
		payments [][]model.Payment
		worth    decimal.Decimal
		held     bool
		apart    []string
	}
	for _, h := range holdings {
		i := usecase.Investment{InstrumentID: h.InstrumentID, Code: book.codes[h.InstrumentID], Quantity: h.Quantity, Estimated: h.Estimated, RealisedEstimated: h.RealisedEstimated, CostSetOn: h.CostSetOn, Dividends: dividends[h.InstrumentID], Since: since[h.InstrumentID]}
		if !h.Unknown {
			i.Cost = new(h.Cost.Round(book.places))
			i.AverageCost = new(h.AverageCost())
		}
		if !h.RealisedUnknown {
			i.Realised = new(h.Realised.Round(book.places))
		}
		if price, ok := book.priceOn(h.InstrumentID, today); ok {
			i.Price, i.PriceOn = &price.Value, &price.On
		}
		if value, ok := book.Value(h.InstrumentID, h.Quantity, today); ok {
			i.Value = &value
		}
		if i.Realised != nil {
			out.Realised = out.Realised.Add(*i.Realised)
		} else {
			out.Incomplete = true
		}
		if i.Value != nil && i.Cost != nil {
			i.Unrealised = new(i.Value.Sub(*i.Cost))
			cost, value, known = cost.Add(*i.Cost), value.Add(*i.Value), true
		} else {
			out.Incomplete = true
		}
		// What it paid in dividends came out of it, from the day that its payments begin.
		paidFor := h.Payments
		for _, d := range paid {
			if d.InstrumentID == h.InstrumentID && (h.ReturnFrom == nil || d.Day.After(*h.ReturnFrom)) && len(h.Payments) > 0 && !d.Day.Before(h.Payments[0].Day) {
				paidFor = append(paidFor[:len(paidFor):len(paidFor)], model.Payment{Day: d.Day, Amount: d.Amount.Neg()})
			}
		}
		var r model.Return
		told := false
		if !h.PaymentsUnknown && i.Value != nil {
			r, told = model.ReturnOf(paidFor, *i.Value, today, h.Quantity.IsZero())
		}
		switch {
		case told:
			i.Return = &usecase.InvestmentReturn{Percent: r.Percent, Annualised: r.Annualised, Since: r.Since}
			payments, worth, held = append(payments, paidFor), worth.Add(*i.Value), held || !h.Quantity.IsZero()
			switch {
			case h.PaidAtValue():
				compared.payments, compared.worth, compared.held = append(compared.payments, paidFor), compared.worth.Add(*i.Value), compared.held || !h.Quantity.IsZero()
			case !h.Quantity.IsZero():
				compared.apart = append(compared.apart, i.Code)
			}
		case h.PaymentsUnknown || len(h.Payments) > 0 || !h.Quantity.IsZero():
			returns = false
		}
		out.Investments = append(out.Investments, i)
	}
	if known {
		out.Cost, out.Value, out.Unrealised = &cost, &value, new(value.Sub(cost))
	}
	if returns {
		if r, ok := model.ReturnOfAll(payments, worth, today, !held); ok {
			out.Return = &usecase.InvestmentReturn{Percent: r.Percent, Annualised: r.Annualised, Since: r.Since}
			if held && withMarket {
				slices.Sort(compared.apart)
				out.Benchmark, out.NoBenchmark = benchmark(<-market, compared.payments, compared.worth, compared.held, today, book.places)
				if out.Benchmark != nil {
					out.Benchmark.Without = compared.apart
				}
			}
		}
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

// benchmark is what the payments of the investments that can be compared, which are worth so
// much today, would have come to at the prices of the market, or why that is not told. held
// is whether anything is left of them.
func benchmark(market marketPrices, payments [][]model.Payment, worth decimal.Decimal, held bool, today time.Time, places int32) (*usecase.InvestmentBenchmark, usecase.BenchmarkGap) {
	own, ok := model.ReturnOfAll(payments, worth, today, false)
	if !held || !ok {
		return nil, usecase.BenchmarkNothingComparable
	}
	if market.err != nil {
		return nil, usecase.BenchmarkNoPrices
	}
	// The last price on or before a day, as the holdings are valued.
	book := priceBook{prices: map[uuid.UUID][]rate.Rate{benchmarkID: market.prices}}
	value, err := model.Mirrored(slices.Concat(payments...), func(day time.Time) (decimal.Decimal, bool) {
		price, ok := book.priceOn(benchmarkID, day)
		return price.Value, ok
	}, today)
	if errors.Is(err, model.ErrMirrorShort) {
		return nil, usecase.BenchmarkShort
	}
	if err != nil {
		return nil, usecase.BenchmarkNoPrices
	}
	value = value.Round(places)
	r, ok := model.ReturnOfAll(payments, value, today, false)
	if !ok {
		return nil, usecase.BenchmarkNoPrices
	}
	now, _ := book.priceOn(benchmarkID, today)
	of := func(r model.Return) usecase.InvestmentReturn {
		return usecase.InvestmentReturn{Percent: r.Percent, Annualised: r.Annualised, Since: r.Since}
	}
	return &usecase.InvestmentBenchmark{Code: usecase.BenchmarkCode, PriceOn: now.On, Held: worth, Value: value, Lead: worth.Sub(value), Own: of(own), Market: of(r)}, ""
}

// benchmarkID stands for the benchmark among the prices, which is no instrument of the ledger.
var benchmarkID = uuid.UUID{0: 0xbe}

// SetCostBasis stores the cost, once there is something that has it.
func (s *Service) SetCostBasis(ctx context.Context, in usecase.SetCostBasisInput) (usecase.Investment, error) {
	instrument, err := s.instruments.Get(ctx, in.InstrumentID)
	if err != nil {
		return usecase.Investment{}, fmt.Errorf("instrument %s: %w", in.InstrumentID, err)
	}
	day := model.DateOf(in.AsOf)
	switch {
	case instrument.IsCurrency:
		return usecase.Investment{}, fmt.Errorf("%w: %s", model.ErrIsCurrency, instrument.Code)
	case in.AsOf.IsZero():
		return usecase.Investment{}, model.ErrDateRequired
	case day.After(model.DateOf(s.clock.Now())):
		return usecase.Investment{}, usecase.ErrDayToCome
	case in.UnitCost != nil && in.UnitCost.IsNegative():
		return usecase.Investment{}, usecase.ErrCostNegative
	}
	if in.UnitCost == nil {
		err := s.bases.Delete(ctx, instrument.ID, day)
		if errors.Is(err, model.ErrNotFound) {
			return usecase.Investment{}, usecase.ErrNoCostBasis
		}
		if err != nil {
			return usecase.Investment{}, fmt.Errorf("take the cost of %s away: %w", instrument.Code, err)
		}
	} else {
		held, err := s.heldOn(ctx, instrument.ID, day)
		if err != nil {
			return usecase.Investment{}, err
		}
		if !held.IsPositive() {
			return usecase.Investment{}, fmt.Errorf("%w: %s", usecase.ErrNotHeld, instrument.Code)
		}
		if err := s.bases.Set(ctx, model.CostBasis{InstrumentID: instrument.ID, AsOf: day, UnitCost: *in.UnitCost}); err != nil {
			return usecase.Investment{}, fmt.Errorf("set the cost of %s: %w", instrument.Code, err)
		}
	}
	now, err := s.investments(ctx, false)
	if err != nil {
		return usecase.Investment{}, err
	}
	i := slices.IndexFunc(now.Investments, func(i usecase.Investment) bool { return i.InstrumentID == instrument.ID })
	if i < 0 {
		return usecase.Investment{InstrumentID: instrument.ID, Code: instrument.Code}, nil
	}
	return now.Investments[i], nil
}

// heldOn is how much of the instrument there was on the day, before anything went out on it:
// what a cost of the day is of.
func (s *Service) heldOn(ctx context.Context, instrumentID uuid.UUID, day time.Time) (decimal.Decimal, error) {
	postings, err := s.transactions.InvestmentPostings(ctx, day)
	if err != nil {
		return decimal.Zero, fmt.Errorf("get the postings of investments: %w", err)
	}
	var held decimal.Decimal
	for _, p := range postings {
		if p.InstrumentID == instrumentID && (p.Day.Before(day) || p.Quantity.IsNegative()) {
			held = held.Sub(p.Quantity) // a posting says where it went
		}
	}
	return held, nil
}
