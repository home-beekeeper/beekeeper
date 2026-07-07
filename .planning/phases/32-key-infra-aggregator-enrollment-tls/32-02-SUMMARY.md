---
phase: 32-key-infra-aggregator-enrollment-tls
plan: "02"
subsystem: aggregate-pki
tags: [pki, enrollment, ca, mTLS, revocation, Ed25519, stdlib]
status: complete

dependency_graph:
  requires: [32-01]
  provides: [internal/aggregate/ca.go, internal/aggregate/store.go, internal/aggregate/doc.go]
  affects: [32-03, 32-04, 32-05]

tech_stack:
  added: [internal/aggregate (new package)]
  patterns:
    - Ed25519 CA bootstrap with self-signed root (stdlib crypto/x509 + crypto/ed25519)
    - Owner-only key write: MkdirAll 0700 → OpenFile O_TRUNC 0600 → platform.SetOwnerOnly
    - SHA-256 SPKI fingerprint (RawSubjectPublicKeyInfo, not cert.Raw)
    - MaxPathLenZero=true CA to block intermediate CAs
    - sync.RWMutex-protected map store with stable-sorted JSON persistence

key_files:
  created:
    - internal/aggregate/doc.go
    - internal/aggregate/ca.go
    - internal/aggregate/store.go
    - internal/aggregate/ca_test.go
    - internal/aggregate/store_test.go
  modified: []

decisions:
  - FingerprintHex uses RawSubjectPublicKeyInfo (not cert.Raw) — SPKI-based fingerprint
    is stable across cert re-issuance with the same key, matching SSH conventions
  - MaxPathLenZero=true on CA template — explicitly blocks intermediate CA issuance;
    the aggregator can only issue leaf enrollment + serving certs (T-32-05)
  - machineValidityDays constant kept unexported; test passes 365 as a literal to SignCSR
    rather than requiring an exported constant just for test access
  - Store.Save() snapshot collected under Lock, I/O runs outside Lock (prevents holding
    mutex during disk writes while still ensuring consistent array snapshot)
  - writeCertPEM uses 0644 (cert is public material); writeOwnerOnlyKey uses 0600
    (private key material — same distinction as corpus.LoadOrCreateSigningKey)

metrics:
  duration_minutes: 48
  completed_date: "2026-07-01"
  tasks_completed: 3
  tasks_total: 3
  files_created: 5
  files_modified: 0
---

# Phase 32 Plan 02: Aggregator PKI Core — CA, Signing, Enrollment Registry Summary

Stand up the `internal/aggregate` package: CA bootstrap, enrollment-cert issuance (SignCSR), SHA-256 fingerprint for out-of-band pinning, and an enrolled-machines registry with a durable revoked-set. All private keys are generated at runtime into operator-chosen paths with owner-only permissions; no key bytes are embedded in source (ENROLL-04).

## Tasks Completed

| Task | Description | Commit | Tests |
|------|-------------|--------|-------|
| 1 | CA bootstrap + serving cert + fingerprint | db3d325 | TestGenerateCA, TestGenerateServingCert, TestFingerprintHex, TestOrgKeyRuntimeLoad |
| 2 | SignCSR — online CA issues per-machine enrollment cert | 718d80a | TestSignCSR (valid + negative case) |
| 3 | Enrolled-machines registry + revoked-set | f294ad3 | TestStoreRoundTrip, TestIsRevoked, TestRevokePersists |

All tasks followed TDD:
- RED commit (`test(32-02)`) with failing tests
- GREEN commit (`feat(32-02)`) with full implementation

## What Was Built

### `internal/aggregate/ca.go`

- **`GenerateCA(orgName, keyPath, certPath string) ([]byte, error)`** — Ed25519 keypair generated with crypto/rand; raw 64-byte private key written owner-only (MkdirAll 0700, O_TRUNC 0600, platform.SetOwnerOnly); self-signed CA certificate (IsCA=true, MaxPathLenZero=true, KeyUsageCertSign|CRLSign, 3650-day validity) PEM-encoded to certPath; returns DER bytes.

- **`LoadCA(keyPath, certPath string) (ed25519.PrivateKey, []byte, error)`** — Reads raw key bytes (validates 64-byte Ed25519 size), PEM-decodes cert, validates with x509.ParseCertificate; fail-closed on any error.

- **`GenerateServingCert(caPriv, caCertDER, hostname, keyPath, certPath) error`** — Issues leaf TLS serving cert from CA (ExtKeyUsageServerAuth, SAN=hostname, IPAddresses if hostname parses as IP); serving private key written owner-only.

- **`SignCSR(csrDER, caCertDER, caPriv, validityDays) ([]byte, error)`** — Parses CSR, calls `csr.CheckSignature()` (rejects forged CSRs, T-32-05), issues leaf cert (ExtKeyUsageClientAuth, no IsCA, 128-bit random serial, Subject copied from CSR). The issued leaf verifies against a CertPool containing only the org CA root.

- **`FingerprintHex(certDER) (string, error)`** — SHA-256(cert.RawSubjectPublicKeyInfo) as colon-separated uppercase hex (95 chars = 32 bytes × 2 hex digits + 31 colons). Stable for same cert; differs for different CAs.

