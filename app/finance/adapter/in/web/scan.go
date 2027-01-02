package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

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
	// shortcutHref takes a picture that a shortcut of the phone sends as the body of its
	// request, and answers in a few lines what was noted: webserver.Site.PostBody.
	shortcutHref = scansHref + "/shortcut"
	// shortcutLines is the most entries that the answer to a shortcut lists of a kind: it
	// is read in a notification.
	shortcutLines = 4

	fieldPicture = "picture"
	// fieldFor is the account that the form under the steps of the shortcut chooses for
	// its address: another than the account of the form of a picture, which is of one
	// picture and comes back with a form that was refused.
	fieldFor = "for"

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

// How long a shortcut is kept waiting for what was read, and how often that is looked
// for: under the minute after which a phone gives a request up. A picture that takes
// longer is answered with where its result will be. Variables, so that a test need not wait.
var (
	shortcutWait = 45 * time.Second
	shortcutPoll = time.Second
)

// scanSkippedOther is what the page says of an entry that was skipped for a reason it has
// no words for.
const scanSkippedOther = "沒有記成，原因在伺服器的 log 裡"

// scanNewView is the page that takes a picture.
type scanNewView struct {
	Accounts []choiceGroup
	Refused  string
	// Shortcut is the address that a shortcut of the phone sends a picture to, and Sender
	// the header it has to send with it. ShortcutFor is the account that the address
	// names to fall back on, chosen among ShortcutAccounts; empty when it names none.
	// Steps tells that the account was just chosen: the steps are shown open.
	Shortcut, Sender, ShortcutFor string
	ShortcutAccounts              []choiceGroup
	Steps                         bool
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
		Shortcut: "https://" + r.Host + shortcutHref, Sender: webserver.SenderHeader,
		ShortcutAccounts: accountChoices(names, entryAccountKinds[entryExpense], q.Get(fieldFor)),
		Steps:            q.Has(fieldFor),
	}
	for _, group := range v.ShortcutAccounts {
		for _, c := range group.Choices {
			if c.Selected {
				// Written as an address takes it: a name may have what an address reads otherwise.
				v.ShortcutFor, v.Shortcut = c.Value, v.Shortcut+"?"+url.Values{fieldAccount: {c.Value}}.Encode()
			}
		}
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
	out, refused, err := h.take(r, sent, account)
	switch {
	case err != nil:
		return "", fail(err)
	case refused != "":
		return back(refused)
	}
	next := scansHref + "/" + out.ID.String()
	if out.Already {
		// The picture was not taken: the page of the one that is being read says so.
		return link(next, url.Values{"waiting": {"1"}}), nil
	}
	return next, nil
}

// take makes the picture fit and gives it to be read, for the form and for the shortcut
// alike. refused is why it was not taken, a key of scanRefused, and empty when it was.
func (h *handlers) take(r *http.Request, sent []byte, account string) (out usecase.RequestScanOutput, refused string, err error) {
	if len(sent) == 0 {
		return out, "none", nil
	}
	fitted, err := h.fit(sent)
	switch {
	case errors.Is(err, errFitting):
		return out, "busy", nil
	case errors.Is(err, picture.ErrNotAPicture):
		return out, "kind", nil
	case errors.Is(err, picture.ErrTooLarge):
		return out, "large", nil
	case errors.Is(err, picture.ErrTooLong):
		return out, "long", nil
	case err != nil:
		return out, "", err
	}
	user, _ := webserver.UserFrom(r.Context())
	out, err = h.p.RequestScan.RequestScan(r.Context(), usecase.RequestScanInput{
		MediaType: fitted.MediaType, Picture: fitted.Data, Account: account, Actor: user.Name,
	})
	var name *usecase.UnknownNameError
	switch {
	case errors.Is(err, usecase.ErrScanPicture):
		return out, "kind", nil
	case errors.As(err, &name):
		return out, "account", nil
	case errors.Is(err, model.ErrScanLimit):
		return out, "limit", nil
	}
	return out, "", err
}

