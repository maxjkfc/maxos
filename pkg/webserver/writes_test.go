package webserver_test

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"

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

// upload is a form with one file and the fields, as a browser sends it.
func upload(t *testing.T, pages http.Handler, path string, fields map[string]string, file []byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	for name, value := range fields {
		if err := w.WriteField(name, value); err != nil {
			t.Fatal(err)
		}
	}
	part, err := w.CreateFormFile("file", "a.bin")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(file)
	_ = w.Close()
	req := httptest.NewRequest("POST", path, &body)
	req.Host = "maxos.example"
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("X-Token", "ok")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec := httptest.NewRecorder()
	pages.ServeHTTP(rec, req)
	return rec
}

// A form that sends a file is taken where the site says it may be, up to the size it says,
// behind the same checks as any form; elsewhere a form is as short as ever.
func TestAFormWithAFileIsTakenWhereItMayBe(t *testing.T) {
	var files [][]byte
	var plain []string
	pages, err := webserver.NewRegistry((&logBuffer{}).logger(), []webserver.Registrar{func(site *webserver.Site) {
		site.Templates(formTemplates, "t/*.gohtml")
		site.Get("/app/{$}", func(*http.Request) (webserver.Page, error) {
			return webserver.Page{Name: "form", Title: "表單"}, nil
		})
		site.PostFiles("/app/files", 100<<10, func(r *http.Request) (string, error) {
			f, _, err := r.FormFile("file")
			if err != nil {
				return "", webserver.BadRequest("沒有檔案")
			}
			data, _ := io.ReadAll(f)
			files = append(files, append(data, []byte(r.PostForm.Get("name"))...))
			return "/app/", nil
		})
		site.Post("/app/things", func(r *http.Request) (string, error) {
			plain = append(plain, r.PostForm.Get("name"))
			return "/app/", nil
		})
	}}).PagesThatWrite(user, tokenGuard, formKey)
	if err != nil {
		t.Fatal(err)
	}
	token := tokenOf(t, pages)

	file := bytes.Repeat([]byte("p"), 90<<10)
	if rec := upload(t, pages, "/app/files", map[string]string{"token": token, "name": "!"}, file); rec.Code != http.StatusSeeOther {
		t.Fatalf("a file of 90 KiB with the token: %d %s", rec.Code, rec.Body)
	}
	if len(files) != 1 || len(files[0]) != len(file)+1 || files[0][len(file)] != '!' {
		t.Fatalf("the action got %d files", len(files))
	}
	for name, tt := range map[string]struct {
		fields map[string]string
		file   []byte
		want   int
	}{
		"without the token":        {map[string]string{"name": "x"}, file, http.StatusForbidden},
		"larger than the form may": {map[string]string{"token": token}, bytes.Repeat([]byte("p"), 200<<10), http.StatusRequestEntityTooLarge},
		// Its fields are not read there, so it has no token.
		"to a form that takes none": {map[string]string{"token": token}, file, http.StatusForbidden},
	} {
		path := "/app/files"
		if name == "to a form that takes none" {
			path = "/app/things"
		}
		if rec := upload(t, pages, path, tt.fields, tt.file); rec.Code != tt.want {
			t.Errorf("a file %s: %d, want %d", name, rec.Code, tt.want)
		}
	}
	// What is no form with files is not read as one where files are taken.
	if rec := send(pages, "/app/files", url.Values{"token": {token}}, map[string]string{"Sec-Fetch-Site": "same-origin"}); rec.Code != http.StatusBadRequest {
		t.Errorf("a form without files where files are taken: %d, want 400", rec.Code)
	}
	if len(files) != 1 || len(plain) != 0 {
		t.Errorf("after the refusals the actions were done for %d files and %d forms, want the one file", len(files), len(plain))
	}

	// A path with a wildcard cannot take files: the size is of a path that is written out.
	_, err = webserver.NewRegistry((&logBuffer{}).logger(), []webserver.Registrar{func(site *webserver.Site) {
		site.PostFiles("/app/files/{id}", 1<<10, func(*http.Request) (string, error) { return "/app/", nil })
	}}).PagesThatWrite(user, tokenGuard, formKey)
	if err == nil {
		t.Error("a form with files at a path with a wildcard was built")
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

// slowly sends a form with a file to a real server that gives a request a short time to
// arrive, pausing in the middle of the file, and returns the status of what came back.
func slowly(t *testing.T, pause time.Duration) int {
	t.Helper()
	pages, err := webserver.NewRegistry((&logBuffer{}).logger(), []webserver.Registrar{func(site *webserver.Site) {
		site.Templates(formTemplates, "t/*.gohtml")
		site.Get("/app/{$}", func(*http.Request) (webserver.Page, error) {
			return webserver.Page{Name: "form", Title: "表單"}, nil
		})
		site.PostFiles("/app/files", 100<<10, func(*http.Request) (string, error) { return "/app/", nil })
	}}).PagesThatWrite(user, tokenGuard, formKey)
	if err != nil {
		t.Fatalf("PagesThatWrite: %v", err)
	}
	token := tokenOf(t, pages)
	server := httptest.NewUnstartedServer(pages)
	server.Config.ReadTimeout = 200 * time.Millisecond
	server.Start()
	t.Cleanup(server.Close)

	body, sent := io.Pipe()
	w := multipart.NewWriter(sent)
	go func() {
		_ = w.WriteField("token", token)
		part, _ := w.CreateFormFile("file", "a.bin")
		_, _ = part.Write([]byte("the first half"))
		time.Sleep(pause)
		_, _ = part.Write([]byte("and the second"))
		_ = w.Close()
		_ = sent.Close()
	}()
	req, err := http.NewRequestWithContext(t.Context(), "POST", server.URL+"/app/files", body)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "maxos.example"
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("X-Token", "ok")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("the form did not get an answer: %v", err)
	}
	defer func() { _ = res.Body.Close() }()
	return res.StatusCode
}

// A photograph from a phone takes longer to arrive than a request is given: a form with
// files has more time, and one that takes longer than that is told so.
func TestAFormWithAFileHasMoreTimeToArrive(t *testing.T) {
	if got := slowly(t, 600*time.Millisecond); got != http.StatusSeeOther {
		t.Errorf("a form that takes longer than a request may: %d, want %d", got, http.StatusSeeOther)
	}
	t.Cleanup(webserver.SetUploadTime(300 * time.Millisecond))
	if got := slowly(t, 900*time.Millisecond); got != http.StatusRequestTimeout {
		t.Errorf("a form that takes longer than a form with files may: %d, want %d", got, http.StatusRequestTimeout)
	}
}
