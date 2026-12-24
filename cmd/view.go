package cmd

import (
	"context"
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
// because the pages it serves ask nobody who they are.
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
			cfg.HTTPAddr = net.JoinHostPort(viewHost, strconv.Itoa(int(port)))
			cfg.ReadOnly = true
			return runUntilStopped(fx.New(
				fx.Supply(cfg),
				InfraModule(),
				CatalogModule(),
				FinanceModule(),
				RateModule(),
				WebModule(),
				ViewModule(),
				fx.Invoke(serveHTTP, func(lc fx.Lifecycle) { sayWhere(lc, cmd.OutOrStdout(), cfg.HTTPAddr) }),
			))
		},
	}
	cmd.Flags().Uint16Var(&port, "port", 8090, "port to listen on")
	return cmd
}

// sayWhere prints the address of the pages once the server listens.
func sayWhere(lc fx.Lifecycle, out io.Writer, addr string) {
	lc.Append(fx.StartHook(func(context.Context) error {
		_, err := fmt.Fprintf(out, "\n  http://%s%s/\n\n  Ctrl-C to stop\n\n", addr, webserver.Prefix)
		return err
	}))
}

// ViewModule provides what view serves: the pages, and nothing that writes. It needs the
// registry of the pages (WebModule).
func ViewModule() fx.Option {
	return fx.Provide(newViewHandler)
}

// newViewHandler is the pages for whoever sits at this machine. There is no token to
// check, so what stands in front of them is onlyThisMachine. The MCP endpoint is not
// here: its tools write.
func newViewHandler(pages *webserver.Registry) (http.Handler, error) {
	web, err := pages.Pages(func(*http.Request) (webserver.User, bool) {
		return webserver.User{Name: "本機"}, true
	}, onlyThisMachine)
	if err != nil {
		return nil, fmt.Errorf("build the pages: %w", err)
	}
	mux := http.NewServeMux()
	mux.Handle(webserver.Prefix+"/", web)
	mux.Handle(webserver.Prefix, web)
	mux.Handle("GET /{$}", http.RedirectHandler(webserver.Prefix+"/", http.StatusFound))
	return webserver.Secure(onlyThisMachine(mux)), nil
}

// onlyThisMachine refuses a request that did not come from this machine, or that was not
// sent to it by name. The second is what a web site elsewhere can do through the browser
// of the owner: point a name of its own at 127.0.0.1 and read the answer as its own page
// (DNS rebinding). The browser then sends that name as the Host. It also refuses what a
// tunnel or a proxy passes on for a public name.
func onlyThisMachine(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !fromLoopback(r.RemoteAddr) || !namesThisMachine(r.Host) {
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

func namesThisMachine(host string) bool {
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	return host == viewHost || host == "localhost"
}
