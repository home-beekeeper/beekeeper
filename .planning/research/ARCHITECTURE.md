# Architecture Research — v1.6.0 Push/Aggregator Integration

**Domain:** Beekeeper v1.6.0 "Corpus Flywheel / Team-Enterprise First Responder"
**Researched:** 2026-06-30
**Confidence:** HIGH — based on direct source reading of all named files

---

## How the Push / Aggregator Layer Integrates with the Existing Architecture

This document answers the five integration questions for the roadmapper, names every new and modified component, maps the end-to-end data flow, specifies the key-management model, explains the offline fallback, and calls out where the three invariants (enforcement stays local, push off hot path, pure libs untouched) are preserved at each seam.

---

## System Overview

```
┌─────────────────────────────────────────────────────────────────────┐
│  MACHINE A (adjudicating)                                           │
│                                                                     │
│  beekeeper check hot path  ──→  RunCheck (handler.go)              │
│     (UNCHANGED, fail-closed)        │                               │
│                                writeAuditWithAC                    │
│                                     │ best-effort                  │
│                                writeCorpusRecordDirect             │
│                                (AppendCorpusRecordLine)            │
│                                     │                               │
│  runCatalogsSync (daemon loop)──→  RunAdjudicationBatch            │
│  cmd/beekeeper/catalogs_daemon.go        │                          │
│                                (adjudicator.go — off hot path)     │
│                                     │ newly confirmed malicious     │
│  [NEW] PushClient ←─────────────────┘                              │
│  corpus/push_client.go              │                               │
│     SignEnvelope(env, enrollmentKeyPath)  ← corpus/signer.go       │
│     (Issuer = machineID, populated SigningBlock)                    │
│           │                                                         │
│           └──── HTTP POST /api/v1/push ──────────────────────┐     │
└──────────────────────────────────────────────────────────────│─────┘
                                                               │
┌──────────────────────────────────────────────────────────────▼─────┐
│  ORG AGGREGATOR SERVER  (self-hosted, new subcommand)              │
│                                                                     │
│  [NEW] internal/aggregate/server.go                                │
│  [NEW] internal/aggregate/ingester.go                              │
│     VerifyEnvelopeSignature(env, machinePublicKey)                 │
│     nonce registry (replay guard)                                  │
│     accumulateCorroboration per pkgID+version                      │
│                                                                     │
│  [NEW] internal/aggregate/corroborator.go                          │
│     1 machine-source  → ConfidenceTier = "watch"                   │
│     2+ machine-sources → ConfidenceTier = "enforce"                │
│     delegates to policy.CorroborateOutcome — pure lib untouched    │
│                                                                     │
│  [NEW] internal/aggregate/signer.go                                │
│     SignEnvelope(fanoutEnv, orgKeyPath)                            │
│     Issuer = "org:<aggregator-id>", fresh nonce per fan-out        │
│                                                                     │
│  [NEW] internal/aggregate/fanout.go                                │
│     HTTP POST /api/v1/receive → each enrolled machine              │
│                                                                     │
│  [NEW] beekeeper aggregate serve  (Cobra subcommand)               │
└────────────────────────────────────────────────────────────────────┘
                     │ fan-out (signed PushEnvelope)
       ┌─────────────┴──────────────────────┐
       ▼                                    ▼
┌──────────────────────────┐  ┌─────────────────────────────────────┐
│  MACHINE B               │  │  MACHINE C ... N                    │
│  [NEW] push_receiver.go  │  │  (same pattern)                     │
│  corpus/push_receiver.go │  └─────────────────────────────────────┘
│  VerifyEnvelopeSignature(env, orgPublicKey)
│  nonce ring (replay guard)
│  IssuedAt window check
│       │
│  [NEW] receiver_actuator.go
│  corpus/receiver_actuator.go
│     a. catalog.AddLocalOverlayEntry     ← local_overlay.go (EXISTING)
│     b. ipc.Encode(CmdWatchArm)          ← ipc/proto.go (MODIFIED)
│     c. internal/watch block registration
│     d. TUI quarantine card arm          ← internal/tui (EXISTING)
│     e. audit record (push_received)     ← internal/audit (EXISTING)
│
│  Enforcement hot path: UNCHANGED
│  RunCheck reads local mmap + overlay via NewMultiIndexWithOverlay
│  → overlay now contains the push-received entry
└──────────────────────────────────────────────────────────────────┘
```

---

## Component Boundaries

### 1. New Components

