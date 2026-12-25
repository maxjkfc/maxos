package mcp

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/pkg/mcpserver"
)

type tradeInput struct {
	detailsInput
	Direction   string     `json:"direction" jsonschema:"buy or sell."`
	Instrument  string     `json:"instrument" jsonschema:"The code of what was bought or sold, such as BTC: one of other_instruments of bookkeeping_context. A new one is added with add_instrument first."`
	Quantity    string     `json:"quantity" jsonschema:"How much of it, as a plain number, before any fee that was taken in it. Ask the owner for it: do not work it out from a price."`
	Account     string     `json:"account" jsonschema:"The account that holds it."`
	CashAccount string     `json:"cash_account,omitempty" jsonschema:"The account that paid, or got the money. Leave it out when it is the same account, as on an exchange."`
	Currency    string     `json:"currency" jsonschema:"The currency it was traded for."`
	Amount      string     `json:"amount" jsonschema:"What was really paid or received, as a plain number. A fee is not in it."`
	Fees        []feeInput `json:"fees,omitempty" jsonschema:"Fees that were charged, besides the amount and the quantity."`
}

func addRecordTradeTool(s *sdk.Server, caller mcpserver.Caller, uc usecase.NoteTrade) {
	addRecordTool(s, "record_trade", "Record trade draft",
		"Record that the owner bought or sold something that is not a currency, such as BTC, a stock or a fund, for a currency. Changing one currency into another, USDT included, is record_exchange. "+
			"One such instrument for another is two trades: a sale and a purchase. For a stock, amount is the price times the shares, on the day of the trade and not of the settlement; the fee of the broker and the transaction tax are fees.",
		func(ctx context.Context, r *reader, in tradeInput) (usecase.NoteOutput, error) {
			n := usecase.NoteTradeInput{
				Direction: in.Direction, Instrument: in.Instrument, Quantity: r.amount("quantity", in.Quantity),
				Account: in.Account, CashAccount: in.CashAccount, Currency: in.Currency, Amount: r.amount("amount", in.Amount), Fees: r.fees(in.Fees),
			}
			n.NoteDetails = r.details(caller, in.detailsInput)
			return uc.NoteTrade(ctx, n)
		})
}

type shareChangeInput struct {
	detailsInput
	Instrument string `json:"instrument" jsonschema:"The code of the stock or the fund: one of other_instruments of bookkeeping_context."`
	Account    string `json:"account" jsonschema:"The account that holds it. When several do, record one change for each."`
	Change     string `json:"change" jsonschema:"How many more shares the account holds after it, as a plain number, and negative when there are fewer. A split of 1 into 4 of 100 shares is 300, not 400; a stock dividend of 50 shares is 50; a reverse split of 100 into 10 is -90."`
}

func addRecordShareChangeTool(s *sdk.Server, caller mcpserver.Caller, uc usecase.NoteShareChange) {
	addRecordTool(s, "record_share_change", "Record share change draft",
		"Record that the owner holds more or fewer shares that nobody paid for: a stock split, a stock dividend, or a reverse split. What they cost in all stays the same, so each costs less, or more. "+
			"The date is the day the price of the market changed, which is before the broker shows the new shares: for a stock dividend the ex-dividend day, and for a split, a reverse split or a reduction of capital the first day that trading was halted, or without a halt the first day at the new price. With another day the investment is worth too much or too little in between, so ask the owner which it was, and say that until the new shares arrive the ledger has more than the broker. "+
			"Take the number from what the broker shows. A cash dividend is record_income with dividend_of. Cash that a reduction of capital pays back is neither a dividend nor another income, and these tools have no record for it: say so, and leave it to the owner. Shares that were bought are record_trade; a balance that is wrong for no known reason is reconcile_account.",
		func(ctx context.Context, r *reader, in shareChangeInput) (usecase.NoteOutput, error) {
			n := usecase.NoteShareChangeInput{Instrument: in.Instrument, Account: in.Account, Change: r.amount("change", in.Change)}
			n.NoteDetails = r.details(caller, in.detailsInput)
			return uc.NoteShareChange(ctx, n)
		})
}

type instrumentInput struct {
	Code string `json:"code" jsonschema:"The code it is traded by, such as ETH, 2330, 00679B or AAPL. One of another market than Taiwan and the United States has the suffix that Yahoo Finance gives it, such as 7203.T."`
	Name string `json:"name"`
	Kind string `json:"kind" jsonschema:"crypto, stock or fund. An ETF is a stock. A fund that is not traded on an exchange has no price and is left out of the net worth."`
}

type instrumentOutput struct {
	Code  string `json:"code"`
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Added bool   `json:"added" jsonschema:"False when there was one of this code already, which is what is returned."`
}

func addInstrumentTool(s *sdk.Server, uc usecase.AddInstrument) {
	sdk.AddTool(s, &sdk.Tool{
		Name: "add_instrument",
		Description: "Add something that the owner can hold and that is not a currency, so that record_trade can name it. Use it only for one that bookkeeping_context does not have, " +
			"and confirm the code and the kind with the owner first: it takes effect at once and cannot be changed or taken back with these tools.",
		Annotations: &sdk.ToolAnnotations{Title: "Add instrument", IdempotentHint: true, DestructiveHint: new(false), OpenWorldHint: new(false)},
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in instrumentInput) (*sdk.CallToolResult, instrumentOutput, error) {
		out, err := uc.AddInstrument(ctx, usecase.AddInstrumentInput{Code: in.Code, Name: in.Name, Kind: in.Kind})
		if err != nil {
			return nil, instrumentOutput{}, explainSet(err)
		}
		return nil, instrumentOutput(out), nil
	})
}

type accountInput struct {
	Name           string `json:"name" jsonschema:"What the owner calls it, such as the name of the bank and what it is for."`
	Kind           string `json:"kind" jsonschema:"cash, bank, card, exchange, brokerage, wallet or loan. A wallet is one for cash, stored value or crypto that the owner keeps; a brokerage holds stocks and the money they are settled with; a loan is what is borrowed of an institution, and owes what it holds."`
	Institution    string `json:"institution,omitempty" jsonschema:"The bank, broker or exchange that keeps it, by the name of one that there is: a name that there is none of is refused, and the refusal says those that there are. Left out for cash and for a wallet that the owner keeps."`
	NewInstitution bool   `json:"new_institution,omitempty" jsonschema:"True to add the institution when there is none of that name. Only after the owner said that it is a new one, and not another spelling of one that there is."`
	ClosingDay     *int   `json:"closing_day,omitempty" jsonschema:"Of a card: the day of the month that its statement closes, 1 to 31."`
	PaymentDueDay  *int   `json:"payment_due_day,omitempty" jsonschema:"Of a card that has a closing_day: the day of the month that a statement is to be paid by."`
}

