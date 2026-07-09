package aggregate

import (
	"context"
	"crypto/ed25519"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/home-beekeeper/beekeeper/internal/corpus"
)

// revocationReloadInterval is how often the running aggregator re-reads the
// durable enrolled-machines store to pick up revocations written by the
// out-of-process `beekeeper aggregate revoke` CLI (WR-02). Bounded so a
// mid-stream revocation takes effect promptly (within one interval) rather than
// only on restart. Package-local const — mirrors the maxPushEnvelopeAgeSec /
// fanoutRingCapacity convention (no per-org configurability requested).
const revocationReloadInterval = 5 * time.Second

// server holds the shared state for the aggregator HTTP handlers.
// It is constructed once in Start and referenced by all handler closures.
type server struct {
	cfg       Config
	caCertPEM []byte            // raw PEM of the org CA cert; served at GET /api/v1/ca.crt
	caCertDER []byte            // DER bytes of the org CA cert; used by SignCSR
	caPriv    ed25519.PrivateKey // org CA private key for CSR signing
	store     *Store            // enrolled-machines registry (thread-safe)

	// Phase 33 push-ingestion state. All three are in-memory only this phase
	// (Phase 34 adds durable snapshot; Phase 35 adds a durable nonce store).
	fleet       *FleetStore         // fleet-level corroboration (AGG-04)
	rateLimiter *machineRateLimiter // per-machine token-bucket rate limit (O-2)
	seenNonces  *seenNonceSet       // in-memory replay defense (O-4)

	// allowlist is the operator-managed CN allowlist (S1 fix, D-01,
	// T-36-S1) — the second, fine-grained enrollment gate consulted in
	// handleEnroll alongside the shared bearer token. Loaded once in Start
	// from cfg.AllowlistPath. A nil allowlist SKIPS this gate entirely —
	// production `aggregate serve` always sets cfg.AllowlistPath so this is
	// never nil at runtime; unit-test harnesses that leave it nil
	// (startAggServer) intentionally exercise handleEnroll's other gates
	// without needing to pre-populate an allowlist file.
	allowlist *Allowlist

	// orgSigningKey is the aggregator's org-level Ed25519 signing key, loaded
	// (or generated once) at Start() from cfg.OrgSigningKeyPath. Used to
	// re-sign fan-out envelopes (AGG-05) and served (public half only) via
	// handleOrgKey so enrolled machines can learn the key they will later
	// verify against.
	orgSigningKey ed25519.PrivateKey

	// subscribers is the SSE fan-out subscriber registry (AGG-05/AGG-06),
	// constructed in Start() once orgSigningKey and store are loaded. Test
	// harnesses that don't exercise streaming/broadcast may leave this nil;
	// handleEvents/handleState/handlePush's broadcast trigger are the only
	// callers and are only reachable via routes those harnesses register.
	subscribers *subscriberRegistry
}

// loadTLSConfig reads the serving cert, key, and CA cert from the paths in cfg
// and returns a configured *tls.Config. If any required path is empty, missing,
// or unparseable, it returns an error whose text contains
// "TLS configuration required" — Start must return this error before calling
// net.Listen (AGG-02: no plaintext listener; no --no-tls fallback).
//
// The serving key is stored on disk as raw 64-byte Ed25519 bytes (written by
// writeOwnerOnlyKey in ca.go). loadTLSConfig converts it to PKCS#8 PEM before
// passing it to buildTLSConfig / tls.X509KeyPair.
func loadTLSConfig(cfg Config) (*tls.Config, error) {
	certPath := cfg.effectiveServingCertPath()
	keyPath := cfg.effectiveServingKeyPath()

	if certPath == "" || keyPath == "" {
		return nil, fmt.Errorf(
			"TLS configuration required: serving cert path (%q) and key path (%q) must both "+
				"be set; run 'beekeeper aggregate init' to generate them",
			certPath, keyPath)
	}
	if cfg.CACertPath == "" {
		return nil, fmt.Errorf(
			"TLS configuration required: CA cert path must be set; run 'beekeeper aggregate init'")
	}

	caCertPEM, err := os.ReadFile(cfg.CACertPath)
	if err != nil {
		return nil, fmt.Errorf(
			"TLS configuration required: read CA cert %q: %w", cfg.CACertPath, err)
	}

	servingCertPEM, err := os.ReadFile(certPath)
	if err != nil {
		return nil, fmt.Errorf(
			"TLS configuration required: read serving cert %q: %w", certPath, err)
	}

	// Serving key is stored as raw Ed25519 bytes by writeOwnerOnlyKey (ca.go).
	// Convert to PKCS#8 PEM so tls.X509KeyPair can load it.
	rawKey, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, fmt.Errorf(
			"TLS configuration required: read serving key %q: %w", keyPath, err)
	}
	if len(rawKey) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf(
			"TLS configuration required: serving key %q is %d bytes, want %d (Ed25519 private key size)",
			keyPath, len(rawKey), ed25519.PrivateKeySize)
	}
	pkcs8DER, err := x509.MarshalPKCS8PrivateKey(ed25519.PrivateKey(rawKey))
	if err != nil {
		return nil, fmt.Errorf(
			"TLS configuration required: marshal serving key to PKCS#8: %w", err)
	}
	servingKeyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8DER})

	return buildTLSConfig(caCertPEM, servingCertPEM, servingKeyPEM)
}

