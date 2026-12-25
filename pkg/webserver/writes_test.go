package webserver_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/maxjkfc/maxos/pkg/webserver"
)

var formTemplates = fstest.MapFS{
	"t/form.gohtml": {Data: []byte(`{{define "content"}}<form method="post" action="/app/things"><input name="token" value="{{.Token}}"></form>{{end}}`)},
}

var formKey = bytes.Repeat([]byte{1}, 32)

// writing makes pages with one form, whose action remembers what it was sent in got and
// goes on to next.
func writing(t *testing.T, got *[]string, next string) *webserver.Pages {
	t.Helper()
	pages, err := webserver.NewRegistry((&logBuffer{}).logger(), []webserver.Registrar{func(site *webserver.Site) {
		site.Templates(formTemplates, "t/*.gohtml")
		site.Get("/app/{$}", func(*http.Request) (webserver.Page, error) {
			return webserver.Page{Name: "form", Title: "表單"}, nil
		})
		site.Post("/app/things", func(r *http.Request) (string, error) {
			if r.PostForm.Get("name") == "refused" {
				return "", webserver.BadRequest("不行")
			}
			*got = append(*got, r.PostForm.Get("name"))
			return next, nil
		})
	}}).PagesThatWrite(user, tokenGuard, formKey)
	if err != nil {
		t.Fatalf("PagesThatWrite: %v", err)
	}
	return pages
}

func tokenOf(t *testing.T, pages http.Handler) string {
	t.Helper()
	m := regexp.MustCompile(`name="token" value="([^"]+)"`).FindStringSubmatch(body(do(pages, "GET", "/app/", true)))
	if m == nil {
		t.Fatal("the page has no token in its form")
	}
	return m[1]
}

func send(pages http.Handler, path string, form url.Values, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	req.Host = "maxos.example"
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Token", "ok")
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	rec := httptest.NewRecorder()
	pages.ServeHTTP(rec, req)
	return rec
}

func TestAFormIsDoneOnlyForAPageOfThisSiteWithItsToken(t *testing.T) {
	var got []string
	pages := writing(t, &got, "/app/?done=1")
	token := tokenOf(t, pages)
	sameOrigin := map[string]string{"Sec-Fetch-Site": "same-origin"}

	rec := send(pages, "/app/things", url.Values{"token": {token}, "name": {"first"}}, sameOrigin)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/app/?done=1" {
		t.Fatalf("a form of the page: %d to %q, want 303 to the page the action names", rec.Code, rec.Header().Get("Location"))
	}
	wantSecure(t, "the answer to a form", rec)
	if len(got) != 1 {
		t.Fatalf("the action was done for %v, want the one form", got)
	}
	// A last digit that is another one, whatever it was.
	changed := token[:len(token)-1] + "0"
	if changed == token {
		changed = token[:len(token)-1] + "1"
	}

	for _, tt := range []struct {
		name    string
		form    url.Values
		headers map[string]string
	}{
		{"from another site", url.Values{"token": {token}}, map[string]string{"Sec-Fetch-Site": "cross-site"}},
		{"from a site beside this one", url.Values{"token": {token}}, map[string]string{"Sec-Fetch-Site": "same-site"}},
		{"typed into the address bar", url.Values{"token": {token}}, map[string]string{"Sec-Fetch-Site": "none"}},
		{"from another site, which the Origin of this one does not make up for", url.Values{"token": {token}}, map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://maxos.example"}},
		{"that only names this site as its Origin", url.Values{"token": {token}}, map[string]string{"Origin": "https://maxos.example"}},
		{"with an Origin that is none", url.Values{"token": {token}}, map[string]string{"Origin": "null"}},
		{"that says nothing of where it is from", url.Values{"token": {token}}, nil},
		{"without the token", url.Values{}, sameOrigin},
		{"with a token that was changed", url.Values{"token": {changed}}, sameOrigin},
	} {
		tt.form.Set("name", tt.name)
		rec := send(pages, "/app/things", tt.form, tt.headers)
		if rec.Code != http.StatusForbidden {
			t.Errorf("a form %s: %d, want 403", tt.name, rec.Code)
		}
		// A browser too old to say where a form is from is told that, not that the form is from elsewhere.
		if _, says := tt.headers["Sec-Fetch-Site"]; says == strings.Contains(body(rec), "較新的瀏覽器") {
			t.Errorf("a form %s that says Sec-Fetch-Site (%v) is answered: %s", tt.name, says, body(rec))
		}
		wantSecure(t, "the refusal of a form "+tt.name, rec)
	}
	// The token in the address is not the token of the form.
	if rec := send(pages, "/app/things?token="+url.QueryEscape(token), url.Values{}, sameOrigin); rec.Code != http.StatusForbidden {
		t.Errorf("a form with its token in the address: %d, want 403", rec.Code)
	}
	if len(got) != 1 {
		t.Errorf("the action was done for %v, want nothing after the first", got)
	}

	// What an action refuses is a page with its status; a path with no action is not served.
	if rec := send(pages, "/app/things", url.Values{"token": {token}, "name": {"refused"}}, sameOrigin); rec.Code != http.StatusBadRequest || !strings.Contains(body(rec), "不行") {
		t.Errorf("a form the action refuses: %d %q", rec.Code, body(rec))
	}
	if rec := send(pages, "/app/", url.Values{"token": {token}}, sameOrigin); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("a form sent to a page: %d, want 405", rec.Code)
	}
	// Without the guard nothing is looked at.
	req := httptest.NewRequest("POST", "/app/things", strings.NewReader(url.Values{"token": {token}}.Encode()))
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	pages.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized || len(got) != 1 {
		t.Errorf("a form the guard refuses: %d, done for %v", rec.Code, got)
	}
}

