# Phase 35: Receive-Side Actuator + Durable Replay Verify + source_count Re-derivation + Receiver Fuzz + Overlay Wiring - Research

**Researched:** 2026-07-07
**Domain:** Receive-side fleet-push containment actuator (Go, single static binary) — durable replay defense (bbolt), local corroboration re-derivation, IPC-driven Sentry arming, catalog-overlay enforcement-surface wiring
**Confidence:** HIGH (this phase is almost entirely wiring of existing, already-tested primitives; no new external service, no new UI framework, one new dependency)

## Summary

Phase 35 is the actuator half of the fleet-push containment loop whose transport half (SSE subscribe, org-key pinning, org re-signature) shipped in Phase 34. The `onEvent` closure wired at `cmd/beekeeper/main.go:123` (`maybeStartSSESubscribe`) is **explicitly a stub today** — its doc comment says "Phase 35 replaces this closure with real verify+actuate logic" (T-34-16). Nearly every primitive this phase needs already exists and is already tested: `corpus.VerifyEnvelopeSignature` (signature), `config.Config.MaxEnvelopeAgeSec()` (freshness, already documented for "received push envelope"), `catalog.AddLocalOverlayEntry`/`NewMultiIndexWithOverlay` (overlay write/read), `watch.RunFirstResponder` + `sentry.TargetList` (arm + quarantine), `policy.CorroborateOutcome`'s `count >= BlockAt` tier rule, and the aggregator's `handlePush` pipeline order (`internal/aggregate/push_handler.go`) as the literal template for the receiver's verify→freshness→replay→act pipeline. The one genuinely new piece of infrastructure is a durable (bbolt) nonce store — nothing in the codebase persists nonces today (the aggregator's `seenNonceSet` in `internal/aggregate/ingest_guards.go` is explicitly in-memory-only and its doc comment says "the DURABLE (bbolt, survives restart) nonce store is Phase 35").

The other genuinely new pieces are: (1) an IPC command `CmdWatchArm` (does not exist; `internal/ipc/proto.go` defines only 4 status/rules commands), added symmetrically to the three per-OS Sentry daemons (linux/darwin/windows) and its dispatch is deliberately best-effort/non-fatal, consistent with Sentry's "detection-only, never blocks" invariant and the codebase's universal non-fatal wiring pattern (FRB-01..05); (2) a "scoped" single-package scan — `watch.CrossReference` and `scan.Scan` both do full-inventory scans today, so a scoped variant needs a target filter; (3) local re-derivation of the confidence tier from `PushEnvelope.SourceCount` using the same `count >= BlockAt` rule already codified in `policy.CorroborateOutcome`, explicitly never trusting `PushEnvelope.ConfidenceTier`; and (4) closing the ACT-06/FRB-05-carry-forward gap by repeating the exact `NewMultiIndexWithOverlay` wiring the 260615-ky4 quick task already did for `beekeeper check` at the three remaining call sites (`internal/gateway/gateway.go:141`, `internal/scan/scanner.go:368`, `internal/watch/handler.go:122`) — these were **deliberately left unwired** by that quick task with an explicit "clean follow-up" note.

**Primary recommendation:** Treat this phase as "finish what Phase 24 (FRB-05) and Phase 34 (T-34-16) already scoped out," not as new architecture. Reuse `internal/aggregate/push_handler.go`'s pipeline order as the literal template for the receiver's verify pipeline (parse → action_hint check → hash-non-empty → signing-block-complete → verify signature with the PINNED org key from `OrgSigningPublicKeyPath` → freshness → durable-nonce replay check → act), add one new dependency (`go.etcd.io/bbolt`), and wire three known call sites for the overlay.

## Architectural Responsibility Map

| Capability | Primary Tier | Secondary Tier | Rationale |
|------------|-------------|----------------|-----------|
| Envelope signature + freshness verify | API/Backend (local daemon, `catalogs watch` foreground process) | — | Verification is pure crypto + time logic; belongs next to the SSE client that already receives the bytes (`internal/corpus`), not spread into `cmd/beekeeper` |
| Durable nonce replay store (bbolt) | Database/Storage (local, StateDir) | — | Local persistent state under the existing StateDir trust root; no new service, no CGO |
| source_count re-derivation / tier gating | API/Backend (`internal/policy`, pure) | — | Must reuse the existing pure `policy.CorroborateOutcome` threshold contract; must NOT live in an I/O package (purity constraint) |
| Scoped scan (ACT-01) | API/Backend (`internal/watch`, `internal/scan`) | — | Same process invocation model as the existing full-inventory `CrossReference`/`Scan`; scoping is a parameter, not a new subsystem |
| Sentry watch arm via IPC (ACT-02) | OS/Daemon boundary (`internal/ipc` + `internal/sentry/{linux,darwin,windows}`) | — | Sentry runs as a separate privileged daemon; the actuator (CLI/daemon-watch process) must cross the existing Unix-socket/named-pipe IPC boundary, never write directly into Sentry's process memory |
| Local catalog overlay write (ACT-03) | Database/Storage (`internal/catalog`) | — | Reuses the existing owner-only two-file overlay (`local-overlay.json/.idx`) already written by `catalogs_daemon.go`; Phase 35 adds a second writer (the fleet-push path), not a new format |
| Overlay read on 3 remaining surfaces (ACT-06) | API/Backend (`internal/gateway`, `internal/scan`, `internal/watch`) | — | Same `catalog.NewMultiIndexWithOverlay` constructor already used by `internal/check`; each surface independently constructs its own `MultiIndex`, so each needs its own one-line change |
| First Responder quarantine card (ACT-04) | Browser/Client (TUI, `internal/tui`) rendering | API/Backend (`internal/watch` writes the audit record + quarantine entry the TUI reads) | The TUI has NO separate "card" data model — it renders `quarantine.List()` entries and audit `record_type` values with a fixed coral/red palette (`internal/tui/quarantine_panel.go`, `styles.go`). "Arming a card" = writing the same `catalog_quarantine`/`pending-quarantine` audit record + quarantine manifest the existing First Responder path already writes; the TUI needs zero new code per 24-03's precedent |

## Standard Stack

### Core

| Library | Version | Purpose | Why Standard |
|---------|---------|---------|--------------|
| `go.etcd.io/bbolt` | v1.5.0 (verified via `go list -m -versions`/`go list -m -json` against the official module proxy 2026-07-07; released 2026-06-03; `go.mod` declares `go 1.25.0`, exact match to this repo's `go 1.25.0`) | Durable, embedded, pure-Go (no CGO) single-file B+tree KV store for the nonce replay-defense store | The de-facto standard embedded Go KV store (etcd's storage engine); zero CGO satisfies the CLAUDE.md "no CGO in core" constraint; single-file-per-DB matches the existing StateDir single-file convention (`sentry-targets.json`, `local-overlay.json`, etc.) [VERIFIED: Go module proxy via `go list -m -json go.etcd.io/bbolt@v1.5.0`, Origin resolves to `github.com/etcd-io/bbolt`] |

### Supporting

No new supporting libraries. Everything else this phase needs already exists in the module graph:

| Library | Version | Purpose | When to Use |
|---------|---------|---------|-------------|
| `crypto/ed25519` (stdlib) | go1.25 stdlib | Envelope signature verification | Already used by `corpus.VerifyEnvelopeSignature` — reuse as-is, do not reimplement |
| `encoding/json` (stdlib) | go1.25 stdlib | Envelope parsing | Already used by `aggregate.parsePushEnvelope` as the direct template for the receive-side bounded parser |

### Alternatives Considered

