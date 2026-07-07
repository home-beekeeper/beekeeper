---
phase: 35-receive-side-actuator-durable-replay-verify-source-count-re-
plan: 02
subsystem: security
tags: [fuzz, parser, replay-defense, signing, freshness, ci, corpus, aggregate]

# Dependency graph
requires:
  - phase: 33-push-client-aggregator-ingestion-corroboration-action-hint-fuzz-gate
    provides: "internal/aggregate/push_parser.go (parsePushEnvelope) and push_parser_fuzz_test.go (FuzzParsePushEnvelope) as the literal bounds/fuzz templates; internal/aggregate/ingest_guards.go's signingBlockComplete/envelopeFresh as the guard logic to lift"
provides:
  - "corpus.ParseReceivedEnvelope: bounded, non-panicking raw-bytes receive-side envelope parser (decode + bounds only)"
  - "corpus.SigningBlockComplete / corpus.EnvelopeFresh: single canonical signing-completeness + freshness-window implementations shared by aggregator and receiver"
  - "FuzzParseReceivedEnvelope: release-gate fuzz target wired into ci.yml"
affects: [35-03..35-07 (receive-side actuator pipeline consuming ParseReceivedEnvelope/SigningBlockComplete/EnvelopeFresh), 36-end-to-end-two-machine-containment-proof]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "Single canonical guard functions in internal/corpus; internal/aggregate delegates via one-line wrappers rather than duplicating bodies"
    - "Bounded raw-bytes parser isolated in its own file for precise fuzz targeting, mirroring internal/aggregate/push_parser.go exactly (1MB body cap, IOC-domain cap, per-field length caps, decode+bounds only, never panics)"
    - "//go:build fuzz release-gate fuzz test wired into ci.yml as a new job appended to the release-gate needs list"

key-files:
  created:
    - internal/corpus/receive_guards.go
    - internal/corpus/receive_guards_test.go
    - internal/corpus/receive_parser.go
    - internal/corpus/receive_parser_test.go
    - internal/corpus/receive_parser_fuzz_test.go
  modified:
    - internal/aggregate/ingest_guards.go
    - .github/workflows/ci.yml

key-decisions:
  - "corpus.EnvelopeFresh is parameterized on (maxAgeSec, clockSkewSec) rather than hard-coded, since the receiver reads its bound from config.Config.MaxEnvelopeAgeSec() while the aggregator uses fixed package-local constants (maxPushEnvelopeAgeSec/pushEnvelopeClockSkewSec) — both callers now pass their own bound into the one canonical implementation"
  - "receive_parser.go declares its own package-local numeric bound constants (maxReceivedBody/maxReceivedIOCDomains/maxReceivedStringLen) rather than importing aggregate's constants, to avoid inverting the existing internal/aggregate -> internal/corpus dependency direction"
  - "ParseReceivedEnvelope does NOT check ActionHint — action_hint gating is a distinct actuator-pipeline step (plan 35-07), not the parser's job, matching the aggregator's parsePushEnvelope/handlePush split"
  - "Followed the plan's tdd=\"true\" flag for Task 2: RED commit (failing test, undefined ParseReceivedEnvelope) then GREEN commit (implementation), two separate commits"

patterns-established:
  - "Extend the '34-PATTERNS.md no-second-copy' discipline to signingBlockComplete/envelopeFresh: corpus.SigningBlockComplete/EnvelopeFresh are now the only implementations in the codebase"

requirements-completed: [SDEF-01]

# Metrics
duration: 15min
completed: 2026-07-07
status: complete
---

# Phase 35 Plan 02: Receive-Side Parser + Canonical Guards + Fuzz Gate Summary

**Lifted `signingBlockComplete`/`envelopeFresh` into `internal/corpus` as the single canonical guards, added a bounded fuzz-isolated `ParseReceivedEnvelope` mirroring the Phase 33 aggregator parser, and wired `FuzzParseReceivedEnvelope` into ci.yml as a release gate.**

## Performance

- **Duration:** ~15 min
- **Completed:** 2026-07-07
- **Tasks:** 3
- **Files modified:** 7 (5 created, 2 modified)

## Accomplishments

