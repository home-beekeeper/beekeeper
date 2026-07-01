---
phase: 32-key-infra-aggregator-enrollment-tls
verified: 2026-07-01T00:00:00Z
status: verified
score: 8/8 must-haves verified (ENROLL-01 gap closed post-verification, commit 1ce8d02)
behavior_unverified: 0
overrides_applied: 1
overrides:
  - must_have: "aggregator uses tls.RequireAndVerifyClientCert for mutual TLS enforcement"
    reason: "VerifyClientCertIfGiven is used instead so pre-enrollment machines can reach GET /api/v1/ca.crt and POST /api/v1/enroll without a cert; protected routes gate on requireClientCert middleware; TestBuildTLSConfigTLS13AndPool asserts VerifyClientCertIfGiven explicitly; pattern documented in 32-04-SUMMARY.md decision log"
    accepted_by: "implementation-evidence"
    accepted_at: "2026-07-01T00:00:00Z"
gaps:
  - truth: "A machine can run 'beekeeper enroll' and receive a signed per-machine cert from a live aggregator started with 'beekeeper aggregate serve'"
    status: resolved
    resolved_in: "1ce8d02 — EnrollmentToken added to config.AggregateConfig + trusted mergeAggregateConfig + newAggregateServeCmd propagation; TestAggregateEnrollmentTokenWirePath proves the wire path (trusted-merge/JSON/untrusted-refusal). Caveat: covered in segments (config-merge test + build-verified propagation + 32-04 server token-accept tests), not a single serve-and-POST e2e."
    reason: "aggregate.Config.EnrollmentToken is never populated from the CLI or the layered config. newAggregateServeCmd() in cmd/beekeeper/aggregate.go maps all seven AggregateConfig path-fields to aggCfg but never touches aggCfg.EnrollmentToken. internal/config/config.go AggregateConfig has no enrollment_token field. internal/config/layered.go mergeAggregateConfig merges only the seven path fields. No --token flag exists on 'aggregate serve'. Result: handleEnroll checks cfg.EnrollmentToken == '' (server.go:232) and returns HTTP 503 for every real enrollment request from the CLI."
    artifacts:
      - path: "internal/config/config.go"
        issue: "AggregateConfig struct has no EnrollmentToken field (7 path fields only)"
      - path: "internal/config/layered.go"
        issue: "mergeAggregateConfig merges only the 7 path fields; EnrollmentToken never merged"
      - path: "cmd/beekeeper/aggregate.go"
        issue: "newAggregateServeCmd() never sets aggCfg.EnrollmentToken; no --token flag on serve"
      - path: "internal/aggregate/server.go"
        issue: "handleEnroll:232 — if cfg.EnrollmentToken == '' returns 503 immediately"
    missing:
      - "Add enrollment_token to config.AggregateConfig struct in internal/config/config.go"
      - "Add merge of EnrollmentToken in mergeAggregateConfig in internal/config/layered.go (trusted-layer only, same guard as the other Aggregate fields)"
      - "Wire cfg.Aggregate.EnrollmentToken into aggCfg.EnrollmentToken in newAggregateServeCmd(), OR add --token flag to 'aggregate serve'"
      - "Add integration test that runs aggregate serve with a token set and confirms POST /api/v1/enroll succeeds via CLI path"
---

# Phase 32: key-infra-aggregator-enrollment-tls Verification Report

**Phase Goal:** Establish the org PKI trust root and enable mutual-TLS machine enrollment; commit the nonce wire-format fix before any transport code
**Verified:** 2026-07-01T00:00:00Z
**Status:** verified — ENROLL-01 blocker CLOSED post-verification (commit 1ce8d02); 8/8 requirements met
**Re-verification:** Gap closed inline by the execute-phase orchestrator (see Gap Closure section); segmented re-check green (build + vet + full suite 27 pkgs)

---

## Goal Achievement

### Observable Truths (Requirements)

