# Phase 35: Receive-Side Actuator + Durable Replay Verify + source_count Re-derivation + Receiver Fuzz + Overlay Wiring - Pattern Map

**Mapped:** 2026-07-07
**Files analyzed:** 12 new/modified files
**Analogs found:** 12 / 12 (this phase is nearly 100% wiring of existing, already-tested primitives — confirmed by re-reading every cited line)

## File Classification

| New/Modified File | Role | Data Flow | Closest Analog | Match Quality |
|--------------------|------|-----------|-----------------|---------------|
| `internal/corpus/nonce_store.go` (new) | service (durable KV) | event-driven / replay-defense | `internal/aggregate/ingest_guards.go` `seenNonceSet` (lines 63-108) | role-match (in-memory → durable port) |
| `internal/corpus/actuate.go` (new, `ReceiveAndActuate`) | service (pipeline orchestrator) | request-response (event-driven trigger) | `internal/aggregate/push_handler.go` `handlePush` (lines 22-70) | exact (same pipeline, different transport) |
| `internal/corpus/receive_parser.go` (new) | utility (bounded parser) | transform | `internal/aggregate/push_parser.go` (`parsePushEnvelope`) | exact |
| `internal/corpus/receive_parser_fuzz_test.go` (new) | test (fuzz) | transform | `internal/aggregate/push_parser_fuzz_test.go` + `.github/workflows/ci.yml` `fuzz-push` job (~lines 175-193) | exact |
| `internal/policy/corroboration.go` (modified: extract `ConfidenceTierFromCount`) | utility (pure function) | transform | `internal/policy/corroboration.go` `CorroborateOutcome` inline tier rule (lines 143-150) | exact (self-refactor) |
| `internal/ipc/proto.go` (modified: add `CmdWatchArm`) | model/protocol (command enum) | request-response | `internal/ipc/proto.go` `CmdRulesEnableRequest`/`CmdRulesDisableRequest` (lines 18-21) | exact |
| `internal/sentry/linux/daemon.go` (modified: `case ipc.CmdWatchArm`) | middleware (IPC dispatch) | request-response | same file, `case ipc.CmdRulesEnableRequest:` (lines 289-293) | exact |
| `internal/sentry/darwin/daemon.go` (modified: `case ipc.CmdWatchArm`) | middleware (IPC dispatch) | request-response | same file, `case ipc.CmdRulesEnableRequest:` (~line 189) | exact |
| `internal/sentry/windows/daemon.go` (modified: `case ipc.CmdWatchArm`) | middleware (IPC dispatch) | request-response | same file, `case ipc.CmdRulesEnableRequest:` (~line 322) | exact |
| `internal/gateway/gateway.go:141` (modified) | service (catalog lookup) | CRUD (read) | `internal/check/handler.go:220-250` (post-260615-ky4 overlay wiring) | exact |
| `internal/scan/scanner.go:368` (modified) | service (catalog lookup) | CRUD (read) | `internal/check/handler.go:220-250` | exact |
| `internal/watch/handler.go:122` (modified) | service (catalog lookup) | CRUD (read) | `internal/check/handler.go:220-250` | exact |
| `internal/watch/crossref.go` (modified: `TargetEcosystem/Package/Version` filter, ACT-01 scoping) | service (scan filter) | batch/transform | `internal/watch/crossref.go:190` itself (post-filter over existing loop) | exact (self-extend, no analog needed) |
| ACT-03/ACT-04 quarantine write (inside `actuate.go`) | service (containment action) | event-driven | `internal/watch/firstresponder.go` lines 205-225 (`MoveTyped` + audit) | exact |
| `cmd/beekeeper/main.go` `onEvent` closure (modified) | controller (glue) | event-driven | same file, current stub (lines 123-165, esp. 161-165) | exact (replaces stub) |

## Pattern Assignments

### `internal/corpus/nonce_store.go` (new — durable bbolt nonce store)

**Analog:** `internal/aggregate/ingest_guards.go:63-108` (in-memory `seenNonceSet`, explicitly documented as the code this phase supersedes)

