package webserver_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/maxjkfc/maxos/pkg/webserver"
)

var templates = fstest.MapFS{
	"t/hello.gohtml":   {Data: []byte(`{{define "content"}}<p id="greeting">{{.Data}}</p>{{template "badge" "from the shared file"}}{{end}}`)},
	"t/_shared.gohtml": {Data: []byte(`{{define "badge"}}<span class="badge">{{.}}</span>{{end}}`)},
}

// logBuffer collects what the pages log.
type logBuffer struct{ bytes.Buffer }

func (b *logBuffer) logger() *slog.Logger {
	return slog.New(slog.NewTextHandler(b, nil))
}

// tokenGuard lets a request through when it carries the header X-Token: ok, the way
// the Access verifier lets one through with a token. What it refuses is answered the
// way the verifier answers.
func tokenGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Token") != "ok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func user(*http.Request) (webserver.User, bool) {
	return webserver.User{Name: "max@example.com"}, true
}

// build makes the pages of one registrar that serves what handlers says.
func build(t *testing.T, logs *logBuffer, register func(site *webserver.Site)) *webserver.Pages {
	t.Helper()
	pages, err := webserver.NewRegistry(logs.logger(), []webserver.Registrar{register}).Pages(user, tokenGuard)
	if err != nil {
		t.Fatalf("Pages: %v", err)
	}
	return pages
}

func standard(site *webserver.Site) {
	site.Templates(templates, "t/*.gohtml")
	site.Nav(webserver.NavItem{Order: 20, Key: "second", Label: "第二頁", Href: "/app/second"})
	site.Nav(webserver.NavItem{Order: 10, Key: "hello", Label: "你好", Href: "/app/"})
	site.Get("/app/{$}", func(*http.Request) (webserver.Page, error) {
		return webserver.Page{Name: "hello", Title: "問候", Nav: "hello", Data: "哈囉 <b>world</b>"}, nil
	})
	site.Get("/app/items/{id}", func(r *http.Request) (webserver.Page, error) {
		switch id := r.PathValue("id"); id {
		case "missing":
			return webserver.Page{}, webserver.NotFound("沒有 " + id + " 這個項目")
		case "bad":
			return webserver.Page{}, webserver.BadRequest("參數有誤：<script>alert(1)</script>")
		case "boom":
			return webserver.Page{}, errors.New("connection to db-secret-host refused")
		default:
			return webserver.Page{Name: "hello", Title: id, Data: id}, nil
		}
	})
}

