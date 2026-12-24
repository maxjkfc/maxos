package networth_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/networth"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/repo"
)

var today = time.Date(2026, time.November, 14, 0, 0, 0, 0, time.UTC)

// ledger answers the reads that the net worth makes. The embedded repo is nil: any other read
// fails the test.
type ledger struct {
	repo.TransactionRepo
	flows    []model.Flow
	balances []model.Balance
	// figures are those of the statement of a card that is open, and statements what was
	// asked for.
	figures    map[uuid.UUID][]model.StatementFigures
	statements []model.StatementPeriod
	// summaries are the plans, and plans those of them that may be read.
	summaries []model.InstalmentPlanSummary
	plans     map[uuid.UUID]model.InstalmentPlan
}

func (l *ledger) Flows(context.Context, time.Time) ([]model.Flow, error) { return l.flows, nil }

func (l *ledger) Balances(context.Context, repo.BalanceFilter) ([]model.Balance, error) {
	return l.balances, nil
}

type accountList struct {
	repo.AccountRepo
	accounts []model.Account
}

func (a accountList) List(context.Context, bool) ([]model.Account, error) { return a.accounts, nil }

type instrumentList struct {
	repo.InstrumentRepo
	instruments []model.Instrument
}

func (i instrumentList) List(context.Context, bool) ([]model.Instrument, error) {
	return i.instruments, nil
}

func (i instrumentList) Get(_ context.Context, id uuid.UUID) (model.Instrument, error) {
	for _, instrument := range i.instruments {
		if instrument.ID == id {
			return instrument, nil
		}
	}
	return model.Instrument{}, model.ErrNotFound
}

// priceList has one price for each code, of every day.
type priceList map[string]string

func (p priceList) Prices(_ context.Context, i rate.Instrument, from, to time.Time) ([]rate.Rate, error) {
	price, ok := p[i.Code]
	if !ok {
		return nil, rate.ErrNoSource
	}
	var out []rate.Rate
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		out = append(out, rate.Rate{Value: decimal.RequireFromString(price), On: d})
	}
	return out, nil
}

type clockAt time.Time

func (c clockAt) Now() time.Time { return time.Time(c) }

func id(n byte) uuid.UUID { return uuid.UUID{15: n} }

// book is a ledger in which every holding was first recorded today.
type book struct {
	ledger      ledger
	accounts    accountList
	instruments instrumentList
	goal        *oneGoal
	mix         *oneMix
	charges     chargeList
}

// oneGoal is the goal that is set, or none.
type oneGoal struct{ set *model.Goal }

func (g *oneGoal) Set(_ context.Context, goal model.Goal) error { g.set = &goal; return nil }

func (g *oneGoal) Get(context.Context) (model.Goal, error) {
	if g.set == nil {
		return model.Goal{}, model.ErrNotFound
	}
	return *g.set, nil
}

func (g *oneGoal) Delete(context.Context) error {
	if g.set == nil {
		return model.ErrNotFound
	}
	g.set = nil
	return nil
}

func (b *book) hold(account, instrument uuid.UUID, quantity, unbilled string) {
	q, u := decimal.RequireFromString(quantity), decimal.RequireFromString(unbilled)
	b.ledger.balances = append(b.ledger.balances, model.Balance{AccountID: account, InstrumentID: instrument, Quantity: q, UnbilledInstalment: u})
	b.ledger.flows = append(b.ledger.flows,
		model.Flow{Day: today, Kind: model.KindOpening, Book: model.BookAccount, InstrumentID: instrument, Quantity: q},
		model.Flow{Day: today, Kind: model.KindInstalment, Book: model.BookInstalment, InstrumentID: instrument, Quantity: u})
}

func (b *book) owed(instrument uuid.UUID, quantity string) {
	b.ledger.flows = append(b.ledger.flows, model.Flow{Day: today, Kind: model.KindDealing, Book: model.BookDealing, InstrumentID: instrument, Quantity: decimal.RequireFromString(quantity)})
}

