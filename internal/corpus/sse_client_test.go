package corpus

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// --- Task 1: SSESubscribe reconnect/resume via Last-Event-ID ---

// TestSSESubscribeReconnectResumesLastEventID drives a plain (non-mTLS)
// httptest server through the sseNewClientFn seam: the first connection
// streams events id=1 and id=2 then drops; the reconnect request must carry
// `Last-Event-ID: 2`, and no event before 2 is re-delivered as "new" after
// resume (only 1, 2, 3 are ever observed, each exactly once, in order).
func TestSSESubscribeReconnectResumesLastEventID(t *testing.T) {
	var connCount int32
	var mu sync.Mutex
	var gotLastEventID string

	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/events", func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&connCount, 1)
		flusher, ok := w.(http.Flusher)
		if !ok {
			t.Fatal("test server ResponseWriter does not support flushing")
		}
		if n == 1 {
			fmt.Fprint(w, "id: 1\ndata: {}\n\n")
			flusher.Flush()
			fmt.Fprint(w, "id: 2\ndata: {}\n\n")
			flusher.Flush()
			return // drop the connection after event 2
		}
		mu.Lock()
		gotLastEventID = r.Header.Get("Last-Event-ID")
		mu.Unlock()
		fmt.Fprint(w, "id: 3\ndata: {}\n\n")
		flusher.Flush()
		// Let the handler return naturally (clean close) after event 3; the
		// test cancels ctx synchronously from within onEvent(id="3") before
		// the subscribe loop can act on a third reconnect.
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	origFn := sseNewClientFn
	sseNewClientFn = func(cfg PushClientConfig) (*http.Client, error) {
		return srv.Client(), nil
	}
	defer func() { sseNewClientFn = origFn }()

	cfg := PushClientConfig{AggregatorURL: srv.URL}
	ctx, cancel := context.WithCancel(context.Background())

	var idsMu sync.Mutex
	var ids []string

	done := make(chan struct{})
	go func() {
		SSESubscribe(ctx, cfg, func(data []byte, id string) {
			idsMu.Lock()
			ids = append(ids, id)
			idsMu.Unlock()
			if id == "3" {
				cancel()
			}
		})
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("SSESubscribe did not return within 10s of ctx cancellation")
	}

	mu.Lock()
	last := gotLastEventID
	mu.Unlock()
	if last != "2" {
		t.Errorf("reconnect request Last-Event-ID header = %q, want %q", last, "2")
	}

	idsMu.Lock()
	defer idsMu.Unlock()
	want := []string{"1", "2", "3"}
	if len(ids) != len(want) {
		t.Fatalf("received event ids = %v, want %v", ids, want)
	}
	for i, id := range ids {
		if id != want[i] {
			t.Errorf("event %d id = %q, want %q (no event before 2 must be re-delivered after resume)", i, id, want[i])
		}
	}
}

// TestSSESubscribeReturnsOnContextCancel proves the transport-level (not
// onEvent-triggered) cancellation path returns promptly, covering the
// "returns when ctx is cancelled" contract independent of any server
// activity.
func TestSSESubscribeReturnsOnContextCancel(t *testing.T) {
	origFn := sseNewClientFn
	// Every dial fails immediately -> the loop sits in backoff sleep, which
	// must be interrupted by ctx cancellation rather than waiting out the
	// full backoff duration.
	sseNewClientFn = func(cfg PushClientConfig) (*http.Client, error) {
		return nil, fmt.Errorf("simulated: no transport available")
	}
	defer func() { sseNewClientFn = origFn }()

	ctx, cancel := context.WithCancel(context.Background())
	cfg := PushClientConfig{AggregatorURL: "https://unreachable.invalid"}

	done := make(chan struct{})
	go func() {
		SSESubscribe(ctx, cfg, func([]byte, string) {})
		close(done)
	}()

	// Give the loop a moment to enter its backoff sleep, then cancel.
	time.Sleep(20 * time.Millisecond)
	cancel()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("SSESubscribe did not return promptly after ctx cancellation during backoff")
	}
}

