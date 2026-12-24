package networth

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/repo"
)

// holder is who holds a part of the net worth: a kind of account, the accounts of an
// institution (uuid.Nil for those that have none), or, with dealings, the parties.
type holder struct {
	dealings    bool
	accountKind string
	institution uuid.UUID
}

// compose says what the net worth of the day is made of, and how much of it each line is.
// Each line that has a value is divided among the accounts that hold the instrument, each
// with what is still to be charged to it, and the parties; the parts are rounded one by one
// and settled, so that every way of dividing adds up to the total.
//
// The balances are read after the flows that the lines come from. When a transaction was
// confirmed or made void in between, they are not of the same ledger, and what is divided
// among the accounts would not add up: then only the sorts of thing are given.
//
// With the balances by account it also says how long the money at hand would last, of which
// lived are the months that tell what a month costs.
func (s *Service) compose(ctx context.Context, out *usecase.GetNetWorthOutput, book *priceBook, day time.Time, lived []usecase.NetWorthMonth) error {
	balances, err := s.transactions.Balances(ctx, repo.BalanceFilter{Day: day})
	if err != nil {
		return fmt.Errorf("get the balances: %w", err)
	}
	accounts, err := s.accounts.List(ctx, true)
	if err != nil {
		return fmt.Errorf("list the accounts: %w", err)
	}
	byID := make(map[uuid.UUID]model.Account, len(accounts))
	for _, a := range accounts {
		byID[a.ID] = a
	}
	held := make(map[uuid.UUID][]model.Balance)
	for _, b := range balances {
		held[b.InstrumentID] = append(held[b.InstrumentID], b)
	}

	classes := make(map[usecase.NetWorthClass]decimal.Decimal)
	kinds := make(map[holder]decimal.Decimal)
	institutions := make(map[holder]decimal.Decimal)
	// same is whether the accounts hold of each instrument what its line says, and nothing of
	// one that has no line.
	lines := make(map[uuid.UUID]usecase.NetWorthLine, len(out.Lines))
	for _, l := range out.Lines {
		lines[l.InstrumentID] = l
	}
	same := true
	for id, of := range held {
		var quantity, unbilled decimal.Decimal
		for _, b := range of {
			quantity, unbilled = quantity.Add(b.Quantity), unbilled.Add(b.UnbilledInstalment)
		}
		same = same && quantity.Equal(lines[id].Held) && unbilled.Equal(lines[id].Unbilled)
	}
	for _, l := range out.Lines {
		same = same && (len(held[l.InstrumentID]) > 0 || l.Held.IsZero() && l.Unbilled.IsZero())
	}
	// whole is what there is of an instrument that has a price, to be divided among its holders.
	type whole struct {
		instrument      uuid.UUID
		value, dealings decimal.Decimal
	}
	var wholes []whole
	for i := range out.Lines {
		l := &out.Lines[i]
		if l.Value == nil {
			continue
		}
		if percent, ok := model.PercentOf(*l.Value, out.Total); ok {
			l.Percent = &percent
		}
		class := book.class(l.InstrumentID)
		classes[class] = classes[class].Add(*l.Value)
		wholes = append(wholes, whole{l.InstrumentID, *l.Value, l.Dealings})
	}
	// What one account holds and another owes comes to nothing and has no line, and is still
	// held by the one and owed by the other.
	for id := range held {
		if _, listed := lines[id]; listed {
			continue
		}
		if _, priced := book.priceOn(id, day); priced {
			wholes = append(wholes, whole{instrument: id})
		}
	}
	for _, w := range wholes {
		var byKind, byInstitution []holder
		var parts []decimal.Decimal
		add := func(kind, institution holder, quantity decimal.Decimal) {
			if value, _ := book.Value(w.instrument, quantity, day); !quantity.IsZero() {
				byKind, byInstitution, parts = append(byKind, kind), append(byInstitution, institution), append(parts, value)
			}
		}
		for _, b := range held[w.instrument] {
			a := byID[b.AccountID]
			of := holder{}
			if a.InstitutionID != nil {
				of.institution = *a.InstitutionID
			}
			add(holder{accountKind: string(a.Kind)}, of, b.Quantity.Add(b.UnbilledInstalment))
		}
		add(holder{dealings: true}, holder{dealings: true}, w.dealings)
		model.SettleParts(w.value, parts)
		for j, value := range parts {
			kinds[byKind[j]] = kinds[byKind[j]].Add(value)
			institutions[byInstitution[j]] = institutions[byInstitution[j]].Add(value)
		}
	}

	for class, value := range classes {
		if !value.IsZero() {
			out.Classes = append(out.Classes, usecase.NetWorthClassShare{Class: class, NetWorthShare: share(value, out.Total)})
		}
	}
	slices.SortFunc(out.Classes, func(a, b usecase.NetWorthClassShare) int {
		return cmp.Or(b.Value.Cmp(a.Value), cmp.Compare(a.Class, b.Class))
	})
	if same {
		out.AccountKinds, out.Institutions = holderShares(kinds, out.Total), holderShares(institutions, out.Total)
		out.Reserve, out.ReserveWithout = book.reserve(lived, balances, byID, day)
	}
	out.Unsettled = !same
	return nil
}

// class is the sort of thing an instrument is.
func (b *priceBook) class(id uuid.UUID) usecase.NetWorthClass {
	switch {
	case id == model.BaseCurrencyID:
		return usecase.NetWorthClassBase
	case b.currency[id]:
		return usecase.NetWorthClassForeign
	case b.kinds[id] == model.InstrumentKindStock:
		return usecase.NetWorthClassStock
	case b.kinds[id] == model.InstrumentKindFund:
		return usecase.NetWorthClassFund
	}
	return usecase.NetWorthClassCrypto
}

func share(value, total decimal.Decimal) usecase.NetWorthShare {
	s := usecase.NetWorthShare{Value: value}
	if percent, ok := model.PercentOf(value, total); ok {
		s.Percent = &percent
	}
	return s
}

// holderShares are the shares that are worth something, the largest first, and the parties
// last among those that are worth the same.
func holderShares(values map[holder]decimal.Decimal, total decimal.Decimal) []usecase.NetWorthHolderShare {
	var shares []usecase.NetWorthHolderShare
	for h, value := range values {
		if value.IsZero() {
			continue
		}
		s := usecase.NetWorthHolderShare{Dealings: h.dealings, AccountKind: h.accountKind, NetWorthShare: share(value, total)}
		if !h.dealings && h.accountKind == "" && h.institution != uuid.Nil {
			s.InstitutionID = &h.institution
		}
		shares = append(shares, s)
	}
	id := func(s usecase.NetWorthHolderShare) string {
		if s.InstitutionID == nil {
			return ""
		}
		return s.InstitutionID.String()
	}
	slices.SortFunc(shares, func(a, b usecase.NetWorthHolderShare) int {
		dealings := func(s usecase.NetWorthHolderShare) int {
			if s.Dealings {
				return 1
			}
			return 0
		}
		return cmp.Or(b.Value.Cmp(a.Value), cmp.Compare(dealings(a), dealings(b)), cmp.Compare(a.AccountKind, b.AccountKind), cmp.Compare(id(a), id(b)))
	})
	return shares
}
