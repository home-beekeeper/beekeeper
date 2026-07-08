package aggregate

// allowlist_test.go — 36-08 gap_closure regression tests for NEW-2
// (revoked machine re-enrollment/un-revoke) and CQ-1 (allowlist has no
// hot-reload).

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestAllowlistLoadMalformedFileFailsClosed verifies LoadAllowlist's
// fail-closed contract on a corrupt file: a missing file yields an empty
// (deny-all) allowlist with no error, but a malformed (non-JSON-array) file
// returns an error rather than silently producing an unusable or,
// worse, wide-open allowlist.
func TestAllowlistLoadMalformedFileFailsClosed(t *testing.T) {
	dir := t.TempDir()

	// Missing file: empty, deny-all, no error.
	missingPath := filepath.Join(dir, "does-not-exist.json")
	a, err := LoadAllowlist(missingPath)
	if err != nil {
		t.Fatalf("LoadAllowlist(missing file): unexpected error: %v", err)
	}
	if a.Allowed("anything") {
		t.Error("LoadAllowlist(missing file): must deny-all, got Allowed(\"anything\")=true")
	}

	// Malformed file: corrupt JSON must error, not silently load as empty.
	malformedPath := filepath.Join(dir, "malformed.json")
	if err := os.WriteFile(malformedPath, []byte("{not valid json array"), 0o600); err != nil {
		t.Fatalf("write malformed file: %v", err)
	}
	if _, err := LoadAllowlist(malformedPath); err == nil {
		t.Fatal("LoadAllowlist(malformed file): expected an error, got nil")
	}
}

// TestAllowlistReloadReplaceSemantics verifies Reload's replace (not
// union-only) contract: a CN added by one Allowlist instance and Saved
// becomes visible to a second instance after Reload(); a CN subsequently
// removed from the file disappears from that second instance after another
// Reload() (CQ-1/T-36-UNREVOKE).
func TestAllowlistReloadReplaceSemantics(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "allowlist.json")

	writer, err := LoadAllowlist(path)
	if err != nil {
		t.Fatalf("LoadAllowlist(writer): %v", err)
	}

	// A second instance, mirroring how the running aggregator's in-memory
	// allowlist and the out-of-process `aggregate allow`/`aggregate revoke`
	// CLI are separate Allowlist instances backed by the same file.
	reader, err := LoadAllowlist(path)
	if err != nil {
		t.Fatalf("LoadAllowlist(reader): %v", err)
	}

	const cn = "reload-test-cn"
	if err := writer.Add(cn); err != nil {
		t.Fatalf("writer.Add(%q): %v", cn, err)
	}

	// Before Reload, reader must not yet observe the change (proves Reload,
	// not automatic file-watching, is what propagates it).
	if reader.Allowed(cn) {
		t.Fatal("reader.Allowed before Reload: must still be false (stale in-memory snapshot)")
	}

	if err := reader.Reload(); err != nil {
		t.Fatalf("reader.Reload() after Add: %v", err)
	}
	if !reader.Allowed(cn) {
		t.Fatal("reader.Allowed after Reload: expected true, got false — Reload must pick up a newly-added CN")
	}

	// Now remove cn from the file (mirrors `aggregate revoke`'s allowlist
	// removal) and Reload again — replace semantics means the CN must
	// disappear, unlike Store.ReloadRevocations' union-only monotonicity.
	if err := writer.Remove(cn); err != nil {
		t.Fatalf("writer.Remove(%q): %v", cn, err)
	}
	if err := reader.Reload(); err != nil {
		t.Fatalf("reader.Reload() after Remove: %v", err)
	}
	if reader.Allowed(cn) {
		t.Fatal("reader.Allowed after Remove+Reload: expected false, got true — Reload must be a full replace, not union-only")
	}
}

// TestAllowlistReloadMissingFileDeniesAll verifies that Reload against an
// absent file replaces the in-memory set with empty (deny-all), matching
// LoadAllowlist's contract — narrowing access on a missing file is
// fail-closed-safe (not the "never widen" prohibition, which only concerns
// unreadable/malformed files).
func TestAllowlistReloadMissingFileDeniesAll(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "allowlist.json")

	a, err := LoadAllowlist(path)
	if err != nil {
		t.Fatalf("LoadAllowlist: %v", err)
	}
	if err := a.Add("some-cn"); err != nil {
		t.Fatalf("Add: %v", err)
	}

	// Remove the file out from under the allowlist entirely.
	if err := os.Remove(path); err != nil {
		t.Fatalf("os.Remove(path): %v", err)
	}

	if err := a.Reload(); err != nil {
		t.Fatalf("Reload(missing file): unexpected error: %v", err)
	}
	if a.Allowed("some-cn") {
		t.Error("Reload(missing file): must deny-all, got Allowed(\"some-cn\")=true")
	}
}

