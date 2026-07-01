// Package aggregate provides the self-hosted org aggregator core: CA bootstrap,
// enrollment-cert issuance, SHA-256 fingerprint for out-of-band pinning, and the
// enrolled-machines registry with revoked-set.
//
// This package contains only the cryptographic primitives (ca.go) and the
// enrolled-machine registry (store.go). The HTTP/TLS aggregator server lives in
// a sibling file (server.go, added in plan 32-04).
//
// Constraints:
//   - No CGO; all PKI is stdlib crypto/x509 + crypto/ed25519.
//   - Fail-closed: every error path returns an explicit error; no silent degradation.
//   - Config-layer independence: ca.go and store.go take explicit path arguments;
//     wiring to internal/config happens at the CLI layer (plan 32-05).
//   - No embedded key literals: private keys are generated at runtime into
//     operator-chosen paths and loaded from those paths (ENROLL-04).
package aggregate
