package web

import (
	"bytes"
	"context"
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
}

func (p *pics) RequestScan(_ context.Context, in usecase.RequestScanInput) (usecase.RequestScanOutput, error) {
	p.given = append(p.given, in)
	return usecase.RequestScanOutput{ID: p.next, Already: p.already}, p.refuses
}

func (p *pics) GetScan(_ context.Context, id uuid.UUID) (usecase.Scan, error) {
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
		`<a href="/app/scans/new" aria-current="page">圖片記帳</a>`,
		`<form class="entry" method="post" action="/app/scans" enctype="multipart/form-data" aria-labelledby="scan-title">`,
		`<input type="file" name="picture" accept="image/jpeg,image/png,image/webp" required>`,
		`<option value="">不指定：看不出來的就不記</option>`, `<option value="信用卡">信用卡</option>`,
		// What is sent is said before it is sent.
		"把這張圖片送到 Anthropic 的 Claude API", "帳戶的名稱與種類、支出類別的名稱", "圖片不會存下來", "只會記成草稿",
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
	// What it is is told by its bytes, whatever the browser called the file.
	if len(p.given) != 1 || p.given[0].MediaType != "image/png" || !bytes.Equal(p.given[0].Picture, small) || p.given[0].Account != "信用卡" || p.given[0].Actor != "max@example.com" {
		t.Errorf("given %d pictures; the first as %s of %d bytes on %q by %q", len(p.given), p.given[0].MediaType, len(p.given[0].Picture), p.given[0].Account, p.given[0].Actor)
	}

	// A photograph that is larger than a model takes is made smaller before it is given.
	p = &pics{next: seqID(9)}
	large := screenshot(t, 1300, 1000)
	if len(large) <= usecase.MaxScanPicture {
		t.Fatalf("the large picture of the test has %d bytes, which is not large", len(large))
	}
	if res := f.scanningSite(t, p).give(large, ""); res.Code != http.StatusSeeOther || len(p.given) != 1 || p.given[0].MediaType != "image/jpeg" || len(p.given[0].Picture) > usecase.MaxScanPicture {
		t.Errorf("a picture of %d bytes: %d, given %d", len(large), res.Code, len(p.given))
	}

	// What is refused comes back to the form, which says why, and nothing is given.
	for name, tt := range map[string]struct {
		file    []byte
		refuses error
		why     string
		says    string
		reaches bool
	}{
		"no file":                 {nil, nil, "none", "沒有選圖片。", false},
		"an empty file":           {[]byte{}, nil, "none", "沒有選圖片。", false},
		"a PDF":                   {[]byte("%PDF-1.7"), nil, "kind", "不是讀得出來的圖片", false},
		"a HEIC photograph":       {[]byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic"), nil, "kind", "HEIC", false},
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
		`<a href="/app/transactions/`+draft.String()+`">看這筆草稿</a>`, `<a class="button" href="/app/expenses/new">到「記帳」頁確認或丟掉</a>`,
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
