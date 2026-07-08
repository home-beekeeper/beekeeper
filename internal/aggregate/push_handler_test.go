package aggregate

// Internal test package (package aggregate, not aggregate_test) so tests can
// reach unexported symbols: the server struct's fleet/rateLimiter/seenNonces
// fields, FleetStore's byKey map (read-only, for zero-state-mutation
// assertions), and the org-CA test helpers already defined in server_test.go
// (testCerts, newTestCerts, generateTestCSR, ed25519PrivToPKCS8PEM,
// buildMTLSClient, buildOrgCAPool, postEnroll, enrollRequest, enrollResponse).

import (
	"bytes"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/home-beekeeper/beekeeper/internal/corpus"
)

// ---------------------------------------------------------------------------
// Test harness: server startup, machine enrollment, envelope signing.
// ---------------------------------------------------------------------------

// startPushAggServer builds a *server with the fleet store, rate limiter,
// seen-nonce set, org signing key, and subscriber registry all wired in
// (mirroring server.go's Start), registers all six routes including
// POST /api/v1/push, GET /api/v1/events, and GET /api/v1/state, and starts a
// TLS listener on a random port. This is distinct from server_test.go's
// startAggServer (which predates plan 33-05 and does not wire push state) so
// this file makes no change to that helper's existing callers.
func startPushAggServer(t *testing.T, tc *testCerts) (addr string, agg *server) {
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

	orgKeyPath := filepath.Join(tc.dir, "org-signing-push.key")
	orgPriv, err := corpus.LoadOrCreateSigningKey(orgKeyPath)
	if err != nil {
		t.Fatalf("corpus.LoadOrCreateSigningKey: %v", err)
	}

	agg = &server{
		cfg:           tc.cfg,
		caCertPEM:     caCertPEM,
		caCertDER:     caCertDER,
		caPriv:        caPriv,
		store:         store,
		fleet:         NewFleetStore(),
		rateLimiter:   newMachineRateLimiter(defaultPushRate, defaultPushBurst),
		seenNonces:    newSeenNonceSet(),
		orgSigningKey: orgPriv,
	}
	agg.subscribers = newSubscriberRegistry(orgPriv, orgSignerIssuer, store.IsRevoked)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/ca.crt", agg.handleGetCACert)
	mux.HandleFunc("POST /api/v1/enroll", agg.handleEnroll)
	mux.HandleFunc("GET /api/v1/whoami", requireClientCert(agg.handleWhoami))
	mux.HandleFunc("POST /api/v1/push", requireClientCert(agg.handlePush))
	mux.HandleFunc("GET /api/v1/events", requireClientCert(agg.handleEvents))
	mux.HandleFunc("GET /api/v1/state", requireClientCert(agg.handleState))

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	addr = l.Addr().String()

	tlsL := tls.NewListener(l, tlsCfg)
	t.Cleanup(func() { _ = tlsL.Close() })

	go func() { _ = http.Serve(tlsL, mux) }()

	return addr, agg
}

// enrollTestMachine drives the real POST /api/v1/enroll flow for machineID
// and returns its enrollment private key plus a tls.Certificate built from
// the issued leaf cert — the same keypair is used both as the mTLS client
// credential and as the push-envelope signing key, matching the real
// three-key model (the enrollment key signs the push, per 33-CONTEXT).
func enrollTestMachine(t *testing.T, addr string, tc *testCerts, machineID string) (ed25519.PrivateKey, tls.Certificate) {
	t.Helper()

	priv, csrPEM := generateTestCSR(t, machineID)
	noCertClient := buildMTLSClient(t, tc.caCertPEM, nil)
	resp := postEnroll(t, noCertClient, addr, tc.cfg.EnrollmentToken, enrollRequest{
		CSRPEM:    string(csrPEM),
		MachineID: machineID,
	})
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("enroll %q failed: status %d, body %q", machineID, resp.StatusCode, body)
	}

	var result enrollResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decode enroll response for %q: %v", machineID, err)
	}

	leafBlock, _ := pem.Decode([]byte(result.CertPEM))
	if leafBlock == nil {
		t.Fatalf("enroll %q: cert_pem is not valid PEM", machineID)
	}
	cert, err := tls.X509KeyPair(pem.EncodeToMemory(leafBlock), ed25519PrivToPKCS8PEM(t, priv))
	if err != nil {
		t.Fatalf("X509KeyPair for enrolled machine %q: %v", machineID, err)
	}
	return priv, cert
}

