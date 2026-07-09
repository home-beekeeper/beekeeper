package aggregate

// Config holds package-local server parameters for the aggregator HTTP server.
//
// This struct is intentionally separate from internal/config — the CLI layer
// (plan 32-05) maps config.AggregateConfig to this struct. No import of
// internal/config is permitted here (architecture constraint: aggregate.Config
// is package-local so that internal/aggregate has no dependency on the config
// package and can be tested in isolation).
type Config struct {
	// CACertPath is the path to the org CA self-signed certificate (PEM).
	CACertPath string

	// CAKeyPath is the path to the org CA Ed25519 private key (raw 64-byte, 0600).
	CAKeyPath string

	// ServingCertPath is the path to the aggregator TLS serving certificate (PEM).
	ServingCertPath string

	// ServingKeyPath is the path to the aggregator TLS serving private key
	// (raw Ed25519 bytes as written by writeOwnerOnlyKey, 0600).
	ServingKeyPath string

	// ListenAddr is the host:port the aggregator binds to.
	// Default (empty): "0.0.0.0:4100".
	ListenAddr string

	// EnrolledMachinesPath is the path to the enrolled-machines.json registry.
	// Default (empty): the store is in-memory only (no persistence) — callers
	// should always supply an explicit path for production use.
	EnrolledMachinesPath string

	// EnrollmentToken is the shared secret required in the
	// "Authorization: Bearer <token>" header on POST /api/v1/enroll.
	// An empty token causes the enrollment endpoint to return 503 (fail-closed).
	EnrollmentToken string

	// OrgSigningKeyPath is the path to the aggregator's org-level Ed25519
	// signing key (raw 64-byte, 0600), used to re-sign fan-out envelopes with
	// the org's identity (AGG-05, phase 34). Mirrors
	// internal/config.AggregateConfig.OrgSigningKeyPath 1:1.
	// Default (resolved by the CLI, not here): <StateDir>/aggregate/org-signing.key.
	OrgSigningKeyPath string

	// AllowlistPath is the path to the operator-managed CN allowlist
	// (allowlist.json) — the S1 fix's second, fine-grained enrollment gate
	// (T-36-S1, D-01). An empty path or a missing file at this path yields an
	// empty (deny-all) allowlist when loaded via LoadAllowlist; `aggregate
	// serve` always resolves and loads this path so production enrollment is
	// gated by default (fail-closed). Unit-test harnesses that leave
	// server.allowlist nil skip the gate entirely — see handleEnroll.
	// Default (resolved by the CLI, not here): <StateDir>/aggregate/allowlist.json.
	AllowlistPath string
}

// effectiveServingCertPath returns ServingCertPath unchanged.
// Exposed as a method so Start and loadTLSConfig use the same resolution path
// and the error message names the same value the user configured.
func (c Config) effectiveServingCertPath() string {
	return c.ServingCertPath
}

// effectiveServingKeyPath returns ServingKeyPath unchanged.
func (c Config) effectiveServingKeyPath() string {
	return c.ServingKeyPath
}

// effectiveListenAddr returns ListenAddr or the default "0.0.0.0:4100".
func (c Config) effectiveListenAddr() string {
	if c.ListenAddr == "" {
		return "0.0.0.0:4100"
	}
	return c.ListenAddr
}
