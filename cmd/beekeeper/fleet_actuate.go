// Command beekeeper — fleet-push receive-side actuator (Phase 35).
//
// ReceiveAndActuate is hosted here (package main), NOT in internal/corpus,
// because internal/watch already imports internal/corpus for the corpus
// adjudication types — an internal/corpus function that also called into
// internal/watch/internal/catalog/internal/ipc/internal/sentry would create
// an import cycle. cmd/beekeeper already imports all of those packages, so
// this is the correct home for the orchestration (35-RESEARCH.md locked
// decision 4; T-34-16 stub replacement).
package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"path/filepath"
	"time"

	"github.com/home-beekeeper/beekeeper/internal/audit"
	"github.com/home-beekeeper/beekeeper/internal/catalog"
	"github.com/home-beekeeper/beekeeper/internal/corpus"
	"github.com/home-beekeeper/beekeeper/internal/ipc"
	"github.com/home-beekeeper/beekeeper/internal/policy"
	"github.com/home-beekeeper/beekeeper/internal/quarantine"
	"github.com/home-beekeeper/beekeeper/internal/sentry"
	"github.com/home-beekeeper/beekeeper/internal/watch"
)

// fleetEnvelopeClockSkewSec mirrors internal/aggregate/ingest_guards.go's
// pushEnvelopeClockSkewSec: a small forward-clock-skew allowance so a
// legitimately fresh envelope from a machine whose clock is slightly ahead
// is not rejected as "issued in the future".
const fleetEnvelopeClockSkewSec = 30

// fleetIPCTimeout bounds the best-effort CmdWatchArm dial/send/read, mirroring
// the 3-second convention already used by runSentryRulesList/Enable/Disable
// (protect_linux.go / protect_darwin.go).
const fleetIPCTimeout = 3 * time.Second

// ActuatorDeps bundles ReceiveAndActuate's dependencies. The injectable
// function-seam fields (CrossReferenceFn, AddOverlayFn, QuarantineMoveFn,
// SendWatchArmFn, AuditFn) default to the real production implementations
// when left nil (see the deps.xxx() accessors below), so tests can substitute
// call-counting stubs without touching production wiring.
type ActuatorDeps struct {
	// OrgPubKey is the pinned aggregator org Ed25519 public key
	// (PushConfig.OrgSigningPublicKeyPath, Phase 34 FetchAndPinOrgKey).
	// corpus.VerifyEnvelopeSignature is ALWAYS called with this key — NEVER a
	// key carried by the envelope itself.
	OrgPubKey ed25519.PublicKey
	// NonceStore is the durable, restart-surviving replay-defense store
	// (plan 35-01). Opened once by the long-lived `catalogs watch` daemon and
	// shared across every ReceiveAndActuate call for that process's lifetime.
	NonceStore *corpus.NonceStore
	// MaxEnvelopeAgeSec bounds envelope freshness; resolved from
	// config.Config.MaxEnvelopeAgeSec() by the caller.
	MaxEnvelopeAgeSec int

	// CatalogDir, QuarantineDir, AuditPath, TargetsPath, SockPath resolve the
	// same StateDir-relative paths the rest of the CLI uses.
	CatalogDir    string
	QuarantineDir string
	AuditPath     string
	TargetsPath   string
	SockPath      string

	// NowFn is the injectable clock; defaults to time.Now().UTC().
	NowFn func() time.Time

	// CrossReferenceFn performs the ACT-01 scoped scan. Defaults to
	// watch.CrossReference.
	CrossReferenceFn func(ctx context.Context, cfg watch.CrossRefConfig) ([]watch.ScanHit, error)
	// AddOverlayFn writes the ACT-03 unsigned overlay entry. Defaults to
	// catalog.AddLocalOverlayEntry.
	AddOverlayFn func(catalogDir string, e catalog.Entry) error
	// QuarantineMoveFn performs the ACT-04 reversible quarantine move.
	// Defaults to quarantine.MoveTyped. NEVER set this to a purge API — the
	// fleet-push path must never be able to invoke purge.
	QuarantineMoveFn func(quarantineDir, artifactPath string, m quarantine.Manifest) (string, error)
	// SendWatchArmFn performs the best-effort ACT-02 IPC dispatch. Defaults to
	// dialing SockPath and sending ipc.CmdWatchArm.
	SendWatchArmFn func(sockPath string) error
	// AuditFn writes a fleet-actuate audit record. Defaults to
	// defaultFleetAudit.
	AuditFn func(auditPath, recordType, ecosystem, pkg, version, reason string, ruleIDs []string)
}

