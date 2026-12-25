package cmd

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"go.uber.org/fx"

	"github.com/maxjkfc/maxos/pkg/config"
	"github.com/maxjkfc/maxos/pkg/mcpserver"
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
	var (
		port      uint16
		record    bool
		container bool
		tools     bool
	)
	cmd := &cobra.Command{
		Use:   "tailnet",
		Short: "Show the pages to the owner's Tailscale account, through `tailscale serve`; read-only unless --record",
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
			// A mistake, not an attack, is what this stops: with the option on a machine
			// the pages would listen on every interface of it, for anyone near.
			if container && !inContainer() {
				return errors.New("--container is for a container: on a machine, run without it, and the pages listen on 127.0.0.1 only")
			}
			if tools && !record {
				return errors.New("--mcp needs --record: the tools write")
			}
			owner.Container, owner.MCP = container, tools
			if record {
				// The pages that ask a model are there when it has a key.
				var more []fx.Option
				model, asks := config.LoadAdvisor()
				if asks {
					more = append(more, ModelModule(model))
				}
				// The invoices are fetched when there is a key of where they are kept. A
				// model is what tells the category of each: a key of the invoices without
				// one of the model is a setting that would do nothing, and is said.
				source, fetches, err := config.LoadInvoices()
				switch {
				case err != nil:
					return err
				case fetches && !asks:
					return fmt.Errorf("%s is set, and %s is not: the invoices need a model to tell their categories", config.InvosKeyVariable, config.AnthropicKeyVariable)
				case fetches:
					more = append(more, InvoiceModule(source))
				}
				return runUntilStopped(TailnetRecordApp(cfg, owner, port, cmd.OutOrStdout(), more...))
			}
			return runUntilStopped(TailnetViewApp(cfg, owner, port, cmd.OutOrStdout()))
		},
	}
	cmd.Flags().BoolVar(&record, "record", false, "also let the owner note expenses, incomes and transfers as drafts, and confirm or discard noted drafts")
	cmd.Flags().BoolVar(&container, "container", false, "run in a container whose port is published to 127.0.0.1 of the machine that runs `tailscale serve`, and to nothing else: listen on every address of the container, and take requests from the private addresses of its network")
	cmd.Flags().BoolVar(&tools, "mcp", false, "with --record, also serve the MCP tools at /mcp to the owner's Tailscale account: all of them, which confirm, void and change what the pages cannot")
	// Not the port of view, so that both can run.
	cmd.Flags().Uint16Var(&port, "port", 8091, "port to listen on")
	return cmd
}

// TailnetViewApp is the app that view tailnet runs: the app of view, on this machine
// only as well (in a container: on every address of the container, see onlyTheOwner),
// for what `tailscale serve` passes on for owner.
func TailnetViewApp(cfg config.Config, owner config.Tailnet, port uint16, out io.Writer, more ...fx.Option) *fx.App {
	return localApp(cfg, tailnetHost(owner), port, true, TailnetViewModule(owner), func(addr string) string {
		return fmt.Sprintf("\n  listening on %s, for `tailscale serve` to forward to\n\n  Ctrl-C to stop\n\n", addr)
	}, out, more...)
}

// TailnetRecordApp is the app that view tailnet --record runs: that of view tailnet,
// with a connection that writes, and the page that notes a transaction as a draft and
// confirms or discards the drafts that were noted. It is the only app whose pages write.
func TailnetRecordApp(cfg config.Config, owner config.Tailnet, port uint16, out io.Writer, more ...fx.Option) *fx.App {
	return localApp(cfg, tailnetHost(owner), port, false, TailnetRecordModule(owner), func(addr string) string {
		also := ""
		if owner.MCP {
			also = "\n  the MCP tools are at /mcp, for the same account"
		}
		return fmt.Sprintf("\n  listening on %s, for `tailscale serve` to forward to\n  the owner can note transactions: these pages write%s\n\n  Ctrl-C to stop\n\n", addr, also)
	}, out, more...)
}

