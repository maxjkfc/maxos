package claude_test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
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
		a.body = nil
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

// A picture goes before the words, in base64, and a schema asks for an answer of that form.
func TestAPictureAndASchemaAreSentAsTheAPITakesThem(t *testing.T) {
	a := &api{status: http.StatusOK, answer: `{"model":"m","content":[{"type":"text","text":"{\"entries\":[]}"}],"stop_reason":"end_turn","usage":{}}`}
	got, err := a.serve(t).Ask(t.Context(), advisor.Question{
		System: "讀圖", Prompt: "今天是 2026-11-14。",
		Picture: &advisor.Picture{MediaType: "image/png", Data: []byte("\x89PNG\r\n")},
		Schema:  []byte(`{"type":"object","properties":{"entries":{"type":"array"}},"required":["entries"],"additionalProperties":false}`),
	})
	if err != nil || got.Text != `{"entries":[]}` {
		t.Fatalf("the answer is %+v, %v", got, err)
	}
	messages, _ := a.body["messages"].([]any)
	if len(messages) != 1 {
		t.Fatalf("asked %v", a.body)
	}
	content, _ := messages[0].(map[string]any)["content"].([]any)
	if len(content) != 2 {
		t.Fatalf("the message has %v, want the picture and then the words", content)
	}
	image, _ := content[0].(map[string]any)
	source, _ := image["source"].(map[string]any)
	if image["type"] != "image" || source["type"] != "base64" || source["media_type"] != "image/png" || source["data"] != "iVBORw0K" {
		t.Errorf("the picture is sent as %v", image)
	}
	if text, _ := content[1].(map[string]any); text["type"] != "text" || text["text"] != "今天是 2026-11-14。" {
		t.Errorf("the words are sent as %v", content[1])
	}
	output, _ := a.body["output_config"].(map[string]any)
	format, _ := output["format"].(map[string]any)
	schema, _ := format["schema"].(map[string]any)
	if format["type"] != "json_schema" || schema["type"] != "object" || schema["additionalProperties"] != false {
		t.Errorf("the form of the answer is asked for as %v", a.body["output_config"])
	}

	// Without them the message is the words alone, and no form is asked for.
	if _, err := a.serve(t).Ask(t.Context(), advisor.Question{Prompt: "x"}); err != nil {
		t.Fatal(err)
	}
	messages, _ = a.body["messages"].([]any)
	if _, asked := a.body["output_config"]; asked || messages[0].(map[string]any)["content"] != "x" {
		t.Errorf("a question of words alone is sent as %v", a.body)
	}
}

// The models think before they answer, and what they think counts toward what they may
// write: an answer can be cut short, or never begin.
func TestAnAnswerThatReachedTheMostItMayBeIsSaidToBeCutShort(t *testing.T) {
	for name, tt := range map[string]struct {
		answer string
		want   advisor.Answer
	}{
		"cut short": {
			`{"model":"m","content":[{"type":"thinking","thinking":"…"},{"type":"text","text":"這個月花得"}],"stop_reason":"max_tokens","usage":{"input_tokens":10,"output_tokens":16000}}`,
			advisor.Answer{Text: "這個月花得", Truncated: true, Model: "m", InputTokens: 10, OutputTokens: 16000},
		},
		"never begun": {
			`{"model":"m","content":[{"type":"thinking","thinking":"…"}],"stop_reason":"max_tokens","usage":{"input_tokens":10,"output_tokens":16000}}`,
			advisor.Answer{Truncated: true, Model: "m", InputTokens: 10, OutputTokens: 16000},
		},
	} {
		a := &api{status: http.StatusOK, answer: tt.answer}
		if got, err := a.serve(t).Ask(t.Context(), advisor.Question{Prompt: "x"}); err != nil || got != tt.want {
			t.Errorf("%s: %+v, %v, want %+v", name, got, err, tt.want)
		}
		// Room for the thinking and the answer both.
		if tokens, _ := a.body["max_tokens"].(float64); tokens < 8000 {
			t.Errorf("%s: max_tokens is %v, which leaves no room to think and then answer", name, a.body["max_tokens"])
		}
	}

	// An answer that did not keep to the form it was asked for, or stopped for a reason
	// that is not known here, is not whole either: it is not to be read as that form.
	for _, why := range []string{"schema_enforcement_failed", "model_context_window_exceeded", "something_new", ""} {
		a := &api{status: http.StatusOK, answer: `{"model":"m","content":[{"type":"text","text":"{}"}],"stop_reason":"` + why + `","usage":{}}`}
		if got, err := a.serve(t).Ask(t.Context(), advisor.Question{Prompt: "x", Schema: []byte(`{"type":"object"}`)}); err != nil || !got.Truncated {
			t.Errorf("an answer that stopped for %q: %+v, %v, want it said not to be whole", why, got, err)
		}
	}
	for _, whole := range []string{"end_turn", "stop_sequence"} {
		a := &api{status: http.StatusOK, answer: `{"model":"m","content":[{"type":"text","text":"好"}],"stop_reason":"` + whole + `","usage":{}}`}
		if got, err := a.serve(t).Ask(t.Context(), advisor.Question{Prompt: "x"}); err != nil || got.Truncated {
			t.Errorf("an answer that stopped for %q: %+v, %v, want it whole", whole, got, err)
		}
	}

	declined := &api{status: http.StatusOK, answer: `{"model":"m","content":[{"type":"text","text":"我不能"}],"stop_reason":"refusal","usage":{"input_tokens":12,"output_tokens":3}}`}
	if got, err := declined.serve(t).Ask(t.Context(), advisor.Question{Prompt: "x"}); !errors.Is(err, advisor.ErrRefused) || got.Text != "" || got.Model != "m" || got.InputTokens != 12 || got.OutputTokens != 3 {
		t.Errorf("a model that declines: %+v, %v, want ErrRefused and what it took", got, err)
	}
	// A 200 that cannot be read is an error, not an answer of nothing.
	garbled := &api{status: http.StatusOK, answer: `{"model":"m","content":[{"type":"text","te`}
	if got, err := garbled.serve(t).Ask(t.Context(), advisor.Question{Prompt: "x"}); err == nil {
		t.Errorf("an answer that is cut off on its way: %+v, want an error", got)
	}
}

// The API sends nowhere else: an answer that does is not followed with the key and the figures.
func TestTheKeyIsNotSentOnToWhereTheAPIPointsTo(t *testing.T) {
	var reached atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached.Store(true) }))
	t.Cleanup(other.Close)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/v1/messages", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(srv.Close)
	if _, err := claude.New(srv.URL, key, "").Ask(t.Context(), advisor.Question{Prompt: "x"}); err == nil {
		t.Error("a redirect was taken for an answer")
	}
	if reached.Load() {
		t.Error("the question was sent on to another server")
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
		// As much spent as the account or its workspace may: later the same day does not help.
		{"the cap of the month", 429, `{"type":"error","error":{"type":"rate_limit_error","message":"You have reached your API usage limits: ...","details":{"error_code":"enforced_spend_limit_reached"}}}`, advisor.ErrCredit},
		{"a limit of one's own", 400, `{"type":"error","error":{"type":"invalid_request_error","message":"You have reached your specified workspace API usage limits. You will regain access on 2027-01-01."}}`, advisor.ErrCredit},
		{"the billing", 402, `{"type":"error","error":{"type":"billing_error","message":"check your payment details"}}`, advisor.ErrCredit},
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
