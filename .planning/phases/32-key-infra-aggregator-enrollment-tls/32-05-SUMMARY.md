---
phase: 32-key-infra-aggregator-enrollment-tls
plan: "05"
subsystem: cli-surface
status: complete
tags: [enrollment, pki, cli, cobra, fingerprint-pin, tls, agentive]
requires: ["32-02", "32-03", "32-04"]
provides: ["beekeeper-aggregate-cmd", "beekeeper-enroll-cmd", "corpus.Enroll"]
affects: ["cmd/beekeeper/main.go", "internal/corpus"]
tech_stack:
  added: []
  patterns:
    - "fingerprint-pinned TLS enrollment (InsecureSkipVerify+VerifyPeerCertificate, T-32-17)"
    - "mandatory typed fingerprint confirmation (no skip path, T-32-15)"
    - "HMAC-SHA256(pub, hostname) machine ID derivation"
    - "Cobra subcommand pattern (mirrors newGatewayCmd)"
key_files:
  created:
    - internal/corpus/enroll_flow.go
    - internal/corpus/enroll_flow_test.go
    - cmd/beekeeper/aggregate.go
    - cmd/beekeeper/enroll.go
    - cmd/beekeeper/aggregate_test.go
  modified:
    - cmd/beekeeper/main.go
decisions:
  - "buildEnrollmentTLSConfig uses InsecureSkipVerify=true ONLY paired with VerifyPeerCertificate callback (Pitfall 1 guard)"
  - "EnrollConfig takes explicit path fields (not StateDir) — CLI resolves StateDir, corpus package stays I/O-pure on paths"
  - "aggregate serve uses VerifyClientCertIfGiven (not RequireAndVerifyClientCert) so unauthenticated pre-enrollment GET /api/v1/ca.crt works; requireClientCert middleware gates protected routes"
  - "Machine ID derived as hex(HMAC-SHA256(enrollmentPublicKeyBytes, hostname)) — stable per machine, distinct from corpus-signing key identity"
  - "newEnrollCmd added to main.go AddCommand in same commit as enroll.go (build requires both)"
metrics:
  duration: "14m"
  completed: "2026-07-01"
  tasks_completed: 3
  files_created: 5
  files_modified: 1
requirements_satisfied: [AGG-01]
---

# Phase 32 Plan 05: CLI Surface (aggregate + enroll) Summary

**One-liner:** Fingerprint-pinned enrollment CLI with mandatory typed confirmation wired to the plan-32-04 aggregator and plan-32-03 key infrastructure.

## What Was Built

This plan delivers the user-visible surface for the phase-32 PKI trust establishment: the `beekeeper aggregate` command family (init/serve/revoke) and `beekeeper enroll`, completing AGG-01.

### Task 1: Machine-side enrollment flow (internal/corpus/enroll_flow.go)

`EnrollConfig` and `Enroll(ctx, cfg)` implement the six-step machine enrollment flow:
1. `LoadOrCreateEnrollmentKey` — reuses the plan-32-03 primitive at a distinct path
2. GET `/api/v1/ca.crt` via `buildEnrollmentTLSConfig` (fingerprint-pinned; `InsecureSkipVerify=true` paired with `VerifyPeerCertificate`)
3. Display fetched CA fingerprint; require typed confirmation from `cfg.Stdin` — no skip path
4. Derive `machineID = hex(HMAC-SHA256(enrollmentPublicKeyBytes, hostname))`; call `GenerateCSR`
5. POST `/api/v1/enroll` with `Authorization: Bearer <token>` and JSON `{csr_pem, machine_id}`
6. Write org CA cert + enrollment cert owner-only (0600)

`buildEnrollmentTLSConfig` is the ONLY location in corpus/aggregate non-test files where `InsecureSkipVerify=true` appears, and it is always paired with the `VerifyPeerCertificate` fingerprint callback (T-32-17).

### Task 2: beekeeper aggregate Cobra command (cmd/beekeeper/aggregate.go)

Mirrors `newGatewayCmd()` pattern (main.go:1386):
- `aggregate init`: `--org` (required), `--hostname` (default localhost); calls `aggregate.GenerateCA` + `aggregate.GenerateServingCert` + prints fingerprint; refuses to overwrite existing `ca.key`
- `aggregate serve`: `--listen` flag ONLY (NO `--no-tls`); resolves config + StateDir defaults; calls `aggregate.Start`; Long help explicitly states no plaintext mode
- `aggregate revoke <machine-id>`: `LoadStore` + `Store.Revoke` + confirmation print

