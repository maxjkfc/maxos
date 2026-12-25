package webserver

import (
	"bytes"
	"testing"
	"time"
)

func TestTheTokenOfAFormIsOfOneUserAndOfHalfADay(t *testing.T) {
	at := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	site := &Site{key: bytes.Repeat([]byte{7}, 32), now: func() time.Time { return at }}
	owner, other := User{Name: "you@example.com"}, User{Name: "other@example.com"}
	token := site.token(owner)

	for _, tt := range []struct {
		name  string
		user  User
		token string
		after time.Duration
		want  bool
	}{
		{"at once", owner, token, 0, true},
		{"within half a day", owner, token, 12 * time.Hour, true},
		{"after half a day", owner, token, 12*time.Hour + time.Second, false},
		{"from a clock that is far ahead", owner, token, -2 * time.Minute, false},
		{"of another user", other, token, 0, false},
		{"with another time and the same sum", owner, "1" + token, 0, false},
		{"cut short", owner, token[:len(token)-2], 0, false},
		{"none", owner, "", 0, false},
		{"no sum", owner, "1794657600.", 0, false},
	} {
		site.now = func() time.Time { return at.Add(tt.after) }
		if got := site.tokenIsGood(tt.user, tt.token); got != tt.want {
			t.Errorf("%s: good is %v, want %v", tt.name, got, tt.want)
		}
	}

	site.now = func() time.Time { return at }
	if (&Site{key: bytes.Repeat([]byte{8}, 32), now: site.now}).tokenIsGood(owner, token) {
		t.Error("a token is good under another key")
	}
	if got := (&Site{now: site.now}).token(owner); got != "" {
		t.Errorf("pages that only read give the token %q, want none", got)
	}
}

// SetUploadTime gives the tests of the package from outside another time for a form with
// files to arrive in, and gives back the way to put the old one back.
func SetUploadTime(d time.Duration) (restore func()) {
	old := uploadTime
	uploadTime = d
	return func() { uploadTime = old }
}