type accountOutput struct {
	Name             string `json:"name"`
	Kind             string `json:"kind"`
	Institution      string `json:"institution,omitempty"`
	ClosingDay       *int   `json:"closing_day,omitempty"`
	PaymentDueDay    *int   `json:"payment_due_day,omitempty"`
	Added            bool   `json:"added" jsonschema:"False when there was one of this name already, which is what is returned, as it is: nothing of it was changed."`
	InstitutionAdded bool   `json:"institution_added,omitempty"`
}

func addAccountTool(s *sdk.Server, uc usecase.AddAccount) {
	sdk.AddTool(s, &sdk.Tool{
		Name: "add_account",
		Description: "Add an account of the owner, so that the record tools can name it. Use it only for one that bookkeeping_context does not have, " +
			"and confirm the name, the kind and the institution with the owner first: it takes effect at once, its kind and institution cannot be changed and it cannot be deleted; change_account changes its name and the days of a card, and archives it. " +
			"It holds nothing when it is added: what it holds already is put in with reconcile_account, once for each currency or instrument, after the owner said how much there is.",
		Annotations: &sdk.ToolAnnotations{Title: "Add account", IdempotentHint: true, DestructiveHint: new(false), OpenWorldHint: new(false)},
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in accountInput) (*sdk.CallToolResult, accountOutput, error) {
		out, err := uc.AddAccount(ctx, usecase.AddAccountInput{
			Name: in.Name, Kind: in.Kind, Institution: in.Institution, NewInstitution: in.NewInstitution, ClosingDay: in.ClosingDay, PaymentDueDay: in.PaymentDueDay,
		})
		// No tool lists the institutions, so the advice of the other names does not fit.
		var name *usecase.UnknownNameError
		if errors.As(err, &name) && name.What == "institution" && !name.Ambiguous && len(name.Candidates) == 0 {
			return nil, accountOutput{}, fmt.Errorf("%w: there is no institution yet. %s. Once the owner said that it is one to add, call again with new_institution", err, noChange)
		}
		if name != nil && name.What == "institution" && !name.Ambiguous {
			return nil, accountOutput{}, fmt.Errorf("%w. %s. Use one of these names exactly, or, once the owner said that it is a new institution and not another spelling of one of these, call again with new_institution", err, noChange)
		}
		if err != nil {
			return nil, accountOutput{}, explainSet(err)
		}
		return nil, accountOutput(out), nil
	})
}

type changeAccountInput struct {
	Account       string `json:"account" jsonschema:"The account, by its name in bookkeeping_context."`
	NewName       string `json:"new_name,omitempty" jsonschema:"The change, when it is the name: what the account is called from now on."`
	ClosingDay    *int   `json:"closing_day,omitempty" jsonschema:"The change, when it is the days of a card: the day of the month that its statement closes, 1 to 31. The payment due day stays as it is unless it is given too."`
	PaymentDueDay *int   `json:"payment_due_day,omitempty" jsonschema:"The day of the month that a statement is to be paid by. The closing day stays as it is unless it is given too, and the card has to have one."`
	ClearDays     bool   `json:"clear_days,omitempty" jsonschema:"The change, when the card is to have neither day any more."`
	Archive       bool   `json:"archive,omitempty" jsonschema:"The change, when the account is no longer used: true takes it out of bookkeeping_context. Its transactions stay."`
}

type changeAccountOutput struct {
	Name          string `json:"name"`
	Kind          string `json:"kind"`
	ClosingDay    *int   `json:"closing_day,omitempty"`
	PaymentDueDay *int   `json:"payment_due_day,omitempty"`
	Archived      bool   `json:"archived,omitempty"`
}

func changeAccountTool(s *sdk.Server, uc usecase.ChangeAccount) {
	sdk.AddTool(s, &sdk.Tool{
		Name: "change_account",
		Description: "Change one thing of an account of the owner: its name, the closing day and payment due day of a card, or archive one that is no longer used. " +
			"One change a call, and only after the owner said so: it takes effect at once. " +
			"A new name changes what every transaction of the account is listed under. " +
			"While the import is in use, an account that has imported transactions can be neither renamed nor archived with these tools: the import knows it by its name, and does not run while it is archived. " +
			"The days of a card are not kept by date: changing them cuts the statements of the past again. " +
			"An account is archived only when it holds nothing, has no instalment still to be charged and no draft that moves it; archiving cannot be undone with these tools. " +
			"The kind and the institution of an account cannot be changed, and an account cannot be deleted.",
		Annotations: &sdk.ToolAnnotations{Title: "Change account", IdempotentHint: true, DestructiveHint: new(true), OpenWorldHint: new(false)},
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in changeAccountInput) (*sdk.CallToolResult, changeAccountOutput, error) {
		out, err := uc.ChangeAccount(ctx, usecase.ChangeAccountInput{
			Account: in.Account, NewName: in.NewName, ClosingDay: in.ClosingDay, PaymentDueDay: in.PaymentDueDay, ClearDays: in.ClearDays, Archive: in.Archive,
		})
		if errors.Is(err, usecase.ErrAccountHolds) {
			return nil, changeAccountOutput{}, fmt.Errorf("%w. %s. Tell the owner what stands in the way. A balance is moved out with record_transfer or put right with reconcile_account, and the draft that makes has to be confirmed; a draft is confirmed or discarded, and one of an import is for the owner to confirm, not for these tools, until the owner has retired the import; instalments have to be charged to the end. Then call again", err, noChange)
		}
		if errors.Is(err, usecase.ErrAccountImported) {
			return nil, changeAccountOutput{}, fmt.Errorf("%w. %s. Tell the owner that such an account cannot be renamed or archived with these tools: with another name the import would take all of its transactions for changed, and archived it would stop the import from running. The days of a card can still be changed. Only the owner can retire the import, with `maxos import moze retire`, and it cannot be undone", err, noChange)
		}
		if err != nil {
			return nil, changeAccountOutput{}, explainSet(err)
		}
		return nil, changeAccountOutput(out), nil
	})
}

type noInput struct{}

type worthOutput struct {
	Date          string       `json:"date"`
	Total         string       `json:"total_twd"`
	Missing       []string     `json:"without_price,omitempty" jsonschema:"What has no price today, which the total is without. Say so when you give the total."`
	Lines         []worthLine  `json:"holdings"`
	ByClass       []worthShare `json:"by_class,omitempty" jsonschema:"total_twd divided by the class of what is held: twd, foreign_currency, crypto, stock and fund, as target_mix has them. Each of the three ways adds up to total_twd; what is owed is negative, so a share may be above 100."`
	ByKind        []worthShare `json:"by_account_kind,omitempty" jsonschema:"total_twd divided by the kind of the account that holds it: cash, bank, card, exchange, brokerage, wallet, loan. Instalments still to be charged are with their account; dealings_with_parties is what parties owe the owner less what the owner owes them, which no account holds."`
	ByInstitution []worthShare `json:"by_institution,omitempty" jsonschema:"total_twd divided by the institution of the account that holds it, by its name; no_institution is the accounts that have none, and dealings_with_parties as in by_account_kind."`
	Unsettled     bool         `json:"by_account_left_out,omitempty" jsonschema:"True when by_account_kind and by_institution are left out because the ledger changed while it was read: ask again."`
	Goal          *goalItem    `json:"goal,omitempty" jsonschema:"What the owner wants the net worth to reach, and how far it is. Left out when they have set none: set_net_worth_goal sets one."`
	Mix           *mixItem     `json:"target_mix,omitempty" jsonschema:"What the owner wants the net worth to be made of, beside what it is made of. Left out when they have set none: set_target_mix sets one."`
}

