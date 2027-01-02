// Package webserver serves the server-rendered pages of maxos under /app/.
//
// It knows nothing about any bounded context: each context contributes a
// Registrar that adds its own pages to a Site (a route, the templates of the page,
// an entry of the navigation), and a page acts on behalf of the user the guard
// identified. It is to the pages what pkg/mcpserver is to the MCP tools.
//
// What it guarantees, whatever a context registers:
//   - Every route, the stylesheet and the answers to unknown paths and methods
//     are behind the guard: there is no way to build the pages without one. For
//     serve it is the Cloudflare Access verifier; for view, which listens on this
//     machine only, a check that the request came from it; for view tailnet, a check
//     that `tailscale serve` passed it on for the owner.
//   - Every response carries the security headers (see Secure). The one that a
//     browser may keep is the stylesheet (serveStylesheet).
//   - A page is compressed for a GET that asks for gzip only when the browser says
//     that this site or its user asked for it (see compress); the stylesheet, for
//     any that asks for gzip.
//   - Only GET (and HEAD) is served; any other method is 405. The pages that
//     PagesThatWrite builds take forms as well (Site.Post): a POST is let through
//     in one place (Site.methods), and only when a page of this site sent it with
//     the token that page was given. The one exception is a path that takes the
//     body a program sends (Site.PostBody), which no page has a token for: it is
//     let through only when it carries a header no form can send and nothing a
//     browser says of its requests (Site.receive).
//   - A handler returns the page to show or an error; an *Error becomes its status
//     with a page that says what is wrong, anything else a 500 page that says
//     nothing of the cause (it is logged).
package webserver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Prefix is where the pages are served from. Every route starts with it.
const Prefix = "/app"

// StylesheetPath is where the one stylesheet of the pages is served from.
const StylesheetPath = Prefix + "/static/app.css"

// User is who is signed in, as the header of a page shows them.
type User struct {
	// Name is the email of the signed-in user, or the identity of a service token.
	Name string
}

// UserFunc identifies the user of an HTTP request that the guard let through. It
// reports false when it cannot, and the request is then refused as the guard
// refuses one it cannot identify.
type UserFunc func(r *http.Request) (User, bool)

type userKey struct{}

// UserFrom returns the user a handler is serving. A write action later attributes
// what it writes to them.
func UserFrom(ctx context.Context) (User, bool) {
	u, ok := ctx.Value(userKey{}).(User)
	return u, ok
}

// Guard wraps a handler so that a request is served only when it is allowed to be:
// the Middleware of the Cloudflare Access verifier, or the check of `view` that the
// request came from this machine.
type Guard func(next http.Handler) http.Handler

// Page is what a handler wants shown.
type Page struct {
	// Name is the page template to render, as Site.Templates named it: the file
	// name without its extension.
	Name string
	// Title is the title of the page: the title of the browser tab and the heading.
	Title string
	// Nav is the Key of the NavItem to mark as the current one; empty marks none.
	Nav string
	// Refresh has the browser load the page again after that many seconds, for a page that
	// waits for something: zero, as for nearly every page, never does. RefreshTo is the
	// path under Prefix that it then loads; empty is the address the page was asked at.
	Refresh   int
	RefreshTo string
	// Data is what the template sees as .Data.
	Data any
}

// Handler makes the page of a request, or says why it cannot. An *Error is shown
// with its status; any other error is a 500.
type Handler func(r *http.Request) (Page, error)

// NavItem is an entry of the navigation of every page: a column at the side of a wide
// screen, and on a narrow one a bar of tabs at the bottom with the rest behind a button.
type NavItem struct {
	// Order sorts the entries, lowest first, then by Key; contexts agree on it
	// among themselves.
	Order int
	// Key identifies the entry; a Page whose Nav is the Key marks it as current.
	Key   string
	Label string
	// Href is a path under Prefix.
	Href string
	// Icon is the name of a drawing of the layout (a symbol "i-" and the name) that
	// stands with the Label; empty for none.
	Icon string
	// Group is the heading that the entry stands under when it is not one of the tabs:
	// the entries of one Group are together, where the first of them is by its Order.
	// Empty is with the others that name none.
	Group string
}

// Route is a route of the pages: a method and the pattern of its path.
type Route struct {
	Method  string
	Pattern string
}

