package cmd_test

import (
	"bytes"
	"image"
	_ "image/jpeg" // What is sent on is a JPEG.
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"go.uber.org/fx"

	catalogusecase "github.com/maxjkfc/maxos/app/catalog/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	financerate "github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
	"github.com/maxjkfc/maxos/cmd"
)

// givenPicture is the form with a picture, as the browser of the phone sends it through
// `tailscale serve`.
func givenPicture(t *testing.T, token string, picture []byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	_ = w.WriteField("token", token)
	_ = w.WriteField("account", "")
	part, err := w.CreateFormFile("picture", "receipt.png")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(picture)
	_ = w.Close()
	r := httptest.NewRequest("POST", "/app/scans", &body)
	r.Host, r.RemoteAddr = tailnetHost, "127.0.0.1:5000"
	r.Header.Set(loginHeader, ownerLogin)
	r.Header.Set("Content-Type", w.FormDataContentType())
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	return r
}

var scanPath = regexp.MustCompile(`^/app/scans/[0-9a-f-]{36}$`)

// A picture that is given on the pages of `view tailnet --record` is read by the model, and
// the expenses on it become drafts of the ledger, which the owner confirms where drafts are
// confirmed. The same picture again notes nothing twice. Without a model there is no such page.
func TestAPictureGivenOnThePagesBecomesDrafts(t *testing.T) {
	b := newBooks(t)
	if rec := served(recordPages(t, b), servedRequest("GET", "/app/scans/new")); rec.Code != http.StatusNotFound {
		t.Fatalf("the page without a model: %d, want 404", rec.Code)
	}
	model := &fakeModel{read: `{"entries": [
		{"kind": "expense", "date": "2026-11-13", "amount": "135", "currency": "TWD", "account": "國泰Cube 信用卡", "category": "飲食/午餐", "merchant": "池上便當", "description": "便當"},
		{"kind": "expense", "date": "2026-11-12", "amount": "60", "currency": "TWD", "account": "", "category": "飲食", "merchant": "", "description": "咖啡"},
		{"kind": "other", "date": "2026-11-10", "amount": "50000", "currency": "TWD", "account": "國泰Cube 信用卡", "category": "", "merchant": "", "description": "繳卡費"}
	], "remark": ""}`}
	pages, _ := pagesHandler(t, b.pool, fx.Options(
		cmd.TailnetRecordModule(tailnetOwner),
		fx.Provide(func() financerate.Source { return b.rates }),
		cmd.ModelModuleWith(model),
	))
	form := served(pages, servedRequest("GET", "/app/scans/new"))
	token := formToken.FindStringSubmatch(form.Body.String())
	if form.Code != http.StatusOK || token == nil || !strings.Contains(form.Body.String(), `<option value="國泰Cube 信用卡">`) {
		t.Fatalf("the page that takes a picture: %d\n%s", form.Code, form.Body)
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 30, 40))); err != nil {
		t.Fatal(err)
	}
	png := encoded.Bytes()

	// A form that does not come from the page gives nothing.
	if rec := served(pages, givenPicture(t, "not-the-token", png)); rec.Code != http.StatusForbidden {
		t.Errorf("a picture without the token: %d, want 403", rec.Code)
	}
	give := func() string {
		t.Helper()
		rec := served(pages, givenPicture(t, token[1], png))
		next := rec.Header().Get("Location")
		if rec.Code != http.StatusSeeOther || !scanPath.MatchString(next) {
			t.Fatalf("the form: %d to %q", rec.Code, next)
		}
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if body := served(pages, servedRequest("GET", next)).Body.String(); !strings.Contains(body, `http-equiv="refresh"`) {
				return body
			}
		}
		t.Fatal("the picture was never read")
		return ""
	}

	read := give()
	for _, want := range []string{"<h2>記成草稿的（1 筆）</h2>", "池上便當 便當", "<h2>沒有記的（2 筆）</h2>", "圖上看不出是用哪個帳戶付的", "不是支出", "這是 AI（claude-test）從圖片讀出來的"} {
		if !strings.Contains(read, want) {
			t.Errorf("the page of the scan lacks %q:\n%s", want, read)
		}
	}
	asked := model.questions()
	if len(asked) != 1 || asked[0].Picture == nil || asked[0].Picture.MediaType != "image/jpeg" || len(asked[0].Schema) == 0 {
		t.Fatalf("the model was asked %d times, with the picture or not", len(asked))
	}
	// The picture is sent written anew: the same picture, and nothing else of the file.
	if cfg, kind, err := image.DecodeConfig(bytes.NewReader(asked[0].Picture.Data)); err != nil || kind != "jpeg" || cfg.Width != 30 || cfg.Height != 40 {
		t.Errorf("the model was sent a %s of %dx%d, %v: want the picture as a JPEG of 30x40", kind, cfg.Width, cfg.Height, err)
	}
	for _, want := range []string{"今天是 2026-11-14。", "- 國泰Cube 信用卡（card）", "- 飲食/午餐\n", "TWD"} {
		if !strings.Contains(asked[0].Prompt, want) {
			t.Errorf("the model is not told %q:\n%s", want, asked[0].Prompt)
		}
	}
	if strings.Contains(asked[0].Prompt, ownerLogin) {
		t.Errorf("the model is told who gives the picture:\n%s", asked[0].Prompt)
	}

	// It is a draft like any that was noted: nothing counts until the owner confirms it.
	if n := b.count(`SELECT count(*) FROM fin_transaction WHERE status = 'draft'`); n != 1 {
		t.Fatalf("%d drafts, want the one", n)
	}
	if got := b.balances(); len(got) != 0 {
		t.Errorf("the accounts hold %v before anything is confirmed", got)
	}
	drafts := served(pages, servedRequest("GET", "/app/expenses/drafts")).Body.String()
	id := draftForm.FindStringSubmatch(drafts)
	if id == nil || !strings.Contains(drafts, "池上便當 便當") {
		t.Fatalf("the draft is not where drafts are confirmed:\n%s", drafts)
	}
	// What was read may be wrong: the draft can be changed there, as one that was typed.
	if !strings.Contains(drafts, `href="/app/expenses/new?kind=expense&amp;replaces=`+id[1]+`"`) && !strings.Contains(drafts, "replaces="+id[1]) {
		t.Errorf("the draft that was read off the picture cannot be changed on the page:\n%s", drafts)
	}
	if n := b.count(`SELECT count(*) FROM inbox_item WHERE source = 'web-scan' AND payload::text LIKE '%從圖片讀出%135%'`); n != 1 {
		t.Errorf("%d inbox items keep what was read off the picture, want 1", n)
	}

	// The same picture again: what it has is there already, as a draft.
	again := give()
	for _, want := range []string{"<h2>記成草稿的（0 筆）</h2>", "同一天、同帳戶、同金額的已經有一筆了"} {
		if !strings.Contains(again, want) {
			t.Errorf("the page of the second scan lacks %q:\n%s", want, again)
		}
	}
	if n := b.count(`SELECT count(*) FROM fin_transaction`); n != 1 {
		t.Errorf("%d transactions after the same picture twice, want 1", n)
	}

	// Confirmed where drafts are confirmed, it counts.
	if rec := served(pages, sentForm("/app/expenses/"+id[1]+"/confirm", map[string][]string{"token": {token[1]}})); rec.Code != http.StatusSeeOther {
		t.Fatalf("confirm: %d", rec.Code)
	}
	if got := b.balances(); !slices.Equal(got, []string{"國泰Cube 信用卡 -135 TWD"}) {
		t.Errorf("the accounts hold %v, want what was confirmed", got)
	}
	if n := b.count(`SELECT count(*) FROM fin_scan WHERE status = 'done' AND actor = $1`, ownerLogin); n != 2 {
		t.Errorf("%d scans are stored as done for the owner, want 2", n)
	}

	b.spend("50", map[string]any{"area": "旅遊", "no_project": true, "lines": []any{map[string]any{"category": "飲食/午餐", "amount": "50"}}})
	// What is found by a category is of it or of one under it.
	for category, want := range map[string]int{"飲食/午餐": 2, "飲食": 2, "娛樂": 0} {
		got, err := b.find.FindTransactions(t.Context(), usecase.FindTransactionsInput{Category: category})
		if err != nil || len(got.Transactions) != want {
			t.Errorf("%d transactions of %s, %v, want %d", len(got.Transactions), category, err, want)
		}
	}
	// The next lunch is of the area that the last one was given, and the form of the draft
	// changes it.
	model.read = `{"entries": [
		{"kind": "expense", "date": "2026-11-13", "amount": "90", "currency": "TWD", "account": "國泰Cube 信用卡", "category": "飲食/午餐", "merchant": "麵店", "description": "乾麵"}
	], "remark": ""}`
	give()
	drafts = served(pages, servedRequest("GET", "/app/expenses/drafts")).Body.String()
	if !strings.Contains(drafts, "麵店 乾麵") || !strings.Contains(drafts, "類別：飲食/午餐・領域：旅遊") {
		t.Fatalf("the draft does not have the area of the last lunch:\n%s", drafts)
	}
	id = draftForm.FindStringSubmatch(drafts)
	if form := served(pages, servedRequest("GET", "/app/expenses/new?replaces="+id[1])).Body.String(); !strings.Contains(form, `<option value="旅遊" selected>`) {
		t.Errorf("the form of the draft does not have its area:\n%s", form)
	}

	// On the day of the trip the area is that of the trip, whatever lunches are of.
	made(b.ledger.CreateArea.CreateArea(t.Context(), catalogusecase.CreateAreaInput{Name: "工作"}))
	for range 2 {
		b.spend("70", map[string]any{"area": "工作", "no_project": true})
	}
	model.read = `{"entries": [
		{"kind": "expense", "date": "2026-11-14", "amount": "91", "currency": "TWD", "account": "國泰Cube 信用卡", "category": "飲食/午餐", "merchant": "", "description": "旅途中"},
		{"kind": "expense", "date": "2026-11-12", "amount": "92", "currency": "TWD", "account": "國泰Cube 信用卡", "category": "飲食/午餐", "merchant": "", "description": "平常日"}
	], "remark": ""}`
	give()
	for _, d := range b.drafts() {
		if want := map[string]string{"2026-11-14": "旅遊", "2026-11-12": "工作"}[d.Date]; want != "" && d.Area != want {
			t.Errorf("the draft of %s has the area %q, want %q", d.Date, d.Area, want)
		}
	}
	if n := len(b.drafts()); n != 3 {
		t.Errorf("%d drafts wait, want 3", n)
	}
}