| Component | Package / File | Responsibility | On Hot Path? |
|-----------|---------------|----------------|--------------|
| Push client | `internal/corpus/push_client.go` | Reads adjudicated-malicious corpus records; calls `SignEnvelope` with enrollment key; HTTP-POSTs `PushEnvelope` to aggregator | NO — called from `runCatalogsSync` daemon loop |
| Aggregator server | `internal/aggregate/server.go` | HTTP listener for `/api/v1/push` (inbound from machines) and management API | NO — separate long-lived process |
| Aggregator ingester | `internal/aggregate/ingester.go` | Validates inbound envelopes, accumulates per-package corroboration across machines | NO |
| Aggregator corroborator | `internal/aggregate/corroborator.go` | Fleet-level 2FA corroboration; delegates to `policy.CorroborateOutcome` | NO |
| Aggregator org-signer | `internal/aggregate/signer.go` | Re-signs fan-out `PushEnvelope` with org aggregator Ed25519 key | NO |
| Fan-out client | `internal/aggregate/fanout.go` | HTTP-POSTs signed fan-out envelopes to enrolled machine endpoints | NO |
| Push receiver | `internal/corpus/push_receiver.go` | HTTP server on each machine: verifies `SigningBlock` against pinned org public key, checks nonce ring, dispatches to actuator | NO — separate goroutine in `beekeeper catalogs daemon` or standalone `beekeeper push-receive serve` |
| Receive-side actuator | `internal/corpus/receiver_actuator.go` | Arms local overlay + Sentry watch via IPC + watch block + First Responder card | NO — called from push receiver |
| Enrollment key helper | `internal/corpus/enrollment.go` | `LoadOrCreateEnrollmentKey(keyPath)` — separate from the local-only corpus signing key in `signer.go`; this key is the per-machine identity for push auth | NO |
| Envelope verifier | `internal/corpus/verify_envelope.go` | `VerifyEnvelopeSignature(env PushEnvelope, pubKey ed25519.PublicKey) bool` — parallel to `catalog.VerifySignatureWithKey` but operates on `PushEnvelope`; reuses `canonicalSigningInput` from `signer.go` (same package) | NO |

### 2. Modified Components

| Component | Package / File | What Changes |
|-----------|---------------|--------------|
| IPC protocol | `internal/ipc/proto.go` | Add `CmdWatchArm CommandKind = "watch_arm"`, `WatchArmCommand{PackageID, Version, ConfidenceTier}`, `WatchArmResponse` |
| Sentry daemon handlers | `internal/sentry/linux/daemon.go`, `darwin/daemon.go`, `windows/daemon.go` | Add `CmdWatchArm` handling: update `RuleConfig.Targets` with the flagged package, tighten event thresholds to 1 for that package |
| Cobra wiring | `cmd/beekeeper/main.go` | Add `beekeeper aggregate serve`, `beekeeper enroll`, `beekeeper push-receive serve` subcommands |
| Catalogs daemon | `cmd/beekeeper/catalogs_daemon.go` (where `runCatalogsSync` lives) | After `RunAdjudicationBatch` returns, call `PushNewlyConfirmed(ctx, cfg, corpusPath)` from the push client (no-op when `AggregatorURL` is empty) |
| Config | `internal/config/` | Add `PushConfig { AggregatorURL, EnrollmentKeyPath, OrgPublicKeyPath, PushEnabled, ReceiveListenAddr, MaxEnvelopeAgeSec }` to `Config` |
| Local overlay | `internal/catalog/local_overlay.go` | Potentially raise `maxOverlayEntries` cap or introduce a second `push-overlay.json/idx` pair so fleet push entries can be independently managed; `NewMultiIndexWithOverlay` may need to accept multiple overlay paths |

### 3. Explicitly Unmodified Components

| Component | Why Untouched |
|-----------|---------------|
| `internal/check/handler.go` `RunCheck` | Enforcement hot path must not be touched; reads the overlay via `NewMultiIndexWithOverlay` which already picks up actuator-written entries |
| `internal/policy/` (all files) | Pure function library, no I/O, no goroutines — the aggregator corroborator and actuator consume it as a library |
| `internal/pkgparse/`, `internal/posture/` | Pure function libraries — unchanged |
| `internal/corpus/types.go` | Schema frozen at `CorpusSchemaVersion 1.0`; the `SigningBlock` stub defined here is exactly what gets populated at transport time |
| `internal/corpus/signer.go` | `SignEnvelope` and `canonicalSigningInput` are reused as-is; `enrollment.go` calls the same primitive with a different key path |
| `internal/corpus/emitter.go` | `BuildPushEnvelope` (ENV-02 purge gate) is called by the push client as-is; the `ActionHint` compile guard remains |
| `internal/corpus/adjudicator.go` | `RunAdjudicationBatch` is called from `runCatalogsSync` exactly as today; the push client runs after it, not inside it |
| `internal/catalog/local_overlay.go` functions | `AddLocalOverlayEntry` is called from the receive-side actuator as-is; no behavior change to the function |
| `internal/catalog/sync.go` | `SyncConditional` is the offline fallback as-is |
| `internal/audit/` | Unchanged; the push receiver writes `push_received` records via existing `audit.NewWriter` |

---

## End-to-End Data Flow