### Task 3: beekeeper enroll + flag-absence guards (cmd/beekeeper/enroll.go + aggregate_test.go)

`newEnrollCmd` wires `--aggregator`, `--ca-fingerprint`, `--token` (all `MarkFlagRequired`); resolves corpus path defaults from StateDir with Push config override; delegates to `corpus.Enroll`.

Flag-absence guard tests (`aggregate_test.go`):
- `TestNoNoTLSFlag`: `aggregate serve` has NO `--no-tls`, `--insecure`, `--plaintext` flags (AGG-02, T-32-16)
- `TestEnrollNoSkipVerificationFlag`: `enroll` has NO `--skip-verification`, `--no-confirm`, `--insecure` flags (T-32-15)
- `TestAggregateAndEnrollRegistered`: both commands + 3 aggregate subcommands on root (AGG-01)
- `TestEnrollRequiredFlags`: missing required flag → error
- `TestAggregateInitRequiresOrg`: `--org` is required

## Verification Results

```
go build ./...                                    PASS
go vet ./...                                      PASS
go test ./internal/corpus/ -run 'TestBuildEnrollmentTLSConfig|TestEnrollFingerprintMismatch|TestEnrollConfirmationRequired'  PASS (4 tests)
go test ./cmd/beekeeper/ -run 'TestNoNoTLSFlag|TestEnrollNoSkipVerificationFlag|TestAggregateAndEnrollRegistered|TestEnrollRequiredFlags'  PASS (5 tests)
go test ./...                                     PASS (27 packages)
git diff --stat go.mod go.sum                     empty (zero new dependencies)
aggregate serve --help                            exits 0
aggregate init --help                             exits 0
enroll --help                                     exits 0
```

## Threat Mitigations Delivered

| Threat ID | Mitigation |
|-----------|------------|
| T-32-15 (MITM first-contact) | `buildEnrollmentTLSConfig` VerifyPeerCertificate callback + mandatory typed confirmation; no `--skip-verification` flag; `TestEnrollFingerprintMismatchAborts` + `TestEnrollConfirmationRequired` assert both paths fail-closed |
| T-32-16 (accidental plaintext serve) | `aggregate serve` has NO `--no-tls`/`--insecure` flag; `TestNoNoTLSFlag` asserts absence; Long help explicitly states no plaintext mode |
| T-32-17 (InsecureSkipVerify misuse) | `InsecureSkipVerify=true` exists ONLY in `buildEnrollmentTLSConfig` paired with `VerifyPeerCertificate`; grep confirms it appears nowhere else in corpus or aggregate non-test files |

## Deviations from Plan

### Auto-fixed: newEnrollCmd and main.go in single build unit

The plan specifies Task 2 adds `newAggregateCmd()` to main.go and Task 3 adds `newEnrollCmd()`. Since Go requires both to be defined before the binary compiles, `newEnrollCmd()` was temporarily omitted from main.go during Task 2's commit and added atomically with `enroll.go` in Task 3's commit. This does not change the delivered surface — both commands appear in the final binary.

None — plan executed as written within the constraint above.

## Known Stubs

None. All code paths are wired:
- `aggregate init` calls live `aggregate.GenerateCA` + `aggregate.GenerateServingCert`
- `aggregate serve` calls live `aggregate.Start`
- `aggregate revoke` calls live `aggregate.LoadStore` + `Store.Revoke`
- `enroll` calls live `corpus.Enroll`

## Self-Check: PASSED

| Item | Status |
|------|--------|
| internal/corpus/enroll_flow.go | FOUND |
| internal/corpus/enroll_flow_test.go | FOUND |
| cmd/beekeeper/aggregate.go | FOUND |
| cmd/beekeeper/enroll.go | FOUND |
| cmd/beekeeper/aggregate_test.go | FOUND |
| commit cf56ada (test RED) | FOUND |
| commit 9e9386d (feat enroll_flow) | FOUND |
| commit d6d9d24 (feat aggregate.go) | FOUND |
| commit 424f147 (feat enroll.go + tests) | FOUND |
| go test ./... | PASS (27 packages) |
| go.mod unchanged | CONFIRMED |
