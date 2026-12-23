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
	} {
		t.Run(tt.name, func(t *testing.T) {
			var postings []p
			for _, m := range tt.moves {
				postings = append(postings, m...)
			}
			got := model.HoldingsOf(postings, market)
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