```
[Machine A — adjudicating machine]

  1. beekeeper check (hot path — per tool call, one-shot process)
     RunCheck → policy.Evaluate → writeAuditWithAC
                                       └─ writeCorpusRecordDirect
                                          AppendCorpusRecordLine
                                          → ~/.beekeeper/corpus/beekeeper-corpus.ndjson
                                             TrueLabel = "unresolved", envelope shape frozen

  2. runCatalogsSync (daemon loop — off hot path, periodic, default 1h)
     │
     ├─ catalog.SyncConditional      ← HTTP Bumblebee pull (existing, unchanged)
     │
     └─ corpus.RunAdjudicationBatch  ← reads corpus NDJSON, assigns TrueLabel
            │  (adjudicator.go — existing, unchanged)
            │  superseding CorpusRecord appended for each newly adjudicated record
            │
            └─ [NEW] corpus.PushNewlyConfirmed(ctx, cfg, corpusPath)
                   Reads CorpusRecords where TrueLabel == "malicious"
                   and push_sent == false (new field or separate push-cursor file)
                   │
                   ├─ corpus.BuildPushEnvelope(rec, adjResult)  ← emitter.go (existing)
                   │     ENV-02 purge gate: auto_purge never present
                   │     ActionHint = ActionHintWatchAndBlock (typed const, compile guard)
                   │
                   └─ corpus.SignEnvelope(env, cfg.Push.EnrollmentKeyPath)
                            ← signer.go primitive (existing), new key path
                            SigningBlock populated:
                              Issuer    = "machine:<machineID>"
                              Signature = ed25519.Sign(enrollmentPriv, canonicalSigningInput)
                              IssuedAt  = time.Now().UTC().RFC3339
                              Nonce     = csprng 16 bytes

                   HTTP POST https://<AggregatorURL>/api/v1/push
                   Body: PushEnvelope (JSON), SigningBlock populated

[Org Aggregator Server — self-hosted, beekeeper aggregate serve]

  3. /api/v1/push handler (internal/aggregate/ingester.go) [NEW]
     │
     ├─ corpus.VerifyEnvelopeSignature(env, machinePublicKey)
     │     ← verify_envelope.go [NEW]; rejects if:
     │       - ed25519.Verify fails
     │       - machineID unknown (not enrolled)
     │       - nonce replayed in aggregator nonce registry
     │
     ├─ accumulateCorroboration(pkgID, version, machineID, env.SourceCount)
     │     in-memory map or persistent aggregator DB, keyed by
     │     EnvelopeSignature.BehaviorSignatureHash + PackageOrExtensionID + Version
     │
     └─ policy.CorroborateOutcome(machineSourceList, thresholds)
              ← internal/policy pure lib; called by aggregator, never by check hot path
              SourceCount = distinct enrolled machine-sources that pushed for this pkgID+version
              ConfidenceTier:
                SourceCount == 1  → "watch"   (detection + arms cards, no block)
                SourceCount >= 2  → "enforce"  (blocks new agent pulls of that version)

  4. When tier determined (or when corroboration crosses the enforce boundary):
     │
     ├─ aggregate.BuildFanoutEnvelope(env, aggregatedSourceCount, tier) [NEW]
     │     Same PushEnvelope shape, ConfidenceTier updated, SourceCount = fleet total
     │
     ├─ aggregate.SignEnvelope(fanoutEnv, orgKeyPath) [NEW]
     │     SigningBlock:
     │       Issuer    = "org:<aggregator-id>"   (from config)
     │       Signature = ed25519.Sign(orgPrivKey, canonicalSigningInput(fanoutEnv))
     │       IssuedAt  = time.Now().UTC().RFC3339
     │       Nonce     = csprng 16 bytes (FRESH PER MACHINE — no nonce reuse)
     │
     └─ For each enrolled machine's ReceiveListenAddr:
           HTTP POST https://<machineReceiveAddr>/api/v1/receive
           Body: signed PushEnvelope (unique nonce per machine)

[Machine B, C ... N — receiving machines]

  5. /api/v1/receive handler (internal/corpus/push_receiver.go) [NEW]
     │
     ├─ corpus.VerifyEnvelopeSignature(env, cfg.Push.OrgPublicKey)
     │     ← verify_envelope.go [NEW]; rejects if:
     │       - ed25519.Verify fails against pinned org public key
     │       - Nonce seen in receiver nonce ring (replay guard)
     │       - IssuedAt older than cfg.Push.MaxEnvelopeAgeSec (e.g. 300s)
     │
     ├─ Write audit record: push_received (AuditRecord, best-effort)
     │     via audit.NewWriter (existing, unchanged)
     │
     └─ corpus.receiverActuate(env, cfg, stateDir) [NEW]

  6. receiverActuate — the four-step local arm sequence:
     │
     ├─ a. catalog.AddLocalOverlayEntry(catalogDir, entry)  ← local_overlay.go (EXISTING)
     │       entry.Ecosystem       = extracted from env.Signature.PackageOrExtensionID
     │       entry.Package         = extracted from env.Signature.PackageOrExtensionID
     │       entry.CatalogSignature = ""   (unsigned → warn-only per CTLG-07)
     │       entry.CatalogSource   = "push-overlay"
     │       RESULT: next beekeeper check invocation reads updated overlay via
     │               NewMultiIndexWithOverlay → allow→warn escalation
     │       NOTE: overlay entries are unsigned → single source → warn-only by design.
     │             The watcher block (step c) is the enforce-tier containment mechanism.
     │             This is the design decision carried from v1.4.0: signing local overlay
     │             entries is the anti-poisoning tradeoff; deferred to hardening band.
     │
     ├─ b. ipc.Encode(conn, IPCCommand{Kind: CmdWatchArm,   ← ipc/proto.go (MODIFIED)
     │         Payload: WatchArmCommand{
     │           PackageID:      env.Signature.PackageOrExtensionID,
     │           Version:        env.Signature.Version,
     │           ConfidenceTier: env.ConfidenceTier,
     │         }})
     │         → Sentry daemon command loop adds entry to RuleConfig.Targets
     │           (TargetList field in sentry/types.go — existing field)
     │           Effect: single sensitive-file read or credential-CLI spawn from any PID
     │           whose lineage includes editor/agent exe and touches the flagged package
     │           fires SENTRY-001/006 immediately (threshold = 1)
     │
     ├─ c. internal/watch: register version-block rule for the flagged package+version
     │       Effect: watch daemon detects agent attempting to pull/install that version
     │       and blocks it (existing file-watcher infrastructure)
     │
     └─ d. TUI First Responder card arm for the flagged package
               ← Phase 24 existing binding (FRB-01/02)
               "Red = attacker, coral = Beekeeper response" TUI semantic preserved
               Purge stays a human-confirmed local keypress — never triggered by push

  Enforcement hot path after arm (unchanged):
     beekeeper check (next invocation, one-shot)
     → RunCheck reads local mmap (bumblebee.idx) + overlay (local-overlay.idx)
       via NewMultiIndexWithOverlay               ← handler.go line 243 (EXISTING, UNCHANGED)
     → overlay now contains the push-received entry → warn escalation
     → SPATH, self-protection, posture evaluations unchanged
     HOT PATH NEVER CALLS: push client, push receiver, aggregator, IPC, network

  Offline fallback (no aggregator / no push channel):
     PushNewlyConfirmed is a no-op when cfg.Push.AggregatorURL == ""
     push_receiver.go is not started when cfg.Push.ReceiveListenAddr == ""
     runCatalogsSync continues: SyncConditional (Bumblebee pull) + RunAdjudicationBatch
     local overlay continues from local adjudication (Phase 24 path, unchanged)
     RunCheck continues to protect against last synced catalog (existing guarantee)
```