func (b *book) read(t *testing.T, in usecase.GetNetWorthInput, prices priceList) usecase.GetNetWorthOutput {
	t.Helper()
	out, err := networth.New(&b.ledger, b.accounts, b.instruments, nil, b.goal, b.mix, b.charges, prices, clockAt(today)).GetNetWorth(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

var (
	yen, dollar, stock, fund, coin         = id(1), id(2), id(3), id(4), id(5)
	bankA, bankB, cash, card, broker       = id(11), id(12), id(13), id(14), id(15)
	first, second                          = id(21), id(22)
	marketPrices                           = priceList{"JPY": "0.335", "USD": "30", "2330": "100", "BTC": "500"}
	kindOf                                 = map[uuid.UUID]string{bankA: "bank", bankB: "bank", cash: "cash", card: "card", broker: "brokerage"}
	institutionOf                          = map[uuid.UUID]*uuid.UUID{bankA: &first, card: &first, bankB: &second, broker: &second}
	currency, fiat, crypto, shares, mutual = true, model.InstrumentKindFiat, model.InstrumentKindCrypto, model.InstrumentKindStock, model.InstrumentKindFund
)

// newBook has two banks of two institutions, cash, a card of the first institution and a broker
// of the second.
func newBook() *book {
	b := &book{goal: &oneGoal{}, mix: &oneMix{}}
	for _, a := range []uuid.UUID{bankA, bankB, cash, card, broker} {
		b.accounts.accounts = append(b.accounts.accounts, model.Account{ID: a, Kind: model.AccountKind(kindOf[a]), InstitutionID: institutionOf[a]})
	}
	b.instruments.instruments = []model.Instrument{
		{ID: coin, Code: "BTC", Kind: crypto, Decimals: 8},
		{ID: euro, Code: "EUR", Kind: fiat, IsCurrency: currency, Decimals: 2}, // which has no price
		{ID: model.BaseCurrencyID, Code: "TWD", Kind: fiat, IsCurrency: currency, Decimals: 2},
		{ID: yen, Code: "JPY", Kind: fiat, IsCurrency: currency}, {ID: dollar, Code: "USD", Kind: fiat, IsCurrency: currency, Decimals: 2},
		{ID: stock, Code: "2330", Kind: shares}, {ID: fund, Code: "FND", Kind: mutual, Decimals: 4},
	}
	return b
}

func shares3(out usecase.GetNetWorthOutput) (classes, kinds, institutions string) {
	var c, k, i []string
	percent := func(s usecase.NetWorthShare) string {
		if s.Percent == nil {
			return "-"
		}
		return s.Percent.String()
	}
	holder := func(s usecase.NetWorthHolderShare) string {
		switch {
		case s.Dealings:
			return "dealings"
		case s.AccountKind != "":
			return s.AccountKind
		case s.InstitutionID == nil:
			return "none"
		}
		return map[uuid.UUID]string{first: "first", second: "second"}[*s.InstitutionID]
	}
	for _, s := range out.Classes {
		c = append(c, fmt.Sprint(s.Class, "=", s.Value, "/", percent(s.NetWorthShare)))
	}
	for _, s := range out.AccountKinds {
		k = append(k, fmt.Sprint(holder(s), "=", s.Value, "/", percent(s.NetWorthShare)))
	}
	for _, s := range out.Institutions {
		i = append(i, fmt.Sprint(holder(s), "=", s.Value, "/", percent(s.NetWorthShare)))
	}
	return strings.Join(c, " "), strings.Join(k, " "), strings.Join(i, " ")
}

func TestEveryWayOfDividingTheNetWorthAddsUpToIt(t *testing.T) {
	b := newBook()
	b.hold(bankA, model.BaseCurrencyID, "1000", "0")
	b.hold(card, model.BaseCurrencyID, "-300", "-200") // 200 are still to be charged to it
	b.hold(cash, model.BaseCurrencyID, "50", "0")
	// One yen is 0.335: each account's rounds to 0.34, and the three together to 1.01.
	b.hold(bankA, yen, "1", "0")
	b.hold(bankB, yen, "1", "0")
	b.hold(cash, yen, "1", "0")
	b.owed(dollar, "10") // no account holds it
	b.hold(broker, stock, "7", "0")
	b.hold(bankA, stock, "-5", "0") // two are left of it
	b.hold(broker, fund, "3", "0")  // which has no price
	// Four dollars that one account has and another owes are in what each of them holds.
	b.hold(bankB, dollar, "4", "0")
	b.hold(cash, dollar, "-4", "0")
	// So are two coins, which come to nothing and have no line.
	b.hold(broker, coin, "2", "0")
	b.hold(card, coin, "-2", "0")

	out := b.read(t, usecase.GetNetWorthInput{Composition: true}, marketPrices)
	if !out.Total.Equal(decimal.RequireFromString("1051.01")) {
		t.Fatalf("the net worth is %s, want 1051.01", out.Total)
	}
	classes, kinds, institutions := shares3(out)
	if want := "base=550/52.3 foreign=301.01/28.6 stock=200/19"; classes != want {
		t.Errorf("by what is held:\n%s, want\n%s", classes, want)
	}
	// The banks have 1,000, the first yen less the cent that the three were over, 0.33, the second
	// yen and 120 of dollars, and owe 500 of the stock. The broker has 700 of the stock and 1,000 of
	// coins, which the card owes.
	if want := "brokerage=1700/161.7 bank=620.67/59.1 dealings=300/28.5 cash=-69.66/-6.6 card=-1500/-142.7"; kinds != want {
		t.Errorf("by kind of account:\n%s, want\n%s", kinds, want)
	}
	if want := "second=1820.34/173.2 dealings=300/28.5 none=-69.66/-6.6 first=-999.67/-95.1"; institutions != want {
		t.Errorf("by institution:\n%s, want\n%s", institutions, want)
	}
	sum := func(shares []usecase.NetWorthHolderShare) decimal.Decimal {
		var total decimal.Decimal
		for _, s := range shares {
			total = total.Add(s.Value)
		}
		return total
	}
	var ofClasses decimal.Decimal
	for _, s := range out.Classes {
		ofClasses = ofClasses.Add(s.Value)
	}
	if !ofClasses.Equal(out.Total) || !sum(out.AccountKinds).Equal(out.Total) || !sum(out.Institutions).Equal(out.Total) {
		t.Errorf("they add up to %s, %s and %s, want %s each", ofClasses, sum(out.AccountKinds), sum(out.Institutions), out.Total)
	}
	i := slices.IndexFunc(out.Lines, func(l usecase.NetWorthLine) bool { return l.InstrumentID == fund })
	if i < 0 || out.Lines[i].Value != nil || out.Lines[i].Percent != nil {
		t.Errorf("the fund without a price: %+v", out.Lines)
	}
	if l := out.Lines[0]; l.InstrumentID != model.BaseCurrencyID || l.Percent == nil || l.Percent.String() != "52.3" {
		t.Errorf("the first line is %+v", l)
	}

	// Nothing of it is worked out for one who does not ask.
	out = b.read(t, usecase.GetNetWorthInput{}, marketPrices)
	if out.Classes != nil || out.AccountKinds != nil || out.Institutions != nil || out.Lines[0].Percent != nil || !out.Total.Equal(decimal.RequireFromString("1051.01")) {
		t.Errorf("without asking: %+v", out)
	}
}

func TestANetWorthThatIsNotAboveNothingHasNoPercentages(t *testing.T) {
	for _, owed := range []string{"-1000", "-4000"} {
		b := newBook()
		b.hold(bankA, model.BaseCurrencyID, "1000", "0")
		b.hold(card, model.BaseCurrencyID, owed, "0")
		out := b.read(t, usecase.GetNetWorthInput{Composition: true}, marketPrices)
		_, kinds, _ := shares3(out)
		if want := "bank=1000/- card=" + owed + "/-"; kinds != want {
			t.Errorf("owing %s: %s, want %s", owed, kinds, want)
		}
		for _, l := range out.Lines {
			if l.Percent != nil {
				t.Errorf("owing %s: the line has %s", owed, l.Percent)
			}
		}
	}
}

func TestBalancesOfAnotherMomentAreNotDividedAmongTheAccounts(t *testing.T) {
	for name, change := range map[string]func(b *book){
		"a holding that was made void since": func(b *book) { b.ledger.balances = b.ledger.balances[:1] },
		"one that was confirmed since": func(b *book) {
			b.ledger.balances = append(b.ledger.balances, model.Balance{AccountID: broker, InstrumentID: stock, Quantity: decimal.NewFromInt(1)})
		},
		"an instalment that was confirmed since": func(b *book) { b.ledger.balances[0].UnbilledInstalment = decimal.NewFromInt(-10) },
	} {
		b := newBook()
		b.hold(bankA, model.BaseCurrencyID, "1000", "0")
		b.hold(bankB, dollar, "10", "0")
		change(b)
		out := b.read(t, usecase.GetNetWorthInput{Composition: true}, marketPrices)
		classes, kinds, institutions := shares3(out)
		if classes != "base=1000/76.9 foreign=300/23.1" || kinds != "" || institutions != "" || !out.Unsettled {
			t.Errorf("%s: %q, %q and %q", name, classes, kinds, institutions)
		}
	}
}
