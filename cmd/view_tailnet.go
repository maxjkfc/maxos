package cmd

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"

	"github.com/spf13/cobra"
	"go.uber.org/fx"

	"github.com/maxjkfc/maxos/pkg/config"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

// What `tailscale serve` says of a request it passes on. It removes what a client sends
// under these names and sets its own: the login of the person the sending device belongs
// to, none for a tagged device, and for a request from the internet (Funnel) no login
// but the mark. https://tailscale.com/kb/1312/serve#identity-headers
//
// Only its web server does that. Its TCP forwarders (--tcp, --tls-terminated-tcp) pass
// on what the client sent, so none may be pointed at this port.
const (
	tailscaleLoginHeader  = "Tailscale-User-Login"
	tailscaleFunnelHeader = "Tailscale-Funnel-Request"
)

func newViewTailnetCmd() *cobra.Command {
	var port uint16
	cmd := &cobra.Command{
		Use:   "tailnet",
		Short: "Show the read-only pages to the owner's Tailscale account, through `tailscale serve`",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load(false)
			if err != nil {
				return err
			}
			owner, err := config.LoadTailnet()
			if err != nil {
				return err
			}
			if port == 0 {
				return errors.New("--port must be a port from 1 to 65535")
			}
			return runUntilStopped(TailnetViewApp(cfg, owner, port, cmd.OutOrStdout()))
		},
	}
	// Not the port of view, so that both can run.
	cmd.Flags().Uint16Var(&port, "port", 8091, "port to listen on")
	return cmd
}

// TailnetViewApp is the app that view tailnet runs: the app of view, on this machine
// only as well, for what `tailscale serve` passes on for owner.
func TailnetViewApp(cfg config.Config, owner config.Tailnet, port uint16, out io.Writer, more ...fx.Option) *fx.App {
	return localApp(cfg, port, TailnetViewModule(owner), func(addr string) string {
		return fmt.Sprintf("\n  listening on %s, for `tailscale serve` to forward to\n\n  Ctrl-C to stop\n\n", addr)
	}, out, more...)
}

// TailnetViewModule provides what view tailnet serves: the pages, and nothing that
// writes, for owner. It needs the registry of the pages (WebModule).
func TailnetViewModule(owner config.Tailnet) fx.Option {
	return fx.Provide(func(pages *webserver.Registry) (http.Handler, error) {
		// An empty login would be matched by an empty header.
		if owner.Host == "" || owner.Login == "" {
			return nil, errors.New("the pages for the tailnet need the name of this machine and the account of the owner: they are never served without them")
		}
		return pagesOnly(pages, owner.Login, onlyTheOwner(owner))
	})
}

// onlyTheOwner refuses a request unless `tailscale serve` on this machine passed it on
// for a device of owner, who asked for this machine by its name in the tailnet.
//
// The headers are the word of whoever connects to the port. That is `tailscale serve`,
// or any program on this machine, which can write them as it likes: nothing here tells
// the two apart.
func onlyTheOwner(owner config.Tailnet) webserver.Guard {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !fromLoopback(r.RemoteAddr) || !namesHost(r.Host, owner.Host) || !saysOwner(r.Header, owner.Login) {
				http.Error(w, "forbidden: only the owner, through tailscale serve", http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// namesHost reports whether the Host of a request is name, with or without a port. A
// web site elsewhere that points a name of its own at this machine sends that name.
func namesHost(host, name string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.EqualFold(host, name)
}

// saysOwner reports whether the headers name login as the account, once and alone. A
// request from Funnel never does, and neither does one that another proxy or a
// Cloudflare tunnel says it passes on: that is only a help against a mistake, as for view.
func saysOwner(h http.Header, login string) bool {
	logins := h.Values(tailscaleLoginHeader)
	if len(logins) != 1 || logins[0] != login {
		return false
	}
	for _, name := range []string{tailscaleFunnelHeader, "Forwarded", "Cf-Connecting-Ip"} {
		if _, ok := h[name]; ok {
			return false
		}
	}
	return true
}