// issueUnenrolledClientCert signs a client cert directly from the org CA
// (bypassing POST /api/v1/enroll, so the machine never lands in the
// enrolled-machines store). The cert is cryptographically valid and chains
// to the org CA — the mTLS handshake succeeds — but the aggregator's
// application-layer enrollment check (store.Get) must still reject it.
func issueUnenrolledClientCert(t *testing.T, tc *testCerts, machineID string) (ed25519.PrivateKey, tls.Certificate) {
	t.Helper()

	priv, csrPEM := generateTestCSR(t, machineID)
	block, _ := pem.Decode(csrPEM)
	leafDER, err := SignCSR(block.Bytes, tc.caCertDER, tc.caPriv, machineValidityDays)
	if err != nil {
		t.Fatalf("SignCSR (unenrolled %q): %v", machineID, err)
	}
	leafPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER})
	cert, err := tls.X509KeyPair(leafPEM, ed25519PrivToPKCS8PEM(t, priv))
	if err != nil {
		t.Fatalf("X509KeyPair (unenrolled %q): %v", machineID, err)
	}
	return priv, cert
}

// buildSignedPushEnvelope constructs a PushEnvelope for (pkgID, version,
// behaviorHash) and signs it with priv via the REAL corpus.SignEnvelope
// production path — writing priv to a temp key file first so
// LoadOrCreateSigningKey loads that exact keypair (the same one backing the
// machine's mTLS client cert) rather than generating an unrelated key.
// Each call mints a fresh nonce + issued_at (SignEnvelope's own behavior),
// so repeated calls never collide on nonce.
//
// Scope is set explicitly to corpus.ScopeOrgOnly (rather than left at the Go
// zero value) because CorpusScope.MarshalJSON normalizes the zero value to
// "org_only" on the wire (SCOPE-01): signing with the zero value and then
// verifying after a JSON round trip would reconstruct a DIFFERENT canonical
// signing input ("org_only" vs "") and spuriously fail signature
// verification. Setting it explicitly keeps the signed and wire-transmitted
// values identical.
func buildSignedPushEnvelope(t *testing.T, priv ed25519.PrivateKey, issuer, pkgID, version, behaviorHash string) corpus.PushEnvelope {
	t.Helper()

	env := corpus.PushEnvelope{
		Signature: corpus.EnvelopeSignature{
			PackageOrExtensionID:  pkgID,
			Version:               version,
			BehaviorSignatureHash: behaviorHash,
		},
		TrueLabel:      "malicious",
		ConfidenceTier: "watch",
		SourceCount:    1,
		Scope:          corpus.ScopeOrgOnly,
		ActionHint:     corpus.ActionHintWatchAndBlock,
	}

	keyPath := filepath.Join(t.TempDir(), "enrollment.key")
	if err := os.WriteFile(keyPath, priv, 0o600); err != nil {
		t.Fatalf("write test enrollment key: %v", err)
	}
	block, err := corpus.SignEnvelope(env, keyPath)
	if err != nil {
		t.Fatalf("corpus.SignEnvelope: %v", err)
	}
	// Issuer is not part of the signed bytes (verified in
	// internal/corpus/signer.go); the real push client sets it from the
	// enrollment cert CommonName after signing (push_client.go), so we mirror
	// that here.
	block.Issuer = issuer
	env.Signing = &block
	return env
}

