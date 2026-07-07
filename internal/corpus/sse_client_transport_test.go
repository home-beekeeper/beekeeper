package corpus

import (
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

// TestBuildSSEHTTPClientSuccess exercises the PRODUCTION mTLS transport builder
// for the SSE/org-key path (not the sseNewClientFn test seam). It must return a
// client whose Transport pins the org CA and never carries a wall-clock Timeout
// (the SSE stream is long-lived; lifetime is ctx-controlled — see the
// buildSSEHTTPClient doc comment).
func TestBuildSSEHTTPClientSuccess(t *testing.T) {
	cfg := newTestPushClientConfig(t, "machine-sse-transport")

	client, err := buildSSEHTTPClient(cfg)
	if err != nil {
		t.Fatalf("buildSSEHTTPClient: unexpected error: %v", err)
	}
	if client == nil {
		t.Fatal("buildSSEHTTPClient: returned nil client")
	}
	if client.Timeout != 0 {
		t.Errorf("buildSSEHTTPClient: Timeout = %v, want 0 (long-lived SSE stream must not be killed by a client deadline)", client.Timeout)
	}
	tr, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("buildSSEHTTPClient: Transport is %T, want *http.Transport", client.Transport)
	}
	if tr.TLSClientConfig == nil {
		t.Fatal("buildSSEHTTPClient: Transport.TLSClientConfig is nil (org CA pin missing)")
	}
	if tr.TLSClientConfig.InsecureSkipVerify {
		t.Error("buildSSEHTTPClient: InsecureSkipVerify must be false (T-34-13: never accept fan-out data over an unverified channel)")
	}
	if tr.TLSClientConfig.RootCAs == nil {
		t.Error("buildSSEHTTPClient: RootCAs must be non-nil (pinned org CA)")
	}
}

// TestBuildSSEHTTPClientFailsOnMissingCert asserts the transport builder fails
// closed (returns an error, no client) when the enrollment material is absent,
// rather than silently building an unauthenticated client.
func TestBuildSSEHTTPClientFailsOnMissingCert(t *testing.T) {
	cfg := newTestPushClientConfig(t, "machine-sse-missing")
	cfg.EnrollmentCertPath = filepath.Join(t.TempDir(), "does-not-exist.crt")

	client, err := buildSSEHTTPClient(cfg)
	if err == nil {
		t.Fatal("buildSSEHTTPClient: expected an error when the enrollment cert is missing")
	}
	if client != nil {
		t.Error("buildSSEHTTPClient: must return a nil client on error (fail closed)")
	}
}

// TestGrowBackoff pins the exponential-backoff doubling and cap that the
// SSESubscribe reconnect loop relies on.
func TestGrowBackoff(t *testing.T) {
	const max = 30 * time.Second
	cases := []struct {
		in, want time.Duration
	}{
		{1 * time.Second, 2 * time.Second},
		{2 * time.Second, 4 * time.Second},
		{8 * time.Second, 16 * time.Second},
		{16 * time.Second, max},  // 32s doubles past the cap -> clamped
		{max, max},               // already at cap -> stays
		{40 * time.Second, max},  // above cap -> clamped down
	}
	for _, c := range cases {
		if got := growBackoff(c.in, max); got != c.want {
			t.Errorf("growBackoff(%v, %v) = %v, want %v", c.in, max, got, c.want)
		}
	}
}