func (d ActuatorDeps) now() time.Time {
	if d.NowFn != nil {
		return d.NowFn()
	}
	return time.Now().UTC()
}

func (d ActuatorDeps) crossReference() func(context.Context, watch.CrossRefConfig) ([]watch.ScanHit, error) {
	if d.CrossReferenceFn != nil {
		return d.CrossReferenceFn
	}
	return watch.CrossReference
}

func (d ActuatorDeps) addOverlay() func(string, catalog.Entry) error {
	if d.AddOverlayFn != nil {
		return d.AddOverlayFn
	}
	return catalog.AddLocalOverlayEntry
}

func (d ActuatorDeps) quarantineMove() func(string, string, quarantine.Manifest) (string, error) {
	if d.QuarantineMoveFn != nil {
		return d.QuarantineMoveFn
	}
	return quarantine.MoveTyped
}

func (d ActuatorDeps) sendWatchArm() func(string) error {
	if d.SendWatchArmFn != nil {
		return d.SendWatchArmFn
	}
	return defaultSendWatchArm
}

func (d ActuatorDeps) audit() func(string, string, string, string, string, string, []string) {
	if d.AuditFn != nil {
		return d.AuditFn
	}
	return defaultFleetAudit
}

// ReceiveAndActuate is the receive-side verify+actuate pipeline for a fleet
// push envelope arriving raw over the outbound SSE subscribe
// (corpus.SSESubscribe's onEvent). It mirrors
// internal/aggregate/push_handler.go's fail-closed ingest order — parse ->
// action_hint equality -> empty-hash guard -> signing-block-completeness ->
// signature verify (pinned org key) -> freshness -> durable replay -> act —
// minus the aggregator's rate-limiter (there is only one publisher, the
// aggregator itself, already bounded by mTLS + org-key pinning).
//
// Every rejection (steps 1-7 below) returns BEFORE any overlay write,
// quarantine move, or IPC call (SC-1/SC-4; T-35-71..T-35-74). The enforcement
// tier is ALWAYS re-derived from env.SourceCount via
// policy.ConfidenceTierFromCount — env.ConfidenceTier (the aggregator-
// asserted string) is read for logging only, never as an enforcement input
// (ACT-05; T-35-73). The quarantine purge API is NEVER invoked on this path
// (T-35-75) — enforce-tier containment is overlay-warn + watcher-block +
// reversible quarantine move only.
func ReceiveAndActuate(ctx context.Context, data []byte, eventID string, deps ActuatorDeps) {
	// 1. Bounded, fuzz-gated decode (SDEF-01 fuzz target:
	// FuzzParseReceivedEnvelope). Never panics.
	env, err := corpus.ParseReceivedEnvelope(bytes.NewReader(data))
	if err != nil {
		log.Printf("beekeeper: fleet actuate: event id=%s: parse: %v", eventID, err)
		return
	}

	// 2. SDEF-01: string-equality action_hint allowlist, independent of the
	// Go type system — this catches any smuggled hint regardless of what the
	// JSON decode boundary happened to tolerate.
	if env.ActionHint != corpus.ActionHintWatchAndBlock {
		log.Printf("beekeeper: fleet actuate: event id=%s: rejected: action_hint is not watch_and_block", eventID)
		return
	}

	// 3. O-1 empty-hash guard.
	if env.Signature.BehaviorSignatureHash == "" {
		log.Printf("beekeeper: fleet actuate: event id=%s: rejected: empty behavior_signature_hash", eventID)
		return
	}

	// 4. AGG-03 completeness gate — MUST run before signature verification
	// (Issuer is not part of the signed bytes; an empty/partial signing block
	// can otherwise pass crypto verification).
	if !corpus.SigningBlockComplete(env.Signing) {
		log.Printf("beekeeper: fleet actuate: event id=%s: rejected: incomplete signing block", eventID)
		return
	}

	// 5. Signature verify against the PINNED org key ONLY — never a key
	// carried by the envelope itself.
	if !corpus.VerifyEnvelopeSignature(env, deps.OrgPubKey) {
		log.Printf("beekeeper: fleet actuate: event id=%s: rejected: signature verification failed", eventID)
		return
	}

	now := deps.now()
	maxAgeSec := deps.MaxEnvelopeAgeSec
	if maxAgeSec <= 0 {
		maxAgeSec = 900 // matches config.Config.MaxEnvelopeAgeSec's documented default
	}

	// 6. Freshness window: [now-maxAgeSec, now+clockSkewSec].
	if !corpus.EnvelopeFresh(env.Signing.IssuedAt, now, maxAgeSec, fleetEnvelopeClockSkewSec) {
		log.Printf("beekeeper: fleet actuate: event id=%s: rejected: stale or future-issued envelope", eventID)
		return
	}

	// 7. Durable replay check. A nonce-store error means "cannot prove this
	// is not a replay" and MUST fail closed (reject) — never silently skip
	// the replay check.
	if deps.NonceStore == nil {
		log.Printf("beekeeper: fleet actuate: event id=%s: rejected: no durable nonce store configured", eventID)
		return
	}
	replay, nsErr := deps.NonceStore.SeenThenAdd(env.Signing.Nonce, env.Signing.IssuedAt, now, maxAgeSec)
	if nsErr != nil {
		log.Printf("beekeeper: fleet actuate: event id=%s: nonce store error, failing closed: %v", eventID, nsErr)
		return
	}
	if replay {
		log.Printf("beekeeper: fleet actuate: event id=%s: rejected: nonce already seen (replay)", eventID)
		return
	}

	// 8. Re-derive the enforcement tier from SourceCount ONLY.
	// env.ConfidenceTier is authenticated (part of the signed bytes) but is
	// NOT authoritative for enforcement — a compromised aggregator asserting
	// "enforce" with SourceCount 1 must never be trusted (T-35-73).
	tier := policy.ConfidenceTierFromCount(env.SourceCount, policy.DefaultCorroborationThresholds())

	ecosystem, pkg := splitPackageID(env.Signature.PackageOrExtensionID)
	version := env.Signature.Version

	log.Printf("beekeeper: fleet actuate: event id=%s: verified push %s:%s@%s source_count=%d re-derived_tier=%s asserted_confidence_tier=%s",
		eventID, ecosystem, pkg, version, env.SourceCount, tier, env.ConfidenceTier)

	if tier != "enforce" {
		// 9a. watch tier (source_count == 1): Sentry watch-only. NO scoped
		// scan, NO overlay write, NO quarantine.
		deps.armSentryWatch(ecosystem, pkg, "")
		return
	}

	// 9b. enforce tier (source_count >= 2): ACT-01 scoped scan.
	hits, scanErr := deps.crossReference()(ctx, watch.CrossRefConfig{
		IndexPath:       filepath.Join(deps.CatalogDir, "bumblebee.idx"),
		CacheDir:        deps.CatalogDir,
		AuditPath:       deps.AuditPath,
		TargetEcosystem: ecosystem,
		TargetPackage:   pkg,
		TargetVersion:   version,
	})
	if scanErr != nil {
		log.Printf("beekeeper: fleet actuate: event id=%s: scoped scan failed: %v", eventID, scanErr)
		return
	}
	if len(hits) == 0 {
		// No local hit — audit-only, done. No overlay/watcher/quarantine
		// action on a package that is not even installed here.
		return
	}

	installedPath := ""
	if hits[0].PathResolved {
		installedPath = hits[0].InstalledPath
	}

	const fleetReason = "fleet push: confirmed malicious (source_count >= 2)"
	fleetRuleIDs := []string{"ACT-03"}

	// (a) ACT-03: unsigned overlay entry (allow -> warn). Idempotent —
	// AddLocalOverlayEntry no-ops if an entry for this ecosystem+package
	// already exists.
	if ovErr := deps.addOverlay()(deps.CatalogDir, buildFleetOverlayEntry(ecosystem, pkg, version)); ovErr != nil {
		log.Printf("beekeeper: fleet actuate: event id=%s: overlay write failed: %v", eventID, ovErr)
	}

	// (b) ACT-02: arm Sentry watch (best-effort, non-fatal — Sentry is
	// detection-only; the overlay write above is the real, Sentry-
	// independent containment).
	deps.armSentryWatch(ecosystem, pkg, installedPath)

	// (c) ACT-04: arm the First Responder quarantine card. The quarantine
	// purge API is NEVER called anywhere on this path.
	if installedPath == "" {
		deps.audit()(deps.AuditPath, "pending-quarantine", ecosystem, pkg, version, fleetReason, fleetRuleIDs)
		return
	}

	artifactType := quarantine.ArtifactTypeLanguagePackage
	if ecosystem == "editor-extension" {
		artifactType = quarantine.ArtifactTypeEditorExtension
	}
	m := quarantine.Manifest{
		Publisher:    ecosystem,
		Name:         pkg,
		Version:      version,
		OriginalPath: installedPath,
		ArtifactType: artifactType,
		Reason:       fleetReason,
		RuleIDs:      fleetRuleIDs,
	}
	if _, moveErr := deps.quarantineMove()(deps.QuarantineDir, installedPath, m); moveErr != nil {
		log.Printf("beekeeper: fleet actuate: event id=%s: quarantine move failed for %s/%s: %v (artifact left in place)",
			eventID, ecosystem, pkg, moveErr)
		deps.audit()(deps.AuditPath, "quarantine_error", ecosystem, pkg, version, fleetReason, fleetRuleIDs)
		return
	}
	deps.audit()(deps.AuditPath, "fleet_push_quarantine", ecosystem, pkg, version, fleetReason, fleetRuleIDs)
}

