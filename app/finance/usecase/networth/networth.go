// Package networth implements the use cases that value what the ledger holds in the base
// currency, by the prices of the day.
package networth

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"go.uber.org/fx"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/clock"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/repo"
)

const defaultMonths = 12

// Service implements usecase.GetNetWorth, GetInvestments, SetCostBasis, SetGoal, GetCashFlow
// and SetTargetMix.
type Service struct {
	transactions repo.TransactionRepo
	accounts     repo.AccountRepo
	instruments  repo.InstrumentRepo
	bases        repo.CostBasisRepo
	goals        repo.GoalRepo
	mixes        repo.MixRepo
	charges      repo.RecurringRepo
	prices       rate.History
	clock        clock.Clock
}

var (
	_ usecase.GetNetWorth    = (*Service)(nil)
	_ usecase.GetInvestments = (*Service)(nil)
	_ usecase.SetCostBasis   = (*Service)(nil)
	_ usecase.SetGoal        = (*Service)(nil)
	_ usecase.GetCashFlow    = (*Service)(nil)
	_ usecase.SetTargetMix   = (*Service)(nil)
)

// New returns the use cases.
func New(transactions repo.TransactionRepo, accounts repo.AccountRepo, instruments repo.InstrumentRepo, bases repo.CostBasisRepo, goals repo.GoalRepo, mixes repo.MixRepo, charges repo.RecurringRepo, prices rate.History, clk clock.Clock) *Service {
	return &Service{transactions: transactions, accounts: accounts, instruments: instruments, bases: bases, goals: goals, mixes: mixes, charges: charges, prices: prices, clock: clk}
}

// Module provides the use cases to the Fx graph.
func Module() fx.Option {
	return fx.Provide(fx.Annotate(New, fx.As(new(usecase.GetNetWorth)), fx.As(new(usecase.GetInvestments)), fx.As(new(usecase.SetCostBasis)), fx.As(new(usecase.SetGoal)), fx.As(new(usecase.GetCashFlow)), fx.As(new(usecase.SetTargetMix))))
}

// GetNetWorth reads the flows once, which every day is worked out of, and the prices of the
// instruments that they move.
func (s *Service) GetNetWorth(ctx context.Context, in usecase.GetNetWorthInput) (usecase.GetNetWorthOutput, error) {
	r, err := s.read(ctx, in)
	return r.out, err
}

// reading is the net worth with what it was worked out of, for what goes on from it. The
// prices are nil when nothing is confirmed, and lived are the months that savings adds up.
type reading struct {
	out   usecase.GetNetWorthOutput
	book  *priceBook
	lived []usecase.NetWorthMonth
}

// read reads the flows once, and the prices of the instruments that they move and of those
// that are named.
func (s *Service) read(ctx context.Context, in usecase.GetNetWorthInput, priced ...uuid.UUID) (reading, error) {
	back := cmp.Or(in.Months, defaultMonths)
	if back < 1 || back > usecase.MaxNetWorthMonths {
		return reading{}, fmt.Errorf("%w: %d months, and 1 to %d are read", model.ErrNetWorthMonths, back, usecase.MaxNetWorthMonths)
	}
	today := model.DateOf(s.clock.Now())
	flows, err := s.transactions.Flows(ctx, today)
	if err != nil {
		return reading{}, fmt.Errorf("get the flows: %w", err)
	}
	out := usecase.GetNetWorthOutput{Day: today}
	if len(flows) == 0 {
		// Nothing is confirmed: the net worth is nothing, and a goal is as far as it is.
		if in.Goal {
			base, err := s.instruments.Get(ctx, model.BaseCurrencyID)
			if err != nil {
				return reading{}, fmt.Errorf("get the base currency: %w", err)
			}
			if err := s.goal(ctx, &out, int32(base.Decimals)); err != nil {
				return reading{}, err
			}
		}
		if in.Mix {
			if err := s.mix(ctx, &out, nil); err != nil {
				return reading{}, err
			}
		}
		return reading{out: out}, nil
	}

	first := today
	moved := make(movedInstruments)
	for _, id := range priced {
		moved[id] = true
	}
	for _, f := range flows {
		moved[f.InstrumentID] = true
		if f.Day.Before(first) {
			first = f.Day
		}
	}
	start := model.MonthOf(today).AddDate(0, 1-back, 0)
	if m := model.MonthOf(first); m.After(start) {
		start = m
	}
	before := start.AddDate(0, 0, -1) // what the first month is compared with
	book, err := s.priceBook(ctx, moved, before, today)
	if err != nil {
		return reading{}, err
	}

	worth := model.WorthOn(flows, before, book)
	for _, month := range model.MonthsBetween(start, today) {
		day := model.LastDayOf(month)
		if day.After(today) {
			day = today
		}
		now := model.WorthOn(flows, day, book)
		earned := model.EarningsBetween(flows, worth.Day, day)
		m := usecase.NetWorthMonth{
			Month: month, Day: day, Total: now.Total,
			Income: earned.Income, Rewards: earned.Rewards, Expense: earned.Expense, Saved: earned.Saved(),
		}
		if rate, ok := earned.SavingRate(); ok {
			m.SavingRate = &rate
		}
		for _, id := range now.Missing {
			m.Missing = append(m.Missing, book.codes[id])
		}
		if c, ok := model.ChangeBetween(flows, worth, now, book); ok {
			m.Change = &usecase.NetWorthChange{
				Total: c.Total, Income: c.Income, Rewards: c.Rewards, Expense: c.Expense, Investment: c.Investment, FX: c.FX,
				Opening: c.Opening, Correction: c.Correction, Other: c.Other(),
			}
		}
		out.Months = append(out.Months, m)
		worth = now
	}
	out.Total = worth.Total
	out.Lines = book.lines(model.PositionsOn(flows, today), today)
	months := lived(out.Months, today, first)
	out.Savings = savings(months)
	if in.Goal {
		if err := s.goal(ctx, &out, book.places); err != nil {
			return reading{}, err
		}
	}
	if in.Mix {
		if err := s.mix(ctx, &out, book); err != nil {
			return reading{}, err
		}
	}
	if in.Composition {
		if err := s.compose(ctx, &out, book, today, months); err != nil {
			return reading{}, err
		}
	}
	return reading{out: out, book: book, lived: months}, nil
}

