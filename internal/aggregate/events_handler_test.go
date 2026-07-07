package aggregate

// Internal test package (package aggregate, not aggregate_test) so tests can
// reach unexported symbols (subscriberRegistry internals, parseLastEventID,
// fanoutRingCapacity) and reuse the cert/enrollment helpers already defined
// in server_test.go / push_handler_test.go. This file builds its OWN
// dedicated test server (startEventsAggServer) rather than mutating the
// shared startPushAggServer helper (34-03-PLAN.md Task 2 action).

import (
	"bufio"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/home-beekeeper/beekeeper/internal/corpus"
	"github.com/home-beekeeper/beekeeper/internal/policy"
)

// startEventsAggServer builds a *server wired with an org signing key and a
// subscriberRegistry, and registers the routes needed for SSE tests
// (ca.crt, enroll, whoami, events), starting a TLS listener on a random
// port. Returns the listener address, the server pointer, and the org
// private key (for signature-verification assertions).
func startEventsAggServer(t *testing.T, tc *testCerts) (addr string, agg *server, orgPriv ed25519.PrivateKey) {
	t.Helper()

	tlsCfg, err := loadTLSConfig(tc.cfg)
	if err != nil {
		t.Fatalf("loadTLSConfig: %v", err)
	}

	caPriv, caCertDER, err := LoadCA(tc.cfg.CAKeyPath, tc.cfg.CACertPath)
	if err != nil {
		t.Fatalf("LoadCA: %v", err)
	}
	caCertPEM, err := os.ReadFile(tc.cfg.CACertPath)
	if err != nil {
		t.Fatalf("read CA cert PEM: %v", err)
	}
	store, err := LoadStore(tc.cfg.EnrolledMachinesPath)
	if err != nil {
		t.Fatalf("LoadStore: %v", err)
	}

	orgKeyPath := filepath.Join(tc.dir, "org-signing-events.key")
	orgPriv, err = corpus.LoadOrCreateSigningKey(orgKeyPath)
	if err != nil {
		t.Fatalf("corpus.LoadOrCreateSigningKey: %v", err)
	}

	subs := newSubscriberRegistry(orgPriv, orgSignerIssuer, store.IsRevoked)

	agg = &server{
		cfg:           tc.cfg,
		caCertPEM:     caCertPEM,
		caCertDER:     caCertDER,
		caPriv:        caPriv,
		store:         store,
		orgSigningKey: orgPriv,
		subscribers:   subs,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/ca.crt", agg.handleGetCACert)
	mux.HandleFunc("POST /api/v1/enroll", agg.handleEnroll)
	mux.HandleFunc("GET /api/v1/whoami", requireClientCert(agg.handleWhoami))
	mux.HandleFunc("GET /api/v1/events", requireClientCert(agg.handleEvents))

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	addr = l.Addr().String()

	tlsL := tls.NewListener(l, tlsCfg)
	t.Cleanup(func() { _ = tlsL.Close() })

	go func() { _ = http.Serve(tlsL, mux) }()

	return addr, agg, orgPriv
}

// sseFrame is one parsed SSE frame (id/event/data) read from a streaming
// response body during tests.
type sseFrame struct {
	id    string
	event string
	data  string
}

// openSSE issues GET /api/v1/events (optionally with a Last-Event-ID header)
// over client and returns the raw *http.Response (caller must Close Body)
// plus a *bufio.Reader positioned at the start of the SSE stream.
func openSSE(t *testing.T, client *http.Client, addr, lastEventID string) (*http.Response, *bufio.Reader) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, "https://"+addr+"/api/v1/events", nil)
	if err != nil {
		t.Fatalf("build GET /api/v1/events request: %v", err)
	}
	if lastEventID != "" {
		req.Header.Set("Last-Event-ID", lastEventID)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET /api/v1/events: %v", err)
	}
	return resp, bufio.NewReader(resp.Body)
}

