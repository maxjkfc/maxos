package bookkeeping

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

var (
	_ usecase.AddAccount    = (*Service)(nil)
	_ usecase.ChangeAccount = (*Service)(nil)
)

// ChangeAccount makes the one change of the account that is named.
func (s *Service) ChangeAccount(ctx context.Context, in usecase.ChangeAccountInput) (usecase.ChangeAccountOutput, error) {
	days := in.ClosingDay != nil || in.PaymentDueDay != nil
	changes := 0
	for _, said := range []bool{strings.TrimSpace(in.NewName) != "", days, in.ClearDays, in.Archive} {
		if said {
			changes++
		}
	}
	if changes != 1 {
		return usecase.ChangeAccountOutput{}, usecase.ErrOneChange
	}
	if strings.ContainsRune(in.NewName, 0) {
		return usecase.ChangeAccountOutput{}, model.ErrTextHasNUL
	}
	dir, err := s.directory(ctx)
	if err != nil {
		return usecase.ChangeAccountOutput{}, err
	}
	id, err := find("account", in.Account, dir.accounts)
	if err != nil {
		return usecase.ChangeAccountOutput{}, err
	}
	var changed usecase.Account
	switch {
	case days || in.ClearDays:
		set := usecase.SetAccountStatementDaysInput{ID: id, ClosingDay: in.ClosingDay, PaymentDueDay: in.PaymentDueDay}
		// The day that is not given stays: no tool says what it is, so that one who
		// changes the other could give it again.
		for _, a := range dir.accountList {
			if a.ID == id && days {
				if set.ClosingDay == nil {
					set.ClosingDay = a.ClosingDay
				}
				if set.PaymentDueDay == nil {
					set.PaymentDueDay = a.PaymentDueDay
				}
			}
		}
		changed, err = s.d.SetAccountStatementDays.SetAccountStatementDays(ctx, set)
	case in.Archive:
		if err := s.holdsNothing(ctx, id, dir); err != nil {
			return usecase.ChangeAccountOutput{}, err
		}
		changed, err = s.d.ArchiveAccount.ArchiveAccount(ctx, id)
	default:
		use, failed := s.d.Transactions.AccountUse(ctx, id)
		if failed != nil {
			return usecase.ChangeAccountOutput{}, fmt.Errorf("the transactions of the account: %w", failed)
		}
		if use.Unnoted {
			if failed := s.importInUse(ctx); failed != nil {
				return usecase.ChangeAccountOutput{}, failed
			}
		}
		// The table takes two names that differ in letter case or spaces, and the tools
		// could then tell neither from the other.
		for _, other := range dir.accounts {
			if other.id != id && fold(other.name) == fold(in.NewName) {
				return usecase.ChangeAccountOutput{}, fmt.Errorf("an account called %q: %w", other.name, model.ErrAlreadyExists)
			}
		}
		changed, err = s.d.RenameAccount.RenameAccount(ctx, usecase.RenameAccountInput{ID: id, Name: in.NewName})
	}
	if err != nil {
		return usecase.ChangeAccountOutput{}, err
	}
	return usecase.ChangeAccountOutput{
		Name: changed.Name, Kind: changed.Kind, ClosingDay: changed.ClosingDay, PaymentDueDay: changed.PaymentDueDay, Archived: changed.ArchivedAt != nil,
	}, nil
}

// importInUse is ErrAccountImported unless the owner has retired the import, which then
// knows no account by its name any more.
func (s *Service) importInUse(ctx context.Context) error {
	retired, err := s.d.GetImportRetirement.GetImportRetirement(ctx)
	if err != nil {
		return err
	}
	if retired == nil {
		return usecase.ErrAccountImported
	}
	return nil
}

// holdsNothing is ErrAccountHolds, with what it holds, unless the account holds nothing
// today and has no instalment still to be charged.
func (s *Service) holdsNothing(ctx context.Context, id uuid.UUID, dir *directory) error {
	balances, err := s.d.GetBalances.GetBalances(ctx, usecase.GetBalancesInput{AccountID: &id})
	if err != nil {
		return fmt.Errorf("balances of the account: %w", err)
	}
	var held []string
	for _, b := range balances.Balances {
		code := b.InstrumentID.String()
		for _, i := range dir.instrumentList {
			if i.ID == b.InstrumentID {
				code = i.Code
			}
		}
		if !b.Quantity.IsZero() {
			held = append(held, b.Quantity.String()+" "+code)
		}
		if !b.UnbilledInstalment.IsZero() {
			held = append(held, b.UnbilledInstalment.Neg().String()+" "+code+" of instalments still to be charged")
		}
	}
	use, err := s.d.Transactions.AccountUse(ctx, id)
	if err != nil {
		return fmt.Errorf("the transactions of the account: %w", err)
	}
	// The import refuses to run while an account that its export names is archived.
	if use.Unnoted {
		if err := s.importInUse(ctx); err != nil {
			return err
		}
	}
	if use.Drafted {
		held = append(held, "a draft that moves it, which would count once it is confirmed")
	}
	if len(held) > 0 {
		return fmt.Errorf("%w: %s", usecase.ErrAccountHolds, strings.Join(held, ", "))
	}
	return nil
}

