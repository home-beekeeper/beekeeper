package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/home-beekeeper/beekeeper/internal/catalog"
	"github.com/home-beekeeper/beekeeper/internal/corpus"
	"github.com/home-beekeeper/beekeeper/internal/quarantine"
	"github.com/home-beekeeper/beekeeper/internal/watch"
)

// fleetTestKeypair generates a fresh Ed25519 keypair for envelope signing in
// tests, mirroring internal/corpus/signer_test.go's construction pattern.
func fleetTestKeypair(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate test org keypair: %v", err)
	}
	return pub, priv
}

// buildSignedFleetEnvelope constructs and signs a PushEnvelope for
// ReceiveAndActuate tests, mirroring internal/corpus/signer_test.go's
// envelope construction. actionHint is untyped corpus.ActionHint so a test
// can pass a smuggled non-allowlisted hint (SDEF-01 rejection case) as well
// as the legitimate corpus.ActionHintWatchAndBlock.
func buildSignedFleetEnvelope(t *testing.T, priv ed25519.PrivateKey, sourceCount int, confidenceTier string, actionHint corpus.ActionHint) []byte {
	t.Helper()
	env := corpus.PushEnvelope{
		Signature: corpus.EnvelopeSignature{
			PackageOrExtensionID:  "npm:evil-pkg",
			Version:               "1.2.3",
			BehaviorSignatureHash: "deadbeefcafebabe",
		},
		TrueLabel:      "malicious",
		ConfidenceTier: confidenceTier,
		SourceCount:    sourceCount,
		Scope:          corpus.ScopeOrgOnly,
		ActionHint:     actionHint,
	}
	block, err := corpus.SignEnvelopeWithIssuer(env, priv, "org")
	if err != nil {
		t.Fatalf("SignEnvelopeWithIssuer: %v", err)
	}
	env.Signing = &block

	data, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("marshal signed envelope: %v", err)
	}
	return data
}

// fleetTestCounters records how many times each side-effect seam was called,
// for the zero-side-effect / exactly-once assertions below.
type fleetTestCounters struct {
	crossRefHits   []watch.ScanHit
	crossRefErr    error
	overlayCalls   int
	quarantineCall int
	watchArmCalls  int
	auditCalls     []string // recordType per call
}