func TestAFormThatIsTooLongIsRefused(t *testing.T) {
	var got []string
	pages := writing(t, &got, "/app/")
	rec := send(pages, "/app/things", url.Values{"token": {tokenOf(t, pages)}, "name": {strings.Repeat("x", 70<<10)}}, map[string]string{"Sec-Fetch-Site": "same-origin"})
	if rec.Code != http.StatusBadRequest || len(got) != 0 {
		t.Errorf("a form of 70 KiB: %d, done for %d", rec.Code, len(got))
	}
}

func TestAnActionGoesOnOnlyToAPageOfTheSite(t *testing.T) {
	var got []string
	pages := writing(t, &got, "https://evil.example/")
	rec := send(pages, "/app/things", url.Values{"token": {tokenOf(t, pages)}}, map[string]string{"Sec-Fetch-Site": "same-origin"})
	if rec.Code != http.StatusInternalServerError || rec.Header().Get("Location") != "" {
		t.Errorf("an action that goes on elsewhere: %d to %q, want 500 and nowhere", rec.Code, rec.Header().Get("Location"))
	}
}

func TestPagesThatOnlyReadTakeNoForm(t *testing.T) {
	registrar := func(site *webserver.Site) {
		site.Templates(formTemplates, "t/*.gohtml")
		if site.Writes() {
			t.Error("the site says it takes forms")
		}
		site.Post("/app/things", func(*http.Request) (string, error) { return "/app/", nil })
	}
	registry := webserver.NewRegistry((&logBuffer{}).logger(), []webserver.Registrar{registrar})
	if _, err := registry.Pages(user, tokenGuard); err == nil || !strings.Contains(err.Error(), "only read") {
		t.Errorf("an action on pages that only read: %v, want the build to fail", err)
	}
	if _, err := registry.PagesThatWrite(user, tokenGuard, []byte("short")); err == nil {
		t.Error("pages that write were built with a key of five bytes")
	}
	if _, err := registry.PagesThatWrite(nil, nil, formKey); err == nil {
		t.Error("pages that write were built without a guard")
	}

	// And a form sent to them is the 405 it always was, with no token on the page.
	pages := build(t, &logBuffer{}, func(site *webserver.Site) {
		site.Templates(formTemplates, "t/*.gohtml")
		site.Get("/app/{$}", func(*http.Request) (webserver.Page, error) {
			return webserver.Page{Name: "form", Title: "表單"}, nil
		})
	})
	if page := body(do(pages, "GET", "/app/", true)); !strings.Contains(page, `name="token" value=""`) {
		t.Errorf("a page that only reads has a token: %s", page)
	}
	rec := send(pages, "/app/", url.Values{}, map[string]string{"Sec-Fetch-Site": "same-origin"})
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
		t.Errorf("a form to pages that only read: %d, Allow %q", rec.Code, rec.Header().Get("Allow"))
	}
}
