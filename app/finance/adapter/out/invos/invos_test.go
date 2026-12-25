package invos_test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/adapter/out/invos"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/invoices"
)

// page is a page as the server answers with it, of 2026-12.
const page = `{"invoices":[
  {"id":1,"carrier":{"barcode":"/ABC1234","type":"3J0002"},"currency":"TWD","invoice_datetime":"2026-11-30 18:47:39 +0800","invoice_number":"HZ11278444",
   "items":[{"id":1,"name":"檸檬草仙草凍鮮奶","total_price":"70.0000","quantity":"1.0000","unit_price":"70.0000"},{"id":2,"name":" ","total_price":"0"},{"id":3,"name":"總折扣","total_price":"-30.0000"}],
   "local_price":"100","price":"100.0000","seller":{"tax_id":"62113161","category":"unknown","name":" 瀧飲山丘企業股份有限公司 "},"winning_status":"unchecked"},
  {"id":2,"currency":"usd","invoice_datetime":"2026-12-01 03:00:00 +0800","invoice_number":"GM25073810","items":[],"local_price":"435","price":"14.5","seller":{"name":"Anthropic"}}
],"is_refreshable":false,"paging":{"current_page":1,"page_size":150,"total_count":2,"total_pages":3}}`

// server answers a tool call as the server of the invoices does, and remembers what it was asked.
func server(t *testing.T, status int, contentType, body string, asked *[]*http.Request, bodies *[]string) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if asked != nil {
			*asked, *bodies = append(*asked, r), append(*bodies, string(raw))
		}
		w.Header().Set("Content-Type", contentType)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(s.Close)
	return s
}

func structured(content string) string {
	text, _ := json.Marshal(content)
	return `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":` + string(text) + `}],"structuredContent":` + content + `}}`
}

func TestAPageOfATermIsAskedForAndRead(t *testing.T) {
	var asked []*http.Request
	var bodies []string
	s := server(t, http.StatusOK, "application/json", structured(page), &asked, &bodies)
	got, err := invos.New(s.URL, "inv_secret").List(t.Context(), "11512", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) != 1 || asked[0].Method != http.MethodPost || asked[0].Header.Get("Authorization") != "Bearer inv_secret" || asked[0].Header.Get("Content-Type") != "application/json" {
		t.Fatalf("asked %d times, as %v", len(asked), asked[0].Header)
	}
	var sent struct {
		Method string `json:"method"`
		Params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		} `json:"params"`
	}
	if err := json.Unmarshal([]byte(bodies[0]), &sent); err != nil || sent.Method != "tools/call" || sent.Params.Name != "list_invoices" || sent.Params.Arguments["period"] != "11512" || sent.Params.Arguments["page"] != float64(2) {
		t.Errorf("sent %s, %v", bodies[0], err)
	}
	if got.Pages != 3 || len(got.Invoices) != 2 {
		t.Fatalf("read %+v", got)
	}
	first, second := got.Invoices[0], got.Invoices[1]
	// The amount is what was paid, without the zeros that say nothing; the items that have
	// a name; the time as it was written.
	if first.Number != "HZ11278444" || first.Amount.String() != "100" || first.Currency != "TWD" || first.Seller != "瀧飲山丘企業股份有限公司" ||
		strings.Join(first.Items, "|") != "檸檬草仙草凍鮮奶|總折扣" || !first.At.Equal(time.Date(2026, 11, 30, 10, 47, 39, 0, time.UTC)) {
		t.Errorf("the first is %+v", first)
	}
	// Of an invoice from abroad, the amount in the currency it was issued in, not what
	// the server makes of it in the currency of here.
	if !second.Amount.Equal(decimal.RequireFromString("14.5")) || second.Currency != "USD" || len(second.Items) != 0 {
		t.Errorf("the second is %+v", second)
	}

	// A server that answers only with text is read as well.
	text, _ := json.Marshal(page)
	s = server(t, http.StatusOK, "application/json; charset=utf-8", `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":`+string(text)+`}]}}`, nil, nil)
	if got, err := invos.New(s.URL, "k").List(t.Context(), "11512", 1); err != nil || len(got.Invoices) != 2 {
		t.Errorf("from text alone: %+v, %v", got, err)
	}
}

