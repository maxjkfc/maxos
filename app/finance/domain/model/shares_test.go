package model_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
)

func TestTheCodesOfTaiwan(t *testing.T) {
	for code, want := range map[string]bool{
		"2330": true, "0050": true, "00679B": true, "006208": true, "00878": true,
		"AAPL": false, "BRK.B": false, "7203.T": false, "700": false, "BTC": false, "1234567": false, "": false,
	} {
		if got := model.IsTaiwanCode(code); got != want {
			t.Errorf("IsTaiwanCode(%q) = %v", code, got)
		}
	}
}

func TestAChangeOfSharesThatCannotBeRecorded(t *testing.T) {
	now := time.Now()
	good := func() model.ShareChangeParams {
		return model.ShareChangeParams{
			Header:     model.Header{ID: uuid.Must(uuid.NewV7()), OccurredOn: now, IdempotencyKey: "shares-0001"},
			Account:    model.Account{ID: uuid.Must(uuid.NewV7()), Name: "broker", Kind: model.AccountKindBrokerage},
			Instrument: model.Instrument{ID: uuid.Must(uuid.NewV7()), Code: "2330", Kind: model.InstrumentKindStock},
			Change:     decimal.NewFromInt(-5),
		}
	}
	made, err := model.NewShareChange(good())
	if err != nil || made.Kind != model.KindShareChange {
		t.Fatalf("a good one: %v", err)
	}
	for _, tt := range []struct {
		name  string
		spoil func(*model.ShareChangeParams)
		want  error
	}{
		{"an account that is archived", func(p *model.ShareChangeParams) { p.Account.ArchivedAt = &now }, model.ErrArchived},
		{"an instrument that is archived", func(p *model.ShareChangeParams) { p.Instrument.ArchivedAt = &now }, model.ErrArchived},
		{"a currency", func(p *model.ShareChangeParams) { p.Instrument.IsCurrency = true }, model.ErrIsCurrency},
		{"nothing", func(p *model.ShareChangeParams) { p.Change = decimal.Zero }, model.ErrAmountNotPositive},
		{"a part of a share", func(p *model.ShareChangeParams) { p.Change = decimal.RequireFromString("0.5") }, model.ErrTooManyDecimals},
	} {
		p := good()
		tt.spoil(&p)
		if _, err := model.NewShareChange(p); !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, want %v", tt.name, err, tt.want)
		}
	}
	made.DividendOf = new(uuid.New())
	if err := made.Validate(); !errors.Is(err, model.ErrWrongPostings) {
		t.Errorf("a change of shares that is a dividend: %v", err)
	}
	made.DividendOf = nil
	made.Postings[0].Book, made.Postings[0].AccountID = model.BookConversion, nil
	if err := made.Validate(); !errors.Is(err, model.ErrWrongPostings) {
		t.Errorf("a change of shares of no account: %v", err)
	}
}
