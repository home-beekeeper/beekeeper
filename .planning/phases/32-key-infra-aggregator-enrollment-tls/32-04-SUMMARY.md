---
phase: 32-key-infra-aggregator-enrollment-tls
plan: "04"
subsystem: aggregate
tags: [tls, mtls, enrollment, pki, server, security]
status: complete

dependency_graph:
  requires: ["32-02"]
  provides: ["32-05"]
  affects: ["internal/aggregate"]

tech_stack:
  added: []
  patterns:
    - "TLS-required startup gate (AGG-02): loadTLSConfig called before net.Listen"
    - "VerifyClientCertIfGiven: allows pre-enrollment machines on bearer-auth routes"
    - "requireClientCert middleware: seam for mTLS-gated routes (phase 33 push reuse)"
    - "GetClientCertificate callback in tests: forces TLS cert delivery regardless of server acceptable-CA list"
    - "Raw Ed25519 key → PKCS#8 PEM conversion in loadTLSConfig (for tls.X509KeyPair)"

key_files:
  created:
    - internal/aggregate/config.go
    - internal/aggregate/server.go
    - internal/aggregate/server_test.go
  modified: []

decisions:
  - "Used VerifyClientCertIfGiven (not RequireAndVerifyClientCert) so unenrolled machines can reach GET /api/v1/ca.crt and POST /api/v1/enroll without a client cert; requireClientCert middleware enforces cert presence on GET /api/v1/whoami and future push routes"
  - "loadTLSConfig converts raw Ed25519 key bytes (writeOwnerOnlyKey format) to PKCS#8 PEM inline; avoids changing the on-disk format used by ca.go"
  - "GetClientCertificate callback (not Certificates) required in TestMutualTLSWrongCAClientRejected: Go TLS client silently skips sending a cert whose issuer is absent from the server CertificateRequest acceptable-CA list; the callback forces delivery so VerifyClientCertIfGiven can reject the foreign cert"
  - "Handler implementations written in Task 1 GREEN commit (same server struct shared by both tasks); Task 2 tests entered GREEN immediately, no separate RED commit produced"

metrics:
  duration_minutes: 25
  completed_date: "2026-07-01"
  tasks_completed: 2
  tasks_total: 2
  files_created: 3
  files_modified: 0
---

# Phase 32 Plan 04: Aggregator mTLS Server + Enrollment Endpoints Summary

One-liner: Mutual-TLS aggregator server with TLS-required startup gate, VerifyClientCertIfGiven + bearer-token enrollment, and revocation-checked /whoami route.

## What Was Built

### `internal/aggregate/config.go` (new)

Package-local `Config` struct (no import of `internal/config`) with fields:
- `CACertPath`, `CAKeyPath`, `ServingCertPath`, `ServingKeyPath`
- `ListenAddr` (default `0.0.0.0:4100` via `effectiveListenAddr()`)
- `EnrolledMachinesPath`, `EnrollmentToken`

### `internal/aggregate/server.go` (new)

`loadTLSConfig(cfg Config) (*tls.Config, error)`:
- Returns error containing "TLS configuration required" if any path is empty or the file is missing/invalid
- Converts raw Ed25519 key (from `writeOwnerOnlyKey`) to PKCS#8 PEM for `tls.X509KeyPair`

`buildTLSConfig(caCertPEM, servingCertPEM, servingKeyPEM []byte) (*tls.Config, error)`:
- `MinVersion = tls.VersionTLS13`
- `ClientAuth = tls.VerifyClientCertIfGiven`
- `ClientCAs = x509.CertPool` populated from the org CA PEM
- `InsecureSkipVerify = false` (never set)

`Start(ctx context.Context, cfg Config) error`:
- Calls `loadTLSConfig` FIRST, returns error before any `net.Listen` (AGG-02)
- Loads org CA + enrolled-machines store; builds HTTP mux
- `srv.ListenAndServeTLS("", "")` is the ONLY serve call; no `http.ListenAndServe`
- Graceful shutdown wired to `ctx.Done()`

`requireClientCert(next http.HandlerFunc) http.HandlerFunc`:
- Rejects with 401 when `r.TLS.VerifiedChains` is nil/empty
- Seam for phase-33 push routes

`handleGetCACert`: serves org CA PEM, unauthenticated, `Content-Type: application/x-pem-file`