func TestWhatIsNoPageOfInvoicesIsAnErrorWithoutTheKey(t *testing.T) {
	for name, tt := range map[string]struct {
		status      int
		contentType string
		body        string
		key         bool
	}{
		"the key is refused": {http.StatusUnauthorized, "application/json", `{"error":"unauthorized"}`, true},
		// What stands before the server may say this of anyone: a new key would not help.
		"it is forbidden":          {http.StatusForbidden, "application/json", `{}`, false},
		"the server fails":         {http.StatusInternalServerError, "text/plain", "inv_secret", false},
		"it sends elsewhere":       {http.StatusFound, "text/html", "", false},
		"a stream of events":       {http.StatusOK, "text/event-stream", "data: {}\n\n", false},
		"an error of the protocol": {http.StatusOK, "application/json", `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"inv_secret"}}`, false},
		"the tool fails":           {http.StatusOK, "application/json", `{"jsonrpc":"2.0","id":1,"result":{"isError":true,"content":[{"type":"text","text":"period 11511 is invalid"}]}}`, false},
		"no JSON":                  {http.StatusOK, "application/json", `<html>`, false},
		"more than is read":        {http.StatusOK, "application/json", strings.Repeat(" ", 9<<20), false},
		// An answer of another form is no term with nothing in it.
		"an answer with nothing":        {http.StatusOK, "application/json", structured(`{}`), false},
		"an answer of another form":     {http.StatusOK, "application/json", structured(`{"data":[{}],"pages":3}`), false},
		"no pages":                      {http.StatusOK, "application/json", structured(`{"invoices":[],"paging":{}}`), false},
		"a list that is none":           {http.StatusOK, "application/json", structured(`{"invoices":null,"paging":{"total_pages":1}}`), false},
		"an answer that is nothing":     {http.StatusOK, "application/json", `{"jsonrpc":"2.0","id":1,"result":{"content":[],"structuredContent":null}}`, false},
		"more invoices than a page has": {http.StatusOK, "application/json", structured(`{"invoices":[` + strings.Repeat(`{},`, 500) + `{}],"paging":{"total_pages":1}}`), false},
	} {
		s := server(t, tt.status, tt.contentType, tt.body, nil, nil)
		_, err := invos.New(s.URL, "inv_secret").List(t.Context(), "11512", 1)
		if err == nil || errors.Is(err, invoices.ErrKey) != tt.key {
			t.Errorf("%s: %v, want an error that is of the key: %v", name, err, tt.key)
		}
		if err != nil && strings.Contains(err.Error(), "inv_secret") {
			t.Errorf("%s: the error has the key or what the server said: %v", name, err)
		}
	}
}

// A term with no invoice is a page with none, and an invoice that cannot be read as one is
// left out and counted: the others of the page are there.
func TestWhatOfAPageCannotBeReadIsLeftOutAndCounted(t *testing.T) {
	for _, empty := range []string{
		`{"invoices":[],"is_refreshable":false,"paging":{"current_page":1,"page_size":150,"total_count":0,"total_pages":1}}`,
		`{"invoices":[],"is_refreshable":false,"paging":{"current_page":0,"page_size":0,"total_count":0,"total_pages":0}}`,
	} {
		s := server(t, http.StatusOK, "application/json", structured(empty), nil, nil)
		if got, err := invos.New(s.URL, "k").List(t.Context(), "11602", 1); err != nil || len(got.Invoices) != 0 || got.Unread != 0 {
			t.Errorf("a term with no invoice: %+v, %v", got, err)
		}
	}
	// The same answer where the object is null and only the text has it.
	text, _ := json.Marshal(page)
	s := server(t, http.StatusOK, "application/json", `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":`+string(text)+`}],"structuredContent":null}}`, nil, nil)
	if got, err := invos.New(s.URL, "k").List(t.Context(), "11512", 1); err != nil || len(got.Invoices) != 2 {
		t.Errorf("with a null object and the text: %+v, %v", got, err)
	}

	good := `{"invoice_number":"AB12345678","invoice_datetime":"2026-12-01 03:00:00 +0800","currency":"TWD","price":"99"}`
	with := func(field, value string) string {
		var inv map[string]any
		_ = json.Unmarshal([]byte(good), &inv)
		inv[field] = value
		raw, _ := json.Marshal(inv)
		return string(raw)
	}
	bad := []string{
		with("invoice_datetime", "yesterday"), with("invoice_datetime", ""),
		with("price", "free"), with("price", ""), with("price", "-5"),
		// An amount that is written short and is long: it is not made into a number at all.
		with("price", "1e999999999"), with("price", "1234567890123"),
		with("invoice_number", ""), with("invoice_number", "AB\x0012345678"), with("invoice_number", strings.Repeat("A", 3000)), with("invoice_number", "AB-1'; DROP"),
		with("currency", "NT$"), with("currency", ""),
		`{}`,
	}
	s = server(t, http.StatusOK, "application/json", structured(`{"invoices":[`+strings.Join(bad, ",")+`,`+good+`],"paging":{"total_pages":1}}`), nil, nil)
	got, err := invos.New(s.URL, "k").List(t.Context(), "11512", 1)
	if err != nil || len(got.Invoices) != 1 || got.Invoices[0].Number != "AB12345678" || got.Unread != len(bad) {
		t.Errorf("a page with %d that cannot be read and one that can: %d read, %d left out, %v", len(bad), len(got.Invoices), got.Unread, err)
	}
	// A page of which none can be read is a page all the same, with how many there were:
	// whether the source writes its invoices another way now is for the one who asks to
	// tell from all its pages.
	s = server(t, http.StatusOK, "application/json", structured(`{"invoices":[`+bad[2]+`],"paging":{"total_pages":1}}`), nil, nil)
	if got, err := invos.New(s.URL, "k").List(t.Context(), "11602", 1); err != nil || len(got.Invoices) != 0 || got.Unread != 1 || got.Pages != 1 {
		t.Errorf("a page with one invoice that cannot be read: %+v, %v", got, err)
	}
}

// The key is sent to the address it was given for, and not on to where that sends.
func TestTheKeyDoesNotFollowARedirect(t *testing.T) {
	var asked []*http.Request
	var bodies []string
	other := server(t, http.StatusOK, "application/json", structured(page), &asked, &bodies)
	s := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	t.Cleanup(s.Close)
	if _, err := invos.New(s.URL, "inv_secret").List(t.Context(), "11512", 1); err == nil || len(asked) != 0 {
		t.Errorf("a redirect was followed: %v, the other was asked %d times", err, len(asked))
	}
}
