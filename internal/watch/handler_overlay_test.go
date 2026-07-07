package watch

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/home-beekeeper/beekeeper/internal/catalog"
	"github.com/home-beekeeper/beekeeper/internal/notify"
	"github.com/home-beekeeper/beekeeper/internal/policy"
	"github.com/home-beekeeper/beekeeper/internal/quarantine"
)

// TestWatchSurfaceHitScoping is the CR-01 regression guard for the watch-surface
// containment rule. A confirmed LOCAL-OVERLAY "warn" must escalate to a hit
// (ACT-03), but a routine non-overlay "warn" (a single-source OSV/Socket CVE on
// a bundled dependency) must NOT quarantine on this surface — it keeps the
// pre-ACT-03 block-only behavior. Catalog blocks and age blocks always hit.
// Before the CR-01 fix the rule was `catalogDecision.Level != "allow"`, which
// mass-quarantined benign extensions on any single OSV/Socket disclosure.
func TestWatchSurfaceHitScoping(t *testing.T) {
	ageAllow := policy.Decision{Allow: true}
	ageBlock := policy.Decision{Allow: false}

	overlayWarn := policy.Decision{
		Allow: true, Level: "warn",
		CatalogMatches: []policy.CatalogMatch{{CatalogSource: "local-overlay"}},
	}
	osvWarn := policy.Decision{
		Allow: true, Level: "warn",
		CatalogMatches: []policy.CatalogMatch{{CatalogSource: "osv"}},
	}
	catalogBlock := policy.Decision{
		Allow: false, Level: "block",
		CatalogMatches: []policy.CatalogMatch{{CatalogSource: "bumblebee"}},
	}
	clean := policy.Decision{Allow: true, Level: "allow"}

	cases := []struct {
		name         string
		catalog, age policy.Decision
		wantHit      bool
	}{
		{"overlay warn escalates (ACT-03)", overlayWarn, ageAllow, true},
		{"CR-01: non-overlay OSV warn does NOT quarantine", osvWarn, ageAllow, false},
		{"catalog block always hits", catalogBlock, ageAllow, true},
		{"age block always hits", clean, ageBlock, true},
		{"clean + age-allow does not hit", clean, ageAllow, false},
	}
	for _, tc := range cases {
		if got := watchSurfaceHit(tc.catalog, tc.age); got != tc.wantHit {
			t.Errorf("%s: watchSurfaceHit = %v, want %v", tc.name, got, tc.wantHit)
		}
	}
}

// buildWatchOverlayTestIndex builds a local-overlay.idx binary index in
// cacheDir containing one UNSIGNED (CatalogSignature=="") entry for the given
// ecosystem and pkg. This mirrors a real confirmed-malicious overlay entry
// produced by catalog.AddLocalOverlayEntry (which enforces CatalogSignature==""
// per CTLG-07) — see internal/check/handler_test.go's buildOverlayTestIndex,
// the analog this helper mirrors. Versions is left empty so the resulting
// catalog match applies to any manifest version.
func buildWatchOverlayTestIndex(t *testing.T, cacheDir, ecosystem, pkg string) {
	t.Helper()
	entries := []catalog.Entry{
		{
			ID:               "local-overlay-test-" + pkg,
			Name:             pkg + " (confirmed malicious overlay)",
			Ecosystem:        ecosystem,
			Package:          pkg,
			Versions:         []string{},
			Severity:         "critical",
			CatalogSource:    "local-overlay",
			CatalogSignature: "", // unsigned — CTLG-07 warn-only invariant
		},
	}
	idxPath := filepath.Join(cacheDir, "local-overlay.idx")
	if err := catalog.BuildIndex(idxPath, entries); err != nil {
		t.Fatalf("buildWatchOverlayTestIndex: BuildIndex: %v", err)
	}
}