// Registrar adds one context's pages to site.
type Registrar func(site *Site)

// Registry builds the pages of every registrar.
type Registry struct {
	logger     *slog.Logger
	registrars []Registrar
}

// NewRegistry returns a Registry whose pages report what goes wrong inside them to
// logger.
func NewRegistry(logger *slog.Logger, registrars []Registrar) *Registry {
	return &Registry{logger: logger, registrars: registrars}
}

// Pages builds the pages: it runs every registrar, and puts the guard in front of
// all of them. userOf names the user of a request the guard let through. Both are
// required; the pages are never served without them. It fails when a registrar
// registers something that cannot be served (a template that does not parse, two
// pages of one name, a route that clashes with another).
func (r *Registry) Pages(userOf UserFunc, guard Guard) (*Pages, error) {
	return r.build(userOf, guard, nil)
}

// PagesThatWrite builds the pages as Pages does, and lets the registrars add forms and
// what they do (Site.Post). key signs the tokens of the forms: at least 32 random
// bytes, which nothing else knows. A new key refuses the forms of the pages that are
// open, which have to be loaded again.
func (r *Registry) PagesThatWrite(userOf UserFunc, guard Guard, key []byte) (*Pages, error) {
	if len(key) < minKey {
		return nil, errShortKey
	}
	return r.build(userOf, guard, slices.Clone(key))
}

func (r *Registry) build(userOf UserFunc, guard Guard, key []byte) (*Pages, error) {
	if userOf == nil || guard == nil {
		return nil, errors.New("webserver: the pages need a guard and a user function: they are never served without them")
	}
	layout, err := parseLayout()
	if err != nil {
		return nil, err
	}
	site := &Site{
		logger: r.logger,
		mux:    http.NewServeMux(),
		layout: layout,
		pages:  make(map[string]*template.Template),
		userOf: userOf,
		key:    key,
		now:    time.Now,
	}
	site.addErrorPage()
	for _, register := range r.registrars {
		register(site)
	}

	site.handle("GET", Prefix+"/static/app.css", serveStylesheet)
	for name, contentType := range installFiles {
		site.handle("GET", Prefix+"/static/"+name, serveInstallFile(name, contentType))
	}
	site.handle("GET", foldPath, fold)
	site.handle("GET", Prefix, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, Prefix+"/", http.StatusMovedPermanently)
	})
	// The pattern that has the fewest paths of its own: every path no page claims.
	site.handle("GET", Prefix+"/", site.page(func(*http.Request) (Page, error) {
		return Page{}, NotFound("找不到這個頁面。")
	}))
	if err := errors.Join(site.errs...); err != nil {
		return nil, err
	}

	slices.SortStableFunc(site.nav, func(a, b NavItem) int {
		if a.Order != b.Order {
			return a.Order - b.Order
		}
		return strings.Compare(a.Key, b.Key)
	})
	return &Pages{
		handler: Secure(compress(guard(site.identify(site.methods(site.mux))))),
		routes:  site.routes,
	}, nil
}

// Pages is the handler of every page, and the routes it has.
type Pages struct {
	handler http.Handler
	routes  []Route
}

// ServeHTTP serves a request for a page.
func (p *Pages) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.handler.ServeHTTP(w, r)
}

// Routes returns the routes of the pages, the ones the registrars added and the
// ones of the server itself: a test that goes over every route starts from them.
func (p *Pages) Routes() []Route {
	return slices.Clone(p.routes)
}

// Site is what a Registrar adds its pages to.
type Site struct {
	logger *slog.Logger
	mux    *http.ServeMux
	layout *template.Template
	pages  map[string]*template.Template
	nav    []NavItem
	routes []Route
	userOf UserFunc
	errs   []error
	// key signs the tokens of the forms; nil for pages that only read.
	key []byte
	now func() time.Time
	// files are the paths whose form sends files, and the most bytes each may send.
	files map[string]int64
	// bodies are the paths that take the body a program sends: Site.PostBody.
	bodies map[string]bool
}

// Nav adds an entry to the navigation.
func (s *Site) Nav(item NavItem) {
	if !strings.HasPrefix(item.Href, Prefix) {
		s.errs = append(s.errs, fmt.Errorf("webserver: navigation entry %q goes to %q, which is not under %s", item.Key, item.Href, Prefix))
		return
	}
	s.nav = append(s.nav, item)
}

