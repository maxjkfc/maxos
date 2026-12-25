package model_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
)

func shares(pairs ...string) map[model.MixClass]decimal.Decimal {
	out := make(map[model.MixClass]decimal.Decimal)
	for i := 0; i < len(pairs); i += 2 {
		out[model.MixClass(pairs[i])] = decimal.RequireFromString(pairs[i+1])
	}
	return out
}

func TestTheSharesOfAMixAddUpToAHundred(t *testing.T) {
	mix, err := model.NewTargetMix(shares("base", "49.5", "stock", "50.5", "fund", "0"))
	if err != nil || len(mix) != 2 || !mix[model.MixStock].Equal(decimal.RequireFromString("50.5")) {
		t.Errorf("the mix is %v, %v", mix, err)
	}
	for name, tt := range map[string]struct {
		shares map[model.MixClass]decimal.Decimal
		want   error
	}{
		"less than a hundred":   {shares("base", "60", "stock", "39.9"), model.ErrMixNotWhole},
		"more than a hundred":   {shares("base", "60", "stock", "40.1"), model.ErrMixNotWhole},
		"none":                  {shares(), model.ErrMixNotWhole},
		"a share below nothing": {shares("base", "110", "stock", "-10"), model.ErrMixShareOutOfRange},
		"two decimal places":    {shares("base", "50.25", "stock", "49.75"), model.ErrMixShareOutOfRange},
		"another sort of thing": {shares("base", "50", "gold", "50"), model.ErrMixClassUnknown},
	} {
		if _, err := model.NewTargetMix(tt.shares); !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, want %v", name, err, tt.want)
		}
	}
}

func compared(list []model.MixShare) string {
	text := func(d *decimal.Decimal) string {
		if d == nil {
			return "-"
		}
		return d.String()
	}
	var lines []string
	for _, s := range list {
		lines = append(lines, fmt.Sprint(s.Class, " ", s.Target, "% of ", s.Value, " is ", text(s.Percent), "%: ", text(s.TargetValue), " by ", text(s.Move), " ", s.Off))
	}
	return strings.Join(lines, "\n")
}

func TestAMixIsSetBesideWhatThereIs(t *testing.T) {
	mix, err := model.NewTargetMix(shares("base", "33.3", "foreign", "33.3", "stock", "33.4"))
	if err != nil {
		t.Fatal(err)
	}
	// The card owes more than the base currency holds; crypto is held and not wanted.
	values := shares("base", "-100", "foreign", "383.5", "crypto", "50.05", "stock", "666.56")
	got := compared(mix.Compare(values, decimal.RequireFromString("1000.01"), 2, model.RebalanceBand))
	// A third of 1,000.01 is 333.00 twice and 334.00, which lack a cent that the largest gets.
	want := strings.Join([]string{
		"base 33.3% of -100 is -10%: 333 by 433 true",
		"foreign 33.3% of 383.5 is 38.3%: 333 by -50.5 true", // 5.05 away
		"crypto 0% of 50.05 is 5%: 0 by -50.05 true",
		"stock 33.4% of 666.56 is 66.7%: 334.01 by -332.55 true",
	}, "\n")
	if got != want {
		t.Errorf("compared\n%s\nwant\n%s", got, want)
	}
	// Within the band nothing is off; a net worth that is not above nothing has no shares.
	near := compared(mix.Compare(shares("base", "350", "foreign", "300", "stock", "350"), decimal.NewFromInt(1000), 2, model.RebalanceBand))
	if strings.Contains(near, "true") {
		t.Errorf("near the mix:\n%s", near)
	}
	// It is what they are that is measured, not what they are written as: 4.95 away is written
	// as 55 and 45.1 of a hundred, and neither is off; 5 away is.
	half, _ := model.NewTargetMix(shares("base", "50", "stock", "50"))
	if got := compared(half.Compare(shares("base", "5495", "stock", "4505"), decimal.NewFromInt(10000), 2, model.RebalanceBand)); strings.Contains(got, "true") || !strings.Contains(got, "is 55%") {
		t.Errorf("4.95 away:\n%s", got)
	}
	if got := compared(half.Compare(shares("base", "5500", "stock", "4500"), decimal.NewFromInt(10000), 2, model.RebalanceBand)); strings.Count(got, "true") != 2 {
		t.Errorf("5 away:\n%s", got)
	}
	if got, want := compared(mix.Compare(shares("base", "-500", "stock", "100"), decimal.NewFromInt(-400), 2, model.RebalanceBand)),
		"base 33.3% of -500 is -%: - by - false\nforeign 33.3% of 0 is -%: - by - false\nstock 33.4% of 100 is -%: - by - false"; got != want {
		t.Errorf("of a net worth below nothing\n%s\nwant\n%s", got, want)
	}
}