// signPushEnvelopeAt mirrors internal/corpus's canonicalSigningInput +
// SignEnvelope byte-for-byte (identical struct shape and json.Marshal call),
// but lets the caller inject an arbitrary issuedAt/nonce. This is needed ONLY
// for TestHandlePushRejectsStaleEnvelope: corpus.SignEnvelope always stamps
// time.Now(), and IssuedAt IS part of the signed bytes (Phase 32 PUSH-01), so
// a post-hoc edit of env.Signing.IssuedAt after normal signing would break
// the signature instead of producing a validly-signed-but-stale envelope.
func signPushEnvelopeAt(t *testing.T, env corpus.PushEnvelope, priv ed25519.PrivateKey, issuer, nonce, issuedAt string) corpus.PushEnvelope {
	t.Helper()

	input := struct {
		Signature      corpus.EnvelopeSignature `json:"signature"`
		TrueLabel      string                   `json:"true_label"`
		ConfidenceTier string                   `json:"confidence_tier"`
		SourceCount    int                      `json:"source_count"`
		Scope          string                   `json:"scope"`
		ActionHint     string                   `json:"action_hint"`
		Nonce          string                   `json:"nonce"`
		IssuedAt       string                   `json:"issued_at"`
	}{
		Signature:      env.Signature,
		TrueLabel:      env.TrueLabel,
		ConfidenceTier: env.ConfidenceTier,
		SourceCount:    env.SourceCount,
		Scope:          string(env.Scope),
		ActionHint:     string(env.ActionHint),
		Nonce:          nonce,
		IssuedAt:       issuedAt,
	}
	msg, err := json.Marshal(input)
	if err != nil {
		t.Fatalf("marshal canonical signing input: %v", err)
	}
	sig := ed25519.Sign(priv, msg)
	env.Signing = &corpus.SigningBlock{
		Issuer:    issuer,
		Signature: hex.EncodeToString(sig),
		IssuedAt:  issuedAt,
		Nonce:     nonce,
	}
	return env
}

// postPush POSTs a JSON-marshalled PushEnvelope to /api/v1/push.
func postPush(t *testing.T, client *http.Client, addr string, env corpus.PushEnvelope) *http.Response {
	t.Helper()
	body, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("marshal push envelope: %v", err)
	}
	resp, err := client.Post("https://"+addr+"/api/v1/push", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("POST /api/v1/push: %v", err)
	}
	return resp
}

// postPushRaw POSTs a raw JSON string body to /api/v1/push — used when a
// test needs a field value (like a non-allowlisted action_hint) that cannot
// be expressed through the typed corpus.PushEnvelope struct.
func postPushRaw(t *testing.T, client *http.Client, addr, body string) *http.Response {
	t.Helper()
	resp, err := client.Post("https://"+addr+"/api/v1/push", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("POST /api/v1/push (raw): %v", err)
	}
	return resp
}

// pushResponseBody decodes a successful POST /api/v1/push 200 response.
type pushResponseBody struct {
	SourceCount    int    `json:"source_count"`
	ConfidenceTier string `json:"confidence_tier"`
}

// fleetSourceCount reads the number of distinct machines currently recorded
// for the given indicator directly from FleetStore's internal state (same
// package access to the unexported mu/byKey fields), WITHOUT mutating it —
// unlike calling Record, which always writes an entry for the calling
// machine. Used only to assert "zero state mutation" on rejected pushes.
func fleetSourceCount(fs *FleetStore, pkgOrExtID, version, behaviorHash string) int {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return len(fs.byKey[indicatorKey(pkgOrExtID, version, behaviorHash)])
}

// ---------------------------------------------------------------------------
// SC-1 / AGG-03: incomplete signing block
// ---------------------------------------------------------------------------

// TestHandlePushRejectsIncompleteSigningBlock proves the security correction
// from 33-RESEARCH: SigningBlock.Issuer is not part of the signed bytes, so
// signingBlockComplete must reject an empty-Issuer envelope with 400 BEFORE
// VerifyEnvelopeSignature ever runs — and the fleet store must stay untouched.
func TestHandlePushRejectsIncompleteSigningBlock(t *testing.T) {
	tc := newTestCerts(t)
	addr, agg := startPushAggServer(t, tc)

	machineID := "machine-incomplete-signing"
	priv, cert := enrollTestMachine(t, addr, tc, machineID)
	client := buildMTLSClient(t, tc.caCertPEM, &cert)

	env := buildSignedPushEnvelope(t, priv, machineID, "npm:incomplete-sig", "1.0.0", "behA")
	env.Signing.Issuer = "" // otherwise-valid signing block, empty Issuer.

	resp := postPush(t, client, addr, env)
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadRequest {
		body, _ := io.ReadAll(resp.Body)
		t.Errorf("status = %d, want 400; body: %q", resp.StatusCode, body)
	}
	if got := fleetSourceCount(agg.fleet, "npm:incomplete-sig", "1.0.0", "behA"); got != 0 {
		t.Errorf("fleet source_count = %d, want 0 (zero state mutation)", got)
	}
}

