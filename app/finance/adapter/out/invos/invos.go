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
	"regexp"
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
	// maxListed is the most invoices of one page that are taken: the server gives 150.
	maxListed = 500
)

// What an invoice is taken with: a number of letters and digits, an amount written as
// digits with or without decimals, and no more of them than an amount of money has, and a
// currency of three letters. What is written otherwise is not an invoice that can be noted.
var (
	numberPattern   = regexp.MustCompile(`^[A-Za-z0-9]{4,20}$`)
	pricePattern    = regexp.MustCompile(`^\d{1,12}(\.\d{1,8})?$`)
	currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)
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

// listed is the page of invoices in the answer. What it must have is a pointer: an answer
// without it is not a page.
type listed struct {
	Invoices *[]struct {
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
	Paging *struct {
		TotalPages *int `json:"total_pages"`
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
	// Only this says the key is refused: anything else may be of what stands before the
	// server, and making a new key would not help.
	case res.StatusCode == http.StatusUnauthorized:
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
	if (len(content) == 0 || string(content) == "null") && len(said.Result.Content) > 0 {
		content = json.RawMessage(said.Result.Content[0].Text)
	}
	var got listed
	if err := json.Unmarshal(content, &got); err != nil {
		return invoices.Page{}, fmt.Errorf("read the invoices: %w", err)
	}
	// A term with no invoice has an empty list and its pages, none or one. An answer
	// without them is of a form that is not known: it is no term with nothing in it.
	switch {
	case got.Invoices == nil || got.Paging == nil || got.Paging.TotalPages == nil:
		return invoices.Page{}, errors.New("read the invoices: the answer has no list of invoices, or does not say how many pages there are")
	case *got.Paging.TotalPages < 0:
		return invoices.Page{}, errors.New("read the invoices: the answer has fewer pages than none")
	case len(*got.Invoices) > maxListed:
		return invoices.Page{}, fmt.Errorf("read the invoices: a page has %d invoices, which is more than a page has", len(*got.Invoices))
	}
	out := invoices.Page{Pages: *got.Paging.TotalPages, Invoices: make([]invoices.Invoice, 0, len(*got.Invoices))}
	for _, inv := range *got.Invoices {
		// One that cannot be read is left out and counted: the others of the page are
		// not kept back for it.
		number, currency := strings.TrimSpace(inv.Number), strings.ToUpper(strings.TrimSpace(inv.Currency))
		// 70.0000 is 70: the zeros say nothing, and an amount with more decimals than its
		// currency has is one that is not noted.
		price := strings.TrimSpace(inv.Price)
		if strings.Contains(price, ".") {
			price = strings.TrimRight(strings.TrimRight(price, "0"), ".")
		}
		at, err := time.Parse(stamp, inv.At)
		if err != nil || !numberPattern.MatchString(number) || !currencyPattern.MatchString(currency) || !pricePattern.MatchString(price) {
			out.Unread++
			continue
		}
		amount, err := decimal.NewFromString(price)
		if err != nil {
			out.Unread++
			continue
		}
		items := make([]string, 0, len(inv.Items))
		for _, item := range inv.Items {
			if name := strings.TrimSpace(item.Name); name != "" {
				items = append(items, name)
			}
		}
		out.Invoices = append(out.Invoices, invoices.Invoice{
			Number: number, At: at, Amount: amount, Currency: currency, Seller: strings.TrimSpace(inv.Seller.Name), Items: items,
		})
	}
	// A page of which nothing can be read is not a page with a few bad invoices: the
	// server writes them another way now, and that is said.
	if out.Unread > 0 && len(out.Invoices) == 0 {
		return invoices.Page{}, fmt.Errorf("read the invoices: none of the %d of a page can be read as an invoice", out.Unread)
	}
	return out, nil
}