| Instead of | Could Use | Tradeoff |
|------------|-----------|----------|
| `go.etcd.io/bbolt` | `github.com/dgraph-io/badger` | Badger is LSM-tree based, higher write throughput, but pulls in more transitive deps and is tuned for much higher write volume than a nonce cache needs; bbolt's B+tree is simpler and sufficient for the append-mostly, prune-old-entries access pattern here |
| `go.etcd.io/bbolt` | SQLite (`mattn/go-sqlite3` or `modernc.org/sqlite`) | `mattn/go-sqlite3` requires CGO (violates CLAUDE.md); `modernc.org/sqlite` is CGO-free but is a much larger, more complex dependency (a transpiled C SQLite) for a single key-value replay table — bbolt is the minimal-footprint fit |
| Durable KV store | A flat NDJSON append-only file (mirroring `audit.Writer`) with in-memory rebuild on startup | Rejected: replay-rejection must be O(1) lookup keyed by nonce with a bounded prune, and an NDJSON rebuild-on-startup approach re-reads and re-parses an unbounded-growth file on every process start — bbolt gives an indexed, transactional, bounded store for the same durability guarantee with less custom code (Don't Hand-Roll) |

**Installation:**
```bash
go get go.etcd.io/bbolt@v1.5.0
go mod tidy
```

**Version verification:** Verified 2026-07-07 via `go list -m -versions go.etcd.io/bbolt` (latest stable: v1.5.0, released 2026-06-03) and `go list -m -json go.etcd.io/bbolt@v1.5.0` against the official Go module proxy — `GoVersion: "1.25.0"` matches this repo's `go 1.25.0` exactly; `Origin.URL` resolves to `github.com/etcd-io/bbolt` (the canonical etcd-io organization repo, MIT license). Run `go mod tidy` after adding the import and inspect the diff: bbolt's own `go.mod` lists `cobra`/`testify`/`gofail`/etc. as build/test-tool deps of the bbolt module itself — these are **not** pulled into `beekeeper`'s build graph merely by `import "go.etcd.io/bbolt"` (Go's module graph only adds packages actually referenced by exported symbols the importer uses). The only expected `go.mod` delta from a plain `db, err := bbolt.Open(path, 0600, nil)` + `db.Update/View` usage is a `golang.org/x/sys` bump (bbolt v1.5.0 wants `v0.45.0`; this repo currently pins `v0.44.0`) and the new direct `go.etcd.io/bbolt` require line. **Confirm this with a real `go mod tidy` in the planning/execution phase** — do not assume the diff is minimal without running it.

## Package Legitimacy Audit

