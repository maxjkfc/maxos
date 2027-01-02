package web

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"log/slog"
	"math/rand/v2"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/internal/webtest"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

// pics are the use cases of the scans, answering from what a test puts in them.
type pics struct {
	byID    map[uuid.UUID]usecase.Scan
	refuses error
	already bool
	next    uuid.UUID
	// given is what RequestScan was given.
	given []usecase.RequestScanInput
	// stillFor is how many times more GetScan says that a scan is pending whatever it is,
	// and lost what it fails with once those are over.
	stillFor int
	lost     error
}

func (p *pics) RequestScan(_ context.Context, in usecase.RequestScanInput) (usecase.RequestScanOutput, error) {
	p.given = append(p.given, in)
	return usecase.RequestScanOutput{ID: p.next, Already: p.already}, p.refuses
}

func (p *pics) GetScan(_ context.Context, id uuid.UUID) (usecase.Scan, error) {
	if p.stillFor > 0 {
		p.stillFor--
		return usecase.Scan{ID: id, Status: "pending"}, nil
	}
	if p.lost != nil {
		return usecase.Scan{}, p.lost
	}
	if got, ok := p.byID[id]; ok {
		return got, nil
	}
	return usecase.Scan{}, model.ErrNotFound
}

// scanningSite is the site of a fake that takes forms and has the use cases of the scans.
func (f *fake) scanningSite(t *testing.T, p *pics) *site {
	t.Helper()
	ports := f.ports()
	ports.RequestScan, ports.GetScan = p, p
	access := webtest.NewAccess(t)
	pages, err := webserver.NewRegistry(slog.New(slog.DiscardHandler), []webserver.Registrar{NewRegistrar(ports)}).
		PagesThatWrite(userFromAccess, access.Verifier().Middleware, []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatalf("build the pages: %v", err)
	}
	return &site{t: t, pages: pages, access: access}
}

// give sends the form of the page that takes a picture, with the token of that page. A
// nil file sends the form with no file.
func (s *site) give(file []byte, account string) response {
	s.t.Helper()
	token := tokenOfForm.FindStringSubmatch(s.get(scanNewHref).Body)
	if token == nil {
		s.t.Fatal("the page has no token")
	}
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	_ = w.WriteField(webserver.TokenField, token[1])
	_ = w.WriteField(fieldAccount, account)
	if file != nil {
		part, err := w.CreateFormFile(fieldPicture, "IMG_0001.HEIC")
		if err != nil {
			s.t.Fatal(err)
		}
		_, _ = part.Write(file)
	}
	_ = w.Close()
	req, err := http.NewRequestWithContext(s.t.Context(), http.MethodPost, scansHref, &body)
	if err != nil {
		s.t.Fatal(err)
	}
	req.Header.Set(webtest.Header, s.access.Token(s.t, "max@example.com"))
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	return s.do(req)
}

// screenshot is a PNG of w by h pixels that does not pack small.
func screenshot(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewPCG(3, 4))
	for i := range img.Pix {
		img.Pix[i] = uint8(r.IntN(256))
	}
	img.Set(0, 0, color.White)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestThePagesOfTheScansAreOnlyWhereAModelCanBeAsked(t *testing.T) {
	f := newFake()
	for name, s := range map[string]*site{"a site that only reads": f.site(t), "a site that writes, without a model": f.writingSite(t, &notes{})} {
		if res := s.get(scanNewHref); res.Code != http.StatusNotFound {
			t.Errorf("%s: GET %s = %d, want 404", name, scanNewHref, res.Code)
		}
	}
	page := f.scanningSite(t, &pics{}).page(scanNewHref)
	wantIn(t, page,
		`<a href="/app/scans/new" aria-current="page"><svg class="nav-icon" aria-hidden="true" focusable="false"><use href="#i-camera"/></svg>圖片記帳</a>`,
		`<form class="entry" method="post" action="/app/scans" enctype="multipart/form-data" aria-labelledby="scan-title">`,
		`<input type="file" name="picture" accept="image/jpeg,image/png" required>`,
		`<option value="">不指定：看不出來的就不記</option>`, `<option value="信用卡">信用卡</option>`,
		// What is sent is said before it is sent.
		"把這張圖片送到 Anthropic 的 Claude API", "今天的日期、帳戶的名稱與種類、支出類別的名稱與幣別代碼", "拍攝地點、時間與手機型號不會送出去", "草稿都確認或丟掉後自動刪掉；沒有記成任何草稿的不留", "只會記成草稿",
	)
	// An account that is archived is none to fall back on.
	wantNotIn(t, page, "舊存摺")
}

