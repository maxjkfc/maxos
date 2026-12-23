package mcp

import (
	"context"
	"errors"
	"fmt"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

type compareInput struct {
	Account string          `json:"account" jsonschema:"The card, bank account or wallet the statement is of."`
	From    string          `json:"from,omitempty" jsonschema:"The first day of the statement, YYYY-MM-DD. Leave it out only for the statement of a credit card, when to is its closing date."`
	To      string          `json:"to" jsonschema:"The last day of the statement, YYYY-MM-DD: the closing date of a credit card statement, or the last day that a list of transactions covers."`
	Lines   []statementLine `json:"lines" jsonschema:"Every line of the statement, in its order, up to 500: purchases, fees, refunds, rewards and payments. Not the totals, nor the balance carried over."`
}

type statementLine struct {
	Date        string `json:"date" jsonschema:"The day of the purchase, YYYY-MM-DD. Work out the year from the days of the statement."`
	PostedOn    string `json:"posted_on,omitempty" jsonschema:"The day the bank posted it, when the statement prints a second date."`
	Amount      string `json:"amount" jsonschema:"Negative for what was charged or taken out, positive for a payment, a refund or a reward. A credit card statement prints them the other way round. The amount that was billed, not the one in the foreign currency beside it."`
	Currency    string `json:"currency"`
	Description string `json:"description,omitempty" jsonschema:"What the statement calls it."`
}

type compareOutput struct {
	Account  string             `json:"account"`
	From     string             `json:"from"`
	To       string             `json:"to"`
	Totals   []statementTotal   `json:"totals_read" jsonschema:"The sums of the lines given. If the statement prints other ones, lines were read wrong or left out: read it again before anything else."`
	Matched  int                `json:"matched" jsonschema:"How many lines are recorded."`
	Drafts   int                `json:"matched_drafts" jsonschema:"How many of the matched are drafts that wait to be confirmed."`
	Doubtful []doubtfulMatch    `json:"to_check" jsonschema:"Matched lines whose transaction is on another day or on another statement."`
	Missing  []missingLine      `json:"not_recorded" jsonschema:"Lines that no transaction has."`
	Extra    []extraTransaction `json:"not_on_statement" jsonschema:"Transactions of these days that no line has."`
}

type statementTotal struct {
	Currency string `json:"currency"`
	Charges  string `json:"charges"`
	Credits  string `json:"credits"`
}

type doubtfulMatch struct {
	Line           statementLine `json:"line"`
	Transaction    transaction   `json:"transaction"`
	DaysApart      int           `json:"days_apart"`
	OtherStatement bool          `json:"on_other_statement" jsonschema:"True when the ledger has it on another statement of the card."`
	PostedOn       string        `json:"posting_date_to_set,omitempty" jsonschema:"The posting date for set_posting_dates that puts it on this statement."`
}

type missingLine struct {
	Line  statementLine   `json:"line"`
	Maybe []maybeRecorded `json:"maybe_recorded_as,omitempty" jsonschema:"Transactions that no line has and that may be this one: with another amount, in another currency, or on another statement. If one is, do not record the line again."`
	Equal []equalLine     `json:"equal_lines,omitempty" jsonschema:"Lines of the same amount about the same day that are recorded, and as what. One of them may be the missing one instead of this: tell which by the descriptions, or ask the owner."`
}

type maybeRecorded struct {
	Transaction transaction `json:"transaction"`
	PostedOn    string      `json:"posting_date_to_set,omitempty" jsonschema:"The posting date for set_posting_dates that puts it on this statement, once the owner says that it is this line."`
}

type equalLine struct {
	Line        statementLine `json:"line"`
	Transaction transaction   `json:"transaction"`
}

type extraTransaction struct {
	Transaction transaction `json:"transaction"`
	Amount      string      `json:"amount"`
	Currency    string      `json:"currency"`
	SameAs      string      `json:"maybe_duplicate_of,omitempty" jsonschema:"The id of a transaction that is on the statement, with the same amount about the same day."`
	MayBeNext   bool        `json:"maybe_on_next_statement" jsonschema:"True for one of the last days, which the bank may post on the next statement."`
}

func addCompareStatementTool(s *sdk.Server, compare usecase.CompareStatement) {
	sdk.AddTool(s, &sdk.Tool{
		Name: "compare_statement",
		Description: "Compare a statement of a credit card, a bank account or a wallet that the owner shows, as a PDF, a picture or text, with what is recorded, line by line. It changes nothing. " +
			"Copy every line; do not compare them yourself and do not leave out those you think are recorded. When a line cannot be read, ask the owner. " +
			"First check totals_read against the totals that the statement prints. Then show the owner all of not_recorded, to_check and not_on_statement. " +
			"Not everything in not_recorded is missing: look at its maybe_recorded_as first, and for a purchase abroad also for one in the foreign currency in not_on_statement. " +
			"Record what the owner agrees is missing with the record tools, on the day of the purchase, and compare again with the same lines. If one that was recorded is still in not_recorded, do not record it again. " +
			"A payment of the card is a transfer from the bank account that paid it, not an income.",
		Annotations: &sdk.ToolAnnotations{Title: "Compare statement", ReadOnlyHint: true, OpenWorldHint: new(false)},
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in compareInput) (*sdk.CallToolResult, compareOutput, error) {
		r := &reader{}
		request := usecase.CompareStatementInput{Account: in.Account, Lines: make([]usecase.StatementLine, len(in.Lines))}
		var err error
		request.From, err = parseOptionalDate("from", in.From)
		r.check(err)
		request.To, err = parseDate("to", in.To)
		r.check(err)
		for i, l := range in.Lines {
			field := fmt.Sprintf("lines[%d].", i)
			line := usecase.StatementLine{Amount: r.amount(field+"amount", l.Amount), Currency: l.Currency}
			line.OccurredOn, err = parseDate(field+"date", l.Date)
			r.check(err)
			line.PostedOn, err = parseOptionalDate(field+"posted_on", l.PostedOn)
			r.check(err)
			request.Lines[i] = line
		}
		if err := errors.Join(r.problems...); err != nil {
			return nil, compareOutput{}, err
		}
		c, err := compare.CompareStatement(ctx, request)
		if err != nil {
			return nil, compareOutput{}, explainRead(err)
		}
		return nil, toCompareOutput(c, in.Lines), nil
	})
}

func toCompareOutput(c usecase.StatementComparison, lines []statementLine) compareOutput {
	out := compareOutput{
		Account: c.Account, From: c.From.Format(time.DateOnly), To: c.To.Format(time.DateOnly),
		Matched: c.Matched, Drafts: c.Drafts,
		Totals:   make([]statementTotal, len(c.Totals)),
		Doubtful: make([]doubtfulMatch, len(c.Doubtful)),
		Missing:  make([]missingLine, len(c.Missing)),
		Extra:    make([]extraTransaction, len(c.Extra)),
	}
	for i, t := range c.Totals {
		out.Totals[i] = statementTotal{Currency: t.Currency, Charges: t.Charges.String(), Credits: t.Credits.String()}
	}
	for i, d := range c.Doubtful {
		out.Doubtful[i] = doubtfulMatch{
			Line: lines[d.Line], Transaction: toTransaction(d.Transaction), DaysApart: d.DaysApart, OtherStatement: d.OtherStatement,
			PostedOn: optionalDay(d.PostedOn),
		}
	}
	for i, m := range c.Missing {
		out.Missing[i] = missingLine{Line: lines[m.Line]}
		for _, c := range m.Maybe {
			out.Missing[i].Maybe = append(out.Missing[i].Maybe, maybeRecorded{Transaction: toTransaction(c.Transaction), PostedOn: optionalDay(c.PostedOn)})
		}
		for _, e := range m.Equal {
			out.Missing[i].Equal = append(out.Missing[i].Equal, equalLine{Line: lines[e.Line], Transaction: toTransaction(e.Transaction)})
		}
	}
	for i, e := range c.Extra {
		out.Extra[i] = extraTransaction{
			Transaction: toTransaction(e.Transaction), Amount: e.Amount.String(), Currency: e.Currency, MayBeNext: e.MayBeNext,
		}
		if e.SameAs != nil {
			out.Extra[i].SameAs = e.SameAs.String()
		}
	}
	return out
}

func optionalDay(day *time.Time) string {
	if day == nil {
		return ""
	}
	return day.Format(time.DateOnly)
}

type postingDatesInput struct {
	Transactions []postingDate `json:"transactions"`
}

type postingDate struct {
	ID       string `json:"id" jsonschema:"The id of the transaction."`
	PostedOn string `json:"posted_on" jsonschema:"The day the bank posted it, YYYY-MM-DD, or empty to take the posting date away."`
}

type postingDatesOutput struct {
	Set int `json:"set"`
}

func addPostingDatesTool(s *sdk.Server, set usecase.SetPostingDates) {
	sdk.AddTool(s, &sdk.Tool{
		Name: "set_posting_dates",
		Description: "Set the day the bank posted credit card transactions, those of an import too, so that each is on the statement the bank put it on. " +
			"Use the posting_date_to_set that compare_statement gives, once the owner agrees, or the day the line was posted when the owner says that a transaction of maybe_recorded_as with another posting date is that line; then compare again. It takes effect at once and can be set again. " +
			"It changes only which statement they are on: no balance, budget, amount or day of purchase.",
		Annotations: &sdk.ToolAnnotations{
			Title: "Set posting dates", IdempotentHint: true, DestructiveHint: new(true), OpenWorldHint: new(false),
		},
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in postingDatesInput) (*sdk.CallToolResult, postingDatesOutput, error) {
		r := &reader{}
		request := make([]usecase.SetPostingDateInput, len(in.Transactions))
		for i, t := range in.Transactions {
			field := fmt.Sprintf("transactions[%d].", i)
			var err error
			request[i].TransactionID, err = parseID(field+"id", t.ID)
			r.check(err)
			request[i].PostedOn, err = parseOptionalDate(field+"posted_on", t.PostedOn)
			r.check(err)
		}
		if err := errors.Join(r.problems...); err != nil {
			return nil, postingDatesOutput{}, err
		}
		n, err := set.SetPostingDates(ctx, request)
		if err != nil {
			return nil, postingDatesOutput{}, explain(err, fmt.Sprintf("The first %d of them were set, and no other", n))
		}
		return nil, postingDatesOutput{Set: n}, nil
	})
}
