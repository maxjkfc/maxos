package claude_test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/maxjkfc/maxos/app/finance/adapter/out/claude"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/advisor"
)

const key = "sk-ant-test-key-that-is-a-secret"

// api is the API as a test has it answer, and what it was last asked.
type api struct {
	status int
	answer string

	header http.Header
	body   map[string]any
}

func (a *api) serve(t *testing.T) *claude.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/messages" {
			t.Errorf("asked %s %s, want POST /v1/messages", r.Method, r.URL.Path)
		}
		a.header = r.Header.Clone()
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &a.body); err != nil {
			t.Errorf("the question is no JSON: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(a.status)
		_, _ = io.WriteString(w, a.answer)
	}))
	t.Cleanup(srv.Close)
	return claude.New(srv.URL, key, "")
}

func TestTheQuestionIsOneMessageAndTheAnswerItsText(t *testing.T) {
	a := &api{status: http.StatusOK, answer: `{
		"model": "claude-sonnet-5-6", "type": "message", "role": "assistant",
		"content": [{"type": "thinking", "text": "不該出現"}, {"type": "text", "text": "  這個月花得比較多。"}, {"type": "text", "text": "\n\n## 原因\n- 飲食  "}],
		"stop_reason": "end_turn", "usage": {"input_tokens": 1234, "output_tokens": 56}}`}
	got, err := a.serve(t).Ask(t.Context(), advisor.Question{System: "你是助理", Prompt: "月份：2026-10"})
	if err != nil {
		t.Fatal(err)
	}
	want := advisor.Answer{Text: "這個月花得比較多。\n\n## 原因\n- 飲食", Model: "claude-sonnet-5-6", InputTokens: 1234, OutputTokens: 56}
	if got != want {
		t.Errorf("the answer is %+v, want %+v", got, want)
	}
	if a.header.Get("X-Api-Key") != key || a.header.Get("Anthropic-Version") == "" || a.header.Get("Content-Type") != "application/json" {
		t.Errorf("asked with the headers %v", a.header)
	}
	messages, _ := a.body["messages"].([]any)
	if a.body["model"] != claude.DefaultModel || a.body["system"] != "你是助理" || len(messages) != 1 {
		t.Fatalf("asked %v", a.body)
	}
	if m, _ := messages[0].(map[string]any); m["role"] != "user" || m["content"] != "月份：2026-10" {
		t.Errorf("the message is %v", messages[0])
	}
	if tokens, _ := a.body["max_tokens"].(float64); tokens <= 0 {
		t.Errorf("max_tokens is %v, which the API requires", a.body["max_tokens"])
	}
}

func TestARefusalIsToldApartAndNeverSaysTheKey(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
		answer string
		want   error
	}{
		{"a key that is refused", 401, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`, advisor.ErrKey},
		{"a key that may not", 403, `{"type":"error","error":{"type":"permission_error","message":"no"}}`, advisor.ErrKey},
		{"no credit", 400, `{"type":"error","error":{"type":"invalid_request_error","message":"Your credit balance is too low to access the Anthropic API. Please go to Plans & Billing to upgrade or purchase credits."}}`, advisor.ErrCredit},
		{"a limit", 429, `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`, advisor.ErrBusy},
		{"too busy", 529, `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`, advisor.ErrBusy},
		{"a proxy that fails", 502, `<html>bad gateway</html>`, advisor.ErrBusy},
		{"a question it does not take", 400, `{"type":"error","error":{"type":"invalid_request_error","message":"max_tokens: too large"}}`, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := &api{status: tt.status, answer: tt.answer}
			_, err := a.serve(t).Ask(t.Context(), advisor.Question{Prompt: "x"})
			if err == nil {
				t.Fatal("no error")
			}
			if tt.want != nil && !errors.Is(err, tt.want) {
				t.Errorf("the error is %v, want %v", err, tt.want)
			}
			if tt.want == nil && (errors.Is(err, advisor.ErrKey) || errors.Is(err, advisor.ErrCredit) || errors.Is(err, advisor.ErrBusy)) {
				t.Errorf("the error is %v, want none of those that have a name", err)
			}
			if strings.Contains(err.Error(), key) {
				t.Errorf("the error says the key: %v", err)
			}
		})
	}
}