// ---------------------------------------------------------------------------
// SC-3 / AGG-07 / SDEF-02: wrong action_hint
// ---------------------------------------------------------------------------

// TestHandlePushRejectsWrongActionHint sends a raw JSON body (bypassing the
// typed corpus.ActionHint compile-time guard) whose action_hint is
// "auto_purge" and asserts the runtime string-equality gate rejects it with
// 400 and zero fleet mutation.
func TestHandlePushRejectsWrongActionHint(t *testing.T) {
	tc := newTestCerts(t)
	addr, agg := startPushAggServer(t, tc)

	machineID := "machine-wrong-hint"
	_, cert := enrollTestMachine(t, addr, tc, machineID)
	client := buildMTLSClient(t, tc.caCertPEM, &cert)

	body := `{
		"signature": {
			"package_or_extension_id": "npm:wrong-hint-pkg",
			"version": "1.0.0",
			"behavior_signature_hash": "behXYZ"
		},
		"action_hint": "auto_purge",
		"signing": {
			"issuer": "` + machineID + `",
			"signature": "deadbeef",
			"issued_at": "2026-07-06T12:00:00Z",
			"nonce": "abc123"
		}
	}`

	resp := postPushRaw(t, client, addr, body)
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadRequest {
		respBody, _ := io.ReadAll(resp.Body)
		t.Errorf("status = %d, want 400; body: %q", resp.StatusCode, respBody)
	}
	if got := fleetSourceCount(agg.fleet, "npm:wrong-hint-pkg", "1.0.0", "behXYZ"); got != 0 {
		t.Errorf("fleet source_count = %d, want 0 (zero state mutation)", got)
	}
}

// ---------------------------------------------------------------------------
// O-1: empty behavior hash guard
// ---------------------------------------------------------------------------

// TestHandlePushRejectsEmptyBehaviorHash proves an otherwise-complete and
// validly-signed envelope with an empty BehaviorSignatureHash is rejected
// 400 with zero fleet mutation.
func TestHandlePushRejectsEmptyBehaviorHash(t *testing.T) {
	tc := newTestCerts(t)
	addr, agg := startPushAggServer(t, tc)

	machineID := "machine-empty-hash"
	priv, cert := enrollTestMachine(t, addr, tc, machineID)
	client := buildMTLSClient(t, tc.caCertPEM, &cert)

	env := buildSignedPushEnvelope(t, priv, machineID, "npm:empty-hash-pkg", "1.0.0", "")

	resp := postPush(t, client, addr, env)
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadRequest {
		body, _ := io.ReadAll(resp.Body)
		t.Errorf("status = %d, want 400; body: %q", resp.StatusCode, body)
	}
	if got := fleetSourceCount(agg.fleet, "npm:empty-hash-pkg", "1.0.0", ""); got != 0 {
		t.Errorf("fleet source_count = %d, want 0 (zero state mutation)", got)
	}
}

// ---------------------------------------------------------------------------
// Non-enrolled / revoked machine
// ---------------------------------------------------------------------------

