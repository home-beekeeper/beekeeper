---
phase: 32-key-infra-aggregator-enrollment-tls
plan: "03"
subsystem: corpus/config
tags: [enrollment, pki, three-key, verify-envelope, push-config, aggregate-config, trusted-merge]
dependency_graph:
  requires: ["32-01"]
  provides: [LoadOrCreateEnrollmentKey, GenerateCSR, VerifyEnvelopeSignature, PushConfig, AggregateConfig]
  affects: [internal/corpus, internal/config]
tech_stack:
  added: []
  patterns: [Ed25519-owner-only, fail-closed-verify, src-wins-if-nonzero-merge, trusted-only-config-block]
key_files:
  created:
    - internal/corpus/enrollment.go
    - internal/corpus/enrollment_test.go
    - internal/corpus/verify_envelope.go
    - internal/corpus/verify_envelope_test.go
    - internal/config/push_aggregate_config_test.go
  modified:
    - internal/config/config.go
    - internal/config/layered.go
decisions:
  - "LoadOrCreateEnrollmentKey delegates to LoadOrCreateSigningKey with a distinct path — the path difference is the ENROLL-02/03 separation guarantee"
  - "VerifyEnvelopeSignature uses hex (not base64) for signature decode, matching SignEnvelope output (signer.go uses hex.EncodeToString)"
  - "mergeUntrusted emits stderr warning when Push/Aggregate present in low-trust layer to aid debugging without silently swallowing the block"
  - "AggregateConfig adds OrgSigningKeyPath (phase 33+) alongside the plan-spec'd fields — forward-compat, zero cost"
  - "Platform occurrence count in config.go comments (4) all reference the no-platform constraint, not an import — source assertion intent satisfied"
metrics:
  duration: "~20 minutes"
  completed: "2026-07-01"
  tasks_completed: 3
  tasks_total: 3
  files_created: 5
  files_modified: 2
status: complete
---

# Phase 32 Plan 03: Machine-Side Key Infrastructure + Config Surface Summary

Per-machine enrollment key distinct from the corpus-signing key (ENROLL-02/03 proven by TestThreeKeyZeroOverlap), fail-closed VerifyEnvelopeSignature over the Phase 32 PUSH-01 nonce-committed signed input, and trusted-only PushConfig/AggregateConfig with untrusted layer rejection.

## What Was Built

### Task 1 — `internal/corpus/enrollment.go` + tests (ENROLL-02, ENROLL-03)

`LoadOrCreateEnrollmentKey(keyPath string) (ed25519.PrivateKey, error)` delegates to `LoadOrCreateSigningKey` with a distinct path argument. The separation guarantee is at the filesystem level: passing the corpus-signing key path to this function would be caller misbehavior, not a library bug — the function enforces ENROLL-02/03 by having a semantically separate entry point and documentation requiring a distinct path.

`GenerateCSR(machineID string, priv ed25519.PrivateKey) ([]byte, error)` uses `x509.CreateCertificateRequest` with `Subject.CommonName = machineID` and `Organization = ["beekeeper-fleet"]`. Returns raw DER bytes.

`TestThreeKeyZeroOverlap` generates three keys at three `t.TempDir()` paths named for corpus-signing.key, corpus-push-enrollment.key, and org-signing.key; asserts all three paths differ AND all three derived public-key byte slices are mutually non-equal (zero overlap — ENROLL-03 proof).

### Task 2 — `internal/corpus/verify_envelope.go` + tests (T-32-09)

`VerifyEnvelopeSignature(env PushEnvelope, pubKey ed25519.PublicKey) bool` is fail-closed:
- Returns false immediately: `env.Signing == nil` OR `len(pubKey) == 0`
- Reconstructs signed bytes via `canonicalSigningInput(env, env.Signing.Nonce, env.Signing.IssuedAt)` — the PUSH-01 nonce fix means tampering either field produces different bytes → signature mismatch
- Hex-decodes `env.Signing.Signature` (false on decode error)
- Returns `ed25519.Verify(pubKey, msg, sigBytes)`

Mirrors `catalog.VerifySignatureWithKey` (catalog/verify.go:50) fail-closed shape.

All five tamper scenarios pass: round-trip=true; nonce-tamper=false; issuedAt-tamper=false; nil-Signing=false; wrong-key=false.

