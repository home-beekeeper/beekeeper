package aggregate

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/home-beekeeper/beekeeper/internal/platform"
)

// Allowlist is the operator-managed set of CommonNames (CNs) authorized to
// enroll into the fleet. It is the S1 fix (D-01): the shared org bearer
// token proves "has org access at all"; the allowlist proves "is this
// specific machine". The two are independent gates in handleEnroll.
//
// Persistence mirrors Store: an owner-only (0600) JSON file — an owner-only
// rewrite (O_TRUNC, not atomic) on every Add/Remove — guarded by a
// sync.RWMutex for concurrent access safety.
type Allowlist struct {
	mu   sync.RWMutex
	cns  map[string]struct{}
	path string
}

// LoadAllowlist loads the CN allowlist from path. If the file does not exist,
// LoadAllowlist returns an empty, usable allowlist (no error) — an absent
// file means no CN is authorized (deny-all, fail-closed), not "gate
// disabled". The gate-skip semantics for unit-test harnesses live at the
// server.allowlist == nil level (server.go), not here: a non-nil *Allowlist
// with zero entries always denies every CN.
//
// path is typically <StateDir>/aggregate/allowlist.json.
func LoadAllowlist(path string) (*Allowlist, error) {
	a := &Allowlist{
		cns:  make(map[string]struct{}),
		path: path,
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			// Absent file is normal at first run — return an empty (deny-all)
			// allowlist, not an error.
			return a, nil
		}
		return nil, fmt.Errorf("aggregate: LoadAllowlist: read %q: %w", path, err)
	}

	var cns []string
	if err := json.Unmarshal(data, &cns); err != nil {
		return nil, fmt.Errorf("aggregate: LoadAllowlist: parse %q: %w", path, err)
	}
	for _, cn := range cns {
		a.cns[cn] = struct{}{}
	}

	return a, nil
}

// Allowed reports whether cn is present in the allowlist. Safe for
// concurrent use (acquires RLock).
func (a *Allowlist) Allowed(cn string) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	_, ok := a.cns[cn]
	return ok
}

// Add inserts cn into the allowlist and persists via Save. Idempotent — adding
// an already-present CN is a no-op write (still succeeds).
func (a *Allowlist) Add(cn string) error {
	a.mu.Lock()
	a.cns[cn] = struct{}{}
	a.mu.Unlock()
	return a.Save()
}

// Remove deletes cn from the allowlist and persists via Save. Idempotent —
// removing a CN that is not present is a no-op write (still succeeds).
//
// Used by `beekeeper aggregate revoke` (T-36-UNREVOKE, NEW-2 fix): revoking a
// machine also withdraws its enrollment authorization, so a revoked machine
// that still holds the shared enrollment token cannot simply re-enroll and
// un-revoke itself — it must be explicitly re-allowed by an operator first.
func (a *Allowlist) Remove(cn string) error {
	a.mu.Lock()
	delete(a.cns, cn)
	a.mu.Unlock()
	return a.Save()
}

// Reload re-reads the allowlist file from disk and REPLACES the in-memory
// set with its contents (CQ-1/T-36-UNREVOKE fix): the file is the source of
// truth, so a CN removed on disk (e.g. by `aggregate revoke`) disappears
// from a running aggregator's in-memory allowlist too, and a CN newly added
// (`aggregate allow`) appears, without requiring a restart.
//
// Unlike Store.ReloadRevocations (union-only, monotonic — revocations can
// only ever be added), Reload is a full replace: allowlist membership can
// both shrink (revoke) and grow (allow). A missing file replaces the
// in-memory set with an empty (deny-all) one, matching LoadAllowlist's
// contract — that narrows access, which is fail-closed-safe. An UNREADABLE
// or MALFORMED file, however, returns an error and leaves the in-memory set
// COMPLETELY UNCHANGED: a transient read/parse error must never widen access
// by clobbering a good set with an empty one, and must never narrow it to
// deny-all either (that would be a mid-run denial-of-service for every
// already-allowed machine). The caller (the reload ticker in server.go) logs
// the error and retries on the next tick.
func (a *Allowlist) Reload() error {
	data, err := os.ReadFile(a.path)
	if err != nil {
		if os.IsNotExist(err) {
			a.mu.Lock()
			a.cns = make(map[string]struct{})
			a.mu.Unlock()
			return nil
		}
		return fmt.Errorf("aggregate: Allowlist.Reload: read %q: %w", a.path, err)
	}

	var cns []string
	if err := json.Unmarshal(data, &cns); err != nil {
		return fmt.Errorf("aggregate: Allowlist.Reload: parse %q: %w", a.path, err)
	}

	next := make(map[string]struct{}, len(cns))
	for _, cn := range cns {
		next[cn] = struct{}{}
	}

	a.mu.Lock()
	a.cns = next
	a.mu.Unlock()
	return nil
}

// Save marshals the allowlist to the JSON file at a.path as a stable-ordered
// array (sorted). The file is written owner-only (0600), mirroring Store.Save
// exactly (T-32-06 pattern) so the allowlist enjoys the same
// self-protection guarantees as the enrolled-machines registry.
func (a *Allowlist) Save() error {
	// Collect and sort CNs under lock for a consistent snapshot.
	a.mu.RLock()
	cns := make([]string, 0, len(a.cns))
	for cn := range a.cns {
		cns = append(cns, cn)
	}
	a.mu.RUnlock()
	sort.Strings(cns)

	// Marshal and write outside the lock (I/O should not hold the mutex).
	data, err := json.Marshal(cns)
	if err != nil {
		return fmt.Errorf("aggregate: Allowlist.Save: marshal allowlist: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(a.path), 0o700); err != nil {
		return fmt.Errorf("aggregate: Allowlist.Save: create allowlist directory: %w", err)
	}

	// Owner-only write, mirroring Store.Save (T-32-06).
	f, err := os.OpenFile(a.path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("aggregate: Allowlist.Save: open %q: %w", a.path, err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("aggregate: Allowlist.Save: write allowlist: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("aggregate: Allowlist.Save: close allowlist file: %w", err)
	}
	return platform.SetOwnerOnly(a.path)
}