// Templates parses the page templates that match pattern in fsys. A file is a page
// named after the file name without its extension and defines the template
// "content", which is shown in the layout of the page; what the template sees as
// "." is the layout's data, so the page's own data is .Data. A file whose name
// starts with "_" is not a page but templates that every page of the call may use.
func (s *Site) Templates(fsys fs.FS, pattern string) {
	files, err := fs.Glob(fsys, pattern)
	if err != nil {
		s.errs = append(s.errs, fmt.Errorf("webserver: templates %q: %w", pattern, err))
		return
	}
	if len(files) == 0 {
		s.errs = append(s.errs, fmt.Errorf("webserver: no template matches %q", pattern))
		return
	}
	var shared, pages []string
	for _, file := range files {
		if strings.HasPrefix(path.Base(file), "_") {
			shared = append(shared, file)
		} else {
			pages = append(pages, file)
		}
	}
	for _, file := range pages {
		name := strings.TrimSuffix(path.Base(file), path.Ext(file))
		if _, taken := s.pages[name]; taken {
			s.errs = append(s.errs, fmt.Errorf("webserver: two pages are called %q", name))
			continue
		}
		t, err := s.layout.Clone()
		if err == nil {
			t, err = t.ParseFS(fsys, append(slices.Clone(shared), file)...)
		}
		if err != nil {
			s.errs = append(s.errs, fmt.Errorf("webserver: template %s: %w", file, err))
			continue
		}
		s.pages[name] = t
	}
}

// Get serves the page the handler makes at the pattern, to GET and HEAD requests.
// The pattern is a path pattern of net/http (wildcards as {id} included) that
// starts with Prefix; r.PathValue gives a wildcard to the handler.
func (s *Site) Get(pattern string, h Handler) {
	if pattern != Prefix && !strings.HasPrefix(pattern, Prefix+"/") {
		s.errs = append(s.errs, fmt.Errorf("webserver: route %q is not under %s", pattern, Prefix))
		return
	}
	s.handle("GET", pattern, s.page(h))
}

// File is what a FileHandler answers with.
type File struct {
	// ContentType is what the data is: a browser does not guess it (Secure).
	ContentType string
	Data        []byte
}

// FileHandler makes the file of a request, or says why it cannot, as a Handler does.
type FileHandler func(r *http.Request) (File, error)

// GetFile serves what a page shows and is no page, such as a picture, at the pattern, as
// Get serves a page: to the same user behind the same guard, and stored nowhere.
func (s *Site) GetFile(pattern string, h FileHandler) {
	if !strings.HasPrefix(pattern, Prefix+"/") {
		s.errs = append(s.errs, fmt.Errorf("webserver: route %q is not under %s", pattern, Prefix))
		return
	}
	s.handle("GET", pattern, func(w http.ResponseWriter, r *http.Request) {
		file, err := h(r)
		if err != nil {
			s.renderError(w, r, err)
			return
		}
		w.Header().Set("Content-Type", file.ContentType)
		w.Header().Set("Content-Length", strconv.Itoa(len(file.Data)))
		_, _ = w.Write(file.Data)
	})
}

// handle registers a route, and turns the panic of net/http for a pattern that
// clashes with another into an error of the build.
func (s *Site) handle(method, pattern string, h http.HandlerFunc) {
	defer func() {
		if p := recover(); p != nil {
			s.errs = append(s.errs, fmt.Errorf("webserver: route %s %s: %v", method, pattern, p))
		}
	}()
	s.mux.HandleFunc(method+" "+pattern, h)
	s.routes = append(s.routes, Route{Method: method, Pattern: pattern})
}

// identify gives the user of the request to what is behind it, or refuses the
// request as the guard refuses one it cannot identify. The guard has let it through
// and says who it is; a request it let through without saying is a wiring mistake,
// and is not served under an anonymous user.
func (s *Site) identify(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, ok := s.userOf(r)
		if !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, user)))
	})
}

