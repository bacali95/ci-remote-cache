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
	return newServerWithLimit(t, time.Hour, h)
}

func newServerWithLimit(t *testing.T, total time.Duration, h http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewUnstartedServer(Handler(timeout, timeout, total, h))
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

// Storage being slow, both mid-upload and after the last byte, must not
// count against a client that isn't.
func TestSlowStorageDoesNotFailUpload(t *testing.T) {
	const size = 20 << 20 // more than the socket buffers hold
	errs := make(chan error, 2)
	url := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadFull(r.Body, make([]byte, 1024))
		time.Sleep(2 * timeout)
		_, err := io.Copy(io.Discard, r.Body)
		errs <- err
		time.Sleep(2 * timeout)
		errs <- r.Context().Err()
		w.WriteHeader(http.StatusOK)
	})
	resp, err := http.Post(url, "", strings.NewReader(strings.Repeat("x", size)))
	if err := <-errs; err != nil {
		t.Fatalf("read after a storage pause: %v", err)
	}
	if err := <-errs; err != nil {
		t.Fatalf("request context ended while storage finalized: %v", err)
	}
	if err != nil {
		t.Fatalf("no response: %v", err)
	}
	_ = resp.Body.Close()
}

func TestSlowStorageDoesNotFailDownload(t *testing.T) {
	ctxErr := make(chan error, 1)
	url := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * timeout)
		ctxErr <- r.Context().Err()
		_, _ = w.Write([]byte("x"))
	})
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if err := <-ctxErr; err != nil {
		t.Fatalf("request context ended while waiting for storage: %v", err)
	}
}

func TestTotalLimitEndsSteadyTransfers(t *testing.T) {
	const total = chunks * step / 2
	readErr := make(chan error, 1)
	up := newServerWithLimit(t, total, func(_ http.ResponseWriter, r *http.Request) {
		_, err := io.Copy(io.Discard, r.Body)
		readErr <- err
	})
	req, err := http.NewRequest(http.MethodPut, up, &trickle{left: chunks, pause: step})
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = chunks
	if resp, err := http.DefaultClient.Do(req); err == nil {
		_ = resp.Body.Close()
	}
	if err := <-readErr; err == nil {
		t.Error("upload outlived the total limit")
	}

	down := newServerWithLimit(t, total, func(w http.ResponseWriter, _ *http.Request) {
		for range chunks {
			time.Sleep(step)
			_, _ = w.Write([]byte("x"))
			_ = http.NewResponseController(w).Flush()
		}
	})
	resp, err := http.Get(down)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if got, err := io.ReadAll(resp.Body); err == nil {
		t.Errorf("download outlived the total limit: got %d bytes", len(got))
	}
}
