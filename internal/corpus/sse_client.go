package corpus

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/home-beekeeper/beekeeper/internal/platform"
)

// sseOrgKeyFetchTimeout bounds the single request/response FetchAndPinOrgKey
// call. Unlike the long-lived SSE stream itself, this is a one-shot fetch and
// must not hang indefinitely on a stalled or unreachable aggregator.
const sseOrgKeyFetchTimeout = 10 * time.Second

// buildSSEHTTPClient constructs the mTLS *http.Client used for the outbound
// long-lived SSE connection and the org-key fetch. It reuses buildPushTLSConfig
// — the SAME mTLS transport contract as the push client (InsecureSkipVerify
// stays false, RootCAs = pinned org CA) — so the fan-out stream and the push
// path share one trust model (T-34-13: never accept an org key, or any fan-out
// data, over an unverified channel).
//
// The returned client deliberately has NO Timeout: the SSE connection is
// long-lived by design and must not be killed by a client-side wall-clock
// deadline. Lifetime is controlled solely by the caller's ctx (Ctrl+C /
// daemon shutdown). FetchAndPinOrgKey compensates for this by wrapping its
// own request in a short-timeout child context instead.
func buildSSEHTTPClient(cfg PushClientConfig) (*http.Client, error) {
	tlsCfg, err := buildPushTLSConfig(cfg.EnrollmentCertPath, cfg.EnrollmentKeyPath, cfg.OrgCACertPath)
	if err != nil {
		return nil, fmt.Errorf("corpus: sse: build TLS config: %w", err)
	}
	return &http.Client{
		Transport: &http.Transport{TLSClientConfig: tlsCfg},
		// No Timeout — see doc comment above.
	}, nil
}

// sseNewClientFn is the seam SSESubscribe and FetchAndPinOrgKey call to build
// the mTLS HTTP client. Production code always resolves to buildSSEHTTPClient;
// tests may swap this var to point at a plain (non-mTLS) httptest server.
// Never overridden outside _test.go files.
var sseNewClientFn = buildSSEHTTPClient

// sleepOrDone sleeps for d, returning true if the sleep completed normally or
// false if ctx was cancelled first. It lets a reconnect-backoff loop honor
// ctx cancellation immediately instead of blocking through a full backoff
// sleep after Ctrl+C.
func sleepOrDone(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// growBackoff doubles d, capped at max.
func growBackoff(d, max time.Duration) time.Duration {
	d *= 2
	if d > max {
		return max
	}
	return d
}

// SSESubscribe dials {cfg.AggregatorURL}/api/v1/events over the mTLS
// connection built by sseNewClientFn and streams Server-Sent Events, invoking
// onEvent(data, id) with the RAW frame bytes for each received frame.
//
// PUSH-04: this is an OUTBOUND-only, NAT-transparent subscription — the
// machine dials the aggregator, never the reverse, so an enrolled machine
// behind NAT/VPN works with no inbound port.
//
// On any connection error, a non-200 response, or a clean stream close, the
// loop reconnects with exponential backoff (1s -> 30s cap, reset to 1s
// immediately after a successful connect), sending the Last-Event-ID header
// set to the last successfully parsed event id so the aggregator can resume
// the stream without re-delivering already-seen events (bounded by the
// aggregator's ring capacity; a gap beyond that surfaces as an
// `event: resync` frame — handled by the onEvent callback, not here).
//
// lastEventID is kept in-memory only for this phase (34-RESEARCH Open
// Question 3): it does NOT survive a process restart. This function is
// TRANSPORT ONLY (T-34-16): it never decodes, verifies, or actuates on a
// frame's contents — a zero-length frame is still delivered to onEvent, never
// silently dropped. Phase 35 relocated the decode boundary to
// corpus.ParseReceivedEnvelope (the fuzzed, bounds-checked parser), called by
// the receive-side actuator (cmd/beekeeper's ReceiveAndActuate) that onEvent
// is wired to — this closes the gap where the transport layer's unbounded
// json.Unmarshal, not the fuzzed parser, was the live decode boundary.
//
// SSESubscribe blocks and returns only when ctx is cancelled.
func SSESubscribe(ctx context.Context, cfg PushClientConfig, onEvent func(data []byte, eventID string)) {
	lastEventID := ""
	backoff := time.Second
	const maxBackoff = 30 * time.Second

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		client, err := sseNewClientFn(cfg)
		if err != nil {
			// Cannot build the mTLS transport (e.g. cert/key/CA unreadable on
			// disk) — back off and retry; never crash the daemon over a
			// transient filesystem/config issue.
			if !sleepOrDone(ctx, backoff) {
				return
			}
			backoff = growBackoff(backoff, maxBackoff)
			continue
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet,
			strings.TrimRight(cfg.AggregatorURL, "/")+"/api/v1/events", nil)
		if err != nil {
			if !sleepOrDone(ctx, backoff) {
				return
			}
			backoff = growBackoff(backoff, maxBackoff)
			continue
		}
		if lastEventID != "" {
			req.Header.Set("Last-Event-ID", lastEventID)
		}

		resp, err := client.Do(req)
		if err != nil {
			if !sleepOrDone(ctx, backoff) {
				return
			}
			backoff = growBackoff(backoff, maxBackoff)
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			if !sleepOrDone(ctx, backoff) {
				return
			}
			backoff = growBackoff(backoff, maxBackoff)
			continue
		}

		// Connected — reset backoff for the NEXT disconnect.
		backoff = time.Second

		scanSSEEvents(resp.Body, func(id string, data []byte) {
			// Transport-only (T-34-16): hand the raw frame bytes straight to
			// onEvent — decode/verify/actuate now live downstream in
			// corpus.ParseReceivedEnvelope + the receive-side actuator. A
			// zero-length frame (e.g. a bare `event: resync`) still surfaces
			// to onEvent, never silently dropped.
			onEvent(data, id)
			if id != "" {
				lastEventID = id
			}
		})
		resp.Body.Close()
		// Stream ended (server restart, network blip, or clean close) — the
		// outer loop reconnects with the last-seen event id.
	}
}

