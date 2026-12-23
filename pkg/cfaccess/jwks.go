package cfaccess

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
)

var errNoKeys = errors.New("access: the answer holds no signing keys")

const (
	// keysFreshFor is how long the signing keys that were fetched answer for the
	// next fetch. A token signed with a key published since then is refused until
	// they are fetched again. That takes a rotation right after a fetch: Cloudflare
	// rotates the key every 6 weeks by default.
	keysFreshFor = time.Minute

	// keysRetryAfter is the same for a fetch that got no keys, whatever the reason.
	// It is short: until the first fetch succeeds nobody gets in.
	keysRetryAfter = 5 * time.Second
)

// keyTransport limits how often the signing keys are fetched. go-oidc fetches them
// again for every token that none of the keys it has verifies, and such a token takes
// no key to make, so whoever sends them chooses how many requests Cloudflare gets.
//
// It answers a fetch that comes too soon with the outcome of the last one instead of
// an error: a request that found no keys while another was fetching them then still
// gets those keys. It serves one URL, whatever the request names, so its client must
// not follow redirects.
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
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse // go-oidc reports the status
		},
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

// fetch sends the request and keeps its outcome, the body read to its end. A 200
// without keys is an error: go-oidc would take an empty set for the keys that there
// are now, and forget the ones it has.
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
	if t.err == nil && resp.StatusCode == http.StatusOK && !hasKey(t.body) {
		t.err = errNoKeys
	}
}

// hasKey tells whether the body is a key set with a key that can be used.
func hasKey(body []byte) bool {
	var set struct {
		Keys []json.RawMessage `json:"keys"`
	}
	if json.Unmarshal(body, &set) != nil {
		return false
	}
	return slices.ContainsFunc(set.Keys, func(raw json.RawMessage) bool {
		var key jose.JSONWebKey
		return json.Unmarshal(raw, &key) == nil
	})
}
