package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/google/uuid"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

// The page of the invoices that were fetched from where the owner's invoices are kept and
// noted as drafts, and the form that fetches them now. They are there only on a site that
// takes forms and has the use cases, which an app has only when it was given a key of the
// invoices and one of the model. Nothing is confirmed here: an invoice is a draft.

const invoicesHref = "/app/invoices"

// What the form that fetches says it was refused for, by the parameter refused.
var invoiceRefused = map[string]string{
	"limit": "今天抓的次數已經到上限了，明天再抓。",
}

// Why a fetch failed, where the sentence of an analysis that failed for it does not fit.
var invoiceFailures = map[string]string{
	"invoice-key": "發票存摺不收這把金鑰：可能到期了（最長 180 天）、被刪了，或貼錯了。請在發票存摺 App 的「個人設定 › 隱私與通知 › 我的金鑰」建一把新的，換掉 MAXOS_INVOS_KEY 之後重新啟動。",
	"invoices":    "發票存摺那邊讀不到發票，可能是它暫時連不上，或回的格式變了。過一會兒再抓；一直這樣的話，原因在伺服器的 log 裡。",
	"account":     "設定要記的帳戶（MAXOS_INVOS_ACCOUNT）不是現在能付支出的帳戶。請改成現有帳戶的名稱，一字不差。",
	"unread":      "問了模型，但它對每一張的回答都讀不出來。那幾張發票會等著，下次抓的時候再問；已經記下的草稿留著。",
	"refused":     "問了模型，但它每一張都拒絕判斷。那幾張發票會等著，下次抓的時候再問；已經記下的草稿留著。",
	"interrupted": "抓到一半程式停了，例如剛好重新啟動。已經記下的草稿留著，剩下的下次抓的時候接著做。",
}

// Why an invoice was not noted, as the page says it.
var invoiceSkipped = map[string]string{
	"waiting":  "這次沒有記成（模型沒有回答類別、查不到匯率，或記的時候出錯），下次抓的時候再試",
	"rate":     "等了兩個星期都查不到那一天的匯率",
	"twice":    "同一天、同金額的支出已經有一筆了",
	"category": "判斷不出類別",
	"currency": "幣別不是用過的那幾種",
	"amount":   "金額不是能記的數字",
	"name":     "帳戶或類別已經不能用了",
}

// invoiceBooked and invoiceGone are what the page says of an invoice that was noted and
// whose draft was discarded since: with an expense of its day and amount in the ledger,
// and with none, which is for the owner to look at.
const (
	invoiceBooked = "原本的草稿不在了；帳本裡有同一天、同金額的支出"
	invoiceGone   = "原本的草稿不在了，帳本裡也沒有同一天、同金額的支出。用別的幣別或別的日期記了就不用管；沒記的話請自己補一筆"
)

// invoiceSkippedOther is what the page says of an invoice that was skipped for a reason it
// has no words for.
const invoiceSkippedOther = "沒有記成，原因在伺服器的 log 裡"

// invoicesView is the page of the invoices.
type invoicesView struct {
	Href           string
	Account, Since string
	Refused        string
	// Asked is when the last fetch was asked for; empty when there was none.
	Asked           string
	Pending, Failed bool
	Refresh         int
	// Failure is why the last fetch failed, as a sentence.
	Failure string
	// Found is how many new invoices the last fetch found, as text, and Unread how many
	// it could not read, which is empty when there was none.
	Found, Unread string
	Model         string
	// Cost is what it cost, as the end of the sentence that says what it took.
	Cost          string
	Input, Output string
	// Noted are the invoices that were noted as drafts, and Skipped those that were not.
	Noted, Skipped []invoiceRow
	Drafts         string
}

// invoiceRow is one invoice that was dealt with.
type invoiceRow struct {
	// Href is the draft; empty for an invoice that was not noted.
	Href                               string
	Day, Amount, Category, Description string
	Number                             string
	Why                                string
	// Fine is that it was not noted and nothing is left for the owner to do.
	Fine bool
	// Twice is the expense that its draft may be once more; nil when it is like none.
	Twice *twiceView
}

// twiceView is the expense that the draft of an invoice may be once more.
type twiceView struct {
	Href, Day, Title, Amount, Account string
	// Others is how many more drafts are like the same expense. It is one of them at the
	// most; another may still be an expense that is not said, as each is told of one only.
	Others int
}

// likelyTwice are the expenses that the drafts of invoices may be once more, by the ids of
// the drafts; none on a site that fetches no invoices.
func (h *handlers) likelyTwice(ctx context.Context) (map[string]*twiceView, error) {
	if h.p.GetLikelyTwice == nil {
		return nil, nil
	}
	like, err := h.p.GetLikelyTwice.GetLikelyTwice(ctx)
	if err != nil {
		return nil, err
	}
	drafts := make(map[uuid.UUID]int, len(like))
	for _, e := range like {
		drafts[e.ID]++
	}
	out := make(map[string]*twiceView, len(like))
	for draft, e := range like {
		out[draft.String()] = &twiceView{
			Href: "/app/transactions/" + e.ID.String(), Day: webserver.FormatDate(e.Day), Title: e.Description,
			Amount: e.Amount.String() + " " + e.Currency, Account: e.Account, Others: drafts[e.ID] - 1,
		}
	}
	return out, nil
}

