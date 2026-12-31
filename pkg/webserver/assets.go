package webserver

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"strings"
)

// The layout, the page that shows an error, the one stylesheet of the pages, and what
// a device needs to keep the pages as an app (a manifest and its icons) are part of
// the binary: the pages load nothing from anywhere else (see Secure).

//go:embed assets/layout.gohtml assets/error.gohtml
var templatesFS embed.FS

//go:embed assets/app.css
var stylesheet []byte

// The digest of the stylesheet is its version: the layout links the stylesheet by it, and
// it is its ETag. The compressed copy is made once, as small as gzip makes it.
var (
	styleVersion = digest(stylesheet)
	styleLink    = StylesheetPath + "?v=" + styleVersion
	styleTag     = `W/"` + styleVersion + `"` // weak: the compressed copy has it too
	styleGzipped = gzipped(stylesheet)
)

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

// gzipped is data compressed. Writing to memory does not fail, and the level is one that
// gzip has.
func gzipped(data []byte) []byte {
	var buf bytes.Buffer
	w, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	_, _ = w.Write(data)
	_ = w.Close()
	return buf.Bytes()
}

//go:embed assets/manifest.webmanifest assets/icon-180.png assets/icon-192.png assets/icon-512.png
var installFS embed.FS

// installFiles are the files of the app that a device installs, by the name each is
// served under, with its type. There is no service worker: the pages run no script,
// and nothing of them is to be stored on a device.
var installFiles = map[string]string{
	"manifest.webmanifest": "application/manifest+json",
	"icon-180.png":         "image/png",
	"icon-192.png":         "image/png",
	"icon-512.png":         "image/png",
}

// serveInstallFile serves one of installFiles.
func serveInstallFile(name, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		data, err := installFS.ReadFile("assets/" + name)
		if err != nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		_, _ = w.Write(data)
	}
}

// parseLayout parses the layout, which every page is shown in.
func parseLayout() (*template.Template, error) {
	t, err := template.New("layout-set").ParseFS(templatesFS, "assets/layout.gohtml")
	if err != nil {
		return nil, fmt.Errorf("webserver: layout: %w", err)
	}
	return t, nil
}

// addErrorPage registers the page that shows an Error.
func (s *Site) addErrorPage() {
	t, err := s.layout.Clone()
	if err == nil {
		t, err = t.ParseFS(templatesFS, "assets/error.gohtml")
	}
	if err != nil {
		s.errs = append(s.errs, fmt.Errorf("webserver: error page: %w", err))
		return
	}
	s.pages[errorPage] = t
}

// serveStylesheet serves the stylesheet. It is the one response of the pages that a
// browser may keep, and so it sets its own Cache-Control over the no-store of Secure: it
// has nothing of the ledger in it. Asked for by its version it is kept for a year, since
// another stylesheet has another address. Asked for without one, or by another version, as
// a page of an older or newer binary does, it is kept but asked about again each time.
func serveStylesheet(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	if r.URL.Query().Get("v") == styleVersion {
		h.Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "private, no-cache")
	}
	h.Set("ETag", styleTag)
	varyByEncoding(h)
	if matchesTag(r.Header, styleTag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Type", "text/css; charset=utf-8")
	body := stylesheet
	if acceptsGzip(r.Header) {
		body = styleGzipped
		h.Set("Content-Encoding", "gzip")
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	_, _ = w.Write(body)
}

// matchesTag reports whether If-None-Match has the tag. The comparison is the weak one,
// which does not look at the mark of a weak tag (W/).
func matchesTag(h http.Header, tag string) bool {
	tag = strings.TrimPrefix(tag, "W/")
	for _, value := range h.Values("If-None-Match") {
		for held := range strings.SplitSeq(value, ",") {
			held = strings.TrimPrefix(strings.TrimSpace(held), "W/")
			if held == tag || held == "*" {
				return true
			}
		}
	}
	return false
}
