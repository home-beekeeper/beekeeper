package corpus

import (
	"time"

	"go.etcd.io/bbolt"

	"github.com/home-beekeeper/beekeeper/internal/platform"
)

// nonceStoreOpenTimeout bounds how long Open waits to acquire bbolt's
// exclusive file lock before giving up. bbolt.Open blocks indefinitely by
// default when another handle already holds the lock (e.g. a stray second
// `catalogs watch` daemon instance) — a bounded Timeout makes lock
// contention fail FAST with a clear error instead of hanging, which is
// itself part of the fail-closed contract: an unavailable nonce store must
// make the caller treat every envelope as unverifiable (reject), never
// silently skip the replay check by hanging forever.
const nonceStoreOpenTimeout = 2 * time.Second

// nonceBucket is the single bbolt bucket used to store nonces. Key = nonce
// (raw bytes of the string); Value = issued_at (RFC3339), used only for
// prune-cutoff comparisons.
var nonceBucket = []byte("nonces")

// NonceStore is a durable, restart-surviving replay-defense store backed by
// a single-file bbolt database. It supersedes
// internal/aggregate/ingest_guards.go's in-memory-only seenNonceSet for the
// receive-side actuator (PUSH-05) — a captured, validly-signed envelope
// replayed after a machine/aggregator restart must still be rejected.
//
// NonceStore should be opened ONCE by the same long-lived process that owns
// SSESubscribe (the `catalogs watch` daemon) and closed on daemon shutdown.
// Do not open/close it per-envelope: bbolt takes an exclusive file lock for
// the lifetime of the open handle, so short-lived opens would either
// serialize every envelope through a slow open/close cycle or race a
// concurrent process for the lock.
type NonceStore struct {
	db *bbolt.DB
}

// Open opens (creating if absent) a bbolt-backed NonceStore at path. The
// file is created 0600 (owner-only) and, after a successful open, hardened
// with platform.SetOwnerOnly to match every other StateDir artifact's
// owner-only convention (mirrors sse_client.go's OrgSigningPublicKeyPath
// hardening).
//
// Open uses a bounded Options.Timeout so lock contention (e.g. a second
// process attempting to open the same file while a daemon already holds it)
// fails fast rather than hanging — callers MUST treat any non-nil error
// here as fail-closed (reject replay checks / block), never as "skip and
// continue".
func Open(path string) (*NonceStore, error) {
	db, err := bbolt.Open(path, 0o600, &bbolt.Options{Timeout: nonceStoreOpenTimeout})
	if err != nil {
		return nil, err
	}
	if err := platform.SetOwnerOnly(path); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &NonceStore{db: db}, nil
}

// Close closes the underlying bbolt database handle.
func (s *NonceStore) Close() error {
	return s.db.Close()
}

// SeenThenAdd is the durable analog of
// internal/aggregate/ingest_guards.go's seenNonceSet.SeenThenAdd, mirroring
// its cutoff math exactly (cutoff = now - maxAgeSec) but backed by a bbolt
// bucket instead of an in-memory map, so the replay decision survives a
// process restart.
//
// The whole check-prune-add sequence runs inside a single db.Update
// transaction, making it atomic in the same sense the in-memory version's
// mutex-guarded critical section is atomic — this avoids a TOCTOU race
// where two concurrent callers carrying the same nonce could both observe
// "not seen" before either records it.
//
// If nonce is already present in the bucket, SeenThenAdd returns
// (true, nil) IMMEDIATELY, before any prune scan and before any Put/Delete
// — the replay branch performs NO bucket mutation. Otherwise it prunes
// entries whose stored issued_at is older than now-maxAgeSec (entries that
// could no longer pass freshness anyway, so pruning them can never affect
// a still-in-window nonce), records nonce -> issuedAtRFC3339, and returns
// (false, nil).
//
// Any error returned here (bucket creation failure, transaction failure)
// MUST be treated by the caller as "cannot prove not-a-replay" and result
// in a reject — never in silently skipping the replay check.
func (s *NonceStore) SeenThenAdd(nonce, issuedAtRFC3339 string, now time.Time, maxAgeSec int) (replay bool, err error) {
	err = s.db.Update(func(tx *bbolt.Tx) error {
		b, bErr := tx.CreateBucketIfNotExists(nonceBucket)
		if bErr != nil {
			return bErr
		}

		if v := b.Get([]byte(nonce)); v != nil {
			replay = true
			return nil // already seen — do not re-add, do not prune, do not mutate
		}

		// Prune stale entries within the SAME transaction as the add, so
		// the whole check-prune-add sequence is atomic (mirrors
		// aggregate.seenNonceSet.SeenThenAdd's exact cutoff math).
		cutoff := now.Add(-time.Duration(maxAgeSec) * time.Second)
		c := b.Cursor()
		for k, v := c.First(); k != nil; k, v = c.Next() {
			t, perr := time.Parse(time.RFC3339, string(v))
			if perr == nil && t.Before(cutoff) {
				if dErr := b.Delete(k); dErr != nil {
					return dErr
				}
			}
		}

		return b.Put([]byte(nonce), []byte(issuedAtRFC3339))
	})
	return replay, err
}