**Pattern to copy** (cutoff math + atomic check-and-add, lines 92-108):
```go
// Source: internal/aggregate/ingest_guards.go:92-108
func (s *seenNonceSet) SeenThenAdd(nonce string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	cutoff := now.Add(-time.Duration(maxPushEnvelopeAgeSec) * time.Second)
	for n, t := range s.seen {
		if t.Before(cutoff) {
			delete(s.seen, n)
		}
	}
	if _, ok := s.seen[nonce]; ok {
		return true
	}
	s.seen[nonce] = now
	return false
}
```
**Deviation:** Port the SAME check-prune-add atomicity into a single `db.Update(func(tx *bbolt.Tx) error {...})` transaction (see RESEARCH.md "bbolt nonce store shape" for the exact bucket/key/value layout: bucket `"nonces"`, key = nonce, value = `issued_at` RFC3339 string, cutoff = `now - MaxEnvelopeAgeSec`). Use `bbolt.Options{Timeout: <short>}` on `Open` so lock contention fails fast — treat store-unavailable as fail-closed (reject envelope), never skip the replay check. Open the DB ONCE in the long-lived `catalogs watch` daemon process (same lifetime as `SSESubscribe`), never per-envelope.

**Doc-comment source-of-truth note** (lines 68-71): `ingest_guards.go` itself instructs "the DURABLE (bbolt, survives restart) nonce store is Phase 35 and will supersede this; do NOT add bbolt or any other on-disk store here" — confirming `internal/aggregate` stays in-memory-only and the durable store is net-new in `internal/corpus`.

---

### `internal/corpus/actuate.go` (new — `ReceiveAndActuate` pipeline)

**Analog:** `internal/aggregate/push_handler.go:22-70` (`handlePush`)

**Pipeline order to copy verbatim** (lines 42-63, doc comment lines 26-37 spell out the exact order):
```go
// Source: internal/aggregate/push_handler.go:42-63
env, err := parsePushEnvelope(r.Body)                 // 1. bounded parse
if env.ActionHint != corpus.ActionHintWatchAndBlock {  // 2. action_hint equality (SDEF-01/SDEF-02)
    writeJSONError(w, http.StatusBadRequest, "action_hint must be exactly \"watch_and_block\"")
    return
}
if env.Signature.BehaviorSignatureHash == "" {          // 3. O-1 empty-hash guard
    ...
}
if !signingBlockComplete(env.Signing) { ... }            // 4. AGG-03 completeness (MUST run before verify)
// 5. verify (aggregator: cert-derived key; RECEIVER: corpus.PushClientConfig.OrgSigningPublicKeyPath,
//    the pinned org key from Phase 34's FetchAndPinOrgKey — NEVER a key from the envelope itself)
if !corpus.VerifyEnvelopeSignature(env, orgPubKey) { ... }
if !envelopeFresh(env.Signing.IssuedAt, now) { ... }     // 6. O-5 freshness
if seenNonces.SeenThenAdd(env.Signing.Nonce, now) { ... } // 7. O-4 replay (Phase 35: bbolt, not map)
```
**Deviation:** No rate-limiter step (single publisher, bounded by TLS/org-key pinning already). Success action differs: instead of `s.fleet.Record(...)`, derive tier via `policy.ConfidenceTierFromCount(env.SourceCount, ...)` (Pattern below) then dispatch ACT-01 (scoped scan) → ACT-02 (`CmdWatchArm`) → ACT-03 (overlay write) → ACT-04 (quarantine). Every rejection branch must return BEFORE any filesystem mutation or IPC call (SC-1/SC-4) — mirror this exactly, same as the aggregator returning before `s.fleet.Record`.

**Reuse, don't re-copy:** Export `signingBlockComplete` (ingest_guards.go:33-38) and `envelopeFresh` (ingest_guards.go:48-60) from `internal/corpus` and have `internal/aggregate` delegate to the corpus versions — do not hand-write a third copy in the new actuator file (34-PATTERNS.md's "single canonical function" discipline for `canonicalSigningInput` extends here).

