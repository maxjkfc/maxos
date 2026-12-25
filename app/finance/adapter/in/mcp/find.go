package mcp

import (
	"context"
	"errors"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

type findInput struct {
	From    string `json:"from,omitempty" jsonschema:"The first day, YYYY-MM-DD."`
	To      string `json:"to,omitempty" jsonschema:"The last day, YYYY-MM-DD, which is included."`
	Kind    string `json:"kind,omitempty" jsonschema:"expense, income, transfer, exchange, dealing, reward, trade, share_change, instalment, reconciliation or opening."`
	Status  string `json:"status,omitempty" jsonschema:"draft, confirmed or void. All of them when left out."`
	Account string `json:"account,omitempty"`
	Party   string `json:"party,omitempty"`
	Project string `json:"project,omitempty"`
	Area    string `json:"area,omitempty"`
	Limit   int    `json:"limit,omitempty" jsonschema:"How many to return, up to 200. Defaults to 50."`
	Offset  int    `json:"offset,omitempty" jsonschema:"How many to skip, to read the next page."`
}

type findOutput struct {
	Transactions []transaction `json:"transactions" jsonschema:"Newest first."`
	HasMore      bool          `json:"has_more" jsonschema:"True when more follow: call again with offset advanced by the number of transactions returned. Do not add amounts up before you have them all."`
}

func addFindTransactionsTool(s *sdk.Server, find usecase.FindTransactions) {
	sdk.AddTool(s, &sdk.Tool{
		Name: "find_transactions",
		Description: "List the owner's transactions, those of an import too, by day, kind, status, account, party, project or area. " +
			"Use it to answer what was recorded, to look for a transaction to void, or to check for one before recording it twice. " +
			"There is no search by text: narrow the days and read the results. Only confirmed transactions count in balances and budgets.",
		Annotations: &sdk.ToolAnnotations{Title: "Find transactions", ReadOnlyHint: true, OpenWorldHint: new(false)},
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in findInput) (*sdk.CallToolResult, findOutput, error) {
		from, errFrom := parseOptionalDate("from", in.From)
		to, errTo := parseOptionalDate("to", in.To)
		if err := errors.Join(errFrom, errTo); err != nil {
			return nil, findOutput{}, err
		}
		out, err := find.FindTransactions(ctx, usecase.FindTransactionsInput{
			Status: in.Status, Kind: in.Kind, From: from, To: to,
			Account: in.Account, Party: in.Party, Project: in.Project, Area: in.Area,
			Limit: in.Limit, Offset: in.Offset,
		})
		if err != nil {
			return nil, findOutput{}, explainRead(err)
		}
		return nil, findOutput{Transactions: toTransactions(out.Transactions), HasMore: out.HasMore}, nil
	})
}

// parseOptionalDate is parseDate for a day that may be left out.
func parseOptionalDate(field, s string) (*time.Time, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	d, err := parseDate(field, s)
	if err != nil {
		return nil, err
	}
	return &d, nil
}

type voidInput struct {
	ID string `json:"id" jsonschema:"The id of the transaction, from find_transactions."`
}

type voidOutput struct {
	Transaction transaction `json:"transaction"`
	AlreadyVoid bool        `json:"already_void" jsonschema:"True when it was void before this call."`
}

func addVoidTransactionTool(s *sdk.Server, void usecase.VoidNotedTransaction) {
	sdk.AddTool(s, &sdk.Tool{
		Name: "void_transaction",
		Description: "Take back one confirmed transaction that is wrong: it stops counting in balances and budgets, and stays as a record. This cannot be undone. " +
			"To correct one, void it and record it again with a new idempotency_key. " +
			"Call it only after the owner has seen this very transaction and said, in their latest message, to take it back. " +
			"While the import is in use, only what these tools recorded can be voided (recorded_by_tools); once the owner has retired it, any confirmed transaction can, but an opening balance and an instalment plan of the import, which these tools cannot record again. A draft is discarded instead.",
		Annotations: &sdk.ToolAnnotations{
			Title: "Void transaction", IdempotentHint: true, DestructiveHint: new(true), OpenWorldHint: new(false),
		},
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in voidInput) (*sdk.CallToolResult, voidOutput, error) {
		id, err := parseID("id", in.ID)
		if err != nil {
			return nil, voidOutput{}, err
		}
		out, err := void.VoidNotedTransaction(ctx, id)
		if err != nil {
			return nil, voidOutput{}, explain(err, noChange)
		}
		return nil, voidOutput{Transaction: toTransaction(out.Transaction), AlreadyVoid: out.AlreadyVoid}, nil
	})
}