func do(h http.Handler, method, target string, signedIn bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	if signedIn {
		req.Header.Set("X-Token", "ok")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func body(rec *httptest.ResponseRecorder) string {
	b, _ := io.ReadAll(rec.Result().Body)
	return string(b)
}

// wantSecure checks the headers of a response of the pages.
func wantSecure(t *testing.T, what string, rec *httptest.ResponseRecorder) {
	t.Helper()
	want := map[string]string{
		"X-Content-Type-Options": "nosniff",
		"Referrer-Policy":        "no-referrer",
		"Cache-Control":          "no-store",
		"X-Frame-Options":        "DENY",
	}
	for name, value := range want {
		if got := rec.Header().Get(name); got != value {
			t.Errorf("%s: %s = %q, want %q", what, name, got, value)
		}
	}
	csp := rec.Header().Get("Content-Security-Policy")
	for _, directive := range []string{"default-src 'self'", "script-src 'none'", "frame-ancestors 'none'"} {
		if !strings.Contains(csp, directive) {
			t.Errorf("%s: Content-Security-Policy = %q, want %q in it", what, csp, directive)
		}
	}
	if strings.Contains(csp, "unsafe-inline") || strings.Contains(csp, "http") {
		t.Errorf("%s: Content-Security-Policy = %q lets in something that is not the site", what, csp)
	}
}

// The column at the side is folded by a link, for the browser that followed it and until
// it follows the other: the link comes back to the page it was on, and to no place that
// is not of the site.
func TestTheColumnAtTheSideIsFoldedByALinkAndStaysSo(t *testing.T) {
	pages := build(t, &logBuffer{}, standard)
	open := body(do(pages, http.MethodGet, "/app/items/1?a=1", true))
	if !strings.Contains(open, "<body>") || !strings.Contains(open, `<a class="side-fold" href="/app/side?back=%2Fapp%2Fitems%2F1%3Fa%3D1&amp;to=folded">`) || !strings.Contains(open, "收合選單</a>") || strings.Contains(open, "<li title=") {
		t.Fatalf("a page that was not folded has no link that folds it and comes back:\n%s", open)
	}

	rec := do(pages, http.MethodGet, "/app/side?back=%2Fapp%2Fitems%2F1%3Fa%3D1&to=folded", true)
	cookie := rec.Header().Get("Set-Cookie")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/app/items/1?a=1" {
		t.Errorf("folding = %d to %q, want 303 back to the page", rec.Code, rec.Header().Get("Location"))
	}
	for _, part := range []string{"maxos_side=folded", "Path=/app", "Max-Age=31536000", "HttpOnly", "Secure", "SameSite=Lax"} {
		if !strings.Contains(cookie, part) {
			t.Errorf("Set-Cookie = %q, lacks %q", cookie, part)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/app/", nil)
	req.Header.Set("X-Token", "ok")
	req.AddCookie(&http.Cookie{Name: "maxos_side", Value: "folded"})
	kept := httptest.NewRecorder()
	pages.ServeHTTP(kept, req)
	// Folded, the names are not shown: each entry, and the link that opens the column,
	// says its name when it is pointed at.
	if page := body(kept); !strings.Contains(page, `<body class="folded">`) || !strings.Contains(page, `href="/app/side?back=%2Fapp%2F&amp;to=open" title="展開選單">`) || !strings.Contains(page, "展開選單</a>") ||
		!strings.Contains(page, `<li title="你好"><a href="/app/"`) || !strings.Contains(page, `<li title="第二頁"><a href="/app/second"`) {
		t.Errorf("the browser that folded it does not get it folded, with the link that opens it:\n%s", page)
	}
	if c := do(pages, http.MethodGet, "/app/side?back=%2Fapp%2F&to=open", true).Header().Get("Set-Cookie"); !strings.Contains(c, "maxos_side=;") || !strings.Contains(c, "Max-Age=0") {
		t.Errorf("opening it sets %q, want the cookie taken away", c)
	}

	for _, back := range []string{
		"", "https://evil.example/app/", "//evil.example/app/", "/other", "/app", "/app/side?back=%2Fapp%2F&to=folded", "/app/\\evil",
		// What a redirect would resolve to a place that is not a page, or to the fold again.
		"/app/../other", "/app/..//evil.example", "/app/./side", "/app//side?to=folded", "/app/items/../../other", "app/", "/app/%zz",
		"/app/#/../../other", "/app/#/../side?to=open", "/app/%2e%2e/other", "/app/items/.",
	} {
		target := "/app/side?" + url.Values{"back": {back}, "to": {"folded"}}.Encode()
		if got := do(pages, http.MethodGet, target, true).Header().Get("Location"); got != "/app/" {
			t.Errorf("back=%q goes to %q, want the first page of the site", back, got)
		}
	}
	// A page that refuses what it was asked with carries none of it in the link, the path
	// no more than the rest, and no link carries an address of any length.
	for _, target := range []string{"/app/items/bad?x=marker", "/app/marker-of-no-page", "/app/?x=marker" + strings.Repeat("a", 600)} {
		if page := body(do(pages, http.MethodGet, target, true)); strings.Contains(page, "marker") || !strings.Contains(page, `href="/app/side?back=%2Fapp%2F&amp;to=folded"`) {
			t.Errorf("GET %.40s: the link does not lead to the first page, or the page carries what it was asked with:\n%s", target, page)
		}
	}
	if long := body(do(pages, http.MethodGet, "/app/items/"+strings.Repeat("a", 600), true)); !strings.Contains(long, `href="/app/side?back=%2Fapp%2F&amp;to=folded"`) {
		t.Errorf("a long path is carried in the link:\n%s", long)
	}
	if rec := do(pages, http.MethodGet, "/app/side?to=folded", false); rec.Code != http.StatusUnauthorized || rec.Header().Get("Set-Cookie") != "" {
		t.Errorf("without signing in: %d, Set-Cookie %q", rec.Code, rec.Header().Get("Set-Cookie"))
	}
}

// The entries past the first few are in a box of their own, which a button opens on a
// narrow screen: all of them are links of the page still, in their order, those of one
// group together under its heading, and the button says when the current page is one of
// those it opens.
func TestTheNavigationPastTheFirstEntriesIsOpenedFromAButton(t *testing.T) {
	many := func(site *webserver.Site) {
		standard(site)
		for i := range 5 {
			key := "more" + string(rune('0'+i))
			site.Nav(webserver.NavItem{Order: 30 + i, Key: key, Label: key, Href: "/app/" + key})
		}
		// Two of a group, with one of another between them by the order, and a tab that
		// names a group, which a tab is not under.
		site.Nav(webserver.NavItem{Order: 29, Key: "tab", Label: "tab", Href: "/app/tab", Group: "報表"})
		site.Nav(webserver.NavItem{Order: 40, Key: "a1", Label: "a1", Href: "/app/a1", Group: "報表"})
		site.Nav(webserver.NavItem{Order: 41, Key: "b1", Label: "b1", Href: "/app/b1", Group: "規則"})
		site.Nav(webserver.NavItem{Order: 42, Key: "a2", Label: "a2", Href: "/app/a2", Group: "報表"})
		site.Get("/app/more4", func(*http.Request) (webserver.Page, error) {
			return webserver.Page{Name: "hello", Title: "後面的", Nav: "more4", Data: ""}, nil
		})
	}
	pages := build(t, &logBuffer{}, many)
	first := strings.SplitN(body(do(pages, http.MethodGet, "/app/", true)), `<div class="nav-more-list" id="nav-more" popover>`, 2)
	if len(first) != 2 {
		t.Fatalf("eleven entries have no box that a button opens:\n%s", first[0])
	}
	// Five in the row (the two, tab, more0 and more1), the button after them, and the six
	// that are left in its box.
	if strings.Count(first[0], "<li><a ") != 5 || !strings.Contains(first[0], `>tab</a>`) || !strings.Contains(first[0], `<button type="button" popovertarget="nav-more" aria-controls="nav-more"><svg class="nav-icon" aria-hidden="true" focusable="false"><use href="#i-grid"/></svg>更多</button>`) ||
		strings.Count(first[1], "<li><a ") != 6 || strings.Index(first[1], "more3") > strings.Index(first[1], "more4") {
		t.Errorf("the entries are not five and then six behind the button:\n%s%s", first[0], first[1])
	}
	// Those that name no group are first and have no heading; then each group once, where
	// its first entry is, with all of its entries.
	groups := strings.Split(first[1], `<div class="nav-group"`)[1:]
	if len(groups) != 3 {
		t.Fatalf("%d groups behind the button, want those of no group, 報表 and 規則:\n%s", len(groups), first[1])
	}
	for i, want := range []struct {
		heading string
		entries []string
	}{
		{"", []string{"more2", "more3", "more4"}},
		{`<div class="nav-group" role="group" aria-labelledby="nav-group-1">` + "\n" + `<p class="nav-group-name" id="nav-group-1">報表</p>`, []string{"a1", "a2"}},
		{`<div class="nav-group" role="group" aria-labelledby="nav-group-2">` + "\n" + `<p class="nav-group-name" id="nav-group-2">規則</p>`, []string{"b1"}},
	} {
		group := `<div class="nav-group"` + groups[i]
		if want.heading == "" && strings.Contains(group, "nav-group-name") || !strings.Contains(group, want.heading) || strings.Count(group, "<li><a ") != len(want.entries) {
			t.Errorf("group %d is not %q with %q:\n%s", i, want.heading, want.entries, group)
		}
		for _, entry := range want.entries {
			if !strings.Contains(group, ">"+entry+"</a>") {
				t.Errorf("group %d lacks %s:\n%s", i, entry, group)
			}
		}
	}
	last := body(do(pages, http.MethodGet, "/app/more4", true))
	for _, want := range []string{`<button type="button" aria-current="true" popovertarget="nav-more"`, `<a href="/app/more4" aria-current="page">more4</a>`} {
		if !strings.Contains(last, want) {
			t.Errorf("a page behind the button lacks %s:\n%s", want, last)
		}
	}
	// Few entries have no button.
	if html := body(do(build(t, &logBuffer{}, standard), http.MethodGet, "/app/", true)); strings.Contains(html, "nav-more") {
		t.Errorf("two entries have a button for more:\n%s", html)
	}
}

func TestPageIsRenderedInTheLayout(t *testing.T) {
	pages := build(t, &logBuffer{}, standard)
	rec := do(pages, http.MethodGet, "/app/", true)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Errorf("Content-Type = %q", got)
	}
	wantSecure(t, "page", rec)
	html := body(rec)
	for _, want := range []string{
		`<html lang="zh-Hant">`,
		`<title>問候・maxos</title>`,
		`<h1>問候</h1>`,
		`href="/app/static/app.css?v=`,
		`<strong>max@example.com</strong>`,
		// The data of the page is escaped, and the file shared by the pages is there.
		`<p id="greeting">哈囉 &lt;b&gt;world&lt;/b&gt;</p>`,
		`<span class="badge">from the shared file</span>`,
		// The navigation is by order, not by registration, and marks the current page.
		`<a href="/app/" aria-current="page">你好</a>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("page lacks %q:\n%s", want, html)
		}
	}
	if strings.Index(html, "你好") > strings.Index(html, "第二頁") {
		t.Errorf("navigation is not in the order of its entries:\n%s", html)
	}
	if strings.Contains(html, `<a href="/app/second" aria-current`) {
		t.Errorf("a page that is not the current one is marked as current:\n%s", html)
	}
	if strings.Contains(html, "<script") {
		t.Errorf("a page has a script in it:\n%s", html)
	}
}

func TestHeadHasNoBody(t *testing.T) {
	rec := do(build(t, &logBuffer{}, standard), http.MethodHead, "/app/", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	wantSecure(t, "HEAD", rec)
}

func TestErrorsAreShownAsPages(t *testing.T) {
	logs := &logBuffer{}
	pages := build(t, logs, standard)
	tests := []struct {
		name, path   string
		wantStatus   int
		wantInBody   []string
		wantNotInLog string
	}{
		{"not found", "/app/items/missing", http.StatusNotFound, []string{"找不到", "沒有 missing 這個項目", "狀態碼 404"}, ""},
		{"bad request escapes the message", "/app/items/bad", http.StatusBadRequest, []string{"網址或參數有誤", "&lt;script&gt;alert(1)&lt;/script&gt;"}, ""},
		{"unknown path", "/app/nowhere/at/all", http.StatusNotFound, []string{"找不到這個頁面。"}, ""},
		{"unknown path under static", "/app/static/other.css", http.StatusNotFound, []string{"找不到這個頁面。"}, ""},
		{"failure says nothing of the cause", "/app/items/boom", http.StatusInternalServerError, []string{"伺服器發生錯誤"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(pages, http.MethodGet, tt.path, true)
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			wantSecure(t, tt.name, rec)
			html := body(rec)
			for _, want := range tt.wantInBody {
				if !strings.Contains(html, want) {
					t.Errorf("page lacks %q:\n%s", want, html)
				}
			}
			if strings.Contains(html, "<script>alert(1)") || strings.Contains(html, "db-secret-host") {
				t.Errorf("page shows what it must not:\n%s", html)
			}
			if !strings.Contains(html, "<nav") {
				t.Errorf("an error is not shown in the layout:\n%s", html)
			}
		})
	}
	if !strings.Contains(logs.String(), "db-secret-host") {
		t.Errorf("the cause of the 500 is not logged: %q", logs.String())
	}
	if strings.Count(logs.String(), "level=ERROR") != 1 {
		t.Errorf("only the failure is an error of the log, got:\n%s", logs.String())
	}
}

func TestOnlyReadingMethodsAreServed(t *testing.T) {
	pages := build(t, &logBuffer{}, standard)
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions, http.MethodTrace, "PROPFIND"} {
		for _, path := range []string{"/app/", "/app/items/1", "/app/nowhere", "/app/static/app.css", "/app"} {
			t.Run(method+" "+path, func(t *testing.T) {
				rec := do(pages, method, path, true)
				if rec.Code != http.StatusMethodNotAllowed {
					t.Fatalf("status = %d, want 405", rec.Code)
				}
				if got := rec.Header().Get("Allow"); got != "GET, HEAD" {
					t.Errorf("Allow = %q, want GET, HEAD", got)
				}
				wantSecure(t, "405", rec)
			})
		}
	}
}

func TestNothingIsServedWithoutTheGuardLettingItThrough(t *testing.T) {
	called := false
	pages := build(t, &logBuffer{}, func(site *webserver.Site) {
		site.Templates(templates, "t/*.gohtml")
		site.Get("/app/{$}", func(*http.Request) (webserver.Page, error) {
			called = true
			return webserver.Page{Name: "hello", Title: "x"}, nil
		})
	})
	for _, route := range pages.Routes() {
		for _, method := range []string{route.Method, http.MethodPost} {
			t.Run(method+" "+route.Pattern, func(t *testing.T) {
				rec := do(pages, method, strings.ReplaceAll(route.Pattern, "{$}", ""), false)
				if rec.Code != http.StatusUnauthorized {
					t.Fatalf("status = %d, want 401 for a request without a token", rec.Code)
				}
				if body(rec) != "unauthorized\n" {
					t.Errorf("body = %q, want the guard's own refusal", body(rec))
				}
				// The refusal of the guard carries the headers too.
				wantSecure(t, "401", rec)
			})
		}
	}
	for _, path := range []string{"/app/nowhere", "/app/static/app.css", "/app"} {
		if rec := do(pages, http.MethodGet, path, false); rec.Code != http.StatusUnauthorized {
			t.Errorf("GET %s without a token: status = %d, want 401", path, rec.Code)
		}
	}
	if called {
		t.Error("a handler ran for a request the guard refused")
	}
}

func TestARequestTheGuardLetsThroughWithoutAUserIsRefused(t *testing.T) {
	called := false
	pages, err := webserver.NewRegistry(slog.New(slog.DiscardHandler), []webserver.Registrar{func(site *webserver.Site) {
		site.Templates(templates, "t/*.gohtml")
		site.Get("/app/{$}", func(*http.Request) (webserver.Page, error) {
			called = true
			return webserver.Page{Name: "hello", Title: "x"}, nil
		})
	}}).Pages(func(*http.Request) (webserver.User, bool) { return webserver.User{}, false }, tokenGuard)
	if err != nil {
		t.Fatal(err)
	}
	rec := do(pages, http.MethodGet, "/app/", true)
	if rec.Code != http.StatusUnauthorized || called {
		t.Errorf("status = %d, handler called = %v: want 401 and no handler", rec.Code, called)
	}
}

// A page that waits loads itself again, to itself or to another page of the site, and to
// nowhere else; a page that does not wait has no such thing.
func TestAPageThatWaitsLoadsItselfAgain(t *testing.T) {
	pages := build(t, &logBuffer{}, func(site *webserver.Site) {
		site.Templates(templates, "t/*.gohtml")
		for path, page := range map[string]webserver.Page{
			"/app/still":   {Refresh: 0},
			"/app/waits":   {Refresh: 5},
			"/app/goes":    {Refresh: 5, RefreshTo: "/app/waits?a=1&b=<2>"},
			"/app/strays":  {Refresh: 5, RefreshTo: "https://example.com/app/"},
			"/app/nowhere": {RefreshTo: "/app/waits"},
		} {
			page.Name, page.Title = "hello", "x"
			site.Get(path, func(*http.Request) (webserver.Page, error) { return page, nil })
		}
	})
	for path, want := range map[string]string{
		"/app/still":   "",
		"/app/waits":   `<meta http-equiv="refresh" content="5">`,
		"/app/goes":    `<meta http-equiv="refresh" content="5; url=/app/waits?a=1&amp;b=&lt;2&gt;">`,
		"/app/strays":  `<meta http-equiv="refresh" content="5">`,
		"/app/nowhere": "",
	} {
		body := do(pages, http.MethodGet, path, true).Body.String()
		if want == "" && strings.Contains(body, "http-equiv") || !strings.Contains(body, want) {
			t.Errorf("%s: want %q in the head:\n%s", path, want, body)
		}
	}
}

func TestHandlersKnowTheUser(t *testing.T) {
	var got webserver.User
	var ok bool
	pages := build(t, &logBuffer{}, func(site *webserver.Site) {
		site.Templates(templates, "t/*.gohtml")
		site.Get("/app/{$}", func(r *http.Request) (webserver.Page, error) {
			got, ok = webserver.UserFrom(r.Context())
			return webserver.Page{Name: "hello", Title: "x"}, nil
		})
	})
	do(pages, http.MethodGet, "/app/", true)
	if !ok || got.Name != "max@example.com" {
		t.Errorf("UserFrom = %+v, %v", got, ok)
	}
}

func TestTheServerRoutes(t *testing.T) {
	pages := build(t, &logBuffer{}, standard)

	css := do(pages, http.MethodGet, "/app/static/app.css", true)
	if css.Code != http.StatusOK || !strings.HasPrefix(css.Header().Get("Content-Type"), "text/css") {
		t.Fatalf("stylesheet: status %d, type %q", css.Code, css.Header().Get("Content-Type"))
	}
	if got := css.Header().Get("Cache-Control"); got != "private, no-cache" {
		t.Errorf("stylesheet without a version: Cache-Control = %q", got)
	}
	if !strings.Contains(body(css), "prefers-color-scheme") {
		t.Error("the stylesheet is not the stylesheet of the pages")
	}

	// What a device installs the pages as an app from: a manifest that names icons that are served.
	manifest := do(pages, http.MethodGet, "/app/static/manifest.webmanifest", true)
	wantSecure(t, "manifest", manifest)
	var app struct {
		StartURL string `json:"start_url"`
		Display  string `json:"display"`
		Icons    []struct{ Src, Sizes string }
	}
	if err := json.Unmarshal(manifest.Body.Bytes(), &app); err != nil {
		t.Fatalf("manifest: %v", err)
	}
	if app.StartURL != "/app/" || app.Display != "standalone" || len(app.Icons) == 0 {
		t.Errorf("manifest = %+v", app)
	}
	for _, icon := range append(app.Icons, struct{ Src, Sizes string }{Src: "/app/static/icon-180.png", Sizes: "180x180"}) {
		rec := do(pages, http.MethodGet, icon.Src, true)
		size, _, _ := strings.Cut(icon.Sizes, "x")
		cfg, err := png.DecodeConfig(rec.Body)
		if rec.Code != http.StatusOK || err != nil || strconv.Itoa(cfg.Width) != size || cfg.Width != cfg.Height {
			t.Errorf("icon %s: status %d, %dx%d, %v", icon.Src, rec.Code, cfg.Width, cfg.Height, err)
		}
	}

	redirect := do(pages, http.MethodGet, "/app", true)
	if redirect.Code != http.StatusMovedPermanently || redirect.Header().Get("Location") != "/app/" {
		t.Errorf("/app: status %d to %q, want 301 to /app/", redirect.Code, redirect.Header().Get("Location"))
	}
	wantSecure(t, "redirect", redirect)

	var patterns []string
	for _, route := range pages.Routes() {
		patterns = append(patterns, route.Method+" "+route.Pattern)
	}
	for _, want := range []string{"GET /app/{$}", "GET /app/items/{id}", "GET /app/static/app.css", "GET /app", "GET /app/"} {
		found := false
		for _, p := range patterns {
			found = found || p == want
		}
		if !found {
			t.Errorf("Routes() = %v, lacks %q", patterns, want)
		}
	}
}

func TestPagesNeedAGuardAndAUser(t *testing.T) {
	registry := webserver.NewRegistry(slog.New(slog.DiscardHandler), nil)
	if _, err := registry.Pages(user, nil); err == nil {
		t.Error("Pages without a guard succeeded: they would be served to anyone")
	}
	if _, err := registry.Pages(nil, tokenGuard); err == nil {
		t.Error("Pages without a user function succeeded")
	}
}

func TestWhatCannotBeServedFailsTheBuild(t *testing.T) {
	handler := func(*http.Request) (webserver.Page, error) { return webserver.Page{}, nil }
	tests := []struct {
		name     string
		register func(site *webserver.Site)
	}{
		{"a template that does not parse", func(site *webserver.Site) {
			site.Templates(fstest.MapFS{"bad/x.gohtml": {Data: []byte(`{{define "content"}}{{.Data.}}{{end}}`)}}, "bad/*.gohtml")
		}},
		{"no template at all", func(site *webserver.Site) { site.Templates(templates, "nothing/*.gohtml") }},
		{"two pages of one name", func(site *webserver.Site) {
			site.Templates(templates, "t/*.gohtml")
			site.Templates(templates, "t/*.gohtml")
		}},
		{"a route outside the prefix", func(site *webserver.Site) { site.Get("/elsewhere", handler) }},
		{"a route that clashes with another", func(site *webserver.Site) {
			site.Get("/app/x", handler)
			site.Get("/app/x", handler)
		}},
		{"an entry of the navigation outside the prefix", func(site *webserver.Site) {
			site.Nav(webserver.NavItem{Key: "k", Label: "L", Href: "https://example.com/"})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := webserver.NewRegistry(slog.New(slog.DiscardHandler), []webserver.Registrar{tt.register}).Pages(user, tokenGuard)
			if err == nil {
				t.Fatal("Pages succeeded")
			}
		})
	}
}

func TestAHandlerThatNamesNoPageIsAServerError(t *testing.T) {
	logs := &logBuffer{}
	pages := build(t, logs, func(site *webserver.Site) {
		site.Get("/app/{$}", func(*http.Request) (webserver.Page, error) { return webserver.Page{Name: "nope", Title: "x"}, nil })
	})
	rec := do(pages, http.MethodGet, "/app/", true)
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
	if !strings.Contains(logs.String(), "nope") {
		t.Errorf("the page that is not registered is not logged: %q", logs.String())
	}
}

func TestATemplateThatFailsHalfWayGivesNoHalfPage(t *testing.T) {
	broken := fstest.MapFS{"b/broken.gohtml": {Data: []byte(`{{define "content"}}<p>before</p>{{.Data.Missing.Deeper}}<p>after</p>{{end}}`)}}
	logs := &logBuffer{}
	pages := build(t, logs, func(site *webserver.Site) {
		site.Templates(broken, "b/*.gohtml")
		site.Get("/app/{$}", func(*http.Request) (webserver.Page, error) {
			return webserver.Page{Name: "broken", Title: "x", Data: struct{}{}}, nil
		})
	})
	rec := do(pages, http.MethodGet, "/app/", true)
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
	if strings.Contains(body(rec), "before") {
		t.Errorf("a page that failed half way was written in part: %q", body(rec))
	}
}

func TestAnErrorFromAHandlerIsWrapped(t *testing.T) {
	// A handler may wrap an *Error with what it was doing; the page is still its.
	pages := build(t, &logBuffer{}, func(site *webserver.Site) {
		site.Get("/app/{$}", func(*http.Request) (webserver.Page, error) {
			return webserver.Page{}, errors.Join(errors.New("while reading"), webserver.NotFound("沒有這個"))
		})
	})
	if rec := do(pages, http.MethodGet, "/app/", true); rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}
