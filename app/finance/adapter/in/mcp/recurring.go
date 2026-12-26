package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/pkg/mcpserver"
)

type chargeInput struct {
	Name        string `json:"name" jsonschema:"What the owner calls it, such as Apple One. One that has the name is replaced whole."`
	Account     string `json:"account" jsonschema:"The account or card it is charged to."`
	Currency    string `json:"currency" jsonschema:"The currency the account is charged in."`
	Amount      string `json:"amount,omitempty" jsonschema:"What is charged each time, as a plain number. Leave it out only when it differs every time, such as a telephone bill."`
	Category    string `json:"category" jsonschema:"An expense category, written as bookkeeping_context gives it."`
	Area        string `json:"area,omitempty"`
	EveryMonths int    `json:"every_months,omitempty" jsonschema:"1 for every month, which is the default, up to 12 for once a year."`
	FirstDue    string `json:"first_due" jsonschema:"The first day it is to be recorded for, YYYY-MM-DD, at most a year ago; the others are on the same day of the month. For a new one, ask the owner, or take the first charge that is not recorded yet; when the charges until some day will come with an import, take the first one after it. To change something else than the days, give the first_due it has."`
	LastDue     string `json:"last_due,omitempty" jsonschema:"The last day it is charged, when it ends by itself."`
}

type charge struct {
	Name        string `json:"name"`
	Account     string `json:"account"`
	Currency    string `json:"currency"`
	Amount      string `json:"amount,omitempty" jsonschema:"Left out when it differs every time."`
	Category    string `json:"category"`
	Area        string `json:"area,omitempty"`
	EveryMonths int    `json:"every_months"`
	FirstDue    string `json:"first_due" jsonschema:"The first day it was set for, which says the day of the month."`
	NextDue     string `json:"next_due,omitempty" jsonschema:"The first day after today that it is charged. Left out when it has ended."`
	LastDue     string `json:"last_due,omitempty"`
}

func toCharge(c usecase.NamedCharge) charge {
	return charge{
		Name: c.Name, Account: c.Account, Currency: c.Currency, Amount: optionalString(c.Amount), Category: c.Category, Area: c.Area,
		EveryMonths: c.EveryMonths, FirstDue: c.FirstDue.Format(time.DateOnly), NextDue: optionalDay(c.NextDue), LastDue: optionalDay(c.EndsOn),
	}
}

type chargeOutput struct {
	Charge charge `json:"charge"`
}

func addSetChargeTool(s *sdk.Server, uc usecase.SetNamedCharge) {
	sdk.AddTool(s, &sdk.Tool{
		Name: "set_recurring_charge",
		Description: "Add an expense that comes back every so many months, such as a subscription, an insurance or rent, or change one. " +
			"It takes effect at once and records nothing: once a day it is charged on has come, get_recurring_charges has it as due. " +
			"To change it, give all of it again; a new amount or account goes for every day that is not recorded, so record what is due at the old one first; what is recorded stays so. A purchase paid in instalments is not one, and neither is a transfer or a trade.",
		Annotations: setAnnotations("Set a recurring charge"),
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in chargeInput) (*sdk.CallToolResult, chargeOutput, error) {
		r := &reader{}
		n := usecase.SetNamedChargeInput{
			Name: in.Name, Account: in.Account, Currency: in.Currency, Category: in.Category, Area: in.Area,
			Amount: r.optionalAmount("amount", in.Amount), EveryMonths: max(in.EveryMonths, 1),
		}
		if in.EveryMonths < 0 {
			n.EveryMonths = in.EveryMonths
		}
		var err error
		n.FirstDue, err = parseDate("first_due", in.FirstDue)
		r.check(err)
		n.LastDue, err = parseOptionalDate("last_due", in.LastDue)
		r.check(err)
		if err := errors.Join(r.problems...); err != nil {
			return nil, chargeOutput{}, err
		}
		out, err := uc.SetNamedCharge(ctx, n)
		if err != nil {
			return nil, chargeOutput{}, explainSet(err)
		}
		return nil, chargeOutput{Charge: toCharge(out)}, nil
	})
}

type stopChargeInput struct {
	Name string `json:"name"`
}

