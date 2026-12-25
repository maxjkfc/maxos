// Package config reads the process configuration from environment variables.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	// The timezone database is embedded in the binary, so that the zone the
	// application is configured with loads on a machine that has none, such as the
	// runtime image.
	_ "time/tzdata"
)

// DefaultTimezone is the timezone of the application when MAXOS_TIMEZONE is not
// set.
const DefaultTimezone = "Asia/Taipei"

// Config is the process configuration. The MAXOS_* variables it is read from
// are listed in .env.example.
type Config struct {
	DatabaseURL      string
	HTTPAddr         string
	AccessTeamDomain string
	AccessAUD        string
	// ReadOnly makes transactions read-only by default (postgres.NewReadOnlyPool). No variable sets it: the command
	// that only reads does (`view`).
	ReadOnly bool
	// Timezone is where the user lives: it decides what day it is, so which
	// transactions have already happened and which are still to come.
	Timezone *time.Location
}

// Load reads the environment. Access settings are required only when
// requireAccess is true (the `serve` command). All missing required variables
// are reported together. MAXOS_TIMEZONE, when set, must name a timezone of the
// IANA database.
func Load(requireAccess bool) (Config, error) {
	c := Config{
		DatabaseURL:      os.Getenv("MAXOS_DATABASE_URL"),
		HTTPAddr:         os.Getenv("MAXOS_HTTP_ADDR"),
		AccessTeamDomain: strings.TrimRight(os.Getenv("MAXOS_ACCESS_TEAM_DOMAIN"), "/"),
		AccessAUD:        os.Getenv("MAXOS_ACCESS_AUD"),
	}
	if c.HTTPAddr == "" {
		c.HTTPAddr = ":8080"
	}

	var missing []string
	if c.DatabaseURL == "" {
		missing = append(missing, "MAXOS_DATABASE_URL")
	}
	if requireAccess {
		if c.AccessTeamDomain == "" {
			missing = append(missing, "MAXOS_ACCESS_TEAM_DOMAIN")
		}
		if c.AccessAUD == "" {
			missing = append(missing, "MAXOS_ACCESS_AUD")
		}
	}
	if len(missing) > 0 {
		return Config{}, fmt.Errorf("missing required environment variables: %s", strings.Join(missing, ", "))
	}

	zone := strings.TrimSpace(os.Getenv("MAXOS_TIMEZONE"))
	if zone == "" {
		zone = DefaultTimezone
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return Config{}, fmt.Errorf("MAXOS_TIMEZONE %q: %w", zone, err)
	}
	c.Timezone = loc
	return c, nil
}

// The environment variables of the model that is asked about the spending.
const (
	AnthropicKeyVariable   = "MAXOS_ANTHROPIC_API_KEY"
	AnthropicModelVariable = "MAXOS_ANTHROPIC_MODEL"
)

// Advisor is the model that is asked about the spending, and the key it is asked with.
type Advisor struct {
	// Key is a key of the Claude API. It is a secret: nothing logs or shows it.
	Key string
	// Model is the id of the model; empty leaves the choice to the adapter.
	Model string
}

// LoadAdvisor reads the settings of the model. Without a key there is none, and the pages
// that ask it are not there: it reports false.
func LoadAdvisor() (Advisor, bool) {
	a := Advisor{
		Key:   strings.TrimSpace(os.Getenv(AnthropicKeyVariable)),
		Model: strings.TrimSpace(os.Getenv(AnthropicModelVariable)),
	}
	return a, a.Key != ""
}

// The environment variables of the invoices.
const (
	InvosKeyVariable     = "MAXOS_INVOS_KEY"
	InvosAccountVariable = "MAXOS_INVOS_ACCOUNT"
	InvosSinceVariable   = "MAXOS_INVOS_SINCE"
)

// Invoices is where the owner's invoices are fetched from, and how they are noted.
type Invoices struct {
	// Key is a key of 發票存摺, which the owner makes in its app. It is a secret: nothing
	// logs or shows it.
	Key string
	// Account is the name of the account that the drafts charge.
	Account string
	// Since is the first day whose invoices are noted, a date at midnight UTC.
	Since time.Time
}