// mixItem is the mix that is wanted beside the one there is.
type mixItem struct {
	Compared bool       `json:"compared" jsonschema:"False when the net worth is not above zero: then no share of it says anything, and only target_percent and value_twd are given."`
	Band     string     `json:"band_percent" jsonschema:"How many hundredths of the net worth a class is from its target before off_target is true. It is measured before percent is rounded, so go by off_target, and not by percent less target_percent."`
	Shares   []mixShare `json:"shares"`
}

type mixShare struct {
	Class       string `json:"class" jsonschema:"twd is TWD, with what cards and loans owe and what instalments are still to charge in it taken off, and what parties owe in it added; foreign_currency the other currencies, USDT among them, counted the same way; crypto, stock and fund are the instruments of that kind, an ETF being a stock. What has no price is in none, and the net worth is without it: when get_net_worth or set_target_mix names any in without_price, say that the percents and moves are without them."`
	Target      string `json:"target_percent"`
	Value       string `json:"value_twd"`
	Percent     string `json:"percent,omitempty" jsonschema:"How much of the net worth value_twd is, in hundredths."`
	TargetValue string `json:"target_value_twd,omitempty"`
	Move        string `json:"move_twd,omitempty" jsonschema:"What is to be added to make it target_value_twd, negative for what is to be taken away. The moves of all classes add up to zero."`
	Off         bool   `json:"off_target,omitempty"`
}

// mixClasses are the names that the tools give the sorts of thing.
var mixClasses = map[usecase.NetWorthClass]string{
	usecase.NetWorthClassBase: "twd", usecase.NetWorthClassForeign: "foreign_currency", usecase.NetWorthClassCrypto: "crypto",
	usecase.NetWorthClassStock: "stock", usecase.NetWorthClassFund: "fund",
}

func toMix(m *usecase.NetWorthMix) *mixItem {
	if m == nil {
		return nil
	}
	item := &mixItem{Compared: m.Compared, Band: m.Band.String(), Shares: make([]mixShare, len(m.Shares))}
	for i, s := range m.Shares {
		item.Shares[i] = mixShare{
			Class: mixClasses[s.Class], Target: s.Target.String(), Value: s.Value.String(),
			Percent: optionalString(s.Percent), TargetValue: optionalString(s.TargetValue), Move: optionalString(s.Move), Off: s.Off,
		}
	}
	return item
}

type mixInput struct {
	Base    string `json:"twd_percent,omitempty" jsonschema:"How much of the net worth is to be TWD, in hundredths, as a plain number with at most one decimal place. Left out is zero."`
	Foreign string `json:"foreign_currency_percent,omitempty" jsonschema:"The other currencies together, USDT among them."`
	Crypto  string `json:"crypto_percent,omitempty"`
	Stock   string `json:"stock_percent,omitempty" jsonschema:"The instruments of the kind stock, an ETF among them."`
	Fund    string `json:"fund_percent,omitempty" jsonschema:"The instruments of the kind fund. One that has no price, as a fund that is not traded on an exchange has none, counts as nothing: a share that is wanted of such funds is never met, so say that before you set one."`
	Band    string `json:"band_percent,omitempty" jsonschema:"How many hundredths of the net worth a class may be from its target before off_target is true: above 0 and at most 100, with at most one decimal place. Left out is 5, also when a band was set before: setting replaces it with the rest."`
	Remove  bool   `json:"remove,omitempty" jsonschema:"True to take the mix away. Give nothing else with it."`
}

type mixOutput struct {
	Total   string   `json:"net_worth_twd"`
	Missing []string `json:"without_price,omitempty" jsonschema:"What has no price today, which the net worth and every class are without."`
	Mix     *mixItem `json:"target_mix,omitempty" jsonschema:"The mix as it is now. Left out when it was taken away."`
}

func addSetMixTool(s *sdk.Server, uc usecase.SetTargetMix) {
	sdk.AddTool(s, &sdk.Tool{
		Name: "set_target_mix",
		Description: "Set how much of their net worth the owner wants each class to be, in hundredths that add up to 100, or take the mix away. There is one mix: setting it again replaces all of it. " +
			"Setting replaces the shares and the band together, so read get_net_worth first and give band_percent again when the owner did not ask to change it. " +
			"Use it only when the owner names the shares themselves; do not suggest any. It changes no transaction. " +
			"The answer sets it beside what the net worth is made of today, and says what would have to be moved to match it. That is arithmetic and no advice: it counts no tax and no fee, and says nothing of whether to move.",
		Annotations: setAnnotations("Set the target mix"),
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in mixInput) (*sdk.CallToolResult, mixOutput, error) {
		r := &reader{}
		shares := make(map[usecase.NetWorthClass]decimal.Decimal)
		for _, f := range []struct {
			class usecase.NetWorthClass
			field string
			value string
		}{
			{usecase.NetWorthClassBase, "twd_percent", in.Base}, {usecase.NetWorthClassForeign, "foreign_currency_percent", in.Foreign},
			{usecase.NetWorthClassCrypto, "crypto_percent", in.Crypto}, {usecase.NetWorthClassStock, "stock_percent", in.Stock},
			{usecase.NetWorthClassFund, "fund_percent", in.Fund},
		} {
			if share := r.optionalAmount(f.field, f.value); share != nil {
				shares[f.class] = *share
			}
		}
		band := r.optionalAmount("band_percent", in.Band)
		// A percent that cannot be read is not one that was left out.
		switch {
		case len(r.problems) > 0:
		case in.Remove && band != nil && len(shares) == 0:
			r.check(errors.New("give no band_percent with remove"))
		case !in.Remove && band != nil && len(shares) == 0:
			r.check(errors.New("band_percent is set together with the percents: give them again"))
		case in.Remove == (len(shares) > 0):
			r.check(errors.New("give either the percents, or remove"))
		}
		if err := errors.Join(r.problems...); err != nil {
			return nil, mixOutput{}, err
		}
		n := usecase.SetTargetMixInput{Shares: shares, Band: band}
		if in.Remove {
			n.Shares = nil
		}
		out, err := uc.SetTargetMix(ctx, n)
		if err != nil {
			return nil, mixOutput{}, explainSet(err)
		}
		return nil, mixOutput{Total: out.Total.String(), Missing: out.Without, Mix: toMix(out.Mix)}, nil
	})
}

