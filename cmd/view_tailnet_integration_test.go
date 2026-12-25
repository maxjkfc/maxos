package cmd_test

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/fx"

	financerate "github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
	"github.com/maxjkfc/maxos/cmd"
	"github.com/maxjkfc/maxos/internal/testpg"
	"github.com/maxjkfc/maxos/pkg/config"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

const (
	tailnetHost  = "mac-mini.example-tailnet.ts.net"
	ownerLogin   = "you@example.com"
	otherLogin   = "other@example.com"
	loginHeader  = "Tailscale-User-Login"
	funnelHeader = "Tailscale-Funnel-Request"
)

var tailnetOwner = config.Tailnet{Host: tailnetHost, Login: ownerLogin}

// servedRequest is a request of the owner as `tailscale serve` passes it on.
func servedRequest(method, path string) *http.Request {
	r := localRequest(method, path, tailnetHost, "127.0.0.1:5000")
	r.Header.Set(loginHeader, ownerLogin)
	r.Header.Set("X-Forwarded-For", "100.64.0.1")
	r.Header.Set("X-Forwarded-Host", tailnetHost)
	r.Header.Set("X-Forwarded-Proto", "https")
	return r
}

func TestViewTailnetAnswersOnlyTheOwner(t *testing.T) {
	handler, _ := pagesHandler(t, testpg.New(t), cmd.TailnetViewModule(tailnetOwner))
	login := func(values ...string) func(*http.Request) {
		return func(r *http.Request) { r.Header[loginHeader] = values }
	}
	with := func(name, value string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(name, value) }
	}
	host := func(value string) func(*http.Request) {
		return func(r *http.Request) { r.Host = value }
	}
	for _, tt := range []struct {
		name, method, path string
		change             func(*http.Request)
		want               int
	}{
		{"the owner", "GET", "/app/", nil, http.StatusOK},
		{"the owner, with a port in the host", "GET", "/app/", host(tailnetHost + ":443"), http.StatusOK},
		{"the owner, with the name in capitals", "GET", "/app/", host(strings.ToUpper(tailnetHost)), http.StatusOK},
		{"the root leads to the pages", "GET", "/", nil, http.StatusFound},

		{"another account", "GET", "/app/", login(otherLogin), http.StatusForbidden},
		{"another account, on a path the mux answers", "GET", "//app", login(otherLogin), http.StatusForbidden},
		{"another account, on the root", "GET", "/", login(otherLogin), http.StatusForbidden},
		{"a tagged device, for which serve names nobody", "GET", "/app/", login(), http.StatusForbidden},
		{"an empty login", "GET", "/app/", login(""), http.StatusForbidden},
		{"a login that starts like the owner's", "GET", "/app/", login(ownerLogin + ".evil.example"), http.StatusForbidden},
		{"the owner's login in capitals", "GET", "/app/", login(strings.ToUpper(ownerLogin)), http.StatusForbidden},
		{"the owner named twice", "GET", "/app/", login(ownerLogin, ownerLogin), http.StatusForbidden},
		{"the owner, then another", "GET", "/app/", login(ownerLogin, otherLogin), http.StatusForbidden},
		{"another, then the owner", "GET", "/app/", login(otherLogin, ownerLogin), http.StatusForbidden},
		{"both in one header", "GET", "/app/", login(ownerLogin + ", " + otherLogin), http.StatusForbidden},
		{"a look-alike of the header", "GET", "/app/", func(r *http.Request) {
			r.Header.Del(loginHeader)
			r.Header["Tailscale_user_login"] = []string{ownerLogin}
		}, http.StatusForbidden},

		{"from Funnel, for which serve names nobody", "GET", "/app/", func(r *http.Request) {
			r.Header.Del(loginHeader)
			r.Header.Set(funnelHeader, "?1")
		}, http.StatusForbidden},
		{"from Funnel, with the owner's login", "GET", "/app/", with(funnelHeader, "?1"), http.StatusForbidden},
		{"an empty mark of Funnel", "GET", "/app/", with(funnelHeader, ""), http.StatusForbidden},
		{"another proxy", "GET", "/app/", with("Forwarded", "for=203.0.113.7"), http.StatusForbidden},
		{"a Cloudflare tunnel", "GET", "/app/", with("Cf-Connecting-Ip", "203.0.113.7"), http.StatusForbidden},

		{"this machine by address", "GET", "/app/", host("127.0.0.1:8091"), http.StatusForbidden},
		{"this machine by name", "GET", "/app/", host("localhost:8091"), http.StatusForbidden},
		{"another name of the tailnet", "GET", "/app/", host("other.example-tailnet.ts.net"), http.StatusForbidden},
		{"a name of another site that points here", "GET", "/app/", host("evil.example"), http.StatusForbidden},
		{"a name that only starts like this one", "GET", "/app/", host(tailnetHost + ".evil.example"), http.StatusForbidden},
		{"no host", "GET", "/app/", host(""), http.StatusForbidden},
		{"not from this machine", "GET", "/app/", func(r *http.Request) { r.RemoteAddr = "100.64.0.2:5000" }, http.StatusForbidden},

		{"the tools are not here", "GET", "/mcp", nil, http.StatusNotFound},
		{"nothing is written", "POST", "/app/", nil, http.StatusMethodNotAllowed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := servedRequest(tt.method, tt.path)
			if tt.change != nil {
				tt.change(r)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, r)
			if rec.Code != tt.want {
				t.Errorf("%s %s = %d, want %d", tt.method, tt.path, rec.Code, tt.want)
			}
			wantSecurityHeaders(t, tt.name, rec.Header())
		})
	}
}