// The status that a shortcut is answered with when its picture was refused, by the key of
// scanRefused.
var shortcutStatus = map[string]int{
	"none":    http.StatusBadRequest,
	"kind":    http.StatusUnsupportedMediaType,
	"large":   http.StatusRequestEntityTooLarge,
	"long":    http.StatusRequestEntityTooLarge,
	"busy":    http.StatusConflict,
	"account": http.StatusBadRequest,
	"limit":   http.StatusTooManyRequests,
}

// shortcutAccount is what a shortcut is told when the account its address names is none.
const shortcutAccount = "捷徑網址裡的帳戶（account=）不是現在能用的帳戶。請回「圖片記帳」頁下方重新選一次帳戶，把那裡的網址整段貼回捷徑。"

// shortcutScan takes the picture that a shortcut of the phone sent, has it read as the
// form of the page does, and waits a while for what was read, to answer with it: the
// phone shows the answer as it is. The account to fall back on is the one that the
// address names (?account=), which the page writes into the address it shows, if any.
func (h *handlers) shortcutScan(r *http.Request, sent []byte) (webserver.Reply, error) {
	out, refused, err := h.take(r, sent, r.URL.Query().Get(fieldAccount))
	switch {
	case err != nil:
		return webserver.Reply{}, err
	case refused == "account":
		return webserver.Reply{Status: http.StatusBadRequest, Text: shortcutAccount}, nil
	case refused != "":
		return webserver.Reply{Status: shortcutStatus[refused], Text: scanRefused[refused]}, nil
	}
	page := "https://" + r.Host + scansHref + "/" + out.ID.String()
	if out.Already {
		return webserver.Reply{Status: http.StatusConflict, Text: scanRefused["busy"] + "\n" + page}, nil
	}
	// The picture is taken and is being read whatever comes of the waiting: from here on
	// the answer says where the result will be.
	later := webserver.Reply{Status: http.StatusAccepted, Text: "收到了，AI 還在讀。結果在這裡：\n" + page}
	s, done, err := h.awaitScan(r.Context(), out.ID)
	if err != nil || !done {
		return later, err
	}
	return webserver.Reply{Status: http.StatusOK, Text: scanText(s) + "\n" + page}, nil
}

// awaitScan waits until the scan is no longer pending, for shortcutWait at the most, and
// reports whether it is. It gives up at the first look that fails.
func (h *handlers) awaitScan(ctx context.Context, id uuid.UUID) (usecase.Scan, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, shortcutWait)
	defer cancel()
	tick := time.NewTicker(shortcutPoll)
	defer tick.Stop()
	for {
		s, err := h.p.GetScan.GetScan(ctx, id)
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			return usecase.Scan{}, false, nil
		case err != nil:
			return usecase.Scan{}, false, err
		case s.Status != string(model.AnalysisPending):
			return s, true, nil
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return usecase.Scan{}, false, nil
			}
			return usecase.Scan{}, false, ctx.Err()
		case <-tick.C:
		}
	}
}