// goalItem is the goal and how far the net worth is from it.
type goalItem struct {
	Amount        string `json:"amount_twd"`
	ReachBy       string `json:"reach_by,omitempty" jsonschema:"The day the owner wants it reached by, when they named one."`
	Left          string `json:"left_twd" jsonschema:"What is missing: zero once it is reached."`
	Percent       string `json:"percent" jsonschema:"How much of the goal the net worth is, in hundredths."`
	Reached       bool   `json:"reached"`
	MonthlySaved  string `json:"saved_per_month_twd,omitempty" jsonschema:"What was saved in a month on average in the months of the last year that are over and have income or expenses. Left out when there are none."`
	MonthsToGo    *int   `json:"months_to_go,omitempty" jsonschema:"How many more months of saving saved_per_month_twd it takes. It counts nothing that investments may gain or lose from now on: say so. Left out once it is reached, when nothing is saved in a month, and when it would take more than a hundred years."`
	ExpectedIn    string `json:"expected_in,omitempty" jsonschema:"The month that it would be reached in then, YYYY-MM."`
	MonthsLeft    *int   `json:"months_until_reach_by,omitempty" jsonschema:"With a reach_by that has not passed: the months after this one until its month, that one counted. Zero when reach_by is in this month."`
	NeededMonthly string `json:"needed_per_month_twd,omitempty" jsonschema:"With a reach_by that has not passed: what has to be saved in each of those months to reach it in time, or in this month when reach_by is in it."`
	Late          bool   `json:"reach_by_passed,omitempty" jsonschema:"True when reach_by has passed and it is not reached: there is nothing to be in time for, and the owner may want another day."`
}

func toGoal(g *usecase.NetWorthGoal) *goalItem {
	if g == nil {
		return nil
	}
	item := &goalItem{
		Amount: g.Amount.String(), ReachBy: optionalDay(g.ReachBy), Left: g.Left.String(), Percent: g.Percent.String(), Reached: g.Reached,
		MonthlySaved: optionalString(g.MonthlySaved), MonthsToGo: g.MonthsToGo, MonthsLeft: g.MonthsLeft, NeededMonthly: optionalString(g.NeededMonthly),
		Late: g.Late,
	}
	if g.ExpectedIn != nil {
		item.ExpectedIn = g.ExpectedIn.Format("2006-01")
	}
	return item
}

type goalInput struct {
	Amount  string `json:"amount_twd,omitempty" jsonschema:"What the net worth is to reach, in TWD, as a plain number above zero."`
	ReachBy string `json:"reach_by,omitempty" jsonschema:"The day to reach it by, YYYY-MM-DD, after today. Without it the goal has no day: to change only the amount of a goal that has one, give its reach_by again, as get_net_worth says it."`
	Remove  bool   `json:"remove,omitempty" jsonschema:"True to take the goal away. Give nothing else with it."`
}

type goalOutput struct {
	Total   string    `json:"net_worth_twd"`
	Missing []string  `json:"without_price,omitempty" jsonschema:"What has no price today, which the net worth is without."`
	Goal    *goalItem `json:"goal,omitempty" jsonschema:"The goal as it is now. Left out when it was taken away."`
}

func addSetGoalTool(s *sdk.Server, uc usecase.SetGoal) {
	sdk.AddTool(s, &sdk.Tool{
		Name: "set_net_worth_goal",
		Description: "Set what the owner wants their net worth to reach, in TWD, and by when if they say, or take the goal away. There is one goal: setting it again replaces it. " +
			"Use it only when the owner names the amount themselves; do not suggest one. It changes no transaction. " +
			"Setting replaces the amount and the day together, so read get_net_worth first and give again what is to stay. " +
			"The answer says how far the net worth of today is from it, and how long it takes at what was saved lately, which counts nothing that investments may gain or lose from now on: it is arithmetic and no advice.",
		Annotations: setAnnotations("Set the net worth goal"),
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in goalInput) (*sdk.CallToolResult, goalOutput, error) {
		r := &reader{}
		n := usecase.SetGoalInput{Amount: r.optionalAmount("amount_twd", in.Amount)}
		day, err := parseOptionalDate("reach_by", in.ReachBy)
		r.check(err)
		n.ReachBy = day
		if in.Remove == (n.Amount != nil) {
			r.check(errors.New("give either amount_twd, or remove"))
		}
		if in.Remove && day != nil {
			r.check(errors.New("give no reach_by with remove"))
		}
		if err := errors.Join(r.problems...); err != nil {
			return nil, goalOutput{}, err
		}
		out, err := uc.SetGoal(ctx, n)
		if err != nil {
			return nil, goalOutput{}, explainSet(err)
		}
		return nil, goalOutput{Total: out.Total.String(), Missing: out.Without, Goal: toGoal(out.Goal)}, nil
	})
}

// worthShare is a part of the net worth, in one of the ways it is divided.
type worthShare struct {
	Name    string `json:"name"`
	Value   string `json:"value_twd"`
	Percent string `json:"percent,omitempty" jsonschema:"How much of total_twd it is, in hundredths. Left out when total_twd is not above zero."`
}

// The names of the shares that are of no account.
const (
	shareOfDealings      = "dealings_with_parties"
	shareOfNoInstitution = "no_institution"
)

type worthLine struct {
	Code     string `json:"code"`
	Quantity string `json:"quantity" jsonschema:"Accounts, what parties owe the owner less what the owner owes them, and instalments still to be charged, together."`
	Price    string `json:"price_twd,omitempty"`
	PriceOn  string `json:"price_of,omitempty" jsonschema:"The day the price is of."`
	Value    string `json:"value_twd,omitempty"`
}

func addNetWorthTool(s *sdk.Server, uc usecase.GetNetWorth, institutions usecase.ListInstitutions) {
	sdk.AddTool(s, &sdk.Tool{
		Name: "get_net_worth",
		Description: "Get what everything the owner has and owes is worth today in TWD: accounts, dealings with parties and instalments still to be charged, at today's rates and prices. Only confirmed transactions count. " +
			"It divides that in three ways: by the class of what is held, by the kind of account and by institution. " +
			"It says how far that is from the goal of the owner, and sets the mix that they want beside what it is made of, when they have set them. For how it changed in a month use get_monthly_review.",
		Annotations: &sdk.ToolAnnotations{Title: "Net worth", ReadOnlyHint: true, OpenWorldHint: new(true)},
	}, func(ctx context.Context, _ *sdk.CallToolRequest, _ noInput) (*sdk.CallToolResult, worthOutput, error) {
		// The months of a year tell what is saved in a month, which the goal is measured by.
		out, err := uc.GetNetWorth(ctx, usecase.GetNetWorthInput{Composition: true, Goal: true, Mix: true})
		if err != nil {
			return nil, worthOutput{}, explainRead(err)
		}
		result := worthOutput{
			Date: out.Day.Format(time.DateOnly), Total: out.Total.String(), Lines: make([]worthLine, len(out.Lines)), Goal: toGoal(out.Goal), Mix: toMix(out.Mix),
			Unsettled: out.Unsettled,
		}
		share := func(name string, s usecase.NetWorthShare) worthShare {
			return worthShare{Name: name, Value: s.Value.String(), Percent: optionalString(s.Percent)}
		}
		for _, s := range out.Classes {
			result.ByClass = append(result.ByClass, share(mixClasses[s.Class], s.NetWorthShare))
		}
		for _, s := range out.AccountKinds {
			name := s.AccountKind
			if s.Dealings {
				name = shareOfDealings
			}
			result.ByKind = append(result.ByKind, share(name, s.NetWorthShare))
		}
		if len(out.Institutions) > 0 {
			// Archived ones too: an account of one may still hold something.
			listed, err := institutions.ListInstitutions(ctx, usecase.ListInstitutionsInput{IncludeArchived: true})
			if err != nil {
				return nil, worthOutput{}, explainRead(err)
			}
			names := make(map[uuid.UUID]string, len(listed.Institutions))
			for _, i := range listed.Institutions {
				names[i.ID] = i.Name
			}
			for _, s := range out.Institutions {
				name := shareOfNoInstitution
				switch {
				case s.Dealings:
					name = shareOfDealings
				case s.InstitutionID != nil:
					name = names[*s.InstitutionID]
				}
				result.ByInstitution = append(result.ByInstitution, share(name, s.NetWorthShare))
			}
		}
		for i, l := range out.Lines {
			result.Lines[i] = worthLine{Code: l.Code, Quantity: l.Quantity.String(), Price: optionalString(l.Price), Value: optionalString(l.Value)}
			if l.PriceOn != nil {
				result.Lines[i].PriceOn = l.PriceOn.Format(time.DateOnly)
			}
			if l.Value == nil {
				result.Missing = append(result.Missing, l.Code)
			}
		}
		return nil, result, nil
	})
}