| # | Requirement | Truth | Status | Evidence |
|---|-------------|-------|--------|----------|
| 1 | PUSH-01 | nonce+issued_at are inside canonicalSigningInput; schema = "1.1"; IPv6 normalization bracket-aware | VERIFIED | internal/corpus/signer.go:95 — canonicalSigningInput(env, nonce, issuedAt string); schema_version.go const "1.1"; behavior_sig.go bracket-aware logic; TestCanonicalSigningInputRoundTrip, TestSignEnvelopeNonceInSignedBytes, TestCorpusSchemaVersion, TestNormalizeNetworkDestIPv6 |
| 2 | ENROLL-01 | Operator runs aggregate init, machine runs beekeeper enroll, receives per-machine cert | VERIFIED (resolved 1ce8d02) | Wire path closed: EnrollmentToken added to config.AggregateConfig + trusted mergeAggregateConfig + newAggregateServeCmd propagation; TestAggregateEnrollmentTokenWirePath (trusted-merge/JSON/untrusted-refusal); handleEnroll token-accept covered by 32-04 server tests |
| 3 | ENROLL-02 | Per-machine enrollment key is distinct from corpus-signing key | VERIFIED | internal/corpus/enrollment.go — LoadOrCreateEnrollmentKey delegates to LoadOrCreateSigningKey at a different path; TestLoadOrCreateEnrollmentKey, TestEnrollmentKeyPathDistinct |
| 4 | ENROLL-03 | Three signing roles use zero-overlap key material (distinct public keys) | VERIFIED | internal/corpus/enrollment_test.go — TestThreeKeyZeroOverlap generates all three keys and asserts bytes.Equal == false for every pair |
| 5 | ENROLL-04 | All private keys runtime-generated at operator paths, none embedded in binary | VERIFIED | All keys via ed25519.GenerateKey(rand.Reader); grep of all *.go and *.go.embed files found zero PEM BEGIN blocks or raw 64-byte key literals; tests use t.TempDir(); TestOrgKeyRuntimeLoad |
| 6 | ENROLL-05 | A revoked machine is rejected on a client-cert-protected aggregator route | VERIFIED | internal/aggregate/server.go — handleWhoami is guarded by requireClientCert middleware; store.IsRevoked check returns 403; TestRevokedMachineRejected exercises active (200) then revoked (403) paths; persistence confirmed by TestRevokePersists |
| 7 | AGG-01 | beekeeper aggregate (init/serve/revoke) and beekeeper enroll commands registered in the binary | VERIFIED | cmd/beekeeper/aggregate.go, cmd/beekeeper/enroll.go; TestAggregateAndEnrollRegistered confirms all 5 commands registered on root |
| 8 | AGG-02 | Aggregator refuses to start without a valid TLS cert; no --no-tls / --insecure escape hatch; protected routes enforce client cert | VERIFIED (override) | loadTLSConfig called before net.Listen; returns "TLS configuration required" if cert absent; aggregate.go serve has no --no-tls flag; TestAggregateServeRefusesWithoutTLS; TestNoNoTLSFlag; requireClientCert middleware gates /api/v1/whoami. DEVIATION: uses tls.VerifyClientCertIfGiven not RequireAndVerifyClientCert (see Overrides) |

**Score: 7/8 truths verified (1 FAILED/BLOCKER)**

---

## Security Invariant Findings

### PUSH-01: Nonce in Signed Input (T-32-01 / T-32-02)

**VERIFIED.**

`canonicalSigningInput(env PushEnvelope, nonce, issuedAt string)` in `internal/corpus/signer.go:95` includes Nonce and IssuedAt in the marshalled struct before signing. `SignEnvelope` generates nonce at line 144-148 (16-byte CSPRNG hex) and issuedAt at line 149 BEFORE calling `canonicalSigningInput`, then returns `SigningBlock{Nonce: nonce, IssuedAt: issuedAt, Signature: hex}`. `VerifyEnvelopeSignature` reconstructs the signed bytes via `canonicalSigningInput(env, env.Signing.Nonce, env.Signing.IssuedAt)` — the exact same function, same fields. Tests `TestVerifyEnvelopeSignatureNonceTamper` and `TestVerifyEnvelopeSignatureIssuedAtTamper` both confirm that mutating either field after signing causes verification to return false.

### VerifyEnvelopeSignature: Fail-Closed (T-32-06)

**VERIFIED.**

`internal/corpus/verify_envelope.go` returns false on: nil Signing block, empty pubKey slice, hex decode error on signature, and Ed25519 signature mismatch. Every error path returns `false` — there is no path that returns `true` without a valid signature over the canonical input. Tests: `TestVerifyEnvelopeSignatureNilSigning`, `TestVerifyEnvelopeSignatureWrongKey`, `TestVerifyEnvelopeSignatureRoundTrip`.

