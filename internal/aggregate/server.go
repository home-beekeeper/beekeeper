package aggregate

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"fmt"
	"net/http"
)

// server holds the shared state for the aggregator HTTP handlers.
type server struct {
	cfg       Config
	caCertPEM []byte         // raw PEM of the org CA cert, served at GET /api/v1/ca.crt
	caCertDER []byte         // DER bytes of the org CA cert, used by SignCSR
	caPriv    ed25519.PrivateKey // org CA private key for CSR signing
	store     *Store         // enrolled-machines registry (thread-safe)
}

// loadTLSConfig reads the serving cert, key, and CA cert from the paths in cfg
// and returns a configured *tls.Config. If any path is empty, missing, or
// unparseable, it returns an error whose text contains "TLS configuration
// required" — the caller (Start) must return this error before binding any port
// (AGG-02: no plaintext listener; no --no-tls fallback).
func loadTLSConfig(cfg Config) (*tls.Config, error) {
	// TODO(32-04 GREEN): implement
	return nil, fmt.Errorf("not implemented")
}

// buildTLSConfig constructs an mTLS *tls.Config from PEM-encoded CA cert,
// serving cert, and serving key (PKCS#8 PEM).
//
// The returned config enforces:
//   - TLS 1.3 minimum (MinVersion = tls.VersionTLS13)
//   - Client cert verification against the org CA pool when a cert is presented
//     (ClientAuth = tls.VerifyClientCertIfGiven)
//   - InsecureSkipVerify = false
//
// VerifyClientCertIfGiven (not RequireAndVerifyClientCert) allows pre-enrollment
// machines (no cert yet) to reach GET /api/v1/ca.crt and POST /api/v1/enroll via
// bearer-token auth. requireClientCert middleware enforces the cert requirement on
// protected routes (phase-32 /whoami; phase-33 push routes).
func buildTLSConfig(caCertPEM, servingCertPEM, servingKeyPEM []byte) (*tls.Config, error) {
	// TODO(32-04 GREEN): implement
	return &tls.Config{}, nil
}

// Start is the aggregator entry point. It applies the TLS-required gate (AGG-02)
// FIRST — returning an error without binding any port if the serving cert or key
// is missing or invalid — then loads the org CA, enrolled-machine store, and starts
// the HTTPS server.
//
// Start blocks until ctx is cancelled, then shuts down gracefully.
// ListenAndServeTLS is the ONLY serve call; there is no plaintext serve path.
func Start(ctx context.Context, cfg Config) error {
	// TLS-required gate: loadTLSConfig is called before any net.Listen.
	tlsCfg, err := loadTLSConfig(cfg)
	if err != nil {
		return err
	}
	_ = tlsCfg
	// TODO(32-04 GREEN): load CA, store, build mux, serve
	return fmt.Errorf("not implemented")
}

// requireClientCert is middleware that enforces the presence of a verified TLS
// client certificate on protected routes. Routes behind this middleware are the
// seam that phase-33 push routes reuse.
//
// When the server TLS config uses VerifyClientCertIfGiven, clients without a cert
// can connect. This middleware enforces the requirement at the application layer
// for those routes.
func requireClientCert(next http.HandlerFunc) http.HandlerFunc {
	// TODO(32-04 GREEN): implement — currently passes through (wrong behavior)
	return next
}

// handleGetCACert serves the org CA certificate PEM (unauthenticated).
func (s *server) handleGetCACert(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, "not implemented", http.StatusNotImplemented)
}

// handleEnroll signs a CSR with the org CA (bearer-token auth required).
func (s *server) handleEnroll(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, "not implemented", http.StatusNotImplemented)
}

// handleWhoami reports the authenticated machine's enrollment status.
// Always wrapped with requireClientCert.
func (s *server) handleWhoami(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, "not implemented", http.StatusNotImplemented)
}