// buildTLSConfig constructs an mTLS *tls.Config from PEM-encoded CA cert,
// serving cert, and serving key (PKCS#8 PEM).
//
// The returned config enforces:
//   - TLS 1.3 minimum (MinVersion = tls.VersionTLS13)
//   - Client cert verification against the org CA pool when a cert is presented
//     (ClientAuth = tls.VerifyClientCertIfGiven)
//   - InsecureSkipVerify = false (never set)
//
// VerifyClientCertIfGiven (rather than RequireAndVerifyClientCert) allows
// pre-enrollment machines (no cert yet) to reach the unauthenticated
// GET /api/v1/ca.crt and the bearer-auth POST /api/v1/enroll routes, while
// still requiring that any presented cert chains to the org CA. Protected
// routes (GET /api/v1/whoami; phase-33 push) are further gated by
// requireClientCert middleware.
//
// Presented chain (36-07 fix, gap_closure): `aggregate init` advertises the
// ORG CA'S SPKI fingerprint for the operator to confirm out-of-band, and
// corpus.buildEnrollmentTLSConfig's VerifyPeerCertificate loops over every
// cert in the PRESENTED chain looking for that fingerprint. Before this fix,
// tls.X509KeyPair's Certificate field contained ONLY the issued serving leaf
// (a distinct Ed25519 keypair from the CA — see GenerateServingCert), so a
// CA-fingerprint-pinned enrollment client could never find a match against a
// real (distinct-cert) deployment; it was masked everywhere by tests using a
// self-signed single cert where leaf == CA. Appending the CA's DER to
// cert.Certificate makes the handshake present [servingLeaf, CA], which the
// client's existing loop already handles — no client-side change needed.
func buildTLSConfig(caCertPEM, servingCertPEM, servingKeyPEM []byte) (*tls.Config, error) {
	cert, err := tls.X509KeyPair(servingCertPEM, servingKeyPEM)
	if err != nil {
		return nil, fmt.Errorf("aggregate: load serving cert/key pair: %w", err)
	}

	// Append the org CA's DER to the presented chain (36-07 fix): the serving
	// leaf alone does not let a CA-fingerprint-pinned enrollment client find a
	// match. Fail closed if caCertPEM has no CERTIFICATE block — an aggregator
	// must never start serving TLS without its CA in the chain.
	caBlock, _ := pem.Decode(caCertPEM)
	if caBlock == nil || caBlock.Type != "CERTIFICATE" {
		return nil, fmt.Errorf("aggregate: buildTLSConfig: CA cert PEM has no CERTIFICATE block")
	}
	cert.Certificate = append(cert.Certificate, caBlock.Bytes)

	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caCertPEM) {
		return nil, fmt.Errorf("aggregate: ClientCAs pool: no valid PEM certificates found in CA cert")
	}

	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		ClientAuth:   tls.VerifyClientCertIfGiven,
		ClientCAs:    pool,
		MinVersion:   tls.VersionTLS13,
		// InsecureSkipVerify is false by default — never set it here (T-32-12).
	}, nil
}

