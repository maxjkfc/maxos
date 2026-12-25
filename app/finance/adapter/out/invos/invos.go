// Package invos reads the owner's invoices from 發票存摺 (invos), the service that keeps
// them, through the MCP server it has for that: one tool call for a page of a term, over
// HTTP, with a key the owner makes in its app. The key only reads, and runs out after at
// most 180 days. https://github.com/mdata-group/invoice-mcp
package invos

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

	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/invoices"
)

const (
	// URL is where the server is.
	URL = "https://mdata-mcp.invos.com.tw/invoice/mcp"
	// timeout is how long one page may take to come.
	timeout = 30 * time.Second
	// maxBody is the most bytes of an answer that are read: a page of 150 invoices is
	// some 300 kB.
	maxBody = 8 << 20
	// tool is the tool that lists the invoices of a term.
	tool = "list_invoices"
	// stamp is how the server writes when an invoice was issued.
	stamp = "2006-01-02 15:04:05 -0700"
)

// Client implements invoices.Source.
type Client struct {
	url, key string
	http     *http.Client
}

var _ invoices.Source = (*Client)(nil)

// New returns a client that asks the server at url with key. It follows no redirect: the
// key goes to the address it was given for, and nowhere else.
func New(url, key string) *Client {
	return &Client{url: url, key: key, http: &http.Client{
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// call is a JSON-RPC request that calls a tool.
type call struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int    `json:"id"`
	Method  string `json:"method"`
	Params  struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	} `json:"params"`
}

// reply is what the server answers a tool call with.
type reply struct {
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	Result struct {
		IsError bool `json:"isError"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StructuredContent json.RawMessage `json:"structuredContent"`
	} `json:"result"`
}

// listed is the page of invoices in the answer.
type listed struct {
	Invoices []struct {
		Number   string `json:"invoice_number"`
		At       string `json:"invoice_datetime"`
		Currency string `json:"currency"`
		Price    string `json:"price"`
		Seller   struct {
			Name string `json:"name"`
		} `json:"seller"`
		Items []struct {
			Name string `json:"name"`
		} `json:"items"`
	} `json:"invoices"`
	Paging struct {
		TotalPages int `json:"total_pages"`
	} `json:"paging"`
}

// List implements invoices.Source.
func (c *Client) List(ctx context.Context, term string, page int) (invoices.Page, error) {
	var ask call
	ask.JSONRPC, ask.ID, ask.Method = "2.0", 1, "tools/call"
	ask.Params.Name, ask.Params.Arguments = tool, map[string]any{"period": term, "page": page}
	body, err := json.Marshal(ask)
	if err != nil {
		return invoices.Page{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return invoices.Page{}, err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Content-Type", "application/json")
	// The server answers a call with JSON; a stream of events is what the protocol lets
	// it answer with too, and is not read here.
	req.Header.Set("Accept", "application/json, text/event-stream")
	res, err := c.http.Do(req)
	if err != nil {
		// The error of the client names the address, and no header: the key is not in it.
		return invoices.Page{}, fmt.Errorf("ask for the invoices: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	switch {
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return invoices.Page{}, invoices.ErrKey
	case res.StatusCode != http.StatusOK:
		return invoices.Page{}, fmt.Errorf("ask for the invoices: status %d", res.StatusCode)
	case !strings.HasPrefix(res.Header.Get("Content-Type"), "application/json"):
		return invoices.Page{}, fmt.Errorf("ask for the invoices: the answer is %q, not JSON", res.Header.Get("Content-Type"))
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
	if err != nil {
		return invoices.Page{}, fmt.Errorf("read the invoices: %w", err)
	}
	if len(raw) > maxBody {
		return invoices.Page{}, errors.New("read the invoices: the answer is larger than is read")
	}
	var said reply
	if err := json.Unmarshal(raw, &said); err != nil {
		return invoices.Page{}, fmt.Errorf("read the invoices: %w", err)
	}
	switch {
	case said.Error != nil:
		return invoices.Page{}, fmt.Errorf("the server of the invoices refused: code %d", said.Error.Code)
	case said.Result.IsError:
		return invoices.Page{}, errors.New("the tool of the invoices failed")
	}
	// What was listed is in the answer as an object, and as the text of one for a client
	// that reads only text.
	content := said.Result.StructuredContent
	if len(content) == 0 && len(said.Result.Content) > 0 {
		content = json.RawMessage(said.Result.Content[0].Text)
	}
	var got listed
	if err := json.Unmarshal(content, &got); err != nil {
		return invoices.Page{}, fmt.Errorf("read the invoices: %w", err)
	}
	out := invoices.Page{Pages: got.Paging.TotalPages, Invoices: make([]invoices.Invoice, 0, len(got.Invoices))}
	for _, inv := range got.Invoices {
		at, err := time.Parse(stamp, inv.At)
		if err != nil {
			return invoices.Page{}, fmt.Errorf("read invoice %q: when it was issued: %w", inv.Number, err)
		}
		// 70.0000 is 70: the zeros say nothing, and an amount with more decimals than its
		// currency has is one that is not noted.
		price := strings.TrimSpace(inv.Price)
		if strings.Contains(price, ".") {
			price = strings.TrimRight(strings.TrimRight(price, "0"), ".")
		}
		amount, err := decimal.NewFromString(price)
		if err != nil {
			return invoices.Page{}, fmt.Errorf("read invoice %q: its amount: %w", inv.Number, err)
		}
		items := make([]string, 0, len(inv.Items))
		for _, item := range inv.Items {
			if name := strings.TrimSpace(item.Name); name != "" {
				items = append(items, name)
			}
		}
		out.Invoices = append(out.Invoices, invoices.Invoice{
			Number: strings.TrimSpace(inv.Number), At: at,
			Amount: amount, Currency: strings.ToUpper(strings.TrimSpace(inv.Currency)),
			Seller: strings.TrimSpace(inv.Seller.Name), Items: items,
		})
	}
	return out, nil
}