func TestAPictureIsGivenToBeReadAndTheFormGoesOnToIt(t *testing.T) {
	f := newFake()
	p := &pics{next: seqID(9)}
	s := f.scanningSite(t, p)
	small := screenshot(t, 20, 20)
	res := s.give(small, "信用卡")
	if res.Code != http.StatusSeeOther || res.Header.Get("Location") != "/app/scans/"+seqID(9).String() {
		t.Fatalf("the form: %d to %q", res.Code, res.Header.Get("Location"))
	}
	// What it is is told by its bytes, whatever the browser called the file, and it is
	// written anew before it is given: what is sent on is a picture, and no more.
	if len(p.given) != 1 || p.given[0].MediaType != "image/jpeg" || p.given[0].Account != "信用卡" || p.given[0].Actor != "max@example.com" {
		t.Fatalf("given %d pictures; the first as %s on %q by %q", len(p.given), p.given[0].MediaType, p.given[0].Account, p.given[0].Actor)
	}
	if cfg, kind, err := image.DecodeConfig(bytes.NewReader(p.given[0].Picture)); err != nil || kind != "jpeg" || cfg.Width != 20 || cfg.Height != 20 {
		t.Errorf("what was given is a %s of %dx%d, %v: want the picture as a JPEG of 20x20", kind, cfg.Width, cfg.Height, err)
	}

	// A photograph that is larger than a model reads is made smaller before it is given.
	p = &pics{next: seqID(9)}
	plain := func(w, h int) []byte {
		t.Helper()
		var encoded bytes.Buffer
		if err := png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
			t.Fatal(err)
		}
		return encoded.Bytes()
	}
	if res := f.scanningSite(t, p).give(plain(3000, 1500), ""); res.Code != http.StatusSeeOther || len(p.given) != 1 || len(p.given[0].Picture) > usecase.MaxScanPicture {
		t.Fatalf("a picture of 3000x1500: %d, given %d", res.Code, len(p.given))
	}
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(p.given[0].Picture)); err != nil || cfg.Width != maxEdge || cfg.Height != maxEdge/2 {
		t.Errorf("a picture of 3000x1500 is given as %dx%d, %v", cfg.Width, cfg.Height, err)
	}

	// What is refused comes back to the form, which says why, and nothing is given.
	long := plain(600, 4000)
	for name, tt := range map[string]struct {
		file    []byte
		refuses error
		why     string
		says    string
		reaches bool
	}{
		"no file":           {nil, nil, "none", "沒有選圖片。", false},
		"an empty file":     {[]byte{}, nil, "none", "沒有選圖片。", false},
		"a PDF":             {[]byte("%PDF-1.7"), nil, "kind", "不是讀得出來的圖片", false},
		"a HEIC photograph": {[]byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic"), nil, "kind", "HEIC", false},
		// A screenshot of a long list: at the size a model reads, too narrow to read.
		"a picture too long":      {long, nil, "long", "請分成幾張", false},
		"an account that is gone": {small, &usecase.UnknownNameError{What: "account", Name: "信用卡"}, "account", "已經不能用了", true},
		"too many today":          {small, model.ErrScanLimit, "limit", "明天再給", true},
	} {
		p := &pics{next: seqID(9), refuses: tt.refuses}
		s := f.scanningSite(t, p)
		res := s.give(tt.file, "信用卡")
		next, err := url.Parse(res.Header.Get("Location"))
		if res.Code != http.StatusSeeOther || err != nil || next.Path != scanNewHref || next.Query().Get("refused") != tt.why {
			t.Errorf("%s: %d to %q, want the form again, refused for %s", name, res.Code, res.Header.Get("Location"), tt.why)
			continue
		}
		if (len(p.given) == 1) != tt.reaches {
			t.Errorf("%s: the use case was given %d pictures", name, len(p.given))
		}
		wantIn(t, s.page(next.String()), `role="alert"`, tt.says, `<option value="信用卡" selected>`)
	}

	// A file that is larger than the form takes is refused before any of it is read as one.
	if res := f.scanningSite(t, &pics{}).give(make([]byte, maxUpload+(1<<20)), ""); res.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("a file larger than the form takes: %d, want 413", res.Code)
	}

	// While one is read, the picture is not taken, and the page it leads to says so once.
	waited := seqID(7)
	p = &pics{next: waited, already: true, byID: map[uuid.UUID]usecase.Scan{waited: {ID: waited, Status: "pending", RequestedAt: f.now}}}
	s = f.scanningSite(t, p)
	res = s.give(small, "")
	if res.Header.Get("Location") != "/app/scans/"+waited.String()+"?waiting=1" {
		t.Fatalf("a picture while one is read goes to %q", res.Header.Get("Location"))
	}
	wantIn(t, s.page(res.Header.Get("Location")), `role="alert"`, "剛才那張沒有收", `content="5; url=/app/scans/`+waited.String()+`">`)
}

