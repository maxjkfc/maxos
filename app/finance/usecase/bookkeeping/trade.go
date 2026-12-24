package bookkeeping

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

var (
	_ usecase.NoteTrade       = (*Service)(nil)
	_ usecase.AddInstrument   = (*Service)(nil)
	_ usecase.NoteShareChange = (*Service)(nil)
)

// NoteTrade notes a trade.
func (s *Service) NoteTrade(ctx context.Context, in usecase.NoteTradeInput) (usecase.NoteOutput, error) {
	return s.note(ctx, model.KindTrade, in.NoteDetails, feeMemos(in.Fees), func(ctx context.Context, dir *directory, look *lookUp, conv *converter) (recorder, error) {
		trade := usecase.RecordTradeInput{
			Direction:     in.Direction,
			AccountID:     look.id("account", in.Account, dir.accounts),
			InstrumentID:  look.id("instrument", in.Instrument, dir.instruments),
			Quantity:      in.Quantity,
			CashAccountID: look.id("account", cmp.Or(strings.TrimSpace(in.CashAccount), in.Account), dir.accounts),
			CurrencyID:    look.id("currency", in.Currency, dir.currencies),
			Amount:        in.Amount,
			Fees:          look.fees(dir, in.Fees),
		}
		if err := look.err(); err != nil {
			return nil, err
		}
		if err := conv.fees(ctx, trade.Fees); err != nil {
			return nil, err
		}
		return func(ctx context.Context, d usecase.RecordDetails) (usecase.RecordOutput, error) {
			trade.RecordDetails = d
			return s.d.RecordTrade.RecordTrade(ctx, trade)
		}, nil
	})
}

// NoteShareChange notes a change of shares.
func (s *Service) NoteShareChange(ctx context.Context, in usecase.NoteShareChangeInput) (usecase.NoteOutput, error) {
	return s.note(ctx, model.KindShareChange, in.NoteDetails, nil, func(_ context.Context, dir *directory, look *lookUp, _ *converter) (recorder, error) {
		change := usecase.RecordShareChangeInput{
			AccountID:    look.id("account", in.Account, dir.accounts),
			InstrumentID: look.id("instrument", in.Instrument, dir.instruments),
			Change:       in.Change,
		}
		if err := look.err(); err != nil {
			return nil, err
		}
		return func(ctx context.Context, d usecase.RecordDetails) (usecase.RecordOutput, error) {
			change.RecordDetails = d
			return s.d.RecordShareChange.RecordShareChange(ctx, change)
		}, nil
	})
}

// The places of the quantities of what is added, which cannot be changed afterwards. Brokers of
// other markets sell parts of a share, and those of Taiwan do not.
const (
	cryptoPlaces = 8
	stockPlaces  = 6
	fundPlaces   = 4
)

// AddInstrument adds it unless there is one of the code.
func (s *Service) AddInstrument(ctx context.Context, in usecase.AddInstrumentInput) (usecase.AddInstrumentOutput, error) {
	var places int
	switch in.Kind {
	case "crypto":
		places = cryptoPlaces
	case "stock":
		places = stockPlaces
	case "fund":
		places = fundPlaces
	default:
		return usecase.AddInstrumentOutput{}, fmt.Errorf("%w %q: want crypto, stock or fund", usecase.ErrNotAnInvestment, in.Kind)
	}
	if in.Kind != "crypto" && model.IsTaiwanCode(strings.ToUpper(strings.TrimSpace(in.Code))) {
		places = 0
	}
	if strings.ContainsRune(in.Code+in.Name, 0) {
		return usecase.AddInstrumentOutput{}, model.ErrTextHasNUL
	}
	all, err := s.d.ListInstruments.ListInstruments(ctx, usecase.ListInstrumentsInput{IncludeArchived: true})
	if err != nil {
		return usecase.AddInstrumentOutput{}, err
	}
	for _, i := range all.Instruments {
		if !strings.EqualFold(i.Code, strings.TrimSpace(in.Code)) {
			continue
		}
		if i.ArchivedAt != nil {
			return usecase.AddInstrumentOutput{}, fmt.Errorf("instrument %q: %w", i.Code, model.ErrArchived)
		}
		return usecase.AddInstrumentOutput{Code: i.Code, Name: i.Name, Kind: i.Kind}, nil
	}
	i, err := s.d.CreateInstrument.CreateInstrument(ctx, usecase.CreateInstrumentInput{Code: in.Code, Name: in.Name, Kind: in.Kind, Decimals: places})
	if err != nil {
		return usecase.AddInstrumentOutput{}, err
	}
	return usecase.AddInstrumentOutput{Code: i.Code, Name: i.Name, Kind: i.Kind, Added: true}, nil
}
