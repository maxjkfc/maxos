package mcp

import (
	"context"
	"fmt"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/pkg/mcpserver"
)

// afterwards is what the model does with every draft.
const afterwards = " It is recorded as a draft, which counts for nothing until the owner confirms it. " +
	"Afterwards show the owner what was recorded, from the draft in the result, and ask whether it is right: the date, what moves in each account in all, " +
	"the categories, what each party owes or is owed, the project and area, and the exchange rates when there are any. " +
	"Do not guess an account or an amount: ask. To change a draft, discard it and record it again with a new idempotency_key."

// detailsInput is what every record tool takes.
type detailsInput struct {
	OriginalText   string   `json:"original_text" jsonschema:"The owner's words about this transaction, verbatim, or the text you read off the picture. Kept as the evidence of the record. 1 to 4000 characters."`
	IdempotencyKey string   `json:"idempotency_key" jsonschema:"A fresh random string (8 to 128 characters, for example a UUID) for each distinct transaction. Reuse it, with the same original_text, only to retry a call that failed."`
	Date           string   `json:"date" jsonschema:"The day it happened, YYYY-MM-DD. Work it out from today of bookkeeping_context."`
	Description    string   `json:"description,omitempty" jsonschema:"What it was, in a few words, in the owner's language."`
	Merchant       string   `json:"merchant,omitempty" jsonschema:"The shop or the payer, when known."`
	Area           string   `json:"area,omitempty" jsonschema:"The area it belongs to. Choose the one that fits; leave it out when a project decides it."`
	Project        string   `json:"project,omitempty" jsonschema:"Only when the owner names a project. One that is active on the day is applied by itself, except by reconcile_account."`
	NoProject      bool     `json:"no_project,omitempty" jsonschema:"True for a fixed charge, such as rent or a subscription, that has nothing to do with the project active on the day. Every other transaction of the day goes to that project, a transfer too; only the difference of reconcile_account does not."`
	Tags           []string `json:"tags,omitempty" jsonschema:"Only tags the owner asks for."`
}

type feeInput struct {
	Account   string `json:"account" jsonschema:"The account the fee is paid from."`
	Currency  string `json:"currency" jsonschema:"The code of what the fee is paid in: a currency, or another instrument such as TRX."`
	Amount    string `json:"amount" jsonschema:"As a plain number. It is taken out of the account besides the amount of the transaction, so it must not be in that amount as well."`
	AmountTWD string `json:"amount_twd,omitempty" jsonschema:"Only when the fee is not in TWD, and only when the owner or the receipt says the amount in TWD. Otherwise leave it out: the server uses the exchange rate of the day."`
	Category  string `json:"category" jsonschema:"An expense category, the one for fees."`
	Memo      string `json:"memo,omitempty"`
}

type recordOutput struct {
	Draft     transaction    `json:"draft"`
	Duplicate bool           `json:"duplicate" jsonschema:"True if this idempotency_key was already used: nothing was written, and draft is what was recorded then."`
	Rates     []string       `json:"exchange_rates,omitempty" jsonschema:"The exchange rates that amounts in TWD were worked out with. Show them to the owner."`
	Also      []alsoRecorded `json:"also_recorded,omitempty" jsonschema:"Drafts that the rule of the account recorded with an expense: its reward, and the fee of a purchase abroad. Show them to the owner, and do not record them again. They are confirmed and discarded with the expense."`
	NotAlso   string         `json:"not_also_recorded,omitempty" jsonschema:"Why something that the rule of the account gives was not recorded with the expense. Tell the owner; calling again with the same idempotency_key tries once more."`
}

type alsoRecorded struct {
	What  string      `json:"what" jsonschema:"reward or fee."`
	Draft transaction `json:"draft"`
}

// addRecordTool adds a tool that records a draft. note reads the input with the reader
// and calls the use case.
func addRecordTool[In any](s *sdk.Server, name, title, description string, note func(ctx context.Context, r *reader, in In) (usecase.NoteOutput, error)) {
	sdk.AddTool(s, &sdk.Tool{
		Name:        name,
		Description: description + afterwards,
		Annotations: &sdk.ToolAnnotations{
			Title: title, IdempotentHint: true, DestructiveHint: new(false), OpenWorldHint: new(false),
		},
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in In) (*sdk.CallToolResult, recordOutput, error) {
		out, err := note(ctx, &reader{}, in)
		if err != nil {
			return nil, recordOutput{}, explainRecord(err)
		}
		res := recordOutput{Draft: toTransaction(out.Transaction), Duplicate: out.Duplicate, Rates: rateTexts(out.Rates)}
		res.Also, res.NotAlso = alsoOf(out)
		return nil, res, nil
	})
}