// Making a picture fit takes memory by its pixels: one at a time, and the next is sent
// back, not kept waiting with its bytes.
func TestOnePictureAtATimeIsMadeFit(t *testing.T) {
	f := newFake()
	p := &pics{next: seqID(9)}
	h := &handlers{p: f.ports(), fitting: make(chan struct{}, 1)}
	h.p.RequestScan, h.p.GetScan = p, p
	give := func() string {
		t.Helper()
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		part, _ := w.CreateFormFile(fieldPicture, "a.png")
		_, _ = part.Write(screenshot(t, 20, 20))
		_ = w.Close()
		r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, scansHref, &body)
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Content-Type", w.FormDataContentType())
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Fatal(err)
		}
		next, err := h.requestScan(r)
		if err != nil {
			t.Fatal(err)
		}
		return next
	}
	h.fitting <- struct{}{}
	if next := give(); !strings.Contains(next, "refused=busy") || len(p.given) != 0 {
		t.Errorf("while another is made fit: on to %q, given %d", next, len(p.given))
	}
	<-h.fitting
	if next := give(); next != scansHref+"/"+seqID(9).String() || len(p.given) != 1 {
		t.Errorf("once the other is through: on to %q, given %d", next, len(p.given))
	}
	if len(h.fitting) != 0 {
		t.Error("the place was not given back")
	}
}

func TestThePageOfAScanShowsWhatWasNotedAndWhatWasNot(t *testing.T) {
	f := newFake()
	pending, done, failed, unread := seqID(1), seqID(2), seqID(3), seqID(4)
	asked := time.Date(2026, 11, 21, 1, 59, 0, 0, time.UTC)
	draft := seqID(50)
	day := date(2026, 11, 20)
	p := &pics{byID: map[uuid.UUID]usecase.Scan{
		pending: {ID: pending, Status: "pending", RequestedAt: asked},
		done: {
			ID: done, Status: "done", RequestedAt: asked, Model: "claude-sonnet-5-6", InputTokens: 1800, OutputTokens: 220, Remark: "第二筆 <b>金額</b> 看不清楚",
			Entries: []usecase.ScanEntry{
				{TransactionID: &draft, Day: &day, Amount: new(dec("1250.5")), Currency: "JPY", Account: "信用卡", Category: "飲食/午餐", Description: "池上便當 <script>"},
				{Skipped: "amount", Day: &day, Currency: "TWD", Account: "信用卡", Category: "飲食"},
				{Skipped: "account", Day: &day, Amount: new(dec("60")), Currency: "TWD", Category: "飲食", Description: "咖啡"},
				{Skipped: "something new", Description: "怪的"},
			},
		},
		failed: {ID: failed, Status: "failed", Failure: "busy", RequestedAt: asked, Entries: []usecase.ScanEntry{
			{TransactionID: &draft, Day: &day, Amount: new(dec("135")), Currency: "TWD", Account: "信用卡", Category: "飲食", Description: "便當"},
		}},
		unread: {ID: unread, Status: "failed", Failure: "unread", RequestedAt: asked},
	}}
	s := f.scanningSite(t, p)

	page := s.page(scansHref + "/" + pending.String())
	wantIn(t, page, `<meta http-equiv="refresh" content="5; url=/app/scans/`+pending.String()+`">`, `role="status"`, "AI 還在讀這張圖", "2026-11-21 09:59 給的。")
	wantNotIn(t, page, "記成草稿的", "剛才那張沒有收")

	page = s.page(scansHref + "/" + done.String())
	wantNotIn(t, page, `http-equiv="refresh"`, "<script>", "<b>金額</b>")
	wantIn(t, page, "AI 說：第二筆 &lt;b&gt;金額&lt;/b&gt; 看不清楚", "<h2>記成草稿的（1 筆）</h2>", "<h2>沒有記的（3 筆）</h2>",
		`<a href="/app/transactions/`+draft.String()+`">看這筆草稿</a>`, `<a class="button" href="/app/expenses/drafts">去確認或丟掉這些草稿</a>`,
		"這是 AI（claude-sonnet-5-6）從圖片讀出來的，可能讀錯", "1,800 個輸入 token、220 個輸出 token", `<a href="/app/scans/new">再給一張</a>`)
	rows := strings.Split(page, `<li class="card">`)[1:]
	if len(rows) != 4 {
		t.Fatalf("%d entries are shown, want 4", len(rows))
	}
	for i, want := range []string{
		"池上便當 <script> 1250.5 JPY 2026-11-20・信用卡・飲食/午餐 看這筆草稿",
		"（沒有讀到說明） — 2026-11-20・信用卡・飲食 金額讀不出來",
		"咖啡 60 TWD 2026-11-20・飲食 圖上看不出是用哪個帳戶付的",
		"怪的 — 沒有日期 沒有記成，原因在伺服器的 log 裡",
	} {
		row, _, _ := strings.Cut(rows[i], "</li>")
		if got := textOf(row); got != want {
			t.Errorf("entry %d reads %q, want %q", i, got, want)
		}
	}

	// One that failed says why, and still shows what was noted before it did.
	page = s.page(scansHref + "/" + failed.String())
	wantIn(t, page, `role="alert"`, "模型現在太忙", "<h2>記成草稿的（1 筆）</h2>", "便當")
	wantNotIn(t, page, "這是 AI（")
	wantIn(t, s.page(scansHref+"/"+unread.String()), "模型的回答讀不出來", "<h2>記成草稿的（0 筆）</h2>", "沒有。")

	for _, missing := range []string{seqID(99).String(), "not-an-id"} {
		if res := s.get(scansHref + "/" + missing); res.Code != http.StatusNotFound {
			t.Errorf("GET of %s = %d, want 404", missing, res.Code)
		}
	}
}

