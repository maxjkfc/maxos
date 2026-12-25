package webserver

import (
	"embed"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
)

// The layout, the page that shows an error, the one stylesheet of the pages, and what
// a device needs to keep the pages as an app (a manifest and its icons) are part of
// the binary: the pages load nothing from anywhere else (see Secure).

//go:embed assets/layout.gohtml assets/error.gohtml
var templatesFS embed.FS

//go:embed assets/app.css
var stylesheet []byte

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

// serveStylesheet serves the stylesheet.
func serveStylesheet(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(stylesheet)))
	_, _ = w.Write(stylesheet)
}