// Start is the aggregator main entry point.
//
// It enforces the TLS-required gate (AGG-02) FIRST — returning an error without
// binding any port if the serving cert, key, or CA cert is missing or invalid —
// then loads the org CA, the enrolled-machine store, builds the HTTP mux, and
// serves over TLS until ctx is cancelled.
//
// ListenAndServeTLS("", "") is the ONLY serve call in this file.
// There is no http.ListenAndServe (plaintext) call anywhere in this package.
func Start(ctx context.Context, cfg Config) error {
	// TLS-required gate: load and validate the TLS material BEFORE any net.Listen.
	// If this returns an error, Start returns immediately without binding a port.
	tlsCfg, err := loadTLSConfig(cfg)
	if err != nil {
		return err
	}

	// Load the org CA for CSR signing at /api/v1/enroll.
	caPriv, caCertDER, err := LoadCA(cfg.CAKeyPath, cfg.CACertPath)
	if err != nil {
		return fmt.Errorf("aggregate: load CA: %w", err)
	}

	// Read the CA cert PEM for the GET /api/v1/ca.crt endpoint.
	caCertPEM, err := os.ReadFile(cfg.CACertPath)
	if err != nil {
		return fmt.Errorf("aggregate: read CA cert PEM for handler: %w", err)
	}

	// Load (or create empty) enrolled-machines store for revocation checks.
	store, err := LoadStore(cfg.EnrolledMachinesPath)
	if err != nil {
		return fmt.Errorf("aggregate: load enrolled-machines store: %w", err)
	}

	// S1 fix (D-01, T-36-S1): load the operator-managed CN allowlist,
	// production `aggregate serve` ALWAYS supplies a non-empty
	// cfg.AllowlistPath (cmd/beekeeper/aggregate.go), so this is loaded
	// unconditionally here — an absent/never-populated file loads as an
	// empty (deny-all) allowlist, not an error (fail-closed by default).
	// A caller (e.g. a unit-test harness constructing *server directly,
	// bypassing Start) that leaves cfg.AllowlistPath empty gets a non-nil,
	// empty allowlist here too — but that path never runs; see the
	// allowlist field's doc comment for why direct-construction test
	// harnesses instead leave s.allowlist nil to skip the gate.
	var allowlist *Allowlist
	if cfg.AllowlistPath != "" {
		allowlist, err = LoadAllowlist(cfg.AllowlistPath)
		if err != nil {
			return fmt.Errorf("aggregate: load allowlist: %w", err)
		}
	}

	// Load (or generate once) the aggregator's org-level Ed25519 signing key
	// (AGG-05, Gap 1/2). Reuses corpus.LoadOrCreateSigningKey directly rather
	// than reimplementing create-if-absent + owner-only-permissions handling.
	orgPriv, err := corpus.LoadOrCreateSigningKey(cfg.OrgSigningKeyPath)
	if err != nil {
		return fmt.Errorf("aggregate: load org signing key: %w", err)
	}

	s := &server{
		cfg:           cfg,
		caCertPEM:     caCertPEM,
		caCertDER:     caCertDER,
		caPriv:        caPriv,
		store:         store,
		fleet:         NewFleetStore(),
		rateLimiter:   newMachineRateLimiter(defaultPushRate, defaultPushBurst),
		seenNonces:    newSeenNonceSet(),
		orgSigningKey: orgPriv,
		allowlist:     allowlist,
	}
	// subscribers (AGG-05/AGG-06) depends on orgSigningKey and store having
	// already been loaded above — constructed as a separate field assignment
	// (rather than inline in the struct literal) purely for readability; no
	// other ordering constraint applies.
	s.subscribers = newSubscriberRegistry(orgPriv, orgSignerIssuer, store.IsRevoked)

	mux := http.NewServeMux()
	// Unauthenticated: pre-enrollment machines fetch the CA cert for fingerprint check.
	mux.HandleFunc("GET /api/v1/ca.crt", s.handleGetCACert)
	// Bearer-token auth: processes CSR + returns issued cert (no client cert needed yet).
	mux.HandleFunc("POST /api/v1/enroll", s.handleEnroll)
	// mTLS required: enrolled machine status + revocation check (ENROLL-05).
	mux.HandleFunc("GET /api/v1/whoami", requireClientCert(s.handleWhoami))
	// mTLS required: push-envelope ingestion (AGG-03/AGG-04/AGG-07). No
	// GET /api/v1/status endpoint is added (O-7, out of scope).
	mux.HandleFunc("POST /api/v1/push", requireClientCert(s.handlePush))
	// mTLS required: org public key distribution (AGG-05 Gap 1) — only an
	// enrolled, non-revoked machine may learn the org public key.
	mux.HandleFunc("GET /api/v1/org-key", requireClientCert(s.handleOrgKey))
	// mTLS required: outbound SSE fan-out stream (AGG-05) — Last-Event-ID
	// reconnect/resync; only an enrolled, non-revoked machine may subscribe.
	mux.HandleFunc("GET /api/v1/events", requireClientCert(s.handleEvents))
	// mTLS required: signed whole-fleet state snapshot (AGG-06) — the
	// deliberate backstop for a Last-Event-ID that has aged out of the
	// bounded ring (or a machine that was offline entirely).
	mux.HandleFunc("GET /api/v1/state", requireClientCert(s.handleState))

	srv := newAggregatorHTTPServer(cfg.effectiveListenAddr(), mux, tlsCfg)

	// WR-02: observe out-of-process revocations. The `beekeeper aggregate
	// revoke` CLI writes the enrolled-machines file from a SEPARATE process; the
	// running server holds its own in-memory Store loaded once above, so without
	// this a mid-stream revocation would only take effect on restart (defeating
	// the per-dispatch isRevoked re-check on the long-lived SSE fan-out path).
	// Re-read the durable store's revocation set on a bounded interval and apply
	// it union-only (fail-closed: reloads can only add revocations). No new
	// external dependency — a plain time.Ticker.
	//
	// CQ-1/T-36-UNREVOKE fix: the SAME ticker also reloads the allowlist from
	// disk, so `aggregate allow`/`aggregate revoke` (which now also removes the
	// CN from the allowlist, see cmd/beekeeper/aggregate.go) both take effect on
	// a running daemon within one interval, not only on restart. A nil
	// allowlist (unit-test harnesses that skip the gate entirely) is left nil —
	// Reload is only called when s.allowlist is non-nil.
	go func() {
		ticker := time.NewTicker(revocationReloadInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := store.ReloadRevocations(); err != nil {
					log.Printf("aggregate: revocation reload: %v", err)
				}
				if s.allowlist != nil {
					if err := s.allowlist.Reload(); err != nil {
						log.Printf("aggregate: allowlist reload: %v", err)
					}
				}
			}
		}
	}()

	// Wire context cancellation to graceful shutdown.
	go func() {
		<-ctx.Done()
		_ = srv.Shutdown(context.Background())
	}()

	// ListenAndServeTLS with empty cert/key string arguments: the serving cert is
	// already pre-loaded in tlsCfg.Certificates above. This is the ONLY serve call
	// in this file — there is no http.ListenAndServe (plaintext) call.
	if err := srv.ListenAndServeTLS("", ""); err != nil && err != http.ErrServerClosed {
		return fmt.Errorf("aggregate: serve: %w", err)
	}
	return nil
}