---

## Key Management Model

### Key Inventory

| Key | Location | Holder | Purpose | Trust Scope |
|-----|----------|--------|---------|-------------|
| Local corpus signing key | `~/.beekeeper/corpus/corpus-signing.key` | Per machine, auto-generated by `LoadOrCreateSigningKey` | Local record integrity (v1 use only); NOT used for push auth | Local only — `Issuer: "local"` |
| Per-machine enrollment key | `~/.beekeeper/corpus/corpus-push-enrollment.key` (RECOMMENDED new path) | Per machine, auto-generated on first `beekeeper enroll` | Authenticates push payloads from this machine to the org aggregator; public key registered at enrollment | Org aggregator trusts it |
| Org aggregator signing key | `<aggregator-data>/org-signing.key` | Aggregator host only | Signs all fan-out `PushEnvelope` objects; never distributed to enrolled machines | Enrolled machines pin the public key |
| Org aggregator public key | `~/.beekeeper/config.json push.org_public_key` (base64 Ed25519 pubkey) | Every enrolled machine | Verifies aggregator-signed fan-out envelopes via `VerifyEnvelopeSignature` | Pinned at enrollment time; rotation requires re-enrollment |

**Key separation rationale:** The existing `corpus-signing.key` (`Issuer: "local"`) is for local-only integrity. Using it as the enrollment key would conflate local integrity with network identity and make enrollment key rotation dependent on the local record format. A dedicated `corpus-push-enrollment.key` at a distinct path is the correct design. `enrollment.go` calls `LoadOrCreateSigningKey` from the existing `signer.go` primitive with the new path — same function, different file argument, independent rotation lifecycle.

### How a Receiver Proves Aggregator Identity (and a Compromised Relay Cannot Forge)