---

### `internal/corpus/receive_parser.go` + `receive_parser_fuzz_test.go` (new)

**Analog:** `internal/aggregate/push_parser.go` (bounded parse) and `internal/aggregate/push_parser_fuzz_test.go` (fuzz target) + `.github/workflows/ci.yml` `fuzz-push` job (~lines 175-193)

**Fuzz template to mirror exactly:**
```go
//go:build fuzz

func FuzzParseReceivedEnvelope(f *testing.F) {
    f.Add([]byte(`{"signature":{...},"action_hint":"watch_and_block","signing":{...}}`))
    f.Add([]byte(`{}`))
    f.Add([]byte(``))
    f.Add([]byte(`{"signature":{"package_or_extension_id":"npm:x","version":"1.0.0","behavior_signature_hash":"abc"},"action_hint":"auto_purge"}`))
    f.Fuzz(func(t *testing.T, data []byte) {
        _, _ = ParseReceivedEnvelope(bytes.NewReader(data)) // must never panic
    })
}
```
**Wiring deviation:** New `fuzz-receive-push` CI job targeting `./internal/corpus/...`, added to the `needs:` list of the release-gate job (currently `needs: [fuzz, fuzz-ipc, fuzz-llamafirewall, fuzz-sentry, fuzz-push, test-eslogger-fields, coverage-floor, e2e]`) — this is a CI/release-gate change, not just a Go source change.

---

### `internal/policy/corroboration.go` (modified — extract `ConfidenceTierFromCount`)

**Analog:** the very inline logic being extracted, `CorroborateOutcome` (lines 126-150)

**Rule to extract** (lines 143-150, currently inline):
```go
// Source: internal/policy/corroboration.go:143-150
func CorroborateOutcome(matches []CatalogMatch, t CorroborationThresholds) CorroborationOutcome {
	_, _, count, _, _ := corroborate(matches, t)
	tier := "watch"
	if count >= t.BlockAt {
		tier = "enforce"
	}
	return CorroborationOutcome{SourceCount: count, ConfidenceTier: tier}
}
```
**New shape:** `func ConfidenceTierFromCount(count int, t CorroborationThresholds) string { if count >= t.BlockAt { return "enforce" }; return "watch" }`, called by both `CorroborateOutcome` (internally, removing the duplicated inline `if`) and the new receiver actuator with `env.SourceCount`.

**Hard constraint (CLAUDE.md purity):** Zero new imports — this package already only imports `fmt`/`sort` per the doc comment at line 137-139 ("Imports remain only 'fmt' and 'sort'"). `internal/policy` must never import `internal/corpus`, `internal/aggregate`, or `go.etcd.io/bbolt`. `env.ConfidenceTier` (the signed string field) must be read for logging/audit ONLY — never as the enforcement input; the receiver always recomputes from `env.SourceCount`.

---

### `internal/ipc/proto.go` (modified — add `CmdWatchArm`)

**Analog:** existing `CommandKind` constants (lines 18-21)