// newAggregatorHTTPServer builds the aggregator's *http.Server with the
// slowloris/connection-exhaustion guards (WR-04). Extracted from Start so the
// timeout policy is unit-testable without binding a port.
//
// WR-04: ReadHeaderTimeout bounds how long a client may take to send request
// headers — the aggregator holds many long-lived SSE connections, so
// connection/goroutine slots are the scarce resource an attacker targets by
// dribbling headers on many half-open connections. IdleTimeout reclaims idle
// keep-alive sockets between requests.
//
// ReadTimeout and WriteTimeout are deliberately LEFT ZERO (unbounded): the SSE
// fan-out response (GET /api/v1/events) is an intentionally-unbounded stream,
// and a whole-request ReadTimeout/WriteTimeout would kill it. ReadHeaderTimeout
// bounds only the header phase, which every route completes quickly; IdleTimeout
// does not apply while an SSE response is actively streaming.
func newAggregatorHTTPServer(addr string, handler http.Handler, tlsCfg *tls.Config) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		TLSConfig:         tlsCfg,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
}

// requireClientCert is middleware that enforces a verified TLS client certificate
// on protected routes (GET /api/v1/whoami; phase-33 push routes).
//
// When the server TLS config uses VerifyClientCertIfGiven, a client without a cert
// is allowed through by the TLS layer, reaching the handler with
// r.TLS.VerifiedChains == nil. This middleware rejects such requests with 401.
// Clients that presented an invalid cert are rejected at the TLS handshake before
// reaching this middleware.
func requireClientCert(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = fmt.Fprint(w, `{"error":"client certificate required"}`)
			return
		}
		next(w, r)
	}
}