```
Aggregator signs fan-out envelope:
  msg = canonicalSigningInput(env)   ← signer.go (existing, stable, same package)
      = JSON({signature_block, true_label, confidence_tier, source_count, scope, action_hint})
  sig = ed25519.Sign(orgPrivKey, msg)
  env.Signing = SigningBlock{
    Issuer:    "org:<aggregator-id>",
    Signature: hex(sig),
    IssuedAt:  RFC3339,
    Nonce:     hex(csprng-16-bytes),
  }

Receiver verifies (verify_envelope.go [NEW]):
  VerifyEnvelopeSignature(env, orgPublicKey):
    msg = canonicalSigningInput(env)      ← same deterministic function
    sig = hex.Decode(env.Signing.Signature)
    return ed25519.Verify(orgPublicKey, msg, sig)
  + nonce ring: nonce not seen in receiver ring within IssuedAt window
  + IssuedAt freshness: time.Since(parsed) < cfg.Push.MaxEnvelopeAgeSec

Why a compromised relay cannot forge:
  1. Relay does not hold the org aggregator Ed25519 private key
  2. canonicalSigningInput covers ALL enforcement-relevant fields: signature block
     (package ID, version, behavior hash, IOCs), true_label, confidence_tier,
     source_count, scope, action_hint
  3. ActionHint = ActionHintWatchAndBlock (typed const from Phase 22 — compile guard
     ensures this is the only legal value in Go's type system; no string-cast escape)
  4. A relay cannot substitute action_hint or confidence_tier without breaking the
     Ed25519 signature over the canonical input
  5. Nonce prevents replay: captured legitimate envelope cannot be re-sent
  6. IssuedAt window bounds replay even if nonce ring is reset
```

### Machine Enrollment Flow

```
beekeeper enroll --aggregator https://agg.example.com --token <admin-token>

  1. corpus.LoadOrCreateEnrollmentKey(cfg.Push.EnrollmentKeyPath)
     → generates Ed25519 keypair if absent, persists at 0600 via platform.SetOwnerOnly
  2. Determine machineID (HMAC-SHA256(enrollmentPubKey, hostname) or cfg field)
  3. HTTP POST https://agg.example.com/api/v1/enroll
     Headers: Authorization: Bearer <admin-token>
     Body: { machine_id: <machineID>, public_key: base64(enrollmentPubKey),
             receive_addr: cfg.Push.ReceiveListenAddr }
  4. Aggregator stores: enrolledMachines[machineID] = { pubKey, receiveAddr }
  5. Aggregator returns: { org_public_key: base64(orgPubKey), aggregator_id: "<id>" }
  6. Machine writes to config.json:
       push.org_public_key = base64(orgPubKey)
       push.push_enabled = true
```

---

## Offline Pull-Sync Fallback

This is the zero-code-change case. The existing `catalog/sync.go` path IS the fallback.

```
When cfg.Push.AggregatorURL == "" (no aggregator configured):
  runCatalogsSync runs as today:
    SyncConditional(ctx, httpClient, catalogDir, prevETag)  ← ETag-conditional Bumblebee pull
    RunAdjudicationBatch(ctx, corpusPath, ...)              ← local adjudication
    AddLocalOverlayEntry for confirmed-malicious records    ← local overlay (Phase 24)
    PushNewlyConfirmed → no-op (AggregatorURL is empty)

When aggregator URL is set but unreachable:
  PushNewlyConfirmed: HTTP POST fails → log to stderr, mark records for retry, continue
  push_receiver: not contacted → no fan-out received
  Fallback: local overlay from prior adjudication still consulted by RunCheck
  Catalog pull: SyncConditional continues independently against Bumblebee

Existing overlay read path (FRB-05 fix from v1.4.0 quick task 260615-ky4):
  handler.go lines 239-243:
    NewMultiIndexWithOverlay(bbIdx, osvAdapter, socketAdapter, overlayPath)
    overlayPath = filepath.Join(cacheDir, "local-overlay.idx")
  This is the SAME index rebuilt by AddLocalOverlayEntry in the actuator
  No change to handler.go — offline local protection and push-received protection
  share the exact same mmap read path
```

---

## Invariant Preservation Checklist

### Enforcement Stays Local

```
PRESERVED:

beekeeper check (per tool call, one-shot process) executes only:
  policy.Evaluate()       → pure, no I/O
  catalog mmap lookup     → local file, no network call (existing)
  overlay lookup          → local file, populated by actuator or local adjudication
  SPATH / self-protection → pure path evaluation
  posture evaluation      → local fetches, 3s bounded sub-context
  corpus write            → best-effort O_APPEND local file

NEVER called from RunCheck, finalizeWithAC, or writeAuditWithAC:
  push_client.go          ← daemon loop only
  push_receiver.go        ← separate goroutine / HTTP server
  aggregate/              ← separate aggregator process
  ipc.Encode(CmdWatchArm) ← receiver actuator only, not check handler
  HTTP calls to aggregator ← daemon loop only

Sentry arm via IPC:
  Sentry runs as a separate long-lived daemon (DETECTION-ONLY in all versions)
  IPC CmdWatchArm updates RuleConfig.Targets in the daemon's in-memory state
  Zero change to RunCheck hot path
```

### Push Off the Hot Path

