package model_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
)

func TestTheReturnWeighsMoneyByHowLongItWasIn(t *testing.T) {
	start := time.Date(2025, time.January, 1, 0, 0, 0, 0, time.UTC)
	type pay struct {
		after  int // days
		amount string
	}
	for _, tt := range []struct {
		name     string
		payments []pay
		value    string
		after    int
		closed   bool
		want     string // percent, annualised, the day it is since; empty for none
	}{
		{"a tenth more after a year", []pay{{0, "100"}}, "110", 365, false, "10 true 0"},
		{"a fifth and a bit more after two years is a tenth a year", []pay{{0, "100"}}, "121", 730, false, "10 true 0"},
		{"less than a year is not made into one", []pay{{0, "100"}}, "105", 73, false, "5 false 0"},
		{"a loss", []pay{{0, "100"}}, "80", 100, false, "-20 false 0"},
		// 100g² + 100g = 230
		{"money that came later weighs less", []pay{{0, "100"}, {365, "100"}}, "230", 730, false, "9.7 true 0"},
		{"they need not come in order", []pay{{365, "100"}, {0, "100"}}, "230", 730, false, "9.7 true 0"},
		{"bought and worth more on the same day", []pay{{0, "100"}}, "103", 0, false, "3 false 0"},
		// What is bought and sold on one day was in, whichever is told first.
		{"bought and sold on one day at a loss", []pay{{0, "1000"}, {0, "-900"}}, "0", 50, true, "-10 false 0"},
		{"at a small loss", []pay{{0, "-999"}, {0, "1000"}}, "0", 50, true, "-0.1 false 0"},
		{"at a gain", []pay{{0, "1000"}, {0, "-1100"}}, "0", 50, true, "10 false 0"},
		{"sold, which ends it on that day whatever today is", []pay{{0, "100"}, {365, "-120"}}, "0", 900, true, "20 true 0"},
		{"sold within the year", []pay{{0, "100"}, {73, "-110"}}, "0", 900, true, "10 false 0"},
		{"part of it was sold for what all of it cost", []pay{{0, "100"}, {365, "-100"}}, "100", 730, false, "61.8 true 0"},
		// 5/√g + 100/g = 100, with the dividend half way
		{"a dividend is money that came out", []pay{{0, "100"}, {365, "-5"}}, "100", 730, false, "2.5 true 0"},
		{"it begins with the first payment", []pay{{100, "100"}}, "110", 465, false, "10 true 100"},
		// No rate of a year makes these even: they are of the whole time.
		{"all of it is lost, and still held", []pay{{0, "100"}}, "0", 400, false, "-100 false 0"},
		{"part was sold for little, and the rest held until it was worth nothing", []pay{{0, "100"}, {30, "-10"}}, "0", 1095, false, "-90 false 0"},
		{"all of it was given away", []pay{{0, "100"}, {30, "0"}}, "0", 400, true, "-100 false 0"},
		// Money that was in for two weeks is not made to have been in for the whole time.
		{"two weeks", []pay{{0, "1000"}, {14, "-1100"}}, "0", 500, true, "10 false 0"},
		{"two weeks, and a dividend long after", []pay{{0, "1000"}, {14, "-1100"}, {60, "-10"}}, "0", 500, true, "11 false 0"},
		{"two weeks, and a purchase long after", []pay{{0, "1000"}, {14, "-1100"}, {290, "1000"}}, "1000", 300, false, "10 false 0"},
		{"two weeks of two years", []pay{{0, "1000"}, {14, "-1100"}, {720, "1000"}}, "1000", 730, false, "10 false 0"},
		{"a purchase of today that is worth a little less", []pay{{0, "100"}, {30, "-90"}, {300, "1000"}}, "995", 300, false, "-1.5 false 0"},
		{"a gain that was taken out, and a purchase of today", []pay{{0, "100"}, {30, "-300"}, {300, "1000"}}, "995", 300, false, "19.5 false 0"},
		{"a little that was held, and much that was bought today", []pay{{0, "100"}, {300, "100000"}}, "99000", 300, false, "-1.1 false 0"},
		{"nothing was paid", nil, "100", 10, false, ""},
		{"nothing was paid for what is there", []pay{{0, "0"}}, "100", 10, false, ""},
		{"more came out than there is, with nothing put in", []pay{{0, "-50"}}, "100", 10, false, ""},
		{"what is left is owed", []pay{{0, "100"}}, "-10", 10, false, ""},
		// What was sold before it was recorded is paid for when it is bought back: a loss is a loss.
		{"sold before it was recorded, and bought back for more", []pay{{0, "-300"}, {10, "400"}}, "0", 20, true, "-25 false 0"},
		{"and for less", []pay{{0, "-400"}, {10, "300"}}, "0", 20, true, "33.3 false 0"},
		{"more was sold than there was, and bought back", []pay{{0, "80"}, {0, "-300"}, {9, "400"}}, "220", 13, false, "10 false 0"},
		{"sold for more than was in, bought back for less, and sold", []pay{{0, "100"}, {10, "-500"}, {50, "300"}}, "0", 60, true, "33.3 false 0"},
		{"and the same over years is still no rate of a year", []pay{{0, "-400"}, {800, "300"}}, "0", 1600, true, "33.3 false 0"},
	} {
		payments := make([]model.Payment, len(tt.payments))
		for i, p := range tt.payments {
			payments[i] = model.Payment{Day: start.AddDate(0, 0, p.after), Amount: decimal.RequireFromString(p.amount)}
		}
		r, ok := model.ReturnOf(payments, decimal.RequireFromString(tt.value), start.AddDate(0, 0, tt.after), tt.closed)
		got := ""
		if ok {
			got = fmt.Sprint(r.Percent, " ", r.Annualised, " ", int(r.Since.Sub(start).Hours()/24))
		}
		if got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestTheReturnOfSeveralTogetherCountsMoneyThatMovedBetweenThemOnce(t *testing.T) {
	start := time.Date(2025, time.January, 1, 0, 0, 0, 0, time.UTC)
	pay := func(after int, amount string) model.Payment {
		return model.Payment{Day: start.AddDate(0, 0, after), Amount: decimal.RequireFromString(amount)}
	}
	for _, tt := range []struct {
		name   string
		each   [][]model.Payment
		value  string
		after  int
		closed bool
		want   string
	}{
		// 1,000 became 1,100, which bought another that is worth 1,210: 210 on the 1,100 that the
		// second had in, and not on 2,100.
		{"one is sold for what another is bought with", [][]model.Payment{{pay(0, "1000"), pay(100, "-1100")}, {pay(100, "1100")}}, "1210", 200, false, "19.1 false 0"},
		{"two that are held together are both in", [][]model.Payment{{pay(0, "1000")}, {pay(10, "1000")}}, "2200", 200, false, "10 false 0"},
		// 800 are in, and another 400 for a day, which come back as 440.
		{"one of them was bought and sold on one day", [][]model.Payment{{pay(0, "800")}, {pay(50, "400"), pay(50, "-440")}}, "800", 100, false, "5 false 0"},
		{"and that one alone", [][]model.Payment{{pay(50, "400"), pay(50, "-440")}}, "0", 100, true, "10 false 50"},
		{"none", nil, "0", 10, true, ""},
	} {
		r, ok := model.ReturnOfAll(tt.each, decimal.RequireFromString(tt.value), start.AddDate(0, 0, tt.after), tt.closed)
		got := ""
		if ok {
			got = fmt.Sprint(r.Percent, " ", r.Annualised, " ", int(r.Since.Sub(start).Hours()/24))
		}
		if got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestAHoldingRemembersWhatWasPaidForItAndWhatItGave(t *testing.T) {
	// The dollar is 30 on the 1st and 31 on the 10th, and the bitcoin 100 and 110.
	market := marketPrices{dollarID: {1: "30", 10: "31"}, coinID: {1: "100", 10: "110"}}
	type p = model.InvestmentPosting
	n := 0
	posting := func(day int, book model.Book, id uuid.UUID, quantity string) p {
		return p{Day: time.Date(2026, time.November, day, 0, 0, 0, 0, time.UTC), Book: book, InstrumentID: id, Quantity: decimal.RequireFromString(quantity)}
	}
	trade := func(day int, quantity string, currency uuid.UUID, amount string) []p {
		n++
		out := []p{posting(day, model.BookConversion, coinID, quantity), posting(day, model.BookConversion, currency, amount)}
		for i := range out {
			out[i].TransactionID, out[i].Kind = uuid.NewSHA1(uuid.Nil, fmt.Append(nil, n)), model.KindTrade
		}
		return out
	}
	one := func(x p) []p { return []p{x} }
	shares := posting(5, model.BookConversion, coinID, "-4")
	shares.Kind = model.KindShareChange
	twd := model.BaseCurrencyID
	basis := func(day int, cost string) []model.CostBasis {
		return []model.CostBasis{{InstrumentID: coinID, AsOf: time.Date(2026, time.November, day, 0, 0, 0, 0, time.UTC), UnitCost: decimal.RequireFromString(cost)}}
	}
	for _, tt := range []struct {
		name  string
		moves [][]p
		bases []model.CostBasis
		want  string // each payment as day=amount, whether one is unknown, the day they begin
	}{
		{"purchases and a sale", [][]p{trade(1, "-2", twd, "160"), trade(10, "-1", twd, "120"), trade(10, "1", twd, "-150")}, nil, "1=160 10=120 10=-150 false <nil>"},
		{"paid in dollars, at the rate of the day", [][]p{trade(10, "-1", dollarID, "2")}, nil, "10=62 false <nil>"},
		{"more is sold than there is, and bought back", [][]p{trade(1, "-1", twd, "80"), trade(1, "3", twd, "-300"), trade(10, "-4", twd, "400")}, nil, "1=80 1=-300 10=400 false <nil>"},
		{"an opening balance is paid the price of its day", [][]p{one(posting(1, model.BookOpening, coinID, "-2"))}, nil, "1=200 false <nil>"},
		{"what is found is paid the average", [][]p{trade(1, "-1", twd, "80"), one(posting(10, model.BookAdjustment, coinID, "-1"))}, nil, "1=80 10=80 false <nil>"},
		{"what goes missing gives back what it cost", [][]p{trade(1, "-2", twd, "80"), one(posting(10, model.BookAdjustment, coinID, "1"))}, nil, "1=80 10=-40 false <nil>"},
		{"a split is no payment", [][]p{trade(1, "-1", twd, "80"), one(shares)}, nil, "1=80 false <nil>"},
		// A transfer between two accounts that was missed, and each put right: no money moved.
		{"found in one account and missed in the other on one day", [][]p{trade(1, "-2", twd, "160"), one(posting(10, model.BookAdjustment, coinID, "-2")), one(posting(10, model.BookAdjustment, coinID, "2"))}, nil, "1=160 false <nil>"},
		{"missed first, and found later", [][]p{trade(1, "-2", twd, "160"), one(posting(5, model.BookAdjustment, coinID, "2")), one(posting(10, model.BookAdjustment, coinID, "-2"))}, nil, "1=160 false <nil>"},
		{"found first, and missed later", [][]p{trade(1, "-2", twd, "160"), one(posting(5, model.BookAdjustment, coinID, "-2")), one(posting(10, model.BookAdjustment, coinID, "2"))}, nil, "1=160 false <nil>"},
		{"more is found than is missed", [][]p{trade(1, "-2", twd, "160"), one(posting(5, model.BookAdjustment, coinID, "-2")), one(posting(10, model.BookAdjustment, coinID, "1"))}, nil, "1=160 5=80 false <nil>"},
		{"what is found and then sold was in", [][]p{trade(1, "-2", twd, "160"), one(posting(5, model.BookAdjustment, coinID, "-2")), trade(10, "2", twd, "-200")}, nil, "1=160 5=160 10=-200 false <nil>"},
		{"a rate is missing", [][]p{trade(5, "-1", dollarID, "2")}, nil, "true <nil>"},
		{"a cost that was set is the one payment that they begin with", [][]p{trade(1, "-2", twd, "160"), trade(10, "-1", twd, "120")}, basis(5, "50"), "5=100 10=120 false 2026-11-05"},
		{"and makes up for a rate that was missing", [][]p{trade(5, "-1", dollarID, "2"), trade(10, "1", twd, "-90")}, basis(5, "70"), "5=70 10=-90 false 2026-11-05"},
		{"one of the day of the last of them too", [][]p{trade(1, "-2", twd, "160")}, basis(10, "70"), "10=140 false 2026-11-10"},
		{"a cost of nothing is no payment, and what comes after cannot be told of", [][]p{trade(1, "-2", twd, "160"), trade(10, "-1", twd, "120")}, basis(5, "0"), "10=120 true 2026-11-05"},
	} {
		var postings []p
		for _, m := range tt.moves {
			postings = append(postings, m...)
		}
		holdings := model.HoldingsOf(postings, tt.bases, market)
		if len(holdings) != 1 {
			t.Fatalf("%s: %d holdings", tt.name, len(holdings))
		}
		h := holdings[0]
		got := ""
		for _, pay := range h.Payments {
			got += fmt.Sprint(pay.Day.Day(), "=", pay.Amount, " ")
		}
		from := "<nil>"
		if h.ReturnFrom != nil {
			from = h.ReturnFrom.Format(time.DateOnly)
		}
		if got += fmt.Sprint(h.PaymentsUnknown, " ", from); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestMoneyIsMirroredAtThePricesOfItsDays(t *testing.T) {
	at := func(month time.Month, day int) time.Time { return time.Date(2026, month, day, 0, 0, 0, 0, time.UTC) }
	prices := map[time.Time]string{at(1, 5): "40", at(2, 5): "50", at(3, 5): "60", at(6, 1): "80"}
	price := func(day time.Time) (decimal.Decimal, bool) {
		p, ok := prices[day]
		if !ok {
			return decimal.Zero, false
		}
		return decimal.RequireFromString(p), true
	}
	// paid are payments on the 5th of January, of February and of March.
	paid := func(amounts ...string) []model.Payment {
		var out []model.Payment
		for i, a := range amounts {
			out = append(out, model.Payment{Day: at(time.Month(1+i), 5), Amount: decimal.RequireFromString(a)})
		}
		return out
	}
	// 20 units and 8 more, less 10, at 80; in whatever order they are given.
	in := paid("800", "400", "-600")
	for _, payments := range [][]model.Payment{in, {in[2], in[0], in[1]}} {
		if value, err := model.Mirrored(payments, price, at(6, 1)); err != nil || !value.Equal(decimal.NewFromInt(1440)) {
			t.Errorf("mirrored %s, %v", value, err)
		}
	}
	// All that was bought is sold again: nothing is left, which is worth nothing.
	if value, err := model.Mirrored(paid("800", "-1000"), price, at(6, 1)); err != nil || !value.IsZero() {
		t.Errorf("sold out: %s, %v", value, err)
	}
	// What comes to nothing leaves nothing, though the divisions do not come out even: 100 at 30
	// buys a third more than three, which two sales of 50 take away, and more is bought after.
	uneven := []model.Payment{
		{Day: at(1, 5), Amount: decimal.NewFromInt(100)}, {Day: at(1, 5), Amount: decimal.NewFromInt(-50)}, {Day: at(1, 5), Amount: decimal.NewFromInt(-50)},
		{Day: at(2, 5), Amount: decimal.NewFromInt(500)},
	}
	thirds := func(day time.Time) (decimal.Decimal, bool) {
		if day.Equal(at(1, 5)) {
			return decimal.NewFromInt(30), true
		}
		return price(day)
	}
	if value, err := model.Mirrored(uneven, thirds, at(6, 1)); err != nil || !value.Equal(decimal.NewFromInt(800)) {
		t.Errorf("what cancels out: %s, %v", value, err)
	}
	// Of one day, what went in counts before what came out.
	if _, err := model.Mirrored([]model.Payment{{Day: at(1, 5), Amount: decimal.NewFromInt(-40)}, {Day: at(1, 5), Amount: decimal.NewFromInt(40)}}, price, at(6, 1)); err != nil {
		t.Errorf("bought and sold on a day: %v", err)
	}
	for name, tt := range map[string]struct {
		payments []model.Payment
		day      time.Time
		want     error
	}{
		"more is sold than was bought": {paid("800", "-1001"), at(6, 1), model.ErrMirrorShort},
		// 20 units, less 30, and 40 more: short for a month, though there are 30 at the end.
		"more is sold than was there, and bought back": {paid("800", "-1500", "2400"), at(6, 1), model.ErrMirrorShort},
		"no price of the day":                          {paid("800"), at(6, 2), model.ErrMirrorNoPrice},
		"no price of a day of payment":                 {[]model.Payment{{Day: at(1, 6), Amount: decimal.NewFromInt(1)}}, at(6, 1), model.ErrMirrorNoPrice},
	} {
		if value, err := model.Mirrored(tt.payments, price, tt.day); !errors.Is(err, tt.want) {
			t.Errorf("%s: mirrored %s, %v, want %v", name, value, err, tt.want)
		}
	}
}
