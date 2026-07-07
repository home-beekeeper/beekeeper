package scan

import (
	"bytes"
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/home-beekeeper/beekeeper/internal/catalog"
)

// buildScanOverlayTestIndex builds a local-overlay.idx binary index in
// cacheDir containing one UNSIGNED (CatalogSignature=="") entry for the given
// ecosystem and pkg. This mirrors a real confirmed-malicious overlay entry
// produced by catalog.AddLocalOverlayEntry (which enforces CatalogSignature==""
// per CTLG-07) — see internal/check/handler_test.go's buildOverlayTestIndex,
// the analog this helper mirrors. Versions is left empty so the resulting
// catalog match applies to any manifest version (no version-string coupling
// needed for this test).
func buildScanOverlayTestIndex(t *testing.T, cacheDir, ecosystem, pkg string) {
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
		t.Fatalf("buildScanOverlayTestIndex: BuildIndex: %v", err)
	}
}

// TestScanLocalOverlayEscalates is the ACT-06 real-path test for beekeeper
// scan. It proves that Scan -> evaluateExtension queries the local-overlay.idx
// (via the catalog.NewMultiIndexWithOverlay wiring at scanner.go's catalog-
// lookup construction) and that a confirmed-malicious overlay entry escalates
// the finding from "allow" (no source match anywhere) to "warn" (one unsigned
// local-overlay source).
//
// WHY allow->warn and NOT allow->block: overlay entries are UNSIGNED
// (CatalogSignature=="" — see local_overlay.go and CTLG-07).
// internal/policy/corroboration.go escalates to "block" only when
// signedCount >= effectiveBlockAt && hasSignedSource. With signedCount=0 and
// hasUnsigned=true, corroborate() returns "warn". This is the honest, load-
// bearing proof: reverting scanner.go's evaluateExtension to plain
// NewMultiIndex makes the overlay invisible to policy.Evaluate, keeping the
// finding at "allow" — which makes this test fail.
//
// The extension's release age is old (72h) so the release-age check does not
// independently force a hit — the ONLY source of the "warn" finding is the
// local overlay.
func TestScanLocalOverlayEscalates(t *testing.T) {
	old := runPollenFn
	defer func() { runPollenFn = old }()
	runPollenFn = func(_ context.Context, _ bool) (<-chan []byte, bool) { return nil, false }

	extRoot := t.TempDir()
	cacheDir := t.TempDir()
	testNow := time.Date(2026, 5, 26, 12, 0, 0, 0, time.UTC)

	const publisher = "evil"
	const name = "confirmed-malicious-scan-overlay-pkg"
	const version = "1.0.0"
	writeExtension(t, extRoot, publisher, name, version, "Overlay Test Ext")
	seedMarketplaceCache(t, cacheDir, publisher, name, version, testNow, 72*time.Hour) // old — release-age allows

	// Bumblebee index contains only an unrelated entry — the ONLY possible
	// match is the overlay.
	indexPath := emptyIndexAt(t)
	buildScanOverlayTestIndex(t, cacheDir, "editor-extension", publisher+"."+name)

	auditPath := filepath.Join(t.TempDir(), "audit.ndjson")

	var buf bytes.Buffer
	cfg := Config{
		ExtensionDirs: []string{extRoot},
		IndexPath:     indexPath,
		CacheDir:      cacheDir,
		AuditPath:     auditPath,
		HTTPClient:    &http.Client{Timeout: 200 * time.Millisecond},
		Now:           func() time.Time { return testNow },
	}
	if err := Scan(context.Background(), cfg, &buf); err != nil {
		t.Fatalf("Scan: %v", err)
	}

	if !strings.Contains(buf.String(), `"decision":"warn"`) {
		t.Errorf("expected a warn finding from the local-overlay match; got:\n%s", buf.String())
	}

	auditRec := readPolicyDecisionAudit(t, auditPath)
	if auditRec.Decision != "warn" {
		t.Errorf("audit decision = %q, want warn (local-overlay escalation)", auditRec.Decision)
	}
}

// TestScanNoLocalOverlayUnchanged is the fail-closed regression guard for
// FRB-05/ACT-06 on the scan surface: when no local-overlay.idx file exists at
// cfg.CacheDir, NewMultiIndexWithOverlay must leave Overlay nil and the
// finding must stay "allow" — proving a first-run machine with no overlay
// behaves identically to before this wiring landed.
func TestScanNoLocalOverlayUnchanged(t *testing.T) {
	old := runPollenFn
	defer func() { runPollenFn = old }()
	runPollenFn = func(_ context.Context, _ bool) (<-chan []byte, bool) { return nil, false }

	extRoot := t.TempDir()
	cacheDir := t.TempDir()
	testNow := time.Date(2026, 5, 26, 12, 0, 0, 0, time.UTC)

	const publisher = "evil"
	const name = "confirmed-malicious-scan-overlay-pkg"
	const version = "1.0.0"
	writeExtension(t, extRoot, publisher, name, version, "Overlay Test Ext")
	seedMarketplaceCache(t, cacheDir, publisher, name, version, testNow, 72*time.Hour)

	indexPath := emptyIndexAt(t)
	// No local-overlay.idx written — first-run state.

	var buf bytes.Buffer
	cfg := Config{
		ExtensionDirs: []string{extRoot},
		IndexPath:     indexPath,
		CacheDir:      cacheDir,
		HTTPClient:    &http.Client{Timeout: 200 * time.Millisecond},
		Now:           func() time.Time { return testNow },
	}
	if err := Scan(context.Background(), cfg, &buf); err != nil {
		t.Fatalf("Scan: %v", err)
	}

	if !strings.Contains(buf.String(), `"decision":"allow"`) {
		t.Errorf("expected an allow finding with no overlay file present; got:\n%s", buf.String())
	}
}
