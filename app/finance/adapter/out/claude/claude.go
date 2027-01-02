// Package claude asks a model of Anthropic through the Claude API. What it is asked with
// leaves this machine: the question and every figure that comes with it.
package claude

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/advisor"
)

// URL is the Claude API.
const URL = "https://api.anthropic.com"

// DefaultModel is the model that is asked when none is named.
const DefaultModel = "claude-sonnet-5-6"

const (
	// version is the version of the API that the requests are written for.
	// https://platform.claude.com/docs/en/api/versioning
	version = "2026-10-21"
	// maxTokens is the most a model may write for one answer. The models think before
	// they answer, and what they think counts toward it, so it is far above the page of
	// words that is asked for: the examples of the API leave this much room.
	// https://platform.claude.com/docs/en/build-with-claude/thinking
	maxTokens = 16000
	// askTimeout is how long one answer may take. The use case gives up before it.
	askTimeout = 6 * time.Minute
	maxBody    = 1 << 20
)

// Client implements advisor.Advisor with the Messages API.
type Client struct {
	baseURL string
	key     string
	model   string
	client  *http.Client
}

var _ advisor.Advisor = (*Client)(nil)

// New returns a client that asks model at baseURL with key. An empty model is DefaultModel.
func New(baseURL, key, model string) *Client {
	if model == "" {
		model = DefaultModel
	}
	return &Client{baseURL: baseURL, key: key, model: model, client: &http.Client{
		Timeout: askTimeout,
		// The API sends nowhere else, and what would be sent on are the key and the figures.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// request is the body of POST /v1/messages. https://platform.claude.com/docs/en/api/messages
type request struct {
	Model     string    `json:"model"`
	MaxTokens int       `json:"max_tokens"`
	System    string    `json:"system,omitempty"`
	Messages  []message `json:"messages"`
	// Output asks for an answer of a given form, when there is a schema.
	// https://platform.claude.com/docs/en/build-with-claude/structured-outputs
	Output *output `json:"output_config,omitempty"`
}

type message struct {
	Role string `json:"role"`
	// Content is the text, or the picture and then the text.
	// https://platform.claude.com/docs/en/build-with-claude/vision
	Content any `json:"content"`
}

type block struct {
	Type   string  `json:"type"`
	Text   string  `json:"text,omitempty"`
	Source *source `json:"source,omitempty"`
}

type source struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type"`
	// Data is the picture in base64, which encoding/json writes a []byte as.
	Data []byte `json:"data"`
}

type output struct {
	Format format `json:"format"`
}

type format struct {
	Type   string          `json:"type"`
	Schema json.RawMessage `json:"schema"`
}

// response is what the API answers with: the message of the model, or an error.
type response struct {
	Model   string `json:"model"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	// StopReason is why the model stopped writing.
	// https://platform.claude.com/docs/en/api/handling-stop-reasons
	StopReason string `json:"stop_reason"`
	Usage      struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
		Details struct {
			Code string `json:"error_code"`
		} `json:"details"`
	} `json:"error"`
}

// The reasons to stop that are told apart. Only an answer that ended of itself is whole:
// one that reached the most it may be, or did not keep to the form it was asked for, or
// stopped for any reason that is not known here, is not to be read as what was asked for.
// https://platform.claude.com/docs/en/build-with-claude/structured-outputs/troubleshooting
const (
	stoppedOfItself   = "end_turn"
	stoppedAtSequence = "stop_sequence"
	stoppedRefused    = "refusal"
)

// Ask sends the question as one message and returns the text of the answer. The key is
// in no error it returns.
func (c *Client) Ask(ctx context.Context, q advisor.Question) (advisor.Answer, error) {
	ask := request{Model: c.model, MaxTokens: maxTokens, System: q.System, Messages: []message{{Role: "user", Content: q.Prompt}}}
	if q.Picture != nil {
		ask.Messages[0].Content = []block{
			{Type: "image", Source: &source{Type: "base64", MediaType: q.Picture.MediaType, Data: q.Picture.Data}},
			{Type: "text", Text: q.Prompt},
		}
	}
	if len(q.Schema) > 0 {
		ask.Output = &output{Format: format{Type: "json_schema", Schema: q.Schema}}
	}
	body, err := json.Marshal(ask)
	if err != nil {
		return advisor.Answer{}, fmt.Errorf("write the question: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		return advisor.Answer{}, fmt.Errorf("ask the model: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Api-Key", c.key)
	req.Header.Set("Anthropic-Version", version)

	res, err := c.client.Do(req)
	if err != nil {
		return advisor.Answer{}, fmt.Errorf("ask the model: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return advisor.Answer{}, fmt.Errorf("read the answer of the model: %w", err)
	}
	var out response
	unread := json.Unmarshal(raw, &out)
	if res.StatusCode != http.StatusOK {
		// A refusal that is no JSON, as a proxy on the way may give, is told by its status.
		return advisor.Answer{}, refused(res.StatusCode, out)
	}
	if unread != nil {
		return advisor.Answer{}, fmt.Errorf("read the answer of the model: %w", unread)
	}
	if out.StopReason == stoppedRefused {
		return advisor.Answer{Model: out.Model, InputTokens: out.Usage.InputTokens, OutputTokens: out.Usage.OutputTokens}, advisor.ErrRefused
	}

	var text strings.Builder
	for _, block := range out.Content {
		if block.Type == "text" {
			text.WriteString(block.Text)
		}
	}
	return advisor.Answer{
		Text: strings.TrimSpace(text.String()), Truncated: out.StopReason != stoppedOfItself && out.StopReason != stoppedAtSequence, Model: out.Model,
		InputTokens: out.Usage.InputTokens, OutputTokens: out.Usage.OutputTokens,
	}, nil
}

// spendLimitReached is the code of a 429 that is no rate limit: the account has spent what
// it may this month, and is refused until the next. https://platform.claude.com/docs/en/api/errors#error-codes
const spendLimitReached = "enforced_spend_limit_reached"

// refused is the error of an answer that is not 200, as one of those the use cases know
// where it is one. https://platform.claude.com/docs/en/api/errors
func refused(status int, out response) error {
	kind, said, code := "", "", ""
	if out.Error != nil {
		kind, said, code = out.Error.Type, out.Error.Message, out.Error.Details.Code
	}
	err := fmt.Errorf("the API answered %d %s %s: %s", status, kind, code, said)
	words := strings.ToLower(said)
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return errors.Join(advisor.ErrKey, err)
	// No credit, a problem with the billing, or as much spent as the account or its
	// workspace may. The first and the last are 400s that say so only in words.
	case status == http.StatusPaymentRequired, code == spendLimitReached,
		strings.Contains(words, "credit balance"), strings.Contains(words, "usage limits"):
		return errors.Join(advisor.ErrCredit, err)
	case status == http.StatusTooManyRequests || status >= http.StatusInternalServerError:
		return errors.Join(advisor.ErrBusy, err)
	}
	return err
}
