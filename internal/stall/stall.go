// Package stall turns the HTTP server's whole-request timeouts into
// no-progress timeouts for streamed transfers. http.Server's ReadTimeout and
// WriteTimeout bound a complete request, so they cut off any artifact too
// large to transfer in that time however steadily it is moving.
package stall

import (
	"io"
	"net/http"
	"time"
)

// Handler lets a request to next run for as long as its body keeps arriving
// or its response keeps being accepted: each chunk gets read or write from
// the moment the server starts on it, so time spent waiting for storage
// doesn't count. A transfer that stops moving still times out, and total
// bounds the whole request, so a client can't hold a connection forever by
// trickling. With a zero read or write, only total applies.
func Handler(read, write, total time.Duration, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d := &deadlines{rc: http.NewResponseController(w), read: read, write: write, end: time.Now().Add(total)}
		r2 := *r
		if r.Body != nil && r.Body != http.NoBody {
			r2.Body = &body{ReadCloser: r.Body, d: d}
		} else {
			d.bodyDone()
		}
		next.ServeHTTP(&writer{ResponseWriter: w, d: d}, &r2)
	})
}

// Errors from setting a deadline are ignored: they only mean the writer has
// no deadlines (e.g. in tests).
type deadlines struct {
	rc          *http.ResponseController
	read, write time.Duration
	end         time.Time
}

// next returns the deadline for a chunk starting now.
func (d *deadlines) next(timeout time.Duration) time.Time {
	if t := time.Now().Add(timeout); timeout > 0 && t.Before(d.end) {
		return t
	}
	return d.end
}

func (d *deadlines) extendRead()  { _ = d.rc.SetReadDeadline(d.next(d.read)) }
func (d *deadlines) extendWrite() { _ = d.rc.SetWriteDeadline(d.next(d.write)) }

// bodyDone leaves only the overall limit on reads. Once the body is in,
// net/http keeps reading the connection to notice a disconnect, and a read
// deadline expiring there would cancel the request's context.
func (d *deadlines) bodyDone() { _ = d.rc.SetReadDeadline(d.end) }

type body struct {
	io.ReadCloser
	d *deadlines
}

func (b *body) Read(p []byte) (int, error) {
	b.d.extendRead()
	n, err := b.ReadCloser.Read(p)
	if err == io.EOF {
		b.d.bodyDone()
	}
	return n, err
}

type writer struct {
	http.ResponseWriter
	d *deadlines
}

// WriteHeader extends too: a response without a body never calls Write.
func (w *writer) WriteHeader(code int) {
	w.d.extendWrite()
	w.ResponseWriter.WriteHeader(code)
}

func (w *writer) Write(p []byte) (int, error) {
	w.d.extendWrite()
	return w.ResponseWriter.Write(p)
}

func (w *writer) Unwrap() http.ResponseWriter { return w.ResponseWriter }
