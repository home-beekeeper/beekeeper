package aggregate

// These tests drive the PRODUCTION Start() assembly path (TLS load, CA load,
// store load, org-key load, mux wiring, HTTP server construction, graceful
// shutdown) end to end, rather than hand-building a server{} struct as the
// other tests do. This is what catches a Start()-only wiring regression — e.g.
// forgetting to construct seenNonces or the rate limiter, or registering a
// route on the wrong handler — that a hand-built harness would mask.

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// freeLoopbackAddr binds an ephemeral loopback port, records it, and releases it
// so Start() can rebind. The brief unbound window is tolerated by the connect
// retry loop in the caller.
func freeLoopbackAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve loopback port: %v", err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	return addr
}

// TestStartServesCACertAndShutsDownCleanly starts the real aggregator, fetches
// the unauthenticated CA cert over TLS to prove the listener + mux are live and
// correctly assembled, then cancels the context and asserts Start returns nil
// (ErrServerClosed is swallowed by design).
func TestStartServesCACertAndShutsDownCleanly(t *testing.T) {
	tc := newTestCerts(t)
	cfg := tc.cfg
	cfg.ListenAddr = freeLoopbackAddr(t)
	cfg.OrgSigningKeyPath = filepath.Join(tc.dir, "org-signing.key")

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- Start(ctx, cfg) }()

	client := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: buildOrgCAPool(t, tc)},
		},
	}
	url := "https://" + cfg.ListenAddr + "/api/v1/ca.crt"

	// Poll until the server is accepting connections (Start rebinds the port
	// asynchronously after freeLoopbackAddr released it).
	var body []byte
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := client.Get(url)
		if err == nil {
			body, _ = io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("GET /api/v1/ca.crt: status = %d, want 200", resp.StatusCode)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("aggregator never came up: last error: %v", err)
		}
		time.Sleep(25 * time.Millisecond)
	}

	if string(body) != string(tc.caCertPEM) {
		t.Errorf("GET /api/v1/ca.crt body did not match the on-disk CA cert PEM")
	}

	// The org signing key must have been created on the happy path (proves the
	// LoadOrCreateSigningKey step in Start actually ran).
	if _, err := os.Stat(cfg.OrgSigningKeyPath); err != nil {
		t.Errorf("Start did not create the org signing key at %s: %v", cfg.OrgSigningKeyPath, err)
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Errorf("Start returned %v after ctx cancel, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Start did not return within 5s of ctx cancel")
	}
}

// TestStartFailsClosedWithoutServingCert asserts the TLS-required gate: with no
// serving certificate on disk, Start returns an error from loadTLSConfig BEFORE
// binding any port (no plaintext fallback).
func TestStartFailsClosedWithoutServingCert(t *testing.T) {
	tc := newTestCerts(t)
	cfg := tc.cfg
	cfg.ServingCertPath = filepath.Join(tc.dir, "nonexistent-serving.crt")
	cfg.ListenAddr = freeLoopbackAddr(t)
	cfg.OrgSigningKeyPath = filepath.Join(tc.dir, "org-signing.key")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	err := Start(ctx, cfg)
	if err == nil {
		t.Fatal("Start: expected an error when the serving cert is missing (TLS-required gate)")
	}
}