// TestHandlePushRejectsNonEnrolledOrRevoked covers both the non-enrolled
// machine case (valid org-CA cert, but the CN was never enrolled) and the
// revoked machine case (was enrolled, later revoked). Both must return 403
// with zero fleet mutation.
func TestHandlePushRejectsNonEnrolledOrRevoked(t *testing.T) {
	tc := newTestCerts(t)
	addr, agg := startPushAggServer(t, tc)

	t.Run("non-enrolled machine", func(t *testing.T) {
		machineID := "machine-not-enrolled"
		priv, cert := issueUnenrolledClientCert(t, tc, machineID)
		client := buildMTLSClient(t, tc.caCertPEM, &cert)
		env := buildSignedPushEnvelope(t, priv, machineID, "npm:not-enrolled-pkg", "1.0.0", "behNE")

		resp := postPush(t, client, addr, env)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			body, _ := io.ReadAll(resp.Body)
			t.Errorf("non-enrolled: status = %d, want 403; body: %q", resp.StatusCode, body)
		}
		if got := fleetSourceCount(agg.fleet, "npm:not-enrolled-pkg", "1.0.0", "behNE"); got != 0 {
			t.Errorf("non-enrolled: fleet source_count = %d, want 0", got)
		}
	})

	t.Run("revoked machine", func(t *testing.T) {
		machineID := "machine-to-be-revoked-push"
		priv, cert := enrollTestMachine(t, addr, tc, machineID)
		if err := agg.store.Revoke(machineID, time.Now().UTC()); err != nil {
			t.Fatalf("store.Revoke: %v", err)
		}
		client := buildMTLSClient(t, tc.caCertPEM, &cert)
		env := buildSignedPushEnvelope(t, priv, machineID, "npm:revoked-pkg", "1.0.0", "behRV")

		resp := postPush(t, client, addr, env)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			body, _ := io.ReadAll(resp.Body)
			t.Errorf("revoked: status = %d, want 403; body: %q", resp.StatusCode, body)
		}
		if got := fleetSourceCount(agg.fleet, "npm:revoked-pkg", "1.0.0", "behRV"); got != 0 {
			t.Errorf("revoked: fleet source_count = %d, want 0", got)
		}
	})
}

// ---------------------------------------------------------------------------
// O-3: signature verification with the cert-derived key
// ---------------------------------------------------------------------------

// TestHandlePushRejectsBadSignatureAndAcceptsValid proves both halves of O-3:
// a tampered payload (signature no longer matches) is rejected 401, and a
// correctly enrollment-key-signed envelope verified via the TLS
// cert-derived public key is accepted 200.
func TestHandlePushRejectsBadSignatureAndAcceptsValid(t *testing.T) {
	tc := newTestCerts(t)
	addr, agg := startPushAggServer(t, tc)

	machineID := "machine-sig-check"
	priv, cert := enrollTestMachine(t, addr, tc, machineID)
	client := buildMTLSClient(t, tc.caCertPEM, &cert)

	t.Run("tampered payload rejected", func(t *testing.T) {
		env := buildSignedPushEnvelope(t, priv, machineID, "npm:tamper-pkg", "1.0.0", "behTamper")
		// PackageOrExtensionID is part of the signed bytes (via the
		// Signature field), so mutating it after signing invalidates the
		// signature without touching the SigningBlock itself.
		env.Signature.PackageOrExtensionID = "npm:tampered-substituted-pkg"

		resp := postPush(t, client, addr, env)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			body, _ := io.ReadAll(resp.Body)
			t.Errorf("tampered: status = %d, want 401; body: %q", resp.StatusCode, body)
		}
		if got := fleetSourceCount(agg.fleet, "npm:tampered-substituted-pkg", "1.0.0", "behTamper"); got != 0 {
			t.Errorf("tampered: fleet source_count = %d, want 0", got)
		}
	})

	t.Run("valid cert-key-verified push accepted", func(t *testing.T) {
		env := buildSignedPushEnvelope(t, priv, machineID, "npm:valid-pkg", "1.0.0", "behValid")

		resp := postPush(t, client, addr, env)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("valid push: status = %d, want 200; body: %q", resp.StatusCode, body)
		}
		var result pushResponseBody
		if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
			t.Fatalf("decode push response: %v", err)
		}
		if result.SourceCount != 1 {
			t.Errorf("SourceCount = %d, want 1", result.SourceCount)
		}
		if result.ConfidenceTier != "watch" {
			t.Errorf("ConfidenceTier = %q, want watch", result.ConfidenceTier)
		}
	})
}

// ---------------------------------------------------------------------------
// AGG-04 / SC-4: two-machine corroboration over mTLS
// ---------------------------------------------------------------------------

