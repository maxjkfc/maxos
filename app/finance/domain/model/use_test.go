package model_test

import (
	"testing"

	"github.com/google/uuid"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
)

func TestTheUsualInstrumentOfAnAccountIsTheOneItIsUsedInTheMost(t *testing.T) {
	account, other := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	low, high := uuid.MustParse("00000000-0000-7000-8000-000000000001"), uuid.MustParse("ffffffff-0000-7000-8000-000000000001")
	use := model.NewUse()
	if _, ok := use.Usual(account); ok {
		t.Error("an account that was not used has a usual instrument")
	}
	// Whatever it was used for counts, and a category on its own counts for no account.
	use.Count(model.KindExpense, &account, nil, high, false, 2)
	use.Count(model.KindTransfer, &account, nil, high, true, 1)
	use.Count(model.KindIncome, &account, nil, low, true, 2)
	use.Count(model.KindExpense, nil, &other, low, false, 9)
	if got, ok := use.Usual(account); !ok || got != high {
		t.Errorf("used three times in one and twice in another: %s, %v", got, ok)
	}
	// As often in two, it is the one of the least id; the base currency before any.
	use.Count(model.KindExpense, &account, nil, low, false, 1)
	if got, _ := use.Usual(account); got != low {
		t.Errorf("used as often in two: %s, want the one of the least id", got)
	}
	use.Count(model.KindExpense, &account, nil, model.BaseCurrencyID, false, 3)
	for range 20 {
		if got, _ := use.Usual(account); got != model.BaseCurrencyID {
			t.Fatalf("used as often in the base currency: %s", got)
		}
	}
	if _, ok := use.Usual(other); ok {
		t.Error("a category is told as an account that was used")
	}
}