// methods lets the methods that only read through, and answers any other with 405.
//
// It is the one place that decides which methods a request may have. Pages that take
// forms let POST through as well, after the one check of every form (Site.form): no
// action does it for itself. A POST to a path that has no action is the 405 of the mux.
// The one POST that is no form is that of a program (Site.PostBody), which has its own
// check in the place of this one.
func (s *Site) methods(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet, r.Method == http.MethodHead:
			next.ServeHTTP(w, r)
		case r.Method == http.MethodPost && s.bodies[r.URL.Path]:
			next.ServeHTTP(w, r)
		case r.Method == http.MethodPost && s.Writes():
			if err := s.form(w, r); err != nil {
				s.renderError(w, r, err)
				return
			}
			next.ServeHTTP(w, r)
		default:
			w.Header().Set("Allow", "GET, HEAD")
			s.renderError(w, r, &Error{Status: http.StatusMethodNotAllowed, Message: "這裡只能讀取，不能用這個方法操作。"})
		}
	})
}

// page makes the route of a handler: it runs it, and shows what it returns.
func (s *Site) page(h Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		page, err := h(r)
		if err != nil {
			s.renderError(w, r, err)
			return
		}
		s.render(w, r, http.StatusOK, page, page.Data)
	}
}

// layoutData is what the layout, and with it the template of a page, sees.
type layoutData struct {
	Title  string
	Prefix string
	Style  string
	// Nav are the first entries of the navigation, which are the tabs of a narrow screen,
	// and Groups the rest under their headings, which it opens from a button. MoreCurrent
	// says that the current page is one of those.
	Nav         []navView
	Groups      []navGroup
	MoreCurrent bool
	User        User
	// Token is what a form of the page carries in the field TokenField; empty on
	// pages that only read.
	Token string
	// Refresh is the content of the meta refresh of a Page that has one: the seconds,
	// and where to when the Page says. It is empty for a page that does not load itself
	// again. It is written whole here: the template escaper does not take a content that
	// is put together in the template.
	Refresh string
	// Folded says that the column at the side of a wide screen is folded to its drawings,
	// and Fold is the link that folds it or opens it and comes back to this page.
	Folded bool
	Fold   string
	// Data is the data of the page.
	Data any
}

// The column at the side is folded for whoever asked for it, which a cookie remembers:
// it is how the pages look to one browser and nothing of the ledger, so a link sets it.
const (
	foldPath   = Prefix + "/side"
	foldCookie = "maxos_side"
	folded     = "folded"
)

// fold remembers whether the column is folded, and goes back to the page it was asked
// from: a path of the site and nothing else, so that the link leads nowhere outside it.
func fold(w http.ResponseWriter, r *http.Request) {
	cookie := &http.Cookie{Name: foldCookie, Value: folded, Path: Prefix, MaxAge: 365 * 24 * 60 * 60, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}
	if r.URL.Query().Get("to") != folded {
		cookie.Value, cookie.MaxAge = "", -1
	}
	http.SetCookie(w, cookie)
	http.Redirect(w, r, backOf(r.URL.Query().Get("back")), http.StatusSeeOther)
}

// backOf is where the fold goes back to: what it was given when that is a path under the
// pages as it stands, with no host, nothing to resolve in it (a redirect resolves the
// dots and the doubled slashes of a path, which could lead out of the pages or back to
// the fold) and not the fold itself; the first page for anything else. No browser sends
// what is after a #, and a redirect resolves it with the path: it is refused.
func backOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "" || u.Host != "" || u.Opaque != "" || u.User != nil || strings.ContainsAny(raw, "#\\\r\n") {
		return Prefix + "/"
	}
	clean := path.Clean(u.Path)
	if strings.HasSuffix(u.Path, "/") {
		clean += "/"
	}
	if clean != u.Path || !strings.HasPrefix(clean, Prefix+"/") || clean == foldPath {
		return Prefix + "/"
	}
	return raw
}

// foldBack is the longest address the link of the fold carries back to.
const foldBack = 512

// foldOf says whether the request has the column folded, and the link that changes it,
// which comes back to the page when the page is there, was asked for (a form that was
// sent has no page at its path) and its address is short; to the first page otherwise,
// since a page that refuses what it was given does not repeat it, the path no more than
// the rest, and no page grows by what it was asked with.
func foldOf(r *http.Request, status int) (bool, string) {
	c, err := r.Cookie(foldCookie)
	is := err == nil && c.Value == folded
	to := folded
	if is {
		to = "open"
	}
	back := r.URL.RequestURI()
	if status != http.StatusOK || r.Method != http.MethodGet && r.Method != http.MethodHead || len(back) > foldBack {
		back = Prefix + "/"
	}
	return is, foldPath + "?" + url.Values{"back": {back}, "to": {to}}.Encode()
}