func (c *fleetTestCounters) deps(pub ed25519.PublicKey, store *corpus.NonceStore) ActuatorDeps {
	return ActuatorDeps{
		OrgPubKey:         pub,
		NonceStore:        store,
		MaxEnvelopeAgeSec: 900,
		CrossReferenceFn: func(ctx context.Context, cfg watch.CrossRefConfig) ([]watch.ScanHit, error) {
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

func newTestNonceStore(t *testing.T) *corpus.NonceStore {
	t.Helper()
	dir := t.TempDir()
	store, err := corpus.Open(filepath.Join(dir, "replay-nonces.db"))
	if err != nil {
		t.Fatalf("open test nonce store: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func fakeHit(t *testing.T) watch.ScanHit {
	t.Helper()
	return watch.ScanHit{
		Ecosystem:     "npm",
		Package:       "evil-pkg",
		Version:       "1.2.3",
		InstalledPath: filepath.Join(t.TempDir(), "evil-pkg"),
		PathResolved:  true,
	}
}

// (i) a non-watch_and_block action_hint rejects with zero side effects
// (SDEF-01: the string-equality allowlist catches a smuggled hint regardless
// of the Go type system).
func TestReceiveAndActuateRejectsBadActionHint(t *testing.T) {
	pub, priv := fleetTestKeypair(t)
	store := newTestNonceStore(t)
	data := buildSignedFleetEnvelope(t, priv, 2, "enforce", corpus.ActionHint("auto_purge"))

	var c fleetTestCounters
	c.crossRefHits = []watch.ScanHit{fakeHit(t)}

	ReceiveAndActuate(context.Background(), data, "evt-1", c.deps(pub, store))

	if c.overlayCalls != 0 || c.quarantineCall != 0 || c.watchArmCalls != 0 {
		t.Errorf("bad action_hint must cause zero side effects; got overlay=%d quarantine=%d watcharm=%d",
			c.overlayCalls, c.quarantineCall, c.watchArmCalls)
	}
}

// (ii) source_count==1 (watch tier) arms watch-only: watcharm called,
// overlay/quarantine NOT called (no scoped scan on the watch tier).
func TestReceiveAndActuateWatchTierArmsWatchOnly(t *testing.T) {
	pub, priv := fleetTestKeypair(t)
	store := newTestNonceStore(t)
	data := buildSignedFleetEnvelope(t, priv, 1, "watch", corpus.ActionHintWatchAndBlock)

	var c fleetTestCounters
	ReceiveAndActuate(context.Background(), data, "evt-2", c.deps(pub, store))

	if c.watchArmCalls != 1 {
		t.Errorf("watch tier: watchArmCalls = %d, want 1", c.watchArmCalls)
	}
	if c.overlayCalls != 0 {
		t.Errorf("watch tier: overlayCalls = %d, want 0", c.overlayCalls)
	}
	if c.quarantineCall != 0 {
		t.Errorf("watch tier: quarantineCall = %d, want 0", c.quarantineCall)
	}
}

// (iii) source_count>=2 (enforce tier) with a local scoped-scan hit performs
// the full four-step arm exactly once: overlay + watcharm + quarantine, and
// writes a "fleet_push_quarantine" audit record.
func TestReceiveAndActuateEnforceTierWithHitArmsAllFour(t *testing.T) {
	pub, priv := fleetTestKeypair(t)
	store := newTestNonceStore(t)
	data := buildSignedFleetEnvelope(t, priv, 2, "enforce", corpus.ActionHintWatchAndBlock)

	var c fleetTestCounters
	c.crossRefHits = []watch.ScanHit{fakeHit(t)}

	ReceiveAndActuate(context.Background(), data, "evt-3", c.deps(pub, store))

	if c.overlayCalls != 1 {
		t.Errorf("enforce+hit: overlayCalls = %d, want 1", c.overlayCalls)
	}
	if c.watchArmCalls != 1 {
		t.Errorf("enforce+hit: watchArmCalls = %d, want 1", c.watchArmCalls)
	}
	if c.quarantineCall != 1 {
		t.Errorf("enforce+hit: quarantineCall = %d, want 1", c.quarantineCall)
	}
	found := false
	for _, rt := range c.auditCalls {
		if rt == "fleet_push_quarantine" {
			found = true
		}
	}
	if !found {
		t.Errorf("enforce+hit: expected a %q audit record, got %v", "fleet_push_quarantine", c.auditCalls)
	}
}

// enforce tier with NO local hit is audit-only: zero overlay/quarantine/watcharm.
func TestReceiveAndActuateEnforceTierNoHitIsAuditOnly(t *testing.T) {
	pub, priv := fleetTestKeypair(t)
	store := newTestNonceStore(t)
	data := buildSignedFleetEnvelope(t, priv, 2, "enforce", corpus.ActionHintWatchAndBlock)

	var c fleetTestCounters // no crossRefHits set — empty inventory

	ReceiveAndActuate(context.Background(), data, "evt-4", c.deps(pub, store))

	if c.overlayCalls != 0 || c.quarantineCall != 0 || c.watchArmCalls != 0 {
		t.Errorf("enforce+no-hit must cause zero overlay/quarantine/watcharm side effects; got overlay=%d quarantine=%d watcharm=%d",
			c.overlayCalls, c.quarantineCall, c.watchArmCalls)
	}
}

// (iv) a replayed nonce (the same envelope delivered twice against the same
// nonce store) rejects the second delivery with zero side effects.
func TestReceiveAndActuateRejectsReplay(t *testing.T) {
	pub, priv := fleetTestKeypair(t)
	store := newTestNonceStore(t)
	data := buildSignedFleetEnvelope(t, priv, 2, "enforce", corpus.ActionHintWatchAndBlock)
	hit := fakeHit(t)

	var c1 fleetTestCounters
	c1.crossRefHits = []watch.ScanHit{hit}
	ReceiveAndActuate(context.Background(), data, "evt-5a", c1.deps(pub, store))
	if c1.quarantineCall != 1 {
		t.Fatalf("first delivery: quarantineCall = %d, want 1 (setup for replay assertion)", c1.quarantineCall)
	}

	var c2 fleetTestCounters
	c2.crossRefHits = []watch.ScanHit{hit}
	ReceiveAndActuate(context.Background(), data, "evt-5b", c2.deps(pub, store))
	if c2.overlayCalls != 0 || c2.quarantineCall != 0 || c2.watchArmCalls != 0 {
		t.Errorf("replayed envelope must cause zero side effects; got overlay=%d quarantine=%d watcharm=%d",
			c2.overlayCalls, c2.quarantineCall, c2.watchArmCalls)
	}
}

// (v) confidence_tier="enforce" but source_count==1 still arms watch-only —
// the enforcement tier is ALWAYS re-derived from SourceCount, never trusted
// from the aggregator-asserted ConfidenceTier field (ACT-05; T-35-73).
func TestReceiveAndActuateIgnoresAssertedConfidenceTier(t *testing.T) {
	pub, priv := fleetTestKeypair(t)
	store := newTestNonceStore(t)
	data := buildSignedFleetEnvelope(t, priv, 1, "enforce", corpus.ActionHintWatchAndBlock)

	var c fleetTestCounters
	c.crossRefHits = []watch.ScanHit{fakeHit(t)}

	ReceiveAndActuate(context.Background(), data, "evt-6", c.deps(pub, store))

	if c.overlayCalls != 0 || c.quarantineCall != 0 {
		t.Errorf("source_count=1 with asserted confidence_tier=enforce must still stay watch-only (no overlay/quarantine); got overlay=%d quarantine=%d",
			c.overlayCalls, c.quarantineCall)
	}
	if c.watchArmCalls != 1 {
		t.Errorf("watch tier: watchArmCalls = %d, want 1", c.watchArmCalls)
	}
}

// TestReceiveAndActuateRejectPathsCauseZeroSideEffects covers guard steps
// 3-6 (empty hash, incomplete signing block, bad signature, stale envelope)
// — together with (i) bad action_hint and (iv) replay above, this proves
// every rejection in the pipeline's steps 1-7 causes zero
// overlay/quarantine/watcharm calls (SC-1/SC-4).
func TestReceiveAndActuateRejectPathsCauseZeroSideEffects(t *testing.T) {
	_, priv := fleetTestKeypair(t)
	otherPub, _ := fleetTestKeypair(t)
	pub := priv.Public().(ed25519.PublicKey)

	buildUnsigned := func(env corpus.PushEnvelope) []byte {
		data, err := json.Marshal(env)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		return data
	}

	baseEnv := func() corpus.PushEnvelope {
		return corpus.PushEnvelope{
			Signature: corpus.EnvelopeSignature{
				PackageOrExtensionID:  "npm:evil-pkg",
				Version:               "1.2.3",
				BehaviorSignatureHash: "deadbeefcafebabe",
			},
			SourceCount:    2,
			ConfidenceTier: "enforce",
			Scope:          corpus.ScopeOrgOnly,
			ActionHint:     corpus.ActionHintWatchAndBlock,
		}
	}

	emptyHashEnv := baseEnv()
	emptyHashEnv.Signature.BehaviorSignatureHash = ""
	block, err := corpus.SignEnvelopeWithIssuer(emptyHashEnv, priv, "org")
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	emptyHashEnv.Signing = &block

	incompleteSigningEnv := baseEnv() // Signing left nil — never signed

	badSigData := buildSignedFleetEnvelope(t, priv, 2, "enforce", corpus.ActionHintWatchAndBlock)

	tests := []struct {
		name string
		data []byte
		pub  ed25519.PublicKey
	}{
		{name: "empty behavior_signature_hash", data: buildUnsigned(emptyHashEnv), pub: pub},
		{name: "incomplete signing block (never signed)", data: buildUnsigned(incompleteSigningEnv), pub: pub},
		{name: "bad signature (wrong pinned key)", data: badSigData, pub: otherPub},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := newTestNonceStore(t)
			var c fleetTestCounters
			c.crossRefHits = []watch.ScanHit{fakeHit(t)}
			ReceiveAndActuate(context.Background(), tc.data, "evt-reject", c.deps(tc.pub, store))
			if c.overlayCalls != 0 || c.quarantineCall != 0 || c.watchArmCalls != 0 {
				t.Errorf("%s: expected zero side effects; got overlay=%d quarantine=%d watcharm=%d",
					tc.name, c.overlayCalls, c.quarantineCall, c.watchArmCalls)
			}
		})
	}
}

// TestReceiveAndActuateRejectsStaleEnvelope proves the freshness guard
// (step 6) rejects an envelope outside [now-maxAgeSec, now+clockSkewSec]
// with zero side effects.
func TestReceiveAndActuateRejectsStaleEnvelope(t *testing.T) {
	pub, priv := fleetTestKeypair(t)
	store := newTestNonceStore(t)
	data := buildSignedFleetEnvelope(t, priv, 2, "enforce", corpus.ActionHintWatchAndBlock)

	var c fleetTestCounters
	c.crossRefHits = []watch.ScanHit{fakeHit(t)}
	deps := c.deps(pub, store)
	deps.MaxEnvelopeAgeSec = 1
	deps.NowFn = func() time.Time { return time.Now().UTC().Add(time.Hour) }

	ReceiveAndActuate(context.Background(), data, "evt-stale", deps)

	if c.overlayCalls != 0 || c.quarantineCall != 0 || c.watchArmCalls != 0 {
		t.Errorf("stale envelope must cause zero side effects; got overlay=%d quarantine=%d watcharm=%d",
			c.overlayCalls, c.quarantineCall, c.watchArmCalls)
	}
}

// TestReceiveAndActuateSurvivesRestartRejectingReplay drives a REAL bbolt
// nonce store (not a test double) end-to-end: a valid, source_count>=2
// signed envelope with a local scoped-scan hit fires the full four-step arm;
// the IDENTICAL envelope replayed after Close+reopen of the nonce store
// (simulating a daemon restart) is rejected as a replay with zero
// overlay/quarantine/watcharm calls (SC-1 restart + zero-mutation).
func TestReceiveAndActuateSurvivesRestartRejectingReplay(t *testing.T) {
	pub, priv := fleetTestKeypair(t)
	dbPath := filepath.Join(t.TempDir(), "replay-nonces.db")
	hit := fakeHit(t)

	store1, err := corpus.Open(dbPath)
	if err != nil {
		t.Fatalf("open nonce store: %v", err)
	}

	data := buildSignedFleetEnvelope(t, priv, 2, "enforce", corpus.ActionHintWatchAndBlock)

	var c1 fleetTestCounters
	c1.crossRefHits = []watch.ScanHit{hit}
	ReceiveAndActuate(context.Background(), data, "evt-restart-1", c1.deps(pub, store1))

	if c1.overlayCalls != 1 || c1.watchArmCalls != 1 || c1.quarantineCall != 1 {
		t.Fatalf("first delivery (pre-restart): expected the full four-step arm; got overlay=%d watcharm=%d quarantine=%d",
			c1.overlayCalls, c1.watchArmCalls, c1.quarantineCall)
	}

	// Simulate a daemon restart: close and reopen the SAME on-disk nonce
	// store file (never hold two live handles on the same path at once —
	// bbolt's exclusive file lock would block/time out).
	if err := store1.Close(); err != nil {
		t.Fatalf("close nonce store: %v", err)
	}
	store2, err := corpus.Open(dbPath)
	if err != nil {
		t.Fatalf("reopen nonce store: %v", err)
	}
	t.Cleanup(func() { store2.Close() })

	var c2 fleetTestCounters
	c2.crossRefHits = []watch.ScanHit{hit}
	ReceiveAndActuate(context.Background(), data, "evt-restart-2", c2.deps(pub, store2))

	if c2.overlayCalls != 0 || c2.watchArmCalls != 0 || c2.quarantineCall != 0 {
		t.Errorf("replay after restart must cause zero side effects; got overlay=%d watcharm=%d quarantine=%d",
			c2.overlayCalls, c2.watchArmCalls, c2.quarantineCall)
	}
}

// TestFleetActuateSourceHasNoPurgeReference is a static grep-style gate: the
// fleet-push actuator must NEVER reference the quarantine purge API on any
// code path (T-35-75) — purge stays human/org-policy gated and is never
// fleet-pushable.
func TestFleetActuateSourceHasNoPurgeReference(t *testing.T) {
	data, err := os.ReadFile("fleet_actuate.go")
	if err != nil {
		t.Fatalf("read fleet_actuate.go: %v", err)
	}
	if strings.Contains(string(data), "quarantine.Purge") {
		t.Error("fleet_actuate.go must never reference quarantine.Purge — the fleet-push path must never be able to trigger purge")
	}
}
