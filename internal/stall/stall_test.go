package stall

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const (
	timeout = 300 * time.Millisecond
	step    = 100 * time.Millisecond
	chunks  = 10 // a steady transfer takes chunks*step, well past timeout
)

func newServer(t *testing.T, h http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewUnstartedServer(Handler(timeout, timeout, h))
	srv.Config.ReadTimeout = timeout
	srv.Config.WriteTimeout = timeout
	srv.Start()
	t.Cleanup(srv.Close)
	return srv.URL
}

// trickle yields one byte per pause, chunks times.
type trickle struct {
	left  int
	pause time.Duration
}

func (s *trickle) Read(p []byte) (int, error) {
	if s.left == 0 {
		return 0, io.EOF
	}
	time.Sleep(s.pause)
	s.left--
	p[0] = 'x'
	return 1, nil
}

func upload(t *testing.T, pause time.Duration) (received int64, readErr error) {
	t.Helper()
	done := make(chan struct{})
	url := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		received, readErr = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusAccepted)
	})
	req, err := http.NewRequest(http.MethodPut, url, &trickle{left: chunks, pause: pause})
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = chunks
	resp, err := http.DefaultClient.Do(req)
	if err == nil {
		_ = resp.Body.Close()
	}
	<-done
	if readErr == nil && (err != nil || resp.StatusCode != http.StatusAccepted) {
		t.Fatalf("upload was read in full but the response failed: %v, %v", resp, err)
	}
	return received, readErr
}

func TestSteadyUploadOutlivesTimeout(t *testing.T) {
	if n, err := upload(t, step); err != nil || n != chunks {
		t.Fatalf("read %d bytes, err %v; want %d, nil", n, err, chunks)
	}
}

func TestStalledUploadTimesOut(t *testing.T) {
	if n, err := upload(t, 3*timeout); err == nil {
		t.Fatalf("read %d bytes without error, want a timeout", n)
	}
}

func TestSteadyDownloadOutlivesTimeout(t *testing.T) {
	ctxErr := make(chan error, 1)
	url := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		for range chunks {
			time.Sleep(step)
			_, _ = w.Write([]byte("x"))
			_ = http.NewResponseController(w).Flush()
		}
		ctxErr <- r.Context().Err()
	})
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	got, err := io.ReadAll(resp.Body)
	if err != nil || string(got) != strings.Repeat("x", chunks) {
		t.Fatalf("got %q, err %v", got, err)
	}
	if err := <-ctxErr; err != nil {
		t.Fatalf("request context ended mid-download: %v", err)
	}
}
