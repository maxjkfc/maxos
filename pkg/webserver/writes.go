package webserver

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// TokenField is the field of a form that carries the token of the page it was on. A
// template writes it as a hidden input with the Token of the layout's data.
const TokenField = "token"

// maxForm is the most a form may send. The forms are a few short fields.
const maxForm = 64 << 10

// uploadTime is how long a form that sends files may take to arrive: a photograph over
// the connection of a phone. Any other request has the time the server gives every one.
// It is a variable so that a test need not wait as long.
var uploadTime = 3 * time.Minute

// tokenAge is how long the token of a form is good for: a page left open over a day
// has to be loaded again.
const tokenAge = 12 * time.Hour

// minKey is the least a key of the tokens may be.
const minKey = 32

// Action does what a form asks for, and says which page of the site to show next. An
// *Error is shown with its status; any other error is a 500.
type Action func(r *http.Request) (next string, err error)

// Writes reports whether the pages take forms: a registrar adds the pages that have
// one, and its actions, only then.
func (s *Site) Writes() bool { return s.key != nil }

// Post has the action done for a form sent to the pattern, and then sends the browser
// to the page it names (303), so that loading that page again sends nothing twice. It
// is an error of the build when the pages do not take forms.
//
// An action is reached only by a form of a page of this site that the user loaded not
// long ago: see Site.methods.
func (s *Site) Post(pattern string, a Action) {
	if !s.Writes() {
		s.errs = append(s.errs, fmt.Errorf("webserver: route POST %s: these pages only read", pattern))
		return
	}
	if !strings.HasPrefix(pattern, Prefix+"/") {
		s.errs = append(s.errs, fmt.Errorf("webserver: route %q is not under %s", pattern, Prefix))
		return
	}
	s.handle(http.MethodPost, pattern, func(w http.ResponseWriter, r *http.Request) {
		next, err := a(r)
		if err != nil {
			s.renderError(w, r, err)
			return
		}
		if !strings.HasPrefix(next, Prefix+"/") {
			s.renderError(w, r, fmt.Errorf("webserver: the action of %s goes on to %q, which is not under %s", pattern, next, Prefix))
			return
		}
		http.Redirect(w, r, next, http.StatusSeeOther)
	})
}

// PostFiles is Post for a form that sends files (enctype multipart/form-data) of at most
// most bytes in all, to a path that is written out, with no wildcard. The action finds
// the fields in r.PostForm as ever, and the files in r.MultipartForm, which are kept in
// memory. A form that sends more is answered 413.
func (s *Site) PostFiles(path string, most int64, a Action) {
	if strings.ContainsAny(path, "{} ") || most <= 0 {
		s.errs = append(s.errs, fmt.Errorf("webserver: route POST %s: a form with files needs a path with no wildcard and a size", path))
		return
	}
	if s.files == nil {
		s.files = make(map[string]int64)
	}
	s.files[path] = most
	s.Post(path, a)
}

// SenderHeader is the header that a program has to send, with any value or none, with what it
// sends to a path of Site.PostBody. No form of a page can send a header of its own, and a
// script of another site that does is asked first by its browser (a preflight), which
// these pages answer with a 405: so what carries it was sent by no page of any site.
const SenderHeader = "X-Maxos-Sender"

// Reply is what a program is answered: a status, and a few lines of plain text for the
// user of the program to read.
type Reply struct {
	Status int
	Text   string
}

// Receiver takes what a program sent as the body of its request. An error is logged, and
// answered as a 500 that does not say what went wrong; or with the reply, when it comes
// with one that has a status: what was sent was taken, and something after it failed.
type Receiver func(r *http.Request, body []byte) (Reply, error)

// PostBody has the receiver take the body, of at most most bytes, that a program which
// is no browser sends to the path, which is written out, with no wildcard: a shortcut of
// a phone that has no page open, and so no token of one. The user is who the guard says,
// as on every page. In the place of the token, the request has to carry SenderHeader and
// nothing that a browser says of a request it sends: where it sent it from, for what, and
// how (Sec-Fetch-Site, Sec-Fetch-Dest, Sec-Fetch-Mode), which every browser of today
// does, and the Origin, which every browser sends with a POST, an old one too. See
// SenderHeader for what that keeps out. It is answered in plain text.
func (s *Site) PostBody(path string, most int64, a Receiver) {
	if !s.Writes() {
		s.errs = append(s.errs, fmt.Errorf("webserver: route POST %s: these pages only read", path))
		return
	}
	if !strings.HasPrefix(path, Prefix+"/") || strings.ContainsAny(path, "{} ") || most <= 0 {
		s.errs = append(s.errs, fmt.Errorf("webserver: route POST %s: a body is taken at a path under %s with no wildcard, up to a size", path, Prefix))
		return
	}
	if s.bodies == nil {
		s.bodies = make(map[string]bool)
	}
	s.bodies[path] = true
	s.handle(http.MethodPost, path, func(w http.ResponseWriter, r *http.Request) {
		reply, err := s.receive(w, r, most, a)
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				s.logger.Error("web: request failed", "method", r.Method, "path", r.URL.Path, "err", err)
			}
			if reply.Status == 0 {
				reply = Reply{Status: http.StatusInternalServerError, Text: "伺服器發生錯誤，請稍後再試。"}
			}
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(reply.Status)
		_, _ = io.WriteString(w, reply.Text+"\n")
	})
}