// handleGetCACert serves the org CA certificate PEM with no authentication.
// An enrolling machine fetches this first to verify the CA fingerprint against
// the value the org admin distributed out-of-band, before submitting its CSR.
func (s *server) handleGetCACert(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/x-pem-file")
	_, _ = w.Write(s.caCertPEM)
}

// handleEnroll signs a CSR submitted by an enrolling machine, records the machine
// in the enrolled-machines store, and returns the issued leaf cert + CA cert PEM.
//
// Authentication is a TWO-GATE flow (S1 fix, D-01, T-36-S1):
//  1. Authorization: Bearer <cfg.EnrollmentToken> (constant-time compare) — the
//     coarse gate: proves the caller has org access at all. A wrong or absent
//     token returns 401 with zero state mutation (fail-closed, T-32-14).
//  2. The operator-managed CN allowlist (s.allowlist), keyed on
//     csr.Subject.CommonName — the CERTIFICATE-BOUND identity, never the
//     client-supplied req.MachineID body field (T-36-S1c) — the fine gate:
//     proves the caller is THIS specific authorized machine. A nil allowlist
//     (unit-test harnesses that construct *server directly) skips this gate;
//     production `aggregate serve` always sets s.allowlist (Start), so an
//     empty allowlist denies every enrollment by default (fail-closed).
//     A CN not on a non-nil allowlist returns 403 with zero state mutation.
//
// Independent of both gates, the store write uses AddIfAbsentOrRevoked (not
// Add): re-enrolling an already-active (non-revoked) CommonName returns 409
// with the existing record left completely untouched — closing the
// identity-takeover primitive (T-36-S1b) regardless of which gate above let
// the request through.
//
// Request body (JSON): {"csr_pem": "...", "machine_id": "..."}
// Response body (JSON): {"cert_pem": "...", "ca_cert_pem": "..."}
func (s *server) handleEnroll(w http.ResponseWriter, r *http.Request) {
	// Fail-closed if no enrollment token is configured (operator misconfiguration).
	if s.cfg.EnrollmentToken == "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = fmt.Fprint(w, `{"error":"enrollment not configured on this aggregator"}`)
		return
	}

	// Bearer-token authentication (constant-time compare to prevent timing side-channels).
	authHdr := r.Header.Get("Authorization")
	providedToken := ""
	if strings.HasPrefix(authHdr, "Bearer ") {
		providedToken = authHdr[len("Bearer "):]
	}
	if subtle.ConstantTimeCompare([]byte(providedToken), []byte(s.cfg.EnrollmentToken)) != 1 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprint(w, `{"error":"unauthorized"}`)
		return
	}

	// Parse the enrollment request body.
	var req struct {
		CSRPEM    string `json:"csr_pem"`
		MachineID string `json:"machine_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprintf(w, `{"error":"invalid request body"}`)
		return
	}

	// PEM-decode the CSR.
	block, _ := pem.Decode([]byte(req.CSRPEM))
	if block == nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprint(w, `{"error":"csr_pem: no valid PEM block found"}`)
		return
	}

	// Parse the CSR (needed for machine ID fallback and public key hex).
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprint(w, `{"error":"csr_pem: invalid certificate request"}`)
		return
	}

	// Machine identity for BOTH the allowlist gate and the store record is
	// derived ONLY from the CSR's cryptographically-bound CommonName — never
	// from the client-supplied req.MachineID body field (T-36-S1c). A
	// request-body override for identity that matters would let an
	// attacker decouple the stored/gated identity from the cert the machine
	// actually receives.
	machineID := csr.Subject.CommonName

	// S1 fix, fine-grained gate (D-01, T-36-S1): a non-nil allowlist denies
	// any CommonName not explicitly pre-authorized by the operator via
	// `beekeeper aggregate allow <machine-cn>`. This check runs BEFORE
	// SignCSR — a rejected request produces zero state change (no cert
	// issued, no store write). A nil allowlist (unit-test harnesses that
	// construct *server directly) skips this gate entirely.
	if s.allowlist != nil && !s.allowlist.Allowed(machineID) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = fmt.Fprint(w, `{"error":"machine CommonName is not on the enrollment allowlist"}`)
		return
	}

	// Sign the CSR with the org CA (fail-closed on error).
	leafDER, err := SignCSR(block.Bytes, s.caCertDER, s.caPriv, machineValidityDays)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = fmt.Fprint(w, `{"error":"CSR signing failed"}`)
		return
	}
	leafPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER})

	// Hex-encode the CSR public key for the store record.
	pubKeyHex := ""
	if pubDER, err := x509.MarshalPKIXPublicKey(csr.PublicKey); err == nil {
		pubKeyHex = hex.EncodeToString(pubDER)
	}

	// Record the enrollment in the store using AddIfAbsentOrRevoked (S1 fix,
	// D-01, T-36-S1b): re-enrolling an already-active (non-revoked)
	// CommonName is rejected 409 with the existing record left completely
	// untouched — no silent overwrite/un-revoke of a victim's enrollment.
	// A revoked CN, or a CN with no existing record, is accepted exactly
	// like the old unconditional Add.
	if err := s.store.AddIfAbsentOrRevoked(EnrolledMachine{
		MachineID:    machineID,
		PublicKeyHex: pubKeyHex,
		EnrolledAt:   time.Now().UTC(),
	}); err != nil {
		if errors.Is(err, errActiveEnrollmentExists) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_, _ = fmt.Fprint(w, `{"error":"an active enrollment already exists for this machine CommonName"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = fmt.Fprint(w, `{"error":"store write failed"}`)
		return
	}

	// Respond with the issued leaf cert and the CA cert (so the machine can pin them).
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		CertPEM   string `json:"cert_pem"`
		CACertPEM string `json:"ca_cert_pem"`
	}{
		CertPEM:   string(leafPEM),
		CACertPEM: string(s.caCertPEM),
	})
}

