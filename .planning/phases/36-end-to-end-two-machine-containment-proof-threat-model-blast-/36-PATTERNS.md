# Phase 36: End-to-End Two-Machine Containment Proof + THREAT-MODEL + Blast-Radius Audit - Pattern Map

**Mapped:** 2026-07-08
**Files analyzed:** 10 (new/modified)
**Analogs found:** 10 / 10 (RESEARCH.md already pinpointed exact file:line analogs for every file; this document adds concrete verified code excerpts)

## File Classification

| New/Modified File | Role | Data Flow | Closest Analog | Match Quality |
|---|---|---|---|---|
| `internal/aggregate/server.go` (`handleEnroll`, S1 fix) | controller (HTTP handler) | request-response | same file, `handleWhoami`/`handlePush` neighbors | exact (in-place modification) |
| `internal/aggregate/ca.go` (`SignCSR`, S1 fix) | service/utility (crypto) | request-response | same file (existing function) | exact |
| `internal/aggregate/store.go` (`Store.Add`, S1 fix) | model/store (CRUD) | CRUD | same file, `Revoke`/`Get` neighbors | exact |
| `internal/aggregate/push_handler.go` (`handlePush`, S2 reorder) | controller (HTTP handler) | request-response | same file (existing pipeline) | exact |
| `internal/aggregate/ratelimit.go` (new `AllowAt` method) | utility | transform | same file, existing `Allow` method | exact |
| `internal/config/layered.go` (`mergePushConfig` fix) | config/transform | transform | same file, sibling `mergeAggregateConfig`/other merge funcs | exact |
| `cmd/beekeeper/main.go` (`maybeStartSSESubscribe`, FetchAndPinOrgKey wiring) | provider/daemon wiring | event-driven | same file (existing function + doc comment anticipating this wiring) | exact |
| `cmd/beekeeper/fleet_two_machine_e2e_test.go` (new) | test (e2e) | event-driven / request-response | `cmd/beekeeper/corpus_moat_e2e_test.go` + `internal/aggregate/server_test.go` (`newTestCerts`/`startAggServer`) | exact (idiom + harness) |
| `internal/aggregate/server_test.go` or new `enroll_security_test.go` (S1 adversarial tests) | test (unit, adversarial) | request-response | same file's existing enroll tests | role-match |
| `internal/aggregate/*_test.go` + `cmd/beekeeper/*_test.go` (SDEF-03/06 grep-gate + adversarial tests) | test (static/grep-gate) | transform (source-scan) | `cmd/beekeeper/fleet_actuate_test.go:400` `TestFleetActuateSourceHasNoPurgeReference` | exact |
| `docs/THREAT-MODEL.md` §15 (new) + §11 refresh | doc | n/a | same file §10-14 structure | exact |

## Pattern Assignments

### `internal/aggregate/server.go` — `handleEnroll` (S1 fix)

**Analog:** same function, in-place hardening. Current implementation (verified, lines 335-430):

**Imports** (lines 1-20):
```go
package aggregate

import (
	"context"
	"crypto/ed25519"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/home-beekeeper/beekeeper/internal/corpus"
)
```