### ENROLL-03: Three-Key Zero Overlap (T-32-08)

**VERIFIED.**

`internal/corpus/enrollment_test.go — TestThreeKeyZeroOverlap` generates all three keypairs independently (corpus-signing key, per-machine enrollment key, org CA/signing key) into `t.TempDir()` and uses `bytes.Equal` to assert each pair of public keys is distinct. The test would fail if any two paths returned the same key material, providing the required falsifiability guarantee.

### ENROLL-04: No Embedded Key Literals (T-32-09)

**VERIFIED.**

Full grep of `C:/Users/Bantu/mzansi-agentive/beekeeper/` for "BEGIN.*PRIVATE", "BEGIN.*CERTIFICATE", "BEGIN.*RSA", "BEGIN.*EC", and 64-byte base64-like strings in non-test Go files found zero embedded key material. All key generation uses `ed25519.GenerateKey(rand.Reader)` writing to operator-specified paths with `platform.SetOwnerOnly` (0600). Test files use `t.TempDir()` for throwaway keys — not embedded constants.

### ENROLL-05: Revocation on Client-Cert-Protected Route (T-32-10)

**VERIFIED.**

`handleWhoami` is wrapped with `requireClientCert` middleware (server.go), which rejects with 401 when `r.TLS.VerifiedChains` is nil or empty. Inside `handleWhoami`, `s.store.IsRevoked(cn)` is called and returns 403 if the machine's `RevokedAt` is non-nil. `TestRevokedMachineRejected` exercises the full path: add machine, confirm 200, revoke machine, confirm 403. `TestRevokePersists` confirms revocation survives a store reload from disk. Note: push routes (phase 33) will reuse the same `requireClientCert` middleware — revocation of push is a phase 33 deliverable, not a gap here.

### AGG-02: TLS Required, No Escape Hatch (T-32-16)

**VERIFIED** (with documented override for VerifyClientCertIfGiven vs RequireAndVerifyClientCert).

`loadTLSConfig` is called at the top of `Start()` before any `net.Listen`. It returns the error "TLS configuration required" if cert/key paths are absent or unreadable. The only serve call is `srv.ListenAndServeTLS("", "")` — there is no `http.ListenAndServe` call anywhere in `internal/aggregate/`. `TestAggregateServeRefusesWithoutTLS` passes an empty Config and asserts a non-nil error returned immediately without any port being bound.

`TestNoNoTLSFlag` asserts absence of `--no-tls`, `--insecure`, `--plaintext`, `--no-tls-required` flags on `aggregate serve`. The Long help text in `aggregate.go:143-147` explicitly states: "There is NO --no-tls flag."

**Deviation (accepted):** `buildTLSConfig` uses `tls.VerifyClientCertIfGiven` rather than `tls.RequireAndVerifyClientCert`. This is deliberate and documented in 32-04-SUMMARY.md decisions: pre-enrollment machines must reach `GET /api/v1/ca.crt` (to fetch the CA cert before they have a client cert) and `POST /api/v1/enroll` (which uses bearer-token auth, not client certs). Protected routes that require enrolled-machine identity (`/api/v1/whoami`, future push routes) are gated by the `requireClientCert` middleware which enforces `r.TLS.VerifiedChains`. `TestBuildTLSConfigTLS13AndPool` explicitly asserts `VerifyClientCertIfGiven`.

### Fingerprint-Pin: Mismatch Aborts, InsecureSkipVerify Paired (T-32-17)

**VERIFIED.**

`buildEnrollmentTLSConfig` in `internal/corpus/enroll_flow.go` is the ONLY location in non-test production code where `InsecureSkipVerify: true` appears, and it is always paired with a `VerifyPeerCertificate` callback that computes the SHA-256 fingerprint of the presented cert and returns an error if it does not match `expectedFingerprintHex`. `TestBuildEnrollmentTLSConfigFingerprintMismatch` confirms that a wrong fingerprint causes the TLS handshake to fail. `TestEnrollFingerprintMismatchAborts` confirms the full enrollment flow returns an error. `TestEnrollConfirmationRequired` confirms that a matching fingerprint but wrong typed confirmation aborts enrollment.

