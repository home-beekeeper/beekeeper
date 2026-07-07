---
phase: 35-receive-side-actuator-durable-replay-verify-source-count-re-
reviewed: 2026-07-07T16:38:24Z
depth: deep
files_reviewed: 33
files_reviewed_list:
  - .github/workflows/ci.yml
  - cmd/beekeeper/catalogs_daemon_test.go
  - cmd/beekeeper/fleet_actuate.go
  - cmd/beekeeper/fleet_actuate_test.go
  - cmd/beekeeper/main.go
  - internal/aggregate/ingest_guards.go
  - internal/corpus/nonce_store.go
  - internal/corpus/nonce_store_test.go
  - internal/corpus/receive_guards.go
  - internal/corpus/receive_guards_test.go
  - internal/corpus/receive_parser.go
  - internal/corpus/receive_parser_fuzz_test.go
  - internal/corpus/receive_parser_test.go
  - internal/corpus/sse_client.go
  - internal/corpus/sse_client_test.go
  - internal/corpus/signer.go
  - internal/corpus/verify_envelope.go
  - internal/gateway/gateway.go
  - internal/gateway/gateway_overlay_test.go
  - internal/ipc/proto.go
  - internal/ipc/proto_fuzz_test.go
  - internal/ipc/proto_test.go
  - internal/policy/corroboration.go
  - internal/policy/corroboration_test.go
  - internal/policy/engine.go
  - internal/scan/scanner.go
  - internal/scan/scanner_overlay_test.go
  - internal/sentry/darwin/daemon.go
  - internal/sentry/linux/daemon.go
  - internal/sentry/windows/daemon.go
  - internal/watch/crossref.go
  - internal/watch/crossref_scoped_test.go
  - internal/watch/handler.go
  - internal/watch/handler_overlay_test.go
findings:
  critical: 1
  warning: 4
  info: 3
  total: 8
status: issues_found
---

# Phase 35: Code Review Report

**Reviewed:** 2026-07-07T16:38:24Z
**Depth:** deep
**Files Reviewed:** 33
**Status:** issues_found

## Summary

Reviewed all source changes from `2ab84bd` through `HEAD` (plans 35-01 through 35-07): the durable
bbolt nonce store, the bounded receive-side envelope parser + canonical signing/freshness guards,
the pure `ConfidenceTierFromCount` extraction, the cross-platform `CmdWatchArm` IPC signal, the
ACT-01 scoped-scan filter, the overlay-consultation wiring on gateway/scan/watch, and the
`ReceiveAndActuate` capstone pipeline that wires all of it together.

The core security invariants specifically called out in the review brief hold up well:

- **Zero-mutation-on-reject** is genuinely enforced: every one of the seven rejection branches in
  `ReceiveAndActuate` (`cmd/beekeeper/fleet_actuate.go:151-234`) returns before any overlay write,
  quarantine move, or Sentry IPC call, and this is proven by a real (non-stub) bbolt restart test
  (`TestReceiveAndActuateSurvivesRestartRejectingReplay`).
- **`confidence_tier` is never trusted**: `ReceiveAndActuate` always re-derives the enforcement tier
  from `env.SourceCount` via `policy.ConfidenceTierFromCount`, proven by
  `TestReceiveAndActuateIgnoresAssertedConfidenceTier`. `internal/policy` stays import-clean (`go
  list -deps` shows no `bbolt`/`internal/corpus`/`internal/aggregate` leaking in).
- **`quarantine.Purge` is unreachable** from the fleet-push path — no call site exists, and a
  (weak — see WR-02) static test gate checks for it.
- **Fail-closed on verify/parse/store errors** is consistently implemented: `VerifyEnvelopeSignature`
  returns `false` on an empty key, `NonceStore == nil` and any `SeenThenAdd` error both reject rather
  than skip.

However, one finding is a genuine BLOCKER: the ACT-03 "watcher block" decision-merge change in
`internal/watch/handler.go` is scoped far more broadly than its own documentation and tests imply,
and will very likely cause `beekeeper watch` to destructively quarantine ordinary, non-malicious
extensions in production based on nothing more than a single routine OSV vulnerability disclosure.
Several other warnings cover a missing timeout on the newly-added hot receive-path scoped scan, a
fragile static "no purge" gate, a nonce-recorded-before-fallible-action ordering gap, and a
threshold-source inconsistency between the re-derived tier and every other enforcement surface.