// TestSSESubscribeDeliversRawFrameBytes proves the Phase 35 raw-bytes seam:
// onEvent receives the frame's raw, undecoded bytes (not a decoded
// PushEnvelope) together with the correct event id. This is what puts the
// hardened, fuzzed corpus.ParseReceivedEnvelope on the live receive path
// instead of an unbounded json.Unmarshal inside the transport layer.
func TestSSESubscribeDeliversRawFrameBytes(t *testing.T) {
	const rawJSON = `{"signature":{"package_or_extension_id":"npm:raw-bytes-probe"}}`

	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/events", func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			t.Fatal("test server ResponseWriter does not support flushing")
		}
		fmt.Fprintf(w, "id: raw-1\ndata: %s\n\n", rawJSON)
		flusher.Flush()
		// Let the handler return naturally; the test cancels ctx from
		// within onEvent once the frame has been observed.
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	origFn := sseNewClientFn
	sseNewClientFn = func(cfg PushClientConfig) (*http.Client, error) {
		return srv.Client(), nil
	}
	defer func() { sseNewClientFn = origFn }()

	cfg := PushClientConfig{AggregatorURL: srv.URL}
	ctx, cancel := context.WithCancel(context.Background())

	var mu sync.Mutex
	var gotData []byte
	var gotID string

	done := make(chan struct{})
	go func() {
		SSESubscribe(ctx, cfg, func(data []byte, id string) {
			mu.Lock()
			gotData = append([]byte(nil), data...)
			gotID = id
			mu.Unlock()
			cancel()
		})
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("SSESubscribe did not return within 10s of ctx cancellation")
	}

	mu.Lock()
	defer mu.Unlock()
	if gotID != "raw-1" {
		t.Errorf("onEvent event id = %q, want %q", gotID, "raw-1")
	}
	if string(gotData) != rawJSON {
		t.Errorf("onEvent data = %q, want the raw undecoded frame bytes %q", gotData, rawJSON)
	}
}

// --- Task 1: scanSSEEvents frame parser ---