func addStopChargeTool(s *sdk.Server, uc usecase.StopNamedCharge) {
	sdk.AddTool(s, &sdk.Tool{
		Name: "stop_recurring_charge",
		Description: "End a recurring charge that the owner has cancelled: it is charged no more after today. What is due by now stays due: skip it when it was not charged. What is recorded stays. " +
			"To take it up again, set it again.",
		Annotations: setAnnotations("Stop a recurring charge"),
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in stopChargeInput) (*sdk.CallToolResult, chargeOutput, error) {
		out, err := uc.StopNamedCharge(ctx, in.Name)
		if err != nil {
			return nil, chargeOutput{}, explainSet(err)
		}
		return nil, chargeOutput{Charge: toCharge(out)}, nil
	})
}

type chargesOutput struct {
	Due      []dueCharge    `json:"due" jsonschema:"What has been charged by today, as far as is known, and is not recorded, oldest first."`
	Charges  []charge       `json:"charges"`
	PerMonth []moneyPerUnit `json:"per_month" jsonschema:"What the charges that go on come to in a month, without those whose amount differs every time."`
}

type moneyPerUnit struct {
	Currency string `json:"currency"`
	Amount   string `json:"amount"`
}

type dueCharge struct {
	Name     string        `json:"name"`
	DueOn    string        `json:"due_on"`
	Amount   string        `json:"amount,omitempty" jsonschema:"Left out when it differs every time: ask the owner."`
	Currency string        `json:"currency"`
	Maybe    []transaction `json:"maybe_recorded_as,omitempty" jsonschema:"Expenses that may be this charge. Show them to the owner: if one is, settle the charge with its id."`
}

func addGetChargesTool(s *sdk.Server, uc usecase.GetNamedCharges) {
	sdk.AddTool(s, &sdk.Tool{
		Name: "get_recurring_charges",
		Description: "Get the expenses that come back every so many months, and which of them are due: charged by today and not recorded. " +
			"One that is recorded already, by an import too, is found by its name or its account, category and amount, and by its day, and is not due. " +
			"When something is due, ask the owner whether to record it, and use settle_recurring_charges.",
		Annotations: &sdk.ToolAnnotations{Title: "Recurring charges", ReadOnlyHint: true, OpenWorldHint: new(false)},
	}, func(ctx context.Context, _ *sdk.CallToolRequest, _ noInput) (*sdk.CallToolResult, chargesOutput, error) {
		c, err := uc.GetNamedCharges(ctx)
		if err != nil {
			return nil, chargesOutput{}, explainRead(err)
		}
		out := chargesOutput{Due: make([]dueCharge, len(c.Due)), Charges: make([]charge, len(c.Charges)), PerMonth: make([]moneyPerUnit, len(c.PerMonth))}
		for i, d := range c.Due {
			out.Due[i] = dueCharge{
				Name: d.Name, DueOn: d.DueOn.Format(time.DateOnly), Amount: optionalString(d.Amount), Currency: d.Currency, Maybe: toTransactions(d.Maybe),
			}
		}
		for i, ch := range c.Charges {
			out.Charges[i] = toCharge(ch)
		}
		for i, a := range c.PerMonth {
			out.PerMonth[i] = moneyPerUnit{Currency: a.Currency, Amount: a.Amount.String()}
		}
		return nil, out, nil
	})
}

type settleInput struct {
	Charges []settleItem `json:"charges"`
}

type settleItem struct {
	Name          string `json:"name"`
	DueOn         string `json:"due_on" jsonschema:"The day it is due, as get_recurring_charges gives it."`
	Action        string `json:"action" jsonschema:"record: make a draft of it. link: it is the transaction of transaction_id. skip: it was not charged that day, or is not to be recorded."`
	Amount        string `json:"amount,omitempty" jsonschema:"Only to record: what was charged, when it is not the usual amount or differs every time."`
	AmountTWD     string `json:"amount_twd,omitempty" jsonschema:"Only to record, for another currency than TWD, and only when the owner says the amount in TWD. Otherwise leave it out: the server uses the exchange rate of the day."`
	ChargedOn     string `json:"charged_on,omitempty" jsonschema:"Only to record: the day it was charged, when that is not due_on."`
	NotRecorded   bool   `json:"not_recorded_yet,omitempty" jsonschema:"Only to record, and only when the owner has seen what is in maybe_recorded_as and says that none is this charge."`
	TransactionID string `json:"transaction_id,omitempty" jsonschema:"Only to link."`
}

type settleOutput struct {
	Charges []settledItem `json:"charges" jsonschema:"In the order given. One that failed does not keep the others from being done."`
}