// TailnetRecordModule provides what view tailnet --record serves, for owner: the pages
// with their one form, and the use cases behind it. It needs what TailnetViewModule
// needs, and a rate.Source (RateModule). The key of the forms is made as the app starts,
// so the forms of the pages that were open before have to be loaded again.
//
// With owner.MCP the tools are served too, at /mcp, behind the same guard: to whoever the
// pages are shown to, and to nothing that a browser sends (notFromABrowser).
func TailnetRecordModule(owner config.Tailnet) fx.Option {
	type params struct {
		fx.In
		Pages *webserver.Registry
		Tools *mcpserver.Registry `optional:"true"`
	}
	module := fx.Options(
		InboxModule(),
		BookkeepingModule(),
		fx.Provide(func(p params) (http.Handler, error) {
			if owner.Host == "" || owner.Login == "" {
				return nil, errors.New("the pages for the tailnet need the name of this machine and the account of the owner: they are never served without them")
			}
			key := make([]byte, 32)
			if _, err := rand.Read(key); err != nil {
				return nil, fmt.Errorf("make the key of the forms: %w", err)
			}
			var tools http.Handler
			if owner.MCP {
				if p.Tools == nil {
					return nil, errors.New("the tools were asked for, and the app has none")
				}
				// The guard has checked the name that the request was sent to.
				tools = notFromABrowser(p.Tools.HTTPHandlerBehindProxy(func(*http.Request) (mcpserver.Caller, bool) {
					return mcpserver.Caller{Source: "mcp-tailnet", Actor: owner.Login}, true
				}))
			}
			return pagesAnd(p.Pages, owner.Login, onlyTheOwner(owner), key, tools)
		}),
	)
	if owner.MCP {
		module = fx.Options(module, MCPModule())
	}
	return module
}

// notFromABrowser refuses what a browser sends. `tailscale serve` says who a request is
// from by the device it comes from, not by anything the sender holds, so a page of any
// web site, open in a browser of the owner, would be the owner to the tools. A browser
// says where such a request comes from (Origin, on every request that writes across
// sites) and what it is to (Sec-Fetch-Site, Sec-Fetch-Dest); a client of the tools says
// none of these. Sec-Fetch-Mode is not asked about: the fetch of Node says it on every
// request, and a browser that says it says Sec-Fetch-Site too.
//
// What is left for a browser that says none of them is what the SDK takes: only a POST
// whose Content-Type is application/json, which a page of another site cannot send
// without asking first (a preflight, which has an Origin).
func notFromABrowser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, name := range []string{"Origin", "Sec-Fetch-Site", "Sec-Fetch-Dest"} {
			if _, ok := r.Header[name]; ok {
				http.Error(w, "forbidden: the tools are not for a browser", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// TailnetViewModule provides what view tailnet serves: the pages, and nothing that
// writes, for owner. It needs the registry of the pages (WebModule).
func TailnetViewModule(owner config.Tailnet) fx.Option {
	return fx.Provide(func(pages *webserver.Registry) (http.Handler, error) {
		// An empty login would be matched by an empty header.
		if owner.Host == "" || owner.Login == "" {
			return nil, errors.New("the pages for the tailnet need the name of this machine and the account of the owner: they are never served without them")
		}
		return pagesOnly(pages, owner.Login, onlyTheOwner(owner), nil)
	})
}

// onlyTheOwner refuses a request unless `tailscale serve` on this machine passed it on
// for a device of owner, who asked for this machine by its name in the tailnet.
//
// The headers are the word of whoever connects to the port. That is `tailscale serve`,
// or any program on this machine, which can write them as it likes: nothing here tells
// the two apart.
//
// In a container (owner.Container) the request does not come from the container itself
// but from the network of the container, through the port that the machine publishes: it
// is taken from a private address. What keeps others out is then not here: the port has
// to be published to 127.0.0.1 of the machine only, and nothing that is not trusted may
// be on the network of the container.
func onlyTheOwner(owner config.Tailnet) webserver.Guard {
	from := fromLoopback
	if owner.Container {
		from = fromOwnNetwork
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !from(r.RemoteAddr) || !namesHost(r.Host, owner.Host) || !saysOwner(r.Header, owner.Login) {
				http.Error(w, "forbidden: only the owner, through tailscale serve", http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// tailnetHost is the address that the pages for the tailnet listen on: this machine, or
// in a container every address of it, which only its network reaches.
func tailnetHost(owner config.Tailnet) string {
	if owner.Container {
		return "0.0.0.0"
	}
	return viewHost
}

// fromOwnNetwork reports whether a request comes from the container itself or from a
// private IPv4 address, as what the machine passes on through a published port does. No
// IPv6 address but loopback is taken: the addresses of a tailnet are private ones.
func fromOwnNetwork(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip.IsLoopback() || ip.To4() != nil && ip.IsPrivate()
}

// inContainer reports whether the program runs in a container, by the file that Docker
// or Podman leaves in one.
func inContainer() bool {
	for _, mark := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(mark); err == nil {
			return true
		}
	}
	return false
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