// armSentryWatch best-effort arms Sentry detection on ecosystem/pkg (ACT-02):
// it writes/refreshes the sentry-targets.json entry (LoadTargets/AddTarget/
// SaveTargets) then sends ipc.CmdWatchArm so the daemon reloads immediately
// rather than waiting for its periodic ticker. Any failure (missing daemon,
// IPC timeout, targets file I/O) is logged and swallowed — Sentry is
// DETECTION-ONLY (internal/sentry/targets.go) and a down/unreachable Sentry
// must never fail the containment path.
func (d ActuatorDeps) armSentryWatch(ecosystem, pkg, installedPath string) {
	if d.TargetsPath != "" {
		targets, err := sentry.LoadTargets(d.TargetsPath)
		if err != nil {
			log.Printf("beekeeper: fleet actuate: load sentry targets: %v (continuing with an empty list)", err)
			targets = &sentry.TargetList{}
		}
		targets.AddTarget(pkg, installedPath, fleetEcosystemToProcess(ecosystem))
		if saveErr := sentry.SaveTargets(d.TargetsPath, targets); saveErr != nil {
			log.Printf("beekeeper: fleet actuate: save sentry targets: %v", saveErr)
		}
	}
	if err := d.sendWatchArm()(d.SockPath); err != nil {
		log.Printf("beekeeper: fleet actuate: CmdWatchArm dispatch (best-effort, non-fatal): %v", err)
	}
}