type settledItem struct {
	Name      string       `json:"name"`
	DueOn     string       `json:"due_on"`
	Draft     *transaction `json:"transaction,omitempty" jsonschema:"What it is recorded as."`
	Before    *transaction `json:"was_recorded_as,omitempty" jsonschema:"What the charge was recorded as until now. It is no longer the charge and still there: ask the owner whether to take it back too, with discard_draft or void_transaction."`
	Duplicate bool         `json:"duplicate,omitempty" jsonschema:"True when it was recorded before this call."`
	Rates     []string     `json:"exchange_rates,omitempty"`
	Problem   string       `json:"problem,omitempty" jsonschema:"Why nothing was done about it."`
	// As a record tool answers: see recordOutput.
	Also    []alsoRecorded `json:"also_recorded,omitempty" jsonschema:"Drafts that the rule of the account recorded with the charge: its reward. Show them to the owner, and do not record them again."`
	NotAlso string         `json:"not_also_recorded,omitempty" jsonschema:"Why something that the rule of the account gives was not recorded with the charge."`
}

func addSettleChargesTool(s *sdk.Server, caller mcpserver.Caller, record usecase.RecordCharge, settle usecase.SettleNamedCharge) {
	sdk.AddTool(s, &sdk.Tool{
		Name: "settle_recurring_charges",
		Description: "Say what became of recurring charges that are due: record them, link them to the expense that they are already, or skip them. Ask the owner first. " +
			"What is recorded is a draft, which counts for nothing until the owner confirms it: afterwards show the drafts and ask whether they are right. Calling again with the same charges makes no second draft. " +
			"When its draft is discarded, or it is voided, the charge is due again: skip it when it is not wanted.",
		Annotations: &sdk.ToolAnnotations{Title: "Settle recurring charges", IdempotentHint: true, DestructiveHint: new(false), OpenWorldHint: new(false)},
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in settleInput) (*sdk.CallToolResult, settleOutput, error) {
		out := settleOutput{Charges: make([]settledItem, len(in.Charges))}
		for i, item := range in.Charges {
			done, err := settleOne(ctx, caller, record, settle, item)
			if err != nil {
				done.Problem = err.Error()
			}
			done.Name, done.DueOn = item.Name, item.DueOn
			out.Charges[i] = done
		}
		return nil, out, nil
	})
}

func settleOne(ctx context.Context, caller mcpserver.Caller, record usecase.RecordCharge, settle usecase.SettleNamedCharge, in settleItem) (settledItem, error) {
	r := &reader{}
	due, err := parseDate("due_on", in.DueOn)
	r.check(err)
	amount := r.optionalAmount("amount", in.Amount)
	base := r.optionalAmount("amount_twd", in.AmountTWD)
	charged, err := parseOptionalDate("charged_on", in.ChargedOn)
	r.check(err)
	link := in.Action == "link"
	if (strings.TrimSpace(in.TransactionID) != "") != link {
		r.check(errors.New("transaction_id is for link, which needs it"))
	}
	if err := errors.Join(r.problems...); err != nil {
		return settledItem{}, err
	}
	switch in.Action {
	case "record":
		n := usecase.RecordChargeInput{Source: caller.Source, Actor: caller.Actor, Name: in.Name, DueOn: due, Amount: amount, BaseAmount: base, NotRecorded: in.NotRecorded}
		if charged != nil {
			n.ChargedOn = *charged
		}
		out, err := record.RecordCharge(ctx, n)
		if err != nil {
			return settledItem{}, explainSet(err)
		}
		item := settledItem{Draft: new(toTransaction(out.Transaction)), Duplicate: out.Duplicate, Rates: rateTexts(out.Rates)}
		item.Also, item.NotAlso = alsoOf(out)
		return item, nil
	case "link":
		id, err := parseID("transaction_id", in.TransactionID)
		if err != nil {
			return settledItem{}, err
		}
		return settledWith(settle.SettleNamedCharge(ctx, in.Name, due, &id))
	case "skip":
		return settledWith(settle.SettleNamedCharge(ctx, in.Name, due, nil))
	default:
		return settledItem{}, fmt.Errorf("action %q: want record, link or skip", in.Action)
	}
}

func settledWith(before *usecase.NamedTransaction, err error) (settledItem, error) {
	if err != nil {
		return settledItem{}, explainSet(err)
	}
	if before == nil {
		return settledItem{}, nil
	}
	return settledItem{Before: new(toTransaction(*before))}, nil
}