```
PRESERVED:

runCatalogsSync (catalogs_daemon.go) — OS-scheduler driven, periodic:
  After RunAdjudicationBatch returns:
    PushNewlyConfirmed(ctx, cfg, corpusPath)
      → sequential corpus NDJSON scan (bounded, idle machine time)
      → SignEnvelope (Ed25519, ~microseconds)
      → HTTP POST (timeout-bounded, failure is best-effort)
  If HTTP POST fails: log, set retry flag, next daemon cycle retries
  A push failure NEVER changes beekeeper check behavior

push_receiver goroutine:
  Started independently by beekeeper catalogs daemon (or beekeeper push-receive serve)
  All I/O in this goroutine — never touches handler.go execution path
  The ONLY shared state the actuator writes:
    local-overlay.json/idx → atomic write via writeFileAtomic
    Sentry daemon in-memory RuleConfig → IPC to separate process
  handler.go reads overlayPath at startup of each one-shot invocation
  → atomic rename by writeFileAtomic ensures handler reads a complete index file
  → no torn-read race between actuator write and handler read
```

### Pure Libraries Untouched

```
PRESERVED:

internal/policy:
  aggregate/corroborator.go calls policy.CorroborateOutcome(...)
  corpus/push_client.go may call policy helpers for source count
  policy package never imports aggregate/, corpus/push_client, corpus/push_receiver
  Remains: no I/O, no goroutines, no side effects

internal/pkgparse:
  Unchanged. corpus/push_client.go may use it to extract ecosystem/package from
  PackageOrExtensionID string — same pure parsing, no new imports into pkgparse.

internal/posture:
  Unchanged. Posture evaluation stays in check/handler.go → posture_adapter.go only.

Import boundary (ADJ-01 / Pitfall 3, carried from v1.4.0):
  handler.go does NOT import: adjudicator.go, push_client.go, aggregate/, push_receiver.go
  This boundary already exists and must be maintained.
  v1.6.0 adds zero new imports to handler.go.
```

---

## New File Structure

```
internal/
  corpus/
    enrollment.go          [NEW] LoadOrCreateEnrollmentKey (separate key path from signer.go)
    verify_envelope.go     [NEW] VerifyEnvelopeSignature(env, pubKey) bool
    push_client.go         [NEW] PushNewlyConfirmed: sign + HTTP POST to aggregator
    push_receiver.go       [NEW] HTTP receiver: verify + nonce ring + dispatch to actuator
    receiver_actuator.go   [NEW] arm overlay + IPC watch-arm + watcher block + FR card
    # all existing files unchanged
  aggregate/               [NEW PACKAGE]
    server.go              HTTP server: /enroll + /api/v1/push + management
    ingester.go            validate inbound envelope, corroboration accumulation
    corroborator.go        fleet-level CorroborateOutcome wrapper
    signer.go              SignEnvelope with org key (fresh nonce per machine)
    fanout.go              HTTP POST to enrolled machine endpoints
    store.go               aggregator-side persistence (enrolled machines, corroboration state)
  ipc/
    proto.go               [MODIFIED] +CmdWatchArm, WatchArmCommand, WatchArmResponse
  sentry/
    linux/daemon.go        [MODIFIED] +CmdWatchArm handler → RuleConfig.Targets update
    darwin/daemon.go       [MODIFIED] same
    windows/daemon.go      [MODIFIED] same
  config/                  [MODIFIED] PushConfig struct added to Config

cmd/beekeeper/
  main.go                  [MODIFIED] +aggregate serve, +enroll, +push-receive serve subcommands
  catalogs_daemon.go       [MODIFIED] call PushNewlyConfirmed after RunAdjudicationBatch

~/.beekeeper/
  corpus/
    corpus-signing.key     existing — local-only integrity, NOT the push enrollment key
    corpus-push-enrollment.key  [NEW] — per-machine push identity
  config.json              [MODIFIED] push.* config fields
```

---

## Integration Seams — Named by Package and Function

| Seam | Existing Symbol | How v1.6.0 Uses It |
|------|----------------|---------------------|
| Corpus store read (push client) | `corpus.AppendCorpusRecordLine` → NDJSON file | Push client opens the same NDJSON with O_RDONLY; no new exported function needed |
| Envelope construction (push client) | `corpus.BuildPushEnvelope(rec, adjResult)` in `emitter.go` | Called by push client as-is; ENV-02 purge gate and typed ActionHint enforced |
| Envelope signing | `corpus.SignEnvelope(env, keyPath)` in `signer.go` | Called with enrollment key path (push client) and org key path (aggregator signer); same function, two callers |
| Canonical signing input (verifier) | `corpus.canonicalSigningInput(env)` in `signer.go` | `verify_envelope.go` is in `package corpus` so it calls the unexported function directly |
| Local overlay write (actuator) | `catalog.AddLocalOverlayEntry(catalogDir, e)` in `local_overlay.go` | Called from `receiverActuate`; existing function, new call site in push path |
| Overlay read (hot path) | `catalog.NewMultiIndexWithOverlay(...)` in `local_overlay.go`, wired in `handler.go` line 243 | Not touched — actuator writes the same file that handler already reads |
| IPC dispatch (Sentry arm) | `ipc.Encode(w, IPCCommand{...})` in `proto.go` | New command kind `CmdWatchArm`; existing Encode/Decode length-prefixed JSON framing unchanged |
| Sentry target tightening | `sentry.RuleConfig.Targets *TargetList` in `sentry/types.go` | Daemon's `CmdWatchArm` handler sets `Targets` entry; existing field, new population path |
| Corroboration logic (aggregator) | `policy.CorroborateOutcome(matches, thresholds)` | Aggregator corroborator calls it with machine-source inputs; pure lib contract preserved |
| First Responder card arm (actuator) | Phase 24 TUI quarantine card binding from `internal/tui` | `receiverActuate` calls the same arm function as local confirmed-malicious path; no new TUI API needed |