type cashFlowOutput struct {
	Date     string            `json:"date"`
	Cash     string            `json:"in_accounts_twd" jsonschema:"What the accounts that are neither a card nor a loan hold of currencies, at today's rates: what the payments are made of. Stocks, funds and crypto are not in it."`
	Due      string            `json:"to_pay_twd" jsonschema:"All payments together."`
	Left     string            `json:"left_twd" jsonschema:"in_accounts_twd less to_pay_twd, with no income counted. Negative when the accounts do not pay for it."`
	Payments []cashPaymentItem `json:"payments" jsonschema:"By their day, those of cards that have no day first."`
	Months   []cashMonthItem   `json:"months" jsonschema:"The month of today and those after it, as many as were asked for."`
	Average  *cashAverageItem  `json:"average,omitempty" jsonschema:"Left out when no month that is over tells what one costs, and when a currency that is held has no rate."`
	Without  []string          `json:"without_rate,omitempty" jsonschema:"Currencies that have no rate today. What is held, owed or charged in them is in nothing here: say so."`
}

type cashPaymentItem struct {
	Account     string   `json:"account" jsonschema:"The card that is paid, or the account that is charged."`
	Card        bool     `json:"card"`
	Charge      string   `json:"recurring_charge,omitempty" jsonschema:"The name of the recurring charge, of a payment of one that no card is charged."`
	DueOn       string   `json:"due_on,omitempty" jsonschema:"Left out for what a card owes now that has no closing day or no payment due day: it is to be paid on no known day. What such a card is charged after today has the day it is charged, before which it cannot be paid."`
	Late        bool     `json:"past_due,omitempty" jsonschema:"True when due_on is before today and by the ledger it is not paid in full. It may be paid and not recorded: ask."`
	Amount      string   `json:"amount_twd" jsonschema:"What leaves the accounts: the parts together, less card_credit_twd."`
	Billed      string   `json:"billed_twd,omitempty" jsonschema:"Of a card: what statements that have closed are still owed, or all that a card without a day owes."`
	Open        string   `json:"open_statement_twd,omitempty" jsonschema:"Of a card: what the statement that is open has charged so far. It grows until the statement closes."`
	Instalments string   `json:"instalments_twd,omitempty" jsonschema:"The periods of instalment plans that fall due after today, with their interest."`
	Charges     string   `json:"recurring_charges_twd,omitempty" jsonschema:"The recurring charges that fall due after today."`
	Credit      string   `json:"card_credit_twd,omitempty" jsonschema:"What the card holds, after it was paid more than it owed or was refunded, and pays of this: only of what it is charged in the same currency."`
	Unknown     []string `json:"amount_unknown_of,omitempty" jsonschema:"Recurring charges that are in it and not in amount_twd, because what they come to differs every time."`
	Left        string   `json:"left_twd" jsonschema:"in_accounts_twd less this payment and all before it."`
}

type cashMonthItem struct {
	Month  string `json:"month"`
	Cards  string `json:"cards_twd" jsonschema:"What the cards are paid in the month: by the day a statement is due, not the day of a purchase; a card without a closing day or a payment due day, by the day it is charged. What is past due or has no day is in the month of today."`
	Other  string `json:"other_twd" jsonschema:"What the other accounts are charged."`
	Due    string `json:"to_pay_twd"`
	Left   string `json:"left_twd" jsonschema:"in_accounts_twd less what is paid by the end of the month."`
	AtHand string `json:"at_hand_by_average_twd,omitempty" jsonschema:"What would be at hand at the end of the month if each month after this one saved what average says: another way of looking, not left_twd with income added. Money that leaves without being an expense is not taken off it: what is put into stocks, funds and crypto, what a loan is paid back, what is paid for others. Say so. Left out for the month of today."`
}

type cashAverageItem struct {
	Months  int    `json:"months" jsonschema:"How many months it is of: the latest that are over and have income or expenses, at most six."`
	Earned  string `json:"earned_per_month_twd" jsonschema:"Income and rewards."`
	Expense string `json:"spent_per_month_twd"`
	Saved   string `json:"saved_per_month_twd"`
	AtHand  string `json:"at_hand_twd" jsonschema:"The currencies in all accounts but loans today, less what the cards owe and what instalments are still to charge: paying a card does not change it."`
}

// nonZero writes an amount that there is, and nothing for none.
func nonZero(d decimal.Decimal) string {
	if d.IsZero() {
		return ""
	}
	return d.String()
}

type cashFlowInput struct {
	Months *int `json:"months,omitempty" jsonschema:"How many months to look at, the month of today among them: 1 to 24. Left out is 6."`
}

