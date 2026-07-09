package aggregate

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/home-beekeeper/beekeeper/internal/platform"
)

// EnrolledMachine represents a machine that has been enrolled into the org fleet.
// It is stored in enrolled-machines.json and keyed by MachineID.
type EnrolledMachine struct {
	// MachineID is the stable identity string for the machine (e.g. the
	// CommonName from the machine's enrollment certificate).
	MachineID string `json:"machine_id"`

	// PublicKeyHex is the hex-encoded Ed25519 public key for this machine's
	// enrollment/push keypair.
	PublicKeyHex string `json:"public_key_hex"`

	// Label is a human-readable name for the machine, set by the operator.
	Label string `json:"label"`

	// EnrolledAt is when the machine was enrolled.
	EnrolledAt time.Time `json:"enrolled_at"`

	// RevokedAt is non-nil if the machine's enrollment has been revoked.
	// A nil value means the machine is active. Set by Revoke; persisted across restarts.
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
}

// Store is the enrolled-machines registry. It maintains an in-memory map keyed
// by MachineID and persists to a JSON file (enrolled-machines.json) on mutation.
//
// IsRevoked is O(1) via RLock + map lookup. Save is O(n log n) due to stable-sort.
// Concurrent reads are safe; writes (Add, Revoke, Save) serialize via mu.
type Store struct {
	mu       sync.RWMutex
	machines map[string]EnrolledMachine
	path     string
}

// LoadStore loads the enrolled-machines registry from path. If the file does not
// exist, LoadStore returns an empty, usable store (no error) — the store is created
// on the first Save/Add/Revoke call.
//
// path is typically <StateDir>/aggregate/enrolled-machines.json.
func LoadStore(path string) (*Store, error) {
	s := &Store{
		machines: make(map[string]EnrolledMachine),
		path:     path,
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			// Absent file is normal at first run — return an empty store.
			return s, nil
		}
		return nil, fmt.Errorf("aggregate: LoadStore: read %q: %w", path, err)
	}

	var machines []EnrolledMachine
	if err := json.Unmarshal(data, &machines); err != nil {
		return nil, fmt.Errorf("aggregate: LoadStore: parse %q: %w", path, err)
	}
	for _, m := range machines {
		s.machines[m.MachineID] = m
	}

	return s, nil
}