---

## Dependency-Ordered Build Sequence

### Phase A — Key Management + Config + Enrollment (no network enforcement yet)

Deliverables:
- `internal/corpus/enrollment.go` — `LoadOrCreateEnrollmentKey(keyPath string)`
- `internal/corpus/verify_envelope.go` — `VerifyEnvelopeSignature(env PushEnvelope, pubKey ed25519.PublicKey) bool`
- `internal/config/` — add `PushConfig`; merge into `LoadLayered`; config-schema-lock test updated
- `internal/aggregate/server.go` — `/api/v1/enroll` endpoint only (skeleton, no push yet)
- `internal/aggregate/store.go` — enrolled-machines map (JSON file, 0600 on aggregator host)
- `cmd/beekeeper/main.go` — wire `beekeeper aggregate serve` (enrollment only), `beekeeper enroll`

Gate: `beekeeper enroll` succeeds end-to-end; machine writes `org_public_key` to config; aggregator records machine's public key; `VerifyEnvelopeSignature` unit tests green including canonical-input stability tests.

Depends on: nothing new (reuses `signer.go` primitives, zero new external deps)

### Phase B — Push Client (machine → aggregator)

Deliverables:
- `internal/corpus/push_client.go` — `PushNewlyConfirmed(ctx, cfg, corpusPath)`:
  - sequential corpus scan for TrueLabel=malicious + push_sent=false
  - `corpus.BuildPushEnvelope` (existing) + `corpus.SignEnvelope` with enrollment key
  - HTTP POST to `/api/v1/push` (timeout: configurable, default 10s)
  - mark records as pushed (new `PushSentAt` field on `CorpusRecord` OR separate cursor file)
- `internal/aggregate/ingester.go` — `/api/v1/push` handler: verify machine signature, accumulate corroboration
- `internal/aggregate/corroborator.go` — fleet `CorroborateOutcome` wrapper
- `cmd/beekeeper/catalogs_daemon.go` — call `PushNewlyConfirmed` after `RunAdjudicationBatch`
- `cmd/beekeeper/main.go` — expand `beekeeper aggregate serve` with push ingestion

Gate: machine A adjudicates malicious → push client sends → aggregator ingests and logs corroboration. Push failure is best-effort (zero effect on `RunCheck` exit code). Fuzz: inbound push envelope parser.

Depends on: Phase A

### Phase C — Aggregator Fan-out + Org Signing

Deliverables:
- `internal/aggregate/signer.go` — re-signs fan-out envelope with org key (fresh nonce per machine)
- `internal/aggregate/fanout.go` — HTTP POST to each enrolled machine's `ReceiveListenAddr`
- `cmd/beekeeper/main.go` — full `beekeeper aggregate serve` (push + fan-out)

Gate: aggregator fan-out reaches machine B; fan-out envelope passes `VerifyEnvelopeSignature` at machine B; a relay-modified envelope (confidence_tier or action_hint tampered) fails verification.

Depends on: Phase A (org signing key), Phase B (inbound push + corroboration)

### Phase D — Receive-Side Actuator (local arm sequence)

Deliverables:
- `internal/corpus/push_receiver.go` — HTTP server: verify org signature + nonce ring + dispatch
- `internal/corpus/receiver_actuator.go` — `receiverActuate(env, cfg, stateDir)` (four-step arm)
- `internal/ipc/proto.go` — add `CmdWatchArm`, `WatchArmCommand`, `WatchArmResponse`
- `internal/sentry/{linux,darwin,windows}/daemon.go` — handle `CmdWatchArm`
- `cmd/beekeeper/main.go` — wire `beekeeper push-receive serve`

Gate: fan-out from aggregator → `push_receiver` verifies → actuator arms overlay + Sentry IPC → `beekeeper check` after arm returns warn for flagged package → Sentry daemon has tightened thresholds in `RuleConfig.Targets`. Fuzz: `push_receiver.go` inbound parser (parallel to ENV-03 fuzz from Phase 23).

Depends on: Phase C (fan-out shape), Phase A-B (enrollment + org public key config)

### Phase E — Warn-vs-Enforce Gating + Integration + Offline Tests

Deliverables:
- End-to-end two-machine containment test (mock aggregator + real `beekeeper check` invocation)
- Warn-vs-enforce gate: 1 machine-source → overlay warn only; 2+ → watcher block also armed
- Offline fallback test: `AggregatorURL = ""` → `PushNewlyConfirmed` no-op; existing catalog sync still protects; `RunCheck` unaffected
- Replay attack test: replayed nonce rejected by receiver nonce ring
- Blast-radius test: `action_hint` tampered by relay → `VerifyEnvelopeSignature` fails → envelope dropped
- Fuzz: pushed push_receiver envelope parsing; `VerifyEnvelopeSignature` with adversarial inputs