// LoadInvoices reads the settings of the invoices. Without a key there are none, and
// nothing fetches them: it reports false. A key has the form of one, and with it the
// account and the day to begin at are required: nothing is noted to an account that was
// not named, or from a day that was not chosen. An error does not repeat a value it refuses.
func LoadInvoices() (Invoices, bool, error) {
	i := Invoices{
		Key:     strings.TrimSpace(os.Getenv(InvosKeyVariable)),
		Account: strings.TrimSpace(os.Getenv(InvosAccountVariable)),
	}
	if i.Key == "" {
		return Invoices{}, false, nil
	}
	// A key of 發票存摺 begins so. Another secret that was put here by mistake is not sent
	// to it.
	if !strings.HasPrefix(i.Key, "inv_") || strings.ContainsFunc(i.Key, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return Invoices{}, false, fmt.Errorf("%s is not a key of 發票存摺, which begins with inv_", InvosKeyVariable)
	}
	since := strings.TrimSpace(os.Getenv(InvosSinceVariable))
	var missing []string
	if i.Account == "" {
		missing = append(missing, InvosAccountVariable)
	}
	if since == "" {
		missing = append(missing, InvosSinceVariable)
	}
	if len(missing) > 0 {
		return Invoices{}, false, fmt.Errorf("%s is set, and these are missing: %s", InvosKeyVariable, strings.Join(missing, ", "))
	}
	day, err := time.Parse(time.DateOnly, since)
	if err != nil {
		return Invoices{}, false, fmt.Errorf("%s must be a day written as 2026-11-01", InvosSinceVariable)
	}
	i.Since = day
	return i, true, nil
}

// The environment variables of `view tailnet`.
const (
	TailscaleHostVariable  = "MAXOS_TAILSCALE_HOST"
	TailscaleLoginVariable = "MAXOS_TAILSCALE_LOGIN"
)

// Tailnet is who may read the pages through `tailscale serve`, and by which name. Both
// are personal data: they are settings, and no default.
type Tailnet struct {
	// Host is the full name of this machine in the tailnet, such as
	// mac-mini.example-tailnet.ts.net, with no final dot.
	Host string
	// Login is the login name of the owner's Tailscale account, as Tailscale writes it.
	Login string
	// Container says that the pages run in a container whose port the machine that runs
	// `tailscale serve` publishes to itself only. It is no setting of the environment: the
	// command says it.
	Container bool
	// MCP says that the tools are served beside the pages, at /mcp. The command says it.
	MCP bool
}

// LoadTailnet reads the settings of `view tailnet`, apart from Load: no other command
// needs them. Both are required, and they are reported together when missing. An error
// does not repeat the value it refuses.
func LoadTailnet() (Tailnet, error) {
	t := Tailnet{
		// `tailscale status --json` writes the name with a final dot.
		Host:  strings.TrimSuffix(strings.TrimSpace(os.Getenv(TailscaleHostVariable)), "."),
		Login: strings.TrimSpace(os.Getenv(TailscaleLoginVariable)),
	}
	var missing []string
	if t.Host == "" {
		missing = append(missing, TailscaleHostVariable)
	}
	if t.Login == "" {
		missing = append(missing, TailscaleLoginVariable)
	}
	if len(missing) > 0 {
		return Tailnet{}, fmt.Errorf("missing required environment variables: %s", strings.Join(missing, ", "))
	}
	// Serve answers only to names of the tailnet. An address or localhost here would let
	// a page in a browser of this machine send the name the guard looks for.
	name, ok := strings.CutSuffix(strings.ToLower(t.Host), ".ts.net")
	if !ok || strings.ContainsAny(name, "/:@ ") {
		return Tailnet{}, fmt.Errorf("%s must be the full name of this machine in the tailnet, such as mac-mini.example-tailnet.ts.net, with no https://, port or path", TailscaleHostVariable)
	}
	return t, nil
}

// MozeDirVariable names the environment variable that says where the files of a MOZE
// import are.
const MozeDirVariable = "MAXOS_MOZE_DIR"

// MozeDir is the directory that holds the files of a MOZE import: the export
// (MOZE_*.csv, the newest of them), the mapping (mapping.yaml) and the rates
// (rates.csv). MAXOS_MOZE_DIR, when set, names it; otherwise it is
// ~/.config/maxos/moze. It is read apart from Load, which needs the database: the
// plan of an import is made with none.
func MozeDir() (string, error) {
	if dir := strings.TrimSpace(os.Getenv(MozeDirVariable)); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("%s is not set, and the home directory is not known: %w", MozeDirVariable, err)
	}
	return filepath.Join(home, ".config", "maxos", "moze"), nil
}
