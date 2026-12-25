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