Depends on: Phases A-D complete

---

## Anti-Patterns to Avoid

### Anti-Pattern 1: Running Push from the Check Hot Path

**What it looks like:** Adding an HTTP POST or aggregator call inside `RunCheck` or `writeAuditWithAC` to "immediately propagate" a detection.

**Why it is wrong:** `RunCheck` is a one-shot process with a hard 8s deadline and sub-100ms p99 gate. Network calls break the latency SLA, introduce network-dependent fail behavior, and violate the "enforcement-stays-local" invariant. The corpus loop already batches adjudication off-path.

**Do this instead:** Push from `runCatalogsSync` daemon loop after `RunAdjudicationBatch` returns. Tolerate containment latency of one daemon cycle for the first slice; the hardening band can reduce the interval.

### Anti-Pattern 2: Importing `aggregate/` or `push_client.go` from `handler.go`

**What it looks like:** Adding an import of `internal/aggregate` or a push helper to `internal/check/handler.go`.

**Why it is wrong:** `handler.go` is the fail-closed hot-path entry point. The ADJ-01 boundary (handler never imports adjudicator) extends to all push components. Any new import risks pulling in HTTP clients or blocking operations.

**Do this instead:** The actuator's write to `local-overlay.idx` is the only way the push path affects the hot path — passively via the existing `NewMultiIndexWithOverlay` read at handler startup. Keep `handler.go` imports exactly as today.

### Anti-Pattern 3: Using a Single Shared Key for Local Integrity and Network Push Auth

**What it looks like:** Reusing `corpus-signing.key` (`Issuer: "local"`) as the enrollment key.

**Why it is wrong:** A compromised machine enrollment key would allow an attacker to push malicious envelopes to the aggregator. Local integrity key rotation and enrollment key rotation should be independent.

**Do this instead:** Separate `corpus-push-enrollment.key` per machine. `enrollment.go` calls the same `LoadOrCreateSigningKey` primitive with a different path.

### Anti-Pattern 4: Auto-Purge or Destructive Fleet Action

**What it looks like:** Adding `ActionHint: "auto_purge"` to a fan-out envelope, or calling `quarantine.Move` from the receive-side actuator.

**Why it is wrong:** `ActionHintWatchAndBlock` is the only constructable `ActionHint` constant (Phase 22 compile-time guard). `BuildPushEnvelope` ENV-02 gate rejects purge-class intents at runtime. PRD §6 and the blast-radius invariant mandate that purge stays local and human/org-policy gated.

**Do this instead:** The actuator arms the TUI quarantine card. Purge remains a local keypress, never a remote instruction.

### Anti-Pattern 5: Skipping Signature Verification on the Receiving End

**What it looks like:** Acting on a `PushEnvelope` without calling `VerifyEnvelopeSignature`, or only checking that `SigningBlock` is non-nil.

**Why it is wrong:** A compromised relay or MITM can inject envelopes if verification is absent. The "cannot forge" property depends entirely on Ed25519 verification against the pinned org public key on every receive.

**Do this instead:** `push_receiver.go` calls `VerifyEnvelopeSignature` as its first operation before any local state mutation. Mirror the `check/handler.go` fail-closed discipline: verification failure → log + drop, never act.

---

## Scaling Notes

The v1.6.0 first slice targets a two-machine containment loop proof. The aggregator is designed for small-to-medium fleets with HTTP/1.1 and an in-memory corroboration map. The v1.1–1.9 hardening band is where rate limiting, authenticated pub/sub maturity, and persistent DB replace the first-slice approach.

| Fleet Size | Aggregator Approach |
|------------|---------------------|
| 2–50 machines | In-memory corroboration map + JSON-file enrolled-machines store (first slice) |
| 50–500 machines | SQLite-backed aggregator store; HTTP/2; per-machine push timeouts |
| 500+ machines | WebSocket or SSE fan-out; dedicated aggregator binary distinct from `beekeeper aggregate serve` |

---

## Sources

All findings are grounded in direct source reading:

- `internal/corpus/types.go`, `signer.go`, `store.go`, `emitter.go`, `adjudicator.go`
- `internal/catalog/sync.go`, `local_overlay.go`, `verify.go`
- `internal/check/handler.go` (full file)
- `internal/ipc/proto.go`, `server.go`
- `internal/sentry/types.go`, `rules.go` (first 100 lines)
- `internal/quarantine/quarantine.go` (first 80 lines)
- `.planning/PROJECT.md` (v1.6.0 section)
- `beekeeper-corpus-milestone-prd.md` (full file — §3, §6, §8)
- `.planning/milestones/v1.4.0-ROADMAP.md` (full file)

---

*Architecture research for: Beekeeper v1.6.0 push/aggregator/signing layer*
*Researched: 2026-06-30*