// readSSEFrame reads one SSE frame (lines up to and including the blank-line
// terminator) from br. Returns ok=false on EOF/read error before any
// complete frame was read.
func readSSEFrame(br *bufio.Reader) (sseFrame, bool) {
	var f sseFrame
	var dataLines []string
	sawAnyLine := false
	for {
		line, err := br.ReadString('\n')
		if line == "" && err != nil {
			return f, false
		}
		trimmed := strings.TrimRight(line, "\r\n")
		if trimmed == "" {
			if sawAnyLine {
				f.data = strings.Join(dataLines, "\n")
				return f, true
			}
			if err != nil {
				return f, false
			}
			continue
		}
		sawAnyLine = true
		switch {
		case strings.HasPrefix(trimmed, "id: "):
			f.id = strings.TrimPrefix(trimmed, "id: ")
		case strings.HasPrefix(trimmed, "event: "):
			f.event = strings.TrimPrefix(trimmed, "event: ")
		case strings.HasPrefix(trimmed, "data: "):
			dataLines = append(dataLines, strings.TrimPrefix(trimmed, "data: "))
		}
		if err != nil {
			f.data = strings.Join(dataLines, "\n")
			return f, true
		}
	}
}

// ---------------------------------------------------------------------------
// parseLastEventID
// ---------------------------------------------------------------------------

