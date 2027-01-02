package web

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

const costsHref = "/app/costs"

// costDecimals is how many decimals a cost in USD is told with: one call is a few cents.
const costDecimals = 4

// costText is a cost in USD.
func costText(cost decimal.Decimal) string {
	least := decimal.New(1, -costDecimals)
	if cost.IsPositive() && cost.LessThan(least) {
		return "不到 " + least.String()
	}
	return webserver.FormatAmount(cost, costDecimals)
}

// spendText is what some calls cost in USD, as a cell: what is not known of it is said.
func spendText(s usecase.ModelSpend) string {
	switch {
	case s.Calls == 0:
		return "—"
	case s.Unpriced == s.Calls:
		return "不明"
	}
	return costText(s.Cost)
}

// costOf says what was asked for one analysis, scan or fetch cost, as the end of a
// sentence; empty when that is not known. It is not what the page is for: when it cannot be
// had, the page is without it.
func (h *handlers) costOf(ctx context.Context, subject uuid.UUID) string {
	if h.p.GetModelCost == nil {
		return ""
	}
	spend, err := h.p.GetModelCost.GetModelCost(ctx, subject)
	if err != nil {
		slog.ErrorContext(ctx, "get what asking the model cost", "subject", subject, "err", err)
		return ""
	}
	if spend.Calls == spend.Unpriced {
		return ""
	}
	return "，照公告價約 " + costText(spend.Cost) + " 美元"
}

// costsView is the page of what asking the model cost.
type costsView struct {
	// Month is this month, Total what its calls cost, and Calls how many they are.
	Month, Total, Calls string
	// Unpriced is how many calls of this month are in no sum; empty for none.
	Unpriced string
	Months   []costMonthRow
	Recent   []costCallRow
}

// costMonthRow is a month. Unpriced is how many of its calls are in no sum; empty for none.
type costMonthRow struct{ Month, Scan, Invoices, Analysis, Total, Unpriced string }

type costCallRow struct{ At, Purpose, Href, Model, Input, Output, Cost string }

// costPurposes is what a call was for, as the page says it.
var costPurposes = map[string]string{
	string(model.ModelForScan):     "圖片記帳",
	string(model.ModelForInvoices): "發票分類",
	string(model.ModelForAnalysis): "支出分析",
}

func (h *handlers) costs(r *http.Request) (webserver.Page, error) {
	got, err := h.p.GetModelCosts.GetModelCosts(r.Context())
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	var v costsView
	for i, m := range got.Months {
		row := costMonthRow{
			Month: webserver.FormatMonth(m.Month), Total: spendText(m.ModelSpend),
			Scan: spendText(m.Scan), Invoices: spendText(m.Invoices), Analysis: spendText(m.Analysis),
		}
		if m.Unpriced > 0 {
			row.Unpriced = countText(m.Unpriced)
		}
		if i == 0 {
			v.Month, v.Calls, v.Total, v.Unpriced = row.Month, countText(m.Calls), costText(m.Cost), row.Unpriced
		}
		if m.Calls > 0 {
			v.Months = append(v.Months, row)
		}
	}
	for _, c := range got.Recent {
		row := costCallRow{
			At: webserver.FormatMoment(c.AskedAt, h.location()), Purpose: costPurposes[c.Purpose], Model: c.Model,
			Input: countText(c.InputTokens), Output: countText(c.OutputTokens), Cost: "不明",
		}
		if c.Cost != nil {
			row.Cost = costText(*c.Cost)
		}
		switch c.Purpose {
		case string(model.ModelForScan):
			row.Href = scansHref + "/" + c.SubjectID.String()
		case string(model.ModelForAnalysis):
			row.Href = analysesHref + "/" + c.SubjectID.String()
		}
		if row.Purpose == "" {
			return webserver.Page{}, fail(fmt.Errorf("a call of the model is for %q, which the page has no word for", c.Purpose))
		}
		v.Recent = append(v.Recent, row)
	}
	return webserver.Page{Name: "costs", Title: "AI 花費", Nav: navCosts, Data: v}, nil
}
