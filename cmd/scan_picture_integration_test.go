package cmd_test

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"go.uber.org/fx"

	financerate "github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
	"github.com/maxjkfc/maxos/cmd"
)

// The picture that drafts were read off is shown with them, goes with a draft that is
// changed, and is deleted with the last that is confirmed or discarded; one that nothing was
// noted from is not kept. What each reading cost is on the page of the costs.
func TestThePictureOfADraftIsKeptUntilTheLastIsDealtWith(t *testing.T) {
	b := newBooks(t)
	model := &fakeModel{read: `{"entries": [
		{"kind": "expense", "date": "2026-11-13", "amount": "135", "currency": "TWD", "account": "國泰Cube 信用卡", "category": "飲食/午餐", "merchant": "池上便當", "description": "便當"},
		{"kind": "expense", "date": "2026-11-12", "amount": "60", "currency": "TWD", "account": "國泰Cube 信用卡", "category": "飲食/午餐", "merchant": "", "description": "咖啡"}
	], "remark": ""}`}
	pages, _ := pagesHandler(t, b.pool, fx.Options(
		cmd.TailnetRecordModule(tailnetOwner),
		fx.Provide(func() financerate.Source { return b.rates }),
		cmd.ModelModuleWith(model),
	))
	get := func(at string) string { return served(pages, servedRequest("GET", at)).Body.String() }
	token := formToken.FindStringSubmatch(get("/app/scans/new"))[1]
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 30, 40))); err != nil {
		t.Fatal(err)
	}
	give := func() string {
		t.Helper()
		next := served(pages, givenPicture(t, token, encoded.Bytes())).Header().Get("Location")
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if !strings.Contains(get(next), `http-equiv="refresh"`) {
				return next
			}
		}
		t.Fatal("the picture was never read")
		return ""
	}
	scan := give()
	shown := `<img src="` + scan + `/picture"`
	if !strings.Contains(get(scan), shown) || !strings.Contains(get(scan), "個輸出 token。") {
		t.Errorf("the page of the scan does not show the picture, or has a cost of a model of no price:\n%s", get(scan))
	}
	picture := served(pages, servedRequest("GET", scan+"/picture"))
	if cfg, kind, err := image.DecodeConfig(picture.Body); picture.Code != http.StatusOK || picture.Header().Get("Content-Type") != "image/jpeg" || picture.Header().Get("Cache-Control") != "no-store" ||
		err != nil || kind != "jpeg" || cfg.Width != 30 {
		t.Fatalf("the picture: %d, %v, %s, %v", picture.Code, picture.Header(), kind, err)
	}
	drafts := get("/app/expenses/drafts")
	if n := strings.Count(drafts, shown); n != 2 {
		t.Fatalf("%d drafts show the picture, want both:\n%s", n, drafts)
	}
	kept := func(want int, when string) {
		t.Helper()
		if n := b.count(`SELECT count(*) FROM fin_scan_picture`); n != want {
			t.Errorf("%d pictures are kept %s, want %d", n, when, want)
		}
		if n := b.count(`SELECT count(*) FROM fin_scan_draft`); want == 0 && n != 0 {
			t.Errorf("%d drafts point at a picture %s", n, when)
		}
	}

	// Changed, the new draft has the picture of the old.
	first := draftForm.FindStringSubmatch(drafts)[1]
	kept(1, "with two drafts")
	edit := get("/app/expenses/new?replaces=" + first)
	if !strings.Contains(edit, shown) {
		t.Errorf("the form of a draft does not show its picture:\n%s", edit)
	}
	rec := served(pages, sentForm("/app/expenses", url.Values{
		"token": {token}, "key": {formKey.FindStringSubmatch(edit)[1]}, "replaces": {first}, "amount": {"140"}, "currency": {"TWD"},
		"category": {"飲食/午餐"}, "account": {"國泰Cube 信用卡"}, "date": {"2026-11-13"}, "description": {"池上便當 大"},
	}))
	if next, err := url.Parse(rec.Header().Get("Location")); err != nil || next.Query().Get("done") != "replaced" {
		t.Fatalf("the change goes to %q", rec.Header().Get("Location"))
	}
	drafts = get("/app/expenses/drafts")
	ids := draftForm.FindAllStringSubmatch(drafts, -1)
	if n := strings.Count(drafts, shown); n != 2 || len(ids) < 2 {
		t.Fatalf("%d drafts show the picture after one was changed, want both", n)
	}

	// One is confirmed and the other discarded: only then does the picture go.
	act := func(id, what string) {
		t.Helper()
		if rec := served(pages, sentForm("/app/expenses/"+id+"/"+what, url.Values{"token": {token}})); rec.Code != http.StatusSeeOther {
			t.Fatalf("%s: %d\n%s", what, rec.Code, rec.Body)
		}
	}
	waiting := func() string {
		t.Helper()
		id := draftForm.FindStringSubmatch(get("/app/expenses/drafts"))
		if id == nil {
			t.Fatal("no draft waits")
		}
		return id[1]
	}
	act(waiting(), "confirm")
	kept(1, "while a draft waits")
	act(waiting(), "discard")
	kept(0, "once both are dealt with")
	if rec := served(pages, servedRequest("GET", scan+"/picture")); rec.Code != http.StatusNotFound {
		t.Errorf("the picture once it is deleted: %d, want 404", rec.Code)
	}
	if strings.Contains(get(scan), "/picture") {
		t.Error("the page of the scan still shows the picture")
	}

	// The other way round: the last one is confirmed.
	model.read = `{"entries": [{"kind": "expense", "date": "2026-11-10", "amount": "77", "currency": "TWD", "account": "國泰Cube 信用卡", "category": "飲食/午餐", "merchant": "", "description": "麵"}], "remark": ""}`
	second := give()
	kept(1, "with a draft")
	// Two moments that settle the last drafts do not see each other: what is left is not
	// shown, and goes the next time.
	if _, err := b.pool.Exec(t.Context(), `UPDATE fin_transaction SET status = 'confirmed', confirmed_at = now() WHERE id = $1`, waiting()); err != nil {
		t.Fatal(err)
	}
	kept(1, "that no draft waits for")
	if rec := served(pages, servedRequest("GET", second+"/picture")); rec.Code != http.StatusNotFound {
		t.Errorf("a picture whose drafts are dealt with: %d, want 404", rec.Code)
	}
	b.spend("5", nil)
	kept(0, "after the next that is confirmed")
	give() // Nothing new: it is there already.
	// It is deleted right after the scan is told as done.
	for deadline := time.Now().Add(10 * time.Second); b.count(`SELECT count(*) FROM fin_scan_picture`) != 0 && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
	}
	kept(0, "of a scan that noted nothing")

	// Three readings, of a model whose price is not known.
	costs := get("/app/costs")
	for _, want := range []string{"問了 3 次", "其中 3 次用的模型不知道單價", `<a href="` + scan + `">圖片記帳</a>`, "輸入 1,500、輸出 120 token", "不明 美元"} {
		if !strings.Contains(costs, want) {
			t.Errorf("the page of the costs lacks %q:\n%s", want, costs)
		}
	}
	if _, err := b.pool.Exec(t.Context(), `UPDATE fin_model_call SET cost_usd = 0.0042`); err != nil {
		t.Fatal(err)
	}
	if costs = get("/app/costs"); !strings.Contains(costs, `<span class="num">0.0126</span> 美元`) || strings.Contains(costs, "不知道單價") {
		t.Errorf("the page of the costs does not add them up:\n%s", costs)
	}
	if body := get(scan); !strings.Contains(body, "照公告價約 0.0042 美元。") {
		t.Errorf("the page of the scan does not say what it cost:\n%s", body)
	}
}