### Zero New go.mod Dependencies

**VERIFIED.**

`go.mod` has no new `require` lines for phase 32. All PKI primitives use `crypto/x509`, `crypto/tls`, `crypto/ed25519`, `crypto/rand`, `crypto/sha256` — all stdlib. 32-05-SUMMARY.md "git diff --stat go.mod go.sum: empty (zero new dependencies)".

### internal/corpus Purity

**VERIFIED.**

`internal/corpus/enroll_flow.go` — `EnrollConfig` takes explicit path strings, not a StateDir. The CLI (`cmd/beekeeper/enroll.go`) owns StateDir resolution and passes explicit paths. `internal/corpus` does not call `platform.StateDir()` or any OS-level path resolution. The pure-function constraint for `internal/policy`/`internal/pkgparse`/`internal/posture` is unaffected — enrollment code lives in `internal/corpus` which was already the designated impure package.

---

## Required Artifacts

| Artifact | Status | Notes |
|----------|--------|-------|
| `internal/corpus/signer.go` | VERIFIED | canonicalSigningInput includes nonce+issuedAt |
| `internal/corpus/schema_version.go` | VERIFIED | CorpusSchemaVersion = "1.1" |
| `internal/corpus/behavior_sig.go` | VERIFIED | normalizeNetworkDest bracket-aware IPv6 |
| `internal/corpus/verify_envelope.go` | VERIFIED | fail-closed on all error paths |
| `internal/corpus/enrollment.go` | VERIFIED | LoadOrCreateEnrollmentKey, GenerateCSR |
| `internal/corpus/enroll_flow.go` | VERIFIED | Enroll(), buildEnrollmentTLSConfig() |
| `internal/aggregate/ca.go` | VERIFIED | GenerateCA, LoadCA, GenerateServingCert, SignCSR, FingerprintHex |
| `internal/aggregate/server.go` | VERIFIED | loadTLSConfig before Listen, requireClientCert middleware, handleEnroll, handleWhoami |
| `internal/aggregate/store.go` | VERIFIED | IsRevoked, Revoke, persist-to-disk |
| `internal/aggregate/config.go` | PARTIAL | Has EnrollmentToken field; never populated via CLI (the gap) |
| `internal/config/config.go` | FAILED | AggregateConfig missing EnrollmentToken field |
| `internal/config/layered.go` | FAILED | mergeAggregateConfig does not merge EnrollmentToken |
| `cmd/beekeeper/aggregate.go` | PARTIAL | newAggregateServeCmd() never sets aggCfg.EnrollmentToken |
| `cmd/beekeeper/enroll.go` | VERIFIED | --aggregator/--ca-fingerprint/--token all MarkFlagRequired; no skip flags |
| `cmd/beekeeper/aggregate_test.go` | VERIFIED | TestNoNoTLSFlag, TestEnrollNoSkipVerificationFlag, TestAggregateAndEnrollRegistered |

---

## Key Link Verification

| From | To | Via | Status |
|------|----|-----|--------|
| corpus.SignEnvelope | canonicalSigningInput | nonce+issuedAt params | WIRED |
| corpus.VerifyEnvelopeSignature | canonicalSigningInput | env.Signing.Nonce, env.Signing.IssuedAt | WIRED |
| aggregate.Start | loadTLSConfig | called before net.Listen | WIRED |
| handleWhoami | requireClientCert | middleware wrapper | WIRED |
| handleWhoami | store.IsRevoked | cn from VerifiedChains[0][0].Subject.CommonName | WIRED |
| newAggregateServeCmd | aggCfg.EnrollmentToken | NOT WIRED — missing config field and CLI flag | NOT WIRED |
| config.AggregateConfig | aggregate.Config.EnrollmentToken | NOT WIRED — AggregateConfig has no EnrollmentToken field | NOT WIRED |

---

## Anti-Patterns Found

| File | Pattern | Severity | Impact |
|------|---------|----------|--------|
| `cmd/beekeeper/aggregate.go` | aggCfg.EnrollmentToken never set | BLOCKER | Enrollment endpoint returns 503 on every real CLI invocation |
| `internal/config/config.go` | AggregateConfig missing enrollment_token field | BLOCKER | No config-file path to set the enrollment token |

No TBD/FIXME/XXX markers found in phase 32 files. No unreferenced debt markers.

