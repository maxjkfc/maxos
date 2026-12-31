package web

import (
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

// The card of the page of the accounts for the cards that are to be paid. Every number in it is a
// use case's: the page writes it, and says nothing of what it does not have.

// paymentsCard is the cards that are to be paid, with the page of all the statements. There is a
// card for them when a card that is in use and has a closing day has something to say: a day to
// pay, or what is owed. The cards that have nothing yet are counted, and not listed one by one.
type paymentsCard struct {
	// Cards are the ones that have something to say, the one whose payment comes first being
	// first, and those with no day to pay last.
	Cards []cardDue
	Href  string
	// Idle is how many cards have nothing to pay: no payment due day, nothing confirmed on the
	// statement that is open, and nothing owed when the one that closed last closed.
	Idle int
	// SomeEmpty is whether a card that is listed has only its day, because nothing is confirmed
	// on its open statement: the card says so once, and not on each.
	SomeEmpty bool
	// SomeLast is whether a statement that closed is listed, which says what the card owed
	// when it closed, and the card says what that is once.
	SomeLast bool
}

func paymentsCardOf(r *refs, today time.Time, cards []cardStatements) paymentsCard {
	listed, idle := dueCardsOf(r, today, cards)
	c := paymentsCard{Cards: listed, Idle: idle, Href: cardsHref}
	for _, card := range listed {
		c.SomeEmpty = c.SomeEmpty || len(card.Open.Amounts) == 0
		c.SomeLast = c.SomeLast || card.Last != nil
	}
	return c
}

// cardDue is a card that has statements to say: the one that is open, and the one that closed
// last while it is still to be paid. What they say counts the confirmed transactions only, as
// every statement does.
type cardDue struct {
	Name string
	// Last is the statement that closed last, when the card owed something when it closed and its
	// payment due day is today or after: what it says is what was owed then. It is there until that
	// day, whether the card was paid since or not, which the statement does not say. A card with no
	// such day has none to compare, and it is there until the next statement closes.
	Last *dueStatement
	// Open is the statement that is open: what was spent on the card so far.
	Open *dueStatement
	// next is the nearest of the payment due days of the two, nil when neither has one.
	next *time.Time
}

type dueStatement struct {
	Href      string
	ClosingOn string
	// DueOn is the payment due day, a dash when the card has none. In says how far off it is
	// ("今天", "N 天後" or "已過"), and Soon is whether that is within three days, which is said
	// with weight and not with the colour of a loss: a card that is to be paid is no loss.
	DueOn string
	In    string
	Soon  bool
	// Amounts are its figures, an instrument at a time: what the card owed when it closed (only
	// what it owed), or what was spent on it so far, none that is nothing; none at all when
	// nothing is confirmed on it. They have no colour for a loss: what a card owes is no loss.
	Amounts []amountView
}

// dueSoonDays is how many days ahead a payment due day is soon: today is soon, and so is each of the
// days up to the third after it.
const dueSoonDays = 3

// dueCardsOf writes the statements of each card that has an open one. The statement that closed
// last is there when the card owed something when it closed, until its payment due day has passed
// or, for a card that has no such day, until the next one closes: it is what is to be paid next;
// the open statement is there with what is spent on it so far. A card that has no day to pay,
// owed nothing when it closed and has nothing spent is not listed but counted. The cards come in
// the order of the day that is nearest, and in the catalog's order among the same days.
func dueCardsOf(r *refs, today time.Time, cards []cardStatements) (listed []cardDue, idle int) {
	for _, c := range cards {
		shown := shownStatements(c.statements, today)
		var open, last *usecase.CardStatementSummary
		for i := range shown {
			switch {
			case !shown[i].Closed && open == nil:
				open = &shown[i]
			case shown[i].Closed && last == nil:
				last = &shown[i]
			}
		}
		if open == nil {
			continue
		}
		card := cardDue{Name: c.account.Name, Open: new(dueStatementOf(r, c.account.ID, today, *open)), next: open.DueOn}
		if last != nil && (last.DueOn == nil || !last.DueOn.Before(today)) {
			if owed := dueStatementOf(r, c.account.ID, today, *last); len(owed.Amounts) > 0 {
				card.Last = &owed
				card.next = earlier(card.next, last.DueOn)
			}
		}
		if card.Last == nil && open.DueOn == nil && len(card.Open.Amounts) == 0 {
			idle++
			continue
		}
		listed = append(listed, card)
	}
	slices.SortStableFunc(listed, func(a, b cardDue) int { return compareDue(a.next, b.next) })
	return listed, idle
}

// earlier is the nearer of two days, either of which may be none.
func earlier(a, b *time.Time) *time.Time {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	case b.Before(*a):
		return b
	}
	return a
}

// compareDue orders days with the nearest first and none last.
func compareDue(a, b *time.Time) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1
	case b == nil:
		return -1
	}
	return a.Compare(*b)
}

// dueStatementOf writes a statement: what the card owed when it closed, or what was spent on
// it so far when it is open.
func dueStatementOf(r *refs, card uuid.UUID, today time.Time, s usecase.CardStatementSummary) dueStatement {
	d := dueStatement{Href: statementLink(card, s.ClosingOn), ClosingOn: webserver.FormatDate(s.ClosingOn), DueOn: "—"}
	if s.DueOn != nil {
		d.DueOn = webserver.FormatDate(*s.DueOn)
		d.In, d.Soon = dueIn(today, *s.DueOn)
	}
	for _, f := range s.Figures {
		amount := f.Charges
		if s.Closed {
			amount = f.Closing
		}
		// A statement that closed says what the card owed, which is below nothing: a figure that
		// is not is a credit, which is not what is to be paid. What is charged on the one that is
		// open is above nothing, and a charge of nothing is not written.
		if amount.IsZero() || (s.Closed && amount.IsPositive()) {
			continue
		}
		d.Amounts = append(d.Amounts, r.plain(f.InstrumentID, amount))
	}
	return d
}

// dueIn says how far off a payment due day is: "今天", "N 天後", and "已過" once it has gone by. It
// is soon from today to the third day after.
func dueIn(today, due time.Time) (text string, soon bool) {
	days := calendarDays(today, due)
	switch {
	case days < 0:
		return "已過", false
	case days == 0:
		return "今天", true
	}
	return strconv.Itoa(days) + " 天後", days <= dueSoonDays
}

// calendarDays is how many calendar days it is from one day to the other, whatever the hour of
// either and the zone each is in: the day is the one that is written.
func calendarDays(from, to time.Time) int {
	a := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, time.UTC)
	b := time.Date(to.Year(), to.Month(), to.Day(), 0, 0, 0, 0, time.UTC)
	return int(b.Sub(a).Hours() / 24)
}