func addCashFlowTool(s *sdk.Server, uc usecase.GetCashFlow) {
	sdk.AddTool(s, &sdk.Tool{
		Name: "get_cash_flow",
		Description: "Get what is known to be paid in this month and those after it, six months in all unless months says another number, in TWD, and whether the money in the accounts pays for it: what the cards owe, by the day each statement is due, " +
			"the instalments still to be charged, and the recurring charges that fall due after today. Only confirmed transactions count. " +
			"It is not a guess of what will be spent: purchases that are not made yet are not in it, and no income is counted, so say that when you give left_twd. " +
			"Not in it either: what a card is to be paid after the last month that is looked at, also of what it owes already, transactions dated after today, what a loan is to be paid back, and recurring charges that fell due and are not recorded, which get_recurring_charges has. " +
			"A recurring charge that was recorded a few days before its day is in it twice until that day.",
		Annotations: &sdk.ToolAnnotations{Title: "Cash flow", ReadOnlyHint: true, OpenWorldHint: new(true)},
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in cashFlowInput) (*sdk.CallToolResult, cashFlowOutput, error) {
		var months int
		if in.Months != nil {
			// Nothing asks the use case for six: said, it is as much out of range as on the page.
			if months = *in.Months; months == 0 {
				return nil, cashFlowOutput{}, explainRead(fmt.Errorf("%w: 0 months, and 1 to %d are read", model.ErrCashFlowMonths, usecase.MaxCashFlowMonths))
			}
		}
		out, err := uc.GetCashFlow(ctx, usecase.GetCashFlowInput{Months: months})
		if err != nil {
			return nil, cashFlowOutput{}, explainRead(err)
		}
		result := cashFlowOutput{
			Date: out.Day.Format(time.DateOnly), Cash: out.Cash.String(), Due: out.Due.String(), Left: out.Left.String(), Without: out.Without,
			Payments: make([]cashPaymentItem, len(out.Payments)), Months: make([]cashMonthItem, len(out.Months)),
		}
		for i, p := range out.Payments {
			result.Payments[i] = cashPaymentItem{
				Account: p.Account, Card: p.Card, Charge: p.Charge, DueOn: optionalDay(p.DueOn), Late: p.Late, Amount: p.Amount.String(),
				Billed: nonZero(p.Billed), Open: nonZero(p.Open), Instalments: nonZero(p.Instalments), Charges: nonZero(p.Charges), Credit: nonZero(p.Credit),
				Unknown: p.Unknown, Left: p.Left.String(),
			}
		}
		for i, m := range out.Months {
			result.Months[i] = cashMonthItem{
				Month: m.Month.Format("2006-01"), Cards: m.Cards.String(), Other: m.Other.String(), Due: m.Due.String(), Left: m.Left.String(), AtHand: optionalString(m.AtHand),
			}
		}
		if a := out.Average; a != nil {
			result.Average = &cashAverageItem{Months: a.Months, Earned: a.Earned.String(), Expense: a.Expense.String(), Saved: a.Saved.String(), AtHand: a.AtHand.String()}
		}
		return nil, result, nil
	})
}

type investmentsOutput struct {
	Date        string           `json:"date"`
	Investments []investmentItem `json:"investments"`
	Unrealised  string           `json:"unrealised_gain_twd,omitempty" jsonschema:"Of those whose cost and price are both known. Left out when there is none."`
	Realised    string           `json:"realised_gain_twd"`
	Dividends   string           `json:"dividends_twd" jsonschema:"All cash dividends so far, which are income and in neither of the gains."`
	Return      *returnItem      `json:"return,omitempty" jsonschema:"Of all of them together, those that were sold too. Left out when that of any that is held or was paid for cannot be told."`
	Benchmarks  []benchmarkItem  `json:"benchmarks,omitempty" jsonschema:"What the same money would have come to in the market of what it was put in: stocks and funds beside 0050, crypto beside BTC, each apart. One for each of the two that something is still held of, unless the return of something of that market cannot be told."`
	Incomplete  bool             `json:"incomplete" jsonschema:"True when something is not known, and is left out of the sums. Say so when you give them."`
}

type investmentItem struct {
	Code        string      `json:"code"`
	Quantity    string      `json:"quantity"`
	AverageCost string      `json:"average_cost_twd,omitempty"`
	Cost        string      `json:"cost_twd,omitempty" jsonschema:"Left out when a rate that it needs is missing."`
	Estimated   bool        `json:"cost_estimated,omitempty" jsonschema:"True when some of it was held before the ledger began: its cost is the price of the day it was first recorded on, and not what was paid. It is true as well after a reverse split of more shares than are recorded: then reconcile_account puts the quantity right first, and set_average_cost does not help."`
	CostSetOn   string      `json:"cost_set_on,omitempty" jsonschema:"The last day that the owner gave the average cost for, with set_average_cost. The cost goes on from it. When it was given in another currency, the change of the rate until that day is in the cost, not in the gain."`
	Price       string      `json:"price_twd,omitempty"`
	PriceOn     string      `json:"price_of,omitempty"`
	Value       string      `json:"value_twd,omitempty"`
	Unrealised  string      `json:"unrealised_gain_twd,omitempty"`
	Realised    string      `json:"realised_gain_twd,omitempty"`
	RealisedEst bool        `json:"realised_gain_estimated,omitempty" jsonschema:"True when something was sold while its cost was estimated."`
	Dividends   string      `json:"dividends_twd,omitempty" jsonschema:"The cash dividends it has paid, before fees. They are income, and in neither of the gains."`
	Return      *returnItem `json:"return,omitempty" jsonschema:"Left out when it cannot be told: a price or a rate is missing, nothing was paid for it, its cost was set to zero, or more of it is sold than was recorded, so that its quantity is negative. With cost_estimated it rests on an estimate too: say so."`
}

// returnItem is what the money that was put in has earned.
type returnItem struct {
	Percent    string `json:"percent" jsonschema:"What the money that was put in has earned: what is left at the price of today, with what sales gave and the cash dividends, less what was paid for purchases, over the most money that was in at one time. What was held before the ledger began counts as bought at the price of that day; what a reconciliation found counts at the average cost, or at the price of that day when none was held, and what one took away as given back at its cost. Negative for a loss."`
	Annualised bool   `json:"annualised" jsonschema:"False when percent is of the whole time since the day in since, whatever its length: say so, and do not turn it into a rate of a year. True when the money was in for a year or more, weighed by its amount: then percent is the rate of a year that makes the payments what is left, in which money that was in for longer weighs more."`
	Since      string `json:"since" jsonschema:"The day of the first payment that is in it, YYYY-MM-DD: the day it was first bought or recorded, or the day that the average cost was last set for with set_average_cost, when what was before is not in it."`
}

