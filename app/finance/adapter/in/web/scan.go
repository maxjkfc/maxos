package web

import (
	"errors"
	"io"
	"net/http"
	"net/url"

	"github.com/google/uuid"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/pkg/picture"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

// The pages that give a picture to a model to read expenses off, and show what was noted.
// They are there only on a site that takes forms and has the use cases, which an app has
// only when it was given a key of the model. The picture leaves this machine, and the
// page says so before it is sent. Nothing is confirmed here: what is read is a draft.

const (
	scanNewHref = "/app/scans/new"
	scansHref   = "/app/scans"

	fieldPicture = "picture"

	// maxUpload is the most bytes of a picture that the form takes: a photograph as a
	// phone takes it. It is written anew, and smaller, before it is sent on.
	maxUpload = 12 << 20
	// maxEdge is the longer edge, in pixels, that a picture is sent with at the most: what
	// the models of today read a picture at; they make a larger one that small themselves.
	// https://platform.claude.com/docs/en/build-with-claude/vision
	maxEdge = 2576
)

// What the form of a picture says it was refused for, by the parameter refused.
var scanRefused = map[string]string{
	"none":    "沒有選圖片。",
	"kind":    "這個檔案不是讀得出來的圖片。請用 JPEG 或 PNG；iPhone 的 HEIC 照片請先轉成 JPEG，或直接截圖。",
	"large":   "這張圖片太大，這裡處理不了。請裁切一下，或改用截圖。",
	"long":    "這張圖太長了：縮到模型能讀的大小之後，字會小到讀不出來。請分成幾張，一張大約兩三個螢幕的長度。",
	"busy":    "上一張圖片還在處理，等幾秒再給一次。",
	"account": "選的帳戶已經不能用了。請再選一次。",
	"limit":   "今天給的圖片已經到上限了，明天再給。",
}

// Why what was read off a picture was not noted, as the page says it.
var scanSkipped = map[string]string{
	"account":  "圖上看不出是用哪個帳戶付的",
	"category": "判斷不出類別",
	"amount":   "金額讀不出來",
	"date":     "日期讀不出來，或不合理",
	"currency": "幣別不是用過的那幾種",
	"kind":     "不是支出（收入、退款、轉帳等），這裡不記",
	"twice":    "同一天、同帳戶、同金額的已經有一筆了",
	"name":     "讀出來的帳戶或類別，和現有的名稱對不上",
	"rate":     "查不到那一天的匯率",
	"many":     "一張圖最多記 40 筆，這一筆超過了",
}

// Why a scan failed, where the sentence of an analysis that failed for it does not fit a
// picture.
var scanFailures = map[string]string{
	"unread":      "模型的回答讀不出來，可能是圖上的交易太多、寫到一半被截斷。裁成幾張再給一次。",
	"refused":     "模型拒絕讀這張圖。換一張再試。",
	"interrupted": "讀到一半程式停了，例如剛好重新啟動。停下來之前可能已經記了幾筆草稿，先到「記帳」頁看一下再決定要不要重給：已經記的不會重複記。",
}

// scanSkippedOther is what the page says of an entry that was skipped for a reason it has
// no words for.
const scanSkippedOther = "沒有記成，原因在伺服器的 log 裡"

// scanNewView is the page that takes a picture.
type scanNewView struct {
	Accounts []choiceGroup
	Refused  string
}

func (h *handlers) scanNew(r *http.Request) (webserver.Page, error) {
	names, err := h.loadRefs(r.Context(), needAccounts)
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	q := r.URL.Query()
	v := scanNewView{
		Accounts: accountChoices(names, entryAccountKinds[entryExpense], q.Get(fieldAccount)),
		Refused:  scanRefused[q.Get("refused")],
	}
	return webserver.Page{Name: "scan_new", Title: "圖片記帳", Nav: navScan, Data: v}, nil
}

// requestScan takes the picture of the form, makes it small enough for a model when it is
// not, and gives it to be read. It goes on to the page of the scan, where what was read is
// waited for.
func (h *handlers) requestScan(r *http.Request) (string, error) {
	account := r.PostForm.Get(fieldAccount)
	back := func(why string) (string, error) {
		return link(scanNewHref, url.Values{"refused": {why}, fieldAccount: {account}}), nil
	}
	if r.MultipartForm == nil || len(r.MultipartForm.File[fieldPicture]) != 1 {
		return back("none")
	}
	file, err := r.MultipartForm.File[fieldPicture][0].Open()
	if err != nil {
		return "", fail(err)
	}
	defer func() { _ = file.Close() }()
	sent, err := io.ReadAll(io.LimitReader(file, maxUpload+1))
	if err != nil {
		return "", fail(err)
	}
	if len(sent) == 0 {
		return back("none")
	}
	fitted, err := h.fit(sent)
	switch {
	case errors.Is(err, errFitting):
		return back("busy")
	case errors.Is(err, picture.ErrNotAPicture):
		return back("kind")
	case errors.Is(err, picture.ErrTooLarge):
		return back("large")
	case errors.Is(err, picture.ErrTooLong):
		return back("long")
	case err != nil:
		return "", fail(err)
	}
	user, _ := webserver.UserFrom(r.Context())
	out, err := h.p.RequestScan.RequestScan(r.Context(), usecase.RequestScanInput{
		MediaType: fitted.MediaType, Picture: fitted.Data, Account: account, Actor: user.Name,
	})
	var name *usecase.UnknownNameError
	switch {
	case errors.Is(err, usecase.ErrScanPicture):
		return back("kind")
	case errors.As(err, &name):
		return back("account")
	case errors.Is(err, model.ErrScanLimit):
		return back("limit")
	case err != nil:
		return "", fail(err)
	}
	next := scansHref + "/" + out.ID.String()
	if out.Already {
		// The picture was not taken: the page of the one that is being read says so.
		return link(next, url.Values{"waiting": {"1"}}), nil
	}
	return next, nil
}

// errFitting is returned when another picture is being made fit.
var errFitting = errors.New("another picture is being made fit")

// fit makes the picture fit to send, one at a time: a second picture is not kept waiting
// with its bytes held, it is sent back. The place is given back whatever comes of it, a
// panic of a decoder too, which would otherwise leave every later picture sent back.
func (h *handlers) fit(sent []byte) (picture.Picture, error) {
	select {
	case h.fitting <- struct{}{}:
	default:
		return picture.Picture{}, errFitting
	}
	defer func() { <-h.fitting }()
	return picture.Fit(sent, usecase.MaxScanPicture, maxEdge)
}

// scanView is the page of one scan.
type scanView struct {
	Href            string
	Asked           string
	Pending, Failed bool
	Refresh         int
	// Instead tells that the form that led here gave nothing new, because this one was
	// still being read.
	Instead bool
	// Failure is why it failed, as a sentence.
	Failure string
	Remark  string
	// Noted are the entries that were noted as drafts, and Skipped those that were not.
	Noted, Skipped []scanRow
	Model          string
	Input, Output  string
	// Drafts is the page where drafts are confirmed, and New the page that takes a picture.
	Drafts, New string
}

// scanRow is one entry that was read.
type scanRow struct {
	// Href is the draft; empty for an entry that was not noted.
	Href string
	// Read is what was read, in a line, and Why why it was not noted.
	Day, Amount, Account, Category, Description string
	Why                                         string
}

func (h *handlers) scan(r *http.Request) (webserver.Page, error) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return webserver.Page{}, webserver.NotFound("找不到這張圖片的結果。")
	}
	s, err := h.p.GetScan.GetScan(r.Context(), id)
	if errors.Is(err, model.ErrNotFound) {
		return webserver.Page{}, webserver.NotFound("找不到這張圖片的結果。")
	}
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	v := scanView{
		Href: scansHref + "/" + s.ID.String(), Asked: webserver.FormatMoment(s.RequestedAt, h.location()),
		Remark: s.Remark, Drafts: expenseHref, New: scanNewHref,
	}
	for _, e := range s.Entries {
		row := scanRow{Account: e.Account, Category: e.Category, Description: e.Description}
		if e.Day != nil {
			row.Day = webserver.FormatDate(*e.Day)
		}
		if e.Amount != nil {
			row.Amount = e.Amount.String() + " " + e.Currency
		}
		if e.TransactionID != nil {
			row.Href = "/app/transactions/" + e.TransactionID.String()
			v.Noted = append(v.Noted, row)
			continue
		}
		if row.Why = scanSkipped[e.Skipped]; row.Why == "" {
			row.Why = scanSkippedOther
		}
		v.Skipped = append(v.Skipped, row)
	}
	page := webserver.Page{Name: "scan", Title: "圖片記帳的結果", Nav: navScan}
	switch s.Status {
	case string(model.AnalysisDone):
		v.Model, v.Input, v.Output = s.Model, countText(s.InputTokens), countText(s.OutputTokens)
	case string(model.AnalysisFailed):
		v.Failed = true
		switch {
		case scanFailures[s.Failure] != "":
			v.Failure = scanFailures[s.Failure]
		case analysisFailures[s.Failure] != "":
			v.Failure = analysisFailures[s.Failure]
		default:
			v.Failure = analysisFailedOther
		}
	default:
		v.Pending, v.Refresh = true, analysisRefresh
		v.Instead = r.URL.Query().Get("waiting") != ""
		page.Refresh, page.RefreshTo = analysisRefresh, v.Href
	}
	page.Data = v
	return page, nil
}
