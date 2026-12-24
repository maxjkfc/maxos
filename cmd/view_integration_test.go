package cmd_test

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/fx"

	financeclock "github.com/maxjkfc/maxos/app/finance/usecase/port/out/clock"
	"github.com/maxjkfc/maxos/cmd"
	"github.com/maxjkfc/maxos/internal/testpg"
	"github.com/maxjkfc/maxos/pkg/postgres"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

// viewHandler is what view serves, on pool, with the clock of the tests and no prices.
func viewHandler(t *testing.T, pool *pgxpool.Pool) (http.Handler, *webserver.Registry) {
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
		cmd.ViewModule(),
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

// readOnly opens the database of pool again as view does.
func readOnly(t *testing.T, pool *pgxpool.Pool) *pgxpool.Pool {
	t.Helper()
	var name string
	if err := pool.QueryRow(t.Context(), "SELECT current_database()").Scan(&name); err != nil {
		t.Fatal(err)
	}
	c := pool.Config().ConnConfig
	ro, err := postgres.NewReadOnlyPool(context.Background(),
		"postgres://"+c.User+"@"+net.JoinHostPort(c.Host, strconv.Itoa(int(c.Port)))+"/"+name+"?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ro.Close)
	return ro
}

// TestViewShowsEveryPageWithADatabaseThatRefusesToWrite reads every page that needs no id:
// none of them writes, not even in passing.
func TestViewShowsEveryPageWithADatabaseThatRefusesToWrite(t *testing.T) {
	pool := readOnly(t, testpg.New(t))
	if _, err := pool.Exec(t.Context(), "DELETE FROM fin_transaction"); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("a write = %v, want PostgreSQL to refuse it as read-only", err)
	}
	handler, registry := viewHandler(t, pool)
	allowed := func(next http.Handler) http.Handler { return next }
	pages, err := registry.Pages(func(*http.Request) (webserver.User, bool) { return webserver.User{}, true }, allowed)
	if err != nil {
		t.Fatal(err)
	}
	read := 0
	for _, route := range pages.Routes() {
		if strings.Contains(route.Pattern, "{") || route.Pattern == webserver.Prefix {
			continue
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, localRequest(http.MethodGet, route.Pattern, "127.0.0.1:8090", "127.0.0.1:5000"))
		if rec.Code != http.StatusOK && route.Pattern != webserver.Prefix+"/" {
			t.Errorf("GET %s = %d, want 200", route.Pattern, rec.Code)
		}
		wantSecurityHeaders(t, "GET "+route.Pattern, rec.Header())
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
