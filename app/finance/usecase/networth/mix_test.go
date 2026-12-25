package networth_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/networth"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

// oneMix is the mix that is set, or none.
type oneMix struct {
	set  model.TargetMix
	band decimal.Decimal
}

func (m *oneMix) Set(_ context.Context, mix model.TargetMix, band decimal.Decimal) error {
	m.set, m.band = mix, band
	return nil
}

func (m *oneMix) Get(context.Context) (model.TargetMix, decimal.Decimal, error) {
	if m.set == nil {
		return nil, decimal.Decimal{}, model.ErrNotFound
	}
	return m.set, m.band, nil
}

func (m *oneMix) Delete(context.Context) error {
	if m.set == nil {
		return model.ErrNotFound
	}
	m.set = nil
	return nil
}

func mixOf(m *usecase.NetWorthMix) string {
	if m == nil {
		return "none"
	}
	text := func(d *decimal.Decimal) string {
		if d == nil {
			return "-"
		}
		return d.String()
	}
	lines := []string{fmt.Sprint("compared ", m.Compared, " band ", m.Band)}
	for _, s := range m.Shares {
		lines = append(lines, fmt.Sprint(s.Class, " ", s.Target, "% of ", s.Value, " is ", text(s.Percent), "%: ", text(s.TargetValue), " by ", text(s.Move), " ", s.Off))
	}
	return strings.Join(lines, "\n")
}

func TestTheMixThatIsWantedIsSetBesideWhatTheNetWorthIsMadeOf(t *testing.T) {
	ctx := context.Background()
	// 100,000 less 25,000 of the card, with 9,999 that a party owes, are 84,999 of the base currency;
	// 1,000 dollars at 30; 7 shares at 100: 115,699 in all.
	b := livedBook()
	service := networth.New(&b.ledger, b.accounts, b.instruments, nil, b.goal, b.mix, b.charges, marketPrices, clockAt(today))
	percents := func(pairs ...string) map[usecase.NetWorthClass]decimal.Decimal {
		out := make(map[usecase.NetWorthClass]decimal.Decimal)
		for i := 0; i < len(pairs); i += 2 {
			out[usecase.NetWorthClass(pairs[i])] = decimal.RequireFromString(pairs[i+1])
		}
		return out
	}
	if out := b.read(t, usecase.GetNetWorthInput{Mix: true}, marketPrices); out.Mix != nil {
		t.Fatalf("before one is set: %s", mixOf(out.Mix))
	}
	for name, tt := range map[string]struct {
		shares map[usecase.NetWorthClass]decimal.Decimal
		want   error
	}{
		"not a hundred":         {percents("base", "50"), model.ErrMixNotWhole},
		"another sort of thing": {percents("base", "50", "gold", "50"), model.ErrMixClassUnknown},
		"nothing":               {percents(), model.ErrMixNotWhole},
	} {
		if _, err := service.SetTargetMix(ctx, usecase.SetTargetMixInput{Shares: tt.shares}); !errors.Is(err, tt.want) || b.mix.set != nil {
			t.Errorf("%s: %v, want %v and nothing set", name, err, tt.want)
		}
	}

	out, err := service.SetTargetMix(ctx, usecase.SetTargetMixInput{Shares: percents("base", "50", "foreign", "30", "stock", "20")})
	want := strings.Join([]string{
		"compared true band 5",
		"base 50% of 84999 is 73.5%: 57849.5 by -27149.5 true",
		"foreign 30% of 30000 is 25.9%: 34709.7 by 4709.7 false",
		"stock 20% of 700 is 0.6%: 23139.8 by 22439.8 true",
	}, "\n")
	if err != nil || mixOf(out.Mix) != want || !out.Total.Equal(decimal.NewFromInt(115699)) || len(out.Without) != 0 {
		t.Fatalf("set: %v, %s of %s without %v\nwant\n%s", err, mixOf(out.Mix), out.Total, out.Without, want)
	}
	// A band that is no band sets nothing; a narrower one points out what five did not, and
	// setting again without one is five again.
	for _, band := range []string{"0", "-1", "100.1", "2.55"} {
		if _, err := service.SetTargetMix(ctx, usecase.SetTargetMixInput{Shares: percents("base", "100"), Band: new(decimal.RequireFromString(band))}); !errors.Is(err, model.ErrMixBandOutOfRange) || len(b.mix.set) != 3 {
			t.Errorf("a band of %s: %v, and the mix is %v", band, err, b.mix.set)
		}
	}
	narrow, err := service.SetTargetMix(ctx, usecase.SetTargetMixInput{Shares: percents("base", "50", "foreign", "30", "stock", "20"), Band: new(decimal.RequireFromString("2.5"))})
	if got := mixOf(narrow.Mix); err != nil || !strings.Contains(got, "band 2.5") || !strings.Contains(got, "foreign 30% of 30000 is 25.9%: 34709.7 by 4709.7 true") {
		t.Errorf("a band of 2.5: %v\n%s", err, got)
	}
	if again, err := service.SetTargetMix(ctx, usecase.SetTargetMixInput{Shares: percents("base", "50", "foreign", "30", "stock", "20")}); err != nil || mixOf(again.Mix) != want {
		t.Errorf("set again without a band: %v\n%s", err, mixOf(again.Mix))
	}
	// The net worth says the same when it is asked for, and nothing when it is not.
	if got := mixOf(b.read(t, usecase.GetNetWorthInput{Mix: true}, marketPrices).Mix); got != want {
		t.Errorf("the net worth says\n%s", got)
	}
	if got := b.read(t, usecase.GetNetWorthInput{}, marketPrices).Mix; got != nil {
		t.Errorf("without asking: %s", mixOf(got))
	}
	// Without the price of the stock it is in no sort, and the net worth is without it: that is said.
	without, err := networth.New(&b.ledger, b.accounts, b.instruments, nil, b.goal, b.mix, b.charges, priceList{"USD": "30"}, clockAt(today)).
		SetTargetMix(ctx, usecase.SetTargetMixInput{Shares: percents("base", "50", "foreign", "30", "stock", "20")})
	if err != nil || fmt.Sprint(without.Without) != "[2330]" || !strings.Contains(mixOf(without.Mix), "stock 20% of 0 is 0%: 22999.8 by 22999.8 true") {
		t.Errorf("without a price: %v, %v\n%s", err, without.Without, mixOf(without.Mix))
	}

	// Taken away, and again, which is done.
	for range 2 {
		out, err = service.SetTargetMix(ctx, usecase.SetTargetMixInput{})
		if err != nil || out.Mix != nil || b.mix.set != nil {
			t.Errorf("taken away: %v, %s", err, mixOf(out.Mix))
		}
	}

	// A ledger with nothing confirmed has what is wanted, and nothing to compare it with.
	empty := newBook()
	out, err = networth.New(&empty.ledger, empty.accounts, empty.instruments, nil, empty.goal, empty.mix, empty.charges, marketPrices, clockAt(today)).
		SetTargetMix(ctx, usecase.SetTargetMixInput{Shares: percents("base", "40", "stock", "60")})
	if got, want := mixOf(out.Mix), "compared false band 5\nbase 40% of 0 is -%: - by - false\nstock 60% of 0 is -%: - by - false"; err != nil || got != want {
		t.Errorf("of an empty ledger: %v\n%s\nwant\n%s", err, got, want)
	}
}