// benchmarkItem is the market that some of the investments are compared with.
type benchmarkItem struct {
	Market  string      `json:"market" jsonschema:"stock: the stocks and funds that are held, whatever market they are of. crypto: the crypto that is held."`
	Code    string      `json:"code" jsonschema:"What it is compared with. 0050 is the fund of the fifty largest companies of Taiwan, with its dividends put back into it: it is one market, and not that of stocks elsewhere, so say so when what is held is mostly those. BTC is bitcoin in TWD at the rate of each day, so the change of the rate is in it; BTC that is held is beside itself, and leads only by what it was bought or sold for apart from the close of that day."`
	Gap     string      `json:"no_benchmark,omitempty" jsonschema:"Why this market has no figures, which are then to be ignored: no_prices when the prices of the market are not to be had or lack a day that money moved on, which may pass; short when on some day more money came out than the same money in the market would have been worth by then, so that it could not have been taken out of it: that says nothing of who is ahead today, and a purchase that is not recorded does it too; nothing_comparable when all of it that is held has a cost that the owner set, or quantities that a reconciliation added to or took from what was already held, which count at a cost and not at what they were worth on their day."`
	Without []string    `json:"without,omitempty" jsonschema:"What is not in the comparison, held or sold: its cost was set by the owner, or a reconciliation or a change of shares added to or took from what was already held, at what the rest had cost, which is not what it was worth on that day, so the market cannot be given the same money. Name them when you give the comparison: it is of the rest only, and so are all the figures here."`
	Held    string      `json:"held_value_twd,omitempty" jsonschema:"What the investments that are in the comparison are worth today."`
	Own     *returnItem `json:"own_return,omitempty" jsonschema:"The return of the investments that are in the comparison, which is that of all only when nothing of the other market was ever held and without is empty."`
	Value   string      `json:"value_twd,omitempty" jsonschema:"What the market would be worth had every payment of those investments bought it on its day instead, at the close of that day, and every payment that came out sold as much of it. No fee and no tax is counted."`
	PriceOn string      `json:"price_of,omitempty" jsonschema:"The day that the last price of the market is of, which value_twd is at: today, or the last day before it that it was traded on, or an earlier day when the source did not answer since."`
	Return  *returnItem `json:"market_return,omitempty" jsonschema:"Of the same payments, worked out as own_return is. Compare the two only when annualised is the same in both; lead_twd holds either way."`
	Lead    string      `json:"lead_twd,omitempty" jsonschema:"held_value_twd less value_twd: negative when the market did better."`
}

func toReturn(r *usecase.InvestmentReturn) *returnItem {
	if r == nil {
		return nil
	}
	return &returnItem{Percent: r.Percent.String(), Annualised: r.Annualised, Since: r.Since.Format(time.DateOnly)}
}

func addInvestmentsTool(s *sdk.Server, uc usecase.GetInvestments) {
	sdk.AddTool(s, &sdk.Tool{
		Name: "get_investments",
		Description: "Get what the owner holds that is not a currency, what it cost on average, what it is worth today and what was gained, in TWD. What was paid in another currency counts at the rate of its day, so a gain has the change of the rate in it; fees are expenses and not in the cost. " +
			"It says what is, and is no advice: do not turn it into one.",
		Annotations: &sdk.ToolAnnotations{Title: "Investments", ReadOnlyHint: true, OpenWorldHint: new(true)},
	}, func(ctx context.Context, _ *sdk.CallToolRequest, _ noInput) (*sdk.CallToolResult, investmentsOutput, error) {
		out, err := uc.GetInvestments(ctx)
		if err != nil {
			return nil, investmentsOutput{}, explainRead(err)
		}
		result := investmentsOutput{
			Date: out.Day.Format(time.DateOnly), Investments: make([]investmentItem, len(out.Investments)),
			Unrealised: optionalString(out.Unrealised), Realised: out.Realised.String(), Dividends: out.Dividends.String(), Incomplete: out.Incomplete,
			Return: toReturn(out.Return),
		}
		for _, b := range out.Benchmarks {
			item := benchmarkItem{Market: string(b.Market), Code: b.Code, Gap: string(b.Gap), Without: b.Without}
			if b.Gap == "" {
				item.Held, item.Own, item.Value, item.PriceOn = b.Held.String(), toReturn(&b.Own), b.Value.String(), b.PriceOn.Format(time.DateOnly)
				item.Return, item.Lead = toReturn(&b.Return), b.Lead.String()
			}
			result.Benchmarks = append(result.Benchmarks, item)
		}
		for i, v := range out.Investments {
			result.Investments[i] = toInvestment(v)
		}
		return nil, result, nil
	})
}

// costPlaces is how many places an average cost, which has no end, is given with.
const costPlaces = 8

type reviewInput struct {
	Month string `json:"month,omitempty" jsonschema:"YYYY-MM. Last month when left out."`
}

type reviewOutput struct {
	From      string `json:"from"`
	To        string `json:"to"`
	Over      bool   `json:"month_over" jsonschema:"False for the month under way: everything is up to today, and compared with the same days of the month before."`
	Income    string `json:"income_twd"`
	Rewards   string `json:"rewards_twd"`
	Expense   string `json:"expense_twd"`
	Saved     string `json:"saved_twd" jsonschema:"Income and rewards less expense."`
	Rate      string `json:"saving_rate_percent,omitempty" jsonschema:"How much of income and rewards was saved, in hundredths; negative when more was spent than earned. Left out when nothing was earned. Of a month that is not over it is of the days so far, and says little before the income of the month has come."`
	LastSpent string `json:"expense_month_before_twd"`

	Top  []reviewCategory `json:"top_categories"`
	Rose []reviewCategory `json:"grew_most" jsonschema:"The categories that grew the most since the month before."`

	NetWorth *reviewWorth   `json:"net_worth,omitempty"`
	Budgets  []reviewBudget `json:"area_budgets,omitempty"`

	Drafts        int                  `json:"drafts_waiting" jsonschema:"Transactions of the month that wait to be confirmed, and are in no figure here. When there are any, say so first: the figures will change."`
	EarlierDrafts int                  `json:"earlier_drafts_waiting" jsonschema:"Transactions of the months before that wait to be confirmed. They would change the month before that this one is compared with, and the net worth: say so when there are any."`
	Unreconciled  []reviewUnreconciled `json:"accounts_not_reconciled,omitempty" jsonschema:"Accounts whose balance has not been compared with what is really there on the last of these days or since, so that something may be missing."`
}

type reviewUnreconciled struct {
	Account string `json:"account"`
	Last    string `json:"last_reconciled,omitempty" jsonschema:"The last day it was compared. Left out when it never was."`
}

type reviewCategory struct {
	Name      string `json:"name"`
	Amount    string `json:"amount_twd"`
	LastMonth string `json:"month_before_twd"`
}

type reviewWorth struct {
	Total   string   `json:"total_twd" jsonschema:"At the end of the month, or today."`
	Missing []string `json:"without_price,omitempty" jsonschema:"What had no price, which the total is without."`
	Change  string   `json:"change_twd,omitempty" jsonschema:"Since the end of the month before. This and what it is made of are left out when a price is missing. It is income_twd plus rewards_twd less expense_twd, plus the three figures below."`
	// The rest of the change that is not in the figures above.
	Investment string `json:"of_investments_twd,omitempty" jsonschema:"What the investments gained or lost."`
	FX         string `json:"of_exchange_rates_twd,omitempty" jsonschema:"What currencies gained or lost against TWD."`
	Other      string `json:"of_other_twd,omitempty" jsonschema:"Balances that were first recorded in the month, and quantities that were put right: nothing that was earned."`
}

type reviewBudget struct {
	Area   string `json:"area"`
	Budget string `json:"budget_twd"`
	Spent  string `json:"spent_twd"`
	Over   bool   `json:"over"`
	Ahead  bool   `json:"ahead_of_time,omitempty" jsonschema:"True when more of the budget is spent than of the month is gone."`
}

