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
