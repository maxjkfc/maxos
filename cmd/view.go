package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"

	"github.com/spf13/cobra"
	"go.uber.org/fx"

	"github.com/maxjkfc/maxos/pkg/config"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

// viewHost is the only address that view listens on: this machine. It is not a setting,
// because the pages it serves ask nobody who they are, or take the word of a proxy on
// this machine for it (`view tailnet`).
const viewHost = "127.0.0.1"

func newViewCmd() *cobra.Command {
	var port uint16
	cmd := &cobra.Command{
		Use:   "view",
		Short: "Show the read-only pages on this machine only, with no sign-in",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load(false)
			if err != nil {
				return err
			}
			if port == 0 {
				return errors.New("--port must be a port from 1 to 65535")
			}
			return runUntilStopped(ViewApp(cfg, port, cmd.OutOrStdout()))
		},
	}
	cmd.Flags().Uint16Var(&port, "port", 8090, "port to listen on")
	cmd.AddCommand(newViewTailnetCmd())
	return cmd
}

// ViewApp is the app that view runs: the pages of the database of cfg on port of this
// machine, which it says on out once it listens. A test runs it as well, with more
// options, so that what it checks is what the command starts.
func ViewApp(cfg config.Config, port uint16, out io.Writer, more ...fx.Option) *fx.App {
	return localApp(cfg, viewHost, port, true, ViewModule(), func(addr string) string {
		return fmt.Sprintf("\n  http://%s%s/\n\n  Ctrl-C to stop\n\n", addr, webserver.Prefix)
	}, out, more...)
}

// localApp is the pages of the database of cfg, served on port of host (this machine, but
// for `view tailnet --container`) by the handler that handler provides. With readOnly the connection cannot write, which is
// how every app but that of `view tailnet --record` runs. Once it listens it says on out
// what banner makes of the address.
func localApp(cfg config.Config, host string, port uint16, readOnly bool, handler fx.Option, banner func(addr string) string, out io.Writer, more ...fx.Option) *fx.App {
	cfg.HTTPAddr = net.JoinHostPort(host, strconv.Itoa(int(port)))
	cfg.ReadOnly = readOnly
	return fx.New(
		fx.Supply(cfg),
		InfraModule(),
		CatalogModule(),
		FinanceModule(),
		RateModule(),
		WebModule(),
		handler,
		fx.Invoke(serveHTTP, func(lc fx.Lifecycle) { sayWhere(lc, out, banner(cfg.HTTPAddr)) }),
		fx.Options(more...),
	)
}

// sayWhere prints banner once the server listens.
func sayWhere(lc fx.Lifecycle, out io.Writer, banner string) {
	lc.Append(fx.StartHook(func(context.Context) error {
		_, err := io.WriteString(out, banner)
		return err
	}))
}

// ViewModule provides what view serves: the pages, and nothing that writes. It needs the
// registry of the pages (WebModule).
func ViewModule() fx.Option {
	return fx.Provide(newViewHandler)
}

// newViewHandler is the pages for whoever sits at this machine. There is no token to
// check, so what stands in front of them is onlyThisMachine.
func newViewHandler(pages *webserver.Registry) (http.Handler, error) {
	return pagesOnly(pages, "本機", onlyThisMachine, nil)
}

// pagesOnly is the pages and nothing else, with guard in front of all of them and of
// what the mux answers on its own; user is who a page says is signed in. The MCP
// endpoint is not here. The pages only read unless formKey is given, which is the key
// of the forms of pages that write (webserver.Registry.PagesThatWrite).
func pagesOnly(pages *webserver.Registry, user string, guard webserver.Guard, formKey []byte) (http.Handler, error) {
	return pagesAnd(pages, user, guard, formKey, nil)
}

// pagesAnd is pagesOnly, with tools at /mcp when it is given: behind the same guard, and
// never kept by what passes the answer on.
func pagesAnd(pages *webserver.Registry, user string, guard webserver.Guard, formKey []byte, tools http.Handler) (http.Handler, error) {
	userOf := func(*http.Request) (webserver.User, bool) {
		return webserver.User{Name: user}, true
	}
	build := func() (*webserver.Pages, error) { return pages.Pages(userOf, guard) }
	if formKey != nil {
		build = func() (*webserver.Pages, error) { return pages.PagesThatWrite(userOf, guard, formKey) }
	}
	web, err := build()
	if err != nil {
		return nil, fmt.Errorf("build the pages: %w", err)
	}
	mux := http.NewServeMux()
	mux.Handle(webserver.Prefix+"/", web)
	mux.Handle(webserver.Prefix, web)
	mux.Handle("GET /{$}", http.RedirectHandler(webserver.Prefix+"/", http.StatusFound))
	if tools != nil {
		mux.Handle("/mcp", webserver.NoStore(tools))
	}
	return webserver.Secure(guard(mux)), nil
}

// onlyThisMachine refuses a request that did not come from this machine, or that was not
// sent to it by name. The second is what a web site elsewhere can do through the browser
// of the owner: point a name of its own at 127.0.0.1 and read the answer as its own page
// (DNS rebinding). The browser then sends that name as the Host.
//
// A request that a proxy or a tunnel says it passes on is refused too. That is only a
// help against a mistake: a proxy on this machine that says nothing and rewrites the Host
// cannot be told from the browser of the owner, so none may be pointed at view.
func onlyThisMachine(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !fromLoopback(r.RemoteAddr) || !namesThisMachine(r.Host) || passedOn(r.Header) {
			http.Error(w, "forbidden: only from this machine", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func fromLoopback(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	return err == nil && net.ParseIP(host).IsLoopback()
}

// passedOn reports whether a proxy says it passes the request on for someone else.
func passedOn(h http.Header) bool {
	for _, name := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "Cf-Connecting-Ip"} {
		if h.Get(name) != "" {
			return true
		}
	}
	return false
}

func namesThisMachine(host string) bool {
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	return host == viewHost || host == "localhost"
}