**Current auth + issuance pattern to extend** (lines 335-419, exact code):
```go
func (s *server) handleEnroll(w http.ResponseWriter, r *http.Request) {
	// Fail-closed if no enrollment token is configured (operator misconfiguration).
	if s.cfg.EnrollmentToken == "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = fmt.Fprint(w, `{"error":"enrollment not configured on this aggregator"}`)
		return
	}

	// Bearer-token authentication (constant-time compare to prevent timing side-channels).
	authHdr := r.Header.Get("Authorization")
	providedToken := ""
	if strings.HasPrefix(authHdr, "Bearer ") {
		providedToken = authHdr[len("Bearer "):]
	}
	if subtle.ConstantTimeCompare([]byte(providedToken), []byte(s.cfg.EnrollmentToken)) != 1 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprint(w, `{"error":"unauthorized"}`)
		return
	}
	// ... decode body, PEM-decode + parse CSR ...

	// Sign the CSR with the org CA (fail-closed on error).
	leafDER, err := SignCSR(block.Bytes, s.caCertDER, s.caPriv, machineValidityDays)
	// ...

	// Determine the machine ID: body field takes precedence; fall back to CSR CommonName.
	machineID := req.MachineID
	if machineID == "" {
		machineID = csr.Subject.CommonName
	}
	// ...

	// Record the enrollment in the store (fail-closed: error -> 500, no partial state).
	if err := s.store.Add(EnrolledMachine{
		MachineID:    machineID,
		PublicKeyHex: pubKeyHex,
		EnrolledAt:   time.Now().UTC(),
	}); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = fmt.Fprint(w, `{"error":"store write failed"}`)
		return
	}
	// ... respond 200 with cert_pem + ca_cert_pem
}
```

**S1 fix shape to insert** (per RESEARCH recommendation, Option B — CN allowlist as a SECOND independent gate, composed after the existing bearer-token check and before `SignCSR`):
- Add an allowlist check keyed on `csr.Subject.CommonName` (the cryptographically-bound identity — NOT the attacker-controlled `req.MachineID` body field; see RESEARCH Open Question 1), following the SAME inline-JSON-error-response idiom shown above (`w.Header().Set(...)`, `w.WriteHeader(status)`, `fmt.Fprint(w, ...)`).
- Persist the allowlist using the exact same pattern as `Store` (see below) — owner-only JSON file, `sync.RWMutex`-guarded in-memory map, atomic `Save`.
- Change the call from `s.store.Add(...)` to a new `s.store.AddIfAbsentOrRevoked(...)`-style method (see `store.go` pattern below) that rejects (409-style JSON error, same idiom) if an active (non-revoked) record already exists for that MachineID — this closes the identity-takeover half regardless of A vs B.

**Error-response idiom to copy exactly for every new rejection branch:**
```go
w.Header().Set("Content-Type", "application/json")
w.WriteHeader(http.StatusConflict) // or appropriate code
_, _ = fmt.Fprint(w, `{"error":"..."}`)
return
```

---

### `internal/aggregate/store.go` — `Store.Add` (S1 sub-fix: reject active-CN re-enroll)

**Analog:** same file — `Add`, `Get`, `Revoke`, `Save` (verified lines 95-150+):

```go
// Add inserts a machine into the registry and persists via Save. If a machine with
// the same MachineID already exists, it is overwritten.
func (s *Store) Add(m EnrolledMachine) error {
	s.mu.Lock()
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
```

**Fix shape:** add a new method (`AddIfAbsentOrRevoked` or similar) that takes the lock, checks `if existing, ok := s.machines[m.MachineID]; ok && existing.RevokedAt == nil { return errAlreadyActive }` before writing, and otherwise behaves like `Add`. Persistence pattern (owner-only JSON, atomic write) is already correct in `Save` (lines 96-118) — reuse unchanged:
```go
// Owner-only write, mirroring corpus.LoadOrCreateSigningKey (T-32-06).
f, err := os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
```

---

### `internal/aggregate/push_handler.go` — `handlePush` (S2 reorder)

**Analog:** same function, in-place reorder. Current full pipeline (verified lines 42-123):

**Imports** (lines 1-10):
```go
package aggregate

import (
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"time"

	"github.com/home-beekeeper/beekeeper/internal/corpus"
)
```

**Error-response helper to keep using** (lines 12-21):
```go
func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(struct {
		Error string `json:"error"`
	}{Error: msg})
}
```