## Critical Issues

### CR-01: ACT-03 watcher-block escalation is scoped far too broadly — will mass-quarantine benign extensions on a single routine vulnerability match

**File:** `internal/watch/handler.go:179-192`

**Issue:**

Plan 35-06 changed the watch surface's hit-detection from:

```go
// pre-35-06 (commit 98482b5 baseline)
hit := !catalogDecision.Allow || !ageDecision.Allow
```

to:

```go
// 35-06 (35fdf56)
hit := catalogDecision.Level != "allow" || !ageDecision.Allow
```

The stated intent (per the doc comment and 35-06-SUMMARY.md) is to make sure a **confirmed
malicious local-overlay entry** — which is always unsigned/warn-only per CTLG-07 — still triggers
containment on the watch surface, since that surface has no channel back to the agent to forward a
"warn" the way check/gateway do.

The problem: the condition is not scoped to the overlay source at all. It fires on **any** catalog
decision that reaches `"warn"`, from **any** source. `internal/catalog/osv.go:326` and
`internal/catalog/socket.go:384` both mark their matches `Signed: true`, and
`internal/policy/corroboration.go`'s escalation table (`corroborate()`, engine default thresholds
`WarnAt:1, BlockAt:2`) means a **single** OSV or Socket match — e.g., "this extension bundles a
dependency with a published CVE" — reaches `Level: "warn"` (with `Allow: true`) on its own. This is
an extremely common condition for any non-trivial real-world editor extension; it says nothing about
malicious intent (that's exactly why check/gateway only *warn* on it and let the agent proceed).

With this change, `beekeeper watch` will call `quarantine.Move` (handler.go:239) — physically
removing the extension directory from disk — the first time *any* freshly-installed extension has
so much as one OSV/Socket disclosure, with zero human-in-the-loop step and no distinction from the
local-overlay/fleet-confirmed case the change was designed for.

The test suite added alongside this change
(`internal/watch/handler_overlay_test.go: TestHandleNewExtensionOverlayHit`,
`TestHandleNewExtensionNoLocalOverlayUnchanged`) only exercises the local-overlay-present and
no-overlay-file cases — there is no test for a bumblebee/OSV/Socket-only single-source warn, so this
regression is not caught by the phase's own verification.

**Fix:** Scope the "any non-allow is containment-worthy" rule to the local-overlay source
specifically (the only source this surface has no other channel to react to), not to the catalog
decision as a whole, e.g.:

```go
hasOverlayHit := false
for _, m := range catalogDecision.CatalogMatches {
    if m.CatalogSource == "local-overlay" {
        hasOverlayHit = true
        break
    }
}
hit := catalogDecision.Level == "block" || hasOverlayHit || !ageDecision.Allow
```

Add a regression test asserting that a lone OSV- or Socket-sourced `"warn"` match (no overlay entry)
does **not** quarantine on the watch surface — mirroring the two existing overlay tests but for the
non-overlay warn case.

## Warnings

### WR-01: ACT-01 scoped scan has no bounded timeout on the new hot receive path — a hung scanner permanently stalls containment

**File:** `cmd/beekeeper/fleet_actuate.go:238-249`, `internal/corpus/sse_client.go:162-172`

**Issue:** `SSESubscribe` invokes `onEvent` synchronously from inside `scanSSEEvents`'s read loop,
and `onEvent` (wired in `cmd/beekeeper/main.go:226-228`) calls `ReceiveAndActuate` synchronously.
`ReceiveAndActuate`'s enforce-tier branch calls `deps.crossReference()(ctx, ...)` — production
default `watch.CrossReference`, which shells out to `pollen`/`bumblebee scan`
(`internal/watch/crossref.go:109-130`) and blocks on `for line := range ch` until the subprocess's
stdout pipe closes. The only context passed through is the daemon's own long-lived `ctx`, which is
cancelled solely on process shutdown (Ctrl+C) — there is no per-call timeout (contrast with
`fleetIPCTimeout` for the Sentry IPC call, or the `3*time.Second` `netCtx` used elsewhere for
network calls in `handler.go`/`scanner.go`).

If the external inventory scanner ever hangs (slow/stalled disk, a hung child process, an
adversarial or buggy `pollen`/`bumblebee` binary resolved from `PATH`), the entire SSE receive loop
stalls indefinitely: no further envelopes are parsed, verified, nonce-checked, or acted on, and
there is no log line indicating the daemon is stuck — this is a silent, total halt of the fleet-push
containment loop until a manual restart, which is a materially worse outcome than "fail closed on
this one envelope."

**Fix:** Wrap the `deps.crossReference()` call in a bounded child context (e.g., 30-60s), and treat
a context-deadline error from the scan the same way `scanErr != nil` is already handled (logged,
reject this envelope, but let the loop continue processing the next one).

### WR-02: The "no quarantine.Purge reference" gate is a naive substring match, trivially bypassable

**File:** `cmd/beekeeper/fleet_actuate_test.go:400-408`

**Issue:** `TestFleetActuateSourceHasNoPurgeReference` enforces the T-35-75 "purge is never
fleet-pushable" invariant by reading `fleet_actuate.go`'s raw source text and checking
`strings.Contains(data, "quarantine.Purge")`. This is a real, valuable regression guard today, but
it is easily defeated by any future change that doesn't literally spell `quarantine.Purge` — e.g.
importing the package under an alias (`import qp ".../internal/quarantine"` then `qp.Purge(...)`),
calling it via a variable holding the function value, or routing through an intermediate wrapper
function in another file that itself calls `quarantine.Purge`. None of those would trip this gate,
yet all reintroduce the exact hazard it exists to catch.

**Fix:** Either (a) add an AST-based check (`go/parser` + `go/ast`, walking `SelectorExpr`/`CallExpr`
nodes) that resolves the call target regardless of import alias, or (b) structurally prevent it by
not letting `fleet_actuate.go` import anything from `internal/quarantine` beyond a narrow
"reversible-only" sub-interface (e.g. a `ReversibleMover` interface exposing only `MoveTyped`), so a
call to `Purge` becomes a compile error rather than something a text grep has to catch.

### WR-03: Nonce is durably recorded before the (fallible) containment action runs — a transient local failure permanently forfeits that push

**File:** `cmd/beekeeper/fleet_actuate.go:201-249`

**Issue:** Step 7 (`deps.NonceStore.SeenThenAdd`) durably records the nonce *before* step 9's scoped
scan and containment actions run. If the scoped scan fails transiently (`scanErr != nil`, e.g. a
momentary `pollen`/`bumblebee` exec failure) or the subsequent quarantine move fails
(`moveErr != nil`), the envelope's containment intent is silently lost — but the nonce has already
been durably consumed. Because `NonceStore.SeenThenAdd` treats the same nonce as a replay on any
subsequent delivery (including an aggregator SSE `resync` redelivery of the identical event, which
`SSESubscribe`'s reconnect/backoff logic is explicitly designed to support), there is no way for
this specific fleet-confirmed-malicious push to ever be actioned again on this machine, even though
the underlying threat determination was correct and the failure was purely local/transient.

This is a real (if narrow) gap in the "fail closed" contract: a local hiccup should not permanently
suppress a legitimate distributed threat notification with no recovery path.

**Fix:** Either (a) only record the nonce after the containment action path completes (accepting the
minor risk of a duplicate action on a crash between verify and record — actions here are already
designed to be idempotent, e.g. `AddLocalOverlayEntry`'s dedup-by-ecosystem+package), or (b) on a
scan/quarantine failure, explicitly delete the just-added nonce entry so a redelivery can retry.

### WR-04: Fleet-push tier re-derivation always uses `DefaultCorroborationThresholds()`, ignoring the operator's configured policy-file thresholds used everywhere else

**File:** `cmd/beekeeper/fleet_actuate.go:222`

**Issue:** `tier := policy.ConfidenceTierFromCount(env.SourceCount, policy.DefaultCorroborationThresholds())`
always uses the hard-coded default thresholds (`BlockAt: 2`). Every other enforcement surface
touched by this same phase (`watch.CrossReference`'s local scan inside the very same function,
`internal/watch/handler.go`, `internal/scan/scanner.go`, `internal/gateway/gateway.go`) derives its
thresholds from `policyloader.ThresholdsFromPolicyFiles(policyFiles)`, honoring any operator-authored
policy override (e.g. a stricter or looser `BlockAt`, or `CatalogHealthy` sanity gating). The
fleet-push actuator's enforcement-tier boundary is the one place in this phase that cannot be
influenced by local policy configuration at all — an operator who has, say, raised `BlockAt` to 3
locally (requiring 3-source corroboration before enforcement) will still see the fleet-push path
enforce at the global default of 2, silently diverging from their configured local policy.

**Fix:** Thread `policyloader.ThresholdsFromPolicyFiles(...)` (already loaded once inside
`watch.CrossReference`, but not available to the caller) into `ActuatorDeps`, or expose a
`ThresholdsFn` seam mirroring `CrossReferenceFn`, so the tier re-derivation and the local scoped scan
agree on the same threshold source.

## Info

### IN-01: Three near-identical copies of the "8-byte random hex record ID, timestamp fallback" helper

**File:** `cmd/beekeeper/fleet_actuate.go:444-452` (`fleetActuateRecordID`), `internal/watch/handler.go:273-281`
(`generateRecordID`), `internal/watch/crossref.go` (also calls a `generateRecordID` in the same package)

**Issue:** `fleetActuateRecordID` is a byte-for-byte behavioral duplicate of
`internal/watch/handler.go`'s `generateRecordID` (same 8-byte `crypto/rand` read, same hex encoding,
same `ts-<UnixNano>` fallback on RNG failure). This is exactly the kind of "Don't Hand-Roll" drift
the 34/35-PATTERNS.md documents warn against elsewhere in this phase (e.g. `canonicalSigningInput`,
`SigningBlockComplete`).

**Fix:** Export one canonical implementation (e.g. `internal/auditutil.NewRecordID()` or similar) and
have all three call sites delegate to it.

### IN-02: Receive-side parser bounds individual `IOCBlock` string fields only by the overall 1MB body cap, not per-field

**File:** `internal/corpus/receive_parser.go:70-81`

**Issue:** `ParseReceivedEnvelope` bounds `IOCs.Domains` slice *length* (max 50) and
`PackageOrExtensionID`/`Version`/`BehaviorSignatureHash` string *length* (max 4096), but never bounds
the length of individual `Domains[i]` strings or `IOCBlock.DNSTunnelPattern`/`DeadDropPattern` — a
single domain string or pattern could be up to just under the 1MB body cap. This mirrors an
identical gap already present in `internal/aggregate/push_parser.go` (deliberately, per this file's
own doc comment: "mirror ... exactly"), and is low-risk today because `ReceiveAndActuate` never
reads `env.Signature.IOCs` at all. Still worth tightening in both parsers together, since a future
consumer of `IOCs` (e.g. Sentry rule tightening from dead-drop/tunnel patterns) would inherit the gap.

**Fix:** Add a `maxReceivedStringLen` bound on each `Domains[i]` entry and on
`DNSTunnelPattern`/`DeadDropPattern`, matching the existing per-field bound pattern; apply the same
fix to `internal/aggregate/push_parser.go` for consistency.

### IN-03: Nonce-store `Close()` on daemon shutdown has no synchronization against an in-flight `ReceiveAndActuate` call

**File:** `cmd/beekeeper/main.go:174-183`

**Issue:** The nonce store is closed by a detached goroutine keyed only on `<-ctx.Done()`
(`go func() { <-ctx.Done(); _ = nonceStore.Close() }()`), independent of whether the `sseSubscribeFn`
goroutine is mid-way through a `ReceiveAndActuate` call (which may be calling
`deps.NonceStore.SeenThenAdd`, i.e. `s.db.Update(...)`, concurrently). bbolt fails safe here (a
transaction against a closing/closed `*bbolt.DB` returns an error rather than corrupting state or
panicking), so `ReceiveAndActuate` will simply log "nonce store error, failing closed" and reject —
correct from a security standpoint, but this can produce a spurious rejection log for a perfectly
legitimate, in-flight envelope at shutdown time, which could confuse operators reading the audit
trail after a restart.

**Fix:** Use a `sync.WaitGroup` (or equivalent) to let an in-flight `ReceiveAndActuate` call drain
before `Close()` runs, or note in the shutdown log that a nonce-store rejection immediately following
a shutdown signal is expected/benign.

---

_Reviewed: 2026-07-07T16:38:24Z_
_Reviewer: Claude (gsd-code-reviewer)_
_Depth: deep_
