package bookkeeping

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/google/uuid"

	catalogusecase "github.com/maxjkfc/maxos/app/catalog/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

// maxCandidates is how many names an *usecase.UnknownNameError suggests.
const maxCandidates = 8

// entry is something that has a name.
type entry struct {
	id   uuid.UUID
	name string
	// short is another name it goes by when no other entry does: that of a
	// subcategory without its parent.
	short string
	// inUse is false for what can be read of but not named in a new transaction: an
	// archived entry, and a system category.
	inUse bool
}

// directory is the names there are, of every kind.
type directory struct {
	accounts, expenseCategories, incomeCategories []entry
	// currencies are the instruments, of which only the currencies are in use.
	instruments, currencies, areas, projects, parties, tags []entry

	accountList    []usecase.Account
	instrumentList []usecase.Instrument
	projectList    []catalogusecase.Project
}

// directory reads all the names. There are few of each, and one request needs most.
func (s *Service) directory(ctx context.Context) (*directory, error) {
	dir := &directory{}

	accounts, err := s.d.ListAccounts.ListAccounts(ctx, usecase.ListAccountsInput{IncludeArchived: true})
	if err != nil {
		return nil, fmt.Errorf("list accounts: %w", err)
	}
	dir.accountList = accounts.Accounts
	for _, a := range accounts.Accounts {
		dir.accounts = append(dir.accounts, entry{id: a.ID, name: a.Name, inUse: a.ArchivedAt == nil})
	}

	instruments, err := s.d.ListInstruments.ListInstruments(ctx, usecase.ListInstrumentsInput{IncludeArchived: true})
	if err != nil {
		return nil, fmt.Errorf("list instruments: %w", err)
	}
	dir.instrumentList = instruments.Instruments
	for _, i := range instruments.Instruments {
		dir.instruments = append(dir.instruments, entry{id: i.ID, name: i.Code, inUse: i.ArchivedAt == nil})
		dir.currencies = append(dir.currencies, entry{id: i.ID, name: i.Code, inUse: i.ArchivedAt == nil && i.IsCurrency})
	}

	categories, err := s.d.ListCategories.ListCategories(ctx, usecase.ListCategoriesInput{IncludeArchived: true})
	if err != nil {
		return nil, fmt.Errorf("list categories: %w", err)
	}
	names := make(map[uuid.UUID]string, len(categories.Categories))
	for _, c := range categories.Categories {
		names[c.ID] = c.Name
	}
	for _, c := range categories.Categories {
		system := c.ID == model.UnrecordedExpenseCategoryID || c.ID == model.UnrecordedIncomeCategoryID
		e := entry{id: c.ID, name: c.Name, inUse: c.ArchivedAt == nil && !system}
		if c.ParentID != nil {
			e.name, e.short = names[*c.ParentID]+"/"+c.Name, c.Name
		}
		if c.Direction == string(model.DirectionExpense) {
			dir.expenseCategories = append(dir.expenseCategories, e)
		} else {
			dir.incomeCategories = append(dir.incomeCategories, e)
		}
	}

	areas, err := s.d.ListAreas.ListAreas(ctx, catalogusecase.ListAreasInput{IncludeArchived: true})
	if err != nil {
		return nil, fmt.Errorf("list areas: %w", err)
	}
	for _, a := range areas.Areas {
		dir.areas = append(dir.areas, entry{id: a.ID, name: a.Name, inUse: a.ArchivedAt == nil})
	}
	projects, err := s.d.ListProjects.ListProjects(ctx, catalogusecase.ListProjectsInput{IncludeArchived: true})
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	dir.projectList = projects.Projects
	for _, p := range projects.Projects {
		dir.projects = append(dir.projects, entry{id: p.ID, name: p.Name, inUse: p.ArchivedAt == nil})
	}
	parties, err := s.d.ListParties.ListParties(ctx, catalogusecase.ListPartiesInput{IncludeArchived: true})
	if err != nil {
		return nil, fmt.Errorf("list parties: %w", err)
	}
	for _, p := range parties.Parties {
		dir.parties = append(dir.parties, entry{id: p.ID, name: p.Name, inUse: p.ArchivedAt == nil})
	}
	tags, err := s.d.ListTags.ListTags(ctx, catalogusecase.ListTagsInput{IncludeArchived: true})
	if err != nil {
		return nil, fmt.Errorf("list tags: %w", err)
	}
	for _, t := range tags.Tags {
		dir.tags = append(dir.tags, entry{id: t.ID, name: t.Name, inUse: t.ArchivedAt == nil})
	}
	return dir, nil
}

