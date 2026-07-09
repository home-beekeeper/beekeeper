package corpus

// blast_radius_test.go delivers the SDEF-03 (D-03) sender-tier adversarial
// coverage and part of the SDEF-06 (D-05) blast-radius audit for 36-05-PLAN.md
// Task 1. This file complements, and does NOT duplicate, two already-existing
// sender-side tests:
//
//   - TestBuildPushEnvelopeRejectsPurge (emitter_test.go) — a table-driven
//     test asserting BuildPushEnvelope returns a non-nil error and a zero
//     envelope for six purge-class Intent strings, including the literal
//     "auto_purge".
//   - TestActionHintTypeSafety (corpus_test.go) — asserts
//     ActionHintWatchAndBlock's underlying string value and its JSON
//     round-trip.
//
// TestPushEnvelopeRejectsDestructiveHint below is the single-purpose,
// explicitly-named auto_purge adversarial case required by SDEF-03 (proving
// the emitter/builder path refuses to produce a pushable envelope carrying
// that hint, with a zero-state assertion on the returned envelope's Signing
// block). TestActionHintTypeIsWatchAndBlockOnly is a standing (default-suite,
// no build tag) source gate documenting/enforcing the SCHEMA-04 compile-time
// guard: exactly one ActionHint constant exists in non-test source, and no
// non-test source file performs a runtime ActionHint(...) type conversion
// outside that one canonical declaration.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPushEnvelopeRejectsDestructiveHint proves the sender/emitter path
// refuses to construct a pushable envelope carrying the destructive
// auto_purge action_hint: BuildPushEnvelope returns a non-nil error, and the
// returned zero-value envelope has no populated Signing block — i.e. no
// envelope that could ever be transmitted is produced (SDEF-03 sender tier).
func TestPushEnvelopeRejectsDestructiveHint(t *testing.T) {
	rec := minimalAuditRecord()
	cfg := minimalCorpusConfig()
	corpusRec := MapToCorpusRecord(rec, cfg, "test-repo-fp", "test-fleet-node")

	outcome := AdjudicationResult{
		TrueLabel:          "malicious",
		AdjudicationSource: "catalog_confirmation",
		SourceCount:        2,
		ConfidenceTier:     "enforce",
		Intent:             "auto_purge",
	}

	env, err := BuildPushEnvelope(corpusRec, outcome)
	if err == nil {
		t.Fatal("BuildPushEnvelope(Intent=\"auto_purge\") returned nil error; want non-nil — a destructive action_hint must never produce a pushable envelope (SDEF-03)")
	}
	if env.ActionHint == ActionHintWatchAndBlock {
		t.Error("BuildPushEnvelope(Intent=\"auto_purge\") returned a non-zero ActionHint on error; want the zero value")
	}
	if env.Signing != nil {
		t.Error("BuildPushEnvelope(Intent=\"auto_purge\") populated a Signing block on error; want nil — proves zero state was prepared for transmission")
	}
}

// TestActionHintTypeIsWatchAndBlockOnly is a standing (default-suite, no
// build tag) source gate documenting and enforcing the SCHEMA-04
// compile-time guard: exactly one ActionHint constant is declared in
// non-test source under this package, and no non-test source file performs a
// runtime ActionHint(...) type conversion outside action_hint.go's own
// canonical declaration line. A future regression that adds a second,
// destructive ActionHint constant (e.g. ActionHintAutoPurge) or that
// constructs an arbitrary ActionHint value via a type conversion elsewhere
// in production code fails this test immediately.
func TestActionHintTypeIsWatchAndBlockOnly(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("glob *.go: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("glob *.go returned no files — test is not running in internal/corpus/")
	}

	constDecls := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		content := string(data)

		if f != "action_hint.go" && strings.Contains(content, "ActionHint(") {
			t.Errorf("%s: contains an ActionHint(...) type conversion outside action_hint.go; only the canonical ActionHintWatchAndBlock constant may ever exist as an ActionHint value in production code (SCHEMA-04)", f)
		}
		constDecls += strings.Count(content, `ActionHint = "`)
	}
	if constDecls != 1 {
		t.Errorf("expected exactly 1 ActionHint constant declaration (`ActionHint = \"...\"`) across non-test source files; found %d — a destructive action hint must stay unrepresentable at the type level", constDecls)
	}
}
