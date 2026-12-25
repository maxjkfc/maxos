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
	// maxTokens is the most a model may answer with: a page of words, not a report.
	maxTokens = 2000
	// askTimeout is how long one answer may take. The use case gives up before it.
	askTimeout = 4 * time.Minute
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
	return &Client{baseURL: baseURL, key: key, model: model, client: &http.Client{Timeout: askTimeout}}
}

// request is the body of POST /v1/messages. https://platform.claude.com/docs/en/api/messages
type request struct {
	Model     string    `json:"model"`
	MaxTokens int       `json:"max_tokens"`
	System    string    `json:"system,omitempty"`
	Messages  []message `json:"messages"`
}

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// response is what the API answers with: the message of the model, or an error.
type response struct {
	Model   string `json:"model"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	Usage struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

// Ask sends the question as one message and returns the text of the answer. The key is
// in no error it returns.
func (c *Client) Ask(ctx context.Context, q advisor.Question) (advisor.Answer, error) {
	body, err := json.Marshal(request{
		Model: c.model, MaxTokens: maxTokens, System: q.System,
		Messages: []message{{Role: "user", Content: q.Prompt}},
	})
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
	// An answer that is no JSON, as a proxy on the way may give, is told by its status below.
	_ = json.Unmarshal(raw, &out)
	if res.StatusCode != http.StatusOK {
		return advisor.Answer{}, refused(res.StatusCode, out)
	}

	var text strings.Builder
	for _, block := range out.Content {
		if block.Type == "text" {
			text.WriteString(block.Text)
		}
	}
	return advisor.Answer{
		Text: strings.TrimSpace(text.String()), Model: out.Model,
		InputTokens: out.Usage.InputTokens, OutputTokens: out.Usage.OutputTokens,
	}, nil
}

// refused is the error of an answer that is not 200, as one of those the use cases know
// where it is one. https://platform.claude.com/docs/en/api/errors
func refused(status int, out response) error {
	kind, said := "", ""
	if out.Error != nil {
		kind, said = out.Error.Type, out.Error.Message
	}
	err := fmt.Errorf("the API answered %d %s: %s", status, kind, said)
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return errors.Join(advisor.ErrKey, err)
	// What an account without credit is answered with is a 400 that says so in words.
	case strings.Contains(strings.ToLower(said), "credit balance"):
		return errors.Join(advisor.ErrCredit, err)
	case status == http.StatusTooManyRequests || status >= http.StatusInternalServerError:
		return errors.Join(advisor.ErrBusy, err)
	}
	return err
}