| Package | Registry | Age | Downloads | Source Repo | Verdict | Disposition |
|---------|----------|-----|-----------|-------------|---------|-------------|
| `go.etcd.io/bbolt` | Go module proxy (proxy.golang.org) | Fork of `boltdb/bolt` (2013); etcd-io/bbolt maintained since 2018; v1.5.0 released 2026-06-03 | N/A (Go modules have no download-count metric; etcd-io/bbolt is a top-tier, CNCF-graduated-project-adjacent dependency, imported transitively by etcd itself) | `github.com/etcd-io/bbolt` [VERIFIED via `go list -m -json`'s `Origin.URL`] | OK | Approved |

**Packages removed due to [SLOP] verdict:** none.
**Packages flagged as suspicious [SUS]:** none.

The `gsd-tools query package-legitimacy check` seam targets npm/PyPI/crates ecosystems; this is a Go-module dependency, so legitimacy was instead established directly against the authoritative Go module proxy (`go list -m -versions`, `go list -m -json`) plus manual confirmation that `Origin.URL` is the well-known `etcd-io/bbolt` GitHub organization — this satisfies the same intent (authoritative-source verification, not merely "it resolves") that the npm/PyPI protocol targets. Tag: `[VERIFIED: Go module proxy]`.

<phase_requirements>
## Phase Requirements

| ID | Description | Research Support |
|----|-------------|------------------|
| PUSH-05 | Every received push verified (org signature + `issued_at` freshness) AND checked against a durable bbolt nonce store surviving restart, rejecting replays | See "bbolt nonce store" and "Receive-side verify pipeline" sections below; `config.Config.MaxEnvelopeAgeSec()` already exists and its doc comment already anticipates "received push envelope" freshness |
| ACT-01 | Verified `watch_and_block` push triggers a scoped scan for the named package/extension version | See "Scoped scan" section; requires adding a target filter to `watch.CrossRefConfig`/`scan.Config`, not a new scanner |
| ACT-02 | On a local hit, arm a Sentry watch via IPC `CmdWatchArm` | See "IPC CmdWatchArm" section; `ipc.CommandKind` + 3 per-OS daemon dispatch sites need a new case; must be fail-open/best-effort (Sentry is detection-only) |
| ACT-03 | On a local hit, write unsigned overlay entry (allow→warn) AND the watcher blocks pulling the flagged version | `catalog.AddLocalOverlayEntry` already exists (Phase 24); the "watcher blocks" clause is satisfied once ACT-06's `internal/watch` overlay wiring lands — `HandleNewExtension`/`CrossReference` already quarantine on catalog hits and will now see the overlay as a source |
| ACT-04 | On a local hit, arm a First Responder quarantine card; purge stays human-gated | No new TUI data model needed — reuse `watch.RunFirstResponder`'s quarantine+audit path (24-03 precedent); `internal/quarantine` has no fleet-triggered purge path to add (already absent by design) |
| ACT-05 | warn(1)/enforce(2+) gating on the actuator path; re-derive `source_count` locally, never trust the aggregator's `confidence_tier` | `policy.CorroborateOutcome`'s `count >= t.BlockAt` rule (`internal/policy/corroboration.go:143-150`) is the exact rule to mirror against `env.SourceCount`; `PushEnvelope.ConfidenceTier` must be read for logging/audit only, never for the tier decision |
| ACT-06 | Local overlay consulted on MCP gateway, `scan`, and `watch`, not only `check` | Exact `NewMultiIndex` → `NewMultiIndexWithOverlay` swap the 260615-ky4 quick task already performed for `internal/check/handler.go:236`; three remaining call sites identified below |
| SDEF-01 | String-equality `action_hint` allowlist on receive, independent of the Go type system, with a fuzz gate on the receive-side parser as a CI release gate | `internal/aggregate/push_parser.go` + `push_parser_fuzz_test.go` + `push_handler.go`'s `env.ActionHint != corpus.ActionHintWatchAndBlock` check are the literal templates; `.github/workflows/ci.yml`'s `fuzz-push` job (lines 175-193) is the literal template for a new `fuzz-receive-push` job |
</phase_requirements>

## Architecture Patterns

### System Architecture Diagram

```
   Aggregator (Phase 34)                    Receiving Machine (Phase 35 — THIS PHASE)
   ──────────────────────                   ─────────────────────────────────────────
   GET /api/v1/events (SSE)  ───outbound───▶  corpus.SSESubscribe (EXISTS, Phase 34)
   org-resigned PushEnvelope                       │  onEvent(env, eventID)
   (fresh nonce per subscriber)                    │  [STUB TODAY — T-34-16: "Phase 35
                                                    │   replaces this closure"]
                                                    ▼
                                     ┌──────────────────────────────────┐
                                     │  NEW: ReceiveAndActuate(env)      │
                                     │  (recommended home:               │
                                     │   internal/corpus/receive.go      │
                                     │   or cmd/beekeeper — see Landmine)│
                                     └──────────────────────────────────┘
                                                    │
                          1. action_hint == "watch_and_block"? (SDEF-01, string equality)
                                     no ──▶ reject, ZERO fs mutation, ZERO Sentry call
                                     │ yes
                                     ▼
                          2. BehaviorSignatureHash non-empty? (mirror O-1 aggregator guard)
                                     │ yes
                                     ▼
                          3. signingBlockComplete(env.Signing)? (mirror AGG-03 guard)
                                     │ yes
                                     ▼
                          4. corpus.VerifyEnvelopeSignature(env, pinnedOrgPubKey)
                             (pinnedOrgPubKey = OrgSigningPublicKeyPath, Phase 34 FetchAndPinOrgKey)
                                     │ valid
                                     ▼
                          5. envelopeFresh(env.Signing.IssuedAt, now, cfg.MaxEnvelopeAgeSec())
                             (config.Config.MaxEnvelopeAgeSec() ALREADY EXISTS)
                                     │ fresh
                                     ▼
                          6. NEW: bboltNonceStore.SeenThenAdd(env.Signing.Nonce, now)
                             (durable — StateDir/corpus/replay-nonces.db)
                                     │ not a replay
                                     ▼
                          7. NEW: tier := "watch"; if env.SourceCount >= policy.DefaultCorroborationThresholds().BlockAt { tier = "enforce" }
                             (NEVER read env.ConfidenceTier for this decision — ACT-05)
                                     │
                        ┌────────────┴─────────────┐
                        │ tier == "watch" (count==1) │ tier == "enforce" (count>=2)
                        ▼                            ▼
              Sentry watch-only              ACT-01: scoped scan for
              (IPC CmdWatchArm,               env.Signature.PackageOrExtensionID
               best-effort, no overlay,        @ env.Signature.Version
               no watcher block)                       │
                                                 local hit? ──no──▶ done (audit only)
                                                         │ yes
                                        ┌────────────────┼────────────────┐
                                        ▼                ▼                ▼
                              ACT-02: IPC          ACT-03: catalog.  ACT-04: watch.
                              CmdWatchArm           AddLocalOverlayEntry  RunFirstResponder-
                              (arm Sentry watch     (unsigned, allow→warn) style quarantine +
                              on process tree,                            audit record (TUI
                              best-effort)                                 renders via existing
                                                                            coral/red palette)
                                                                     │
                                                          purge NEVER initiated
                                                          (no code path calls quarantine.Purge)

   Enforcement-surface fan-out (ACT-06 — independent of the above pipeline, applies to
   EVERY future check regardless of source):
      internal/check/handler.go:236   NewMultiIndexWithOverlay  ✅ ALREADY WIRED (260615-ky4)
      internal/gateway/gateway.go:141 NewMultiIndex             ❌ NEEDS the same swap
      internal/scan/scanner.go:368    NewMultiIndex             ❌ NEEDS the same swap
      internal/watch/handler.go:122   NewMultiIndex             ❌ NEEDS the same swap
      internal/watch/crossref.go:190  NewMultiIndex(bbIdx,nil,nil) — OPTIONAL/discuss (see Open Questions)
```

### Recommended Project Structure

No new top-level packages are required. Recommended file additions:

```
internal/
├── corpus/
│   ├── nonce_store.go            # NEW: bbolt-backed durable nonce store (SeenThenAdd, Close)
│   ├── nonce_store_test.go       # NEW: unit + restart-survival tests
│   ├── receive_parser.go         # NEW: bounded parse + action_hint check, isolated for fuzzing
│   │                              #      (mirrors internal/aggregate/push_parser.go exactly)
│   ├── receive_parser_fuzz_test.go  # NEW: //go:build fuzz — FuzzParseReceivedEnvelope (SDEF-01 gate)
│   └── actuate.go                # NEW: the verify→act pipeline (ReceiveAndActuate), calling
│                                  #      VerifyEnvelopeSignature, the nonce store, the scoped
│                                  #      scan, the IPC client, AddLocalOverlayEntry, RunFirstResponder
├── ipc/
│   └── proto.go                  # MODIFIED: add CmdWatchArm CommandKind + WatchArmRequest payload
├── sentry/
│   ├── linux/daemon.go           # MODIFIED: add `case ipc.CmdWatchArm:` to handleIPCConn
│   ├── darwin/daemon.go          # MODIFIED: same
│   └── windows/daemon.go         # MODIFIED: same
├── watch/
│   ├── crossref.go               # MODIFIED: add optional TargetEcosystem/TargetPackage/TargetVersion
│   │                              #           filter to CrossRefConfig (ACT-01 scoping)
│   └── handler.go                # MODIFIED: NewMultiIndex -> NewMultiIndexWithOverlay (ACT-06)
├── scan/
│   └── scanner.go                # MODIFIED: NewMultiIndex -> NewMultiIndexWithOverlay (ACT-06)
├── gateway/
│   └── gateway.go                # MODIFIED: NewMultiIndex -> NewMultiIndexWithOverlay (ACT-06)
└── config/
    └── config.go, layered.go     # MODIFIED: add PushConfig.NonceStorePath (TRUSTED-ONLY merge,
                                   #           mirrors EnrollmentKeyPath's merge discipline)
cmd/beekeeper/
└── main.go                       # MODIFIED: maybeStartSSESubscribe's onEvent closure calls the
                                   #           new corpus.ReceiveAndActuate (replaces the T-34-16 stub)
```

### Pattern 1: Receive-side verify pipeline mirrors the aggregator's ingest pipeline exactly

**What:** `internal/aggregate/push_handler.go`'s `handlePush` enforces a strict, documented order: parse → action_hint equality → empty-hash guard → signing-block-completeness → signature verify → freshness → replay → (rate-limit, aggregator-only) → act. Every rejection returns BEFORE any state mutation.
**When to use:** The receive-side actuator must replicate this exact order (minus the aggregator's rate-limiter, which has no receiver-side equivalent — there is only one publisher, the aggregator itself, and TLS/org-key pinning already bounds it). This gives SC-1 and SC-4 of the phase ("zero filesystem mutation or Sentry call" on rejection) for free, because it's the same pattern the codebase already proved out.
**Example:**
```go
// Source: internal/aggregate/push_handler.go:42-63 (existing, verified code)
if env.ActionHint != corpus.ActionHintWatchAndBlock {
    // reject — 400 on the aggregator; on the receiver this is simply
    // "return without touching disk or calling IPC" (SDEF-01)
    return
}
if env.Signature.BehaviorSignatureHash == "" {
    return // O-1 empty-hash guard — same rationale on the receiver
}
if !signingBlockComplete(env.Signing) {
    return // AGG-03 completeness gate — MUST run before verify
}
```
Recommendation: **export** `signingBlockComplete` and `envelopeFresh` from `internal/aggregate/ingest_guards.go` into `internal/corpus` as `corpus.SigningBlockComplete` / `corpus.EnvelopeFresh`, and have `internal/aggregate/ingest_guards.go` delegate to the corpus versions. This closes a "Don't Hand-Roll" gap that would otherwise appear (see below) rather than opening a new one — the alternative of duplicating these two small functions a second time in `internal/corpus` violates the exact "single canonical function" discipline the 34-PATTERNS.md doc established for `canonicalSigningInput`.

### Pattern 2: source_count re-derivation, never trust confidence_tier

**What:** `policy.CorroborateOutcome` (`internal/policy/corroboration.go:143-150`) already encodes the canonical rule: `tier := "watch"; if count >= t.BlockAt { tier = "enforce" }`, with `t.BlockAt` defaulting to 2 via `policy.DefaultCorroborationThresholds()`.
**When to use:** The receiver has only a scalar `env.SourceCount` (not a `[]policy.CatalogMatch` slice), so calling `CorroborateOutcome` directly would require synthesizing fake matches — don't. Instead, extract the two-line tier rule into a tiny new exported pure function in `internal/policy` (e.g. `policy.ConfidenceTierFromCount(count int, t CorroborationThresholds) string`), have `CorroborateOutcome` call it internally (removing the current inline duplication), and have the Phase 35 receiver call the same function with `env.SourceCount`. `env.ConfidenceTier` (the string field) must be read ONLY for logging/audit context, never as an input to the enforcement branch.
**Example:**
```go
// Source: internal/policy/corroboration.go:143-150 (existing) — the rule to extract and reuse
func CorroborateOutcome(matches []CatalogMatch, t CorroborationThresholds) CorroborationOutcome {
    _, _, count, _, _ := corroborate(matches, t)
    tier := "watch"
    if count >= t.BlockAt {
        tier = "enforce"
    }
    return CorroborationOutcome{SourceCount: count, ConfidenceTier: tier}
}
```

### Pattern 3: "Arming a card" = writing the existing audit/quarantine artifacts, not a new TUI model

**What:** Phase 24's FRB-03 established that the TUI has no bespoke "quarantine card" struct — `internal/tui/quarantine_panel.go` renders `quarantine.List()` entries, and `internal/tui/alerts_panel.go`/`incidents.go` render audit records by `record_type`, using the fixed `colorCoral`/`colorRed` palette from `internal/tui/styles.go`. The 24-03 blocking human-verify checkpoint confirmed this holds for corpus-sourced (not just scan-sourced) quarantine entries.
**When to use:** ACT-04's "arm a team First Responder quarantine card" is satisfied by driving `watch.RunFirstResponder`-equivalent logic (or `quarantine.MoveTyped` + `sentry.TargetList.AddTarget` + an audit write with a NEW `record_type`, e.g. `"fleet_push_quarantine"`, distinguishing it from `"catalog_quarantine"`/pending in audit provenance) — no `internal/tui` code changes are required. A repeat of the 24-03 pattern (a blocking `checkpoint:human-verify` task confirming the red/coral semantic on a fleet-sourced card) is recommended for this phase too, since it is the only way to catch a semantic regression at the pixel/color level.
**Example:**
```go
// Source: internal/watch/firstresponder.go:206-225 (existing MoveTyped call — the pattern
// ACT-03/ACT-04's "arm" action should reuse verbatim, with a fleet-specific Reason/RuleIDs)
m := quarantine.Manifest{
    Publisher:    hit.Ecosystem,
    Name:         hit.Package,
    Version:      hit.Version,
    OriginalPath: hit.InstalledPath,
    ArtifactType: artifactType,
    Reason:       "fleet push: confirmed malicious (source_count >= 2)",
    RuleIDs:      []string{"ACT-03"},
}
_, moveErr := quarantine.MoveTyped(cfg.QuarantineDir, hit.InstalledPath, m)
```

### Pattern 4: Overlay wiring — repeat the 260615-ky4 quick task at 3 more call sites

**What:** `internal/catalog/multi.go`'s `NewMultiIndexWithOverlay(bumblebee, osv, socket, overlayPath)` already exists, is already tested (`internal/catalog/local_overlay_test.go`), and is already fail-closed-safe on a missing overlay file (returns nil `Overlay`, no error). The ONLY reason it isn't consulted everywhere is that only `internal/check/handler.go:236` was wired (quick task 260615-ky4), which explicitly deferred gateway/scan/watch as "clean follow-ups."
**When to use:** ACT-06 requires wiring exactly the same one-line change at:
- `internal/gateway/gateway.go:141` — `catalog.NewMultiIndex(bbIdx, osvAdapter, socketAdapter)` → `catalog.NewMultiIndexWithOverlay(bbIdx, osvAdapter, socketAdapter, overlayPath)`
- `internal/scan/scanner.go:368` — same swap (inside `evaluateExtension`)
- `internal/watch/handler.go:122` — same swap (inside `HandleNewExtension`)

Each site must compute `overlayPath := filepath.Join(cacheDir, "local-overlay.idx")` using whatever local variable already holds the catalog directory at that call site (same convention as `handler.go`'s `cacheDir`), and must add a matching `defer func(){ if multiIdx.Overlay != nil { _ = multiIdx.Overlay.Close() } }()` — **not** `multiIdx.Close()`, to avoid the same double-close-of-bbIdx hazard the quick task's plan explicitly called out.

**Landmine — `internal/watch/crossref.go:190`:** `CrossReference` calls `catalog.NewMultiIndex(bbIdx, nil, nil)` (note: OSV/Socket are already nil here, not just at this specific call — this function never wires OSV/Socket at all, by pre-existing design, likely for scan-loop performance). Whether to also wire the overlay here is an **open question** (see below) — `CrossReference` is also the function `watch.RunFirstResponder` calls for the ACT-01 scoped scan, so wiring the overlay here would let a JUST-WRITTEN overlay entry immediately re-match on the SAME first-responder pass that wrote it (a feedback-loop risk the 260615-ky4 plan explicitly flagged for the *daemon's* re-query index: "the daemon:113 index is for adjudication re-queries and MUST NOT read its own overlay output"). Recommend treating `crossref.go` as OUT OF SCOPE for ACT-06 (the requirement names "MCP gateway, `beekeeper scan`, and `beekeeper watch`" as the three surfaces — `watch.HandleNewExtension`, which DOES call `NewMultiIndex` directly at `handler.go:122`, is the literal `beekeeper watch` surface; `crossref.go`'s `CrossReference` is an internal helper reused by both the scan-hit loop AND the ACT-01 scoped-scan actuator, and wiring it risks exactly the feedback loop 260615-ky4 warned about for a structurally similar case).

### Anti-Patterns to Avoid

- **Re-implementing `canonicalSigningInput`, `envelopeFresh`, or `signingBlockComplete` a second/third time:** 34-PATTERNS.md already establishes "no second copy of `canonicalSigningInput` may exist anywhere else in this codebase." Extend that discipline to the two small guard functions in `internal/aggregate/ingest_guards.go` — export them from `internal/corpus` instead of copy-pasting into a new receiver file.
- **Trusting `PushEnvelope.ConfidenceTier` for any enforcement decision:** it is part of the SIGNED bytes (so it is authenticated as "what the aggregator actually asserted"), but authenticity is not correctness — ACT-05 explicitly requires the receiver to recompute the tier from `SourceCount` using its own local threshold constant, never read the tier string as ground truth.
- **Adding I/O to `internal/policy`:** the new `ConfidenceTierFromCount` helper (Pattern 2) must remain a pure function with no imports beyond what `corroboration.go` already has (`fmt`, `sort`) — this is a hard CLAUDE.md constraint ("internal/policy must be a pure function library — no I/O").
- **A hard-fail `CmdWatchArm` design:** Sentry is DETECTION-ONLY by documented invariant throughout the codebase ("DETECTION-ONLY: the TargetList only tightens correlation thresholds... it adds no destructive action" — `internal/sentry/targets.go:14`). If the Sentry daemon is unreachable (not running, socket missing, IPC timeout), `CmdWatchArm` delivery MUST be best-effort/non-fatal — log and continue — exactly like every other non-fatal wiring point in `catalogs_daemon.go`'s FRB pass. The REAL containment action is the overlay write + watcher block (ACT-03), which does not depend on Sentry being reachable.

## Don't Hand-Roll

| Problem | Don't Build | Use Instead | Why |
|---------|-------------|-------------|-----|
| Nonce replay defense (durable) | A custom file-locked map + manual fsync/rename-based persistence | `go.etcd.io/bbolt` `Update`/`View` transactions | bbolt already provides ACID transactions, crash-safety (mmap + fsync), and a B+tree index — reimplementing this with raw file I/O is exactly the kind of "deceptively complex problem" this guidance exists for |
| Envelope signature verification | A new Ed25519 verify wrapper | `corpus.VerifyEnvelopeSignature` (existing, tested, fail-closed) | Already correct, already handles the nonce+issued_at-in-signed-bytes replay-prevention contract from Phase 32 |
| Envelope freshness / signing-block-completeness checks | New receiver-local copies | Export `internal/aggregate/ingest_guards.go`'s two functions into `internal/corpus` and have both callers (aggregator, receiver) use the shared version | Prevents a THIRD divergent copy of security-critical time-window logic |
| Confidence-tier derivation from a count | A new `if sourceCount >= 2 { ... }` literal in the actuator | Extract `policy.CorroborateOutcome`'s inline `count >= t.BlockAt` rule into a shared `policy.ConfidenceTierFromCount` and call it from both places | Magic number `2` (BlockAt) must have exactly one source of truth — `policy.DefaultCorroborationThresholds()` |
| "Arm a quarantine card" | A new TUI card/model/message type | The existing `quarantine.MoveTyped` + `sentry.TargetList.AddTarget` + `audit.NewWriter` triad, rendered automatically by existing TUI panels | Proven end-to-end by the 24-03 synthetic Nx Console evaluator gate; a new TUI data model would be unreviewed, untested surface area for zero behavioral gain |
| IPC command framing | A new wire format for `CmdWatchArm` | The existing length-prefixed JSON `ipc.Encode`/`ipc.Decode` + `ipc.IPCCommand`/`IPCResponse` envelope | `internal/ipc/proto.go` already has a 64KB-capped, fuzzed (`FuzzIPCMessage`, `ci.yml` `fuzz-ipc` job) framing protocol; adding a 5th `CommandKind` constant and payload struct is additive and inherits the existing fuzz coverage automatically |

**Key insight:** This phase's actuator logic is almost entirely recombination of primitives Phases 22-34 already built and tested individually. The risk is not "getting the crypto wrong" (it's already correct) — it's wiring the SAME pipeline order the aggregator already proved out, and not letting the fleet-push path bypass a guard (freshness, replay, action_hint) that the local-only paths never needed to worry about.

## Common Pitfalls

### Pitfall 1: The FRB-05 "written but never read" trap, again

**What goes wrong:** A plan implements `catalog.AddLocalOverlayEntry` calls correctly (the WRITE half) but forgets that each of the 4 enforcement surfaces (`check`, `gateway`, `scan`, `watch`) independently constructs its own `catalog.MultiIndex` — wiring the overlay into one surface does nothing for the other three.
**Why it happens:** The v1.4.0 milestone audit already caught this EXACT bug once (FRB-05 BLOCKER, fixed same-day via quick task 260615-ky4, which wired ONLY `internal/check/handler.go`). A plan that assumes "the overlay is wired" because `check` was fixed will silently leave `gateway`/`scan`/`watch` unwired — which is precisely ACT-06's carry-forward gap.
**How to avoid:** Grep `NewMultiIndex(` (not `NewMultiIndexWithOverlay`) across the whole repo before closing this phase; every production (non-test) call site must be `NewMultiIndexWithOverlay` except `cmd/beekeeper/catalogs_daemon.go:147` (the adjudication re-query index — MUST stay plain `NewMultiIndex`, per the 260615-ky4 rationale: it must not read its own overlay output).
**Warning signs:** A test that calls `NewMultiIndexWithOverlay` DIRECTLY (unit-level) rather than driving the real command entry point (`gateway.HandleRequest`, `scan.Scan`, `watch.HandleNewExtension`) proves the component works but not that the path is wired — this is the exact meta-lesson the 260615-ky4 plan's objective states verbatim ("A test that asserts the component is not a test of the path").

### Pitfall 2: `internal/policy` purity violation via a convenience import

**What goes wrong:** The temptation to have the receiver call directly into `internal/aggregate`'s `FleetStore`/`signingBlockComplete` (both unexported or aggregator-role-specific) to "save time," pulling aggregator-only state/behavior into a receiver code path, or worse, adding a bbolt import into `internal/policy` "just to look up a nonce inline during evaluation."
**Why it happens:** `policy.Evaluate`/`policy.CorroborateOutcome` look like a convenient place to bolt on the tier-from-count logic since they already own the corroboration threshold constant.
**How to avoid:** Add the new `ConfidenceTierFromCount` pure function to `internal/policy/corroboration.go` with ZERO new imports (it only needs the existing `int`/`CorroborationThresholds` types) — never let `internal/policy` import `internal/corpus`, `internal/aggregate`, or `go.etcd.io/bbolt`. The nonce store and envelope verification live in `internal/corpus`/a new actuator file, which CALLS `policy.ConfidenceTierFromCount`, not the reverse.
**Warning signs:** `go list -deps ./internal/policy/...` growing to include anything beyond stdlib.

### Pitfall 3: bbolt file handle lifecycle across daemon restarts and concurrent readers

**What goes wrong:** `bbolt.Open` takes an exclusive file lock (`flock`) on the DB file; a second process (e.g. a CLI-invoked one-shot command) trying to open the SAME nonce store file while the long-lived `catalogs watch` daemon already holds it open will BLOCK (or time out, depending on the `bbolt.Options.Timeout` setting) rather than erroring immediately.
**Why it happens:** bbolt is designed for single-process-at-a-time access (one writer, unlimited readers, but only within the same open `*bbolt.DB` handle) — unlike a flat NDJSON file that multiple independent process invocations can each open/append/close.
**How to avoid:** The nonce store should be opened ONCE by the same long-lived process that owns `SSESubscribe` (the `catalogs watch` daemon, per `cmd/beekeeper/main.go`'s wiring), and closed on daemon shutdown. Do NOT open/close it per-envelope. Set an explicit `bbolt.Options{Timeout: <short duration>}` so a lock contention scenario (e.g. a stray second daemon instance) fails fast with a clear error rather than hanging — this preserves fail-closed behavior (an unavailable nonce store should make the receiver treat every envelope as unverifiable, i.e. reject, not silently skip the replay check).
**Warning signs:** A restart-integration test that opens two `*bbolt.DB` handles on the same file path WITHOUT closing the first one first — this test would hang or panic on `Timeout`, not merely fail; ensure the test closes the DB before "restarting" (reopening).

### Pitfall 4: pruning nonces without breaking restart-survival

**What goes wrong:** A prune-old-entries strategy needs to store `issued_at` alongside each nonce (mirroring `aggregate.seenNonceSet`'s `map[string]time.Time`) so stale entries can be garbage-collected — but if the prune logic runs unconditionally on every `Open()` and is buggy, it could delete entries that are still within the freshness window, defeating the "survives restart" guarantee the very next moment.
**Why it happens:** The in-memory `seenNonceSet.SeenThenAdd` already has this exact prune-on-lookup pattern (`ingest_guards.go:92-108`) — porting it to bbolt naively (iterate + delete during every transaction) works but must use the freshness cutoff (`now - MaxEnvelopeAgeSec`), not an arbitrary TTL, so a nonce that is still theoretically replayable (within the freshness window) is never pruned prematurely.
**How to avoid:** Mirror `seenNonceSet.SeenThenAdd`'s exact cutoff math inside a single bbolt `Update` transaction (atomic check-and-add-and-prune), keyed by nonce, valued by `issued_at` (RFC3339 string or Unix seconds) — do this within a single `db.Update(func(tx *bbolt.Tx) error {...})` call so the check-prune-add sequence is atomic, avoiding the same TOCTOU race `ingest_guards.go`'s doc comment explicitly calls out for the in-memory version.

### Pitfall 5: Scoped scan reuses `CrossReference`'s pollen-inventory dependency

**What goes wrong:** ACT-01's "scoped scan" is easy to imagine as a fast, targeted lookup, but `watch.CrossReference` (the only existing package-inventory reader) still shells out to the external `bumblebee`/`pollen` binary and reads its FULL NDJSON inventory stream before any filtering can happen — there is no existing "look up just this one package" fast path.
**Why it happens:** Pollen/Bumblebee's own CLI has no single-package query mode exposed via `internal/watch`'s wrapper; `crossRefPollenFn` always runs a full `scan` subcommand.
**How to avoid:** Implement "scoped" as a POST-FILTER on the existing full inventory stream (filter `pkgRecords` by ecosystem+name+version match before the `policy.Evaluate` loop), not as a new scanner invocation mode. This is cheap to add (one `if` inside the existing loop in `CrossReference`) and doesn't require touching the external scanner binary's interface. Document clearly in the plan that "scoped" means "scoped evaluation of an already-collected full inventory," not "a scanner subprocess invoked with a package argument" — the latter does not exist and would require changes outside this repo (Pollen/Bumblebee upstream).
**Warning signs:** A plan that tries to pass `--package <name>` to the `pollen`/`bumblebee` CLI — neither binary is documented to support this (per `internal/scan/scanner.go`'s `pollenScanArgs`, the only flags used today are `scan` and `--profile deep`).

## Code Examples

Verified patterns from the existing (already-merged) codebase:

### Aggregator ingestion pipeline order (the receiver's template)
```go
// Source: internal/aggregate/push_handler.go:42-63 (existing, tested code — copy the ORDER,
// not necessarily every line, since the receiver has no rate-limiter and a different
// success action)
env, err := parsePushEnvelope(r.Body)                 // 1. bounded parse
if env.ActionHint != corpus.ActionHintWatchAndBlock { }  // 2. action_hint (SDEF-01/SDEF-02)
if env.Signature.BehaviorSignatureHash == "" { }         // 3. empty-hash guard
if !signingBlockComplete(env.Signing) { }                // 4. AGG-03 completeness
// ... verify with the CORRECT key source: on the aggregator this is the mTLS cert-derived
// key; on the receiver (Phase 35) this MUST be corpus.PushClientConfig.OrgSigningPublicKeyPath
// (the pinned org key from Phase 34's FetchAndPinOrgKey), NEVER a key from the envelope itself.
if !corpus.VerifyEnvelopeSignature(env, orgPubKey) { }
if !envelopeFresh(env.Signing.IssuedAt, now) { }          // 5. O-5 freshness
if seenNonces.SeenThenAdd(env.Signing.Nonce, now) { }     // 6. O-4 replay (Phase 35: bbolt, not map)
```

### Overlay-aware MultiIndex construction (already proven at `internal/check/handler.go`)
```go
// Source: internal/check/handler.go (post-260615-ky4) — the EXACT pattern to repeat at
// gateway.go:141, scanner.go:368, watch/handler.go:122
overlayPath := filepath.Join(cacheDir, "local-overlay.idx")
multiIdx := catalog.NewMultiIndexWithOverlay(bbIdx, osvAdapter, socketAdapter, overlayPath)
defer func() {
    if multiIdx.Overlay != nil {
        _ = multiIdx.Overlay.Close()
    }
}() // do NOT call multiIdx.Close() — it double-closes bbIdx, which has its own defer
```

### Fuzz-gate template for the receive-side parser (SDEF-01)
```go
// Source: internal/aggregate/push_parser_fuzz_test.go (existing, CI release gate) — the
// exact structure to mirror for internal/corpus/receive_parser_fuzz_test.go
//go:build fuzz

func FuzzParseReceivedEnvelope(f *testing.F) {
    f.Add([]byte(`{"signature":{...},"action_hint":"watch_and_block","signing":{...}}`))
    f.Add([]byte(`{}`))
    f.Add([]byte(``))
    // The Pitfall 5 case from the existing fuzz seed corpus — a raw non-const action_hint
    // smuggled past the typed ActionHint const at the JSON decode boundary:
    f.Add([]byte(`{"signature":{"package_or_extension_id":"npm:x","version":"1.0.0","behavior_signature_hash":"abc"},"action_hint":"auto_purge"}`))
    f.Fuzz(func(t *testing.T, data []byte) {
        _, _ = ParseReceivedEnvelope(bytes.NewReader(data)) // must never panic
    })
}
```
Wire into `.github/workflows/ci.yml` as a new `fuzz-receive-push` job, mirroring the existing `fuzz-push` job (lines 175-193) exactly (same `-tags fuzz -run ... -fuzz ... -fuzztime 30s` invocation, different package path `./internal/corpus/...`), and add it to the `needs:` list on the release-gate job (currently line 297: `needs: [fuzz, fuzz-ipc, fuzz-llamafirewall, fuzz-sentry, fuzz-push, test-eslogger-fields, coverage-floor, e2e]`).

### bbolt nonce store shape (recommended, no existing code — new pattern)
```go
// Recommended shape for internal/corpus/nonce_store.go (NEW file).
// Bucket: "nonces". Key: nonce (raw bytes/string). Value: issued_at (RFC3339, for pruning).
func (s *NonceStore) SeenThenAdd(nonce, issuedAtRFC3339 string, now time.Time, maxAgeSec int) (replay bool, err error) {
    err = s.db.Update(func(tx *bolt.Tx) error {
        b, e := tx.CreateBucketIfNotExists([]byte("nonces"))
        if e != nil {
            return e
        }
        if v := b.Get([]byte(nonce)); v != nil {
            replay = true
            return nil // already seen — do not re-add, do not error
        }
        // Prune within the SAME transaction (atomic with the add) — mirrors
        // aggregate.seenNonceSet.SeenThenAdd's cutoff math exactly.
        cutoff := now.Add(-time.Duration(maxAgeSec) * time.Second)
        c := b.Cursor()
        for k, v := c.First(); k != nil; k, v = c.Next() {
            t, perr := time.Parse(time.RFC3339, string(v))
            if perr == nil && t.Before(cutoff) {
                _ = b.Delete(k)
            }
        }
        return b.Put([]byte(nonce), []byte(issuedAtRFC3339))
    })
    return replay, err
}
```
**Caution:** an unbounded cursor scan on every write is O(n) in the number of stored nonces; at `MaxEnvelopeAgeSec` = 900s (15 min) default and a realistic fleet-push volume (rare, human-triggered confirmed-malicious events, not a high-frequency stream), this is not a performance concern, but note it explicitly in the plan so a reviewer doesn't need to re-derive that it's fine.

## State of the Art

| Old Approach | Current Approach | When Changed | Impact |
|--------------|------------------|---------------|--------|
| In-memory-only nonce replay defense (`internal/aggregate/ingest_guards.go`'s `seenNonceSet`) | Durable (bbolt) nonce store surviving restart | Phase 35 (this phase) — the aggregator's in-memory set was EXPLICITLY documented as a stopgap ("do NOT add bbolt or any other on-disk store here... Phase 35 will supersede this") | A restarted aggregator OR machine no longer re-accepts a previously-rejected replayed envelope; closes a real (if narrow — attacker needs a captured valid envelope AND a restart window) replay window |
| `onEvent` in `SSESubscribe` performs transport-only logging (T-34-16 stub) | `onEvent` performs full verify+actuate | Phase 35 (this phase) | The fleet-push containment loop becomes end-to-end functional for the first time; Phase 34's SSE client was deliberately shipped as a "half" |
| Local catalog overlay consulted only by `beekeeper check` | Consulted by `check`, `gateway`, `scan`, `watch` | Phase 35 (this phase closes the ACT-06/FRB-05 carry-forward) | A confirmed-malicious overlay entry (from either the local corpus loop OR now the fleet push) is enforced everywhere a package/extension could be introduced, not only at agent-tool-call time |

**Deprecated/outdated:** none — this phase does not remove or replace any existing shipped behavior; it is additive.

## Assumptions Log

| # | Claim | Section | Risk if Wrong |
|---|-------|---------|---------------|
| A1 | `bbolt.Open` with a short `Options.Timeout` is the correct way to fail fast on lock contention rather than hang indefinitely, and this failure should be treated as fail-closed (reject the envelope) rather than fail-open (skip the replay check) | Pitfall 3 | If assumed wrong and the plan instead lets a nonce-store-unavailable condition silently skip the replay check, a captured envelope becomes replayable during any window the store is locked/corrupted — directly undermines PUSH-05 |
| A2 | "Scoped scan" (ACT-01) is correctly interpreted as a post-filter over the existing full-inventory `CrossReference` stream, not a new scanner subprocess mode, since neither `bumblebee` nor `pollen` expose a single-package query CLI flag | Pitfall 5, Architecture Patterns | If the actual intent was a genuinely fast, inventory-independent single-package lookup, the recommended approach still shells out to the full scanner and filters after — functionally correct but not "fast"; should be confirmed with the maintainer/CONTEXT if performance at scan-time matters for this phase |
| A3 | `internal/watch/crossref.go`'s `CrossReference` (used by BOTH the existing scan-hit first-responder loop and the new ACT-01 scoped-scan actuator) should NOT be overlay-wired, to avoid a same-pass feedback loop, mirroring the 260615-ky4 quick task's stated rationale for the daemon's adjudication re-query index | Pattern 4 Landmine, Open Questions | If wrong, ACT-06 could be read as requiring `crossref.go` too (the requirement text says "the `beekeeper watch` surface", and `crossref.go` IS internal to `beekeeper watch`'s first-responder machinery, distinct from `handler.go`'s live extension-drop-in path) — this should be explicitly confirmed during planning/discuss-phase rather than silently decided by the planner |
| A4 | The IPC `CmdWatchArm` payload should carry (at minimum) `Package`, `ExpectedProcess`, `InstalledPath` — mirroring `sentry.TargetList.AddTarget(name, path, expectedProcess)`'s existing three fields — rather than a full `PushEnvelope` | Architecture (IPC section) | If the actual Sentry rule-evaluation needs richer context (e.g. the behavior-signature hash for correlation), the payload shape would need extending; low risk since Sentry rules are documented as PID/process-name matching only (`TargetList.MatchesPID`), not content-based |
| A5 | A new audit `record_type` (e.g. `"fleet_push_quarantine"`) should be introduced to distinguish fleet-triggered actuation from local corpus-triggered actuation (`"catalog_quarantine"`) in forensic logs, rather than reusing the existing types verbatim | Pattern 3 | Low risk either way — reusing existing types is simpler and the TUI needs zero changes either way (Pattern 3), but forensic distinguishability (was this quarantine caused by MY corpus or a FLEET push?) may matter for the Phase 36 blast-radius audit; should be confirmed during planning |

**If this table is empty:** N/A — see entries above; all are genuine open design choices this research identified but did not have authority to lock, not gaps in verification confidence.

## Open Questions (ALL RESOLVED during planning — 2026-07-07)

> **RESOLVED (encoded in plans 35-02/35-04/35-06/35-07):**
> - **Q1 — crossref.go overlay wiring:** OUT OF SCOPE. `internal/watch/crossref.go` (and `cmd/beekeeper/catalogs_daemon.go`) stay plain `NewMultiIndex`; ACT-06 wires exactly gateway/scan/watch. Exclusion documented as a prohibition in 35-06.
> - **Q2 — `ReceiveAndActuate` location:** `cmd/beekeeper/fleet_actuate.go` (confirmed `internal/watch` → `internal/corpus` cycle). The nonce store + pure parse/verify helpers stay in `internal/corpus`; only the fan-out orchestration lives in `cmd/beekeeper`.
> - **Q3 — `CmdWatchArm` contract:** a bare "reload targets now" signal (no payload) reusing the existing file-based target-list mechanism; best-effort / non-fatal across all three per-OS daemons.

1. **Should `internal/watch/crossref.go`'s `CrossReference` (used by the ACT-01 scoped-scan actuator) consult the overlay?**
   - What we know: The three OTHER `beekeeper watch`/`scan`/`gateway` surfaces clearly need the swap (ACT-06's literal text). `crossref.go` is a shared internal helper, not a top-level command surface, and wiring it risks a same-pass feedback loop the 260615-ky4 plan explicitly warned against for a structurally similar index (the daemon's re-query index).
   - What's unclear: Whether "the `beekeeper watch` surface" in ACT-06's wording is meant to include `crossref.go` (it IS invoked by `beekeeper catalogs sync`'s first-responder pass and by the new ACT-01 actuator, both of which run under the "watch" umbrella) or only `handler.go`'s live per-extension-drop handler.
   - Recommendation: Treat `crossref.go` as explicitly OUT OF SCOPE for this phase's overlay wiring (Assumption A3), and note it in the phase's carried-forward backlog if the maintainer disagrees during discuss-phase.

2. **Where should the new `ReceiveAndActuate` orchestration function live — `internal/corpus` or a new `internal/actuate` package?**
   - What we know: `internal/corpus` already owns `SSESubscribe`, `VerifyEnvelopeSignature`, and the `PushEnvelope` type — putting the actuator there keeps everything envelope-related in one package. But `internal/corpus`'s existing doc comment says it is "PURE: no I/O, no goroutines, no side effects" for the SCHEMA/types portion (though `sse_client.go`, `push_client.go`, `signer.go` in the SAME package already do I/O — the purity claim applies only to `types.go`/`action_hint.go`/`scope.go`, not the whole package).
   - What's unclear: Whether adding a function that calls INTO `internal/watch`, `internal/catalog`, `internal/ipc`, and `internal/sentry` (a wide fan-out of dependencies) from `internal/corpus` creates an import-graph shape the codebase would rather avoid (e.g. does `internal/watch` or `internal/catalog` already import `internal/corpus`, which would create a cycle if `internal/corpus` then imported them back?).
   - Recommendation: Before finalizing file placement, run `go list -deps ./internal/watch/... ./internal/catalog/... ./internal/ipc/... ./internal/sentry/...` and confirm none of them import `internal/corpus` (a quick check: `internal/watch/firstresponder.go` already imports `internal/corpus` for `corpus.ReadMaliciousRecords`/`corpus.PushEnvelope` — so `internal/corpus` → `internal/watch` WOULD be a cycle). **This means `ReceiveAndActuate` must NOT live in `internal/corpus`** if it needs to call `watch.RunFirstResponder`/`watch.CrossReference` — it should live in `cmd/beekeeper` (a new file, e.g. `cmd/beekeeper/fleet_actuate.go`) alongside `maybeStartSSESubscribe`, which already imports both `internal/corpus` and `internal/watch` without a cycle. The nonce store and the pure parse/verify helpers can still live in `internal/corpus`; only the top-level orchestration that fans out to `watch`/`catalog`/`ipc`/`sentry` needs to be in `cmd/beekeeper`.

3. **Exact `CmdWatchArm` response contract on the 3 per-OS daemons — should linux/darwin/windows all respond identically, or does the differing rule-evaluation shape (eBPF vs eslogger vs ETW) require per-OS payload differences?**
   - What we know: All three daemons dispatch `ipc.IPCCommand` through the SAME `ipc.CommandKind` switch shape (`case ipc.CmdStatusRequest: ...`), and all three already consume the SAME `sentry.TargetList`/`AddTarget`/`MatchesPID` cross-platform types (`internal/sentry/targets.go` has no per-OS build tags).
   - What's unclear: Whether `CmdWatchArm`'s handler in each of the 3 daemon files needs OS-specific logic beyond "reload/merge the target list in memory," or whether the existing 60-second-reload mechanism (`correlationEngineLoop`'s periodic `sentry.LoadTargets(targetsPath)`) is sufficient and `CmdWatchArm`'s only job is to trigger an OUT-OF-BAND immediate reload (write the file via the SAME `AddTarget`+`SaveTargets` path the first-responder already uses, then send `CmdWatchArm` purely to skip the up-to-60s wait).
   - Recommendation: Design `CmdWatchArm` as a thin "reload targets now" signal (no payload needed beyond the command itself, OR a minimal payload used only for the daemon's own audit/log line) rather than a payload that mutates daemon state directly — this reuses the EXISTING file-based target-list mechanism (already tested, already cross-platform) and only adds the "don't wait up to 60s" latency improvement, which is a much smaller and lower-risk piece of new daemon code across 3 platforms.

## Environment Availability

| Dependency | Required By | Available | Version | Fallback |
|------------|------------|-----------|---------|----------|
| `go.etcd.io/bbolt` (Go module) | PUSH-05 durable nonce store | ✓ (resolved via Go module proxy) | v1.5.0 | — |
| Race detector (`go test -race`) | Verifying concurrent bbolt access / IPC dispatch safety | ✗ on this Windows dev machine (no cgo toolchain — same gap Phase 34's summary already noted) | — | CI (`ubuntu-latest`/`macos-latest`) runs `-race`; rely on CI for this verification, as Phase 34 did |
| A running Sentry daemon (linux/darwin/windows) for a live `CmdWatchArm` round-trip test | ACT-02 integration test | ✗ interactively on this dev machine (Sentry daemons require elevated/platform-specific setup per CLAUDE.md's Sentry elevation model) | — | Unit-test the IPC dispatch logic with a fake `net.Conn` pair (mirrors existing `internal/ipc/server_test.go`/`client_test.go` patterns); reserve live-daemon verification for CI's OS-specific integration test tier |
| `bumblebee`/`pollen` scanner binary on PATH | ACT-01 scoped scan (via `CrossReference`) | Depends on dev machine state — `internal/watch/crossref.go`'s `crossRefPollenFn` already gracefully degrades to "no hits" when absent (`resolveCrossRefScanner` returns `exec.ErrNotFound` → `(nil, false)` → `pkgRecords` stays empty → `CrossReference` returns `(nil, nil)`) | — | Existing graceful-degrade behavior is sufficient; no new fallback needed |

**Missing dependencies with no fallback:** none — every gap above has an existing or CI-based fallback.

**Missing dependencies with fallback:** race-detector verification (defer to CI, matching Phase 34's precedent); live Sentry daemon round-trip (unit-test the dispatch logic locally, defer live-daemon proof to CI's per-OS integration tier).

## Validation Architecture

### Test Framework

| Property | Value |
|----------|-------|
| Framework | Go stdlib `testing` (+ `go test -fuzz` native fuzzing) |
| Config file | none — no `pytest.ini`/`jest.config` equivalent; test discovery is Go's standard `_test.go` convention |
| Quick run command | `go test ./internal/corpus/... ./internal/policy/... ./internal/catalog/... ./internal/ipc/... ./internal/sentry/... -count=1` |
| Full suite command | `go build ./... && go vet ./... && go test ./... -count=1` |

### Phase Requirements → Test Map

| Req ID | Behavior | Test Type | Automated Command | File Exists? |
|--------|----------|-----------|-------------------|-------------|
| PUSH-05 | Signature+freshness verify against a durable nonce store; replay after restart rejected, zero FS mutation/Sentry call | restart-integration | `go test ./internal/corpus/ -run TestNonceStoreSurvivesRestart -count=1` | ❌ Wave 0 |
| PUSH-05 | A verified-but-replayed envelope makes ZERO calls to the overlay writer / IPC client (assert via injectable seams returning call counts) | unit | `go test ./internal/corpus/... -run TestReceiveAndActuateRejectsReplay -count=1` (or in `cmd/beekeeper` if orchestration lives there per Open Question 2) | ❌ Wave 0 |
| ACT-01 | `source_count>=2` verified push triggers a scoped scan for the named package/version | unit | `go test ./internal/watch/... -run TestCrossReferenceScoped -count=1` | ❌ Wave 0 |
| ACT-02 | On a local hit, `CmdWatchArm` is sent over IPC (best-effort; unreachable daemon does not abort the pipeline) | unit | `go test ./internal/ipc/... -run TestCmdWatchArm -count=1` + `go test ./cmd/beekeeper/... -run TestActuateArmsSentryBestEffort -count=1` | ❌ Wave 0 |
| ACT-03 | Overlay entry written (allow→warn) on local hit; unsigned (`CatalogSignature==""`) | unit | `go test ./internal/catalog/... -run TestAddLocalOverlayEntry -count=1` (existing — reused, not new) | ✅ (existing `local_overlay_test.go`) |
| ACT-03 | The watcher (post-ACT-06 wiring) blocks/quarantines a subsequent install attempt matching the overlay entry | integration | `go test ./internal/watch/... -run TestHandleNewExtensionOverlayHit -count=1` | ❌ Wave 0 |
| ACT-04 | Local hit produces a quarantine entry + audit record the TUI renders with the existing coral/red palette; purge never called | unit + human-check | `go test ./cmd/beekeeper/... -run TestFleetPushArmsQuarantineCard -count=1` (mirrors 24-03's `TestRunCatalogsSyncFirstResponder`) + `grep -rn 'quarantine\.Purge' <new files>` returns 0 | ❌ Wave 0 |
| ACT-05 | `source_count==1` → watch-only tier; `source_count>=2` → enforce tier; `confidence_tier` field never read for the decision | unit | `go test ./internal/policy/... -run TestConfidenceTierFromCount -count=1` | ❌ Wave 0 |
| ACT-06 | Overlay consulted by gateway/scan/watch (grep gate + live-path test per surface, mirroring 260615-ky4's `TestRunCheckLocalOverlayEscalates` pattern) | unit (per surface) | `go test ./internal/gateway/... ./internal/scan/... ./internal/watch/... -run "OverlayEscalates" -count=1` | ❌ Wave 0 |
| SDEF-01 | Receive-side `action_hint` string-equality allowlist; non-`watch_and_block` rejected with zero FS mutation | unit + fuzz (release gate) | `go test ./internal/corpus/... -run TestParseReceivedEnvelopeActionHint -count=1` + `go test -tags fuzz -run FuzzParseReceivedEnvelope -fuzz FuzzParseReceivedEnvelope -fuzztime 30s ./internal/corpus/...` | ❌ Wave 0 |

### Sampling Rate

- **Per task commit:** `go build ./... && go vet ./<changed packages>/...` + the specific new/changed test(s), `-count=1`
- **Per wave merge:** `go build ./... && go vet ./... && go test ./... -count=1` (full suite)
- **Phase gate:** Full suite green + `go test -tags fuzz -run FuzzParseReceivedEnvelope -fuzz FuzzParseReceivedEnvelope -fuzztime 30s ./internal/corpus/...` green (seed corpus, not full continuous fuzzing) + `grep -rn 'NewMultiIndex(' --include=*.go` audited (no unintended plain-`NewMultiIndex` production call site remains) before `/gsd-verify-work`

### Wave 0 Gaps

- [ ] `internal/corpus/nonce_store.go` + `internal/corpus/nonce_store_test.go` — new bbolt-backed durable nonce store; needs a genuine close-reopen-same-file restart test (open DB, write nonce, `Close()`, `Open()` again on the SAME path, assert the nonce is still present and replay is rejected)
- [ ] `internal/corpus/receive_parser.go` + `internal/corpus/receive_parser_fuzz_test.go` — bounded parse + `//go:build fuzz` release-gate target (SDEF-01), mirroring `internal/aggregate/push_parser.go`/`push_parser_fuzz_test.go`
- [ ] `internal/ipc/proto_test.go` — extend the existing `CommandKind` round-trip table test (`proto_test.go:15-16` already enumerates the 4 existing commands) to include `CmdWatchArm`; extend `internal/ipc/proto_fuzz_test.go`'s seed corpus with a `CmdWatchArm` example (the existing `FuzzIPCMessage` gate should exercise the new command for free once the seed is added)
- [ ] `.github/workflows/ci.yml` — new `fuzz-receive-push` job (mirror `fuzz-push`, lines 175-193) + add it to the release-gate `needs:` list (currently line 297)
- [ ] `internal/policy/corroboration_test.go` — new `TestConfidenceTierFromCount` covering the extracted pure function at the `count == BlockAt-1`/`count == BlockAt` boundary (mirrors the existing boundary-testing style already in this file, e.g. `TestValidateCorroborationThresholdsRejectsBlockAtZero`)
- [ ] Framework install: none — no new test framework, only new test FILES within the existing `go test` convention

## Security Domain

### Applicable ASVS Categories

| ASVS Category | Applies | Standard Control |
|---------------|---------|-----------------|
| V2 Authentication | yes | Envelope signature verification against the PINNED org public key (`corpus.VerifyEnvelopeSignature` + `OrgSigningPublicKeyPath`, never a key embedded in the envelope itself) |
| V3 Session Management | no | No session concept on this path (stateless SSE frames + one-shot IPC commands) |
| V4 Access Control | yes | The overlay/IPC/quarantine writes must remain owner-only (`platform.SetOwnerOnly`, already enforced by `AddLocalOverlayEntry`); the bbolt DB file must be created with restrictive permissions (`bbolt.Open(path, 0600, opts)`) |
| V5 Input Validation | yes | Bounded JSON parse (`maxPushBody`-equivalent cap on the receive-side parser, mirroring `aggregate.parsePushEnvelope`'s bounds exactly) |
| V6 Cryptography | yes | Reuse `crypto/ed25519` via the existing `corpus.VerifyEnvelopeSignature` — never a new crypto primitive |
| V13 API and Web Service | n/a (partial) | The IPC protocol is not a web API, but the same "never trust a length header without a hard cap" discipline (`ipc.maxMessageSize`, 64KB) already applies and must be preserved for any new `CmdWatchArm` payload |

### Known Threat Patterns for this stack

| Pattern | STRIDE | Standard Mitigation |
|---------|--------|---------------------|
| Replayed push envelope (captured valid envelope re-sent after a restart) | Spoofing / Tampering | Durable bbolt nonce store (this phase); the in-memory-only defense was an explicitly documented gap |
| Envelope with `action_hint` smuggled past the typed `ActionHint` const via raw JSON | Tampering | String-equality check on `env.ActionHint` at the receive-side parser boundary, independent of the Go type system (SDEF-01) — mirrors the aggregator's SDEF-02 |
| Aggregator compromise asserting a false `confidence_tier="enforce"` with a low/forged `source_count` | Spoofing / Elevation of Privilege | Receiver re-derives the tier from `source_count` locally (ACT-05); if a compromised-but-still-org-key-holding aggregator sends `source_count: 1` with `confidence_tier: "enforce"`, the receiver still only watches (does not scan/overlay/quarantine) |
| Sentry daemon unavailable used as a way to suppress the "real" containment action | Denial of Service | `CmdWatchArm` delivery is best-effort by design — the actual enforcement (overlay write + watcher block, ACT-03) does NOT depend on Sentry being reachable, so an attacker cannot suppress containment merely by killing the Sentry daemon |
| bbolt DB file readable/writable by a non-owner local user | Tampering / Information Disclosure | Open with `0600`, and apply the same `platform.SetOwnerOnly` post-write hardening pattern used by every other StateDir artifact (`local-overlay.json`, `corpus-signing.key`, etc.) |

## Sources

### Primary (HIGH confidence)
- Direct codebase reads (this repository, commit history through 2026-07-07): `internal/aggregate/{push_handler,push_parser,ingest_guards,fleet,signer}.go`, `internal/corpus/{types,sse_client,verify_envelope,action_hint,signer}.go`, `internal/catalog/{local_overlay,multi}.go`, `internal/ipc/{proto,server,client}.go`, `internal/sentry/{targets,linux/daemon}.go`, `internal/watch/{firstresponder,handler,crossref}.go`, `internal/scan/scanner.go`, `internal/tui/quarantine_panel.go`, `internal/policy/corroboration.go`, `internal/config/{config,layered}.go`, `cmd/beekeeper/main.go`, `.github/workflows/ci.yml`
- `.planning/quick/260615-ky4-.../260615-ky4-PLAN.md` — the FRB-05 fix plan, the direct precedent for ACT-06
- `.planning/phases/24-first-responder-corpus-binding/24-03-PLAN.md` — the First Responder wiring precedent for ACT-03/ACT-04
- Go module proxy (`go list -m -versions`/`go list -m -json go.etcd.io/bbolt@v1.5.0`) — bbolt version/GoVersion/Origin verification, 2026-07-07

### Secondary (MEDIUM confidence)
- `.planning/STATE.md`, `.planning/ROADMAP.md`, `.planning/REQUIREMENTS.md` — phase scope, success criteria, requirement text (project-internal documents, not third-party docs, but authoritative for THIS project's decisions)

### Tertiary (LOW confidence)
- None — no WebSearch-only claims were needed for this phase; every technical claim was verifiable directly against the codebase or the Go module proxy.

## Metadata

**Confidence breakdown:**
- Standard stack: HIGH — one new dependency (bbolt), verified against the authoritative Go module proxy with exact Go-version match to this repo
- Architecture: HIGH — every pattern is a direct, cited reuse of already-shipped, already-tested code in this exact repository; the only genuinely novel design decision (bbolt schema, `CmdWatchArm` payload shape) is called out explicitly in Open Questions rather than asserted as fact
- Pitfalls: HIGH — 5 pitfalls are all derived from documented lessons already recorded in this repository's own commit history/plan files (the FRB-05 blocker, the T-34-16 stub note, the aggregator's explicit "Phase 35 will supersede this" comments) — these are not speculative

**Research date:** 2026-07-07
**Valid until:** 30 days (stable — this phase's scope depends only on this repository's own already-merged code and one pinned Go module version, not on any fast-moving external API)