type navView struct {
	NavItem
	Current bool
}

// navGroup are the entries under one heading; Label is empty for those that name none.
type navGroup struct {
	Label string
	Items []navView
}

// navMain is how many entries of the navigation a narrow screen shows as tabs.
const navMain = 5

// render writes the page with the status. It is rendered whole before anything is
// written, so that a template that fails half way gives a 500 and not half a page.
func (s *Site) render(w http.ResponseWriter, r *http.Request, status int, page Page, data any) {
	tmpl, ok := s.pages[page.Name]
	if !ok {
		s.logger.Error("web: a handler asked for a page that is not registered", "page", page.Name, "path", r.URL.Path)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	user, _ := UserFrom(r.Context())
	view := layoutData{Title: page.Title, Prefix: Prefix, Style: styleLink, User: user, Token: s.token(user), Data: data}
	view.Folded, view.Fold = foldOf(r, status)
	if page.Refresh > 0 {
		view.Refresh = strconv.Itoa(page.Refresh)
		// Only to a page of the site: anything else is left out, and the page loads itself.
		if strings.HasPrefix(page.RefreshTo, Prefix+"/") {
			view.Refresh += "; url=" + page.RefreshTo
		}
	}
	for i, item := range s.nav {
		entry := navView{NavItem: item, Current: item.Key == page.Nav}
		if i < navMain {
			view.Nav = append(view.Nav, entry)
			continue
		}
		view.MoreCurrent = view.MoreCurrent || entry.Current
		at := slices.IndexFunc(view.Groups, func(g navGroup) bool { return g.Label == item.Group })
		if at < 0 {
			at = len(view.Groups)
			view.Groups = append(view.Groups, navGroup{Label: item.Group})
		}
		view.Groups[at].Items = append(view.Groups[at].Items, entry)
	}
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "layout", view); err != nil {
		s.logger.Error("web: render failed", "page", page.Name, "path", r.URL.Path, "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

// renderError shows err: an *Error as its status and message, anything else as a
// 500 that does not say what went wrong.
func (s *Site) renderError(w http.ResponseWriter, r *http.Request, err error) {
	var webErr *Error
	if !errors.As(err, &webErr) {
		if !errors.Is(err, context.Canceled) {
			s.logger.Error("web: request failed", "method", r.Method, "path", r.URL.Path, "err", err)
		}
		webErr = &Error{Status: http.StatusInternalServerError, Message: "伺服器發生錯誤，請稍後再試。"}
	}
	heading := errorHeading(webErr.Status)
	s.render(w, r, webErr.Status, Page{Name: errorPage, Title: heading}, errorView{Status: webErr.Status, Heading: heading, Message: webErr.Message})
}

// Error is what a handler returns to answer with a status other than 200 and a
// message for the user. The message is shown as it is, so it never has more in it
// than the user may know.
type Error struct {
	// Status is the HTTP status.
	Status int
	// Message says what is wrong, in the language of the pages.
	Message string
	// Err is the cause, which is not shown; it is for errors.Is and errors.As.
	Err error
}

// Error implements error.
func (e *Error) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%d %s: %v", e.Status, e.Message, e.Err)
	}
	return fmt.Sprintf("%d %s", e.Status, e.Message)
}

// Unwrap returns the cause.
func (e *Error) Unwrap() error { return e.Err }

// NotFound is the error of a page that is not there.
func NotFound(message string) error {
	return &Error{Status: http.StatusNotFound, Message: message}
}

// BadRequest is the error of a request that is not right: a parameter that does not
// read.
func BadRequest(message string) error {
	return &Error{Status: http.StatusBadRequest, Message: message}
}

const errorPage = "error"

type errorView struct {
	Status  int
	Heading string
	Message string
}

func errorHeading(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "網址或參數有誤"
	case http.StatusNotFound:
		return "找不到"
	case http.StatusMethodNotAllowed, http.StatusForbidden, http.StatusRequestEntityTooLarge:
		return "不能這樣操作"
	default:
		return "發生錯誤"
	}
}
