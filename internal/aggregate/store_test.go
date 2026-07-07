package aggregate_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/home-beekeeper/beekeeper/internal/aggregate"
)

// TestStoreRoundTrip verifies that Add → Save → LoadStore round-trips a machine
// and the file is written (owner-only write is implicit via the corpus key pattern).
func TestStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "enrolled-machines.json")

	// LoadStore on an absent file must return an empty, usable store (no error).
	s, err := aggregate.LoadStore(storePath)
	if err != nil {
		t.Fatalf("LoadStore (absent file): %v", err)
	}

	m := aggregate.EnrolledMachine{
		MachineID:    "machine-001",
		PublicKeyHex: "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789",
		Label:        "test machine",
		EnrolledAt:   time.Now().UTC().Truncate(time.Second),
	}
	if err := s.Add(m); err != nil {
		t.Fatalf("Add: %v", err)
	}

	// Reload and verify.
	s2, err := aggregate.LoadStore(storePath)
	if err != nil {
		t.Fatalf("LoadStore (after Add): %v", err)
	}

	got, ok := s2.Get("machine-001")
	if !ok {
		t.Fatal("Get: machine-001 not found after reload")
	}
	if got.Label != "test machine" {
		t.Errorf("Label: got %q, want %q", got.Label, "test machine")
	}
	if got.PublicKeyHex != m.PublicKeyHex {
		t.Errorf("PublicKeyHex: got %q, want %q", got.PublicKeyHex, m.PublicKeyHex)
	}
}

// TestIsRevoked verifies that IsRevoked returns:
//   - false for an active machine (RevokedAt == nil)
//   - true for a machine with a non-nil RevokedAt
//   - false for an unknown machine ID
func TestIsRevoked(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "enrolled-machines.json")

	s, err := aggregate.LoadStore(storePath)
	if err != nil {
		t.Fatalf("LoadStore: %v", err)
	}

	now := time.Now().UTC()

	// Active machine: RevokedAt == nil → IsRevoked should return false.
	if err := s.Add(aggregate.EnrolledMachine{
		MachineID:  "active-001",
		EnrolledAt: now,
	}); err != nil {
		t.Fatalf("Add active: %v", err)
	}

	// Revoked machine: RevokedAt set → IsRevoked should return true.
	revokedAt := now
	if err := s.Add(aggregate.EnrolledMachine{
		MachineID:  "revoked-001",
		EnrolledAt: now,
		RevokedAt:  &revokedAt,
	}); err != nil {
		t.Fatalf("Add revoked: %v", err)
	}

	if s.IsRevoked("active-001") {
		t.Error("active machine should not be revoked")
	}
	if !s.IsRevoked("revoked-001") {
		t.Error("revoked machine should be revoked (RevokedAt non-nil)")
	}
	if s.IsRevoked("unknown-id") {
		t.Error("unknown machine should not be revoked (fail-open for IsRevoked; mTLS is primary gate)")
	}
}

// TestRevokePersists verifies that Revoke sets RevokedAt + saves to disk, and that
// a freshly-loaded store reports IsRevoked == true for the revoked machine.
func TestRevokePersists(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "enrolled-machines.json")

	s, err := aggregate.LoadStore(storePath)
	if err != nil {
		t.Fatalf("LoadStore: %v", err)
	}
	if err := s.Add(aggregate.EnrolledMachine{
		MachineID:  "machine-002",
		EnrolledAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("Add: %v", err)
	}

	// Before revocation: IsRevoked must be false.
	if s.IsRevoked("machine-002") {
		t.Error("pre-revocation: IsRevoked should be false")
	}

	// Revoke the machine.
	if err := s.Revoke("machine-002", time.Now().UTC()); err != nil {
		t.Fatalf("Revoke: %v", err)
	}

	// Reload from disk to prove persistence.
	s2, err := aggregate.LoadStore(storePath)
	if err != nil {
		t.Fatalf("LoadStore (after Revoke): %v", err)
	}
	if !s2.IsRevoked("machine-002") {
		t.Error("expected IsRevoked true after Revoke + reload (persistence proven)")
	}

	// Revoking an unknown machine must return an error.
	if err := s.Revoke("nonexistent", time.Now().UTC()); err == nil {
		t.Error("Revoke of unknown machine should return an error")
	}
}

// TestReloadRevocationsObservesOutOfProcessRevoke verifies WR-02: a running
// server's in-memory Store observes a revocation written by a SEPARATE process
// (the `beekeeper aggregate revoke` CLI, modelled here as a second Store on the
// same file) after ReloadRevocations, without a restart.
func TestReloadRevocationsObservesOutOfProcessRevoke(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "enrolled-machines.json")

	// The running server's store enrolls a machine (active).
	server, err := aggregate.LoadStore(storePath)
	if err != nil {
		t.Fatalf("LoadStore (server): %v", err)
	}
	if err := server.Add(aggregate.EnrolledMachine{
		MachineID:  "machine-live",
		EnrolledAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if server.IsRevoked("machine-live") {
		t.Fatal("pre-revocation: server store should not report revoked")
	}

	// A separate process (the CLI) loads the same file and revokes the machine.
	cli, err := aggregate.LoadStore(storePath)
	if err != nil {
		t.Fatalf("LoadStore (cli): %v", err)
	}
	if err := cli.Revoke("machine-live", time.Now().UTC()); err != nil {
		t.Fatalf("cli Revoke: %v", err)
	}

	// The running server does not observe it until it reloads.
	if server.IsRevoked("machine-live") {
		t.Fatal("server observed the CLI revocation before reload — impossible without reload wiring")
	}

	if err := server.ReloadRevocations(); err != nil {
		t.Fatalf("ReloadRevocations: %v", err)
	}
	if !server.IsRevoked("machine-live") {
		t.Error("after ReloadRevocations the server store must report machine-live revoked")
	}
}

// TestReloadRevocationsIsUnionOnlyAndFailClosed verifies ReloadRevocations
// never clears an existing in-memory revocation and never drops an in-memory
// machine absent from disk — revocation is monotonic (fail-closed).
func TestReloadRevocationsIsUnionOnlyAndFailClosed(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "enrolled-machines.json")

	// Disk holds a single active machine.
	disk, err := aggregate.LoadStore(storePath)
	if err != nil {
		t.Fatalf("LoadStore (disk): %v", err)
	}
	if err := disk.Add(aggregate.EnrolledMachine{MachineID: "on-disk", EnrolledAt: time.Now().UTC()}); err != nil {
		t.Fatalf("Add on-disk: %v", err)
	}

	// The server's in-memory store has a DIFFERENT machine, already revoked,
	// that is not represented on disk.
	server, err := aggregate.LoadStore(storePath)
	if err != nil {
		t.Fatalf("LoadStore (server): %v", err)
	}
	revokedAt := time.Now().UTC()
	if err := server.Add(aggregate.EnrolledMachine{
		MachineID:  "mem-only",
		EnrolledAt: revokedAt,
		RevokedAt:  &revokedAt,
	}); err != nil {
		t.Fatalf("Add mem-only: %v", err)
	}
	// Note: server.Add just rewrote the file to include mem-only. Rewrite disk
	// content back to only the active machine to model a divergent durable file.
	if err := disk.Save(); err != nil {
		t.Fatalf("disk Save: %v", err)
	}

	if err := server.ReloadRevocations(); err != nil {
		t.Fatalf("ReloadRevocations: %v", err)
	}

	// The in-memory revocation must survive even though disk does not list it.
	if !server.IsRevoked("mem-only") {
		t.Error("ReloadRevocations cleared an in-memory revocation (must be union-only, fail-closed)")
	}
}