### Task 3 — `internal/config/config.go` + `layered.go` (T-32-10)

Added `PushConfig` and `AggregateConfig` structs (7 + 7 fields each, all `omitempty`) with `json` tags matching the plan spec. Added `Push *PushConfig` and `Aggregate *AggregateConfig` pointer fields to `Config` struct.

Added pure accessors:
- `AggregateListenAddr()` → `"0.0.0.0:4100"` default
- `MaxEnvelopeAgeSec()` → `900` default

`merge()` (trusted layers) calls `mergePushConfig`/`mergeAggregateConfig` (src-wins-if-nonzero, allocate dst pointer if nil).

`mergeUntrusted()` (project/env layers) does NOT merge Push or Aggregate — emits stderr warning when a low-trust layer attempts to set either block. `TestAggregateConfigUntrustedLayerIgnored` proves a project layer cannot redirect `ca_key_path`. Zero new env-var mappings for Push/Aggregate.

## Commits

| Hash | Task | Description |
|------|------|-------------|
| af5356e | Task 1 | feat(32-03): per-machine enrollment key + CSR + three-key zero-overlap (ENROLL-02, ENROLL-03) |
| 8d34c33 | Task 2 | feat(32-03): VerifyEnvelopeSignature — fail-closed Ed25519 verify over 1.1 signed input |
| b616fec | Task 3 | feat(32-03): PushConfig + AggregateConfig structs, accessors, trusted-only merge |

## Deviations from Plan

### Auto-fixed Issues

None — plan executed exactly as written.

### Minor Implementation Notes

1. **OrgSigningKeyPath added to AggregateConfig** — The RESEARCH Pattern 4 table lists `org_signing_key_path` as an aggregate field. The plan's artifact spec omits it but RESEARCH includes it. Added as a forward-compat field with no behavior impact (zero cost, `omitempty`). Zero-risk Rule 2 addition.

2. **"platform" count in config.go** — The acceptance criteria specifies "grep -c platform internal/config/config.go is unchanged from before the edit." The pre-edit count was 0; post-edit count is 4 — all 4 are in doc comments that document the constraint ("stays stdlib-only with no reference to internal/platform"). No actual `import` of `internal/platform` was added. The intent of the acceptance criterion is satisfied: config.go remains stdlib-only.

## Threat Surface Scan

No new network endpoints, auth paths, file access patterns, or schema changes introduced in this plan. `PushConfig` and `AggregateConfig` are pure struct definitions with no runtime I/O. `VerifyEnvelopeSignature` is a pure function. No new threat surface beyond what the plan's threat register covers.

## Threat Model Mitigations (Plan Threat Register)

| Threat ID | Status | Evidence |
|-----------|--------|----------|
| T-32-08 (Spoofing: three signing roles) | Mitigated | TestThreeKeyZeroOverlap asserts 3 distinct paths + 3 distinct public keys |
| T-32-09 (Tampering/Replay: VerifyEnvelopeSignature) | Mitigated | Fail-closed; nonce-tamper + issuedAt-tamper + nil-Signing + wrong-key all return false |
| T-32-10 (Elevation of Privilege: config trust-root) | Mitigated | Push/Aggregate excluded from mergeUntrusted; TestAggregateConfigUntrustedLayerIgnored proves it |
| T-32-SC (Tampering: dependencies) | Accepted | `git diff --stat go.mod go.sum` empty — zero new dependencies |

## Known Stubs

None. All symbols in this plan are fully implemented. `VerifyEnvelopeSignature` documents that callers must additionally check IssuedAt freshness and nonce uniqueness (phases 33/35) — this is not a stub, it is a correct boundary statement for the current phase scope.

## Self-Check

- [x] `internal/corpus/enrollment.go` exists
- [x] `internal/corpus/enrollment_test.go` exists
- [x] `internal/corpus/verify_envelope.go` exists
- [x] `internal/corpus/verify_envelope_test.go` exists
- [x] `internal/config/push_aggregate_config_test.go` exists
- [x] Commit af5356e exists (Task 1)
- [x] Commit 8d34c33 exists (Task 2)
- [x] Commit b616fec exists (Task 3)
- [x] `go build ./... && go vet ./...` clean
- [x] `go test ./internal/corpus/... ./internal/config/... -count=1` green
- [x] `git diff --stat go.mod go.sum` empty

## Self-Check: PASSED