// scanText says in a few lines what came of a scan that is done or failed.
func scanText(s usecase.Scan) string {
	var noted, skipped []string
	for _, e := range s.Entries {
		line := e.Description
		if line == "" {
			line = "（沒有讀到說明）"
		}
		if e.Amount != nil {
			line += " " + e.Amount.String() + " " + e.Currency
		}
		if e.TransactionID != nil {
			noted = append(noted, line)
			continue
		}
		skipped = append(skipped, line+"："+skippedWhy(e.Skipped))
	}
	var b strings.Builder
	if s.Status == string(model.AnalysisFailed) {
		b.WriteString("沒有讀完：" + scanFailure(s.Failure) + "\n")
	}
	switch {
	case len(noted) > 0:
		fmt.Fprintf(&b, "記了 %d 筆草稿，確認之後才算數。\n", len(noted))
	case s.Status != string(model.AnalysisFailed):
		b.WriteString("沒有記任何草稿。\n")
	}
	list(&b, noted)
	if len(skipped) > 0 {
		fmt.Fprintf(&b, "沒有記的 %d 筆：\n", len(skipped))
		list(&b, skipped)
	}
	if s.Remark != "" {
		b.WriteString("AI 說：" + s.Remark + "\n")
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// list writes the lines, shortcutLines of them at the most, and how many more there are.
func list(b *strings.Builder, lines []string) {
	for i, line := range lines {
		if i == shortcutLines {
			fmt.Fprintf(b, "…還有 %d 筆\n", len(lines)-i)
			return
		}
		b.WriteString("・" + line + "\n")
	}
}

// skippedWhy is why an entry was not noted, as a page says it.
func skippedWhy(code string) string {
	if why := scanSkipped[code]; why != "" {
		return why
	}
	return scanSkippedOther
}

// scanFailure is why a scan failed, as a sentence.
func scanFailure(code string) string {
	switch {
	case scanFailures[code] != "":
		return scanFailures[code]
	case analysisFailures[code] != "":
		return analysisFailures[code]
	}
	return analysisFailedOther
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
	// Cost is what it cost, as the end of the sentence that says what it took.
	Cost string
	// Picture is the picture, and empty once it is not kept any more.
	Picture string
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
		Remark: s.Remark, Drafts: notedHref, New: scanNewHref,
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
		row.Why = skippedWhy(e.Skipped)
		v.Skipped = append(v.Skipped, row)
	}
	pictures, err := h.pictures(r.Context())
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	for _, href := range pictures {
		if href == pictureHref(s.ID) {
			v.Picture = href
		}
	}
	page := webserver.Page{Name: "scan", Title: "圖片記帳的結果", Nav: navScan}
	switch s.Status {
	case string(model.AnalysisDone):
		v.Model, v.Input, v.Output = s.Model, countText(s.InputTokens), countText(s.OutputTokens)
		if v.Cost, err = h.costOf(r.Context(), s.ID); err != nil {
			return webserver.Page{}, fail(err)
		}
	case string(model.AnalysisFailed):
		v.Failed, v.Failure = true, scanFailure(s.Failure)
	default:
		v.Pending, v.Refresh = true, analysisRefresh
		v.Instead = r.URL.Query().Get("waiting") != ""
		page.Refresh, page.RefreshTo = analysisRefresh, v.Href
	}
	page.Data = v
	return page, nil
}

// pictureHref is the address of the picture of a scan.
func pictureHref(scan uuid.UUID) string { return scansHref + "/" + scan.String() + "/picture" }

// pictures are the addresses of the pictures that drafts were read off, by the ids of the
// drafts; none on a site that is given no pictures.
func (h *handlers) pictures(ctx context.Context) (map[string]string, error) {
	if h.p.ListScanPictures == nil {
		return nil, nil
	}
	scans, err := h.p.ListScanPictures.ListScanPictures(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(scans))
	for draft, scan := range scans {
		out[draft.String()] = pictureHref(scan)
	}
	return out, nil
}

// scanPicture is the picture of a scan, while it is kept.
func (h *handlers) scanPicture(r *http.Request) (webserver.File, error) {
	const gone = "這張圖已經刪掉了：從它記的草稿都確認或丟掉了。"
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return webserver.File{}, webserver.NotFound(gone)
	}
	kept, err := h.p.GetScanPicture.GetScanPicture(r.Context(), id)
	if errors.Is(err, model.ErrNotFound) {
		return webserver.File{}, webserver.NotFound(gone)
	}
	if err != nil {
		return webserver.File{}, fail(err)
	}
	return webserver.File{ContentType: kept.MediaType, Data: kept.Data}, nil
}
