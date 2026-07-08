package main

// blast_radius_test.go delivers the receiver-tier SDEF-03 (D-03) adversarial
// coverage for 36-05-PLAN.md Task 1 (the SDEF-06 fail-closed guard + five-
// guard audit summary are added by Task 3 below, in a later commit).
//
// TestReceiveAndActuateRejectsDestructiveHintLiteral complements, and does
// not duplicate, TestReceiveAndActuateRejectsBadActionHint
// (fleet_actuate_test.go), which already drives an "auto_purge"-shaped
// envelope through ReceiveAndActuate and asserts zero overlay/quarantine/
// watcharm calls. This file's test additionally asserts zero SCOPED-SCAN
// calls (CrossReferenceFn) — the existing test's fleetTestCounters type does
// not count scan invocations, only the hits/err it is configured to return —
// broadening the zero-side-effect proof to cover every seam
// ReceiveAndActuate can invoke, matching this plan's must_haves wording
// exactly ("zero overlay/quarantine/IPC/scan calls").

import (
	"context"
	"crypto/ed25519"
	"testing"

	"github.com/home-beekeeper/beekeeper/internal/catalog"
	"github.com/home-beekeeper/beekeeper/internal/corpus"
	"github.com/home-beekeeper/beekeeper/internal/quarantine"
	"github.com/home-beekeeper/beekeeper/internal/watch"
)

// blastRadiusCounters is fleetTestCounters' sibling with an added scanCalls
// counter (fleetTestCounters, defined in fleet_actuate_test.go, only tracks
// the hits/err it is CONFIGURED to return from CrossReferenceFn, not whether
// CrossReferenceFn was actually INVOKED). This file's tests need to assert
// "zero scan calls", not just "zero scan hits used", so it needs its own
// invocation counter.
type blastRadiusCounters struct {
	scanCalls      int
	crossRefHits   []watch.ScanHit
	crossRefErr    error
	overlayCalls   int
	quarantineCall int
	watchArmCalls  int
	auditCalls     []string
}

func (c *blastRadiusCounters) deps(pub ed25519.PublicKey, store *corpus.NonceStore) ActuatorDeps {
	return ActuatorDeps{
		OrgPubKey:         pub,
		NonceStore:        store,
		MaxEnvelopeAgeSec: 900,
		CrossReferenceFn: func(ctx context.Context, cfg watch.CrossRefConfig) ([]watch.ScanHit, error) {
			c.scanCalls++
			return c.crossRefHits, c.crossRefErr
		},
		AddOverlayFn: func(catalogDir string, e catalog.Entry) error {
			c.overlayCalls++
			return nil
		},
		QuarantineMoveFn: func(quarantineDir, artifactPath string, m quarantine.Manifest) (string, error) {
			c.quarantineCall++
			return "quarantine-id", nil
		},
		SendWatchArmFn: func(sockPath string) error {
			c.watchArmCalls++
			return nil
		},
		AuditFn: func(auditPath, recordType, ecosystem, pkg, version, reason string, ruleIDs []string) {
			c.auditCalls = append(c.auditCalls, recordType)
		},
	}
}

// TestReceiveAndActuateRejectsDestructiveHintLiteral drives a validly-signed
// envelope whose action_hint is the destructive literal "auto_purge" through
// ReceiveAndActuate and asserts zero overlay, quarantine, IPC (watcharm),
// AND scoped-scan side effects (SDEF-03 receiver tier).
func TestReceiveAndActuateRejectsDestructiveHintLiteral(t *testing.T) {
	pub, priv := fleetTestKeypair(t)
	store := newTestNonceStore(t)
	data := buildSignedFleetEnvelope(t, priv, 2, "enforce", corpus.ActionHint("auto_purge"))

	var c blastRadiusCounters
	c.crossRefHits = []watch.ScanHit{fakeHit(t)}

	ReceiveAndActuate(context.Background(), data, "evt-destructive-hint", c.deps(pub, store))

	if c.scanCalls != 0 || c.overlayCalls != 0 || c.quarantineCall != 0 || c.watchArmCalls != 0 {
		t.Errorf("destructive auto_purge action_hint must cause zero side effects (including zero scoped-scan calls); got scan=%d overlay=%d quarantine=%d watcharm=%d",
			c.scanCalls, c.overlayCalls, c.quarantineCall, c.watchArmCalls)
	}
}
