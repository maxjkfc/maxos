package web

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

// The form has two buttons: one leaves a draft, as it always did, and the other confirms
// what was noted at once. Only what the form noted just now is confirmed, and one that
// could not be stays a draft that the page tells of.
func TestAFormConfirmsWhatItNotesWhenAskedTo(t *testing.T) {
	doneOf := func(res response) string {
		to, err := url.Parse(res.Header.Get("Location"))
		if res.Code != http.StatusSeeOther || err != nil || to.Path != expenseHref {
			return "(" + res.Header.Get("Location") + ")"
		}
		return to.Query().Get("done")
	}
	for _, tt := range []struct {
		name      string
		then      string
		duplicate bool
		status    string
		draftErr  error
		followErr error
		confirms  int
		want      string
	}{
		{"the button that leaves a draft confirms nothing", "", false, "", nil, nil, 0, "noted"},
		{"the other confirms what was noted", thenConfirm, false, "", nil, nil, 1, "recorded"},
		{"what a key noted before is not confirmed, the form may say something else now, and the page says that it waits", thenConfirm, true, "", nil, nil, 0, "waiting"},
		{"sent again by the button that leaves a draft, it says what it always did", "", true, "", nil, nil, 0, "already"},
		{"nor what is no draft any more", thenConfirm, true, string(model.StatusConfirmed), nil, nil, 0, "counted"},
		{"one that is not confirmed stays a draft, and the page says so", thenConfirm, false, "", errors.New("the store is away"), nil, 1, "unconfirmed"},
		{"one that lacks what its rule gives stays a draft, so that sending the key again can note it", thenConfirm, false, "", nil, errors.New("no rate"), 0, "held"},
		{"a value that is none of the button's leaves a draft", "yes", false, "", nil, nil, 0, "noted"},
	} {
		n := &notes{notedAs: seqID(9), duplicate: tt.duplicate, status: tt.status, draftErr: tt.draftErr, followErr: tt.followErr}
		s := populated().writingSite(t, n)
		got := doneOf(s.send("/app/expenses", anExpense(fieldThen, tt.then)))
		if got != tt.want || len(n.confirmed) != tt.confirms {
			t.Errorf("%s: done %q after %d confirmations, want %q after %d", tt.name, got, len(n.confirmed), tt.want, tt.confirms)
		}
		if tt.confirms == 1 && !slices.Equal(n.confirmed[0], []uuid.UUID{seqID(9)}) {
			t.Errorf("%s: confirmed %v, want what was noted", tt.name, n.confirmed[0])
		}
		if doneMessages[tt.want] == "" {
			t.Errorf("%s: the page has no words for %q", tt.name, tt.want)
		}
	}

	s := populated().writingSite(t, &notes{})
	page := s.page(expenseHref)
	wantIn(t, page, `<button type="submit">記成草稿</button>`, `<button class="button-primary" type="submit" name="then" value="confirm">記帳並確認</button>`)
	// The one that leaves a draft is first: it is what the key that sends a form presses.
	if strings.Index(page, "記成草稿</button>") > strings.Index(page, "記帳並確認</button>") {
		t.Error("the button that confirms is before the one that leaves a draft")
	}
	wantIn(t, s.page(expenseHref+"?done=recorded&also=reward"), "已記帳並確認", "一起確認了")
	// A day to come is confirmed and is in no balance yet: the page does not say that it is.
	wantNotIn(t, s.page(expenseHref+"?done=recorded&also=reward"), "會跟著這筆一起確認或丟掉", "算進餘額")
}

// The page writes the cards that are seen and the others apart, with the same field: an
// account that is a press away is sent as any other, with the currency its card says.
func TestThePageHasTheOtherAccountsUnderALineThatOpens(t *testing.T) {
	f := populated()
	f.use = usecase.GetUseOutput{Spending: map[uuid.UUID]int{cash: 6}}
	page := f.writingSite(t, &notes{}).page(expenseHref)
	seen, others, found := strings.Cut(page, `<details class="acct-more">`)
	if !found {
		t.Fatalf("the page has no line that opens the other accounts:\n%s", page)
	}
	others, _, _ = strings.Cut(others, `</details>`)
	wantIn(t, seen, `<input type="radio" name="account" value="現金" required checked>`)
	wantIn(t, others, "其他帳戶（", `name="account" value="備用卡"`, `name="usual" value="TWD|備用卡"`)
	wantNotIn(t, others, " required", " checked")
	if strings.Contains(seen, `name="account" value="備用卡"`) {
		t.Error("an account that was not used of late is among the cards that are seen")
	}
	// One of them chosen, as by a form that comes back, is seen.
	chosen := f.writingSite(t, &notes{}).page(expenseHref + "?account=" + url.QueryEscape("備用卡"))
	seen, _, _ = strings.Cut(chosen, `<details class="acct-more">`)
	wantIn(t, seen, `<input type="radio" name="account" value="備用卡" required checked>`)
	// With nothing used of late there is no such line.
	wantNotIn(t, populated().writingSite(t, &notes{}).page(expenseHref), `class="acct-more"`)
}