// alsoOf is what the rule of the account recorded with an expense, and why it did not
// record what it gives.
func alsoOf(out usecase.NoteOutput) ([]alsoRecorded, string) {
	var also []alsoRecorded
	for _, with := range out.FollowOns {
		also = append(also, alsoRecorded{What: with.What, Draft: toTransaction(with.Transaction)})
	}
	if out.FollowErr != nil {
		return also, out.FollowErr.Error()
	}
	return also, ""
}

// reader reads the dates and numbers of a request, and keeps what cannot be read.
type reader struct{ problems []error }

func (r *reader) check(err error) {
	if err != nil {
		r.problems = append(r.problems, err)
	}
}

func (r *reader) amount(field, s string) decimal.Decimal {
	d, err := parseAmount(field, s)
	r.check(err)
	return d
}

func (r *reader) optionalAmount(field, s string) *decimal.Decimal {
	d, err := parseOptionalAmount(field, s)
	r.check(err)
	return d
}

func (r *reader) fees(fees []feeInput) []usecase.NoteFee {
	out := make([]usecase.NoteFee, len(fees))
	for i, f := range fees {
		field := fmt.Sprintf("fees[%d].", i)
		out[i] = usecase.NoteFee{
			Account: f.Account, Instrument: f.Currency, Category: f.Category, Memo: f.Memo,
			Amount: r.amount(field+"amount", f.Amount), BaseAmount: r.optionalAmount(field+"amount_twd", f.AmountTWD),
		}
	}
	return out
}

// details reads what every record tool takes. It is called last: what the reader could
// not read goes along, so that the owner's words are kept all the same.
func (r *reader) details(caller mcpserver.Caller, in detailsInput) usecase.NoteDetails {
	day, err := parseDate("date", in.Date)
	r.check(err)
	out := usecase.NoteDetails{
		Source: caller.Source, Actor: caller.Actor,
		IdempotencyKey: in.IdempotencyKey, Words: in.OriginalText, OccurredOn: day,
		Description: in.Description, Merchant: in.Merchant,
		Project: in.Project, NoProject: in.NoProject, Area: in.Area, Tags: in.Tags,
	}
	if len(r.problems) > 0 {
		out.Unreadable = &unreadableError{problems: r.problems}
	}
	return out
}

type expenseInput struct {
	detailsInput
	Account  string         `json:"account,omitempty" jsonschema:"The account that paid. Give either this or paid_by. Ask the owner when you do not know which one."`
	PaidBy   string         `json:"paid_by,omitempty" jsonschema:"The party that paid for the owner, who then owes them. Lines are only the owner's part."`
	Currency string         `json:"currency" jsonschema:"The code of the currency the account was charged in, for example TWD, USD or JPY."`
	Lines    []expenseLine  `json:"lines" jsonschema:"What the owner's own part was spent on, one line for each category. Usually one."`
	Shares   []expenseShare `json:"shares,omitempty" jsonschema:"The parts paid for others, who then owe the owner. They are not in lines: the account is charged lines and shares together."`
	Foreign  bool           `json:"foreign,omitempty" jsonschema:"True when it was bought abroad, or from a shop abroad, with a card that may charge a fee for that. The rule of the account then records the fee with it, when it has one: do not record that fee yourself."`
}

type expenseLine struct {
	Category  string `json:"category" jsonschema:"An expense category, written as bookkeeping_context gives it."`
	Amount    string `json:"amount" jsonschema:"What was paid, after any discount, as a plain number such as 120 or 12.50."`
	AmountTWD string `json:"amount_twd,omitempty" jsonschema:"Only for another currency than TWD, and only when the owner or the receipt says the amount in TWD. Otherwise leave it out: the server uses the exchange rate of the day."`
	Discount  string `json:"discount,omitempty" jsonschema:"What the shop took off, for the record only."`
	Memo      string `json:"memo,omitempty"`
}

type expenseShare struct {
	Party  string `json:"party"`
	Amount string `json:"amount" jsonschema:"In the same currency as the expense."`
	Memo   string `json:"memo,omitempty"`
}

func addRecordExpenseTool(s *sdk.Server, caller mcpserver.Caller, uc usecase.NoteExpense) {
	addRecordTool(s, "record_expense", "Record expense draft",
		"Record one expense of the owner: something bought or paid for. Money paid only for others is not one: use record_dealing. Paying off a credit card is not one either: use record_transfer. "+
			"An account may have a rule that records the reward of the expense, and the fee when foreign is true, as drafts of their own: they come back in also_recorded, so do not call record_reward for them.",
		func(ctx context.Context, r *reader, in expenseInput) (usecase.NoteOutput, error) {
			n := usecase.NoteExpenseInput{Account: in.Account, PaidBy: in.PaidBy, Currency: in.Currency, Foreign: in.Foreign}
			for i, l := range in.Lines {
				field := fmt.Sprintf("lines[%d].", i)
				n.Lines = append(n.Lines, usecase.NoteLine{
					Category: l.Category, Memo: l.Memo,
					Amount:     r.amount(field+"amount", l.Amount),
					BaseAmount: r.optionalAmount(field+"amount_twd", l.AmountTWD),
					Discount:   r.optionalAmount(field+"discount", l.Discount),
				})
			}
			for i, sh := range in.Shares {
				n.Shares = append(n.Shares, usecase.NoteShare{
					Party: sh.Party, Memo: sh.Memo, Amount: r.amount(fmt.Sprintf("shares[%d].amount", i), sh.Amount),
				})
			}
			n.NoteDetails = r.details(caller, in.detailsInput)
			return uc.NoteExpense(ctx, n)
		})
}