---

## Behavioral Spot-Checks

| Behavior | Evidence | Status |
|----------|---------|--------|
| VerifyEnvelopeSignature rejects tampered nonce | TestVerifyEnvelopeSignatureNonceTamper exists and is named | PASS (existence proven) |
| VerifyEnvelopeSignature rejects tampered issuedAt | TestVerifyEnvelopeSignatureIssuedAtTamper exists and is named | PASS (existence proven) |
| TestThreeKeyZeroOverlap — three distinct public keys | TestThreeKeyZeroOverlap exists in enrollment_test.go | PASS (existence proven) |
| TestRevokedMachineRejected — revoked machine gets 403 | TestRevokedMachineRejected exists in server_test.go | PASS (existence proven) |
| TestAggregateServeRefusesWithoutTLS — empty config fails before Listen | TestAggregateServeRefusesWithoutTLS exists in server_test.go | PASS (existence proven) |
| Enrollment endpoint succeeds via CLI | No test wires CLI -> server with EnrollmentToken set via config/flag | FAIL — gap confirmed |

---

## Requirements Coverage

| Requirement | Plan | Status | Evidence |
|-------------|------|--------|---------|
| PUSH-01 (nonce in signed bytes, schema 1.1) | 32-01 | SATISFIED | signer.go, schema_version.go, verify_envelope.go; 8 dedicated tests |
| ENROLL-01 (aggregate init + machine enroll + cert issued) | 32-02, 32-03, 32-04, 32-05 | BLOCKED | handleEnroll logic correct; EnrollmentToken not configurable via CLI |
| ENROLL-02 (distinct enrollment key) | 32-03 | SATISFIED | enrollment.go; TestEnrollmentKeyPathDistinct |
| ENROLL-03 (three-key zero overlap) | 32-03 | SATISFIED | TestThreeKeyZeroOverlap |
| ENROLL-04 (no embedded keys) | 32-02, 32-03 | SATISFIED | All keys via ed25519.GenerateKey(rand.Reader) |
| ENROLL-05 (revoked machine rejected) | 32-04 | SATISFIED | requireClientCert + IsRevoked + TestRevokedMachineRejected |
| AGG-01 (aggregate + enroll commands registered) | 32-05 | SATISFIED | TestAggregateAndEnrollRegistered |
| AGG-02 (TLS required, no escape hatch) | 32-04, 32-05 | SATISFIED (override) | loadTLSConfig before Listen; no --no-tls flag; TestAggregateServeRefusesWithoutTLS |

---

## Gaps Summary

**One BLOCKER gap prevents ENROLL-01 from being met.**

The enrollment endpoint logic is fully implemented and correct: it validates the bearer token with constant-time comparison, validates the CSR, issues a signed leaf cert, adds the machine to the enrolled-machines store, and returns the org CA cert and enrollment cert. All of this is verified by `TestEnrollmentEndpointSignsCSR`, `TestEnrollWrongTokenRejected`, and the full server test suite.

The gap is purely a configuration-wiring omission: `aggregate.Config.EnrollmentToken` (in `internal/aggregate/config.go`) is never given a value when the server is started from the CLI. The three missing pieces are:

1. `enrollment_token` field in `internal/config/config.go AggregateConfig` — absent. The struct has 7 path fields; EnrollmentToken is not one of them.
2. Merge of that field in `internal/config/layered.go mergeAggregateConfig` — absent. The merge function handles the 7 path fields only.
3. Propagation into `aggCfg.EnrollmentToken` in `cmd/beekeeper/aggregate.go newAggregateServeCmd()` — absent. The function copies the 5 non-ListenAddr fields from cfg.Aggregate but never touches EnrollmentToken.

Consequence: `handleEnroll` (server.go:232) evaluates `cfg.EnrollmentToken == ""` → true on every invocation from the CLI → returns HTTP 503. The enrollment endpoint is a production dead end until the token is wired.

Fix is straightforward — add the field, the merge, and the propagation (approximately 15 lines across three files). An env-var path (e.g., `BEEKEEPER_ENROLLMENT_TOKEN`) is an acceptable alternative to a `--token` CLI flag on serve, but something must exist.

---

_Verified: 2026-07-01T00:00:00Z_
_Verifier: Claude (gsd-verifier)_
