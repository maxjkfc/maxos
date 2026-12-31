package cmd_test

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/fx"

	financeclock "github.com/maxjkfc/maxos/app/finance/usecase/port/out/clock"
	"github.com/maxjkfc/maxos/cmd"
	"github.com/maxjkfc/maxos/internal/testpg"
	"github.com/maxjkfc/maxos/pkg/config"
	"github.com/maxjkfc/maxos/pkg/postgres"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

// viewHandler is what view serves, on pool, with the clock of the tests and no prices.
func viewHandler(t *testing.T, pool *pgxpool.Pool) (http.Handler, *webserver.Registry) {
	t.Helper()
	return pagesHandler(t, pool, cmd.ViewModule())
}

// pagesHandler is what module serves of the pages, on pool, as viewHandler.
func pagesHandler(t *testing.T, pool *pgxpool.Pool, module fx.Option) (http.Handler, *webserver.Registry) {
	t.Helper()
	var (
		handler http.Handler
		pages   *webserver.Registry
	)
	app := fx.New(
		fx.NopLogger,
		fx.Supply(pool),
		fx.Provide(
			func() financeclock.Clock { return newTestClock(day) },
			func() *slog.Logger { return slog.New(slog.DiscardHandler) },
		),
		cmd.CatalogModule(),
		cmd.FinanceModule(),
		cmd.WebModule(),
		module,
		historyOption(nil),
		fx.Populate(&handler, &pages),
	)
	if err := app.Err(); err != nil {
		t.Fatalf("assemble the modules: %v", err)
	}
	return handler, pages
}

func localRequest(method, path, host, from string) *http.Request {
	r := httptest.NewRequest(method, path, nil)
	r.Host, r.RemoteAddr = host, from
	return r
}

// databaseURL is the URL of the database of pool; the password comes from the environment.
func databaseURL(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	var name string
	if err := pool.QueryRow(t.Context(), "SELECT current_database()").Scan(&name); err != nil {
		t.Fatal(err)
	}
	c := pool.Config().ConnConfig
	return "postgres://" + c.User + "@" + net.JoinHostPort(c.Host, strconv.Itoa(int(c.Port))) + "/" + name + "?sslmode=disable"
}

func freePort(t *testing.T) uint16 {
	t.Helper()
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := uint16(free.Addr().(*net.TCPAddr).Port)
	_ = free.Close()
	return port
}

// wantOnlyLoopback dials port on the other addresses of this machine, by which others
// reach it, the tailnet among them: nothing may answer. It looks at the socket itself. A
// machine with no network has none to try.
func wantOnlyLoopback(t *testing.T, port uint16) {
	t.Helper()
	others, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, other := range others {
		ip, ok := other.(*net.IPNet)
		if !ok || ip.IP.IsLoopback() || ip.IP.To4() == nil {
			continue
		}
		conn, err := net.DialTimeout("tcp", net.JoinHostPort(ip.IP.String(), strconv.Itoa(int(port))), time.Second)
		if err == nil {
			_ = conn.Close()
			t.Errorf("%s answers on the port of the pages, want only 127.0.0.1 to", ip.IP)
		}
	}
}

// TestTheViewCommandListensOnThisMachineAndCannotWrite runs the app of the command.
func TestTheViewCommandListensOnThisMachineAndCannotWrite(t *testing.T) {
	port := freePort(t)
	var (
		out  bytes.Buffer
		pool *pgxpool.Pool
		cfg  config.Config
	)
	app := cmd.ViewApp(config.Config{DatabaseURL: databaseURL(t, testpg.New(t)), Timezone: time.UTC}, port, &out, fx.Populate(&pool, &cfg))
	if err := app.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Stop(context.Background()) })

	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port)))
	if cfg.HTTPAddr != addr {
		t.Errorf("listens on %q, want %q: nothing but this machine", cfg.HTTPAddr, addr)
	}
	wantOnlyLoopback(t, port)
	url := "http://" + addr + "/app/"
	if !strings.Contains(out.String(), url) {
		t.Errorf("said %q, want the address %s", out.String(), url)
	}
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Errorf("GET %s = %d, want 200", url, res.StatusCode)
	}
	if _, err := pool.Exec(t.Context(), "DELETE FROM fin_transaction"); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Errorf("a write = %v, want PostgreSQL to refuse it as read-only", err)
	}
}