// TestHandlePushCorroborationTwoMachines proves two DISTINCT enrolled
// machines pushing the same indicator (package@version:behavior-hash) over
// real mTLS escalate source_count to 2 and confidence_tier to "enforce".
func TestHandlePushCorroborationTwoMachines(t *testing.T) {
	tc := newTestCerts(t)
	addr, _ := startPushAggServer(t, tc)

	privA, certA := enrollTestMachine(t, addr, tc, "machine-corr-a")
	privB, certB := enrollTestMachine(t, addr, tc, "machine-corr-b")
	clientA := buildMTLSClient(t, tc.caCertPEM, &certA)
	clientB := buildMTLSClient(t, tc.caCertPEM, &certB)

	pkgID, version, hash := "npm:corroborated-pkg", "2.0.0", "behCORR"

	envA := buildSignedPushEnvelope(t, privA, "machine-corr-a", pkgID, version, hash)
	respA := postPush(t, clientA, addr, envA)
	if respA.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(respA.Body)
		respA.Body.Close()
		t.Fatalf("machine A push: status = %d, want 200; body: %q", respA.StatusCode, body)
	}
	var resultA pushResponseBody
	if err := json.NewDecoder(respA.Body).Decode(&resultA); err != nil {
		respA.Body.Close()
		t.Fatalf("decode machine A response: %v", err)
	}
	respA.Body.Close()
	if resultA.SourceCount != 1 || resultA.ConfidenceTier != "watch" {
		t.Errorf("machine A: got source_count=%d confidence_tier=%q, want 1/watch",
			resultA.SourceCount, resultA.ConfidenceTier)
	}

	envB := buildSignedPushEnvelope(t, privB, "machine-corr-b", pkgID, version, hash)
	respB := postPush(t, clientB, addr, envB)
	defer respB.Body.Close()
	if respB.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(respB.Body)
		t.Fatalf("machine B push: status = %d, want 200; body: %q", respB.StatusCode, body)
	}
	var resultB pushResponseBody
	if err := json.NewDecoder(respB.Body).Decode(&resultB); err != nil {
		t.Fatalf("decode machine B response: %v", err)
	}
	if resultB.SourceCount != 2 {
		t.Errorf("machine B: SourceCount = %d, want 2 (SC-4)", resultB.SourceCount)
	}
	if resultB.ConfidenceTier != "enforce" {
		t.Errorf("machine B: ConfidenceTier = %q, want enforce (SC-4)", resultB.ConfidenceTier)
	}
}

// ---------------------------------------------------------------------------
// O-2 / SC-5: per-machine rate limit
// ---------------------------------------------------------------------------

// rateLimitFloodExtra is the number of requests sent PAST defaultPushBurst
// by TestHandlePushRateLimit429 (D-06 de-flake). The deterministic
// burst-boundary assertion itself lives in
// TestMachineRateLimiterAllowAtDeterministic (ratelimit_test.go), which
// drives AllowAt with explicit time.Time values and has zero wall-clock
// dependence; this HTTP-level test stays a looser, but now robust, "429
// eventually under a burst" integration check per 36-RESEARCH.md's De-flake
// Research. At 1 rps refill, avoiding a single 429 across the whole loop
// would require ~rateLimitFloodExtra seconds of real wall-clock elapsed
// time between requests sent in a tight loop over a live localhost mTLS
// connection — not plausible even under heavy CI/full-suite CPU contention.
const rateLimitFloodExtra = 40

