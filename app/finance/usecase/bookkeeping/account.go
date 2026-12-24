package bookkeeping

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

var _ usecase.AddAccount = (*Service)(nil)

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
	for _, a := range accounts.Accounts {
		if fold(a.Name) != fold(in.Name) {
			continue
		}
		if a.ArchivedAt != nil {
			return usecase.AddAccountOutput{}, fmt.Errorf("account %q: %w", a.Name, model.ErrArchived)
		}
		out := usecase.AddAccountOutput{Name: a.Name, Kind: a.Kind, ClosingDay: a.ClosingDay, PaymentDueDay: a.PaymentDueDay}
		if a.InstitutionID != nil {
			out.Institution = nameOf(*a.InstitutionID, kept)
		}
		return out, nil
	}
	// What the ledger refuses is refused before an institution is added for it.
	if _, err := model.NewAccount(model.NewAccountParams{Name: in.Name, Kind: model.AccountKind(in.Kind), ClosingDay: in.ClosingDay, PaymentDueDay: in.PaymentDueDay}); err != nil {
		return usecase.AddAccountOutput{}, err
	}
	create := usecase.CreateAccountInput{Name: in.Name, Kind: in.Kind, ClosingDay: in.ClosingDay, PaymentDueDay: in.PaymentDueDay}
	out := usecase.AddAccountOutput{Added: true}
	if strings.TrimSpace(in.Institution) != "" {
		id, err := find("institution", in.Institution, kept)
		var unknown *usecase.UnknownNameError
		errors.As(err, &unknown)
		switch {
		case err == nil:
			out.Institution = nameOf(id, kept)
		case in.NewInstitution && unknown != nil && !unknown.Ambiguous:
			made, err := s.d.CreateInstitution.CreateInstitution(ctx, usecase.CreateInstitutionInput{Name: in.Institution})
			if err != nil {
				return usecase.AddAccountOutput{}, err
			}
			id, out.Institution, out.InstitutionAdded = made.ID, made.Name, true
		default:
			// No list has the institutions: when none is like it, all that there are are said.
			if unknown != nil && len(unknown.Candidates) == 0 {
				unknown.Candidates = inUse(kept)
			}
			return usecase.AddAccountOutput{}, err
		}
		create.InstitutionID = &id
	}
	a, err := s.d.CreateAccount.CreateAccount(ctx, create)
	if err != nil {
		return usecase.AddAccountOutput{}, err
	}
	out.Name, out.Kind, out.ClosingDay, out.PaymentDueDay = a.Name, a.Kind, a.ClosingDay, a.PaymentDueDay
	return out, nil
}
