package webserver

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// What the pages do not write today, but a handler may: a response written in pieces,
// one that is flushed, one of another type, and one that already depends on something.
func TestCompress(t *testing.T) {
	long := strings.Repeat("a", compressFrom)
	tests := []struct {
		name     string
		handler  http.HandlerFunc
		status   int
		encoding string
		body     string
		vary     []string
	}{
		{"long in short pieces", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Vary", "Cookie")
			for range 4 {
				_, _ = io.WriteString(w, long[:compressFrom/2])
			}
		}, 200, "gzip", long + long, []string{"Cookie", "Accept-Encoding"}},
		{"short with a status", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, "no")
		}, 404, "", "no", []string{"Accept-Encoding"}},
		{"not text", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			_, _ = io.WriteString(w, long)
		}, 200, "", long, nil},
		{"already encoded", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/css")
			w.Header().Set("Content-Encoding", "br")
			_, _ = io.WriteString(w, long)
		}, 200, "br", long, nil},
		{"no content", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}, 204, "", "", nil},
		{"flushed while short", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, "a")
			if err := http.NewResponseController(w).Flush(); err != nil {
				t.Errorf("Flush: %v", err)
			}
			_, _ = io.WriteString(w, long)
		}, 200, "", "a" + long, []string{"Accept-Encoding"}},
		{"flushed while compressed", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, long)
			w.(http.Flusher).Flush()
			_, _ = io.WriteString(w, "a")
		}, 200, "gzip", long + "a", []string{"Accept-Encoding"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("Accept-Encoding", "gzip")
			req.Header.Set("Sec-Fetch-Site", "same-origin")
			rec := httptest.NewRecorder()
			compress(tt.handler).ServeHTTP(rec, req)

			h := rec.Header()
			if rec.Code != tt.status || h.Get("Content-Encoding") != tt.encoding || !slices.Equal(h.Values("Vary"), tt.vary) {
				t.Fatalf("status %d, Content-Encoding %q, Vary %q", rec.Code, h.Get("Content-Encoding"), h.Values("Vary"))
			}
			var r io.Reader = rec.Body
			if tt.encoding == "gzip" {
				zr, err := gzip.NewReader(rec.Body)
				if err != nil {
					t.Fatal(err)
				}
				r = zr
			}
			got, err := io.ReadAll(r)
			if err != nil || string(got) != tt.body {
				t.Errorf("body of %d bytes, %v, want %d bytes", len(got), err, len(tt.body))
			}
		})
	}
}

// A POST keeps the server's own writer: http.MaxBytesReader tells it, and no wrapper, of a
// body that is too long.
func TestCompressLeavesTheWriterOfAPost(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec := httptest.NewRecorder()
	var got http.ResponseWriter
	compress(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { got = w })).ServeHTTP(rec, req)
	if got != http.ResponseWriter(rec) {
		t.Errorf("a POST is given a %T, not the writer of the server", got)
	}
}
