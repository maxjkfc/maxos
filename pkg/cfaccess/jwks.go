package cfaccess

import (
	"bytes"
	"io"
	"net/http"
	"sync"
	"time"
)

const (
	// keysFreshFor is how long the signing keys that were fetched answer for the
	// next fetch. It is also the longest that a token signed with a key published
	// since then is refused for, and only when the keys had just been fetched:
	// Cloudflare rotates the key every 6 weeks by default.
	keysFreshFor = time.Minute

	// keysRetryAfter is the same for a fetch that failed. It is short: until the
	// first fetch succeeds nobody gets in.
	keysRetryAfter = 5 * time.Second
)

// keyTransport limits how often the signing keys are fetched. go-oidc fetches them
// again for every token that none of the keys it has verifies, and such a token takes
// no key to make, so whoever sends them chooses how many requests Cloudflare gets.
//
// It answers a fetch that comes too soon with the outcome of the last one instead of
// an error: a request that found no keys while another was fetching them then still
// gets those keys. It serves one URL, whatever the request names.
type keyTransport struct {
	base http.RoundTripper
	now  func() time.Time

	mu    sync.Mutex // held during a fetch, so that there is one at a time
	until time.Time  // when the outcome below is no longer the answer
	resp  http.Response
	body  []byte
	err   error
}

// newKeyClient is the client that fetches the signing keys, giving up on a fetch
// after timeout.
func newKeyClient(timeout time.Duration, now func() time.Time) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: &keyTransport{base: http.DefaultTransport, now: now},
	}
}

// RoundTrip implements http.RoundTripper.
func (t *keyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if !t.now().Before(t.until) {
		t.fetch(req)
		wait := keysRetryAfter
		if t.err == nil && t.resp.StatusCode == http.StatusOK {
			wait = keysFreshFor
		}
		t.until = t.now().Add(wait)
	}
	if t.err != nil {
		return nil, t.err
	}
	resp := t.resp
	resp.Header = t.resp.Header.Clone()
	resp.Body = io.NopCloser(bytes.NewReader(t.body))
	resp.Request = req
	return &resp, nil
}

// fetch sends the request and keeps its outcome, the body read to its end.
func (t *keyTransport) fetch(req *http.Request) {
	t.resp, t.body, t.err = http.Response{}, nil, nil
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		t.err = err
		return
	}
	defer func() { _ = resp.Body.Close() }()
	t.body, t.err = io.ReadAll(resp.Body)
	t.resp = *resp
}
