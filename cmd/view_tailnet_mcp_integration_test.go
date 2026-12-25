package cmd_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.uber.org/fx"

	financerate "github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
	"github.com/maxjkfc/maxos/cmd"
	"github.com/maxjkfc/maxos/pkg/config"
)

// toolCall is the body of a call of a tool, as a client of the tools sends it.
func toolCall(t *testing.T, name string, arguments map[string]any) string {
	t.Helper()
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": arguments}})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// toolsRequest is a request of the owner for the tools as `tailscale serve` passes it on.
func toolsRequest(body string) *http.Request {
	r := servedRequest("POST", "/mcp")
	r.Body = io.NopCloser(strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	return r
}

func TestTheToolsAreServedToTheOwnerOfTheTailnetAndToNoBrowser(t *testing.T) {
	b := newBooks(t)
	withTools := tailnetOwner
	withTools.MCP = true
	rates := fx.Provide(func() financerate.Source { return b.rates })
	handler, _ := pagesHandler(t, b.pool, fx.Options(cmd.TailnetRecordModule(withTools), rates))

	// The owner: a tool answers, and what it notes is of the owner, through the tailnet.
	rec := served(handler, toolsRequest(toolCall(t, "capture", map[string]any{"text": "便當 120", "idempotency_key": "tailnet-1"})))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"result"`) {
		t.Fatalf("the tool for the owner: %d\n%s", rec.Code, rec.Body)
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Errorf("the answer of a tool may be kept: Cache-Control %q", cc)
	}
	var source, actor string
	if err := b.pool.QueryRow(t.Context(), `SELECT source, actor FROM inbox_item`).Scan(&source, &actor); err != nil || source != "mcp-tailnet" || actor != ownerLogin {
		t.Errorf("the note is from %q by %q (%v), want mcp-tailnet by the owner", source, actor, err)
	}
	listed := served(handler, toolsRequest(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
	for _, tool := range []string{"record_expense", "confirm_drafts", "void_transaction", "change_account"} {
		if !strings.Contains(listed.Body.String(), `"`+tool+`"`) {
			t.Errorf("the tools lack %s", tool)
		}
	}

	// Anyone else, and anything a browser sends, has no tool.
	call := toolCall(t, "capture", map[string]any{"text": "不該記下來", "idempotency_key": "tailnet-2"})
	for name, change := range map[string]func(*http.Request){
		"another account":         func(r *http.Request) { r.Header.Set(loginHeader, otherLogin) },
		"no account":              func(r *http.Request) { r.Header.Del(loginHeader) },
		"another name":            func(r *http.Request) { r.Host = "evil.example" },
		"not from this machine":   func(r *http.Request) { r.RemoteAddr = "100.64.0.2:5000" },
		"a funnel":                func(r *http.Request) { r.Header.Set(funnelHeader, "?1") },
		"a page of another site":  func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") },
		"a page of the same site": func(r *http.Request) { r.Header.Set("Origin", "https://"+tailnetHost) },
		"a browser, by its kind":  func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
		"a browser, from itself":  func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "none") },
		"a browser, by what for":  func(r *http.Request) { r.Header.Set("Sec-Fetch-Dest", "empty") },
		"an empty origin":         func(r *http.Request) { r.Header["Origin"] = []string{""} },
	} {
		r := toolsRequest(call)
		change(r)
		if rec := served(handler, r); rec.Code != http.StatusForbidden {
			t.Errorf("the tools for %s: %d, want 403", name, rec.Code)
		}
	}
	// What a browser of old, which says none of those, can send without asking first is
	// not what the tools take: the body of a form is no call.
	for _, contentType := range []string{"text/plain", "application/x-www-form-urlencoded", "multipart/form-data; boundary=x", ""} {
		r := toolsRequest(call)
		r.Header.Set("Content-Type", contentType)
		if contentType == "" {
			r.Header.Del("Content-Type")
		}
		if rec := served(handler, r); rec.Code != http.StatusUnsupportedMediaType {
			t.Errorf("the tools for a body of %q: %d, want 415", contentType, rec.Code)
		}
	}
	for _, method := range []string{"GET", "DELETE", "PUT", "OPTIONS"} {
		r := toolsRequest(call)
		r.Method = method
		if rec := served(handler, r); rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s of the tools: %d, want 405", method, rec.Code)
		}
	}
	if n := b.count(`SELECT count(*) FROM inbox_item`); n != 1 {
		t.Errorf("%d notes, want that of the owner alone", n)
	}
	// The fetch of Node says its mode on every request, and is no browser.
	node := toolsRequest(toolCall(t, "inbox_recent", map[string]any{}))
	node.Header.Set("Sec-Fetch-Mode", "cors")
	if rec := served(handler, node); rec.Code != http.StatusOK {
		t.Errorf("the tools for a client that says Sec-Fetch-Mode alone: %d, want 200", rec.Code)
	}
	// In a container, as the service runs, the tools are for what comes from its network.
	contained := withTools
	contained.Container = true
	inside, _ := pagesHandler(t, b.pool, fx.Options(cmd.TailnetRecordModule(contained), rates))
	for from, want := range map[string]int{"172.18.0.1:5000": http.StatusOK, "203.0.113.7:5000": http.StatusForbidden} {
		r := toolsRequest(`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`)
		r.RemoteAddr = from
		if rec := served(inside, r); rec.Code != want {
			t.Errorf("the tools in a container, from %s: %d, want %d", from, rec.Code, want)
		}
	}

	// Without --mcp there are no tools, for the owner either; the pages are as they were.
	without, _ := pagesHandler(t, b.pool, fx.Options(cmd.TailnetRecordModule(tailnetOwner), rates))
	if rec := served(without, toolsRequest(call)); rec.Code != http.StatusNotFound {
		t.Errorf("the tools without --mcp: %d, want 404", rec.Code)
	}
	for _, h := range []http.Handler{handler, without} {
		if rec := served(h, servedRequest("GET", "/app/expenses/new")); rec.Code != http.StatusOK {
			t.Errorf("the page that notes: %d, want 200", rec.Code)
		}
	}
}

// TestTheToolsAnswerOverARealConnectionUnderTheNameOfTheTailnet: the app listens on
// 127.0.0.1 and is asked under the name of the machine in the tailnet, which is what
// `tailscale serve` does and what the SDK refuses unless it is told that the name was
// checked.
func TestTheToolsAnswerOverARealConnectionUnderTheNameOfTheTailnet(t *testing.T) {
	b := newBooks(t)
	port := freePort(t)
	withTools := tailnetOwner
	withTools.MCP = true
	var out bytes.Buffer
	app := cmd.TailnetRecordApp(config.Config{DatabaseURL: databaseURL(t, b.pool), Timezone: time.UTC}, withTools, port, &out)
	if err := app.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	if !strings.Contains(out.String(), "/mcp") {
		t.Errorf("said %q, want it to say where the tools are", out.String())
	}
	ask := func(host, login string) (int, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port)))+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		req.Header.Set(loginHeader, login)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		res, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		body, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, string(body)
	}
	if code, body := ask(tailnetHost, ownerLogin); code != http.StatusOK || !strings.Contains(body, `"get_balances"`) {
		t.Errorf("the tools under the name of the tailnet: %d\n%.300s", code, body)
	}
	if code, _ := ask(tailnetHost, otherLogin); code != http.StatusForbidden {
		t.Errorf("the tools for another account: %d, want 403", code)
	}
	if code, _ := ask("evil.example", ownerLogin); code != http.StatusForbidden {
		t.Errorf("the tools under another name: %d, want 403", code)
	}
}