// The accounts that the kind of the form used of late are the cards that are seen, with
// the one that is chosen; the others are a press away. With none used, all are seen.
func TestTheAccountsNotUsedOfLateAreAPressAway(t *testing.T) {
	cards := func(chosen string) []accountCard {
		return []accountCard{{Value: "甲卡", Selected: chosen == "甲卡"}, {Value: "乙卡", Selected: chosen == "乙卡"}, {Value: "錢包", Selected: chosen == "錢包"}}
	}
	names := func(cards []accountCard) string {
		var out []string
		for _, c := range cards {
			out = append(out, c.Value)
		}
		return strings.Join(out, " ")
	}
	for _, tt := range []struct {
		name, chosen string
		used         map[string]int
		seen, more   string
	}{
		{"those used are seen", "", map[string]int{"乙卡": 2}, "乙卡", "甲卡 錢包"},
		{"and the one that is chosen, used or not", "錢包", map[string]int{"乙卡": 2}, "乙卡 錢包", "甲卡"},
		{"with none used, all are", "", nil, "甲卡 乙卡 錢包", ""},
		{"and with none used but the one that is chosen", "甲卡", map[string]int{}, "甲卡 乙卡 錢包", ""},
	} {
		row := accountRowOf(fieldAccount, cards(tt.chosen), tt.used)
		if names(row.Cards) != tt.seen || names(row.More) != tt.more {
			t.Errorf("%s: seen %q and more %q, want %q and %q", tt.name, names(row.Cards), names(row.More), tt.seen, tt.more)
		}
		if seen, others := row.Seen(), row.Others(); !seen.Required || others.Required || seen.Field != fieldAccount || others.Field != fieldAccount {
			t.Errorf("%s: the cards that are seen must be the ones that are required", tt.name)
		}
	}
}

// Every draft that is listed is confirmed by one form, which names them: what became a
// draft since is not confirmed unseen.
func TestTheDraftsThatAreListedAreConfirmedTogether(t *testing.T) {
	draft := func(n int) usecase.NamedTransaction {
		return usecase.NamedTransaction{
			ID: seqID(n), Kind: string(model.KindExpense), Status: string(model.StatusDraft), Noted: true, OccurredOn: date(2026, time.November, 13), Description: "午餐",
			Postings: []usecase.NamedPosting{
				{Book: string(model.BookAccount), Name: "錢包", Currency: "TWD", Quantity: decimal.NewFromInt(-120)},
				{Book: string(model.BookExpense), Name: "飲食", Currency: "TWD", Quantity: decimal.NewFromInt(120)},
			},
		}
	}
	n := &notes{drafts: []usecase.NamedTransaction{draft(1), draft(2)}}
	s := populated().writingSite(t, n)
	page := s.page(notedHref)
	wantIn(t, page, `action="/app/expenses/confirm"`, "全部確認（2 筆）", `name="id" value="`+seqID(1).String()+`"`, `name="id" value="`+seqID(2).String()+`"`)

	res := s.send("/app/expenses/confirm", url.Values{"id": {seqID(1).String(), seqID(2).String()}})
	if got := res.Header.Get("Location"); res.Code != http.StatusSeeOther || got != notedHref+"?done=all" {
		t.Errorf("confirming the two answers %d and goes to %q", res.Code, got)
	}
	if len(n.confirmed) != 1 || !slices.Equal(n.confirmed[0], []uuid.UUID{seqID(1), seqID(2)}) {
		t.Errorf("confirmed %v, want the two that were listed in one call", n.confirmed)
	}
	wantIn(t, s.page(notedHref+"?done=all"), "剛才列出的草稿都確認了")

	// One that was dealt with elsewhere since: none is confirmed, and the page that lists
	// what is there now says so. Anything else is refused as for one draft.
	for _, tt := range []struct {
		name string
		err  error
		code int
		to   string
	}{
		{"one is gone", model.ErrNotFound, http.StatusSeeOther, notedHref + "?done=moved"},
		{"one is no draft any more", model.ErrNotDraft, http.StatusSeeOther, notedHref + "?done=moved"},
		{"one is a part of a plan", model.ErrPartOfPlan, http.StatusBadRequest, ""},
	} {
		s := populated().writingSite(t, &notes{drafts: []usecase.NamedTransaction{draft(1), draft(2)}, draftErr: tt.err})
		res := s.send("/app/expenses/confirm", url.Values{"id": {seqID(1).String(), seqID(2).String()}})
		if res.Code != tt.code || res.Header.Get("Location") != tt.to {
			t.Errorf("%s: answered %d and goes to %q, want %d and %q", tt.name, res.Code, res.Header.Get("Location"), tt.code, tt.to)
		}
	}
	wantIn(t, s.page(notedHref+"?done=moved"), "這次按的沒有確認任何一筆")

	// One draft needs no such form: its own button is as many presses.
	one := populated().writingSite(t, &notes{drafts: []usecase.NamedTransaction{draft(1)}})
	wantNotIn(t, one.page(notedHref), `action="/app/expenses/confirm"`)

	many := make([]string, notedListed+1)
	for i := range many {
		many[i] = seqID(i + 1).String()
	}
	for _, tt := range []struct {
		name string
		ids  []string
		want int
	}{
		{"none", nil, http.StatusBadRequest},
		{"more than a page lists", many, http.StatusBadRequest},
		{"one that is no id", []string{seqID(1).String(), "x"}, http.StatusNotFound},
	} {
		n := &notes{}
		s := populated().writingSite(t, n)
		if res := s.send("/app/expenses/confirm", url.Values{"id": tt.ids}); res.Code != tt.want || len(n.confirmed) != 0 {
			t.Errorf("%s: answered %d after %d confirmations, want %d and none", tt.name, res.Code, len(n.confirmed), tt.want)
		}
	}
}