// AddAccount adds it unless there is one of the name.
func (s *Service) AddAccount(ctx context.Context, in usecase.AddAccountInput) (usecase.AddAccountOutput, error) {
	if strings.ContainsRune(in.Name+in.Institution, 0) {
		return usecase.AddAccountOutput{}, model.ErrTextHasNUL
	}
	institutions, err := s.d.ListInstitutions.ListInstitutions(ctx, usecase.ListInstitutionsInput{IncludeArchived: true})
	if err != nil {
		return usecase.AddAccountOutput{}, fmt.Errorf("list institutions: %w", err)
	}
	kept := make([]entry, len(institutions.Institutions))
	for i, institution := range institutions.Institutions {
		kept[i] = entry{id: institution.ID, name: institution.Name, inUse: institution.ArchivedAt == nil}
	}
	accounts, err := s.d.ListAccounts.ListAccounts(ctx, usecase.ListAccountsInput{IncludeArchived: true})
	if err != nil {
		return usecase.AddAccountOutput{}, fmt.Errorf("list accounts: %w", err)
	}
	var archived string
	for _, a := range accounts.Accounts {
		if fold(a.Name) != fold(in.Name) {
			continue
		}
		if a.ArchivedAt != nil {
			archived = a.Name
			continue
		}
		out := usecase.AddAccountOutput{Name: a.Name, Kind: a.Kind, ClosingDay: a.ClosingDay, PaymentDueDay: a.PaymentDueDay}
		if a.InstitutionID != nil {
			out.Institution = nameOf(*a.InstitutionID, kept)
		}
		return out, nil
	}
	if archived != "" {
		return usecase.AddAccountOutput{}, fmt.Errorf("account %q: %w", archived, model.ErrArchived)
	}
	// What the ledger refuses is refused before an institution is added for it.
	if _, err := model.NewAccount(model.NewAccountParams{Name: in.Name, Kind: model.AccountKind(in.Kind), ClosingDay: in.ClosingDay, PaymentDueDay: in.PaymentDueDay}); err != nil {
		return usecase.AddAccountOutput{}, err
	}
	create := usecase.CreateAccountInput{Name: in.Name, Kind: in.Kind, ClosingDay: in.ClosingDay, PaymentDueDay: in.PaymentDueDay}
	out := usecase.AddAccountOutput{Added: true}
	switch {
	case strings.TrimSpace(in.Institution) != "":
		id, added, err := s.institution(ctx, in.Institution, in.NewInstitution, kept)
		if err != nil {
			return usecase.AddAccountOutput{}, err
		}
		create.InstitutionID, out.InstitutionAdded = &id, added
		out.Institution = strings.TrimSpace(in.Institution)
		if !added {
			out.Institution = nameOf(id, kept)
		}
	case in.NewInstitution:
		return usecase.AddAccountOutput{}, usecase.ErrInstitutionUnnamed
	}
	a, err := s.d.CreateAccount.CreateAccount(ctx, create)
	if err != nil {
		return usecase.AddAccountOutput{}, err
	}
	out.Name, out.Kind, out.ClosingDay, out.PaymentDueDay = a.Name, a.Kind, a.ClosingDay, a.PaymentDueDay
	return out, nil
}

// institution finds the one of the name, or adds it when it is said to be new. One that is
// archived is neither found nor added again: its name is taken.
func (s *Service) institution(ctx context.Context, name string, isNew bool, kept []entry) (uuid.UUID, bool, error) {
	id, err := find("institution", name, kept)
	var unknown *usecase.UnknownNameError
	if err == nil || !errors.As(err, &unknown) || unknown.Ambiguous {
		return id, false, err
	}
	var gone *usecase.UnknownNameError
	if _, err := find("institution", name, anyOf(kept)); !errors.As(err, &gone) || gone.Ambiguous {
		return uuid.Nil, false, fmt.Errorf("institution %q: %w", name, model.ErrArchived)
	}
	if !isNew {
		// No list has the institutions, so all that there are are said, the likeliest first.
		for _, other := range inUse(kept) {
			if !slices.Contains(unknown.Candidates, other) {
				unknown.Candidates = append(unknown.Candidates, other)
			}
		}
		return uuid.Nil, false, unknown
	}
	made, err := s.d.CreateInstitution.CreateInstitution(ctx, usecase.CreateInstitutionInput{Name: name})
	if err != nil {
		return uuid.Nil, false, err
	}
	return made.ID, true, nil
}
