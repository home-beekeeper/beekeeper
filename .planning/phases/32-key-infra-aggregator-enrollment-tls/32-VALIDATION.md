---
phase: 32
slug: key-infra-aggregator-enrollment-tls
status: approved
nyquist_compliant: true
wave_0_complete: false
created: 2026-06-30
---

# Phase 32 — Validation Strategy

> Per-phase validation contract for feedback sampling during execution. Seeded from `32-RESEARCH.md` §Validation Architecture; the planner maps each behavior to concrete task IDs.

---

## Test Infrastructure

| Property | Value |
|----------|-------|
| **Framework** | `go test` (stdlib testing; table-driven + `testing/quick` for property checks) |
| **Config file** | none — Go toolchain, no install needed |
| **Quick run command** | `go test ./internal/corpus/... ./internal/aggregate/... ./internal/config/...` |
| **Full suite command** | `go build ./... && go vet ./... && go test ./...` |
| **Fuzz (where applicable)** | `go test -run=^$ -fuzz=Fuzz... -fuzztime=30s ./internal/corpus/...` (receive/ingest parsers land phases 33/35; phase 32 adds the canonical-input stability + schema-lock tests) |
| **Estimated runtime** | ~30 seconds (unit); fuzz on demand |

---

## Sampling Rate

- **After every task commit:** Run the quick run command for the touched package(s).
- **After every plan wave:** Run the full suite command.
- **Before `/gsd-verify-work`:** Full suite (`build` + `vet` + `test ./...`) must be green on linux + windows vet.
- **Max feedback latency:** 30 seconds.

---

## Per-Task Verification Map

> Task IDs/Plan/Wave assigned by the planner; this seeds the required secure behaviors → test mapping. Every row must end with an automated `go test` assertion.

| Behavior (observable) | Requirement | Threat Ref | Test Type | Automated Command | Status |
|-----------------------|-------------|-----------|-----------|-------------------|--------|
| `canonicalSigningInput` includes nonce + issued_at; an envelope with a swapped nonce/timestamp fails verification | PUSH-01 | replay | unit + property | `go test ./internal/corpus/ -run 'TestCanonicalSigningInput|TestVerifyEnvelopeReplay'` | ⬜ pending |
| `CorpusSchemaVersion` is `1.1`; `TestSchemaLockNxConsoleTrace` (SCHEMA-06) still passes after the bump | PUSH-01 | schema-drift | unit | `go test ./internal/corpus/ -run 'TestSchemaLock'` | ⬜ pending |
| `normalizeNetworkDest` leaves bare IPv6 (`::1`, `fe80::1`) intact; strips `[host]:port`; nx_console fixture hash unchanged | PUSH-01 (folded IPv6) | hash-bucket | unit | `go test ./internal/corpus/ -run 'TestBehaviorSigHash|TestNormalizeNetworkDest'` | ⬜ pending |
| Three keys live at distinct paths with distinct public-key bytes; corpus key is never used for push | ENROLL-02, ENROLL-03 | key-confusion | unit | `go test ./internal/corpus/ -run 'TestThreeKeyZeroOverlap'` | ⬜ pending |
| Aggregator org/CA key is loaded from a runtime path; absent in the repo; tests use a CI-generated throwaway key | ENROLL-04 | committed-key | unit | `go test ./internal/aggregate/ -run 'TestOrgKeyRuntimeLoad'` + `git ls-files \| grep -v test` clean | ⬜ pending |
| A machine generates a CSR; the aggregator (online CA) signs it; the leaf chains to the org root | ENROLL-01 | trust-anchor | unit/integration | `go test ./internal/aggregate/ -run 'TestEnrollIssuesCert'` | ⬜ pending |
| `enroll` pins the org CA by fingerprint with mandatory typed confirm; no `--skip-verification` flag exists | ENROLL-01, AGG-02 | TOFU-bypass | unit | `go test ./internal/aggregate/ -run 'TestEnrollFingerprintPin'` + flag-absence assertion | ⬜ pending |
| `aggregate serve` refuses to start without a TLS cert and never opens a plaintext listener; no `--no-tls` flag exists | AGG-02 | plaintext | unit/integration | `go test ./internal/aggregate/ -run 'TestServeRequiresTLS'` | ⬜ pending |
| mTLS: a client without a valid org-CA-issued cert is rejected; a valid enrolled client is accepted | AGG-02, ENROLL-01 | unauth-push | integration | `go test ./internal/aggregate/ -run 'TestMutualTLS'` | ⬜ pending |
| A revoked machine's cert is rejected after chain verification passes | ENROLL-05 | revoked-reuse | unit/integration | `go test ./internal/aggregate/ -run 'TestRevokedMachineRejected'` | ⬜ pending |

*Status: ⬜ pending · ✅ green · ❌ red · ⚠️ flaky*

---

## Wave 0 Requirements

- [ ] `internal/aggregate/` package scaffold + `*_test.go` files for the enrollment/TLS/revocation behaviors above (new package).
- [ ] `internal/corpus/verify_envelope.go` + `verify_envelope_test.go` (mirrors `catalog.VerifySignatureWithKey`).
- [ ] CI-generated throwaway org/CA key fixture helper (never committed) for the aggregate tests.

*Existing `internal/corpus` + `internal/catalog` test infrastructure covers the signer/schema/behavior-sig assertions.*

---

## Manual-Only Verifications

| Behavior | Requirement | Why Manual | Test Instructions |
|----------|-------------|------------|-------------------|
| End-to-end two-machine enrollment over real mTLS on separate hosts | ENROLL-01, AGG-02 | Needs two hosts + real network; CI covers loopback mTLS | Defer the cross-host proof to the Phase 36 two-machine E2E gate; phase 32 proves loopback mTLS in CI. |

*All other phase-32 behaviors have automated verification.*

---

## Validation Sign-Off

- [ ] All tasks have an `<automated>` `go test` verify or a Wave 0 dependency
- [ ] Sampling continuity: no 3 consecutive tasks without automated verify
- [ ] Wave 0 covers the new `internal/aggregate` package + `verify_envelope` stubs
- [ ] No watch-mode flags
- [ ] Feedback latency < 30s
- [ ] `nyquist_compliant: true` set in frontmatter (at plan finalization)

**Approval:** pending