// fold is a name as it is compared: without spaces, in lower case.
func fold(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
}

// find returns the id of the entry in use that has the name. The whole name goes before
// the short one, so that a top-level category is found though a subcategory of another
// is called the same.
func find(what, name string, entries []entry) (uuid.UUID, error) {
	want := fold(name)
	for _, nameOf := range []func(entry) string{
		func(e entry) string { return e.name },
		func(e entry) string { return e.short },
	} {
		var found []entry
		for _, e := range entries {
			if n := nameOf(e); e.inUse && n != "" && fold(n) == want {
				found = append(found, e)
			}
		}
		switch len(found) {
		case 0:
			continue
		case 1:
			return found[0].id, nil
		default:
			return uuid.Nil, &usecase.UnknownNameError{What: what, Name: name, Candidates: inUse(found), Ambiguous: true}
		}
	}
	return uuid.Nil, &usecase.UnknownNameError{What: what, Name: name, Candidates: similar(want, entries)}
}

// similar returns the names in use that share the most with a folded name: pairs of
// neighbouring characters, or single ones when they share no pair.
func similar(want string, entries []entry) []string {
	for size := 2; size > 0; size-- {
		type scored struct {
			name  string
			score int
		}
		var found []scored
		for _, e := range entries {
			if !e.inUse {
				continue
			}
			if n := shared(want, fold(e.name), size); n > 0 {
				found = append(found, scored{e.name, n})
			}
		}
		if len(found) == 0 {
			continue
		}
		slices.SortStableFunc(found, func(a, b scored) int { return cmp.Compare(b.score, a.score) })
		found = found[:min(len(found), maxCandidates)]
		names := make([]string, len(found))
		for i, f := range found {
			names[i] = f.name
		}
		return names
	}
	return nil
}

// shared counts the runs of size characters of a that are in b.
func shared(a, b string, size int) int {
	runes, n := []rune(a), 0
	for i := 0; i+size <= len(runes); i++ {
		if strings.Contains(b, string(runes[i:i+size])) {
			n++
		}
	}
	return n
}

// inUse returns the names of the entries that are in use.
func inUse(entries []entry) []string {
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.inUse {
			names = append(names, e.name)
		}
	}
	return names
}

// nameOf returns the name of the entry with the id, in use or not. An id that is not
// there is given as it is, which only what was added since the names were read can be.
func nameOf(id uuid.UUID, entries []entry) string {
	for _, e := range entries {
		if e.id == id {
			return e.name
		}
	}
	return id.String()
}

// named puts the names into a transaction.
func (dir *directory) named(t usecase.Transaction) usecase.NamedTransaction {
	out := usecase.NamedTransaction{
		ID:          t.ID,
		Kind:        t.Kind,
		Status:      t.Status,
		Noted:       t.InboxItemID != nil,
		OccurredOn:  t.OccurredOn,
		PostedOn:    t.PostedOn,
		Description: t.Description,
		Merchant:    t.Merchant,
		Tags:        make([]string, len(t.TagIDs)),
		Postings:    make([]usecase.NamedPosting, len(t.Postings)),
	}
	if t.ProjectID != nil {
		out.Project = nameOf(*t.ProjectID, dir.projects)
	}
	if t.DividendOf != nil {
		out.DividendOf = nameOf(*t.DividendOf, dir.instruments)
	}
	if t.AreaID != nil {
		out.Area = nameOf(*t.AreaID, dir.areas)
	}
	for i, id := range t.TagIDs {
		out.Tags[i] = nameOf(id, dir.tags)
	}
	for i, p := range t.Postings {
		named := usecase.NamedPosting{
			Book:       p.Book,
			Currency:   nameOf(p.InstrumentID, dir.instruments),
			Quantity:   p.Quantity,
			BaseAmount: p.BaseAmount,
			Discount:   p.Discount,
			Memo:       p.Memo,
		}
		switch {
		case p.AccountID != nil:
			named.Name = nameOf(*p.AccountID, dir.accounts)
		case p.PartyID != nil:
			named.Name = nameOf(*p.PartyID, dir.parties)
		case p.CategoryID != nil && p.Book == string(model.BookIncome):
			named.Name = nameOf(*p.CategoryID, dir.incomeCategories)
		case p.CategoryID != nil:
			named.Name = nameOf(*p.CategoryID, dir.expenseCategories)
		}
		out.Postings[i] = named
	}
	return out
}