// TestAllowlistReloadMalformedFileNeverWidensAccess is the CQ-1 fail-safe
// proof required by the plan's prohibitions: a transient unreadable/malformed
// read on Reload must return an error and leave the in-memory set COMPLETELY
// UNCHANGED — it must never widen access (clobber a good set with empty) and
// must never narrow it to deny-all either (that would be a mid-run denial of
// service for every already-allowed machine).
func TestAllowlistReloadMalformedFileNeverWidensAccess(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "allowlist.json")

	a, err := LoadAllowlist(path)
	if err != nil {
		t.Fatalf("LoadAllowlist: %v", err)
	}
	const cn = "already-allowed-cn"
	if err := a.Add(cn); err != nil {
		t.Fatalf("Add: %v", err)
	}

	// Corrupt the file in place (simulating a torn write or disk corruption).
	if err := os.WriteFile(path, []byte("{not valid json array"), 0o600); err != nil {
		t.Fatalf("corrupt allowlist file: %v", err)
	}

	if err := a.Reload(); err == nil {
		t.Fatal("Reload(malformed file): expected an error, got nil")
	}

	// The in-memory set must be untouched by the failed reload — still
	// allowing the CN it already allowed, not deny-all and not wide-open.
	if !a.Allowed(cn) {
		t.Error("Reload(malformed file): in-memory allowlist must be left unchanged (still allowing pre-existing CN), got denied")
	}
	if a.Allowed("never-was-allowed") {
		t.Error("Reload(malformed file): must never widen access to an unrelated CN")
	}
}

// TestRevokeRemovesAllowlistCNDeniesReenroll is the T-36-UNREVOKE/NEW-2
// integration proof: revoking a machine (Store.Revoke) AND removing its CN
// from the allowlist (Allowlist.Remove — what `aggregate revoke` now does),
// followed by the running aggregator's allowlist Reload (simulating the
// reload ticker firing), denies a subsequent re-enrollment attempt for that
// CN with 403 — closing the vector where a revoked-but-still-allowlisted,
// still-token-holding machine could re-enroll straight back to active.
func TestRevokeRemovesAllowlistCNDeniesReenroll(t *testing.T) {
	tc := newTestCerts(t)
	tc.cfg.AllowlistPath = filepath.Join(t.TempDir(), "allowlist.json")

	serverAllowlist, err := LoadAllowlist(tc.cfg.AllowlistPath)
	if err != nil {
		t.Fatalf("LoadAllowlist (server-side): %v", err)
	}

	addr, agg := startAggServer(t, tc)
	agg.allowlist = serverAllowlist

	client := buildMTLSClient(t, agg.caCertPEM, nil)

	const machineID = "revoke-then-reenroll-denied"
	if err := serverAllowlist.Add(machineID); err != nil {
		t.Fatalf("serverAllowlist.Add: %v", err)
	}

	// Initial enrollment succeeds.
	_, csrPEM := generateTestCSR(t, machineID)
	resp := postEnroll(t, client, addr, agg.cfg.EnrollmentToken, enrollRequest{
		CSRPEM:    string(csrPEM),
		MachineID: machineID,
	})
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Fatalf("initial enroll: got %d, want 200; body: %q", resp.StatusCode, body)
	}
	resp.Body.Close()

	// Simulate `beekeeper aggregate revoke <machineID>`: a SEPARATE Allowlist
	// instance loaded from the same on-disk file (mirroring the out-of-process
	// CLI), so this proves hot-RELOAD, not just in-process mutation.
	if err := agg.store.Revoke(machineID, time.Now().UTC()); err != nil {
		t.Fatalf("store.Revoke: %v", err)
	}
	cliAllowlist, err := LoadAllowlist(tc.cfg.AllowlistPath)
	if err != nil {
		t.Fatalf("LoadAllowlist (cli-side): %v", err)
	}
	if err := cliAllowlist.Remove(machineID); err != nil {
		t.Fatalf("cliAllowlist.Remove: %v", err)
	}

	// The running server's in-memory allowlist does not yet know — until its
	// Reload runs (simulating the server.go ticker firing).
	if err := agg.allowlist.Reload(); err != nil {
		t.Fatalf("agg.allowlist.Reload: %v", err)
	}
	if agg.allowlist.Allowed(machineID) {
		t.Fatal("agg.allowlist.Allowed after revoke+Reload: expected false")
	}

	// A subsequent re-enrollment attempt (fresh CSR, same CommonName) must
	// now be denied 403 by the allowlist gate — not accepted (which would
	// re-activate the revoked machine).
	_, csrPEM2 := generateTestCSR(t, machineID)
	resp2 := postEnroll(t, client, addr, agg.cfg.EnrollmentToken, enrollRequest{
		CSRPEM:    string(csrPEM2),
		MachineID: machineID,
	})
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusForbidden {
		body, _ := io.ReadAll(resp2.Body)
		t.Fatalf("re-enroll after revoke: got %d, want 403; body: %q", resp2.StatusCode, body)
	}
}