// defaultSendWatchArm dials the Sentry daemon's IPC endpoint at sockPath and
// sends the bare ipc.CmdWatchArm signal. Cross-platform: ipc.Connect resolves
// to a Unix socket dial on linux/darwin and a named-pipe dial on windows
// (sockPath is ignored on windows — see internal/ipc/pipe_windows.go).
func defaultSendWatchArm(sockPath string) error {
	conn, err := ipc.Connect(sockPath, fleetIPCTimeout)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer conn.Close()
	if err := ipc.SendCommand(conn, ipc.IPCCommand{Kind: ipc.CmdWatchArm}, fleetIPCTimeout); err != nil {
		return fmt.Errorf("send CmdWatchArm: %w", err)
	}
	if _, err := ipc.ReadResponse(conn, fleetIPCTimeout); err != nil {
		return fmt.Errorf("read response: %w", err)
	}
	return nil
}

// fleetEcosystemToProcess mirrors internal/watch/firstresponder.go's
// (unexported) ecosystemToProcess — duplicated here (a 6-line lookup table)
// rather than exported across the package boundary purely for this one call.
func fleetEcosystemToProcess(ecosystem string) string {
	switch ecosystem {
	case "npm", "yarn", "pnpm":
		return "node"
	case "pip", "pypi":
		return "python"
	case "cargo":
		return "cargo"
	case "go":
		return "go"
	case "rubygems":
		return "ruby"
	case "packagist":
		return "php"
	default:
		return ""
	}
}