**Current order (to be changed) — the CN establishment + rate-limit-last shape:**
```go
	// Machine identity is derived ONLY from the mTLS-verified client cert —
	// never from a client-supplied field in the request body.
	leaf := r.TLS.VerifiedChains[0][0]
	cn := leaf.Subject.CommonName

	if _, enrolled := s.store.Get(cn); !enrolled || s.store.IsRevoked(cn) {
		writeJSONError(w, http.StatusForbidden, "machine not enrolled or revoked")
		return
	}
	// ... signature verify (401), freshness (400), replay (409) ...

	// SC-5: per-machine token-bucket rate limit, isolated per CommonName.
	if !s.rateLimiter.Allow(cn) {
		writeJSONError(w, http.StatusTooManyRequests, "rate limit exceeded")
		return
	}
```

**S2 fix:** move the `s.rateLimiter.Allow(cn)` block to immediately after `cn := leaf.Subject.CommonName` is established — i.e. directly after line 85, before the enrolled/revoked check, VerifyEnvelopeSignature, envelopeFresh, and seenNonces checks. New comment to update: change `// SC-5: per-machine token-bucket rate limit...` docstring's position note at the top doc comment (lines 27-41) to reflect the new numbered order (rate-limit becomes step 2, right after CN derivation).

---

### `internal/aggregate/ratelimit.go` — de-flake seam (`AllowAt`)

**Analog:** same file, existing `Allow` method (verified full file, 66 lines):

```go
package aggregate

import (
	"sync"

	"golang.org/x/time/rate"
)

const (
	defaultPushRate  rate.Limit = 1
	defaultPushBurst int        = 5
)

type machineRateLimiter struct {
	mu       sync.Mutex
	limiters map[string]*rate.Limiter
	rps      rate.Limit
	burst    int
}

func newMachineRateLimiter(rps rate.Limit, burst int) *machineRateLimiter {
	return &machineRateLimiter{
		limiters: make(map[string]*rate.Limiter),
		rps:      rps,
		burst:    burst,
	}
}

func (m *machineRateLimiter) Allow(machineID string) bool {
	m.mu.Lock()
	l, ok := m.limiters[machineID]
	if !ok {
		l = rate.NewLimiter(m.rps, m.burst)
		m.limiters[machineID] = l
	}
	m.mu.Unlock()

	return l.Allow()
}
```