// TestViewTailnetInAContainerTakesItsOwnNetwork: what the machine passes on through a
// published port comes from the network of the container, not from the container; the
// name of the machine and the account of the owner are asked for all the same.
func TestViewTailnetInAContainerTakesItsOwnNetwork(t *testing.T) {
	inContainer := tailnetOwner
	inContainer.Container = true
	contained, _ := pagesHandler(t, testpg.New(t), cmd.TailnetViewModule(inContainer))
	direct, _ := pagesHandler(t, testpg.New(t), cmd.TailnetViewModule(tailnetOwner))
	for _, tt := range []struct {
		name, from string
		change     func(*http.Request)
		want       int
	}{
		{"from the gateway of its network", "172.18.0.1:5000", nil, http.StatusOK},
		{"from the gateway of Docker Desktop", "192.168.65.1:5000", nil, http.StatusOK},
		{"from itself", "127.0.0.1:5000", nil, http.StatusOK},
		{"from a private address written as one of IPv6", "[::ffff:172.18.0.1]:5000", nil, http.StatusOK},
		{"from the tailnet, past tailscale serve", "100.64.0.2:5000", nil, http.StatusForbidden},
		{"from the tailnet over IPv6, which is a private address", "[fd7a:115c:a1e0::1]:5000", nil, http.StatusForbidden},
		{"from a private address of IPv6", "[fd00::1]:5000", nil, http.StatusForbidden},
		{"from a link-local address", "169.254.1.1:5000", nil, http.StatusForbidden},
		{"from what is no address", "gateway:5000", nil, http.StatusForbidden},
		{"through a funnel", "172.18.0.1:5000", func(r *http.Request) { r.Header.Set(funnelHeader, "?1") }, http.StatusForbidden},
		{"through a tunnel", "172.18.0.1:5000", func(r *http.Request) { r.Header.Set("Cf-Connecting-Ip", "203.0.113.7") }, http.StatusForbidden},
		{"from elsewhere", "203.0.113.7:5000", nil, http.StatusForbidden},
		{"with no address", "", nil, http.StatusForbidden},
		{"of another account", "172.18.0.1:5000", func(r *http.Request) { r.Header.Set(loginHeader, otherLogin) }, http.StatusForbidden},
		{"with no account", "172.18.0.1:5000", func(r *http.Request) { r.Header.Del(loginHeader) }, http.StatusForbidden},
		{"by another name", "172.18.0.1:5000", func(r *http.Request) { r.Host = "evil.example" }, http.StatusForbidden},
	} {
		r := servedRequest("GET", "/app/")
		r.RemoteAddr = tt.from
		if tt.change != nil {
			tt.change(r)
		}
		rec := httptest.NewRecorder()
		contained.ServeHTTP(rec, r)
		if rec.Code != tt.want {
			t.Errorf("in a container, %s: %d, want %d", tt.name, rec.Code, tt.want)
		}
	}
	// The pages that write are behind the same guard.
	b := newBooks(t)
	writing, _ := pagesHandler(t, b.pool, fx.Options(cmd.TailnetRecordModule(inContainer), fx.Provide(func() financerate.Source { return b.rates })))
	for from, want := range map[string]int{"172.18.0.1:5000": http.StatusOK, "203.0.113.7:5000": http.StatusForbidden, "[fd7a:115c:a1e0::1]:5000": http.StatusForbidden} {
		r := servedRequest("GET", "/app/expenses/new")
		r.RemoteAddr = from
		rec := httptest.NewRecorder()
		writing.ServeHTTP(rec, r)
		if rec.Code != want {
			t.Errorf("the page that writes, in a container, from %s: %d, want %d", from, rec.Code, want)
		}
	}
	// Not in a container, the network of one is not this machine.
	r := servedRequest("GET", "/app/")
	r.RemoteAddr = "172.18.0.1:5000"
	rec := httptest.NewRecorder()
	direct.ServeHTTP(rec, r)
	if rec.Code != http.StatusForbidden {
		t.Errorf("not in a container, from a private address: %d, want 403", rec.Code)
	}
}

