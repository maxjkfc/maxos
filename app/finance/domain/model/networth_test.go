package model_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
)

var (
	dollarID = uuid.MustParse("00000000-0000-7000-8000-000000000101")
	coinID   = uuid.MustParse("00000000-0000-7000-8000-000000000102")
)

// marketPrices are what the dollar and the bitcoin are worth by the day of the month.
type marketPrices map[uuid.UUID]map[int]string

func (p marketPrices) IsCurrency(id uuid.UUID) bool { return id != coinID }

func (p marketPrices) Value(id uuid.UUID, quantity decimal.Decimal, day time.Time) (decimal.Decimal, bool) {
	if quantity.IsZero() || id == model.BaseCurrencyID {
		return quantity, true
	}
	price, ok := p[id][day.Day()]
	if !ok {
		return decimal.Zero, false
	}
	return quantity.Mul(decimal.RequireFromString(price)), true
}

func TestWhatHappensToTheNetWorthIsOfItsOwnSource(t *testing.T) {
	twd := model.BaseCurrencyID
	on := func(day int) time.Time { return time.Date(2026, time.November, day, 0, 0, 0, 0, time.UTC) }
	flow := func(kind model.Kind, book model.Book, id uuid.UUID, quantity, base string) model.Flow {
		return model.Flow{Day: on(10), Kind: kind, Book: book, InstrumentID: id, Quantity: decimal.RequireFromString(quantity), Base: decimal.RequireFromString(base)}
	}
	// The dollar goes from 30 to 31 to 32, and the bitcoin from 100 to 110 to 130, on the 1st, the
	// 10th and the 20th. Before the 1st there are 1,000 TWD, 10 USD and 1 BTC: 1,400 in all, and 1,450
	// on the 20th when nothing happens: 20 of the rate and 30 of the bitcoin.
	market := marketPrices{dollarID: {1: "30", 10: "31", 20: "32"}, coinID: {1: "100", 10: "110", 20: "130"}}
	start := []model.Flow{
		{Day: on(1), Kind: model.KindOpening, Book: model.BookAccount, InstrumentID: twd, Quantity: decimal.NewFromInt(1000)},
		{Day: on(1), Kind: model.KindOpening, Book: model.BookAccount, InstrumentID: dollarID, Quantity: decimal.NewFromInt(10)},
		{Day: on(1), Kind: model.KindOpening, Book: model.BookAccount, InstrumentID: coinID, Quantity: decimal.NewFromInt(1)},
	}
	const (
		acc, exp, inc, rew, deal = model.BookAccount, model.BookExpense, model.BookIncome, model.BookReward, model.BookDealing
		inst, conv, open, adj    = model.BookInstalment, model.BookConversion, model.BookOpening, model.BookAdjustment
	)
	for _, tt := range []struct {
		name  string
		flows []model.Flow
		want  string // total, income, rewards, expense, investment, fx, opening, correction
	}{
		{"nothing", nil, "50 0 0 0 30 20 0 0"},
		{"an income", []model.Flow{flow("income", acc, twd, "70", "0"), flow("income", inc, twd, "-70", "-70")}, "120 70 0 0 30 20 0 0"},
		{"an income in dollars, which then rise", []model.Flow{flow("income", acc, dollarID, "2", "0"), flow("income", inc, dollarID, "-2", "-62")}, "114 62 0 0 30 22 0 0"},
		{"an expense", []model.Flow{flow("expense", acc, twd, "-70", "0"), flow("expense", exp, twd, "70", "70")}, "-20 0 0 70 30 20 0 0"},
		{"a refund", []model.Flow{flow("expense", acc, twd, "70", "0"), flow("expense", exp, twd, "-70", "-70")}, "120 0 0 -70 30 20 0 0"},
		{"an expense that is instalments, none of them due", []model.Flow{flow("expense", inst, twd, "-300", "0"), flow("expense", exp, twd, "300", "300")}, "-250 0 0 300 30 20 0 0"},
		{"an instalment that falls due", []model.Flow{flow("instalment", inst, twd, "100", "0"), flow("instalment", acc, twd, "-100", "0")}, "50 0 0 0 30 20 0 0"},
		{"dollars that are lent", []model.Flow{flow("dealing", acc, dollarID, "-5", "0"), flow("dealing", deal, dollarID, "5", "0")}, "50 0 0 0 30 20 0 0"},
		{"an expense that another paid", []model.Flow{flow("expense", deal, dollarID, "-5", "0"), flow("expense", exp, dollarID, "5", "155")}, "-110 0 0 155 30 15 0 0"},
		{"a reward in bitcoin", []model.Flow{flow("reward", acc, coinID, "1", "0"), flow("reward", rew, coinID, "-1", "-110")}, "180 0 110 0 50 20 0 0"},
		{"a fee in bitcoin", []model.Flow{flow("transfer", acc, coinID, "-0.5", "0"), flow("transfer", exp, coinID, "0.5", "55")}, "-15 0 0 55 20 20 0 0"},
		{"a purchase", []model.Flow{
			flow("trade", acc, dollarID, "-4", "0"), flow("trade", conv, dollarID, "4", "0"), flow("trade", conv, coinID, "-1", "0"), flow("trade", acc, coinID, "1", "0"),
		}, "52 0 0 0 36 16 0 0"},
		{"an exchange under the rate", []model.Flow{
			flow("exchange", acc, twd, "-100", "0"), flow("exchange", conv, twd, "100", "0"), flow("exchange", conv, dollarID, "-3", "0"), flow("exchange", acc, dollarID, "3", "0"),
		}, "46 0 0 0 30 16 0 0"},
		{"a balance that is first recorded", []model.Flow{flow("opening", acc, dollarID, "10", "0"), flow("opening", open, dollarID, "-10", "0")}, "370 0 0 0 30 30 310 0"},
		{"a quantity that was found", []model.Flow{flow("reconciliation", acc, coinID, "1", "0"), flow("reconciliation", adj, coinID, "-1", "0")}, "180 0 0 0 50 20 0 110"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			flows := slices.Concat(start, tt.flows)
			from, to := model.WorthOn(flows, on(1), market), model.WorthOn(flows, on(20), market)
			if !from.Total.Equal(decimal.NewFromInt(1400)) {
				t.Fatalf("starts at %s, want 1400", from.Total)
			}
			c, ok := model.ChangeBetween(flows, from, to, market)
			got := fmt.Sprint(c.Total, c.Income, c.Rewards, c.Expense, c.Investment, c.FX, c.Opening, c.Correction)
			if !ok || got != tt.want {
				t.Errorf("total, income, rewards, expense, investment, fx, opening and correction are\n%s, %v, want\n%s", got, ok, tt.want)
			}
		})
	}

	t.Run("a price that a day needs is missing", func(t *testing.T) {
		delete(market[dollarID], 10)
		flows := slices.Concat(start, []model.Flow{flow("trade", conv, dollarID, "4", "0"), flow("trade", conv, coinID, "-1", "0")})
		if _, ok := model.ChangeBetween(flows, model.WorthOn(flows, on(1), market), model.WorthOn(flows, on(20), market), market); ok {
			t.Error("a trade of a day without a rate is explained")
		}
	})
}

