package webserver

import (
	"compress/gzip"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// compressFrom is the least a response has to be to be worth compressing.
const compressFrom = 1 << 10

var gzipWriters = sync.Pool{New: func() any { return gzip.NewWriter(io.Discard) }}

// compress answers a GET that asks for gzip with the response of next compressed, when it
// is text of at least compressFrom bytes that next has not encoded itself. A HEAD has no
// body; it says no length where its GET would be compressed. What a POST is answered is
// left as it is, its writer too: http.MaxBytesReader tells the server's writer of a body
// that is too long, and no wrapper passes that on.
//
// Only what a browser says a page of this site asked for, or its user did (Sec-Fetch-Site
// same-origin or none), is compressed: the pages show what they were asked with beside
// what the ledger has, and another site that can have them asked for, and can see how long
// the answers are, could guess the one from the other (BREACH). One that says nothing of
// where the request came from is not compressed either.
func compress(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		from := r.Header.Values("Sec-Fetch-Site")
		ours := len(from) == 1 && (from[0] == "same-origin" || from[0] == "none")
		cw := &compressWriter{ResponseWriter: w, accepts: ours && acceptsGzip(r.Header), head: r.Method == http.MethodHead}
		next.ServeHTTP(cw, r)
		cw.finish()
	})
}

// acceptsGzip reports whether Accept-Encoding names gzip with a weight above zero.
func acceptsGzip(h http.Header) bool {
	for _, value := range h.Values("Accept-Encoding") {
		for part := range strings.SplitSeq(value, ",") {
			coding, params, _ := strings.Cut(part, ";")
			if !strings.EqualFold(strings.TrimSpace(coding), "gzip") {
				continue
			}
			name, weight, ok := strings.Cut(params, "=")
			if !ok || !strings.EqualFold(strings.TrimSpace(name), "q") {
				return true
			}
			q, err := strconv.ParseFloat(strings.TrimSpace(weight), 64)
			return err == nil && q > 0
		}
	}
	return false
}

// varyByEncoding says once that the response depends on Accept-Encoding, beside whatever
// else it already depends on.
func varyByEncoding(h http.Header) {
	for _, value := range h.Values("Vary") {
		for name := range strings.SplitSeq(value, ",") {
			if strings.EqualFold(strings.TrimSpace(name), "Accept-Encoding") {
				return
			}
		}
	}
	h.Add("Vary", "Accept-Encoding")
}

// compressWriter holds a response back until it is known whether it is long enough to be
// compressed: until compressFrom bytes are written, a flush, or the end of the handler.
type compressWriter struct {
	http.ResponseWriter
	accepts bool
	head    bool
	// bodiless is a HEAD whose GET would be compressed: what is written is dropped, so
	// that net/http does not take its length for that of the response.
	bodiless bool
	// status is what the handler gave, or 200 once it wrote; 0 before either.
	status int
	// held is what was written before the headers went out.
	held      []byte
	committed bool
	gz        *gzip.Writer
}

func (w *compressWriter) WriteHeader(status int) {
	switch {
	case status < http.StatusOK:
		w.ResponseWriter.WriteHeader(status)
	case w.status == 0:
		w.status = status
	}
}

func (w *compressWriter) Write(p []byte) (int, error) {
	if !w.committed {
		if w.status == 0 {
			w.status = http.StatusOK
		}
		if len(w.held)+len(p) < compressFrom {
			w.held = append(w.held, p...)
			return len(p), nil
		}
		if err := w.commit(true); err != nil {
			return 0, err
		}
	}
	switch {
	case w.bodiless:
		return len(p), nil
	case w.gz != nil:
		return w.gz.Write(p)
	}
	return w.ResponseWriter.Write(p)
}

// commit sends the headers and what is held; long says that the response has at least
// compressFrom bytes.
func (w *compressWriter) commit(long bool) error {
	w.committed = true
	h := w.Header()
	if w.compressible() {
		varyByEncoding(h)
		if long && w.accepts {
			h.Del("Content-Length")
			if w.head {
				w.bodiless = true
			} else {
				h.Set("Content-Encoding", "gzip")
				w.gz = gzipWriters.Get().(*gzip.Writer)
				w.gz.Reset(w.ResponseWriter)
			}
		}
	}
	w.ResponseWriter.WriteHeader(w.status)
	if len(w.held) == 0 || w.bodiless {
		return nil
	}
	var err error
	if w.gz != nil {
		_, err = w.gz.Write(w.held)
	} else {
		_, err = w.ResponseWriter.Write(w.held)
	}
	w.held = nil
	return err
}

func (w *compressWriter) compressible() bool {
	switch w.status {
	case http.StatusNoContent, http.StatusPartialContent, http.StatusNotModified:
		return false
	}
	if w.Header().Get("Content-Encoding") != "" {
		return false
	}
	kind, _, err := mime.ParseMediaType(w.Header().Get("Content-Type"))
	if err != nil {
		return false
	}
	switch kind {
	case "text/html", "text/css", "text/plain", "application/json", "image/svg+xml":
		return true
	}
	return false
}

// finish sends what is still held and ends the compressed stream. A handler that wrote
// nothing is left to net/http.
func (w *compressWriter) finish() {
	// A write that fails is of a client that has gone: there is nobody left to tell.
	if !w.committed && w.status != 0 {
		_ = w.commit(false)
	}
	if w.gz != nil {
		_ = w.gz.Close()
		w.gz.Reset(io.Discard)
		gzipWriters.Put(w.gz)
		w.gz = nil
	}
}

// FlushError sends what is held, uncompressed when it is still short, and flushes the
// writer underneath. An http.ResponseController calls it.
func (w *compressWriter) FlushError() error {
	if !w.committed {
		if w.status == 0 {
			w.status = http.StatusOK
		}
		if err := w.commit(false); err != nil {
			return err
		}
	}
	if w.gz != nil {
		if err := w.gz.Flush(); err != nil {
			return err
		}
	}
	return http.NewResponseController(w.ResponseWriter).Flush()
}

// Flush implements http.Flusher.
func (w *compressWriter) Flush() { _ = w.FlushError() }

// Unwrap lets an http.ResponseController reach the writer underneath for what this one
// has no method for: the deadlines of the connection, hijacking.
func (w *compressWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
