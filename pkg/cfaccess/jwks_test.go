package cfaccess

import (
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
)

// keyServer is a stand-in for the endpoint of the signing keys, and the verifier that
// fetches from it, on a clock that the test moves.
type keyServer struct {
	verifier *Verifier
	client   *http.Client // the one that fetches the keys
	url      string

	mu      sync.Mutex
	keys    []jose.JSONWebKey
	broken  http.HandlerFunc // answers in place of the keys, when there is one
	fetches int
	clock   time.Time
}

func newKeyServer(t *testing.T) *keyServer {
	t.Helper()
	s := &keyServer{clock: time.Now()}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.fetches++
		if s.broken != nil {
			s.broken(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: s.keys})
	}))
	t.Cleanup(srv.Close)
	s.url = srv.URL

	s.client = newKeyClient(5*time.Second, func() time.Time {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.clock
	})
	v, err := newVerifier(srv.URL, testAUD, slog.New(slog.DiscardHandler), s.client)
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

// breakWith makes the endpoint answer with h, and with the keys again when h is nil.
func (s *keyServer) breakWith(h http.HandlerFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.broken = h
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
	return signWithID(t, kid, key, map[string]any{
		"aud": []string{testAUD},
		"iss": s.url,
		"sub": "user",
		"exp": time.Now().Add(time.Hour).Unix(),
	})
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

// noKeys are the ways in which the endpoint answers without keys.
var noKeys = map[string]http.HandlerFunc{
	"500": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) },
	"redirect": func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/moved", http.StatusFound)
	},
	"200, empty":       func(http.ResponseWriter, *http.Request) {},
	"200, a page":      func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "<html></html>") },
	"200, no set":      func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"error":"x"}`) },
	"200, empty set":   func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"keys":[]}`) },
	"200, unknown key": func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"keys":[{"kty":"?"}]}`) },
}

// TestHasKey: what go-oidc makes of a set decides, so the keys it passes over do not
// count, nor do they spoil the set, and a broken one does.
func TestHasKey(t *testing.T) {
	encode := func(alg string) string {
		raw, err := json.Marshal(jose.JSONWebKey{Key: &newKey(t).PublicKey, KeyID: "k", Algorithm: alg})
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	good := encode("RS256")
	const (
		ec      = `{"kty":"EC","crv":"P-256","x":"MKBCTNIcKUSDii11ySs3526iDZ8AiTo7Tu6KPAqv7D4","y":"4Etl6SRW2YiLUrN5vfvVHuhp7x8PxltmWWlbbM4IFyM"}`
		unknown = `{"kty":"?"}`
		broken  = `{"kty":"RSA","e":"AQAB"}`
	)
	tests := []struct {
		name string
		keys string
		want bool
	}{
		{"RS256", good, true},
		{"RSA without an algorithm", encode(""), true},
		{"RSA for another algorithm", encode("RSA-OAEP"), false},
		{"EC", ec, false},
		{"unknown type", unknown, false},
		{"RS256 among keys that are passed over", ec + "," + unknown + `,{"kty":"RSA","alg":"ES256K"},` + good, true},
		{"RS256 and a broken key", good + "," + broken, false},
		{"RS256 and null", good + ",null", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hasKey([]byte(`{"keys":[` + tt.keys + `]}`)); got != tt.want {
				t.Errorf("hasKey = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestARedirectIsNotFollowed: the status says what is wrong. Following it would get the
// same answer again until the client gives up.
func TestARedirectIsNotFollowed(t *testing.T) {
	s := newKeyServer(t)
	s.breakWith(noKeys["redirect"])

	resp, err := s.client.Get(s.url)
	if err != nil {
		t.Fatalf("err = %v, want the redirect itself", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusFound)
	}
}

// TestAFetchWithoutKeysIsTriedAgainSooner: a failure is not repeated for each request,
// and it does not keep the owner out for as long as keys that were fetched are kept.
func TestAFetchWithoutKeysIsTriedAgainSooner(t *testing.T) {
	key := newKey(t)
	for name, broken := range noKeys {
		t.Run(name, func(t *testing.T) {
			s := newKeyServer(t)
			s.publish("good", key)
			valid := s.token(t, "good", key)

			s.breakWith(broken)
			for range 10 {
				s.wantStatus(t, valid, http.StatusUnauthorized)
			}
			s.wantFetches(t, 1)

			s.breakWith(nil)
			s.advance(keysRetryAfter)
			s.wantStatus(t, valid, http.StatusOK)
			s.wantFetches(t, 2)
		})
	}
}

// TestAFetchWithoutKeysKeepsTheOnesThereAre: a forged token that makes the server fetch
// while the endpoint is broken does not lock the owner out.
func TestAFetchWithoutKeysKeepsTheOnesThereAre(t *testing.T) {
	key, forger := newKey(t), newKey(t)
	for name, broken := range noKeys {
		t.Run(name, func(t *testing.T) {
			s := newKeyServer(t)
			s.publish("good", key)
			valid := s.token(t, "good", key)
			s.wantStatus(t, valid, http.StatusOK)

			s.breakWith(broken)
			s.advance(keysFreshFor)
			s.wantStatus(t, s.token(t, "forged", forger), http.StatusUnauthorized)
			s.wantFetches(t, 2)
			s.wantStatus(t, valid, http.StatusOK)
		})
	}
}

// TestAFetchThatComesTooSoonGetsTheKeys: a request that finds no keys just as another has
// fetched them fetches again at once, and must get those keys and not an error. go-oidc
// leaves too little time between the two to have it happen through the verifier.
func TestAFetchThatComesTooSoonGetsTheKeys(t *testing.T) {
	s := newKeyServer(t)
	s.publish("good", newKey(t))

	var bodies [2]string
	for i := range bodies {
		resp, err := s.client.Get(s.url)
		if err != nil {
			t.Fatalf("fetch %d: %v", i+1, err)
		}
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("fetch %d: status %d, err %v", i+1, resp.StatusCode, err)
		}
		bodies[i] = string(body)
	}
	if bodies[0] == "" || bodies[0] != bodies[1] {
		t.Errorf("the second fetch got %q, want what the first got, %q", bodies[1], bodies[0])
	}
	s.wantFetches(t, 1)
}
