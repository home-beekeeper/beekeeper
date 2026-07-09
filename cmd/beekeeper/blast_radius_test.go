package main

// blast_radius_test.go delivers the receiver-tier SDEF-03 (D-03) adversarial
// coverage (Task 1) and the SDEF-06 (D-05) fail-closed guard + five-guard
// audit summary (Task 3) for 36-05-PLAN.md.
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
//
// TestReceiveActuateFailsClosedOnNonceStoreError proves guard 5 below (a
// nonce-store error, and a nil NonceStore, both fail closed with zero side
// effects) — new coverage; the existing
// TestReceiveAndActuateRejectPathsCauseZeroSideEffects table
// (fleet_actuate_test.go) covers empty-hash / incomplete-signing-block /
// bad-signature rejections but not a nil or erroring NonceStore.
//
// ---------------------------------------------------------------------------
// Five-guard blast-radius audit summary (SDEF-06 / PROJECT.md §8; D-05)
// ---------------------------------------------------------------------------
//
// All five PRD §8 guards hold simultaneously at sender/aggregator/receiver.
// Each guard's enforcement/proof site is listed below so the audit is
// legible and grep-locatable in one place, per 36-05-PLAN.md Task 3:
//
//  1. watch_and_block is the only pushable action; auto_purge is
//     compile-time-unrepresentable.
//     - Sender: internal/corpus/action_hint.go (SCHEMA-04 typed const) +
//       internal/corpus/blast_radius_test.go's TestActionHintTypeIsWatchAndBlockOnly
//       (Task 1) + TestPushEnvelopeRejectsDestructiveHint.
//     - Aggregator: internal/aggregate/push_handler.go's string-equality gate
//       + internal/aggregate/blast_radius_test.go's
//       TestHandlePushRejectsDestructiveHintLiteral (Task 1) and
//       TestAggregatorMuxHasNoDestructiveEndpoint (Task 2, SC-4 check 1: no
//       destructive endpoint in the mux).
//     - Receiver: fleet_actuate.go's string-equality gate + this file's
//       TestReceiveAndActuateRejectsDestructiveHintLiteral (Task 1).
//
//  2. Corroboration-before-enforce.
//     - The enforcement tier is ALWAYS re-derived from env.SourceCount via
//       policy.ConfidenceTierFromCount (internal/policy, pure — Phase
//       35-03), never trusted from the aggregator-asserted ConfidenceTier
//       string. Proven by the existing
//       TestReceiveAndActuateIgnoresAssertedConfidenceTier and
//       TestReceiveAndActuateWatchTierArmsWatchOnly (fleet_actuate_test.go)
//       — cited, not re-tested here.
//
//  3. Every push is signed and verified.
//     - corpus.VerifyEnvelopeSignature is called with deps.OrgPubKey — the
//       PINNED org key ONLY, never a key carried by the envelope itself
//       (see ActuatorDeps.OrgPubKey's doc comment in fleet_actuate.go). The
//       existing TestReceiveAndActuateRejectPathsCauseZeroSideEffects's
//       "bad signature (wrong pinned key)" case
//       (fleet_actuate_test.go) plus the SDEF-01/SDEF-02 fuzz gates
//       (FuzzParseReceivedEnvelope, FuzzParsePushEnvelope) already prove
//       this — cited, not re-tested here.
//
//  4. Destructive action stays local; purge is never fleet-pushable.
//     - Proven by the existing TestFleetActuateSourceHasNoPurgeReference
//       (fleet_actuate_test.go:400, a static source-grep gate) — cited, not
//       re-tested here.
//
//  5. Enforcement stays local/offline/fail-closed.
//     - Proven by TestReceiveActuateFailsClosedOnNonceStoreError below: a
//       nil NonceStore, and a nonce store that errors on SeenThenAdd, both
//       cause ReceiveAndActuate to reject with zero overlay/quarantine/IPC/
//       scan side effects.

import (
	"context"
	"crypto/ed25519"
	"path/filepath"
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

// TestReceiveActuateFailsClosedOnNonceStoreError proves SDEF-06 guard 5
// (enforcement stays local/offline/fail-closed): a nil NonceStore, and a
// NonceStore whose SeenThenAdd call errors (a closed bbolt handle), both
// cause ReceiveAndActuate to reject with zero overlay/quarantine/IPC/scan
// side effects — the receive pipeline's step 7 comment
// ("MUST fail closed") is proven, not merely asserted in prose.
func TestReceiveActuateFailsClosedOnNonceStoreError(t *testing.T) {
	t.Run("nil NonceStore", func(t *testing.T) {
		pub, priv := fleetTestKeypair(t)
		data := buildSignedFleetEnvelope(t, priv, 2, "enforce", corpus.ActionHintWatchAndBlock)

		var c blastRadiusCounters
		c.crossRefHits = []watch.ScanHit{fakeHit(t)}
		deps := c.deps(pub, nil) // no NonceStore configured

		ReceiveAndActuate(context.Background(), data, "evt-nonce-nil", deps)

		if c.scanCalls != 0 || c.overlayCalls != 0 || c.quarantineCall != 0 || c.watchArmCalls != 0 {
			t.Errorf("nil NonceStore must fail closed with zero side effects; got scan=%d overlay=%d quarantine=%d watcharm=%d",
				c.scanCalls, c.overlayCalls, c.quarantineCall, c.watchArmCalls)
		}
	})

	t.Run("NonceStore.SeenThenAdd errors", func(t *testing.T) {
		pub, priv := fleetTestKeypair(t)
		dbPath := filepath.Join(t.TempDir(), "replay-nonces.db")
		store, err := corpus.Open(dbPath)
		if err != nil {
			t.Fatalf("open nonce store: %v", err)
		}
		// Close the handle immediately so the subsequent SeenThenAdd call
		// inside ReceiveAndActuate deterministically errors
		// (bbolt.ErrDatabaseNotOpen from db.Update on a closed *bbolt.DB) —
		// a real, reproducible nonce-store failure, not a mock.
		if err := store.Close(); err != nil {
			t.Fatalf("close nonce store: %v", err)
		}

		data := buildSignedFleetEnvelope(t, priv, 2, "enforce", corpus.ActionHintWatchAndBlock)

		var c blastRadiusCounters
		c.crossRefHits = []watch.ScanHit{fakeHit(t)}
		deps := c.deps(pub, store)

		ReceiveAndActuate(context.Background(), data, "evt-nonce-error", deps)

		if c.scanCalls != 0 || c.overlayCalls != 0 || c.quarantineCall != 0 || c.watchArmCalls != 0 {
			t.Errorf("a nonce-store error must fail closed with zero side effects; got scan=%d overlay=%d quarantine=%d watcharm=%d",
				c.scanCalls, c.overlayCalls, c.quarantineCall, c.watchArmCalls)
		}
	})
}