// TestParseLastEventID proves fail-closed behavior: an oversized or
// non-numeric header both yield first-connect behavior (ok=false), while a
// valid numeric header parses.
func TestParseLastEventID(t *testing.T) {
	cases := []struct {
		name   string
		header string
		wantID uint64
		wantOK bool
	}{
		{"valid numeric", "42", 42, true},
		{"empty (no header)", "", 0, false},
		{"non-numeric", "not-a-number", 0, false},
		{"oversized", strings.Repeat("9", maxLastEventIDLen+1), 0, false},
		{"zero is valid", "0", 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id, ok := parseLastEventID(tc.header)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if ok && id != tc.wantID {
				t.Errorf("id = %d, want %d", id, tc.wantID)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Access control
// ---------------------------------------------------------------------------

// TestSSEEventsRejectsRevoked proves a revoked machine's connect to
// GET /api/v1/events returns 403 (mirrors handlePush/handleWhoami).
func TestSSEEventsRejectsRevoked(t *testing.T) {
	tc := newTestCerts(t)
	addr, agg, _ := startEventsAggServer(t, tc)

	machineID := "sse-revoked-machine"
	_, cert := enrollTestMachine(t, addr, tc, machineID)
	if err := agg.store.Revoke(machineID, time.Now().UTC()); err != nil {
		t.Fatalf("store.Revoke: %v", err)
	}

	client := buildMTLSClient(t, tc.caCertPEM, &cert)
	resp, err := client.Get("https://" + addr + "/api/v1/events")
	if err != nil {
		t.Fatalf("GET /api/v1/events (revoked): %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("status = %d, want 403", resp.StatusCode)
	}
}

// TestSSEEventsRequiresClientCert proves a request with no client cert
// returns 401 (requireClientCert middleware, unchanged behavior).
func TestSSEEventsRequiresClientCert(t *testing.T) {
	tc := newTestCerts(t)
	addr, _, _ := startEventsAggServer(t, tc)

	client := buildMTLSClient(t, tc.caCertPEM, nil)
	resp, err := client.Get("https://" + addr + "/api/v1/events")
	if err != nil {
		t.Fatalf("GET /api/v1/events (no cert): %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", resp.StatusCode)
	}
}

// ---------------------------------------------------------------------------
// Live delivery + gap-free reconnect replay
// ---------------------------------------------------------------------------

// TestSSEFanoutReconnectGapFree proves AGG-05 SC-1: a connected subscriber
// receives live broadcast events, and a reconnect carrying an earlier
// Last-Event-ID replays every intervening event with no gaps, each
// independently signed and verifiable against the org public key.
//
// Each broadcast is followed immediately by its corresponding read (rather
// than firing all 3 broadcasts back-to-back) so that at most one delivery
// goroutine targets this subscriber's channel at a time — Broadcast's
// per-subscriber dispatch is intentionally concurrent/fire-and-forget
// (34-RESEARCH.md Pattern 2/3), so multiple in-flight broadcasts to the SAME
// live subscriber race on delivery order by design; serializing here isolates
// the property this test actually asserts (gap-free Last-Event-ID replay),
// which IS deterministic since ReplayFrom reads the ring in append order
// with no concurrent dispatch involved.
func TestSSEFanoutReconnectGapFree(t *testing.T) {
	tc := newTestCerts(t)
	addr, agg, orgPriv := startEventsAggServer(t, tc)
	orgPub := orgPriv.Public().(ed25519.PublicKey)

	machineID := "sse-reconnect-machine"
	_, cert := enrollTestMachine(t, addr, tc, machineID)
	client := buildMTLSClient(t, tc.caCertPEM, &cert)

	resp, br := openSSE(t, client, addr, "")
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		t.Fatalf("initial connect: status = %d, want 200", resp.StatusCode)
	}

	outcome := policy.CorroborationOutcome{SourceCount: 1, ConfidenceTier: "watch"}
	var ids []string
	for i := 0; i < 3; i++ {
		agg.subscribers.Broadcast(testFanoutEnvelope(), outcome)

		frame, ok := readSSEFrame(br)
		if !ok {
			t.Fatalf("live frame %d: failed to read", i)
		}
		var env corpus.PushEnvelope
		if err := json.Unmarshal([]byte(frame.data), &env); err != nil {
			t.Fatalf("live frame %d: unmarshal: %v", i, err)
		}
		if !corpus.VerifyEnvelopeSignature(env, orgPub) {
			t.Errorf("live frame %d: signature does not verify against org public key", i)
		}
		ids = append(ids, frame.id)
	}
	resp.Body.Close()

	// Reconnect with Last-Event-ID set to the FIRST event's id: the
	// remaining 2 events must replay gap-free, each independently
	// re-signed, before the connection continues live.
	resp2, br2 := openSSE(t, client, addr, ids[0])
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("reconnect: status = %d, want 200", resp2.StatusCode)
	}

	for i := 0; i < 2; i++ {
		frame, ok := readSSEFrame(br2)
		if !ok {
			t.Fatalf("replay frame %d: failed to read", i)
		}
		if frame.event == "resync" {
			t.Fatalf("replay frame %d: got resync, want a replayed event", i)
		}
		wantID := ids[i+1]
		if frame.id != wantID {
			t.Errorf("replay frame %d: id = %q, want %q (gap-free)", i, frame.id, wantID)
		}
		var env corpus.PushEnvelope
		if err := json.Unmarshal([]byte(frame.data), &env); err != nil {
			t.Fatalf("replay frame %d: unmarshal: %v", i, err)
		}
		if !corpus.VerifyEnvelopeSignature(env, orgPub) {
			t.Errorf("replay frame %d: signature does not verify against org public key", i)
		}
	}
}

// TestSSEFanoutStaleLastEventIDTriggersResync proves AGG-05: a reconnect
// carrying a Last-Event-ID older than the ring's oldest retained seq emits
// one "event: resync" frame instead of silently dropping the gap.
func TestSSEFanoutStaleLastEventIDTriggersResync(t *testing.T) {
	tc := newTestCerts(t)
	addr, agg, _ := startEventsAggServer(t, tc)

	machineID := "sse-stale-machine"
	_, cert := enrollTestMachine(t, addr, tc, machineID)
	client := buildMTLSClient(t, tc.caCertPEM, &cert)

	// Directly fill the ring past capacity (mirrors subscribers_test.go's
	// ring-eviction test pattern) so seq 1 ages out without needing hundreds
	// of real broadcast deliveries.
	total := fanoutRingCapacity + 10
	for i := 0; i < total; i++ {
		agg.subscribers.mu.Lock()
		agg.subscribers.appendRing(testFanoutEnvelope())
		agg.subscribers.mu.Unlock()
	}

	resp, br := openSSE(t, client, addr, "1") // seq 1 has aged out of the ring
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	frame, ok := readSSEFrame(br)
	if !ok {
		t.Fatal("failed to read resync frame")
	}
	if frame.event != "resync" {
		t.Errorf("event = %q, want resync", frame.event)
	}
}