// shortcut sends the picture as a shortcut of the phone does: as the body, with the header
// of a program and none of a browser.
func (s *site) shortcut(picture []byte) response {
	s.t.Helper()
	req, err := http.NewRequestWithContext(s.t.Context(), http.MethodPost, shortcutHref, bytes.NewReader(picture))
	if err != nil {
		s.t.Fatal(err)
	}
	req.Host = "maxos.example.ts.net"
	req.Header.Set(webtest.Header, s.access.Token(s.t, "max@example.com"))
	req.Header.Set(webserver.SenderHeader, "shortcut")
	return s.do(req)
}

func TestAShortcutOfThePhoneGivesAPictureAndIsToldWhatWasNoted(t *testing.T) {
	wait, poll := shortcutWait, shortcutPoll
	shortcutWait, shortcutPoll = 200*time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() { shortcutWait, shortcutPoll = wait, poll })

	f := newFake()
	id, draft, day := seqID(9), seqID(50), date(2026, 12, 24)
	var many []usecase.ScanEntry
	for range 6 {
		many = append(many, usecase.ScanEntry{TransactionID: &draft, Day: &day, Amount: new(dec("60")), Currency: "TWD", Description: "咖啡"})
	}
	for name, tt := range map[string]struct {
		scan usecase.Scan
		code int
		want string
	}{
		"what was noted and what was not": {
			usecase.Scan{ID: id, Status: "done", Remark: "找零 65 不是支出", Entries: []usecase.ScanEntry{
				{TransactionID: &draft, Day: &day, Amount: new(dec("135")), Currency: "TWD", Account: "信用卡", Category: "飲食", Description: "測試小吃店 便當"},
				{Skipped: "account", Day: &day, Amount: new(dec("60")), Currency: "TWD", Description: "咖啡"},
				{Skipped: "amount"},
			}},
			http.StatusOK,
			"記了 1 筆草稿，確認之後才算數。\n・測試小吃店 便當 135 TWD\n沒有記的 2 筆：\n・咖啡 60 TWD：圖上看不出是用哪個帳戶付的\n・（沒有讀到說明）：金額讀不出來\nAI 說：找零 65 不是支出\nhttps://maxos.example.ts.net/app/scans/" + id.String() + "\n",
		},
		"more than a notification holds": {
			usecase.Scan{ID: id, Status: "done", Entries: many}, http.StatusOK,
			"記了 6 筆草稿，確認之後才算數。\n・咖啡 60 TWD\n・咖啡 60 TWD\n・咖啡 60 TWD\n・咖啡 60 TWD\n…還有 2 筆\nhttps://maxos.example.ts.net/app/scans/" + id.String() + "\n",
		},
		"nothing to note": {
			usecase.Scan{ID: id, Status: "done"}, http.StatusOK,
			"沒有記任何草稿。\nhttps://maxos.example.ts.net/app/scans/" + id.String() + "\n",
		},
		"a scan that failed": {
			usecase.Scan{ID: id, Status: "failed", Failure: "refused"}, http.StatusOK,
			"沒有讀完：模型拒絕讀這張圖。換一張再試。\nhttps://maxos.example.ts.net/app/scans/" + id.String() + "\n",
		},
		"one that takes longer than the phone waits": {
			usecase.Scan{ID: id, Status: "pending"}, http.StatusAccepted,
			"收到了，AI 還在讀。結果在這裡：\nhttps://maxos.example.ts.net/app/scans/" + id.String() + "\n",
		},
	} {
		p := &pics{next: id, byID: map[uuid.UUID]usecase.Scan{id: tt.scan}}
		res := f.scanningSite(t, p).shortcut(screenshot(t, 20, 20))
		if res.Code != tt.code || res.Body != tt.want {
			t.Errorf("%s: %d\n%s\nwant %d\n%s", name, res.Code, res.Body, tt.code, tt.want)
		}
		wantNoAvoidedWords(t, name, res.Body)
		// It is given as the form gives it: written anew, by the user, and on no account
		// when the address names none.
		if len(p.given) != 1 || p.given[0].MediaType != "image/jpeg" || p.given[0].Account != "" || p.given[0].Actor != "max@example.com" {
			t.Errorf("%s: given %d pictures: %+v", name, len(p.given), p.given)
		}
	}

	// A picture is read after it was taken: the answer is what it has come to by then,
	// and not what it was at the first look.
	shortcutWait = time.Minute
	p := &pics{next: id, stillFor: 3, byID: map[uuid.UUID]usecase.Scan{id: {ID: id, Status: "done", Entries: many[:1]}}}
	if res := f.scanningSite(t, p).shortcut(screenshot(t, 20, 20)); res.Code != http.StatusOK || !strings.HasPrefix(res.Body, "記了 1 筆草稿") || p.stillFor != 0 {
		t.Errorf("a scan that is done at the fourth look: %d %q", res.Code, res.Body)
	}
	// It is taken, and is being read, when looking for what came of it fails: the
	// answer says where the result will be, and does not say to give it again.
	p = &pics{next: id, stillFor: 1, lost: errors.New("the database is away")}
	if res := f.scanningSite(t, p).shortcut(screenshot(t, 20, 20)); res.Code != http.StatusAccepted || !strings.Contains(res.Body, "/app/scans/"+id.String()) || strings.Contains(res.Body, "database") {
		t.Errorf("a scan that cannot be looked for: %d %q", res.Code, res.Body)
	}
	shortcutWait = 200 * time.Millisecond

	// What is refused is said in the words of the page, and nothing is given.
	p = &pics{next: id, byID: map[uuid.UUID]usecase.Scan{}}
	s := f.scanningSite(t, p)
	for name, tt := range map[string]struct {
		sent []byte
		code int
		want string
	}{
		"nothing":       {nil, http.StatusBadRequest, scanRefused["none"]},
		"no picture":    {[]byte("%PDF-1.7 a statement"), http.StatusUnsupportedMediaType, scanRefused["kind"]},
		"one too long":  {screenshot(t, 300, 6000), http.StatusRequestEntityTooLarge, scanRefused["long"]},
		"one too large": {bytes.Repeat([]byte("p"), maxUpload+1), http.StatusRequestEntityTooLarge, "檔案太大了，這裡收不下。"},
	} {
		if res := s.shortcut(tt.sent); res.Code != tt.code || res.Body != tt.want+"\n" {
			t.Errorf("%s: %d %q, want %d %q", name, res.Code, res.Body, tt.code, tt.want)
		}
	}
	if len(p.given) != 0 {
		t.Errorf("after the refusals %d pictures were given", len(p.given))
	}
	p.refuses = model.ErrScanLimit
	if res := s.shortcut(screenshot(t, 20, 20)); res.Code != http.StatusTooManyRequests || res.Body != scanRefused["limit"]+"\n" {
		t.Errorf("over the limit of a day: %d %q", res.Code, res.Body)
	}
	p.refuses, p.already = nil, true
	if res := s.shortcut(screenshot(t, 20, 20)); res.Code != http.StatusConflict || !strings.HasPrefix(res.Body, scanRefused["busy"]) {
		t.Errorf("while another is read: %d %q", res.Code, res.Body)
	}

	// The account to fall back on is the one the address of the shortcut names.
	p = &pics{next: id, byID: map[uuid.UUID]usecase.Scan{id: {ID: id, Status: "done"}}}
	s = f.scanningSite(t, p)
	named, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, shortcutHref+"?account="+url.QueryEscape("信用卡"), bytes.NewReader(screenshot(t, 20, 20)))
	named.Header.Set(webtest.Header, s.access.Token(t, "max@example.com"))
	named.Header.Set(webserver.SenderHeader, "shortcut")
	if res := s.do(named); res.Code != http.StatusOK || len(p.given) != 1 || p.given[0].Account != "信用卡" {
		t.Errorf("with an account in the address: %d, given %+v", res.Code, p.given)
	}
	p.refuses = &usecase.UnknownNameError{What: "account", Name: "沒有的"}
	if res := s.shortcut(screenshot(t, 20, 20)); res.Code != http.StatusBadRequest || !strings.Contains(res.Body, "account=") {
		t.Errorf("with an account that is none: %d %q", res.Code, res.Body)
	}
	p.refuses = nil

	// A page cannot send it, nor one who is not the user; and where no model can be asked
	// the address is not there.
	req := s.access.Request(t, http.MethodPost, shortcutHref, "max@example.com")
	req.Header.Set(webserver.SenderHeader, "shortcut")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	if res := s.do(req); res.Code != http.StatusForbidden {
		t.Errorf("sent by a page: %d, want 403", res.Code)
	}
	if res := s.do(s.access.Request(t, http.MethodPost, shortcutHref, "max@example.com")); res.Code != http.StatusForbidden {
		t.Errorf("without the header of a program: %d, want 403", res.Code)
	}
	bare, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, shortcutHref, bytes.NewReader(screenshot(t, 20, 20)))
	bare.Header.Set(webserver.SenderHeader, "shortcut")
	if res := s.do(bare); res.Code == http.StatusOK || res.Code == http.StatusAccepted {
		t.Errorf("sent by nobody: %d", res.Code)
	}
	plain := f.writingSite(t, &notes{})
	req = plain.access.Request(t, http.MethodPost, shortcutHref, "max@example.com")
	req.Header.Set(webserver.SenderHeader, "shortcut")
	if res := plain.do(req); res.Code == http.StatusOK || res.Code == http.StatusAccepted {
		t.Errorf("where no model can be asked: %d", res.Code)
	}

	// The page that takes a picture says how the shortcut is made, with the address of
	// the host it was asked at.
	page := s.page(scanNewHref)
	wantIn(t, page, `<details class="ask-note" id="shortcut">`, "<summary>在 iPhone 上不用開這一頁：從分享選單直接送</summary>", "/app/scans/shortcut</code>", "<code>X-Maxos-Sender</code>", "圖上看不出帳戶的不記",
		`<form class="entry" method="get" action="/app/scans/new#shortcut" aria-label="捷徑的備用帳戶">`)
	// With an account chosen, the address names it, written as an address takes it, and
	// the steps are open; one that is none in use is not written into it.
	page = s.page(scanNewHref + "?for=" + url.QueryEscape("信用卡"))
	wantIn(t, page, `<details class="ask-note" id="shortcut" open>`, "/app/scans/shortcut?account=%E4%BF%A1%E7%94%A8%E5%8D%A1</code>", "上面的 URL 帶著「信用卡」")
	// Chosen back to none, or to one that is none in use, the steps stay open and the
	// address names none.
	for _, none := range []string{"", "舊存摺"} {
		page = s.page(scanNewHref + "?for=" + url.QueryEscape(none))
		wantIn(t, page, `<details class="ask-note" id="shortcut" open>`, "/app/scans/shortcut</code>")
		wantNotIn(t, page, "shortcut?account=")
	}
	// The account of one picture, which a form that was refused comes back with, is not
	// the account of the shortcut.
	page = s.page(scanNewHref + "?refused=kind&account=" + url.QueryEscape("信用卡"))
	wantIn(t, page, `<details class="ask-note" id="shortcut">`, "/app/scans/shortcut</code>")
	wantNotIn(t, page, "shortcut?account=")
}