// TestHandlePushRateLimit429 drives well more than defaultPushBurst rapid
// requests from one machine, sent as fast as possible in a tight loop, and
// asserts at least one 429, while a second, distinct machine remains
// unaffected (rate limiting is isolated per machine, never global).
func TestHandlePushRateLimit429(t *testing.T) {
	tc := newTestCerts(t)
	addr, _ := startPushAggServer(t, tc)

	privA, certA := enrollTestMachine(t, addr, tc, "machine-rate-a")
	privB, certB := enrollTestMachine(t, addr, tc, "machine-rate-b")
	clientA := buildMTLSClient(t, tc.caCertPEM, &certA)
	clientB := buildMTLSClient(t, tc.caCertPEM, &certB)

	// Each call to buildSignedPushEnvelope mints a fresh nonce (via
	// corpus.SignEnvelope), so replay (409) never masks the rate-limit (429)
	// boundary we're driving toward here.
	sawTooManyRequests := false
	for i := 0; i < defaultPushBurst+rateLimitFloodExtra; i++ {
		env := buildSignedPushEnvelope(t, privA, "machine-rate-a", "npm:rate-pkg", "1.0.0", "behRATE")
		resp := postPush(t, clientA, addr, env)
		status := resp.StatusCode
		resp.Body.Close()
		if status == http.StatusTooManyRequests {
			sawTooManyRequests = true
		} else if status != http.StatusOK {
			t.Fatalf("request %d: unexpected status %d (want 200 or 429)", i, status)
		}
	}
	if !sawTooManyRequests {
		t.Errorf("expected at least one 429 after %d rapid requests (burst=%d)", defaultPushBurst+rateLimitFloodExtra, defaultPushBurst)
	}

	// A second, distinct machine must be unaffected (SC-5: isolated per machine).
	envB := buildSignedPushEnvelope(t, privB, "machine-rate-b", "npm:rate-pkg", "1.0.0", "behRATE")
	respB := postPush(t, clientB, addr, envB)
	defer respB.Body.Close()
	if respB.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(respB.Body)
		t.Errorf("machine B (unaffected): status = %d, want 200; body: %q", respB.StatusCode, body)
	}
}

// seenNonceCount reads the number of nonces currently recorded in sn,
// WITHOUT mutating it — used only to assert "zero seenNonces growth" on a
// rate-limited request (S2: the whole point of moving the rate limit before
// nonce-insert is that a throttled request never reaches SeenThenAdd).
func seenNonceCount(sn *seenNonceSet) int {
	sn.mu.Lock()
	defer sn.mu.Unlock()
	return len(sn.seen)
}

// ---------------------------------------------------------------------------
// S2 (36-CONTEXT D-01): rate-limit precedes verify/nonce-insert
// ---------------------------------------------------------------------------

// TestHandlePushRateLimitPrecedesVerify proves the S2 fix deterministically:
// with the test CN's rate-limit bucket already exhausted, a request carrying
// an intentionally-invalid signature (which would otherwise fail
// verification with 401) is rejected 429, not 401 — proving the rate limit
// runs BEFORE VerifyEnvelopeSignature. It also asserts the throttled request
// never grew seenNonces, proving the rate limit runs before the nonce
// insert too (no CPU/memory amplification window).
//
// The bucket is drained deterministically via AllowAt at an instant far in
// the future: rate.Limiter.advance clamps its internal "last" to
// min(last, t), so once "last" is pinned to a future instant, a subsequent
// real-clock Allow(cn) call (t = time.Now(), which is Before that pinned
// last) computes zero elapsed time and therefore zero refill — the bucket
// stays deterministically exhausted regardless of how slowly this test
// machine runs, with no reliance on wall-clock timing during the request
// itself.
func TestHandlePushRateLimitPrecedesVerify(t *testing.T) {
	tc := newTestCerts(t)
	addr, agg := startPushAggServer(t, tc)

	machineID := "machine-rate-precedes-verify"
	priv, cert := enrollTestMachine(t, addr, tc, machineID)
	client := buildMTLSClient(t, tc.caCertPEM, &cert)

	// Drain the burst at a pinned future instant so the bucket cannot refill
	// before the real request below is processed at time.Now().
	future := time.Now().Add(24 * time.Hour)
	for i := 0; i < defaultPushBurst; i++ {
		if !agg.rateLimiter.AllowAt(machineID, future) {
			t.Fatalf("AllowAt(%q, future) call %d = false, want true (draining the burst)", machineID, i+1)
		}
	}
	if agg.rateLimiter.AllowAt(machineID, future) {
		t.Fatalf("AllowAt(%q, future) post-drain = true, want false (bucket must be exhausted before the HTTP request)", machineID)
	}

	// An intentionally-invalid signature: if the rate limit did NOT run
	// first, this envelope would fail VerifyEnvelopeSignature and return 401
	// instead of 429.
	env := buildSignedPushEnvelope(t, priv, machineID, "npm:rate-precedes-verify-pkg", "1.0.0", "behPRECEDE")
	env.Signature.PackageOrExtensionID = "npm:rate-precedes-verify-pkg-tampered"

	resp := postPush(t, client, addr, env)
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusTooManyRequests {
		body, _ := io.ReadAll(resp.Body)
		t.Errorf("status = %d, want 429 (rate limit must precede signature verify, S2); body: %q", resp.StatusCode, body)
	}
	if got := seenNonceCount(agg.seenNonces); got != 0 {
		t.Errorf("seenNonces count = %d, want 0 (throttled request must never reach the nonce insert, S2)", got)
	}
	if got := fleetSourceCount(agg.fleet, "npm:rate-precedes-verify-pkg-tampered", "1.0.0", "behPRECEDE"); got != 0 {
		t.Errorf("fleet source_count = %d, want 0 (zero state mutation)", got)
	}
}