func addReviewTool(s *sdk.Server, uc usecase.GetMonthlyReview, today func() time.Time) {
	sdk.AddTool(s, &sdk.Tool{
		Name: "get_monthly_review",
		Description: "Get how a month went: income, expense and what was saved, the categories, the budgets, the net worth and why it changed, and what is still to be confirmed or reconciled. " +
			"Use it when the owner asks how a month was, or for a summary. Give the figures as they are, and say what is still open before drawing anything from them.",
		Annotations: &sdk.ToolAnnotations{Title: "Monthly review", ReadOnlyHint: true, OpenWorldHint: new(true)},
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in reviewInput) (*sdk.CallToolResult, reviewOutput, error) {
		now := today()
		month := time.Date(now.Year(), now.Month()-1, 1, 0, 0, 0, 0, time.UTC)
		if in.Month != "" {
			var err error
			if month, err = parseMonth("month", in.Month); err != nil {
				return nil, reviewOutput{}, err
			}
		}
		out, err := uc.GetMonthlyReview(ctx, usecase.GetMonthlyReviewInput{Month: month})
		if errors.Is(err, usecase.ErrMonthNotBegun) {
			return nil, reviewOutput{}, err
		}
		if err != nil {
			return nil, reviewOutput{}, explainRead(err)
		}
		return nil, toReview(out), nil
	})
}

func toReview(out usecase.MonthlyReview) reviewOutput {
	result := reviewOutput{
		From: out.Days.From.Format(time.DateOnly), To: out.Days.To.Format(time.DateOnly), Over: out.Over,
		Income: out.Income.String(), Rewards: out.Rewards.String(), Expense: out.Expense.String(), Saved: out.Saved.String(),
		LastSpent: out.Spent.LastMonth.String(), Top: toReviewCategories(out.Top), Rose: toReviewCategories(out.Rose),
		Drafts: out.Drafts, EarlierDrafts: out.EarlierDrafts, Rate: optionalString(out.SavingRate),
	}
	for _, a := range out.Unreconciled {
		u := reviewUnreconciled{Account: a.Account}
		if a.Last != nil {
			u.Last = a.Last.Format(time.DateOnly)
		}
		result.Unreconciled = append(result.Unreconciled, u)
	}
	if w := out.NetWorth; w != nil {
		result.NetWorth = &reviewWorth{Total: w.Total.String(), Missing: w.Missing}
		if c := w.Change; c != nil {
			result.NetWorth.Change, result.NetWorth.Investment = c.Total.String(), c.Investment.String()
			result.NetWorth.FX, result.NetWorth.Other = c.FX.String(), c.Other.String()
		}
	}
	for _, b := range out.Budgets {
		result.Budgets = append(result.Budgets, reviewBudget{Area: b.Area, Budget: b.Budget.String(), Spent: b.Spent.String(), Over: b.Over, Ahead: b.Ahead && !b.Over})
	}
	return result
}

func toReviewCategories(in []usecase.ReviewedCategory) []reviewCategory {
	out := make([]reviewCategory, len(in))
	for i, c := range in {
		out[i] = reviewCategory{Name: c.Name, Amount: c.Amount.String(), LastMonth: c.LastMonth.String()}
	}
	return out
}

type costInput struct {
	Instrument  string `json:"instrument" jsonschema:"The code of what is held, such as BTC."`
	AverageCost string `json:"average_cost,omitempty" jsonschema:"What one unit cost on average, as a plain number: the average price that the exchange or the broker shows. When it shows only what all of it cost, divide that by the quantity it shows."`
	Currency    string `json:"currency,omitempty" jsonschema:"The currency of average_cost, such as USD or TWD. Another than TWD counts at the rate of as_of."`
	AsOf        string `json:"as_of,omitempty" jsonschema:"The day that the figure is of, YYYY-MM-DD. Today when left out. What is bought until the end of that day is taken to be in it: after a purchase later that day, set it again."`
	Remove      bool   `json:"remove,omitempty" jsonschema:"True to take away the cost that was set for as_of, so that the transactions say it again."`
}

type costOutput struct {
	Investment investmentItem `json:"investment" jsonschema:"What is held now, and what it cost."`
	Rates      []string       `json:"exchange_rates,omitempty"`
}

func addSetCostTool(s *sdk.Server, uc usecase.SetNamedCost, today func() time.Time) {
	sdk.AddTool(s, &sdk.Tool{
		Name: "set_average_cost",
		Description: "Say what one unit of an investment cost the owner on average, when their exchange or broker shows another cost than get_investments: the trades of an import lack decimal places, and some are missing. " +
			"It takes effect at once, for the gain that is not realised yet and for sales from that day on; it changes no transaction, no quantity and no gain realised before. " +
			"Call it only with a figure that the owner reads off or shows you, never with one from a market price. When the quantity is wrong too, put that right with reconcile_account, before or after; when the ledger has none of it, before. " +
			"A cost in dollars is turned into TWD at the rate of as_of, so the gain no longer has the change of the rate until then in it: tell the owner, and take a cost in TWD when they have one.",
		Annotations: setAnnotations("Set the average cost of an investment"),
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in costInput) (*sdk.CallToolResult, costOutput, error) {
		r := &reader{}
		n := usecase.SetNamedCostInput{Instrument: in.Instrument, UnitCost: r.optionalAmount("average_cost", in.AverageCost), Currency: in.Currency, AsOf: today()}
		day, err := parseOptionalDate("as_of", in.AsOf)
		r.check(err)
		if day != nil {
			n.AsOf = *day
		}
		if in.Remove == (n.UnitCost != nil) {
			r.check(errors.New("give either average_cost with its currency, or remove"))
		}
		if err := errors.Join(r.problems...); err != nil {
			return nil, costOutput{}, err
		}
		out, err := uc.SetNamedCost(ctx, n)
		var noRate *usecase.RateUnavailableError
		if errors.As(err, &noRate) {
			return nil, costOutput{}, fmt.Errorf("%w. %s. Ask the owner for the average cost in TWD and give it in average_cost, with TWD as currency, or try again later", err, noChange)
		}
		if err != nil {
			return nil, costOutput{}, explainSet(err)
		}
		return nil, costOutput{Investment: toInvestment(out.Investment), Rates: rateTexts(out.Rates)}, nil
	})
}

func toInvestment(v usecase.Investment) investmentItem {
	item := investmentItem{
		Code: v.Code, Quantity: v.Quantity.String(), Cost: optionalString(v.Cost), Estimated: v.Estimated, CostSetOn: optionalDay(v.CostSetOn),
		Price: optionalString(v.Price), PriceOn: optionalDay(v.PriceOn), Value: optionalString(v.Value),
		Unrealised: optionalString(v.Unrealised), Realised: optionalString(v.Realised), RealisedEst: v.RealisedEstimated,
		Return: toReturn(v.Return),
	}
	if !v.Dividends.IsZero() {
		item.Dividends = v.Dividends.String()
	}
	if v.AverageCost != nil {
		item.AverageCost = v.AverageCost.Round(costPlaces).String()
	}
	return item
}
