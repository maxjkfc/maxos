package cfaccess

import (
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// keyServer is a stand-in for the endpoint of the signing keys, and the verifier that
// fetches from it, on a clock that the test moves.
type keyServer struct {
	verifier *Verifier
	url      string

	mu      sync.Mutex
	keys    []jose.JSONWebKey
	status  int
	fetches int
	clock   time.Time
}

func newKeyServer(t *testing.T) *keyServer {
	t.Helper()
	s := &keyServer{status: http.StatusOK, clock: time.Now()}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.fetches++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(s.status)
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: s.keys})
	}))
	t.Cleanup(srv.Close)
	s.url = srv.URL

	v, err := newVerifier(srv.URL, testAUD, slog.New(slog.DiscardHandler), newKeyClient(5*time.Second, func() time.Time {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.clock
	}))
	if err != nil {
		t.Fatal(err)
	}
	s.verifier = v
	return s
}

// publish adds the key to the ones that the endpoint answers with.
func (s *keyServer) publish(kid string, key *rsa.PrivateKey) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys = append(s.keys, jose.JSONWebKey{Key: &key.PublicKey, KeyID: kid, Algorithm: "RS256", Use: "sig"})
}

func (s *keyServer) answer(status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status = status
}

func (s *keyServer) advance(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clock = s.clock.Add(d)
}

func (s *keyServer) wantFetches(t *testing.T, want int) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fetches != want {
		t.Errorf("the keys were fetched %d times, want %d", s.fetches, want)
	}
}

// token is a token that is valid but for the key, when that is not a published one.
func (s *keyServer) token(t *testing.T, kid string, key *rsa.PrivateKey) string {
	t.Helper()
	signer, err := jose.NewSigner(
		jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: key, KeyID: kid}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := jwt.Signed(signer).Claims(map[string]any{
		"aud": []string{testAUD},
		"iss": s.url,
		"sub": "user",
		"exp": time.Now().Add(time.Hour).Unix(),
	}).Serialize()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// send returns the status of a request with the token.
func (s *keyServer) send(token string) int {
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.Header.Set(assertionHeader, token)
	rec := httptest.NewRecorder()
	s.verifier.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(rec, req)
	return rec.Code
}

func (s *keyServer) wantStatus(t *testing.T, token string, want int) {
	t.Helper()
	if got := s.send(token); got != want {
		t.Errorf("status = %d, want %d", got, want)
	}
}

// TestForgedTokensDoNotFetchTheKeysEachTime: neither a key ID that nobody published nor
// a published one with the signature of another key makes the server fetch the keys more
// than once in keysFreshFor, and the owner gets in all the while.
func TestForgedTokensDoNotFetchTheKeysEachTime(t *testing.T) {
	s := newKeyServer(t)
	good, forger := newKey(t), newKey(t)
	s.publish("good", good)
	valid := s.token(t, "good", good)
	wrongSignature := s.token(t, "good", forger)

	for i := range 200 {
		s.wantStatus(t, s.token(t, fmt.Sprintf("forged-%d", i), forger), http.StatusUnauthorized)
		s.wantStatus(t, wrongSignature, http.StatusUnauthorized)
	}
	s.wantStatus(t, valid, http.StatusOK)
	s.wantFetches(t, 1)

	s.advance(keysFreshFor)
	for range 10 {
		s.wantStatus(t, wrongSignature, http.StatusUnauthorized)
	}
	s.wantStatus(t, valid, http.StatusOK)
	s.wantFetches(t, 2)
}

// TestANewSigningKeyIsPickedUp: a key published after the last fetch works as soon as
// that fetch is keysFreshFor old.
func TestANewSigningKeyIsPickedUp(t *testing.T) {
	s := newKeyServer(t)
	first, second := newKey(t), newKey(t)
	s.publish("first", first)
	s.wantStatus(t, s.token(t, "first", first), http.StatusOK)

	s.publish("second", second)
	rotated := s.token(t, "second", second)
	s.advance(keysFreshFor - time.Nanosecond)
	s.wantStatus(t, rotated, http.StatusUnauthorized)
	s.advance(time.Nanosecond)
	s.wantStatus(t, rotated, http.StatusOK)
	s.wantFetches(t, 2)
}

// TestAFailedFetchIsTriedAgainSooner: a failure is not repeated for each request, and it
// does not keep the owner out for as long as keys that were fetched are kept.
func TestAFailedFetchIsTriedAgainSooner(t *testing.T) {
	s := newKeyServer(t)
	key := newKey(t)
	s.publish("good", key)
	valid := s.token(t, "good", key)

	s.answer(http.StatusInternalServerError)
	for range 10 {
		s.wantStatus(t, valid, http.StatusUnauthorized)
	}
	s.wantFetches(t, 1)

	s.answer(http.StatusOK)
	s.advance(keysRetryAfter)
	s.wantStatus(t, valid, http.StatusOK)
	s.wantFetches(t, 2)
}

// TestTheFirstRequestsAtOnceAllGetIn: a request that finds no keys just as another has
// fetched them must get those keys, not be refused because it comes too soon.
func TestTheFirstRequestsAtOnceAllGetIn(t *testing.T) {
	s := newKeyServer(t)
	key := newKey(t)
	s.publish("good", key)
	valid := s.token(t, "good", key)

	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() { s.wantStatus(t, valid, http.StatusOK) })
	}
	wg.Wait()
	s.wantFetches(t, 1)
}