type incomeInput struct {
	detailsInput
	Account  string       `json:"account" jsonschema:"The account the money came into."`
	Currency string       `json:"currency" jsonschema:"The code of the currency that was received."`
	Lines    []incomeLine `json:"lines" jsonschema:"What the income was, one line for each category. Usually one."`
	Fees     []feeInput   `json:"fees,omitempty" jsonschema:"Fees that were charged, besides the amounts of the lines."`
	Dividend string       `json:"dividend_of,omitempty" jsonschema:"The code of the stock, fund or crypto when the income is a cash dividend or a distribution of it, such as 0050: one of other_instruments of bookkeeping_context. get_investments then says what each has paid."`
}

type incomeLine struct {
	Category  string `json:"category" jsonschema:"An income category of bookkeeping_context."`
	Amount    string `json:"amount" jsonschema:"What was received, before any fee, as a plain number."`
	AmountTWD string `json:"amount_twd,omitempty" jsonschema:"Only for another currency than TWD, and only when the owner says the amount in TWD. Otherwise leave it out: the server uses the exchange rate of the day."`
	Memo      string `json:"memo,omitempty"`
}

func addRecordIncomeTool(s *sdk.Server, caller mcpserver.Caller, uc usecase.NoteIncome) {
	addRecordTool(s, "record_income", "Record income draft",
		"Record one income of the owner, such as the salary. A cash dividend is one too, with dividend_of; shares that are given instead are record_share_change. A refund of a purchase from the shop, to a card too, is recorded as an income of the category for refunds, with the category of the purchase in memo. "+
			"Money that a party pays back is not an income: use record_dealing. Cashback and card rewards are not either: use record_reward.",
		func(ctx context.Context, r *reader, in incomeInput) (usecase.NoteOutput, error) {
			n := usecase.NoteIncomeInput{Account: in.Account, Currency: in.Currency, Fees: r.fees(in.Fees), DividendOf: in.Dividend}
			for i, l := range in.Lines {
				field := fmt.Sprintf("lines[%d].", i)
				n.Lines = append(n.Lines, usecase.NoteLine{
					Category: l.Category, Memo: l.Memo,
					Amount:     r.amount(field+"amount", l.Amount),
					BaseAmount: r.optionalAmount(field+"amount_twd", l.AmountTWD),
				})
			}
			n.NoteDetails = r.details(caller, in.detailsInput)
			return uc.NoteIncome(ctx, n)
		})
}

type transferInput struct {
	detailsInput
	FromAccount string     `json:"from_account"`
	ToAccount   string     `json:"to_account"`
	Currency    string     `json:"currency" jsonschema:"The code of what moves: a currency, or another instrument such as BTC."`
	Amount      string     `json:"amount" jsonschema:"What arrives in to_account, as a plain number. The fee is not in it: when 100 were sent and a fee of 1 was taken out of them, it is 99, with a fee of 1 from from_account."`
	Fees        []feeInput `json:"fees,omitempty" jsonschema:"Fees that were charged, besides the amount."`
}

func addRecordTransferTool(s *sdk.Server, caller mcpserver.Caller, uc usecase.NoteTransfer) {
	addRecordTool(s, "record_transfer", "Record transfer draft",
		"Record money moved between two accounts of the owner in one currency, such as a withdrawal, a top-up or paying off a credit card. When the currency changes, use record_exchange.",
		func(ctx context.Context, r *reader, in transferInput) (usecase.NoteOutput, error) {
			n := usecase.NoteTransferInput{
				FromAccount: in.FromAccount, ToAccount: in.ToAccount, Instrument: in.Currency,
				Amount: r.amount("amount", in.Amount), Fees: r.fees(in.Fees),
			}
			n.NoteDetails = r.details(caller, in.detailsInput)
			return uc.NoteTransfer(ctx, n)
		})
}