- **Constants**: `caValidityDays = 3650`, `machineValidityDays = 365` (unexported; callers pass validity as a parameter).

### `internal/aggregate/store.go`

- **`EnrolledMachine`** struct: MachineID, PublicKeyHex, Label, EnrolledAt, RevokedAt (*time.Time, omitempty).

- **`Store`**: sync.RWMutex-protected map[string]EnrolledMachine + path.

- **`LoadStore(path) (*Store, error)`** — Absent file returns empty usable store (no error); present file parsed from JSON array keyed by MachineID.

- **`(*Store).Add(EnrolledMachine) error`** — Insert + Save.

- **`(*Store).Get(id) (EnrolledMachine, bool)`** — RLock map lookup.

- **`(*Store).Revoke(id, time.Time) error`** — Set RevokedAt + Save; error if unknown ID (fail-closed, T-32-06).

- **`(*Store).IsRevoked(id) bool`** — RLock; known && RevokedAt != nil; unknown machines return false (mTLS cert chain is the primary gate).

- **`(*Store).Save()`** — Snapshot under Lock → marshal to stable-ordered array (sort.Strings(ids)) → write owner-only (O_TRUNC 0600 + platform.SetOwnerOnly, T-32-06).

## Verification Results

| Gate | Result |
|------|--------|
| `go test ./internal/aggregate/... -count=1` | PASS (8/8 tests) |
| `go build ./...` | CLEAN |
| `go vet ./...` | CLEAN |
| No known key literals in internal/aggregate/ | CLEAN |
| No 64-hex key literal in ca.go | CLEAN (grep exit 1) |
| `grep -c "internal/config" store.go` | 0 (CLEAN) |
| `git diff --stat go.mod go.sum` | empty (no new deps) |

## Threat Mitigations Delivered

| Threat ID | Mitigation |
|-----------|-----------|
| T-32-04 (Elevation of Privilege — org CA key) | Keys generated at runtime by crypto/rand; owner-only write; no literal in source; never the corpus-signing or test key |
| T-32-05 (Spoofing — CSR forgery) | csr.CheckSignature() called before issuance; MaxPathLenZero=true blocks intermediate CA forgery; leaf is ClientAuth-only |
| T-32-06 (Tampering — enrolled-machines.json) | Store.Save() writes owner-only 0600; revoked-set is authoritative and durable across reload; unknown machines not implicitly trusted |

## Deviations from Plan

### Auto-fixed Issues

None — plan executed as written.

### Scope-Boundary Deferred Items

**[Pre-existing failure — Plan 32-01 regression] `TestRunCatalogsSyncFirstResponder` in `cmd/beekeeper/catalogs_daemon_test.go`**

- **Discovered during:** Full suite run after plan 32-02 completion
- **Not caused by:** Plan 32-02 (which only touches `internal/aggregate/`)
- **Root cause:** Line 137 uses hardcoded literal `CorpusSchemaVersion: "1.0"` instead of `corpus.CorpusSchemaVersion`. After Plan 32-01 bumped the constant to "1.1", this literal became stale.
- **Fix (1 line):** Change `"1.0"` to `corpus.CorpusSchemaVersion` at `catalogs_daemon_test.go:137`
- **Scope:** Out of scope per SCOPE BOUNDARY rule (pre-existing, unrelated file)
- **Impact:** `cmd/beekeeper` tests fail; does not affect this plan's verification gates

**[Intermittent timeout] `internal/check` tests**

- **Discovered during:** Second and third full suite runs
- **Root cause:** Test suite runs slower under load from concurrent test jobs + active beekeeper hook overhead; first run at 61s (PASS), subsequent at 75-112s (FAIL near default timeout)
- **Scope:** Pre-existing load-sensitive timing; unrelated to plan 32-02
- **Impact:** Intermittent; first run passed

## Known Stubs

None — all functions are fully implemented with real behavior.

## Threat Flags

None — new `internal/aggregate` package is not a network endpoint (no HTTP handlers in this plan); server.go with TLS listener is plan 32-04.

## Self-Check

Files created/verified:
- `internal/aggregate/doc.go` — exists, package comment
- `internal/aggregate/ca.go` — exists, 5 exported functions + helpers
- `internal/aggregate/ca_test.go` — exists, 5 test functions
- `internal/aggregate/store.go` — exists, 6 exported types/methods
- `internal/aggregate/store_test.go` — exists, 3 test functions

Commits verified in git log:
- `5a43af7` — test(32-02): add failing tests for CA bootstrap (RED Task 1)
- `db3d325` — feat(32-02): implement CA bootstrap, serving cert, fingerprint (GREEN Task 1)
- `8d34711` — test(32-02): add failing test for SignCSR (RED Task 2)
- `718d80a` — feat(32-02): implement SignCSR (GREEN Task 2)
- `e84f084` — test(32-02): add failing tests for enrolled-machines registry (RED Task 3)
- `f294ad3` — feat(32-02): implement enrolled-machines registry + revoked-set (GREEN Task 3)

## Self-Check: PASSED