// TestHandleNewExtensionOverlayHit is the ACT-03/ACT-06 real-path test for
// beekeeper watch (name mirrors 35-RESEARCH.md's cited test target). It proves
// that HandleNewExtension queries the local-overlay.idx (via the
// catalog.NewMultiIndexWithOverlay wiring at handler.go's catalog-lookup
// construction) and that a confirmed-malicious overlay entry — on its own,
// with no bumblebee/OSV/Socket match and a release age old enough to pass —
// is sufficient to quarantine the extension. This is the "watcher block"
// containment clause of ACT-03: unlike the interactive check/gateway paths
// (which forward a "warn" decision to the agent with an inline warning and
// let it proceed), the watch surface has no live channel back to whatever
// process dropped the extension on disk, so any catalog signal here — even
// a single-source, unsigned "warn"-tier overlay match — must be treated as
// containment-worthy (see handler.go's hit computation).
//
// WHY this does NOT prove a corroboration "block": overlay entries are
// UNSIGNED (CatalogSignature=="" — see local_overlay.go and CTLG-07).
// internal/policy/corroboration.go escalates to "block" only when
// signedCount >= effectiveBlockAt && hasSignedSource; a lone unsigned overlay
// match can only ever reach "warn" (Decision.Allow stays true). The
// quarantine here is driven by handler.go's watch-specific hit gating
// (catalogDecision.Level != "allow"), not by the catalog decision reaching
// "block" — proving the overlay is consulted at all, which is exactly what
// reverting handler.go's NewMultiIndexWithOverlay back to plain NewMultiIndex
// would break (the overlay becomes invisible to policy.Evaluate, the
// extension is never quarantined, and this test fails).
func TestHandleNewExtensionOverlayHit(t *testing.T) {
	ctx := context.Background()

	// Bumblebee index contains only an unrelated entry — the ONLY possible
	// match is the overlay.
	indexDir := t.TempDir()
	indexPath := filepath.Join(indexDir, "beekeeper.idx")
	if err := catalog.BuildIndex(indexPath, []catalog.Entry{
		newSignedTestEntry("editor-extension", "unrelated.pkg"),
	}); err != nil {
		t.Fatalf("BuildIndex: %v", err)
	}

	testDir := t.TempDir()
	cacheDir := filepath.Join(testDir, "catalogs")
	if err := os.MkdirAll(cacheDir, 0700); err != nil {
		t.Fatal(err)
	}

	const publisher = "evil"
	const name = "confirmed-malicious-watch-overlay-pkg"
	const version = "1.0.0"
	buildWatchOverlayTestIndex(t, cacheDir, "editor-extension", publisher+"."+name)

	quarantineDir := t.TempDir()
	auditDir := t.TempDir()
	auditPath := filepath.Join(auditDir, "audit.ndjson")
	watchRoot := t.TempDir()

	extDir := filepath.Join(watchRoot, publisher+"."+name+"-"+version)
	if err := os.MkdirAll(extDir, 0o700); err != nil {
		t.Fatal(err)
	}
	pkgJSON := []byte(`{"publisher":"` + publisher + `","name":"` + name + `","version":"` + version + `","displayName":"Overlay Test Ext"}`)
	if err := os.WriteFile(filepath.Join(extDir, "package.json"), pkgJSON, 0o600); err != nil {
		t.Fatal(err)
	}

	// Release published well outside the age-block window (72h) so the
	// release-age check independently ALLOWS — the ONLY reason for the
	// quarantine below is the local-overlay catalog match.
	testNow := time.Date(2026, 5, 26, 12, 0, 0, 0, time.UTC)
	publishedAt := testNow.Add(-72 * time.Hour)
	mktCacheDir := filepath.Join(cacheDir, "marketplace-cache", publisher, name)
	if err := os.MkdirAll(mktCacheDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cacheEntry := map[string]interface{}{
		"published_at": publishedAt.UTC().Format(time.RFC3339),
		"cached_at":    testNow.UTC().Format(time.RFC3339),
		"missing":      false,
	}
	cacheBytes, _ := json.Marshal(cacheEntry)
	if err := os.WriteFile(filepath.Join(mktCacheDir, version+".json"), cacheBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	handler := NewHandler(
		indexPath, cacheDir, quarantineDir, auditPath,
		notify.Config{Enabled: false},
		"", // no socket token
		&http.Client{Timeout: 4 * time.Second},
		func() time.Time { return testNow },
		[]string{watchRoot},
	)

	handler.HandleNewExtension(ctx, extDir)

	// The extension must have been quarantined (moved out of the watched root).
	if _, err := os.Stat(extDir); !os.IsNotExist(err) {
		t.Errorf("extension should have been quarantined via the local-overlay match; stat err = %v", err)
	}

	manifests, err := quarantine.List(quarantineDir)
	if err != nil {
		t.Fatalf("quarantine.List: %v", err)
	}
	if len(manifests) != 1 {
		t.Fatalf("want 1 quarantine entry (local-overlay hit), got %d", len(manifests))
	}

	// Confirm the local-overlay source specifically drove the quarantine (not
	// release age): the manifest's catalog matches must include the
	// "local-overlay" source.
	var sawOverlaySource bool
	for _, cm := range manifests[0].CatalogMatches {
		if cm.CatalogSource == "local-overlay" {
			sawOverlaySource = true
			break
		}
	}
	if !sawOverlaySource {
		t.Errorf("quarantine manifest catalog matches do not include local-overlay source: %+v", manifests[0].CatalogMatches)
	}
}

// TestHandleNewExtensionNoLocalOverlayUnchanged is the fail-closed regression
// guard for FRB-05/ACT-06 on the watch surface: when no local-overlay.idx
// file exists at h.CacheDir, NewMultiIndexWithOverlay must leave Overlay nil
// and a clean extension (no bumblebee match, old release) must NOT be
// quarantined — proving a first-run machine with no overlay behaves
// identically to before this wiring landed.
func TestHandleNewExtensionNoLocalOverlayUnchanged(t *testing.T) {
	ctx := context.Background()

	indexDir := t.TempDir()
	indexPath := filepath.Join(indexDir, "beekeeper.idx")
	if err := catalog.BuildIndex(indexPath, []catalog.Entry{
		newSignedTestEntry("editor-extension", "unrelated.pkg"),
	}); err != nil {
		t.Fatalf("BuildIndex: %v", err)
	}

	cacheDir := t.TempDir() // no local-overlay.idx written — first-run state
	quarantineDir := t.TempDir()
	auditDir := t.TempDir()
	auditPath := filepath.Join(auditDir, "audit.ndjson")
	watchRoot := t.TempDir()

	const publisher = "evil"
	const name = "confirmed-malicious-watch-overlay-pkg"
	const version = "1.0.0"
	extDir := filepath.Join(watchRoot, publisher+"."+name+"-"+version)
	if err := os.MkdirAll(extDir, 0o700); err != nil {
		t.Fatal(err)
	}
	pkgJSON := []byte(`{"publisher":"` + publisher + `","name":"` + name + `","version":"` + version + `","displayName":"Overlay Test Ext"}`)
	if err := os.WriteFile(filepath.Join(extDir, "package.json"), pkgJSON, 0o600); err != nil {
		t.Fatal(err)
	}

	testNow := time.Date(2026, 5, 26, 12, 0, 0, 0, time.UTC)
	publishedAt := testNow.Add(-72 * time.Hour)
	mktCacheDir := filepath.Join(cacheDir, "marketplace-cache", publisher, name)
	if err := os.MkdirAll(mktCacheDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cacheEntry := map[string]interface{}{
		"published_at": publishedAt.UTC().Format(time.RFC3339),
		"cached_at":    testNow.UTC().Format(time.RFC3339),
		"missing":      false,
	}
	cacheBytes, _ := json.Marshal(cacheEntry)
	if err := os.WriteFile(filepath.Join(mktCacheDir, version+".json"), cacheBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	handler := NewHandler(
		indexPath, cacheDir, quarantineDir, auditPath,
		notify.Config{Enabled: false},
		"",
		&http.Client{Timeout: 4 * time.Second},
		func() time.Time { return testNow },
		[]string{watchRoot},
	)

	handler.HandleNewExtension(ctx, extDir)

	if _, err := os.Stat(extDir); err != nil {
		t.Errorf("clean extension was quarantined unexpectedly with no overlay file present: %v", err)
	}
	manifests, err := quarantine.List(quarantineDir)
	if err != nil {
		t.Fatalf("quarantine.List: %v", err)
	}
	if len(manifests) != 0 {
		t.Fatalf("want 0 quarantine entries with no overlay present, got %d", len(manifests))
	}
}