func TestAShareOfTheNetWorthIsAPercentageOnlyOfOneThatIsAboveNothing(t *testing.T) {
	for _, tt := range []struct{ part, whole, want string }{
		{"1", "3", "33.3"}, {"2", "3", "66.7"}, {"-50", "200", "-25"}, {"300", "200", "150"}, {"0", "200", "0"},
		{"1", "0", ""}, {"1", "-5", ""},
	} {
		got, ok := model.PercentOf(decimal.RequireFromString(tt.part), decimal.RequireFromString(tt.whole))
		if ok != (tt.want != "") || (ok && !got.Equal(decimal.RequireFromString(tt.want))) {
			t.Errorf("%s of %s is %s, %v, want %q", tt.part, tt.whole, got, ok, tt.want)
		}
	}
}

func TestPartsThatWereRoundedAreSettledToAddUpToTheWhole(t *testing.T) {
	for _, tt := range []struct {
		name, whole string
		parts       []string
		want        string
	}{
		{"three thirds lack a cent, which the first of the largest gets", "100.00", []string{"33.33", "33.33", "33.33"}, "[33.34 33.33 33.33]"},
		{"what is over is taken from the largest", "10", []string{"3", "6", "2"}, "[3 5 2]"},
		{"a debt is the largest by its size", "-90", []string{"10", "-101"}, "[10 -100]"},
		{"parts that add up are left", "5", []string{"2", "3"}, "[2 3]"},
		{"none", "5", nil, "[]"},
	} {
		parts := make([]decimal.Decimal, len(tt.parts))
		for i, p := range tt.parts {
			parts[i] = decimal.RequireFromString(p)
		}
		model.SettleParts(decimal.RequireFromString(tt.whole), parts)
		if got := fmt.Sprint(parts); got != tt.want {
			t.Errorf("%s: %s, want %s", tt.name, got, tt.want)
		}
	}
}