func TestScanSSEEvents(t *testing.T) {
	input := "id: 1\ndata: hello\n\n" +
		"event: resync\n\n" +
		"id: 2\ndata: line1\ndata: line2\n\n" +
		": keep-alive comment, not a field\n\n" +
		"unknown-field: ignored\ndata: still-works\n\n"

	type frame struct {
		id   string
		data string
	}
	var got []frame
	scanSSEEvents(strings.NewReader(input), func(id string, data []byte) {
		got = append(got, frame{id: id, data: string(data)})
	})

	want := []frame{
		{id: "1", data: "hello"},
		{id: "", data: ""}, // event: resync surfaced (no panic), no id/data
		{id: "2", data: "line1\nline2"},
		{id: "", data: "still-works"},
	}
	if len(got) != len(want) {
		t.Fatalf("scanSSEEvents produced %d frames, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("frame %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestScanSSEEventsEmptyFrameProducesNoCall(t *testing.T) {
	// A stray blank line and a keep-alive-only comment must never invoke
	// onEvent — only frames with at least one recognized field do.
	input := "\n\n: just a comment\n\n"
	var calls int
	scanSSEEvents(strings.NewReader(input), func(string, []byte) { calls++ })
	if calls != 0 {
		t.Errorf("scanSSEEvents invoked onEvent %d times for an empty/comment-only input, want 0", calls)
	}
}

// --- Task 1: FetchAndPinOrgKey ---

func TestFetchAndPinOrgKey(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate test org key: %v", err)
	}
	wantHex := hex.EncodeToString(pub)

	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/org-key", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"org_public_key_hex":%q}`, wantHex)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	origFn := sseNewClientFn
	defer func() { sseNewClientFn = origFn }()
	sseNewClientFn = func(cfg PushClientConfig) (*http.Client, error) {
		return srv.Client(), nil
	}

	dir := t.TempDir()
	keyPath := filepath.Join(dir, "org-signing-public.key")
	cfg := PushClientConfig{AggregatorURL: srv.URL, OrgSigningPublicKeyPath: keyPath}

	if err := FetchAndPinOrgKey(context.Background(), cfg); err != nil {
		t.Fatalf("FetchAndPinOrgKey: unexpected error: %v", err)
	}
	got, readErr := os.ReadFile(keyPath)
	if readErr != nil {
		t.Fatalf("read pinned key file: %v", readErr)
	}
	if hex.EncodeToString(got) != wantHex {
		t.Errorf("pinned key = %x, want %s", got, wantHex)
	}
	if len(got) != ed25519.PublicKeySize {
		t.Errorf("pinned key length = %d, want %d", len(got), ed25519.PublicKeySize)
	}
}

func TestFetchAndPinOrgKeyRejectsNonHexResponse(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/org-key", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"org_public_key_hex":"not-valid-hex!!"}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	origFn := sseNewClientFn
	defer func() { sseNewClientFn = origFn }()
	sseNewClientFn = func(cfg PushClientConfig) (*http.Client, error) {
		return srv.Client(), nil
	}

	dir := t.TempDir()
	keyPath := filepath.Join(dir, "org-signing-public.key")
	cfg := PushClientConfig{AggregatorURL: srv.URL, OrgSigningPublicKeyPath: keyPath}

	if err := FetchAndPinOrgKey(context.Background(), cfg); err == nil {
		t.Error("FetchAndPinOrgKey: expected error for non-hex org_public_key_hex")
	}
	if _, statErr := os.Stat(keyPath); !os.IsNotExist(statErr) {
		t.Error("FetchAndPinOrgKey: must not write a file when the response is not valid hex")
	}
}

func TestFetchAndPinOrgKeyRejectsWrongLengthKey(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/org-key", func(w http.ResponseWriter, r *http.Request) {
		// Valid hex, but only 4 bytes — not a 32-byte Ed25519 public key.
		fmt.Fprint(w, `{"org_public_key_hex":"deadbeef"}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	origFn := sseNewClientFn
	defer func() { sseNewClientFn = origFn }()
	sseNewClientFn = func(cfg PushClientConfig) (*http.Client, error) {
		return srv.Client(), nil
	}

	dir := t.TempDir()
	keyPath := filepath.Join(dir, "org-signing-public.key")
	cfg := PushClientConfig{AggregatorURL: srv.URL, OrgSigningPublicKeyPath: keyPath}

	if err := FetchAndPinOrgKey(context.Background(), cfg); err == nil {
		t.Error("FetchAndPinOrgKey: expected error for wrong-length key")
	}
	if _, statErr := os.Stat(keyPath); !os.IsNotExist(statErr) {
		t.Error("FetchAndPinOrgKey: must not write a file when the key is the wrong length")
	}
}

func TestFetchAndPinOrgKeyFailedConnectionWritesNothing(t *testing.T) {
	origFn := sseNewClientFn
	defer func() { sseNewClientFn = origFn }()
	sseNewClientFn = func(cfg PushClientConfig) (*http.Client, error) {
		return nil, fmt.Errorf("simulated: mTLS handshake failed")
	}

	dir := t.TempDir()
	keyPath := filepath.Join(dir, "org-signing-public.key")
	cfg := PushClientConfig{AggregatorURL: "https://unreachable.invalid", OrgSigningPublicKeyPath: keyPath}

	if err := FetchAndPinOrgKey(context.Background(), cfg); err == nil {
		t.Error("FetchAndPinOrgKey: expected error when the transport cannot be built")
	}
	if _, statErr := os.Stat(keyPath); !os.IsNotExist(statErr) {
		t.Error("FetchAndPinOrgKey: must not write a file on an unverified/failed connection")
	}
}
