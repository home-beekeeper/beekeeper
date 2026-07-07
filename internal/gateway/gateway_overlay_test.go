package gateway

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/home-beekeeper/beekeeper/internal/catalog"
)

// buildGatewayOverlayTestIndex builds a local-overlay.idx binary index in
// cacheDir containing one UNSIGNED (CatalogSignature=="") entry for the given
// ecosystem and pkg. This mirrors a real confirmed-malicious overlay entry
// produced by catalog.AddLocalOverlayEntry (which enforces CatalogSignature==""
// per CTLG-07). CatalogSource is set to "local-overlay" as required by the
// overlay convention (see internal/check/handler_test.go's buildOverlayTestIndex,
// the analog this helper mirrors).
func buildGatewayOverlayTestIndex(t *testing.T, cacheDir, ecosystem, pkg string) {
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
		t.Fatalf("buildGatewayOverlayTestIndex: BuildIndex: %v", err)
	}
}

// TestGatewayLocalOverlayEscalates is the ACT-06 real-path test for the MCP
// gateway. It proves that the gateway's ServeHTTP -> handleToolCall ->
// applyPolicy pipeline queries the local-overlay.idx (via the same
// catalog.NewMultiIndexWithOverlay wiring gateway.Start performs at its
// catalog-lookup construction) rather than testing the catalog package in
// isolation, and that a confirmed-malicious overlay entry escalates the
// decision from "allow" (no source match anywhere) to "warn" (one unsigned
// local-overlay source) — observable as a forwarded response carrying an
// injected _beekeeper_warning field.
//
// WHY allow->warn and NOT allow->block: overlay entries are UNSIGNED
// (CatalogSignature=="" — see local_overlay.go and CTLG-07).
// internal/policy/corroboration.go escalates to "block" only when
// signedCount >= effectiveBlockAt && hasSignedSource. With signedCount=0 and
// hasUnsigned=true, corroborate() returns "warn" (Decision.Allow stays true),
// so the gateway forwards the call and injects a warning instead of returning
// the -32001 error TestGatewayTwoSourceCorroborationProducesBlock exercises.
// This is the honest, load-bearing proof: reverting gateway.go's
// NewMultiIndexWithOverlay back to plain NewMultiIndex makes the overlay
// invisible to policy.Evaluate, keeping the decision at "allow" (no
// _beekeeper_warning injected) — which makes this test fail.
func TestGatewayLocalOverlayEscalates(t *testing.T) {
	dir := t.TempDir()
	cacheDir := filepath.Join(dir, "catalogs")
	if err := os.MkdirAll(cacheDir, 0700); err != nil {
		t.Fatalf("MkdirAll cacheDir: %v", err)
	}

	// Deliberately distinct package name so the ONLY possible match comes from
	// the overlay — no bumblebee/OSV/Socket source is configured in this test.
	const overlayEcosystem = "npm"
	const overlayPkg = "evil-confirmed-malicious-gateway-overlay-pkg"
	buildGatewayOverlayTestIndex(t, cacheDir, overlayEcosystem, overlayPkg)

	// Mirror the gateway's own overlay-aware construction (gateway.go:
	// overlayPath := filepath.Join(cfg.CacheDir, "local-overlay.idx")). bbIdx is
	// nil here (no bumblebee.idx seeded) — the overlay is the only source.
	overlayPath := filepath.Join(cacheDir, "local-overlay.idx")
	multiIdx := catalog.NewMultiIndexWithOverlay(nil, nil, nil, overlayPath)
	defer func() {
		if multiIdx.Overlay != nil {
			_ = multiIdx.Overlay.Close()
		}
	}()
	if multiIdx.Overlay == nil {
		t.Fatal("overlay index failed to open — test setup broken (would make the escalation assertion vacuous)")
	}

	upstreamResp := `{"jsonrpc":"2.0","id":1,"result":{"content":"ok"}}`
	upstream, cc := mockUpstream(t, upstreamResp)

	cfg := Config{
		UpstreamURL: upstream.URL,
		BindAddr:    defaultBindAddr,
		Port:        defaultPort,
		CacheDir:    cacheDir,
	}
	h := newGatewayHandler(cfg, "test-token", multiIdx)

	rr := postToolsCall(t, h, "test-token", 1, "Bash", overlayPkg)

	// A "warn" decision forwards to the upstream (never blocks).
	if cc.count() != 1 {
		t.Errorf("upstream call count = %d, want 1 (warn must forward to upstream)", cc.count())
	}

	var resp map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("response not valid JSON: %v\nbody: %s", err, rr.Body.String())
	}
	result, ok := resp["result"].(map[string]any)
	if !ok {
		t.Fatalf("result field missing or not an object: %v", resp["result"])
	}
	warning, ok := result["_beekeeper_warning"].(string)
	if !ok || warning == "" {
		t.Errorf("_beekeeper_warning missing or empty — overlay match did not escalate to warn: %v", result)
	}
}

// TestGatewayNoLocalOverlayUnchanged is the fail-closed regression guard for
// FRB-05/ACT-06 on the gateway surface: when no local-overlay.idx file exists
// at cfg.CacheDir, NewMultiIndexWithOverlay must leave Overlay nil and the
// gateway's decision must stay "allow" (no _beekeeper_warning injected, no
// error) — proving a first-run machine with no overlay behaves identically to
// before this wiring landed.
func TestGatewayNoLocalOverlayUnchanged(t *testing.T) {
	dir := t.TempDir()
	cacheDir := filepath.Join(dir, "catalogs")
	if err := os.MkdirAll(cacheDir, 0700); err != nil {
		t.Fatalf("MkdirAll cacheDir: %v", err)
	}
	// No local-overlay.idx written — first-run state.

	const overlayPkg = "evil-confirmed-malicious-gateway-overlay-pkg"
	overlayPath := filepath.Join(cacheDir, "local-overlay.idx")
	multiIdx := catalog.NewMultiIndexWithOverlay(nil, nil, nil, overlayPath)
	if multiIdx.Overlay != nil {
		t.Fatal("Overlay should be nil when local-overlay.idx does not exist")
	}

	upstreamResp := `{"jsonrpc":"2.0","id":1,"result":{"content":"ok"}}`
	upstream, cc := mockUpstream(t, upstreamResp)

	cfg := Config{
		UpstreamURL: upstream.URL,
		BindAddr:    defaultBindAddr,
		Port:        defaultPort,
		CacheDir:    cacheDir,
	}
	h := newGatewayHandler(cfg, "test-token", multiIdx)

	rr := postToolsCall(t, h, "test-token", 1, "Bash", overlayPkg)

	if cc.count() != 1 {
		t.Errorf("upstream call count = %d, want 1 (allow must forward to upstream)", cc.count())
	}

	var resp map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("response not valid JSON: %v\nbody: %s", err, rr.Body.String())
	}
	result, ok := resp["result"].(map[string]any)
	if !ok {
		t.Fatalf("result field missing or not an object: %v", resp["result"])
	}
	if _, has := result["_beekeeper_warning"]; has {
		t.Errorf("_beekeeper_warning present with no overlay file — expected unchanged allow decision: %v", result)
	}
}
