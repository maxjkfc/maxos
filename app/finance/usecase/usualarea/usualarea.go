// Package usualarea tells the area that an expense is likely of, for what is noted without
// the owner saying it: from a picture or an invoice. An expense without an area counts in
// the budget of none.
package usualarea

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

// likeIt is how many of the last expenses of a category tell the area of the next.
const likeIt = 10

// Areas tells the areas of the expenses that are noted together. It looks up each category
// once, and is not for use by more than one goroutine.
type Areas struct {
	find  usecase.FindTransactions
	names usecase.BookkeepingContext
	known map[string]string
}

// New returns the areas that the ledger tells with the names that are in use.
func New(find usecase.FindTransactions, names usecase.BookkeepingContext) *Areas {
	return &Areas{find: find, names: names, known: map[string]string{}}
}

// Of is the area of an expense of the category on the day: the one in use that most of the
// last confirmed expenses of the category have, of a year and of no project, and of those as
// many have the one of the latest. It is empty when none has one, and on a day of a project
// that gives its own, which one given here would take the place of. What the owner corrects
// tells from then on. A category that could not be looked up is an error once, and has no
// area after it.
func (a *Areas) Of(ctx context.Context, category string, day time.Time) (string, error) {
	if givesArea(a.names.Projects, day) {
		return "", nil
	}
	area, looked := a.known[category]
	if looked {
		return area, nil
	}
	area, err := a.usual(ctx, category)
	a.known[category] = area
	return area, err
}

// Refused reports whether an expense was not noted for its area, which is no reason to lose
// it: it can be noted without.
func Refused(err error) bool {
	var unknown *usecase.UnknownNameError
	return errors.As(err, &unknown) && unknown.What == "area"
}

// givesArea reports whether what is noted on the day gets an area from a project by
// itself: from the one under way then, when there is only one and it has one to give.
func givesArea(projects []usecase.BookkeepingProject, day time.Time) bool {
	var under []usecase.BookkeepingProject
	for _, p := range projects {
		if p.ActiveFrom != nil && p.ActiveTo != nil && !day.Before(model.DateOf(*p.ActiveFrom)) && !day.After(model.DateOf(*p.ActiveTo)) {
			under = append(under, p)
		}
	}
	return len(under) == 1 && under[0].DefaultArea != ""
}

// usual is the area that most of the last expenses of the category have.
func (a *Areas) usual(ctx context.Context, category string) (string, error) {
	since := a.names.Today.AddDate(-1, 0, 0)
	times := map[string]int{}
	var order []string
	for looked, offset := 0, 0; looked < likeIt; offset += usecase.MaxListLimit {
		page, err := a.find.FindTransactions(ctx, usecase.FindTransactionsInput{
			Status: string(model.StatusConfirmed), Kind: string(model.KindExpense), Category: category,
			From: &since, To: &a.names.Today, Limit: usecase.MaxListLimit, Offset: offset,
		})
		if err != nil {
			return "", err
		}
		for _, t := range page.Transactions {
			// Those of a category under it are listed too, and tell of that one.
			if looked == likeIt || t.Project != "" || !slices.Contains(a.names.Areas, t.Area) ||
				!slices.ContainsFunc(t.Postings, func(p usecase.NamedPosting) bool { return p.Book == string(model.BookExpense) && p.Name == category }) {
				continue
			}
			if times[t.Area] == 0 {
				order = append(order, t.Area)
			}
			times[t.Area]++
			looked++
		}
		if !page.HasMore {
			break
		}
	}
	usual := ""
	for _, area := range order {
		if times[area] > times[usual] {
			usual = area
		}
	}
	return usual, nil
}
