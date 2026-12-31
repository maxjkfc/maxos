package webserver_test

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/maxjkfc/maxos/pkg/webserver"
)

// ask sends a signed-in request with the headers.
func ask(h http.Handler, method, target string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	req.Header.Set("X-Token", "ok")
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// plain is the body of a response, decompressed when it says it is compressed.
func plain(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var r io.Reader = rec.Body
	if rec.Header().Get("Content-Encoding") == "gzip" {
		zr, err := gzip.NewReader(rec.Body)
		if err != nil {
			t.Fatalf("gzip: %v", err)
		}
		r = zr
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return string(b)
}

func TestTheStylesheetIsKeptByItsVersion(t *testing.T) {
	pages := build(t, &logBuffer{}, standard)
	html := plain(t, ask(pages, http.MethodGet, "/app/", nil))
	link := regexp.MustCompile(`href="(/app/static/app\.css\?v=([0-9a-f]{16}))"`).FindStringSubmatch(html)
	if link == nil {
		t.Fatalf("the page does not link the stylesheet by its version:\n%s", html)
	}
	versioned, tag := link[1], `W/"`+link[2]+`"`
	sheet := plain(t, ask(pages, http.MethodGet, "/app/static/app.css", nil))
	const forAYear = "private, max-age=31536000, immutable"

	tests := []struct {
		name, method, target string
		headers              map[string]string
		status               int
		cache, encoding      string
	}{
		{"by its version", "GET", versioned, nil, 200, forAYear, ""},
		{"by its version, compressed", "GET", versioned, map[string]string{"Accept-Encoding": "br, gzip;q=0.5"}, 200, forAYear, "gzip"},
		{"compressed for another site too", "GET", versioned, map[string]string{"Accept-Encoding": "gzip", "Sec-Fetch-Site": "cross-site"}, 200, forAYear, "gzip"},
		{"gzip refused", "GET", versioned, map[string]string{"Accept-Encoding": "gzip;q=0, br"}, 200, forAYear, ""},
		{"no version", "GET", "/app/static/app.css", nil, 200, "private, no-cache", ""},
		{"another version", "GET", "/app/static/app.css?v=0000000000000000", nil, 200, "private, no-cache", ""},
		{"held", "GET", versioned, map[string]string{"If-None-Match": tag}, 304, forAYear, ""},
		{"held, without the mark, among others", "GET", "/app/static/app.css", map[string]string{"If-None-Match": `"old", ` + strings.TrimPrefix(tag, "W/")}, 304, "private, no-cache", ""},
		{"any held", "GET", versioned, map[string]string{"If-None-Match": "*"}, 304, forAYear, ""},
		{"another one held", "GET", versioned, map[string]string{"If-None-Match": `"old"`}, 200, forAYear, ""},
		{"head", "HEAD", versioned, map[string]string{"Accept-Encoding": "gzip"}, 200, forAYear, "gzip"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := ask(pages, tt.method, tt.target, tt.headers)
			h := rec.Header()
			if rec.Code != tt.status || h.Get("Cache-Control") != tt.cache || h.Get("Content-Encoding") != tt.encoding || h.Get("ETag") != tag {
				t.Fatalf("status %d, Cache-Control %q, Content-Encoding %q, ETag %q", rec.Code, h.Get("Cache-Control"), h.Get("Content-Encoding"), h.Get("ETag"))
			}
			if got := h.Values("Vary"); !slices.Equal(got, []string{"Accept-Encoding"}) {
				t.Errorf("Vary = %q", got)
			}
			switch {
			case tt.status == 304:
				if rec.Body.Len() != 0 {
					t.Errorf("a 304 has a body of %d bytes", rec.Body.Len())
				}
			case tt.method == "GET":
				if plain(t, rec) != sheet {
					t.Error("it is not the stylesheet")
				}
			}
		})
	}
}

func TestAPageIsCompressedWhenAskedAndNeverKept(t *testing.T) {
	pages := build(t, &logBuffer{}, standard)
	page := plain(t, ask(pages, http.MethodGet, "/app/", nil))

	tests := []struct {
		name, method, accept string
		from                 []string // the values of Sec-Fetch-Site
		encoding             string
	}{
		{"not asked", "GET", "", []string{"same-origin"}, ""},
		{"asked by a page of the site", "GET", "gzip, deflate, br", []string{"same-origin"}, "gzip"},
		{"asked from the address bar", "GET", "gzip", []string{"none"}, "gzip"},
		{"asked with nothing of where from", "GET", "gzip", nil, ""},
		{"an empty where from", "GET", "gzip", []string{""}, ""},
		{"another where from", "GET", "gzip", []string{"Same-Origin"}, ""},
		{"two where froms", "GET", "gzip", []string{"same-origin", "cross-site"}, ""},
		{"asked by another site", "GET", "gzip", []string{"cross-site"}, ""},
		{"asked by a neighbouring site", "GET", "gzip", []string{"same-site"}, ""},
		{"gzip refused", "GET", "gzip;q=0", []string{"same-origin"}, ""},
		{"gzip refused with decimals", "GET", "br, GZIP; q=0.000", []string{"same-origin"}, ""},
		{"another coding", "GET", "br", []string{"same-origin"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, "/app/", nil)
			req.Header.Set("X-Token", "ok")
			req.Header.Set("Accept-Encoding", tt.accept)
			for _, from := range tt.from {
				req.Header.Add("Sec-Fetch-Site", from)
			}
			rec := httptest.NewRecorder()
			pages.ServeHTTP(rec, req)
			h := rec.Header()
			if h.Get("Cache-Control") != "no-store" || h.Get("Content-Encoding") != tt.encoding {
				t.Fatalf("Cache-Control %q, Content-Encoding %q, want no-store and %q", h.Get("Cache-Control"), h.Get("Content-Encoding"), tt.encoding)
			}
			if h.Get("Vary") != "Accept-Encoding" {
				t.Errorf("Vary = %q", h.Get("Vary"))
			}
			if tt.encoding != "" && h.Get("Content-Length") != "" {
				t.Errorf("Content-Length %q is that of the page before it was compressed", h.Get("Content-Length"))
			}
			if got := plain(t, rec); got != page {
				t.Errorf("the page is not the same:\n%s", got)
			}
		})
	}
}

