package web

import (
	"regexp"
	"strings"
	"testing"

	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

// ruleHas is whether the stylesheet has a rule for the selector, whatever else the rule selects, with the declaration:
// the comments are not part of it, and neither is the layout of the text.
func ruleHas(css, selector, property, value string) bool {
	css = regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(css, "")
	for _, rule := range regexp.MustCompile(`([^{}]+)\{([^{}]*)\}`).FindAllStringSubmatch(css, -1) {
		for _, s := range strings.Split(rule[1], ",") {
			if strings.Join(strings.Fields(s), " ") != selector {
				continue
			}
			for _, declaration := range strings.Split(rule[2], ";") {
				if name, v, ok := strings.Cut(declaration, ":"); ok && strings.TrimSpace(name) == property && strings.TrimSpace(v) == value {
					return true
				}
			}
		}
	}
	return false
}

// The entries of the menu past the first few are a list that a browser hides until it is
// opened, and the button that opens it is hidden where the screen is wide: it is the
// stylesheet alone that sets them in the row there. Without this rule they are gone.
func TestTheMenuPastTheFirstEntriesIsSetInTheRowOnAWideScreen(t *testing.T) {
	css := newFake().site(t).get("/app/static/app.css").Body
	for _, selector := range []string{".site-nav .nav-more", ".site-nav .nav-more-list"} {
		if !ruleHas(css, selector, "display", "contents") {
			t.Errorf("%s is a box of its own: the entries in it are not in the row, or not there", selector)
		}
	}
}

// A name that is free text, with no place in it where a line may break, is as wide as it is written: in a table that makes
// the column of the name as wide, and pushes the amounts out of the card. So the names that stand beside amounts may be broken
// anywhere when there is no other place, which is what overflow-wrap: anywhere says of the width a name needs at least (as
// break-word, which only breaks what does not fit, does not). The measure that this holds is the page itself at every width
// (the overview of a ledger with a name of sixty letters, in Chromium and WebKit), which the tests of a page cannot see.
func TestTheNamesBesideAmountsMayBeBrokenAnywhere(t *testing.T) {
	css := newFake().site(t).get("/app/static/app.css").Body

	for _, selector := range []string{".in-card .balances th", ".due-name", ".row-name"} {
		if !ruleHas(css, selector, "overflow-wrap", "anywhere") {
			t.Errorf("the stylesheet does not let %s be broken anywhere, so a name that has no place to break widens its card", selector)
		}
	}
}

// On the page of the investments a gain is red and a loss is green, as the market of Taiwan writes them: the page is in
// .gains, and in it the two colours of the sign change places.
func TestAGainIsRedOnThePageOfTheInvestments(t *testing.T) {
	f := newFake()
	stock := seqID(50)
	f.instruments = append(f.instruments, usecase.Instrument{ID: stock, Code: "0050", Name: "元大台灣50", Kind: "stock"})
	f.invested = usecase.GetInvestmentsOutput{Day: date(2026, 11, 21), Investments: []usecase.Investment{
		{InstrumentID: stock, Quantity: dec("450"), Since: date(2025, 3, 4)},
	}}
	s := f.site(t)
	wantIn(t, s.page("/app/investments"), `<div class="gains"><section class="card hero"`)

	css := s.get("/app/static/app.css").Body
	if !ruleHas(css, ".gains .pos", "color", "var(--neg)") || !ruleHas(css, ".gains .neg", "color", "var(--pos)") {
		t.Error("in .gains a gain does not have the red and a loss the green")
	}
}