// lines values the positions.
func (b *priceBook) lines(positions []model.Position, day time.Time) []usecase.NetWorthLine {
	lines := make([]usecase.NetWorthLine, len(positions))
	for i, p := range positions {
		l := usecase.NetWorthLine{
			InstrumentID: p.InstrumentID, Code: b.codes[p.InstrumentID], Held: p.Held, Unbilled: p.Unbilled, Dealings: p.Dealings, Quantity: p.Quantity(),
		}
		if price, ok := b.priceOn(p.InstrumentID, day); ok {
			value, _ := b.Value(p.InstrumentID, l.Quantity, day)
			l.Price, l.PriceOn, l.Value = &price.Value, &price.On, &value
		}
		lines[i] = l
	}
	slices.SortStableFunc(lines, func(a, b usecase.NetWorthLine) int {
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
	return lines
}

// maxPriceAge is how old a price may be: the days that markets are closed together, the new
// year among them, are fewer.
const maxPriceAge = 14 * 24 * time.Hour

// movedInstruments are those that something happened to.
type movedInstruments map[uuid.UUID]bool

// priceBook is a model.Valuer with the prices of some days.
type priceBook struct {
	codes    map[uuid.UUID]string
	currency map[uuid.UUID]bool
	kinds    map[uuid.UUID]model.InstrumentKind
	prices   map[uuid.UUID][]rate.Rate // oldest first
	places   int32
}

var _ model.Valuer = (*priceBook)(nil)

// priceBook gets the prices of the instruments, all at once: one that
// has none, or whose source fails, is one without a price, and does not stop the others.
func (s *Service) priceBook(ctx context.Context, moved movedInstruments, from, to time.Time) (*priceBook, error) {
	instruments, err := s.instruments.List(ctx, true)
	if err != nil {
		return nil, fmt.Errorf("list the instruments: %w", err)
	}
	b := &priceBook{
		codes: make(map[uuid.UUID]string), currency: make(map[uuid.UUID]bool), kinds: make(map[uuid.UUID]model.InstrumentKind),
		prices: make(map[uuid.UUID][]rate.Rate),
	}
	type answer struct {
		id     uuid.UUID
		prices []rate.Rate
	}
	answers := make(chan answer)
	asked := 0
	for _, i := range instruments {
		b.currency[i.ID] = i.IsCurrency
		b.codes[i.ID] = i.Code
		b.kinds[i.ID] = i.Kind
		switch {
		case i.ID == model.BaseCurrencyID:
			b.places = int32(i.Decimals)
		case moved[i.ID]:
			asked++
			go func() {
				prices, err := s.prices.Prices(ctx, rate.Instrument{Code: i.Code, Kind: string(i.Kind), IsCurrency: i.IsCurrency}, from.Add(-maxPriceAge), to)
				if err != nil {
					prices = nil
				}
				answers <- answer{i.ID, prices}
			}()
		}
	}
	for range asked {
		a := <-answers
		b.prices[a.id] = a.prices
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return b, nil
}

func (b *priceBook) IsCurrency(id uuid.UUID) bool { return b.currency[id] }

// priceOn is the last price on or before the day that is not too old.
func (b *priceBook) priceOn(id uuid.UUID, day time.Time) (rate.Rate, bool) {
	if id == model.BaseCurrencyID {
		return rate.Rate{Value: decimal.NewFromInt(1), On: day}, true
	}
	prices := b.prices[id]
	i, found := slices.BinarySearchFunc(prices, day, func(r rate.Rate, day time.Time) int { return r.On.Compare(day) })
	if !found {
		i--
	}
	if i < 0 || day.Sub(prices[i].On) > maxPriceAge {
		return rate.Rate{}, false
	}
	return prices[i], true
}

func (b *priceBook) Value(id uuid.UUID, quantity decimal.Decimal, day time.Time) (decimal.Decimal, bool) {
	if quantity.IsZero() {
		return decimal.Zero, true
	}
	price, ok := b.priceOn(id, day)
	if !ok {
		return decimal.Zero, false
	}
	return quantity.Mul(price.Value).Round(b.places), true
}
