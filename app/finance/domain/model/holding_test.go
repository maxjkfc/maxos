package model_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
)

func TestTheCostOfAHoldingIsTheAverageOne(t *testing.T) {
	// The dollar is 30 on the 1st and 31 on the 10th, and the bitcoin 100 and 110.
	market := marketPrices{dollarID: {1: "30", 10: "31"}, coinID: {1: "100", 10: "110"}}
	type p = model.InvestmentPosting
	n := 0
	posting := func(day int, book model.Book, id uuid.UUID, quantity, base string) p {
		return p{Day: time.Date(2026, time.November, day, 0, 0, 0, 0, time.UTC), Book: book, InstrumentID: id,
			Quantity: decimal.RequireFromString(quantity), Base: decimal.RequireFromString(base)}
	}
	trade := func(day int, quantity string, currency uuid.UUID, amount string) []p {
		n++
		out := []p{posting(day, model.BookConversion, coinID, quantity, "0"), posting(day, model.BookConversion, currency, amount, "0")}
		for i := range out {
			out[i].TransactionID, out[i].Kind = uuid.NewSHA1(uuid.Nil, fmt.Append(nil, n)), model.KindTrade
		}
		return out
	}
	shares := func(day int, quantity string) []p {
		x := posting(day, model.BookConversion, coinID, quantity, "0")
		x.Kind = model.KindShareChange
		return []p{x}
	}
	twd := model.BaseCurrencyID
	one := func(x p) []p { return []p{x} }
	for _, tt := range []struct {
		name  string
		moves [][]p
		want  string // quantity, cost, realised
		flags string // estimated, unknown
	}{
		{"two purchases", [][]p{trade(1, "-1", twd, "80"), trade(10, "-3", twd, "400")}, "4 480 0", "false false"},
		{"paid in dollars, at the rate of the day", [][]p{trade(10, "-1", dollarID, "2")}, "1 62 0", "false false"},
		{"a sale takes the average", [][]p{trade(1, "-1", twd, "80"), trade(1, "-1", twd, "120"), trade(10, "0.5", twd, "-90")}, "1.5 150 40", "false false"},
		{"all of it is sold, and nothing of the cost is left", [][]p{trade(1, "-3", twd, "100"), trade(10, "1", twd, "-50"), trade(10, "2", twd, "-90")}, "0 0 40", "false false"},
		{"a sale before the purchase of the same day", [][]p{trade(10, "1", twd, "-90"), trade(10, "-1", twd, "80")}, "0 0 10", "false false"},
		{"more is sold than there is", [][]p{trade(1, "-1", twd, "80"), trade(1, "3", twd, "-300"), trade(10, "-4", twd, "400")}, "2 200 20", "false false"},
		{"a reward costs what it was worth", [][]p{one(posting(10, model.BookReward, coinID, "-1", "-110"))}, "1 110 0", "false false"},
		{"a fee is a sale at what it was worth", [][]p{trade(1, "-1", twd, "80"), one(posting(10, model.BookExpense, coinID, "0.5", "55"))}, "0.5 40 15", "false false"},
		{"an opening balance costs the price of its day", [][]p{one(posting(1, model.BookOpening, coinID, "-2", "0"))}, "2 200 0", "true false"},
		{"what is found keeps the average", [][]p{trade(1, "-1", twd, "80"), one(posting(10, model.BookAdjustment, coinID, "-1", "0"))}, "2 160 0", "false false"},
		{"what is missing too", [][]p{trade(1, "-2", twd, "80"), one(posting(10, model.BookAdjustment, coinID, "1", "0"))}, "1 40 0", "false false"},
		{"a transfer that was missed, put right where it left first", [][]p{
			trade(1, "-1", twd, "80"), trade(1, "1", twd, "-90"), one(posting(1, model.BookAdjustment, coinID, "1", "0")), one(posting(10, model.BookAdjustment, coinID, "-1", "0")),
		}, "0 0 10", "false false"},
		{"and where it arrived first", [][]p{
			trade(1, "-1", twd, "80"), trade(1, "1", twd, "-90"), one(posting(10, model.BookAdjustment, coinID, "-1", "0")), one(posting(10, model.BookAdjustment, coinID, "1", "0")),
		}, "0 0 10", "true false"},
		{"a transfer of all of it that was missed, where it left first", [][]p{
			trade(1, "-1", twd, "80"), one(posting(1, model.BookAdjustment, coinID, "1", "0")), one(posting(10, model.BookAdjustment, coinID, "-1", "0")),
		}, "1 80 0", "false false"},
		{"and sold before it is found", [][]p{
			trade(1, "-1", twd, "80"), one(posting(1, model.BookAdjustment, coinID, "1", "0")), trade(1, "1", twd, "-90"), one(posting(10, model.BookAdjustment, coinID, "-1", "0")),
		}, "0 0 10", "false false"},
		{"part of what was lost is found", [][]p{
			trade(1, "-4", twd, "80"), one(posting(1, model.BookAdjustment, coinID, "2", "0")), trade(10, "-2", twd, "400"), one(posting(10, model.BookAdjustment, coinID, "-1", "0")),
		}, "5 460 0", "false false"},
		{"more is missing than there is", [][]p{
			trade(1, "-1", twd, "80"), one(posting(1, model.BookAdjustment, coinID, "3", "0")), trade(10, "-1", twd, "90"), one(posting(10, model.BookAdjustment, coinID, "-3", "0")),
		}, "2 170 0", "false false"},
		{"what is found of nothing costs the price", [][]p{one(posting(10, model.BookAdjustment, coinID, "-1", "0"))}, "1 110 0", "true false"},
		{"a rate is missing", [][]p{trade(5, "-1", dollarID, "2")}, "1 0 0", "false true"},
		{"a split leaves the cost, and comes before the trades of its day", [][]p{
			trade(1, "-10", twd, "800"), trade(10, "20", twd, "-500"), shares(10, "-30"),
		}, "20 400 100", "false false"},
		{"a reverse split of an account that a move to was not recorded", [][]p{
			trade(1, "-100", twd, "1000"), one(posting(1, model.BookAdjustment, coinID, "100", "0")), shares(10, "90"), one(posting(10, model.BookAdjustment, coinID, "-100", "0")),
		}, "10 1000 0", "false false"},
		{"and when the account it was moved from is put right last", [][]p{
			trade(1, "-100", twd, "1000"), shares(10, "90"), one(posting(10, model.BookAdjustment, coinID, "-100", "0")), one(posting(10, model.BookAdjustment, coinID, "100", "0")),
		}, "10 1000 0", "false false"},
		{"a split of such an account", [][]p{
			trade(1, "-100", twd, "1000"), one(posting(1, model.BookAdjustment, coinID, "100", "0")), shares(10, "-300"), one(posting(10, model.BookAdjustment, coinID, "-100", "0")),
		}, "400 1000 0", "false false"},
		{"new shares of nothing cost the price", [][]p{shares(10, "-50"), one(posting(10, model.BookAdjustment, coinID, "-1000", "0"))}, "1050 115500 0", "true false"},
		{"new shares of nothing without a price", [][]p{shares(5, "-50")}, "50 0 0", "true true"},
		{"a reverse split of nothing is no sale, and leaves the cost in doubt", [][]p{shares(1, "90"), one(posting(10, model.BookOpening, coinID, "-100", "0"))}, "10 11000 0", "true false"},
		{"of what was bought too", [][]p{shares(1, "90"), trade(10, "-100", twd, "1000")}, "10 1000 0", "true false"},
		{"until it is put right", [][]p{shares(1, "90"), trade(1, "-100", twd, "1000"), one(posting(10, model.BookAdjustment, coinID, "-90", "0"))}, "100 1000 0", "false false"},
		{"and while some of it was lost", [][]p{
			trade(1, "-100", twd, "1000"), one(posting(1, model.BookAdjustment, coinID, "100", "0")), trade(1, "4", twd, "-400"), shares(10, "-300"),
		}, "296 32560 -40", "true false"},
		{"more was sold than there is, and then it is split", [][]p{trade(1, "10", twd, "-900"), shares(10, "-30")}, "20 2200 -200", "true false"},
		{"a reverse split too", [][]p{trade(1, "-10", twd, "800"), trade(10, "1", twd, "-500"), shares(10, "8")}, "1 400 100", "false false"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var postings []p
			for _, m := range tt.moves {
				postings = append(postings, m...)
			}
			got := model.HoldingsOf(postings, nil, market)
			if len(got) != 1 || got[0].InstrumentID != coinID {
				t.Fatalf("holdings %+v, want the one that is no currency", got)
			}
			h := got[0]
			if s := fmt.Sprint(h.Quantity, h.Cost, h.Realised); s != tt.want {
				t.Errorf("quantity, cost and realised are %s, want %s", s, tt.want)
			}
			if s := fmt.Sprint(h.Estimated, h.Unknown); s != tt.flags {
				t.Errorf("estimated and unknown are %s, want %s", s, tt.flags)
			}
		})
	}
}