// TestViewShowsEveryPageWithADatabaseThatRefusesToWrite reads every page that needs no id:
// none of them writes, not even in passing.
func TestViewShowsEveryPageWithADatabaseThatRefusesToWrite(t *testing.T) {
	pool, err := postgres.NewReadOnlyPool(context.Background(), databaseURL(t, testpg.New(t)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	handler, registry := viewHandler(t, pool)
	allowed := func(next http.Handler) http.Handler { return next }
	pages, err := registry.Pages(func(*http.Request) (webserver.User, bool) { return webserver.User{}, true }, allowed)
	if err != nil {
		t.Fatal(err)
	}
	read := 0
	for _, route := range pages.Routes() {
		path := strings.TrimSuffix(route.Pattern, "{$}")
		// What needs an id, the redirect to the home page, the link that folds the column
		// and sends back, and the 404 of any other path.
		if strings.Contains(path, "{") || route.Pattern == webserver.Prefix || route.Pattern == webserver.Prefix+"/side" || route.Pattern == webserver.Prefix+"/" {
			continue
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, localRequest(http.MethodGet, path, "127.0.0.1:8090", "127.0.0.1:5000"))
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", path, rec.Code)
		}
		// The style sheet is the one answer a browser may keep; asked for without its
		// version, as here, it is to be checked again each time.
		cacheControl := "no-store"
		if path == webserver.StylesheetPath {
			cacheControl = "private, no-cache"
		}
		wantHeaders(t, "GET "+path, rec.Header(), cacheControl)
		read++
	}
	if read < 10 {
		t.Errorf("read %d pages, want all of them", read)
	}
}

func TestViewAnswersOnlyThisMachine(t *testing.T) {
	handler, _ := viewHandler(t, testpg.New(t))
	const here = "127.0.0.1:5000"
	for _, tt := range []struct {
		name, method, path, host, from string
		want                           int
	}{
		{"by address", "GET", "/app/", "127.0.0.1:8090", here, http.StatusOK},
		{"by name", "GET", "/app/", "localhost:8090", here, http.StatusOK},
		{"the root leads to the pages", "GET", "/", "127.0.0.1:8090", here, http.StatusFound},
		{"a name of another site that points here", "GET", "/app/", "evil.example:8090", here, http.StatusForbidden},
		{"a name that only starts like this machine", "GET", "/app/", "127.0.0.1.evil.example", here, http.StatusForbidden},
		{"no host", "GET", "/app/", "", here, http.StatusForbidden},
		{"another machine", "GET", "/app/", "127.0.0.1:8090", "192.168.1.9:5000", http.StatusForbidden},
		{"another machine, a path the mux answers", "GET", "//app", "127.0.0.1:8090", "192.168.1.9:5000", http.StatusForbidden},
		{"the tools are not here", "GET", "/mcp", "127.0.0.1:8090", here, http.StatusNotFound},
		{"nothing is written", "POST", "/app/", "127.0.0.1:8090", here, http.StatusMethodNotAllowed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, localRequest(tt.method, tt.path, tt.host, tt.from))
			if rec.Code != tt.want {
				t.Errorf("%s %s = %d, want %d", tt.method, tt.path, rec.Code, tt.want)
			}
			wantSecurityHeaders(t, tt.name, rec.Header())
		})
	}
}

func TestViewRefusesWhatAProxyPassesOn(t *testing.T) {
	handler, _ := viewHandler(t, testpg.New(t))
	for _, name := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "Cf-Connecting-Ip"} {
		r := localRequest(http.MethodGet, "/app/", "127.0.0.1:8090", "127.0.0.1:5000")
		r.Header.Set(name, "203.0.113.7")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		if rec.Code != http.StatusForbidden {
			t.Errorf("a request with %s = %d, want 403", name, rec.Code)
		}
	}
}
