package corpus

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// swapSSEClientFn points the sseNewClientFn seam at srv's client and returns a
// restore func (call via defer).
func swapSSEClientFn(srv *httptest.Server) func() {
	orig := sseNewClientFn
	sseNewClientFn = func(cfg PushClientConfig) (*http.Client, error) { return srv.Client(), nil }
	return func() { sseNewClientFn = orig }
}

// TestSSESubscribeRetriesAfterNon200 covers the non-200 reconnect branch: the
// first connection returns 500 (rejected, backoff), the second streams a valid
// event. The subscriber must reject the 500 without delivering anything, then
// recover and deliver the event on reconnect.
func TestSSESubscribeRetriesAfterNon200(t *testing.T) {
	var conns int32
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/events", func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&conns, 1) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		flusher, ok := w.(http.Flusher)
		if !ok {
			t.Error("ResponseWriter is not a Flusher")
			return
		}
		fmt.Fprint(w, "id: 7\ndata: {}\n\n")
		flusher.Flush()
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	defer swapSSEClientFn(srv)()

	ctx, cancel := context.WithCancel(context.Background())
	cfg := PushClientConfig{AggregatorURL: srv.URL}
	var delivered int32
	done := make(chan struct{})
	go func() {
		SSESubscribe(ctx, cfg, func(_ []byte, id string) {
			atomic.AddInt32(&delivered, 1)
			if id == "7" {
				cancel()
			}
		})
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("SSESubscribe did not recover after a non-200 response")
	}
	if atomic.LoadInt32(&conns) < 2 {
		t.Errorf("expected a reconnect after the 500 response, saw %d connection(s)", conns)
	}
	if atomic.LoadInt32(&delivered) != 1 {
		t.Errorf("delivered %d events, want exactly 1 (the 500 must deliver nothing)", delivered)
	}
}

// TestSSESubscribeRetriesAfterConnError covers the client.Do connection-error
// reconnect branch: every dial to an unreachable address fails, so the loop
// must back off and retry (growBackoff + continue) rather than return, until
// ctx is cancelled. Letting one full backoff elapse before cancelling exercises
// both the retry-after-error path and the cancel-during-backoff return.
func TestSSESubscribeRetriesAfterConnError(t *testing.T) {
	origFn := sseNewClientFn
	sseNewClientFn = func(cfg PushClientConfig) (*http.Client, error) {
		return &http.Client{Timeout: 500 * time.Millisecond}, nil
	}
	defer func() { sseNewClientFn = origFn }()

	ctx, cancel := context.WithCancel(context.Background())
	// Port 1 on loopback refuses immediately, so client.Do returns an error fast.
	cfg := PushClientConfig{AggregatorURL: "http://127.0.0.1:1"}

	done := make(chan struct{})
	go func() {
		SSESubscribe(ctx, cfg, func([]byte, string) {})
		close(done)
	}()

	// Let the first 1s backoff complete (forcing growBackoff + a second dial),
	// then cancel mid-backoff on the second iteration.
	time.Sleep(1100 * time.Millisecond)
	cancel()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("SSESubscribe did not return after ctx cancellation")
	}
}

// TestFetchAndPinOrgKeyRejectsNon200 covers the non-200 fail-closed branch.
func TestFetchAndPinOrgKeyRejectsNon200(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	defer swapSSEClientFn(srv)()

	keyPath := filepath.Join(t.TempDir(), "org.key")
	cfg := PushClientConfig{AggregatorURL: srv.URL, OrgSigningPublicKeyPath: keyPath}
	if err := FetchAndPinOrgKey(context.Background(), cfg); err == nil {
		t.Error("expected an error on a non-200 org-key response")
	}
	if _, err := os.Stat(keyPath); err == nil {
		t.Error("no key file must be written on a non-200 response")
	}
}

// TestFetchAndPinOrgKeyRejectsMalformedJSON covers the decode fail-closed branch.
func TestFetchAndPinOrgKeyRejectsMalformedJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "definitely not json")
	}))
	defer srv.Close()
	defer swapSSEClientFn(srv)()

	cfg := PushClientConfig{AggregatorURL: srv.URL, OrgSigningPublicKeyPath: filepath.Join(t.TempDir(), "org.key")}
	if err := FetchAndPinOrgKey(context.Background(), cfg); err == nil {
		t.Error("expected an error on malformed org-key JSON")
	}
}

// TestFetchAndPinOrgKeyWriteFailure serves a well-formed 32-byte key but makes
// the output path unwritable (its parent is a regular file), covering the
// mkdir/create-file fail-closed branch — a valid key that cannot be persisted
// must surface an error, not be silently dropped.
func TestFetchAndPinOrgKeyWriteFailure(t *testing.T) {
	validHex := hex.EncodeToString(make([]byte, ed25519.PublicKeySize))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"org_public_key_hex":%q}`, validHex)
	}))
	defer srv.Close()
	defer swapSSEClientFn(srv)()

	dir := t.TempDir()
	fileAsParent := filepath.Join(dir, "iam-a-file")
	if err := os.WriteFile(fileAsParent, []byte("x"), 0o600); err != nil {
		t.Fatalf("seed blocker file: %v", err)
	}
	// OrgSigningPublicKeyPath's parent is a regular file -> MkdirAll fails.
	cfg := PushClientConfig{
		AggregatorURL:           srv.URL,
		OrgSigningPublicKeyPath: filepath.Join(fileAsParent, "org.key"),
	}
	if err := FetchAndPinOrgKey(context.Background(), cfg); err == nil {
		t.Error("expected an error when the org-key output path is unwritable")
	}
}