// scanSSEEvents reads Server-Sent Event frames from r and invokes
// onEvent(id, data) once per complete frame (a run of `id:`/`data:`/`event:`
// lines terminated by a blank line), mirroring the WHATWG HTML Living
// Standard event-stream syntax.
//
// Recognized per-line fields:
//   - "id: <value>"    -> becomes this frame's event id.
//   - "data: <value>"  -> appended to this frame's data; multiple data: lines
//     within one frame are joined with "\n" (the standard SSE join rule).
//   - "event: <value>" -> the event type (e.g. "resync"). scanSSEEvents makes
//     no behavioral decision on this value itself — the frame is still
//     delivered to onEvent like any other (data may be empty), so a future
//     caller can inspect it. Transport-only per T-34-16.
//   - any other field name -> ignored (forward-compatible, never an error).
//   - a line starting with ":" is an SSE comment/keep-alive and is ignored.
//
// A frame with no recognized field accumulated (e.g. only a stray blank line
// or a keep-alive comment) produces NO onEvent call — scanSSEEvents never
// invokes onEvent for an empty frame.
func scanSSEEvents(r io.Reader, onEvent func(id string, data []byte)) {
	scanner := bufio.NewScanner(r)
	// Bound the max single-line size defensively (V5 input validation):
	// an adversarial or buggy peer must not be able to make the scanner
	// buffer an unbounded line.
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	var id string
	var dataLines []string
	var sawField bool

	flush := func() {
		if !sawField {
			return
		}
		onEvent(id, []byte(strings.Join(dataLines, "\n")))
		id = ""
		dataLines = nil
		sawField = false
	}

	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			flush()
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue // SSE comment/keep-alive line — ignored
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "id":
			id = value
			sawField = true
		case "data":
			dataLines = append(dataLines, value)
			sawField = true
		case "event":
			// Event type observed (e.g. "resync") — no behavior here; see
			// doc comment above.
			sawField = true
		default:
			// Unknown field — ignored, never an error.
		}
	}
	flush() // final frame, in case the stream ends without a trailing blank line
}

// FetchAndPinOrgKey fetches the aggregator's org Ed25519 public key over the
// SAME mTLS-verified transport used by the push client and SSESubscribe
// (buildPushTLSConfig via sseNewClientFn), decodes the hex-encoded key, and
// writes the raw 32 bytes to cfg.OrgSigningPublicKeyPath, owner-only.
//
// T-34-13 (Spoofing): the org key is NEVER accepted over an unverified
// channel. If the mTLS handshake fails, the request fails, the response is
// not valid JSON/hex, or the decoded key is not exactly ed25519.PublicKeySize
// bytes, FetchAndPinOrgKey returns an error and writes NOTHING — a partial or
// wrong-length key must never be pinned to disk (fail-closed).
func FetchAndPinOrgKey(ctx context.Context, cfg PushClientConfig) error {
	client, err := sseNewClientFn(cfg)
	if err != nil {
		return fmt.Errorf("corpus: sse: org-key: build TLS client: %w", err)
	}

	// Short-timeout child context: unlike the long-lived SSE stream, this is
	// a single request/response call and must not hang indefinitely.
	fetchCtx, cancel := context.WithTimeout(ctx, sseOrgKeyFetchTimeout)
	defer cancel()

	url := strings.TrimRight(cfg.AggregatorURL, "/") + "/api/v1/org-key"
	req, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("corpus: sse: org-key: build request: %w", err)
	}

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("corpus: sse: org-key: GET %s: %w", url, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("corpus: sse: org-key: GET %s: unexpected HTTP status %d", url, resp.StatusCode)
	}

	var body struct {
		OrgPublicKeyHex string `json:"org_public_key_hex"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return fmt.Errorf("corpus: sse: org-key: decode response: %w", err)
	}

	keyBytes, err := hex.DecodeString(body.OrgPublicKeyHex)
	if err != nil {
		return fmt.Errorf("corpus: sse: org-key: decode hex: %w", err)
	}
	if len(keyBytes) != ed25519.PublicKeySize {
		return fmt.Errorf("corpus: sse: org-key: got %d bytes, want %d (Ed25519 public key size); refusing to pin",
			len(keyBytes), ed25519.PublicKeySize)
	}

	if err := os.MkdirAll(filepath.Dir(cfg.OrgSigningPublicKeyPath), 0o700); err != nil {
		return fmt.Errorf("corpus: sse: org-key: create parent directory: %w", err)
	}
	f, err := os.OpenFile(cfg.OrgSigningPublicKeyPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("corpus: sse: org-key: create %q: %w", cfg.OrgSigningPublicKeyPath, err)
	}
	if _, err := f.Write(keyBytes); err != nil {
		_ = f.Close()
		return fmt.Errorf("corpus: sse: org-key: write %q: %w", cfg.OrgSigningPublicKeyPath, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("corpus: sse: org-key: close %q: %w", cfg.OrgSigningPublicKeyPath, err)
	}
	if err := platform.SetOwnerOnly(cfg.OrgSigningPublicKeyPath); err != nil {
		return fmt.Errorf("corpus: sse: org-key: enforce owner-only: %w", err)
	}
	return nil
}
