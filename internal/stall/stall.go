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

// Handler lets a request to next run for as long as its body keeps being
// read or its response keeps being written: each chunk pushes the
// connection's deadlines to read and write from now. A transfer that stops
// moving still times out. A zero timeout leaves that deadline alone.
func Handler(read, write time.Duration, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d := &deadlines{rc: http.NewResponseController(w), read: read, write: write}
		r2 := *r
		if r.Body != nil && r.Body != http.NoBody {
			r2.Body = &body{ReadCloser: r.Body, d: d}
		}
		next.ServeHTTP(&writer{ResponseWriter: w, d: d}, &r2)
	})
}

type deadlines struct {
	rc          *http.ResponseController
	read, write time.Duration
}

// extend moves both deadlines on progress in either direction. The write
// deadline would otherwise run out during a long upload, before the response,
// and an expired read deadline cancels the request's context mid-download.
// Errors only mean the writer has no deadlines (e.g. in tests).
func (d *deadlines) extend() {
	now := time.Now()
	if d.read > 0 {
		_ = d.rc.SetReadDeadline(now.Add(d.read))
	}
	if d.write > 0 {
		_ = d.rc.SetWriteDeadline(now.Add(d.write))
	}
}

type body struct {
	io.ReadCloser
	d *deadlines
}

func (b *body) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.d.extend()
	}
	return n, err
}

type writer struct {
	http.ResponseWriter
	d *deadlines
}

func (w *writer) Write(p []byte) (int, error) {
	w.d.extend()
	return w.ResponseWriter.Write(p)
}

func (w *writer) Unwrap() http.ResponseWriter { return w.ResponseWriter }
