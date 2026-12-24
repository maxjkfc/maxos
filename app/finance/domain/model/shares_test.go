package model_test

import (
	"testing"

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