// invoiceFailure is why a fetch failed, as a sentence.
func invoiceFailure(why string) string {
	switch {
	case invoiceFailures[why] != "":
		return invoiceFailures[why]
	case analysisFailures[why] != "":
		return analysisFailures[why]
	}
	return "這次沒有抓成，原因在伺服器的 log 裡。"
}

func (h *handlers) invoices(r *http.Request) (webserver.Page, error) {
	got, err := h.p.GetInvoices.GetInvoices(r.Context())
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	v := invoicesView{
		Href: invoicesHref, Account: got.Account, Since: webserver.FormatDate(got.Since),
		Refused: invoiceRefused[r.URL.Query().Get("refused")], Drafts: notedHref,
	}
	twice, err := h.likelyTwice(r.Context())
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	page := webserver.Page{Name: "invoices", Title: "發票", Nav: navInvoices}
	if last := got.Last; last != nil {
		v.Asked = webserver.FormatMoment(last.RequestedAt, h.location())
		v.Found = countText(last.Found)
		if last.Unread > 0 {
			v.Unread = countText(last.Unread)
		}
		if last.Model != "" {
			v.Model, v.Input, v.Output = last.Model, countText(last.InputTokens), countText(last.OutputTokens)
			if v.Cost, err = h.costOf(r.Context(), last.ID); err != nil {
				return webserver.Page{}, fail(err)
			}
		}
		switch last.Status {
		case string(model.AnalysisDone):
		case string(model.AnalysisFailed):
			v.Failed, v.Failure = true, invoiceFailure(last.Failure)
		default:
			v.Pending, v.Refresh = true, analysisRefresh
			page.Refresh, page.RefreshTo = analysisRefresh, invoicesHref
		}
	}
	for _, e := range got.Entries {
		row := invoiceRow{
			Day: webserver.FormatDate(e.Day), Amount: e.Amount.String() + " " + e.Currency,
			Category: e.Category, Description: e.Description, Number: e.Number,
		}
		switch {
		case e.TransactionID != nil:
			row.Href, row.Twice = "/app/transactions/"+e.TransactionID.String(), twice[e.TransactionID.String()]
			v.Noted = append(v.Noted, row)
		case e.Skipped == "" && e.Booked:
			// It was noted, the draft is no longer there, and an expense like it is.
			row.Why, row.Fine = invoiceBooked, true
			v.Skipped = append(v.Skipped, row)
		case e.Skipped == "":
			row.Why = invoiceGone
			v.Skipped = append(v.Skipped, row)
		default:
			if row.Why = invoiceSkipped[e.Skipped]; row.Why == "" {
				row.Why = invoiceSkippedOther
			}
			v.Skipped = append(v.Skipped, row)
		}
	}
	page.Data = v
	return page, nil
}

// fetchInvoices has the invoices fetched now, and goes back to the page, which waits.
func (h *handlers) fetchInvoices(r *http.Request) (string, error) {
	user, _ := webserver.UserFrom(r.Context())
	_, err := h.p.FetchInvoices.FetchInvoices(r.Context(), usecase.FetchInvoicesInput{Actor: user.Name})
	switch {
	case errors.Is(err, model.ErrInvoiceFetchLimit):
		return link(invoicesHref, url.Values{"refused": {"limit"}}), nil
	case err != nil:
		return "", fail(err)
	}
	return invoicesHref, nil
}

// invoiceNotice says on the overview that the last fetch of the invoices failed for a
// reason that lasts until the owner does something: a key that is refused, of the invoices
// or of the model, or an account that cannot pay. Nil when there is nothing to say, as on
// a site that fetches no invoices. Only the last fetch is read for it.
func (h *handlers) invoiceNotice(ctx context.Context) (*notice, error) {
	if h.p.GetInvoiceFetch == nil {
		return nil, nil
	}
	last, err := h.p.GetInvoiceFetch.GetInvoiceFetch(ctx)
	if err != nil || last == nil || last.Status != string(model.AnalysisFailed) {
		return nil, err
	}
	switch last.Failure {
	case string(model.InvoiceFetchFailedKey), string(model.InvoiceFetchFailedAccount), string(model.AnalysisFailedKey), string(model.AnalysisFailedCredit):
		return &notice{Topic: "發票", Say: "發票抓不下來了：" + invoiceFailure(last.Failure), Href: invoicesHref, Link: "看發票"}, nil
	}
	return nil, nil
}