// Save marshals the store to the JSON file at s.path as a stable-ordered array
// (sorted by MachineID). The file is written owner-only (0600) so only the
// aggregator process can read the revocation state (T-32-06).
func (s *Store) Save() error {
	// Collect and sort machine IDs under lock for a consistent snapshot.
	s.mu.Lock()
	ids := make([]string, 0, len(s.machines))
	for id := range s.machines {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	machines := make([]EnrolledMachine, 0, len(ids))
	for _, id := range ids {
		machines = append(machines, s.machines[id])
	}
	s.mu.Unlock()

	// Marshal and write outside the lock (I/O should not hold the mutex).
	data, err := json.Marshal(machines)
	if err != nil {
		return fmt.Errorf("aggregate: Save: marshal enrolled machines: %w", err)
	}

	if err := writeOwnerOnlyBytes(s.path, data); err != nil {
		return fmt.Errorf("aggregate: Save: %w", err)
	}
	return nil
}

// writeOwnerOnlyBytes writes data to path as an owner-only (0600) file,
// creating the parent directory (0700) if needed. It is shared by Store.Save
// and Allowlist.Save (previously duplicated in each) so the two registries'
// on-disk write discipline can never silently drift apart.
//
// This is a non-atomic O_TRUNC write, mirroring the prior duplicated
// behavior exactly (LOW, plan 36-08-03) — NOT a temp-file-plus-rename. A
// crash mid-write can leave a truncated file; that risk is unchanged from
// before this refactor and is out of scope here.
func writeOwnerOnlyBytes(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create directory %q: %w", filepath.Dir(path), err)
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("open %q: %w", path, err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("write %q: %w", path, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close %q: %w", path, err)
	}
	return platform.SetOwnerOnly(path)
}

// Add inserts a machine into the registry and persists via Save. If a machine with
// the same MachineID already exists, it is overwritten.
//
// Add is retained for internal callers that intentionally supersede a record
// (e.g. ReloadRevocations' in-process bookkeeping). handleEnroll — the only
// caller that processes an untrusted, externally-submitted enrollment — MUST
// use AddIfAbsentOrRevoked instead, so a re-enrollment of an already-active
// CommonName can never silently overwrite/un-revoke an existing record
// (S1 identity-takeover fix, D-01, T-36-S1b).
func (s *Store) Add(m EnrolledMachine) error {
	s.mu.Lock()
	s.machines[m.MachineID] = m
	s.mu.Unlock()
	return s.Save()
}

// errActiveEnrollmentExists is returned by AddIfAbsentOrRevoked when the
// target MachineID already has an active (non-revoked) record. Callers
// (handleEnroll) map this to a 409 Conflict response with zero state
// mutation — the S1 identity-takeover fix (D-01, T-36-S1b).
var errActiveEnrollmentExists = fmt.Errorf("aggregate: an active (non-revoked) enrollment already exists for this MachineID")

// AddIfAbsentOrRevoked inserts m into the registry and persists via Save,
// UNLESS an existing record for m.MachineID is present AND active
// (RevokedAt == nil) — in which case it returns errActiveEnrollmentExists
// and leaves the store completely unchanged (no lock-then-write of any
// kind). A revoked existing record, or no existing record at all, is
// superseded exactly like Add.
//
// This is the store-level half of the S1 fix (D-01): it closes the
// identity-takeover primitive regardless of which enrollment-identity gate
// (allowlist, per-machine secret, etc.) is chosen at the handler level.
func (s *Store) AddIfAbsentOrRevoked(m EnrolledMachine) error {
	s.mu.Lock()
	if existing, ok := s.machines[m.MachineID]; ok && existing.RevokedAt == nil {
		s.mu.Unlock()
		return errActiveEnrollmentExists
	}
	s.machines[m.MachineID] = m
	s.mu.Unlock()
	return s.Save()
}

// Get returns the EnrolledMachine for the given ID. The second return value is false
// if the machine is not in the registry.
func (s *Store) Get(id string) (EnrolledMachine, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, ok := s.machines[id]
	return m, ok
}

// Revoke marks a machine as revoked at the given time and persists the change.
// Returns an error if the machine is not in the registry (fail-closed; cannot revoke
// a machine that was never enrolled).
func (s *Store) Revoke(id string, at time.Time) error {
	s.mu.Lock()
	m, ok := s.machines[id]
	if !ok {
		s.mu.Unlock()
		return fmt.Errorf("aggregate: Revoke: machine %q not found in registry", id)
	}
	m.RevokedAt = &at
	s.machines[id] = m
	s.mu.Unlock()
	return s.Save()
}

// IsRevoked reports whether the machine with the given ID is known AND has been
// revoked (RevokedAt != nil). Unknown machines return false — mTLS certificate chain
// verification is the primary gate; the revoked-set is the secondary check (ENROLL-05).
//
// IsRevoked is safe for concurrent use (acquires RLock).
func (s *Store) IsRevoked(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, ok := s.machines[id]
	return ok && m.RevokedAt != nil
}

// ReloadRevocations re-reads the on-disk enrolled-machines file and applies any
// revocations found there to the in-memory store, so a running aggregator
// observes revocations written by the out-of-process `beekeeper aggregate
// revoke` CLI (WR-02) without a restart.
//
// It is deliberately UNION-ONLY and fail-closed:
//   - a machine marked revoked on disk becomes revoked in memory (either by
//     stamping RevokedAt on a known machine or by inserting a disk-only revoked
//     record);
//   - it NEVER clears an existing in-memory revocation, and NEVER deletes an
//     in-memory machine that is absent from disk. Revocation is monotonic —
//     reloading can only ever add revocations, never undo them — so a stale or
//     racing read can never re-enable a revoked machine.
//
// An absent file is not an error (nothing enrolled yet). A read/parse error is
// returned so the caller can log it, but the in-memory state is left intact
// (the previously-known revocations remain in force — fail-closed).
func (s *Store) ReloadRevocations() error {
	data, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("aggregate: ReloadRevocations: read %q: %w", s.path, err)
	}

	var machines []EnrolledMachine
	if err := json.Unmarshal(data, &machines); err != nil {
		return fmt.Errorf("aggregate: ReloadRevocations: parse %q: %w", s.path, err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for _, disk := range machines {
		if disk.RevokedAt == nil {
			continue // only revocations are applied; enrollments are owned in-memory
		}
		existing, ok := s.machines[disk.MachineID]
		if !ok {
			// Machine known only on disk (e.g. revoked in a config the running
			// server did not enroll) — record it as revoked. Fail-closed:
			// knowing about an extra revoked machine can only ever deny, never
			// grant.
			s.machines[disk.MachineID] = disk
			continue
		}
		if existing.RevokedAt == nil {
			existing.RevokedAt = disk.RevokedAt
			s.machines[disk.MachineID] = existing
		}
	}
	return nil
}