func TestTheOwnerSaysWhatAHoldingCost(t *testing.T) {
	market := marketPrices{coinID: {1: "100", 10: "110"}}
	type p = model.InvestmentPosting
	on := func(day int) time.Time { return time.Date(2026, time.November, day, 0, 0, 0, 0, time.UTC) }
	n := 0
	trade := func(day int, quantity, amount string) []p {
		n++
		id := uuid.NewSHA1(uuid.Nil, fmt.Append(nil, n))
		return []p{
			{TransactionID: id, Day: on(day), Kind: model.KindTrade, Book: model.BookConversion, InstrumentID: coinID, Quantity: decimal.RequireFromString(quantity)},
			{TransactionID: id, Day: on(day), Kind: model.KindTrade, Book: model.BookConversion, InstrumentID: model.BaseCurrencyID, Quantity: decimal.RequireFromString(amount)},
		}
	}
	one := func(day int, book model.Book, quantity string) []p {
		return []p{{Day: on(day), Book: book, InstrumentID: coinID, Quantity: decimal.RequireFromString(quantity)}}
	}
	shares := func(day int, quantity string) []p {
		x := one(day, model.BookConversion, quantity)
		x[0].Kind = model.KindShareChange
		return x
	}
	inDollars := func(t []p) []p {
		t[1].InstrumentID = dollarID
		return t
	}
	basis := func(day int, cost string) model.CostBasis {
		return model.CostBasis{InstrumentID: coinID, AsOf: on(day), UnitCost: decimal.RequireFromString(cost)}
	}
	for _, tt := range []struct {
		name  string
		moves [][]p
		bases []model.CostBasis
		want  string // quantity, cost, realised, whether the cost is estimated and unknown and the realised gain unknown, and what else is so
	}{
		{"in place of an estimate", [][]p{one(1, model.BookOpening, "-2")}, []model.CostBasis{basis(5, "70")}, "2 140 0 false false false"},
		{"what was sold at an estimate stays one", [][]p{one(1, model.BookOpening, "-2"), trade(4, "1", "-90")}, []model.CostBasis{basis(5, "70")}, "1 70 -10 false false false estimated"},
		{"a gain of before the cost was not known", [][]p{trade(1, "-1", "80"), trade(2, "1", "-90"), one(3, model.BookOpening, "-2")}, []model.CostBasis{basis(5, "70")}, "2 140 10 false false false"},
		{"a sale of the same day goes at it", [][]p{trade(1, "-2", "160"), trade(5, "1", "-100")}, []model.CostBasis{basis(5, "70")}, "1 70 30 false false false"},
		{"at the end of its day", [][]p{trade(5, "-2", "160")}, []model.CostBasis{basis(5, "70")}, "2 140 0 false false false"},
		{"and later trades go on from it", [][]p{trade(1, "-2", "160"), trade(6, "-2", "260"), trade(7, "1", "-120")}, []model.CostBasis{basis(5, "70")}, "3 300 20 false false false"},
		{"a gain of before stays", [][]p{trade(1, "-2", "160"), trade(2, "1", "-100")}, []model.CostBasis{basis(5, "70")}, "1 70 20 false false false"},
		{"the last one counts, in whatever order they are given", [][]p{trade(1, "-2", "160")}, []model.CostBasis{basis(6, "50"), basis(5, "70")}, "2 100 0 false false false"},
		{"a quantity put right later keeps it", [][]p{trade(1, "-2", "160"), one(6, model.BookAdjustment, "-0.5")}, []model.CostBasis{basis(5, "70")}, "2.5 175 0 false false false"},
		{"and one of before too", [][]p{trade(1, "-2", "160"), one(4, model.BookAdjustment, "-0.5")}, []model.CostBasis{basis(5, "70")}, "2.5 175 0 false false false"},
		{"what was lost before and found after", [][]p{trade(1, "-2", "160"), one(4, model.BookAdjustment, "1"), one(6, model.BookAdjustment, "-1")}, []model.CostBasis{basis(5, "70")}, "2 140 0 false false false"},
		{"in place of what was not known", [][]p{one(3, model.BookOpening, "-2")}, []model.CostBasis{basis(5, "70")}, "2 140 0 false false false"},
		{"but what was sold of it is not", [][]p{one(3, model.BookOpening, "-2"), trade(4, "1", "-90")}, []model.CostBasis{basis(5, "70")}, "1 70 90 false false true estimated"},
		{"what was sold before it was there, filled at an estimate", [][]p{trade(1, "1", "-90"), one(10, model.BookAdjustment, "-3")}, []model.CostBasis{basis(11, "70")}, "2 140 -20 false false false estimated"},
		{"more than all of it is sold", [][]p{trade(1, "-1", "80"), trade(6, "1.01", "-90"), trade(7, "-1.01", "500")}, []model.CostBasis{basis(5, "70")}, "1 495.0495049504950495 15.0495049504950495 false false false unset"},
		{"a sale for what has no rate", [][]p{trade(1, "-2", "160"), inDollars(trade(5, "1", "-3"))}, []model.CostBasis{basis(5, "70")}, "1 70 -70 false false true"},
		{"nothing is left of it", [][]p{trade(1, "-1", "80"), trade(6, "1", "-90"), trade(7, "-1", "500")}, []model.CostBasis{basis(5, "70")}, "1 500 20 false false false unset"},
		{"of the new shares on the day of a reverse split", [][]p{trade(1, "-10", "800"), shares(5, "8")}, []model.CostBasis{basis(5, "70")}, "2 140 0 false false false"},
		{"of nothing", [][]p{trade(1, "-2", "160"), trade(2, "2", "-200"), trade(6, "-1", "50")}, []model.CostBasis{basis(5, "70")}, "1 50 40 false false false unset"},
		{"of before there was any", [][]p{trade(6, "-1", "50")}, []model.CostBasis{basis(5, "70")}, "1 50 0 false false false unset"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var postings []p
			for _, m := range tt.moves {
				postings = append(postings, m...)
			}
			h := model.HoldingsOf(postings, tt.bases, market)[0]
			s := fmt.Sprint(h.Quantity, h.Cost, h.Realised, h.Estimated, h.Unknown, h.RealisedUnknown)
			if h.RealisedEstimated {
				s += " estimated"
			}
			if h.CostSetOn == nil {
				s += " unset"
			}
			if s != tt.want {
				t.Errorf("got %s, want %s", s, tt.want)
			}
		})
	}
}

