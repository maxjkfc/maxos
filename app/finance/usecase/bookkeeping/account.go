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