```go
// Source: internal/ipc/proto.go:18-21
const (
	CmdStatusRequest       CommandKind = "status_request"
	CmdRulesListRequest    CommandKind = "rules_list_request"
	CmdRulesEnableRequest  CommandKind = "rules_enable_request"
	CmdRulesDisableRequest CommandKind = "rules_disable_request"
)
```
**Pattern to copy:** Add a 5th constant `CmdWatchArm CommandKind = "watch_arm"` plus a `WatchArmRequest` payload struct (mirror `RulesListResponse` at line 65 for struct shape: `Package`, `ExpectedProcess`, `InstalledPath` fields — mirroring `sentry.TargetList.AddTarget(name, path, expectedProcess)`'s existing three-field signature). This is additive to the existing length-prefixed JSON `ipc.Encode`/`ipc.Decode` framing (already fuzzed via `FuzzIPCMessage`/`ci.yml` `fuzz-ipc` job) — no new wire format needed.

---

### `internal/sentry/{linux,darwin,windows}/daemon.go` (modified — dispatch `CmdWatchArm`)

**Analog:** `internal/sentry/linux/daemon.go:289-293` (`case ipc.CmdRulesEnableRequest:`)

```go
// Source: internal/sentry/linux/daemon.go:289-293 (darwin ~189, windows ~322 — same shape all 3)
case ipc.CmdRulesEnableRequest:
	state.mu.Lock()
	state.ruleStates[cmd.RuleID] = true
	state.mu.Unlock()
	resp = ipc.IPCResponse{Kind: "ok"}
```
**Pattern to copy:** Add `case ipc.CmdWatchArm:` to all three `handleIPCConn` functions (linux:223, darwin:125, windows:256 — darwin's doc comment at line 122-124 already states "mirrors Windows handleIPCConn exactly"), calling `state.mu.Lock(); state.targets.AddTarget(...); state.mu.Unlock(); resp = ipc.IPCResponse{Kind: "ok"}` (or best-effort error response, never a hard failure).

**Hard constraint:** Sentry is detection-only (`internal/sentry/targets.go:14` invariant cited in RESEARCH.md) — `CmdWatchArm` MUST be best-effort/non-fatal on delivery failure (socket missing, daemon down, IPC timeout): log and continue. The real containment (overlay write + watcher block, ACT-03) does not depend on Sentry being reachable.

---

### `internal/gateway/gateway.go:141`, `internal/scan/scanner.go:368`, `internal/watch/handler.go:122` (modified — ACT-06 overlay wiring)

**Analog:** `internal/check/handler.go:220-250` (post-260615-ky4 quick task, the ONLY currently-wired surface)

```go
// Source: internal/check/handler.go:235-250 (verified exact text)
// Aggregate all four sources into a MultiIndex (FRB-05). Nil adapters are skipped.
// The overlay is a fourth optional source (local-overlay; nil when absent →
// fail-closed-safe, no overlay match = no escalation). NewMultiIndexWithOverlay
// silently leaves Overlay=nil when overlayPath is empty or the file cannot be
// opened, so a first-run machine with no local-overlay.idx proceeds exactly as
// before — no error, no fail-open, no behavior change (FRB-05 fail-closed guard).
var overlayPath string
if cacheDir != "" {
	overlayPath = filepath.Join(cacheDir, "local-overlay.idx")
}
multiIdx := catalog.NewMultiIndexWithOverlay(bbIdx, osvAdapter, socketAdapter, overlayPath)
// Close ONLY the overlay index in a dedicated defer. The Bumblebee index is
// already closed by the existing `defer bbIdx.Close()` above.
// Calling multiIdx.Close() would double-close bbIdx — DO NOT do that.
defer func() {
	if multiIdx.Overlay != nil {
		_ = multiIdx.Overlay.Close()
	}
}()
```
**Exact swap required at each site** (verified current state via grep, 2026-07-07):
- `internal/gateway/gateway.go:141` — currently `catalog.NewMultiIndex(bbIdx, osvAdapter, socketAdapter)`
- `internal/scan/scanner.go:368` — currently `catalog.NewMultiIndex(bbIdx, osvAdapter, socketAdapter)`
- `internal/watch/handler.go:122` — currently `catalog.NewMultiIndex(bbIdx, osvAdapter, socketAdapter)`

Apply the identical `overlayPath := filepath.Join(cacheDir, "local-overlay.idx")` + swap + dedicated `Overlay.Close()` defer at each of the three sites, using whichever local variable at that call site already holds the catalog cache directory.

**Explicitly OUT of scope (do not touch):**
- `internal/watch/crossref.go:190` — `catalog.NewMultiIndex(bbIdx, nil, nil)` — leave unwired (feedback-loop risk: `CrossReference` is reused by the ACT-01 scoped-scan actuator itself; wiring the overlay here risks a just-written overlay entry re-matching on the SAME first-responder pass that wrote it).
- `cmd/beekeeper/catalogs_daemon.go:147` — `catalog.NewMultiIndex(bbIdx, nil, nil)` — MUST stay plain `NewMultiIndex` (adjudication re-query index; per 260615-ky4 rationale, "must not read its own overlay output").

**Post-change verification:** grep `NewMultiIndex(` (not `NewMultiIndexWithOverlay`) repo-wide — only `crossref.go:190` and `catalogs_daemon.go:147` should remain as plain `NewMultiIndex` call sites after this phase.

---

### ACT-01 scoped scan — `internal/watch/crossref.go` (modified)

**Analog:** the function's own existing full-inventory loop (no separate analog file — self-extension)

**Pattern:** Add optional `TargetEcosystem`/`TargetPackage`/`TargetVersion` fields to `CrossRefConfig`, and inside the existing loop over `pkgRecords` (before the `policy.Evaluate` call), skip records that don't match the target filter when the filter is non-empty. Do NOT attempt to pass a `--package` flag to the external `pollen`/`bumblebee` binary — neither exposes a single-package query mode (`internal/scan/scanner.go`'s `pollenScanArgs` only uses `scan`/`--profile deep`). "Scoped" means post-filter over an already-collected full inventory, not a new scanner subprocess mode.

---

### ACT-03/ACT-04 containment write — inside `internal/corpus/actuate.go`

**Analog:** `internal/watch/firstresponder.go:205-225` (the exact `MoveTyped` + audit write pattern)

```go
// Source: internal/watch/firstresponder.go:205-225
m := quarantine.Manifest{
	Publisher:    hit.Ecosystem,
	Name:         hit.Package,
	Version:      hit.Version,
	OriginalPath: hit.InstalledPath,
	ArtifactType: artifactType,
	Reason:       fmt.Sprintf("catalog match: %d sources corroborated", hit.CorroborationCount),
	RuleIDs:      []string{"FRSP-01"},
}
_, moveErr := quarantine.MoveTyped(cfg.QuarantineDir, hit.InstalledPath, m)
if moveErr != nil {
	log.Printf("beekeeper first-responder: quarantine move failed for %s/%s: %v (artifact left in place)", hit.Ecosystem, hit.Package, moveErr)
	writeFirstResponderAudit(cfg.AuditPath, "quarantine_error", hit)
	continue
}
writeFirstResponderAudit(cfg.AuditPath, "catalog_quarantine", hit)
```
**Deviation:** Use `Reason: "fleet push: confirmed malicious (source_count >= 2)"`, `RuleIDs: []string{"ACT-03"}`. Consider a distinct `record_type` (e.g. `"fleet_push_quarantine"`) in `writeFirstResponderAudit`'s call to distinguish fleet-triggered from local corpus-triggered actuation in forensic logs (RESEARCH.md Assumption A5 — confirm during planning, low risk either way since the TUI needs zero changes regardless, see next section).

---

### ACT-04 First Responder TUI card arming

**Analog / non-change confirmation:** `internal/tui/quarantine_panel.go` + `internal/tui/incidents.go` + `internal/tui/styles.go` (fixed coral/red palette) — files found via grep for `MoveTyped`/`colorCoral`/`colorRed`: `internal/watch/firstresponder.go`, `internal/tui/catalogs_panel.go`, `internal/tui/incidents.go`, `internal/tui/styles.go`, `internal/quarantine/quarantine.go`.

**Pattern:** Zero new `internal/tui` code required. The TUI has no bespoke "card" data model — it renders `quarantine.List()` entries and audit `record_type` values through the existing fixed palette. "Arming a card" = writing the same `quarantine.MoveTyped` + audit-record artifacts the existing First Responder path already writes (see ACT-03/ACT-04 pattern above); the TUI panels pick it up automatically on next poll, per the 24-03 (FRB-03) precedent.

**Invariant to preserve:** `internal/tui` must stay decoupled from `internal/watch` — the actuator writes through the same audit/quarantine channel `watch.RunFirstResponder` already writes through; it must NOT import `internal/tui` or vice versa.

---

### `cmd/beekeeper/main.go` `onEvent` closure (modified — replaces T-34-16 stub)

**Analog:** the closure's own current stub body (lines 161-165)

```go
// Source: cmd/beekeeper/main.go:161-165 (current stub, to be REPLACED)
go sseSubscribeFn(ctx, pushCfg, func(env corpus.PushEnvelope, id string) {
	// Phase 34: log-only transport seam. Phase 35 verifies (against the
	// pinned org key) and actuates; this phase performs neither (T-34-16).
	fmt.Fprintf(os.Stderr, "beekeeper: catalogs watch: sse: received event id=%s\n", id)
})
```
**Deviation:** Replace the closure body with a call to `corpus.ReceiveAndActuate(env, id, pushCfg, <nonceStore>, <ipcClient>, cfg)` (or equivalent), keeping the `go sseSubscribeFn(ctx, pushCfg, func(...) {...})` wrapper structure identical. The `pushCfg` construction above (lines 138-159, default-then-override path resolution using `OrgSigningPublicKeyPath`) is already correct and reusable as-is — it is the pinned org key source `VerifyEnvelopeSignature` must use, never a key from the envelope itself. The nonce store (bbolt `*NonceStore`) should be opened once here (or in a sibling function) and its handle passed into `ReceiveAndActuate`/the closure, then closed on `ctx.Done()` — see Pitfall 3 in RESEARCH.md (one long-lived process owns the DB handle).

## Shared Patterns

### Pipeline-order discipline (fail-closed, return-before-mutate)
**Source:** `internal/aggregate/push_handler.go:22-70` (doc comment lines 26-37 spell out the 9-step order)
**Apply to:** `internal/corpus/actuate.go`'s `ReceiveAndActuate` — every rejection (bad action_hint, empty hash, incomplete signing block, bad signature, stale, replay) must return before ANY filesystem write or IPC call. This is the literal template already proven correct for SC-1/SC-4.

### Best-effort / non-fatal cross-daemon-boundary dispatch
**Source:** `internal/sentry/{linux,darwin,windows}/daemon.go` `case ipc.CmdRulesEnableRequest:` sites + `internal/sentry/targets.go:14` detection-only invariant
**Apply to:** `CmdWatchArm` dispatch in all three daemons and the actuator's IPC client call — log and continue on failure, never treat Sentry unreachability as a reason to fail the overall containment action (the overlay write is the real containment and is Sentry-independent).

### Overlay fail-closed-safe construction
**Source:** `internal/check/handler.go:235-250`
**Apply to:** the three ACT-06 call sites (`gateway.go:141`, `scanner.go:368`, `watch/handler.go:122`) — identical `NewMultiIndexWithOverlay` + dedicated `Overlay.Close()` defer (never `multiIdx.Close()`, which double-closes `bbIdx`).

### Pure-function purity boundary
**Source:** CLAUDE.md ("internal/policy must be a pure function library — no I/O") + `internal/policy/corroboration.go`'s existing "Imports remain only 'fmt' and 'sort'" doc comment (lines 137-139)
**Apply to:** `ConfidenceTierFromCount` — zero new imports, no `internal/corpus`/`internal/aggregate`/`go.etcd.io/bbolt` dependency ever added to `internal/policy`.

## No Analog Found

None. Every new file/symbol in this phase has a confirmed, verified existing analog (line numbers checked directly against the current tree on 2026-07-07). The one piece of genuinely new infrastructure — the bbolt-backed nonce store — still has a direct structural analog (`seenNonceSet`) to port the check-prune-add algorithm from; only the storage backend (map → bbolt transaction) is new.

## Metadata

**Analog search scope:** `internal/aggregate/`, `internal/policy/`, `internal/ipc/`, `internal/sentry/{linux,darwin,windows}/`, `internal/check/`, `internal/gateway/`, `internal/scan/`, `internal/watch/`, `internal/tui/`, `internal/quarantine/`, `cmd/beekeeper/main.go`, `.github/workflows/ci.yml`
**Files scanned:** ~20 (targeted reads/greps, no full-repo scan needed — RESEARCH.md pre-identified all analogs; this pass verified each citation against real line numbers)
**Pattern extraction date:** 2026-07-07