// TestViewTailnetRefusesEveryRouteToAnotherAccount goes over every route the pages have.
func TestViewTailnetRefusesEveryRouteToAnotherAccount(t *testing.T) {
	handler, registry := pagesHandler(t, testpg.New(t), cmd.TailnetViewModule(tailnetOwner))
	pages, err := registry.Pages(
		func(*http.Request) (webserver.User, bool) { return webserver.User{}, true },
		func(next http.Handler) http.Handler { return next },
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages.Routes()) < 10 {
		t.Fatalf("%d routes, want all of them", len(pages.Routes()))
	}
	for _, route := range pages.Routes() {
		path := strings.NewReplacer("{$}", "", "{id}", "x", "{account}", "x").Replace(route.Pattern)
		r := servedRequest(http.MethodGet, path)
		r.Header.Set(loginHeader, otherLogin)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		if rec.Code != http.StatusForbidden {
			t.Errorf("GET %s by another account = %d, want 403", path, rec.Code)
		}
	}
}

// TestTheViewTailnetCommandListensOnThisMachineAndCannotWrite runs the app of the
// command, and asks it over a real connection.
func TestTheViewTailnetCommandListensOnThisMachineAndCannotWrite(t *testing.T) {
	port := freePort(t)
	var (
		out  bytes.Buffer
		pool *pgxpool.Pool
		cfg  config.Config
	)
	app := cmd.TailnetViewApp(config.Config{DatabaseURL: databaseURL(t, testpg.New(t)), Timezone: time.UTC}, tailnetOwner, port, &out, fx.Populate(&pool, &cfg))
	if err := app.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Stop(context.Background()) })

	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port)))
	if cfg.HTTPAddr != addr {
		t.Errorf("listens on %q, want %q: nothing but this machine", cfg.HTTPAddr, addr)
	}
	wantOnlyLoopback(t, port)
	if !strings.Contains(out.String(), addr) {
		t.Errorf("said %q, want the address %s", out.String(), addr)
	}
	// One connection for each request: none is left for the stop of the app to wait for.
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	for _, tt := range []struct {
		login string
		want  int
	}{{ownerLogin, http.StatusOK}, {otherLogin, http.StatusForbidden}, {"", http.StatusForbidden}} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+"/app/", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = tailnetHost
		if tt.login != "" {
			// As another writer of the header might: the server reads any case.
			req.Header["tailscale-user-login"] = []string{tt.login}
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != tt.want {
			t.Errorf("GET /app/ with login %q = %d, want %d", tt.login, res.StatusCode, tt.want)
		}
	}
	if _, err := pool.Exec(t.Context(), "DELETE FROM fin_transaction"); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Errorf("a write = %v, want PostgreSQL to refuse it as read-only", err)
	}
}

func TestViewTailnetDoesNotStartWithoutAnOwner(t *testing.T) {
	for name, owner := range map[string]config.Tailnet{
		"no account": {Host: tailnetHost},
		"no name":    {Login: ownerLogin},
	} {
		t.Run(name, func(t *testing.T) {
			app := cmd.TailnetViewApp(config.Config{DatabaseURL: databaseURL(t, testpg.New(t)), Timezone: time.UTC}, owner, freePort(t), &bytes.Buffer{})
			if err := app.Start(t.Context()); err == nil {
				_ = app.Stop(context.Background())
				t.Fatal("started, want it to refuse")
			}
		})
	}
}
