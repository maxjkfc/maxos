package cmd

import (
	"bytes"
	"strings"
	"testing"
)

// TestTheToolsAreOnlyServedWithThePagesThatWrite: the tools write, so --mcp without
// --record is refused before anything is started.
func TestTheToolsAreOnlyServedWithThePagesThatWrite(t *testing.T) {
	t.Setenv("MAXOS_DATABASE_URL", "postgres://nobody@127.0.0.1:1/none")
	t.Setenv("MAXOS_TAILSCALE_HOST", "mac-mini.example-tailnet.ts.net")
	t.Setenv("MAXOS_TAILSCALE_LOGIN", "you@example.com")
	root := newRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"view", "tailnet", "--mcp"})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "--mcp needs --record") {
		t.Errorf("view tailnet --mcp: %v, want it refused for lack of --record", err)
	}
}

// A key of the invoices that would do nothing is said before anything is started: without
// a key of the model, which tells the category of an invoice, or without the account and
// the day that the drafts need. Neither key is repeated.
func TestSettingsOfTheInvoicesThatWouldDoNothingAreRefused(t *testing.T) {
	for name, tt := range map[string]struct {
		model, account, since string
		want                  []string
	}{
		"no key of the model":  {"", "聯邦卡", "2026-11-01", []string{"MAXOS_INVOS_KEY", "MAXOS_ANTHROPIC_API_KEY"}},
		"no account":           {"sk-ant-secret", "", "2026-11-01", []string{"MAXOS_INVOS_ACCOUNT"}},
		"a day that is no day": {"sk-ant-secret", "聯邦卡", "November", []string{"MAXOS_INVOS_SINCE"}},
	} {
		t.Setenv("MAXOS_DATABASE_URL", "postgres://nobody@127.0.0.1:1/none")
		t.Setenv("MAXOS_TAILSCALE_HOST", "mac-mini.example-tailnet.ts.net")
		t.Setenv("MAXOS_TAILSCALE_LOGIN", "you@example.com")
		t.Setenv("MAXOS_ANTHROPIC_API_KEY", tt.model)
		t.Setenv("MAXOS_INVOS_KEY", "inv_secret")
		t.Setenv("MAXOS_INVOS_ACCOUNT", tt.account)
		t.Setenv("MAXOS_INVOS_SINCE", tt.since)
		root := newRootCmd()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&out)
		root.SetArgs([]string{"view", "tailnet", "--record"})
		err := root.Execute()
		if err == nil {
			t.Errorf("%s: view tailnet --record started", name)
			continue
		}
		for _, want := range tt.want {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: %v, want it to name %s", name, err, want)
			}
		}
		if said := err.Error() + out.String(); strings.Contains(said, "inv_secret") || strings.Contains(said, "sk-ant-secret") {
			t.Errorf("%s: a key is repeated: %s", name, said)
		}
	}
}