// A HEAD says nothing that its GET would not: asked over a socket, since it is net/http
// that leaves the body of a HEAD out and counts its length.
func TestTheHeadOfAPageSaysWhatItsGetWould(t *testing.T) {
	server := httptest.NewServer(build(t, &logBuffer{}, standard))
	t.Cleanup(server.Close)

	for name, tt := range map[string]struct {
		from     string
		noLength bool
	}{
		"compressed":     {"same-origin", true},
		"not compressed": {"cross-site", false},
	} {
		t.Run(name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodHead, server.URL+"/app/", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("X-Token", "ok")
			req.Header.Set("Accept-Encoding", "gzip")
			req.Header.Set("Sec-Fetch-Site", tt.from)
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = res.Body.Close() }()
			if got := res.Header.Get("Vary"); got != "Accept-Encoding" {
				t.Errorf("Vary = %q", got)
			}
			if got := res.Header.Get("Content-Length"); (got == "") != tt.noLength {
				t.Errorf("Content-Length = %q, want none: %v", got, tt.noLength)
			}
		})
	}
}

func TestASmallResponseIsNotCompressed(t *testing.T) {
	pages := build(t, &logBuffer{}, standard)
	rec := ask(pages, http.MethodGet, "/app", map[string]string{"Accept-Encoding": "gzip", "Sec-Fetch-Site": "same-origin"})
	if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Content-Encoding") != "" || !strings.Contains(rec.Body.String(), "/app/") {
		t.Errorf("status %d, Content-Encoding %q, body %q", rec.Code, rec.Header().Get("Content-Encoding"), rec.Body)
	}
}

// A form with a file is taken as ever from a browser that asks for gzip, and the page it
// is then sent to is compressed.
func TestAFormWithAFileIsTakenFromABrowserThatAsksForGzip(t *testing.T) {
	taken := 0
	pages, err := webserver.NewRegistry((&logBuffer{}).logger(), []webserver.Registrar{func(site *webserver.Site) {
		site.Templates(formTemplates, "t/*.gohtml")
		site.Get("/app/{$}", func(*http.Request) (webserver.Page, error) {
			return webserver.Page{Name: "form", Title: "表單"}, nil
		})
		site.PostFiles("/app/files", 100<<10, func(*http.Request) (string, error) {
			taken++
			return "/app/", nil
		})
	}}).PagesThatWrite(user, tokenGuard, formKey)
	if err != nil {
		t.Fatal(err)
	}
	token := tokenOf(t, pages)
	withGzip := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("Accept-Encoding", "gzip")
		pages.ServeHTTP(w, r)
	})
	rec := upload(t, withGzip, "/app/files", map[string]string{"token": token}, []byte("a picture"))
	if rec.Code != http.StatusSeeOther || taken != 1 {
		t.Fatalf("status %d, taken %d times: %s", rec.Code, taken, rec.Body)
	}
	if got := ask(pages, http.MethodGet, rec.Header().Get("Location"), map[string]string{"Accept-Encoding": "gzip", "Sec-Fetch-Site": "same-origin"}); got.Header().Get("Content-Encoding") != "gzip" {
		t.Errorf("the page after the form is not compressed")
	}
}