// twoCoins has nothing but what is no currency.
type twoCoins struct{ marketPrices }

func (twoCoins) IsCurrency(uuid.UUID) bool { return false }

func TestTheCostOfOneHoldingIsNotThatOfAnother(t *testing.T) {
	other := uuid.NewSHA1(uuid.Nil, []byte("other"))
	market := twoCoins{marketPrices{coinID: {1: "100"}, other: {1: "10"}}}
	on := func(day int) time.Time { return time.Date(2026, time.November, day, 0, 0, 0, 0, time.UTC) }
	opening := func(day int, id uuid.UUID, quantity string) model.InvestmentPosting {
		return model.InvestmentPosting{Day: on(day), Book: model.BookOpening, InstrumentID: id, Quantity: decimal.RequireFromString(quantity)}
	}
	got := model.HoldingsOf([]model.InvestmentPosting{opening(1, coinID, "-1"), opening(1, other, "-1"), opening(1, coinID, "-1")}, []model.CostBasis{
		{InstrumentID: other, AsOf: on(3), UnitCost: decimal.NewFromInt(7)}, {InstrumentID: coinID, AsOf: on(2), UnitCost: decimal.NewFromInt(70)},
	}, market)
	if len(got) != 2 || got[0].Cost.String() != "140" || !got[0].CostSetOn.Equal(on(2)) || got[1].Cost.String() != "7" || !got[1].CostSetOn.Equal(on(3)) {
		t.Errorf("holdings %+v", got)
	}
}

// TestTheAverageIsOfWhatCarriesTheCost: one was taken away by a reconciliation that is there
// all the same, until another finds it.
func TestTheAverageIsOfWhatCarriesTheCost(t *testing.T) {
	day := time.Date(2026, time.November, 1, 0, 0, 0, 0, time.UTC)
	p := func(book model.Book, quantity string, after int) model.InvestmentPosting {
		return model.InvestmentPosting{Day: day.AddDate(0, 0, after), Book: book, InstrumentID: coinID, Quantity: decimal.RequireFromString(quantity)}
	}
	h := model.HoldingsOf([]model.InvestmentPosting{p(model.BookAdjustment, "1", 0), p(model.BookOpening, "-3", 0), p(model.BookAdjustment, "4", 1), p(model.BookOpening, "-3", 2)},
		[]model.CostBasis{{InstrumentID: coinID, AsOf: day.AddDate(0, 0, 3), UnitCost: decimal.NewFromInt(70)}}, marketPrices{coinID: {1: "100"}})[0]
	if h.AverageCost().String() != "70" {
		t.Errorf("the average is %s of %s, want 70", h.AverageCost(), h.Quantity)
	}
}