// buildFleetOverlayEntry constructs the ACT-03 unsigned overlay catalog.Entry
// for a verified, enforce-tier fleet push with a local scoped-scan hit.
// Mirrors cmd/beekeeper/catalogs_daemon.go's buildOverlayEntry: CatalogSignature
// is always "" (unsigned → warn-only per CTLG-07 corroboration semantics) and
// CatalogSource is "local-overlay" so the policy engine counts it as a
// distinct source.
func buildFleetOverlayEntry(ecosystem, pkg, version string) catalog.Entry {
	var versions []string
	if version != "" {
		versions = []string{version}
	}
	return catalog.Entry{
		ID:               "local-overlay-fleet-" + ecosystem + ":" + pkg,
		Name:             pkg,
		Ecosystem:        ecosystem,
		Package:          pkg,
		Versions:         versions,
		Severity:         "critical",
		SourceURL:        "",
		CatalogSignature: "", // MUST be empty — unsigned → warn-only
		CatalogSource:    "local-overlay",
	}
}

// splitPackageID splits a corpus PackageOrExtensionID into (ecosystem, pkg),
// mirroring internal/watch/firstresponder.go's parsePackageID: the format is
// "ecosystem:package" (e.g. "npm:@nrwl/nx-console") or bare "package" (no
// colon). Scoped npm names containing '@' and '/' survive intact.
func splitPackageID(id string) (ecosystem, pkg string) {
	for i, c := range id {
		if c == ':' {
			return id[:i], id[i+1:]
		}
	}
	return "", id
}

// defaultFleetAudit writes a fleet-actuate audit record. record_type is one
// of "fleet_push_quarantine" (ACT-04, distinguishing fleet-triggered
// actuation from local-corpus-triggered "catalog_quarantine" in forensic
// logs), "pending-quarantine", or "quarantine_error". Errors are logged but
// never interrupt the actuator.
func defaultFleetAudit(auditPath, recordType, ecosystem, pkg, version, reason string, ruleIDs []string) {
	if auditPath == "" {
		return
	}
	tc := policy.ToolCall{
		ToolName: pkg,
		ToolInput: map[string]any{
			"ecosystem": ecosystem,
			"package":   pkg,
			"version":   version,
		},
	}
	dec := policy.Decision{
		Level:   "block",
		Reason:  reason,
		RuleIDs: ruleIDs,
	}
	rec := audit.FromDecision(tc, dec, fleetActuateRecordID(), time.Now().UTC().Format(time.RFC3339), policy.AgentContext{})
	rec.RecordType = recordType

	// F-1 (TM-D-03): redact before write, matching the check/watch/first-
	// responder discipline — these fields carry attacker-influenced strings.
	rec = audit.RedactRecord(rec, audit.DefaultRedactPatterns())

	if w, wErr := audit.NewWriter(auditPath); wErr == nil {
		if err := w.Write(rec); err != nil {
			log.Printf("beekeeper: fleet actuate: write audit record failed: %v", err)
		}
		w.Close()
	}
}

// fleetActuateRecordID generates a random 16-hex-char record id, mirroring
// internal/watch/handler.go's generateRecordID.
func fleetActuateRecordID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("ts-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}