// receive checks that a program sent the request, reads its body, and gives it to a.
func (s *Site) receive(w http.ResponseWriter, r *http.Request, most int64, a Receiver) (Reply, error) {
	for _, said := range []string{"Sec-Fetch-Site", "Sec-Fetch-Dest", "Sec-Fetch-Mode", "Origin"} {
		if len(r.Header.Values(said)) != 0 {
			return Reply{Status: http.StatusForbidden, Text: "這個網址只收捷徑送來的東西，不收瀏覽器送的。"}, nil
		}
	}
	if len(r.Header.Values(SenderHeader)) == 0 {
		return Reply{Status: http.StatusForbidden, Text: "這個網址只收捷徑送來的東西，而且要帶 " + SenderHeader + " 標頭。"}, nil
	}
	// More time than a request has, as for a form with files: see Site.form.
	if err := http.NewResponseController(w).SetReadDeadline(time.Now().Add(uploadTime)); err != nil {
		s.logger.Warn("web: a body was not given more time to arrive", "path", r.URL.Path, "err", err)
	}
	// All of it in memory: nothing that is sent is written to a disk.
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, most))
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		return Reply{Status: http.StatusRequestEntityTooLarge, Text: "檔案太大了，這裡收不下。"}, nil
	case errors.Is(err, os.ErrDeadlineExceeded):
		return Reply{Status: http.StatusRequestTimeout, Text: "檔案傳得太久，沒有收完。換個比較快的網路再試。"}, nil
	case err != nil:
		return Reply{Status: http.StatusBadRequest, Text: "送來的東西讀不出來。"}, nil
	}
	return a(r, body)
}

// form lets a form through when it was sent by a page of this site, and carries the
// token that page was given for the user. It reads the form, which an action then
// finds in r.PostForm.
func (s *Site) form(w http.ResponseWriter, r *http.Request) error {
	if len(r.Header.Values("Sec-Fetch-Site")) == 0 {
		return &Error{Status: http.StatusForbidden, Message: "這個瀏覽器沒有說表單是從哪裡送出的，所以不收。請用較新的瀏覽器（Safari 16.4、Chrome 76、Firefox 90 以上）。"}
	}
	if !fromThisSite(r) {
		return &Error{Status: http.StatusForbidden, Message: "這個表單不是從這裡的頁面送出的。"}
	}
	if most, files := s.files[r.URL.Path]; files {
		// More time than a request has, now that a page of this site is known to send it.
		// A writer that cannot give it, as one that wraps the server's and does not say
		// so (Unwrap), leaves the form the time of any request: that is said, for a slow
		// phone then fails where it should not.
		if err := http.NewResponseController(w).SetReadDeadline(time.Now().Add(uploadTime)); err != nil {
			s.logger.Warn("web: a form with files was not given more time to arrive", "path", r.URL.Path, "err", err)
		}
		// The fields beside the files are a few short ones.
		r.Body = http.MaxBytesReader(w, r.Body, most+maxForm)
		// All of it in memory: nothing of a form is written to a disk.
		if err := r.ParseMultipartForm(most + maxForm); err != nil {
			var tooLarge *http.MaxBytesError
			switch {
			case errors.As(err, &tooLarge):
				return &Error{Status: http.StatusRequestEntityTooLarge, Message: "檔案太大了，這裡收不下。"}
			case errors.Is(err, os.ErrDeadlineExceeded):
				return &Error{Status: http.StatusRequestTimeout, Message: "檔案傳得太久，沒有收完。換個比較快的網路，或把檔案縮小再試。"}
			}
			return BadRequest("表單讀不出來。")
		}
	} else {
		r.Body = http.MaxBytesReader(w, r.Body, maxForm)
		if err := r.ParseForm(); err != nil {
			return BadRequest("表單讀不出來。")
		}
	}
	user, _ := UserFrom(r.Context())
	if !s.tokenIsGood(user, r.PostForm.Get(TokenField)) {
		return &Error{Status: http.StatusForbidden, Message: "這一頁開太久了。請回到上一頁重新整理，再送一次。"}
	}
	return nil
}

// fromThisSite reports whether the browser says a page of this site sent the request,
// which every browser of today does with Sec-Fetch-Site. One that does not say is
// refused: the Origin is no help, for a page sent with Referrer-Policy: no-referrer, as
// these are, has its forms sent with an Origin of null.
func fromThisSite(r *http.Request) bool {
	site := r.Header.Values("Sec-Fetch-Site")
	return len(site) == 1 && site[0] == "same-origin"
}

// token is what a form of a page shown to user now carries: the time, and the MAC of
// the user and the time under the key of the site.
func (s *Site) token(user User) string {
	if !s.Writes() {
		return ""
	}
	at := strconv.FormatInt(s.now().Unix(), 10)
	return at + "." + hex.EncodeToString(s.mac(user, at))
}

func (s *Site) mac(user User, at string) []byte {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte(at))
	m.Write([]byte{0})
	m.Write([]byte(user.Name))
	return m.Sum(nil)
}

func (s *Site) tokenIsGood(user User, token string) bool {
	at, sum, ok := strings.Cut(token, ".")
	if !ok {
		return false
	}
	got, err := hex.DecodeString(sum)
	if err != nil || !hmac.Equal(got, s.mac(user, at)) {
		return false
	}
	unix, err := strconv.ParseInt(at, 10, 64)
	if err != nil {
		return false
	}
	age := s.now().Sub(time.Unix(unix, 0))
	return age >= -time.Minute && age <= tokenAge
}

var errShortKey = errors.New("webserver: the key of the forms is shorter than 32 bytes")