// handleWhoami reports the authenticated machine's enrollment status.
// requireClientCert middleware guarantees r.TLS.VerifiedChains is non-empty before
// this handler is called.
//
// If the machine's CommonName appears in the revoked-set (ENROLL-05), returns 403.
// Otherwise returns 200 with the machine ID and "active" status.
func (s *server) handleWhoami(w http.ResponseWriter, r *http.Request) {
	// CommonName from the verified client certificate is the machine identity.
	cn := r.TLS.VerifiedChains[0][0].Subject.CommonName

	// Revocation check (ENROLL-05): cert still chains to the CA (mTLS passed) but
	// the machine may have been revoked after it enrolled. Fail-closed: if the store
	// reports revoked, return 403 regardless of cert validity.
	if s.store.IsRevoked(cn) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = fmt.Fprint(w, `{"error":"machine revoked"}`)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		MachineID string `json:"machine_id"`
		Status    string `json:"status"`
	}{
		MachineID: cn,
		Status:    "active",
	})
}

// handleOrgKey serves the hex-encoded public half of the aggregator's org
// signing key to enrolled, non-revoked machines (AGG-05 Gap 1 closure).
//
// requireClientCert middleware guarantees r.TLS.VerifiedChains is non-empty
// before this handler is called; an unauthenticated request never reaches here
// and is rejected 401 by the middleware.
//
// Only the key the aggregator itself loaded from cfg.OrgSigningKeyPath at
// Start() is ever served — never a client-supplied value (T-34-02).
func (s *server) handleOrgKey(w http.ResponseWriter, r *http.Request) {
	// CommonName from the verified client certificate is the machine identity.
	cn := r.TLS.VerifiedChains[0][0].Subject.CommonName

	// Revocation check (mirrors handleWhoami): a cert may still chain to the CA
	// (mTLS passed) but the machine may have been revoked after enrollment.
	if s.store.IsRevoked(cn) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = fmt.Fprint(w, `{"error":"machine revoked"}`)
		return
	}

	orgPub := s.orgSigningKey.Public().(ed25519.PublicKey)

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		OrgPublicKeyHex string `json:"org_public_key_hex"`
	}{
		OrgPublicKeyHex: hex.EncodeToString(orgPub),
	})
}