// ---------------------------------------------------------------------------
// O-5 / O-4: stale envelope and replayed nonce
// ---------------------------------------------------------------------------

// TestHandlePushRejectsStaleEnvelope proves a validly-signed envelope whose
// IssuedAt is well outside the O-5 freshness window is rejected 400 with
// zero fleet mutation.
func TestHandlePushRejectsStaleEnvelope(t *testing.T) {
	tc := newTestCerts(t)
	addr, agg := startPushAggServer(t, tc)

	machineID := "machine-stale"
	priv, cert := enrollTestMachine(t, addr, tc, machineID)
	client := buildMTLSClient(t, tc.caCertPEM, &cert)

	env := corpus.PushEnvelope{
		Signature: corpus.EnvelopeSignature{
			PackageOrExtensionID:  "npm:stale-pkg",
			Version:               "1.0.0",
			BehaviorSignatureHash: "behSTALE",
		},
		TrueLabel:      "malicious",
		ConfidenceTier: "watch",
		SourceCount:    1,
		Scope:          corpus.ScopeOrgOnly,
		ActionHint:     corpus.ActionHintWatchAndBlock,
	}
	staleIssuedAt := time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339)
	env = signPushEnvelopeAt(t, env, priv, machineID, "stale-nonce-1", staleIssuedAt)

	resp := postPush(t, client, addr, env)
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadRequest {
		body, _ := io.ReadAll(resp.Body)
		t.Errorf("status = %d, want 400; body: %q", resp.StatusCode, body)
	}
	if got := fleetSourceCount(agg.fleet, "npm:stale-pkg", "1.0.0", "behSTALE"); got != 0 {
		t.Errorf("fleet source_count = %d, want 0 (zero state mutation)", got)
	}
}

// TestHandlePushRejectsReplayedNonce proves that replaying the EXACT SAME
// signed envelope a second time is rejected 409, and the fleet store's
// source_count for that indicator stays at 1 (the replay does not
// re-record or double count).
func TestHandlePushRejectsReplayedNonce(t *testing.T) {
	tc := newTestCerts(t)
	addr, agg := startPushAggServer(t, tc)

	machineID := "machine-replay"
	priv, cert := enrollTestMachine(t, addr, tc, machineID)
	client := buildMTLSClient(t, tc.caCertPEM, &cert)

	env := buildSignedPushEnvelope(t, priv, machineID, "npm:replay-pkg", "1.0.0", "behREPLAY")

	first := postPush(t, client, addr, env)
	if first.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(first.Body)
		first.Body.Close()
		t.Fatalf("first push: status = %d, want 200; body: %q", first.StatusCode, body)
	}
	first.Body.Close()

	// Replay the EXACT SAME signed envelope (same nonce + issued_at + signature).
	second := postPush(t, client, addr, env)
	defer second.Body.Close()
	if second.StatusCode != http.StatusConflict {
		body, _ := io.ReadAll(second.Body)
		t.Errorf("replayed push: status = %d, want 409; body: %q", second.StatusCode, body)
	}

	if got := fleetSourceCount(agg.fleet, "npm:replay-pkg", "1.0.0", "behREPLAY"); got != 1 {
		t.Errorf("fleet source_count = %d, want 1 (replay must not mutate)", got)
	}
}