- `internal/corpus/receive_guards.go`: exported `SigningBlockComplete(sb *SigningBlock) bool` (verbatim AGG-03 completeness logic) and `EnvelopeFresh(issuedAtRFC3339 string, now time.Time, maxAgeSec, clockSkewSec int) bool` (parameterized freshness window, fail-closed on unparseable timestamp)
- `internal/aggregate/ingest_guards.go`'s `signingBlockComplete`/`envelopeFresh` now delegate to the corpus versions — no duplicated bodies remain; existing aggregate freshness/signing/nonce tests pass unchanged
- `internal/corpus/receive_parser.go`: `ParseReceivedEnvelope(r io.Reader) (PushEnvelope, error)` mirrors `aggregate.parsePushEnvelope` exactly — 1MB body cap, empty/invalid-JSON rejection, required `package_or_extension_id`, IOC-domain cap (50), per-field length cap (4096); decode + bounds only, no action_hint/signature/freshness/store/actuation work; every return path is `(env, nil)` or `(PushEnvelope{}, error)`, never panics
- TDD RED/GREEN followed for Task 2: `test(35-02)` commit with a failing build (undefined `ParseReceivedEnvelope`), then `feat(35-02)` commit with the implementation making all cases pass
- `internal/corpus/receive_parser_fuzz_test.go`: `FuzzParseReceivedEnvelope` (`//go:build fuzz`) seeded with a valid envelope, `{}`, empty bytes, a smuggled non-allowlisted `action_hint` case, and an oversized body; 20s seed-run green, no panic
- `.github/workflows/ci.yml`: new `fuzz-receive-push` job (verbatim structural mirror of `fuzz-push`, targeting `./internal/corpus/`) appended to the `release-gate` job's `needs:` list

## Task Commits

Each task was committed atomically:

1. **Task 1: Extract canonical SigningBlockComplete + EnvelopeFresh into internal/corpus** - `2d90691` (feat)
2. **Task 2: Bounded raw-bytes receive-side parser (TDD)** - `01ba4fb` (test, RED) + `ba2425c` (feat, GREEN)
3. **Task 3: Fuzz target + fuzz-receive-push CI release gate** - `85db463` (feat)

**Plan metadata:** (this commit, docs: complete plan)

## Files Created/Modified

- `internal/corpus/receive_guards.go` - `SigningBlockComplete`, `EnvelopeFresh` (canonical, parameterized)
- `internal/corpus/receive_guards_test.go` - freshness-window boundary tests + incomplete-signing-block cases
- `internal/corpus/receive_parser.go` - `ParseReceivedEnvelope` (bounded raw-bytes decode)
- `internal/corpus/receive_parser_test.go` - accept/reject table-driven cases mirroring the plan's `<behavior>` spec
- `internal/corpus/receive_parser_fuzz_test.go` - `FuzzParseReceivedEnvelope` release-gate fuzz target (`//go:build fuzz`)
- `internal/aggregate/ingest_guards.go` - `signingBlockComplete`/`envelopeFresh` now delegate to `corpus.SigningBlockComplete`/`corpus.EnvelopeFresh`
- `.github/workflows/ci.yml` - new `fuzz-receive-push` job + `release-gate` `needs:` list updated

## Decisions Made

- `corpus.EnvelopeFresh` takes `maxAgeSec`/`clockSkewSec` as parameters (not package constants) so the receiver's config-derived bound and the aggregator's fixed policy constant can share one implementation without either owning the other's policy value.
- `receive_parser.go`'s bound constants (`maxReceivedBody`/`maxReceivedIOCDomains`/`maxReceivedStringLen`) are package-local duplicates of the same numeric values as `aggregate`'s constants, not an import — `internal/aggregate` already imports `internal/corpus`; importing the reverse would create a cycle.
- `ParseReceivedEnvelope` deliberately does not gate on `ActionHint` — that check belongs to a later actuator-pipeline task (35-07), consistent with the aggregator's own parser/handler split (`parsePushEnvelope` decodes; `handlePush` gates).

## Deviations from Plan

None - plan executed exactly as written.

## Issues Encountered

None. `go build ./...`, `go vet ./...`, and `go test ./internal/corpus/... ./internal/aggregate/... -count=1` all green. A full `go test ./... -count=1` run was also kicked off as a final sanity check; no fuzz-corpus artifacts were left untracked under `internal/corpus/testdata/` after the seed-run.

## User Setup Required

None - no external service configuration required.

## Next Phase Readiness

- `corpus.ParseReceivedEnvelope`, `corpus.SigningBlockComplete`, and `corpus.EnvelopeFresh` are ready to be wired into the receive-side actuator pipeline (`ReceiveAndActuate`, later 35-0x plans) in the documented order: parse -> action_hint equality -> empty-hash guard -> signing-block-completeness -> signature verify -> freshness -> replay (via the Plan 35-01 `NonceStore`) -> act.
- `fuzz-receive-push` now gates release in `ci.yml`; a discovered panic in `ParseReceivedEnvelope` will block the tag.
- No second/third divergent copy of `signingBlockComplete`/`envelopeFresh` exists anywhere in the codebase (verified via grep).

## Self-Check: PASSED

- FOUND: internal/corpus/receive_guards.go
- FOUND: internal/corpus/receive_guards_test.go
- FOUND: internal/corpus/receive_parser.go
- FOUND: internal/corpus/receive_parser_test.go
- FOUND: internal/corpus/receive_parser_fuzz_test.go
- FOUND: 2d90691 (git log --oneline --all)
- FOUND: 01ba4fb (git log --oneline --all)
- FOUND: ba2425c (git log --oneline --all)
- FOUND: 85db463 (git log --oneline --all)

---
*Phase: 35-receive-side-actuator-durable-replay-verify-source-count-re-*
*Completed: 2026-07-07*