type exchangeInput struct {
	detailsInput
	FromAccount  string     `json:"from_account" jsonschema:"The account the currency given up left."`
	FromCurrency string     `json:"from_currency"`
	FromAmount   string     `json:"from_amount" jsonschema:"What was really given up, as a plain number. A fee is not in it."`
	ToAccount    string     `json:"to_account" jsonschema:"The account the currency received came into. It may be the same account."`
	ToCurrency   string     `json:"to_currency"`
	ToAmount     string     `json:"to_amount" jsonschema:"What was received before any fee. When a fee was taken out of it and the owner knows only what arrived, add the fee back, or leave the fee out. Ask the owner for it: do not work it out from a rate."`
	Fees         []feeInput `json:"fees,omitempty" jsonschema:"Fees that were charged, besides the amounts."`
}

func addRecordExchangeTool(s *sdk.Server, caller mcpserver.Caller, uc usecase.NoteExchange) {
	addRecordTool(s, "record_exchange", "Record exchange draft",
		"Record one currency changed into another, such as TWD into JPY or USDT. Buying or selling what is not a currency, such as BTC or a stock, is record_trade.",
		func(ctx context.Context, r *reader, in exchangeInput) (usecase.NoteOutput, error) {
			n := usecase.NoteExchangeInput{
				FromAccount: in.FromAccount, FromCurrency: in.FromCurrency, FromAmount: r.amount("from_amount", in.FromAmount),
				ToAccount: in.ToAccount, ToCurrency: in.ToCurrency, ToAmount: r.amount("to_amount", in.ToAmount),
				Fees: r.fees(in.Fees),
			}
			n.NoteDetails = r.details(caller, in.detailsInput)
			return uc.NoteExchange(ctx, n)
		})
}

type dealingInput struct {
	detailsInput
	Direction string     `json:"direction" jsonschema:"paid_out when money left the owner's account: lent, paid for the party, or paid back to them. received when it came in from the party: paid back, or borrowed from them."`
	Account   string     `json:"account" jsonschema:"The owner's account that the money left or came into."`
	Party     string     `json:"party"`
	Currency  string     `json:"currency"`
	Amount    string     `json:"amount" jsonschema:"As a plain number, greater than zero in either direction. The fee is not in it: paid_out, it is what the party gets; received, it is what the party paid, before any fee was taken out."`
	Fees      []feeInput `json:"fees,omitempty" jsonschema:"Fees that were charged, besides the amount."`
}

func addRecordDealingTool(s *sdk.Server, caller mcpserver.Caller, uc usecase.NoteDealing) {
	addRecordTool(s, "record_dealing", "Record dealing draft",
		"Record money that moves between the owner and a party they settle with: a loan, paying something entirely for someone, or being paid back. It changes what the party owes, and is neither an expense nor an income. "+
			"When the owner paid for themselves and others together, use record_expense with shares. When a party paid for something of the owner's, no money came into an account: use record_expense with paid_by.",
		func(ctx context.Context, r *reader, in dealingInput) (usecase.NoteOutput, error) {
			n := usecase.NoteDealingInput{
				Direction: in.Direction, Account: in.Account, Party: in.Party, Currency: in.Currency,
				Amount: r.amount("amount", in.Amount), Fees: r.fees(in.Fees),
			}
			n.NoteDetails = r.details(caller, in.detailsInput)
			return uc.NoteDealing(ctx, n)
		})
}

type rewardInput struct {
	detailsInput
	Account   string     `json:"account" jsonschema:"The account the reward was paid into."`
	Currency  string     `json:"currency" jsonschema:"The code of what the reward was paid in: a currency, or another instrument."`
	Amount    string     `json:"amount" jsonschema:"As a plain number, before any fee."`
	AmountTWD string     `json:"amount_twd,omitempty" jsonschema:"Only when it was not paid in TWD, and only when the owner says the amount in TWD. Otherwise leave it out: the server uses the exchange rate of the day."`
	Fees      []feeInput `json:"fees,omitempty" jsonschema:"Fees that were charged, besides the amount."`
}

func addRecordRewardTool(s *sdk.Server, caller mcpserver.Caller, uc usecase.NoteReward) {
	addRecordTool(s, "record_reward", "Record reward draft",
		"Record money or credit that a card or another means of payment gave back afterwards, such as cashback. A discount at the checkout is not one: it belongs to the expense. A refund from the shop is not one either: use record_income. "+
			"Points are recorded only when they pay for something: the expense at the full price, and a reward of what the points paid into the same account, each with an idempotency_key of its own.",
		func(ctx context.Context, r *reader, in rewardInput) (usecase.NoteOutput, error) {
			n := usecase.NoteRewardInput{
				Account: in.Account, Instrument: in.Currency,
				Amount: r.amount("amount", in.Amount), BaseAmount: r.optionalAmount("amount_twd", in.AmountTWD), Fees: r.fees(in.Fees),
			}
			n.NoteDetails = r.details(caller, in.detailsInput)
			return uc.NoteReward(ctx, n)
		})
}