**New method to add** (per RESEARCH's confirmed `x/time/rate` API, no new dependency):
```go
// AllowAt is the test-only deterministic sibling of Allow, using an explicit
// time.Time instead of time.Now(). Production code (handlePush) must
// continue to call Allow unchanged.
func (m *machineRateLimiter) AllowAt(machineID string, now time.Time) bool {
	m.mu.Lock()
	l, ok := m.limiters[machineID]
	if !ok {
		l = rate.NewLimiter(m.rps, m.burst)
		m.limiters[machineID] = l
	}
	m.mu.Unlock()

	return l.AllowN(now, 1)
}
```
(Requires adding `"time"` to the import block.)

---

### `internal/config/layered.go` — `mergePushConfig` fix

**Analog:** same function, sibling field clauses immediately above the fix point (verified lines 1026-1056):

```go
// mergePushConfig merges src into dst for TRUSTED layers only.
// src wins per field where non-zero (src-wins-if-nonzero rule).
// Allocates dst pointer if nil and src is non-nil and non-empty.
// NEVER called from mergeUntrusted — Push is a trusted-only block (T-32-10).
func mergePushConfig(dst, src *PushConfig) *PushConfig {
	if src == nil {
		return dst
	}
	if dst == nil {
		dst = &PushConfig{}
	}
	if src.AggregatorURL != "" {
		dst.AggregatorURL = src.AggregatorURL
	}
	if src.EnrollmentKeyPath != "" {
		dst.EnrollmentKeyPath = src.EnrollmentKeyPath
	}
	if src.EnrollmentCertPath != "" {
		dst.EnrollmentCertPath = src.EnrollmentCertPath
	}
	if src.OrgCACertPath != "" {
		dst.OrgCACertPath = src.OrgCACertPath
	}
	if src.PushEnabled {
		dst.PushEnabled = true
	}
	if src.MaxEnvelopeAgeSec > 0 {
		dst.MaxEnvelopeAgeSec = src.MaxEnvelopeAgeSec
	}
	return dst
}
```

**Fix (exact insertion point, after the `OrgCACertPath` clause, following the identical if-nonzero idiom used by every other field):**
```go
	if src.OrgSigningPublicKeyPath != "" {
		dst.OrgSigningPublicKeyPath = src.OrgSigningPublicKeyPath
	}
```
This is the SAME bug class/fix shape as the v1.4.0 FRB-05 missing-merge — no structural deviation from the existing function, purely an omitted clause.

---

### `cmd/beekeeper/main.go` — `maybeStartSSESubscribe` (FetchAndPinOrgKey wiring)

**Analog:** same function — its doc comment already anticipates this exact wiring point (verified lines 103-162):

```go
// sseSubscribeFn is the seam maybeStartSSESubscribe calls to start the
// outbound long-lived SSE subscribe (PUSH-04). Mirrors runFirstResponderFn:
// production code always resolves to corpus.SSESubscribe; cmd tests replace
// it with a capturing stub to assert wiring without a live aggregator.
var sseSubscribeFn = corpus.SSESubscribe

// maybeStartSSESubscribe starts the outbound long-lived SSE subscribe
// goroutine ... The onEvent closure passed to sseSubscribeFn replaces the
// Phase 34 transport-only stub (T-34-16): it calls ReceiveAndActuate, the
// real fail-closed verify+actuate pipeline (Phase 35). The durable
// replay-defense nonce store (plan 35-01) is opened ONCE here ... If the
// nonce store cannot be opened, or the pinned org public key cannot be
// loaded, the failure is logged and the SSE stream still starts, but
// ReceiveAndActuate's own fail-closed guards ... make every received
// envelope reject rather than silently skip verification.
func maybeStartSSESubscribe(ctx context.Context, cfg config.Config) bool {
	if cfg.Push == nil || cfg.Push.AggregatorURL == "" {
		return false
	}

	stateDir, err := platform.StateDir()
	if err != nil {
		fmt.Fprintf(os.Stderr, "beekeeper: catalogs watch: sse subscribe: resolve state dir: %v\n", err)
		return false
	}

	corpusDir := filepath.Join(stateDir, "corpus")
	pushCfg := corpus.PushClientConfig{
		AggregatorURL:           cfg.Push.AggregatorURL,
		EnrollmentKeyPath:       filepath.Join(corpusDir, "corpus-push-enrollment.key"),
		EnrollmentCertPath:      filepath.Join(corpusDir, "corpus-push-enrollment.crt"),
		OrgCACertPath:           filepath.Join(corpusDir, "org-ca.crt"),
		OrgSigningPublicKeyPath: filepath.Join(corpusDir, "org-signing-public.key"),
	}
	if cfg.Push.EnrollmentKeyPath != "" {
		pushCfg.EnrollmentKeyPath = cfg.Push.EnrollmentKeyPath
	}
	// ... (more default-then-override overrides) ...
```

**Wiring point (fail-soft, matches the documented philosophy already in the comment):** insert a call to `corpus.FetchAndPinOrgKey(...)` after `pushCfg` (and thus `OrgCACertPath`/`OrgSigningPublicKeyPath`) is resolved but before/alongside the nonce-store open — log-and-continue on error (do not `return false`), exactly matching the existing `stateDir` error-handling idiom (`fmt.Fprintf(os.Stderr, "beekeeper: catalogs watch: sse subscribe: ...: %v\n", err)` then proceed) rather than aborting the whole daemon.

---

### `cmd/beekeeper/fleet_two_machine_e2e_test.go` (new)

**Analog:** `cmd/beekeeper/corpus_moat_e2e_test.go` (build pattern) + `internal/aggregate/server_test.go` (`newTestCerts`/`startAggServer` harness).

**Build invocation to copy exactly** (verified, corpus_moat_e2e_test.go:69-82):
```go
buildOut, buildErr := exec.CommandContext(buildCtx,
	"go", "build",
	// Honor BEEKEEPER_HOME in the built binary for hermetic E2E isolation;
	// production builds omit this tag (remediation 260615, finding #1).
	"-tags", "beekeeperhomeoverride",
	"-o", binPath,
	"github.com/home-beekeeper/beekeeper/cmd/beekeeper",
).CombinedOutput()
```

**Build tag header for the new file:** `//go:build e2e` (mirrors both `corpus_moat_e2e_test.go` and `internal/check/e2e_test.go`).

**Harness reuse:** call `internal/aggregate`'s exported `Start`/CA-generation helpers indirectly via the real `beekeeper aggregate init` / `beekeeper aggregate serve` CLI subcommands (subprocess hosting recommended per RESEARCH) rather than importing `internal/aggregate` directly from `cmd/beekeeper` test code — mirrors the existing E2E tests' "drive the real binary, assert on-disk artifacts" style (no stdout parsing).

**Assertion style:** poll with a bounded total timeout (`context.WithTimeout` + retry loop) rather than a fixed `time.Sleep`, matching the existing async-assertion style in the `//go:build e2e` suite (see RESEARCH Pitfall 2).

---

### Grep-gate / source-scan tests (SDEF-03, SDEF-06)

**Analog (exact model to copy structurally):** `cmd/beekeeper/fleet_actuate_test.go:396-408`:

```go
// TestFleetActuateSourceHasNoPurgeReference is a static grep-style gate: the
// fleet-push actuator must NEVER reference the quarantine purge API on any
// code path (T-35-75) — purge stays human/org-policy gated and is never
// fleet-pushable.
func TestFleetActuateSourceHasNoPurgeReference(t *testing.T) {
	data, err := os.ReadFile("fleet_actuate.go")
	if err != nil {
		t.Fatalf("read fleet_actuate.go: %v", err)
	}
	if strings.Contains(string(data), "quarantine.Purge") {
		t.Error("fleet_actuate.go must never reference quarantine.Purge — the fleet-push path must never be able to trigger purge")
	}
}
```

**New tests to model on this exact shape (same package, same `os.ReadFile` + `strings.Contains` + `t.Error` idiom, no build tag needed — runs in default `go test ./...`):**
1. `internal/aggregate/*_test.go`: `os.ReadFile("server.go")`, assert no case-insensitive `"purge"`/`"auto_purge"` substring outside comments — the no-endpoint-in-mux gate (SDEF-06 SC-4 check 1).
2. `internal/aggregate/*_test.go` or `cmd/beekeeper/*_test.go`: explicit `auto_purge`-literal adversarial unit tests at aggregator ingest (`handlePush`) and receiver (`ReceiveAndActuate`) — extend the existing SDEF-02/SDEF-01 general "not watch_and_block" test coverage with a specifically-shaped `auto_purge` payload (check whether `TestHandlePushRejectsNonWatchAndBlockActionHint`-style tests already exist and add a sibling case rather than duplicate).
3. Already-existing, cite-not-duplicate: `TestEnrollmentKeyPathDistinct` (enrollment_test.go:41) and `TestPushUsesEnrollmentKeyNotCorpusSigningKey` (push_client_test.go:222) — cover SDEF-06 SC-4 check 2 (`corpus-signing.key` not used as enrollment key).

---

### S1 adversarial tests (`internal/aggregate/server_test.go` or new `enroll_security_test.go`)

**Analog:** existing enroll test harness in `server_test.go` (`newTestCerts`/`startAggServer`, real CA + serving cert + mTLS client on `127.0.0.1:0`).

**New test cases needed (per RESEARCH Wave 0 gaps):**
- Re-enroll of an already-active (non-revoked) CN is rejected (409-style), regardless of A/B fix choice.
- Depending on chosen fix mechanism: unauthorized-CN-under-allowlist rejected, OR secret-reuse-under-per-machine-secret rejected.
- Use the SAME real-CSR-generation + real-HTTP-POST-to-`handleEnroll` style already used by any existing enroll test in this file (verify exact existing test name during planning; do not duplicate the harness).

---

## Shared Patterns

### JSON error-response idiom (aggregator HTTP handlers)
**Source:** `internal/aggregate/server.go` (`handleEnroll`, inline) and `internal/aggregate/push_handler.go` (`writeJSONError` helper)
**Apply to:** every new rejection branch added to `handleEnroll` (S1) and any new aggregator handler code
```go
w.Header().Set("Content-Type", "application/json")
w.WriteHeader(status)
_, _ = fmt.Fprint(w, `{"error":"..."}`)
// OR, in push_handler.go, use the shared helper:
writeJSONError(w, http.StatusConflict, "...")
```

### Fail-closed, zero-state-mutation-on-rejection
**Source:** `internal/aggregate/push_handler.go` doc comment (lines 27-41) and `cmd/beekeeper/fleet_actuate.go`'s 9-step pipeline (per RESEARCH, lines 151-303)
**Apply to:** every new S1/S2/SDEF-03 adversarial test — assert the REJECT direction with zero side effects (no store write, no overlay/quarantine/IPC call), matching the existing `ActuatorDeps` call-counting stub pattern already used in `fleet_actuate_test.go`.

### mTLS identity derivation — NEVER trust client-supplied fields
**Source:** `internal/aggregate/push_handler.go` lines 82-85
```go
// Machine identity is derived ONLY from the mTLS-verified client cert —
// never from a client-supplied field in the request body.
leaf := r.TLS.VerifiedChains[0][0]
cn := leaf.Subject.CommonName
```
**Apply to:** the S1 allowlist check — gate on `csr.Subject.CommonName` (cert-bound), not `req.MachineID` (client-controlled body field); see RESEARCH Open Question 1.

### Owner-only persisted store (atomic write pattern)
**Source:** `internal/aggregate/store.go` `Save` (lines 96-118)
```go
if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil { ... }
f, err := os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
// write, close
return platform.SetOwnerOnly(s.path)
```
**Apply to:** any new S1 allowlist/secret persistence file (Option A or B), mirrors the existing `Store` exactly.

### Grep-gate CI tests (no build tag, runs in default suite)
**Source:** `cmd/beekeeper/fleet_actuate_test.go:396-408`
**Apply to:** all new SDEF-03/SDEF-06 static source-scan tests — `os.ReadFile` + `strings.Contains` + `t.Error`, colocated with the code being scanned.

### `//go:build e2e` real-binary harness
**Source:** `cmd/beekeeper/corpus_moat_e2e_test.go`, `internal/check/e2e_test.go`
**Apply to:** the new two-machine E2E test — always build with `-tags beekeeperhomeoverride`, use `t.TempDir()` per machine root, drive via `exec.Command`, assert on-disk artifacts (never parse stdout), poll with bounded timeout (never fixed sleep).

## No Analog Found

None. RESEARCH.md's exhaustive direct-source-read (verified this session) provided an exact file:line analog for every file in scope; no file requires falling back to external/library patterns.

## Metadata

**Analog search scope:** `internal/aggregate/`, `internal/config/`, `internal/corpus/`, `cmd/beekeeper/`, `docs/THREAT-MODEL.md`
**Files scanned (this session, direct read):** `internal/aggregate/server.go`, `store.go`, `ca.go`, `push_handler.go`, `ratelimit.go`; `internal/config/layered.go`; `cmd/beekeeper/main.go`, `fleet_actuate_test.go`
**Files scanned (via RESEARCH.md's prior verified reads, cited not re-read):** `internal/corpus/sse_client.go`, `enroll_flow.go`, `enrollment.go`/`enrollment_test.go`, `fleet_actuate.go`, `aggregate.go`, `corpus_moat_e2e_test.go`, `internal/aggregate/server_test.go`, `push_handler_test.go`, `config.go`/`config_test.go`, `docs/THREAT-MODEL.md` (full), `.github/workflows/ci.yml`
**Pattern extraction date:** 2026-07-08