`handleEnroll`:
- Constant-time bearer-token compare; 401 + zero store mutation on mismatch
- Parses JSON body `{csr_pem, machine_id}`; PEM-decodes CSR
- Calls `SignCSR(csrDER, caCertDER, caPriv, machineValidityDays)`
- Records `EnrolledMachine` in store (machine_id, public_key_hex, enrolled_at); `Add` persists via `Save`
- Returns `{cert_pem, ca_cert_pem}` JSON

`handleWhoami` (wrapped with `requireClientCert`):
- Extracts CommonName from `r.TLS.VerifiedChains[0][0]`
- Returns 403 + `{"error":"machine revoked"}` when `store.IsRevoked(cn)` (ENROLL-05)
- Returns 200 + `{machine_id, status:"active"}` otherwise

### `internal/aggregate/server_test.go` (new, `package aggregate`)

8 tests covering all must-haves:

| Test | Verifies |
|------|----------|
| `TestAggregateServeRefusesWithoutTLS` | Start returns error with "TLS configuration required"; no port bind (AGG-02) |
| `TestBuildTLSConfigTLS13AndPool` | MinVersion==VersionTLS13, ClientAuth==VerifyClientCertIfGiven, InsecureSkipVerify==false, ClientCAs non-nil |
| `TestMutualTLSWrongCAClientRejected` | Foreign-CA client cert rejected at TLS handshake (T-32-12) |
| `TestMutualTLSOrgClientAccepted` | Org-CA client cert accepted at TLS handshake |
| `TestGetCACertEndpoint` | GET /api/v1/ca.crt → 200 + valid PEM, no auth required |
| `TestEnrollmentEndpointSignsCSR` | Valid token + CSR → 200, leaf chains to org CA, store gains machine |
| `TestEnrollWrongTokenRejected` | Wrong and absent tokens → 401, zero store mutation |
| `TestRevokedMachineRejected` | Active machine → 200; after revoke → 403 "machine revoked" (ENROLL-05) |

## Deviations from Plan

### Auto-discovered Issue — GetClientCertificate required in mTLS rejection test

**Found during:** Task 1 GREEN verification
**Issue:** `TestMutualTLSWrongCAClientRejected` was passing (foreign cert accepted) when it should fail. Go's TLS client silently skips sending a cert whose issuer is absent from the server's `CertificateRequest` acceptable-CA list. When the server uses `ClientCAs = orgCA` and the client's cert is from a foreign CA, the client sends no cert at all. With `VerifyClientCertIfGiven`, no cert = OK → test incorrectly passed.
**Fix:** Used `tls.Config.GetClientCertificate` callback (not `Certificates`) to force the client to always deliver the foreign cert. The callback bypasses Go's CA-matching selection logic, so the server receives and rejects the foreign cert.
**Files modified:** `internal/aggregate/server_test.go`
**Rule:** 1 (Bug — test produced wrong signal)

### TDD structure — Task 2 handlers implemented in Task 1 GREEN commit

**Found during:** Task 2 RED phase setup
**Issue:** The `handleGetCACert`, `handleEnroll`, and `handleWhoami` implementations were written in the Task 1 GREEN commit as part of the complete `server.go` file. When Task 2 tests were added in the subsequent commit, they immediately entered GREEN with no distinct RED phase.
**Impact:** Task 2 tests have no corresponding failing commit. All required behavior was verified; only the TDD ceremony is imperfect.
**Rule:** Documented deviation (not a Rule 1/2/3 auto-fix).

## Threat Flags

No new threat surface beyond what the plan's STRIDE register covers (T-32-11 through T-32-14). The server only binds via `ListenAndServeTLS`; no plaintext endpoint exists.

## Known Stubs

None — all handler functionality is fully implemented and tested.

## Self-Check

### Created files exist:
- `internal/aggregate/config.go` — FOUND
- `internal/aggregate/server.go` — FOUND
- `internal/aggregate/server_test.go` — FOUND

### Commits exist:
- `d260f1f` test(32-04): failing tests for TLS gate + mTLS config — FOUND
- `f613f61` feat(32-04): TLS-required gate + mTLS server scaffold — FOUND
- `7899a04` feat(32-04): enrollment + CA-cert + revocation endpoints — FOUND

### Self-Check: PASSED
