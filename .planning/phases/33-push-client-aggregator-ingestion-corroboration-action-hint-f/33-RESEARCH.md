# Phase 33: Push Client + Aggregator Ingestion + Corroboration + action_hint Fuzz Gate - Research

**Researched:** 2026-07-06
**Domain:** Go HTTP/mTLS ingestion service, Ed25519 envelope signing/verification, in-memory fleet corroboration, per-identity rate limiting, fuzz-gated parsers
**Confidence:** HIGH (grounded directly in the real Phase 32 code, not summaries) with several explicitly-flagged LOW-confidence/open items that need a maintainer decision before planning

## Phase Requirements

| ID | Description | Research Support |
|----|-------------|-------------------|
| PUSH-02 | `PushNewlyConfirmed` no-op when `AggregatorURL` empty; push failures never affect `beekeeper check` exit codes | Pattern 1 (hook site + fail-open contract); Pitfall 1, 2 |
| PUSH-03 | Push envelope carries a fully-populated `signing` block (issuer, signature, issued_at, nonce) | Pattern 3 (envelope signing with the enrollment key, not corpus-signing key); Pitfall 3 |
| AGG-03 | Aggregator authenticates the pushing machine, validates the full signing block, verifies the Ed25519 signature, and rejects with zero state change on any failure | Pattern 4 (ingestion handler); Pitfall 4 (partial-signing-block gap) |
| AGG-04 | Aggregator accumulates fleet `source_count` via the pure `policy.CorroborateOutcome`, and rate-limits per machine | Pattern 5 (fleet corroboration store), Pattern 6 (per-machine token bucket) |
| AGG-07 | Aggregator enforces `action_hint == "watch_and_block"` exactly, mutating zero state on mismatch | Pattern 4, Pitfall 5 |
| SDEF-02 | A fuzz target on the inbound push parser is green and wired as a CI release gate | Pattern 7 (fuzz-gate wiring); Code Examples |

## Summary

Phase 32 shipped the org PKI, the mTLS enrollment flow, the nonce+issued_at signing-input fix, and an aggregator HTTP server with exactly three routes (`GET /api/v1/ca.crt`, `POST /api/v1/enroll`, `GET /api/v1/whoami`). Phase 33 adds the fourth route — `POST /api/v1/push` — plus the machine-side function that calls it. Nothing about the transport, PKI, or signing primitives needs to be invented: Ed25519 signing (`corpus.SignEnvelope`/`VerifyEnvelopeSignature`), CSR/cert issuance (`aggregate.SignCSR`), and the mTLS server scaffold (`aggregate.server`) already exist and should be extended, not replaced.

The single most important design fact this research surfaced, verified directly against the code (not assumed): **the three-key model locks the corpus-signing key out of the push path.** Phase 32's `32-CONTEXT.md` states explicitly that `corpus-signing.key` is "integrity only... NEVER used for push." The key that must sign the envelope for transport is the **per-machine enrollment key** (`EnrollmentKeyPath`) — the same Ed25519 keypair already bound to the machine's mTLS client certificate. This makes the aggregator's verification trivial and elegant: the leaf client certificate the TLS layer already verified during the mTLS handshake carries the exact Ed25519 public key (`x509.CreateCertificate` was called with `pub=csr.PublicKey`, verified by reading `aggregate/ca.go:243`), so `r.TLS.VerifiedChains[0][0].PublicKey.(ed25519.PublicKey)` is the trust anchor for `VerifyEnvelopeSignature` — no separate key-store lookup or PKIX re-parsing needed for the crypto check itself.

The second load-bearing fact: `SigningBlock.Issuer` is **not** part of `canonicalSigningInput`'s signed bytes (verified by reading `signer.go`'s struct literal — it lists `Signature, TrueLabel, ConfidenceTier, SourceCount, Scope, ActionHint, Nonce, IssuedAt`, never `Issuer`). This means SC-1's "empty/partial signing block is rejected" requirement is **not** fully covered by `VerifyEnvelopeSignature` — a crafted envelope with `Issuer: ""` but valid `signature/issued_at/nonce` would pass the crypto check. The aggregator handler must add an explicit all-four-fields-non-empty completeness check before calling `VerifyEnvelopeSignature`. This is a genuine gap Phase 32 left open (by design — it only froze the wire format) and Phase 33 must close it.

Third: neither `PushNewlyConfirmed` nor any push-triggering caller exists yet anywhere in the codebase (confirmed via grep — zero production call sites for `SignEnvelope`, `OperatorAdjudication`, or any "PushNewlyConfirmed" string). The natural, already-documented hook site is `cmd/beekeeper/catalogs_daemon.go`'s `runCatalogsSync`, immediately after `corpus.RunAdjudicationBatch` writes a superseding record (line ~158) and before the existing `firstResponderFn` corpus pass (line ~172) — this is the exact off-hot-path location the codebase already uses for "act on newly-confirmed-malicious corpus records" (mirrored by `watch.RunFirstResponder`'s `CorpusPath`/`ReadMaliciousRecords` pattern). `internal/check/handler.go` (the hot path) already imports `internal/corpus` but only for `MapToCorpusRecord`/`StoreSink` (write-unresolved-placeholder); it must never import or call anything push-related, mirroring the existing `RunAdjudicationBatch`/`ReadMaliciousRecords` CALLER CONSTRAINT comments already in the code.

Fourth: **the fleet corroboration store is explicitly in-memory-only for this phase.** The Roadmap assigns "State Snapshot" to Phase 34 and a "durable bbolt nonce store" to Phase 35 — no persistence dependency (`go.etcd.io/bbolt`) exists in `go.mod` yet and must not be added here. `golang.org/x/time/rate` is the one new dependency this phase needs (confirmed not yet in `go.mod`; confirmed live on the module proxy at v0.15.0).

**Primary recommendation:** Reuse every Phase 32 primitive as-is (do not touch `signer.go`'s function signatures — `SignEnvelope`/`VerifyEnvelopeSignature` already support everything Phase 33 needs); add one new HTTP route, one new pure→impure corroboration bridge in `internal/aggregate` that calls `policy.CorroborateOutcome` unmodified, one new in-memory per-machine rate limiter using `golang.org/x/time/rate`, and one new machine-side function `corpus.PushNewlyConfirmed` invoked from the existing `runCatalogsSync` off-hot-path pass.

## Architectural Responsibility Map

| Capability | Primary Tier | Secondary Tier | Rationale |
|------------|-------------|----------------|-----------|
| Push envelope construction + signing (machine side) | Backend (CLI daemon, `internal/corpus`) | — | Runs inside the existing `runCatalogsSync` background pass; never the hot-path CLI (`beekeeper check`) |
| mTLS push transport (machine → aggregator) | Backend (CLI daemon, `internal/corpus`) | — | Reuses the enrollment cert/key already resolved by the CLI in Phase 32 |
| Push ingestion HTTP route (`POST /api/v1/push`) | Backend (`internal/aggregate` HTTP server) | — | Same `server` struct and `http.ServeMux` as `/api/v1/enroll`/`/api/v1/whoami` |
| Signature + signing-block-completeness verification | Backend (`internal/aggregate`, calling `internal/corpus.VerifyEnvelopeSignature`) | — | Aggregator holds the verified TLS client cert (trust anchor); corpus package holds the pure verify function |
| `action_hint` string-equality gate | Backend (`internal/aggregate`) | Database/Storage (fuzz corpus asserts no state mutation) | Must run before ANY store mutation (AGG-07) |
| Fleet corroboration (`source_count` accumulation) | Backend (`internal/aggregate`, calling pure `internal/policy.CorroborateOutcome`) | — | `internal/policy` stays pure; `internal/aggregate` is the impure caller, mirroring how `internal/corpus`/`internal/watch` already call it |
| Per-machine rate limiting | Backend (`internal/aggregate`) | — | Keyed by the mTLS-verified machine identity (`CommonName`), not by IP (an operator behind NAT/VPN should not share one bucket) |
| CI fuzz gate | Build/CI (`.github/workflows/ci.yml`) | Backend (`internal/aggregate` parser file) | Mirrors `fuzz`, `fuzz-ipc`, `fuzz-sentry` jobs already in `ci.yml` |

## Standard Stack

### Core (one new dependency)

| Library | Version | Purpose | Why Standard |
|---------|---------|---------|---------------|
| `golang.org/x/time/rate` | v0.15.0 (latest on proxy; project pins minor patch as needed) | Per-machine token-bucket rate limiter | Explicitly sanctioned in `CLAUDE.md`/`32-CONTEXT.md` as "the ONLY sanctioned new dep this milestone beyond stdlib" for Phase 33 (bbolt is Phase 35). Go team's own extended-stdlib rate limiter — zero transitive deps, `golang.org/x` trust tier identical to `golang.org/x/sys`/`golang.org/x/term` already vendored. |

### Existing (reused, zero new imports)

| Library | Version | Purpose | Why Standard |
|---------|---------|---------|---------------|
| `crypto/ed25519` (stdlib) | go1.25 | Envelope signature + client-cert key | Already used throughout `internal/corpus` and `internal/aggregate` |
| `crypto/x509`, `crypto/tls` (stdlib) | go1.25 | mTLS client construction, cert parsing | Already used in `enroll_flow.go`/`server.go` |
| `encoding/json` (stdlib) | go1.25 | Push envelope wire format | Already the wire format for `/api/v1/enroll` |

### Alternatives Considered

| Instead of | Could Use | Tradeoff |
|------------|-----------|----------|
| `golang.org/x/time/rate` (token bucket) | Hand-rolled counter+ticker per machine | Explicitly rejected — CLAUDE.md sanctions the stdlib-adjacent `x/time/rate`; a hand-rolled limiter would need its own tests for burst/refill correctness that `rate.Limiter` already has |
| In-memory `sync.Map`/mutex-guarded map for fleet corroboration | Any persistence layer (`bbolt`, `sqlite`) | Persistence is explicitly Phase 34 (state snapshot) — pulling it into Phase 33 would violate the phase boundary the maintainer already drew in the Roadmap |
| Cert-derived Ed25519 public key for signature verification | Hex-decoded `EnrolledMachine.PublicKeyHex` from the store | Both are cryptographically equivalent (same key, same CSR). Cert-derived avoids a PKIX parse round-trip and ties verification to the exact identity the TLS layer already authenticated this request; store-based key requires trusting a JSON file update-path. See Open Decision O-3. |

**Installation:**
```bash
go get golang.org/x/time@latest   # pulls in rate as part of the x/time module
go mod tidy
```

**Version verification:** `go list -m -versions golang.org/x/time` was run live against the module proxy during this research session and returned versions up to `v0.15.0` — this is a real registry check, not training-data recall. `[VERIFIED: Go module proxy]`

## Package Legitimacy Audit

| Package | Registry | Age | Downloads | Source Repo | Verdict | Disposition |
|---------|----------|-----|-----------|-------------|---------|-------------|
| `golang.org/x/time` | Go module proxy (proxy.golang.org) | Go team's extended-stdlib module, created ~2016, actively maintained through 2026 | N/A (Go modules don't report download counts the way npm does) | `go.googlesource.com/time` (golang.org/x/time mirrors to `github.com/golang/time`) | OK | Approved |

**Packages removed due to [SLOP] verdict:** none.
**Packages flagged as suspicious [SUS]:** none.

`golang.org/x/time` is a first-party Go team module under the same `golang.org/x/*` umbrella as `golang.org/x/sys` and `golang.org/x/term`, which are already direct dependencies in this project's `go.mod`. This is the highest-trust tier available in the Go ecosystem (no npm-style registry-legitimacy check applies; the ecosystem-appropriate verification is the live `go list -m -versions` proxy query performed above). `[VERIFIED: Go module proxy]`

## Architecture Patterns

### System Architecture Diagram

```
 Machine A (confirmed-malicious corpus record)
 ┌──────────────────────────────────────────────────────────────────┐
 │ runCatalogsSync (background daemon, hourly heartbeat)            │
 │  1. corpus.RunAdjudicationBatch(...)                              │
 │       -> writes superseding CorpusRecord, TrueLabel="malicious"   │
 │  2. [NEW] for each newly-malicious record not yet pushed:         │
 │       corpus.PushNewlyConfirmed(ctx, pushClientCfg, rec)          │
 │         a. AggregatorURL == "" ?  -> return nil immediately       │
 │         b. build PushEnvelope from rec.PushEnvelope                │
 │         c. sign with EnrollmentKeyPath (NOT corpus-signing.key)   │
 │            -> SigningBlock{Issuer: cert CommonName, ...}           │
 │         d. mTLS POST /api/v1/push (cert=EnrollmentCertPath,        │
 │            key=EnrollmentKeyPath, RootCAs=OrgCACertPath)           │
 │         e. ANY error (network/HTTP/marshal) -> log + return nil    │
 │            (fail-OPEN: never bubbles into runCatalogsSync's        │
 │             error path, never affects `beekeeper check` exit code) │
 │  3. firstResponderFn(...)   [existing FRB-01/04 pass, unchanged]  │
 └──────────────────────────────────────────────────────────────────┘
                              │  mTLS (client cert = enrollment cert)
                              ▼
 ┌──────────────────────────────────────────────────────────────────┐
 │ Aggregator: POST /api/v1/push  [NEW route]                        │
 │  requireClientCert (existing middleware, 401 if no verified chain)│
 │  1. decode JSON body (http.MaxBytesReader, 1MB cap)               │
 │  2. action_hint == "watch_and_block" ?  else 400, zero mutation   │
 │  3. signing block: all 4 fields non-empty? else 400, zero mutation│
 │  4. cn := VerifiedChains[0][0].Subject.CommonName                 │
 │     store.Get(cn) exists && !store.IsRevoked(cn)? else 403        │
 │  5. pubKey := VerifiedChains[0][0].PublicKey.(ed25519.PublicKey)  │
 │     corpus.VerifyEnvelopeSignature(env, pubKey)? else 401         │
 │  6. rate limiter for cn: Allow()? else 429, zero mutation         │
 │  7. fleet store: upsert CatalogMatch{CatalogSource: cn, Signed:   │
 │     true} into indicator bucket; policy.CorroborateOutcome(...)   │
 │     -> updated source_count                                       │
 │  8. 200 OK {source_count, confidence_tier}                        │
 └──────────────────────────────────────────────────────────────────┘
                    (Phase 34: fan-out to subscribed machines — OUT OF SCOPE here)
```

### Recommended Project Structure

```
internal/corpus/
├── push_client.go        # NEW: PushNewlyConfirmed, PushClientConfig, mTLS client build
├── push_client_test.go    # NEW: no-op-when-empty-URL, fail-open-on-error tests
internal/aggregate/
├── server.go              # MODIFIED: add POST /api/v1/push route registration
├── push_handler.go        # NEW: handlePush — decode, validate, verify, rate-limit, corroborate
├── push_parser.go         # NEW: parsePushEnvelope (bounded decode) — FUZZ TARGET LIVES HERE
├── push_parser_fuzz_test.go # NEW: //go:build fuzz — FuzzParsePushEnvelope
├── fleet.go                # NEW: FleetStore (in-memory, mutex-guarded, keyed by indicator)
├── ratelimit.go            # NEW: per-machine golang.org/x/time/rate limiter map
internal/config/
├── config.go               # MODIFIED: AggregateConfig gains rate-limit + push-freshness fields
.github/workflows/
├── ci.yml                  # MODIFIED: new fuzz-push job + release-gate.needs entry
```

### Pattern 1: `PushNewlyConfirmed` hook site + fail-open contract (PUSH-02)

**What:** A single-record push function called from the existing off-hot-path adjudication pass, never from `beekeeper check`.

**When to use:** Exactly once per corpus record that transitions to `TrueLabel: "malicious"` in a given `RunAdjudicationBatch` pass.

**Why this hook site (verified, not assumed):** `cmd/beekeeper/catalogs_daemon.go` already has the exact comment discipline this needs — `RunAdjudicationBatch` runs at line ~158, and the code comment at line ~163 says "Runs AFTER the adjudication batch so confirmed-malicious records are already written before the first-responder reads them." The push call belongs in the same slot, before or alongside `firstResponderFn`. Every existing corpus-adjudication caller-constraint comment (`ReadMaliciousRecords`, `RunAdjudicationBatch`) explicitly forbids being called from `internal/check/handler.go` — the same constraint applies to `PushNewlyConfirmed`.

```go
// Source: internal/corpus/push_client.go (NEW — pattern derived from enroll_flow.go's
// EnrollConfig shape and CLAUDE.md's fail-open push mandate)

// PushClientConfig holds resolved (absolute) paths for the push client. Mirrors
// EnrollConfig: the CLI resolves StateDir-relative paths; corpus does not call
// platform.StateDir directly.
type PushClientConfig struct {
	AggregatorURL      string // empty = push disabled (PUSH-02 no-op gate)
	EnrollmentKeyPath  string // the machine's push identity key — SAME key as mTLS client cert
	EnrollmentCertPath string
	OrgCACertPath      string
}

// PushNewlyConfirmed pushes a single confirmed-malicious CorpusRecord's PushEnvelope
// to the org aggregator. It is a NO-OP (zero HTTP calls, zero errors) when
// cfg.AggregatorURL == "" (PUSH-02).
//
// FAIL-OPEN CONTRACT (the opposite of beekeeper check's fail-closed default):
// any error — marshal, network, TLS, non-200 HTTP status — is logged and
// swallowed. The return value is ALWAYS nil in production use; this signature
// keeps `error` only so tests can assert on the swallowed error via a logger seam.
func PushNewlyConfirmed(ctx context.Context, cfg PushClientConfig, rec CorpusRecord) error {
	if cfg.AggregatorURL == "" {
		return nil // PUSH-02: push disabled, exactly zero HTTP calls
	}
	if rec.PushEnvelope == nil || rec.TrueLabel != "malicious" {
		return nil // defensive: only push confirmed-malicious envelopes
	}

	env := *rec.PushEnvelope // copy — never mutate the caller's record

	// Sign with the ENROLLMENT key (never corpus-signing.key — T-32 three-key model).
	block, err := SignEnvelope(env, cfg.EnrollmentKeyPath)
	if err != nil {
		logPushFailure("sign", err) // best-effort log; never propagate
		return nil
	}
	// Issuer is NOT part of the signed bytes (see canonicalSigningInput) — safe to
	// set AFTER signing. Derive it from the issued cert's CommonName, NOT a fresh
	// hostname/HMAC recomputation (Pitfall 2).
	block.Issuer = mustReadCertCommonName(cfg.EnrollmentCertPath)
	env.Signing = &block

	if err := postPushEnvelope(ctx, cfg, env); err != nil {
		logPushFailure("transport", err)
		return nil // FAIL-OPEN: swallow, never bubble to runCatalogsSync's error path
	}
	return nil
}
```

### Pattern 2: mTLS push client reusing the enrollment cert (PUSH-03)

**What:** A `*tls.Config` distinct from the fingerprint-pinned enrollment-time config (Phase 32 Pitfall 1), using the now-issued cert as the client certificate and the pinned org CA as `RootCAs`.

**When to use:** Every `POST /api/v1/push` call after enrollment has completed.

```go
// Source: internal/corpus/push_client.go — mirrors 32-RESEARCH.md Pitfall 1's
// prescribed "mtlsTLSConfig" (InsecureSkipVerify: false + RootCAs + Certificates),
// distinct from buildEnrollmentTLSConfig's fingerprint-pinned InsecureSkipVerify:true.
func buildPushTLSConfig(certPath, keyPath, caCertPath string) (*tls.Config, error) {
	certPEM, err := os.ReadFile(certPath)
	// ... error handling ...
	rawKey, err := os.ReadFile(keyPath) // raw 64-byte Ed25519, same format as server.go
	// ... convert rawKey to PKCS#8 PEM via x509.MarshalPKCS8PrivateKey (mirrors
	//     server.go's loadTLSConfig conversion — same pattern, reused verbatim) ...
	cert, err := tls.X509KeyPair(certPEM, keyPEM)

	caCertPEM, err := os.ReadFile(caCertPath)
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(caCertPEM)

	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		RootCAs:      pool,
		MinVersion:   tls.VersionTLS13,
		// InsecureSkipVerify is FALSE here — standard chain verification against
		// the pinned org CA pool. This is the ONLY correct config for push;
		// reusing buildEnrollmentTLSConfig here would silently disable verification.
	}, nil
}
```

### Pattern 3: Envelope signing scope — enrollment key, never corpus-signing key (PUSH-03)

**What:** `SignEnvelope(env, keyPath)` is key-path-agnostic — it will happily sign with whatever path it's given. Phase 33's job is to pass the RIGHT path.

**Why this matters (locked decision, verified against `32-CONTEXT.md`):** "local corpus-signing key... integrity only, Issuer 'local', NEVER used for push." The enrollment key is described as "the machine's identity to the aggregator, bound to its enrollment cert" — that binding is exactly what makes cert-derived-key verification (Pattern 4) work. Signing with `corpus-signing.key` instead would break that binding: the aggregator's TLS layer verifies a cert bound to the enrollment key, but the envelope signature would need a DIFFERENT public key that the aggregator has no verified channel to obtain.

**Anti-pattern to avoid:** passing `stateDir/corpus/corpus-signing.key` to `SignEnvelope` in the push path. There is no compiler enforcement of this — it's a runtime discipline that should be covered by a test asserting the push client's `SignEnvelope` call site uses `cfg.EnrollmentKeyPath`, never a corpus-signing key constant (mirrors the existing `TestMTLSConfigNeverSkipsVerify`-style static-assertion tests already in this codebase's culture).

### Pattern 4: Aggregator ingestion handler (AGG-03, AGG-07)

**What:** A new `handlePush` following the exact validation order the phase's success criteria require: authenticate → validate action_hint → validate signing-block completeness → verify signature → check revocation → rate-limit → mutate state.

```go
// Source: internal/aggregate/push_handler.go (NEW)
// Route registration in server.go's Start(): mirrors the existing pattern —
// mux.HandleFunc("POST /api/v1/push", requireClientCert(s.handlePush))
func (s *server) handlePush(w http.ResponseWriter, r *http.Request) {
	// AGG-03: 1MB body cap, same convention as gateway.maxRequestBody.
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)

	env, err := parsePushEnvelope(r.Body) // isolated for the fuzz target (Pattern 7)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid push envelope")
		return // zero state mutation
	}

	// AGG-07: exact string equality. env.ActionHint is typed corpus.ActionHint;
	// comparing against the typed constant (not a raw string literal) means a
	// future accidental second ActionHint constant is still caught by equality,
	// not just by "is this the only const" — defense in depth over SCHEMA-04.
	if env.ActionHint != corpus.ActionHintWatchAndBlock {
		writeJSONError(w, http.StatusBadRequest, "action_hint must be watch_and_block")
		return // zero state mutation
	}

	// AGG-03 gap Phase 32 left open: VerifyEnvelopeSignature does NOT check that
	// Issuer is non-empty (Issuer is not part of the signed bytes). Check
	// completeness explicitly BEFORE the crypto check.
	if !signingBlockComplete(env.Signing) {
		writeJSONError(w, http.StatusBadRequest, "incomplete signing block")
		return // zero state mutation
	}

	cn := r.TLS.VerifiedChains[0][0].Subject.CommonName
	machine, ok := s.store.Get(cn)
	if !ok || s.store.IsRevoked(cn) {
		writeJSONError(w, http.StatusForbidden, "machine not enrolled or revoked")
		return // zero state mutation
	}

	pubKey, ok := r.TLS.VerifiedChains[0][0].PublicKey.(ed25519.PublicKey)
	if !ok || !corpus.VerifyEnvelopeSignature(env, pubKey) {
		writeJSONError(w, http.StatusUnauthorized, "signature verification failed")
		return // zero state mutation
	}

	if !s.rateLimiter.Allow(cn) {
		writeJSONError(w, http.StatusTooManyRequests, "rate limit exceeded")
		return // zero state mutation — other machines' buckets untouched
	}

	outcome := s.fleet.Record(env.Signature.PackageOrExtensionID, env.Signature.Version, cn)
	writeJSON(w, http.StatusOK, pushAck{SourceCount: outcome.SourceCount, ConfidenceTier: outcome.ConfidenceTier})
}

func signingBlockComplete(sb *corpus.SigningBlock) bool {
	return sb != nil && sb.Issuer != "" && sb.Signature != "" && sb.IssuedAt != "" && sb.Nonce != ""
}
```

### Pattern 5: Fleet corroboration via the pure `policy.CorroborateOutcome` (AGG-04)

**What:** An in-memory, mutex-guarded map from indicator key to a slice/map of `policy.CatalogMatch` values, one per distinct pushing machine, fed into the UNMODIFIED `policy.CorroborateOutcome`.

**Why this reuse is clean (verified against `internal/policy/corroboration.go`):** `corroborate()` counts *distinct* `CatalogSource` values among `Signed: true` matches. Using the machine's `CommonName` as `CatalogSource` is a direct, unmodified reuse of a field whose doc comment already says "e.g. bumblebee, osv, socket" — the field is just a distinct-source identifier, and a machine ID satisfies that contract exactly. This means `internal/policy` needs **zero code changes** — the purity constraint is respected by construction.

```go
// Source: internal/aggregate/fleet.go (NEW)
type FleetStore struct {
	mu      sync.Mutex
	byKey   map[string]map[string]policy.CatalogMatch // indicator key -> machineID -> match
	thresholds policy.CorroborationThresholds
}

// indicatorKey — package_or_extension_id + "@" + version. See Open Decision O-1
// for whether BehaviorSignatureHash should also be part of the key.
func indicatorKey(pkgOrExtID, version string) string {
	return pkgOrExtID + "@" + version
}

func (f *FleetStore) Record(pkgOrExtID, version, machineID string) policy.CorroborationOutcome {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := indicatorKey(pkgOrExtID, version)
	if f.byKey[key] == nil {
		f.byKey[key] = make(map[string]policy.CatalogMatch)
	}
	// Same-machine re-push OVERWRITES its own entry (map keyed by machineID) —
	// this is the dedup mechanism: a machine push does not inflate its own count,
	// but a genuinely NEW machine pushing the same indicator adds a new distinct key.
	f.byKey[key][machineID] = policy.CatalogMatch{
		CatalogSource: machineID,
		Package:       pkgOrExtID,
		Version:       version,
		Signed:        true, // only verified pushes reach this point
	}
	matches := make([]policy.CatalogMatch, 0, len(f.byKey[key]))
	for _, m := range f.byKey[key] {
		matches = append(matches, m)
	}
	return policy.CorroborateOutcome(matches, f.thresholds)
}
```

### Pattern 6: Per-machine rate limiting (AGG-04)

**What:** A `map[string]*rate.Limiter` keyed by machine `CommonName`, created lazily.

```go
// Source: internal/aggregate/ratelimit.go (NEW)
type machineRateLimiter struct {
	mu       sync.Mutex
	limiters map[string]*rate.Limiter
	rps      rate.Limit
	burst    int
}

func (m *machineRateLimiter) Allow(machineID string) bool {
	m.mu.Lock()
	l, ok := m.limiters[machineID]
	if !ok {
		l = rate.NewLimiter(m.rps, m.burst)
		m.limiters[machineID] = l
	}
	m.mu.Unlock()
	return l.Allow() // Allow() is safe for concurrent use without the outer lock
}
```

**Bounding the map:** the map's key space is bounded by the enrolled-machine count (already tracked in `enrolled-machines.json`), not by attacker-controlled input — an unauthenticated request never reaches this code (mTLS + `requireClientCert` gate first), so there is no unbounded-memory DoS vector here worth adding eviction for in Phase 33. Document this reasoning inline so a future reviewer doesn't add unnecessary complexity.

### Pattern 7: Fuzz target on the inbound push parser, wired as a CI release gate (SDEF-02)

**What:** Isolate JSON decoding + bounds-checking of the push envelope into its own function (mirroring `gateway.ParseMessage`/`parser_fuzz_test.go` exactly), so the fuzz target exercises only the parser, not the network/TLS/store machinery.

```go
// Source: internal/aggregate/push_parser.go (NEW)
const (
	maxPushBody       = 1 << 20 // 1MB, matches gateway.maxRequestBody convention
	maxIOCDomains     = 50      // bound the IOCBlock.Domains slice against a memory-bomb payload
	maxPushStringLen  = 4096    // bound any single string field (package id, version, hashes)
)

// parsePushEnvelope decodes and bounds-checks an inbound push envelope. It never
// panics: every return path is either (env, nil) or (corpus.PushEnvelope{}, error).
func parsePushEnvelope(r io.Reader) (corpus.PushEnvelope, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxPushBody+1))
	if err != nil {
		return corpus.PushEnvelope{}, fmt.Errorf("read body: %w", err)
	}
	if len(data) > maxPushBody {
		return corpus.PushEnvelope{}, fmt.Errorf("body exceeds %d bytes", maxPushBody)
	}
	var env corpus.PushEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return corpus.PushEnvelope{}, fmt.Errorf("invalid JSON: %w", err)
	}
	if len(env.Signature.IOCs.Domains) > maxIOCDomains {
		return corpus.PushEnvelope{}, fmt.Errorf("iocs.domains exceeds %d entries", maxIOCDomains)
	}
	if len(env.Signature.PackageOrExtensionID) > maxPushStringLen ||
		len(env.Signature.Version) > maxPushStringLen {
		return corpus.PushEnvelope{}, fmt.Errorf("field exceeds %d bytes", maxPushStringLen)
	}
	return env, nil
}
```

```go
//go:build fuzz
// Source: internal/aggregate/push_parser_fuzz_test.go (NEW)
// RELEASE GATE (SDEF-02): FuzzParsePushEnvelope must pass in CI before any release tag.
func FuzzParsePushEnvelope(f *testing.F) {
	f.Add([]byte(`{"signature":{"package_or_extension_id":"npm:x","version":"1.0.0"},"true_label":"malicious","confidence_tier":"watch","source_count":1,"scope":"org_only","action_hint":"watch_and_block","signing":{"issuer":"m1","signature":"ab","issued_at":"2026-07-01T00:00:00Z","nonce":"cd"}}`))
	f.Add([]byte(`{}`))
	f.Add([]byte(``))
	f.Add([]byte(`{"action_hint":"auto_purge"}`)) // must NOT panic; type is string here (raw JSON), not the Go typed const
	oversized := make([]byte, maxPushBody+1)
	f.Add(oversized)
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = parsePushEnvelope(bytes.NewReader(data)) // must never panic
	})
}
```

**CI wiring (mirrors the existing `fuzz-sentry` job exactly):**
```yaml
# Source: .github/workflows/ci.yml — new job, same shape as fuzz-sentry (line ~155)
  fuzz-push:
    # Phase 33 release gate (SDEF-02): fuzz the aggregator's inbound push parser.
    # FuzzParsePushEnvelope must pass before any release tag.
    runs-on: ubuntu-22.04
    steps:
      - uses: step-security/harden-runner@9af89fc71515a100421586dfdb3dc9c984fbf411 # v2.19.4
        with: { egress-policy: audit }
      - uses: actions/checkout@34e114876b0b11c390a56381ad16ebd13914f8d5 # v4.3.1
        with: { persist-credentials: false }
      - uses: actions/setup-go@40f1582b2485089dde7abd97c1529aa768e1baff # v5.6.0
        with: { go-version-file: go.mod, cache: true }
      - name: Fuzz push envelope parser (FuzzParsePushEnvelope)
        run: go test -tags fuzz -run FuzzParsePushEnvelope -fuzz FuzzParsePushEnvelope -fuzztime 30s ./internal/aggregate/
```
And add `fuzz-push` to `release-gate`'s `needs: [fuzz, fuzz-ipc, fuzz-llamafirewall, fuzz-sentry, fuzz-push, test-eslogger-fields, coverage-floor, e2e]`.

### Anti-Patterns to Avoid

- **Signing push envelopes with `corpus-signing.key`:** breaks the three-key model's zero-overlap guarantee locked in Phase 32; the aggregator has no verified channel to that key's public half.
- **Trusting `VerifyEnvelopeSignature` alone for signing-block completeness:** `Issuer` is not in the signed bytes — a crafted envelope can omit it and still verify. Always run an explicit `signingBlockComplete` check first.
- **Re-deriving `machineID` from the current hostname at push time:** the issued cert's `CommonName` is fixed at enrollment; if the hostname changes later (laptop renamed), re-running the HMAC derivation produces a DIFFERENT string than the cert's `CommonName`, and the aggregator's `requireClientCert`-verified identity will silently mismatch whatever the push client thinks its own ID is. Always read the CommonName from the already-issued cert file, never recompute it.
- **Calling `PushNewlyConfirmed` (or anything push-related) from `internal/check/handler.go`:** violates the same off-hot-path discipline already enforced for `RunAdjudicationBatch`/`ReadMaliciousRecords`.
- **Pulling Phase 34/35 scope forward:** no SSE fan-out, no org re-signature, no bbolt persistence, no receive-side actuator in this phase's code.

## Don't Hand-Roll

| Problem | Don't Build | Use Instead | Why |
|---------|-------------|-------------|-----|
| Token-bucket rate limiting | Custom ticker/counter-reset logic | `golang.org/x/time/rate.Limiter` | Correct burst/refill semantics are subtle (fractional token accumulation); the Go team's implementation is already a dependency-tier match for this project (`x/sys`, `x/term`) |
| Envelope signature verification | A new signing scheme "for push" | The existing `corpus.SignEnvelope`/`VerifyEnvelopeSignature` (Ed25519, stdlib) | Phase 32 built and froze this exact pair specifically so Phase 33 would not need to invent a transport-signing scheme |
| Distinct-source corroboration counting | A new dedup/counting function in `internal/aggregate` | The existing pure `policy.CorroborateOutcome` | Single-sourced logic; a second implementation would risk divergent tier semantics between local and fleet corroboration |
| mTLS client cert construction | Manual PEM/DER assembly | `tls.X509KeyPair` + `x509.MarshalPKCS8PrivateKey` (same conversion `server.go`'s `loadTLSConfig` already performs for the raw Ed25519 key format) | The raw-64-byte-Ed25519-to-PKCS8-PEM conversion is already solved and tested in `server.go`; duplicating it in the client risks a subtly different bug |

**Key insight:** almost nothing in this phase is genuinely new cryptography or new wire format — Phase 22/23/32 already froze the envelope shape and the signing primitives. Phase 33's real work is *sequencing* (validate → verify → rate-limit → mutate, in that exact order) and *plumbing* (which key signs, which route serves, which config field gates the no-op), not building new security primitives.

## Common Pitfalls

### Pitfall 1: Push errors leaking into `beekeeper check`'s exit code

**What goes wrong:** If `PushNewlyConfirmed`'s error return is ever propagated up through a code path that also runs in the hot path, a flaky aggregator connection could start affecting `beekeeper check` exit codes — the opposite of PUSH-02's fail-open mandate.
**Why it happens:** Go's convention is to propagate errors; a contributor extending `runCatalogsSync` later might reflexively `if err != nil { return err }` on `PushNewlyConfirmed`'s result.
**How to avoid:** `PushNewlyConfirmed` should structurally make this hard: swallow all errors internally and always return `nil` (keep the `error` return type only for direct unit-testability via an injectable logger/HTTP-client seam, not because callers are expected to check it). Add an explicit test that calls the function with an unreachable `AggregatorURL` (e.g. `https://127.0.0.1:1`) and asserts `err == nil`.
**Warning signs:** Any `if err := corpus.PushNewlyConfirmed(...); err != nil { return err }` in `runCatalogsSync`.

### Pitfall 2: `machineID` drift between enrollment and push time

**What goes wrong:** `Enroll`'s `machineID` derivation is `hex(HMAC-SHA256(pub, hostname))`. If the push client re-runs this same derivation using `os.Hostname()` at push time, and the hostname has changed since enrollment (machine renamed, DHCP-assigned hostname, container rebuilt), the resulting string will not match the `CommonName` baked into the already-issued certificate. The aggregator authenticates by `CommonName` from the verified cert chain — a mismatched self-computed ID used anywhere in push logic (e.g., logging, local push-tracking) could silently diverge from what the aggregator actually recorded.
**Why it happens:** the HMAC derivation is deterministic-looking but has a hidden hostname dependency that isn't obvious from the function name.
**How to avoid:** read `Subject.CommonName` directly from the already-written `EnrollmentCertPath` PEM file at push time; never recompute it.
**Warning signs:** any `os.Hostname()` call inside `push_client.go`.

### Pitfall 3: Assuming `VerifyEnvelopeSignature` enforces signing-block completeness

**What goes wrong:** A test or implementer might assume "signature verifies" implies "all four signing fields present," since that's the natural reading of PUSH-03/AGG-03's requirement. It doesn't — `Issuer` is excluded from `canonicalSigningInput`'s signed struct (verified directly by reading the struct literal in `signer.go`).
**Why it happens:** `Issuer` intuitively feels like it should be part of "what was signed," but it was deliberately left out (Issuer wasn't populated at all until Phase 33; Phase 32 hardcoded `"local"`).
**How to avoid:** the explicit `signingBlockComplete()` check in Pattern 4, run BEFORE `VerifyEnvelopeSignature`, checking all four fields non-empty.
**Test:** craft an envelope with a valid signature/nonce/issued_at but `Issuer: ""` and assert the aggregator rejects it with zero state mutation — this is the actual adversarial case SC-1 is testing for, not just "signing block is nil."

### Pitfall 4: Corpus schema freeze forces the "already pushed" tracking state OUT of `CorpusRecord`

**What goes wrong:** The natural instinct is to add a `pushed_at` or `pushed bool` field to `CorpusRecord` to track which malicious records have already been pushed (preventing every hourly sync from re-pushing the same envelope and burning rate-limit budget). But `CorpusSchemaVersion` is frozen at "1.1" per `schema_version.go`'s explicit "BREAKING CHANGE WARNING" — any field addition requires a version bump and migration plan, which is out of this phase's scope.
**Why it happens:** it's the most obvious place to put the state, and the schema lock isn't always front-of-mind.
**How to avoid:** track "already pushed" state in a small SIDECAR file outside the corpus schema (e.g. `<StateDir>/corpus/pushed-clusters.json`, a flat set of `ClusterID`/`RecordID` strings), analogous to how `state.json`'s `SourceState` already tracks sync progress outside the corpus NDJSON. `runCatalogsSync` reads this sidecar, diffs against `ReadMaliciousRecords`' current output, calls `PushNewlyConfirmed` only for new entries, then updates the sidecar.
**Test:** `TestPushNewlyConfirmedIdempotentAcrossSyncRuns` — call the daemon pass twice with the same corpus state; assert exactly one HTTP push occurred.

### Pitfall 5: `action_hint` typed-const equality doesn't protect the WIRE format

**What goes wrong:** `corpus.ActionHint` is a Go-level compile-time guard (SCHEMA-04) — it only prevents *this codebase's own code* from constructing an illegal value. An attacker's raw JSON body can still contain `"action_hint": "auto_purge"` as a bare string; `json.Unmarshal` into the typed `ActionHint` field will happily accept it (Go's `encoding/json` doesn't validate enum membership on a named string type), and the compile-time guard does nothing at the JSON boundary.
**Why it happens:** the SCHEMA-04 guard's scope (compile-time, this codebase's own constructors) is easy to over-generalize to "any value" (runtime, any input).
**How to avoid:** the explicit runtime `env.ActionHint != corpus.ActionHintWatchAndBlock` string-equality check in Pattern 4's `handlePush` is the actual enforcement point for untrusted input — this is exactly what AGG-07 and the SDEF-02 fuzz gate are testing.
**Test:** the fuzz seed corpus in Pattern 7 already includes `"action_hint":"auto_purge"` as an explicit adversarial case.

## Code Examples

### Round-trip sign/verify for the push path (adapting the existing Phase-32 pattern)
```go
// Source: internal/corpus/verify_envelope_test.go (existing pattern, Phase 32) —
// the push client's test should follow this exact shape, just pointed at
// EnrollmentKeyPath instead of a corpus-signing key fixture.
priv, _ := ed25519.GenerateKey(rand.Reader)
keyPath := writeTempKey(t, priv)
env := corpus.PushEnvelope{ /* ... */ ActionHint: corpus.ActionHintWatchAndBlock }
block, err := corpus.SignEnvelope(env, keyPath)
env.Signing = &block
ok := corpus.VerifyEnvelopeSignature(env, priv.Public().(ed25519.PublicKey))
// ok == true
```

### mTLS test client cert construction (existing pattern to reuse for push-handler tests)
```go
// Source: internal/aggregate/server_test.go's TestMutualTLSOrgClientAccepted already
// builds a valid org-CA-issued client cert for handshake tests — the new
// push_handler_test.go should call the SAME helper to get a verified client cert,
// then layer a signed PushEnvelope body on top of it.
```

## State of the Art

| Old Approach | Current Approach | When Changed | Impact |
|--------------|-------------------|---------------|--------|
| Push envelope signing block always `nil` (v1.4.0/Phase 22-25) | Signing block populated end-to-end with nonce+issued_at commitment | Phase 32 (2026-07-01) | This phase is the first to actually TRANSMIT a signed envelope; everything before this was local-only |
| `SigningBlock.Issuer` hardcoded `"local"` | `Issuer` = pushing machine's cert `CommonName` | This phase (Phase 33) | Matches the `signer.go` comment "Phase 33 changes this to machine ID on the push path" |

**Deprecated/outdated:** none — this phase is additive; no existing behavior is removed.

## Open Decisions / Gray Areas

> These are genuinely undecided by any prior phase artifact. Do not let the planner silently pick one without maintainer sign-off — each has a real security or correctness tradeoff.

### O-1: Fleet corroboration key — package+version only, or also `behavior_signature_hash`?

The phase's SC-4 says "a second machine pushing the same package indicator increments source_count." The simplest reading is `PackageOrExtensionID + "@" + Version` (Pattern 5 above uses this). But the PRD frames `BehaviorSignatureHash` as "the stable attacker-behavior fingerprint across victims" — implying corroboration conceptually should require agreement on the ATTACK BEHAVIOR, not just the package name+version (two machines could both flag `npm:foo@1.2.3` for unrelated reasons). Recommendation: start with package+version (matches the literal SC-4 wording, simplest to implement and test) but flag this for the maintainer — if BehaviorSignatureHash should also be part of the key, that changes the `indicatorKey` function and the fuzz/unit test fixtures.

### O-2: Rate-limit numbers (rate + burst) — not specified anywhere upstream

No PRD text, ROADMAP line, or config field anywhere specifies requests/sec or burst size for the per-machine limiter. This is a pure operational-policy number with no "correct" answer from the codebase. A confirmed-malicious adjudication happens at most once per hourly `runCatalogsSync` heartbeat per distinct corpus cluster, so legitimate traffic is extremely low-frequency (a handful of pushes per hour per machine, not per second). Suggested starting point for the planner to propose to the maintainer: **1 request/sec sustained, burst 5** — generous enough that legitimate bursts (multiple clusters resolving in the same sync pass) never trip it, tight enough that a compromised/malfunctioning machine can't flood the aggregator. This number is NOT verified against any spec — flag as `[ASSUMED]` and get explicit maintainer sign-off during plan review.

### O-3: Signature verification key source — TLS cert public key vs. stored `PublicKeyHex`

Pattern 4 recommends deriving the verification public key directly from `r.TLS.VerifiedChains[0][0].PublicKey`, since it's cryptographically identical to what's in the store (verified by reading `ca.go`'s `SignCSR`: `pub=csr.PublicKey` is threaded straight through). The alternative — hex-decoding `EnrolledMachine.PublicKeyHex` and calling `x509.ParsePKIXPublicKey` — is also correct but adds a parse step and a dependency on the store JSON being in sync with the live cert. Recommend the cert-derived approach as primary; note that `PublicKeyHex` remains useful as an operator-facing display/audit field, not as the crypto trust source.

### O-4: Nonce replay defense in Phase 33 — none, in-memory seen-set, or defer entirely to Phase 35?

`verify_envelope.go`'s own doc comment says: "Callers MUST additionally check IssuedAt freshness... and nonce uniqueness (durable store lookup) before accepting a verified envelope. Those checks land in phases 33/35." The DURABLE (bbolt, survives restart) nonce store is explicitly Phase 35. This leaves three options for Phase 33:
  1. **No nonce-replay defense at all** — rely solely on signature validity + an `issued_at` freshness window (see O-5). A captured-and-replayed envelope from a machine that's still enrolled would just look like a duplicate push from that machine — and since Pattern 5's `FleetStore` dedups by machine ID (a map keyed by `machineID`, not an append-only list), a replay from the SAME machine cannot inflate `source_count`. The only residual risk is rate-limit-budget consumption and log noise, not a corroboration-integrity break.
  2. **In-memory (non-durable) seen-nonce set**, bounded/pruned by the same freshness window as O-5, cleared on aggregator restart. Adds defense-in-depth against replay-driven rate-limit exhaustion within a single aggregator uptime period, at the cost of a new small stateful structure that Phase 35's durable store will eventually supersede/duplicate.
  3. Defer entirely to Phase 35 and accept the residual gap as a documented, time-boxed risk (mirrors the PRD's own "iterate and harden across the 1.1 to 1.9 band" framing in §6).
  Recommendation: option 2 (bounded in-memory seen-set) is a reasonable middle ground and cheap to implement, but this is explicitly a maintainer call — the PRD's own residual-risk framing (§8) suggests option 1 or 3 may be acceptable for this specific phase. **Do not let the planner pick silently.**

### O-5: Envelope freshness check — where does `MaxEnvelopeAgeSec` apply on the aggregator side?

`config.PushConfig.MaxEnvelopeAgeSec` (default 900s / 15min, already implemented via `Config.MaxEnvelopeAgeSec()`) lives on the machine-side `PushConfig` block, described as governing "received push envelope" age. But the AGGREGATOR's config struct (`AggregateConfig`, and the package-local `aggregate.Config`) has NO equivalent field today. Since `verify_envelope.go` names phases 33 AND 35 as needing a freshness check, Phase 33's aggregator ingestion handler needs SOME freshness bound on `IssuedAt` before accepting a push. Options: (a) add a new `AggregateConfig.MaxPushAgeSec` field (mirrors the existing accessor-default pattern), or (b) hardcode a package-local constant in `internal/aggregate` (mirroring `machineValidityDays`) since no configurability requirement has been stated anywhere. Recommendation: (b) for simplicity unless the maintainer wants per-org tuning; either way, this constant/field does not exist yet and must be added.

### O-6: Does the push client need any CLI surface, or is it purely automatic?

Nothing in the PRD, ROADMAP, or CLAUDE.md asks for a manual `beekeeper push` debug command. Every existing call site pattern (`RunAdjudicationBatch`, `ReadMaliciousRecords`, and now `PushNewlyConfirmed`) is triggered automatically from `runCatalogsSync`. Recommendation: no new CLI command for Phase 33 — but flag this explicitly, since a manual "force-push this record" debug command could be operationally useful for testing against a live aggregator without waiting for the hourly heartbeat or a real malicious adjudication. If the maintainer wants one, it's a cheap addition (`beekeeper corpus push-test` or similar) but is NOT implied by any locked requirement.

### O-7: Should `beekeeper aggregate serve` expose a `GET /api/v1/status` (or similar) for operator visibility into fleet/rate-limit state?

The Phase 32 research doc's Pattern 5 code sketch shows a comment `// Phase 33: POST /api/v1/push, GET /api/v1/status` — but no Phase 33 success criterion actually requires a status endpoint. Recommendation: treat this as OUT of Phase 33's required scope (none of PUSH-02/03/AGG-03/04/07/SDEF-02 need it) unless the maintainer wants basic operator visibility (enrolled count, current fleet indicator count, rate-limit rejections) added opportunistically. Flag rather than silently add or silently drop.

### O-8: Local push-tracking sidecar file shape and location (see Pitfall 4)

Exact file path, format (JSON set vs NDJSON), and pruning/retention policy for the "already pushed" tracking sidecar are undecided. Recommendation: `<StateDir>/corpus/pushed-clusters.json`, a flat JSON array of `ClusterID` strings (mirrors `enrolled-machines.json`'s simple-array style), pruned by removing entries once the corresponding corpus record ages past the audit log's own rotation window. This is a low-risk implementation detail but still worth the planner confirming explicitly rather than inventing ad hoc mid-implementation.

## Validation Architecture

### Test Framework
| Property | Value |
|----------|-------|
| Framework | Go stdlib `testing` (+ native fuzzing, `go test -fuzz`) — same as every existing package in this repo |
| Config file | none — no separate test framework config; CI wiring lives in `.github/workflows/ci.yml` |
| Quick run command | `go test ./internal/aggregate/... ./internal/corpus/...` |
| Full suite command | `go test ./...` |

### Phase Requirements → Test Map

| Req ID | Behavior | Test Type | Automated Command | File Exists? |
|--------|----------|-----------|---------------------|--------------|
| PUSH-03 | Envelope has all 4 signing fields populated before transmission | unit | `go test ./internal/corpus/ -run TestPushEnvelopeSigningBlockComplete -v` | ❌ Wave 0 |
| AGG-03 | Empty/partial signing block rejected, zero state change | unit | `go test ./internal/aggregate/ -run TestHandlePushRejectsIncompleteSigningBlock -v` | ❌ Wave 0 |
| PUSH-02 | `PushNewlyConfirmed` no-op when `AggregatorURL` empty | unit | `go test ./internal/corpus/ -run TestPushNewlyConfirmedNoOpWhenURLEmpty -v` | ❌ Wave 0 |
| PUSH-02 | push failure never propagates into `beekeeper check` exit code | unit/integration | `go test ./internal/corpus/ -run TestPushNewlyConfirmedFailOpen -v` | ❌ Wave 0 |
| AGG-07 | `action_hint != "watch_and_block"` rejected, zero state mutation | unit | `go test ./internal/aggregate/ -run TestHandlePushRejectsWrongActionHint -v` | ❌ Wave 0 |
| SDEF-02 | Fuzz target on inbound push parser, no panics | fuzz | `go test -tags fuzz -run FuzzParsePushEnvelope -fuzz FuzzParsePushEnvelope -fuzztime 30s ./internal/aggregate/` | ❌ Wave 0 |
| AGG-04 | Second machine pushing same indicator increments `source_count` | unit | `go test ./internal/aggregate/ -run TestFleetStoreCorroborationTwoMachines -v` | ❌ Wave 0 |
| AGG-04 | Same-machine repeat push does not double count | unit | `go test ./internal/aggregate/ -run TestFleetStoreDedupSameMachine -v` | ❌ Wave 0 |
| AGG-04 | Rate-limit exceeded returns 429, isolated per machine | unit | `go test ./internal/aggregate/ -run TestRateLimiterPerMachineIsolation -v` | ❌ Wave 0 |

### Sampling Rate
- **Per task commit:** `go test ./internal/aggregate/... ./internal/corpus/...`
- **Per wave merge:** `go test ./... && go vet ./...`
- **Phase gate:** full suite green + `go test -tags fuzz -run FuzzParsePushEnvelope -fuzz FuzzParsePushEnvelope -fuzztime 30s ./internal/aggregate/` green before `/gsd-verify-work`

### Wave 0 Gaps
- [ ] `internal/corpus/push_client_test.go` — covers PUSH-02, PUSH-03
- [ ] `internal/aggregate/push_handler_test.go` — covers AGG-03, AGG-07
- [ ] `internal/aggregate/fleet_test.go` — covers AGG-04 (corroboration + dedup)
- [ ] `internal/aggregate/ratelimit_test.go` — covers AGG-04 (rate limiting)
- [ ] `internal/aggregate/push_parser_fuzz_test.go` — covers SDEF-02
- [ ] `.github/workflows/ci.yml` `fuzz-push` job + `release-gate.needs` entry
- [ ] `go.mod`/`go.sum` — `golang.org/x/time` addition + `go mod tidy`

## Security Domain

### Applicable ASVS Categories

| ASVS Category | Applies | Standard Control |
|----------------|---------|--------------------|
| V2 Authentication | yes | mTLS client certificate (existing `requireClientCert` middleware) — the machine's identity is the cert's `CommonName`, never a client-supplied header/field |
| V3 Session Management | no | stateless per-request; no session tokens on this route |
| V4 Access Control | yes | enrolled + non-revoked check (`store.Get`/`store.IsRevoked`) before any state mutation |
| V5 Input Validation | yes | `parsePushEnvelope` bounded decode (body size cap, string length caps, IOC array cap) — mirrors `gateway.ParseMessage`'s existing bounds discipline |
| V6 Cryptography | yes | Ed25519 signature verification via existing `crypto/ed25519`/`corpus.VerifyEnvelopeSignature` — never hand-rolled |
| V9 Communications | yes | TLS 1.3 minimum, mTLS both directions (existing `buildTLSConfig`) |
| V13 API and Web Service | yes | this IS the API surface under audit — every new route must reject before mutating state on ANY validation failure (the "zero state change" requirement threading through SC-1, SC-3) |

### Known Threat Patterns for this stack

| Pattern | STRIDE | Standard Mitigation |
|---------|--------|-----------------------|
| Replayed valid signed envelope (captured push replayed later) | Repudiation / Spoofing | Partial mitigation via `issued_at` freshness window (O-5); full durable mitigation deferred to Phase 35's bbolt nonce store (O-4) — DOCUMENT this as a residual gap, do not claim full replay protection in Phase 33 |
| `action_hint` string smuggled as a non-const value via raw JSON | Tampering | Explicit runtime string-equality check (Pattern 4/Pitfall 5) — the Go typed-const guard alone does NOT protect the JSON wire boundary |
| Aggregator DoS via oversized/malformed push body | Denial of Service | `http.MaxBytesReader` (1MB cap) + bounded parser (Pattern 7) + fuzz gate (SDEF-02) |
| Compromised/malfunctioning single machine flooding the aggregator | Denial of Service | Per-machine token-bucket rate limiter (Pattern 6), isolated per `CommonName` — one machine's 429s never affect another's budget |
| Revoked machine still holding a valid (not-yet-expired) enrollment cert attempting to push | Elevation of Privilege | `store.IsRevoked(cn)` check BEFORE signature verification and BEFORE any state mutation (mirrors the existing `handleWhoami` revocation-check ordering) |
| Signing-block completeness bypass (Issuer omitted, rest valid) | Tampering | Explicit `signingBlockComplete()` check (Pitfall 3) — this is the concrete gap this research identified in the existing `VerifyEnvelopeSignature` contract |

## Sources

### Primary (HIGH confidence — direct code reads this session)
- `internal/aggregate/server.go` — mTLS server scaffold, `requireClientCert`, existing routes
- `internal/aggregate/store.go` — enrolled-machines registry, revocation
- `internal/aggregate/ca.go` — `SignCSR`, confirms leaf cert public key == CSR public key
- `internal/corpus/verify_envelope.go`, `internal/corpus/signer.go` — signing/verification, confirms `Issuer` excluded from signed bytes
- `internal/corpus/enroll_flow.go`, `internal/corpus/enrollment.go` — enrollment key/cert lifecycle, TLS pitfall documentation
- `internal/corpus/types.go`, `internal/corpus/scope.go`, `internal/corpus/action_hint.go`, `internal/corpus/schema_version.go` — frozen wire format + schema-lock constraints
- `internal/corpus/adjudicator.go`, `internal/corpus/reader.go` — confirmed the exact hook site and confirmed no production caller of `SignEnvelope`/`OperatorAdjudication` exists yet
- `internal/watch/firstresponder.go`, `cmd/beekeeper/catalogs_daemon.go` — confirmed the off-hot-path pattern this phase must mirror
- `internal/policy/corroboration.go`, `internal/policy/types.go` — pure `CorroborateOutcome`/`CatalogMatch` contract this phase reuses unmodified
- `internal/gateway/parser.go`, `internal/gateway/parser_fuzz_test.go` — the fuzz-target isolation pattern this phase's parser mirrors
- `.github/workflows/ci.yml` — existing fuzz job shapes and `release-gate.needs` wiring
- `internal/config/config.go`, `internal/config/layered.go` — `PushConfig`/`AggregateConfig` current shape, `MaxEnvelopeAgeSec` accessor, TRUSTED-ONLY merge discipline
- `.planning/phases/32-key-infra-aggregator-enrollment-tls/32-RESEARCH.md`, `32-CONTEXT.md` — locked three-key model, TLS-config pitfalls, planned route names
- `go list -m -versions golang.org/x/time` — live module-proxy query run this session `[VERIFIED: Go module proxy]`

### Secondary (MEDIUM confidence)
- none beyond the above — this phase required no external documentation lookup; every primitive it needs already exists in the codebase from prior phases.

### Tertiary (LOW confidence / `[ASSUMED]`)
- Rate-limit numeric defaults (O-2) — no source anywhere specifies these; flagged explicitly for maintainer decision.

## Assumptions Log

| # | Claim | Section | Risk if Wrong |
|---|-------|---------|----------------|
| A1 | Suggested rate-limit defaults (1 req/sec, burst 5) | O-2, Pattern 6 | Too tight: legitimate multi-cluster sync bursts get 429'd. Too loose: doesn't meaningfully bound a malfunctioning machine. Low risk either way since it's easily tunable later; not a security-critical number. |
| A2 | Indicator key = `PackageOrExtensionID@Version` (not also `BehaviorSignatureHash`) | O-1, Pattern 5 | If wrong, two unrelated incidents on the same package/version could be corroborated together, inflating `source_count` incorrectly. Needs maintainer confirmation against PRD intent. |
| A3 | Aggregator-side envelope freshness bound implemented as a hardcoded constant, not a new config field | O-5 | Low risk — easy to promote to a config field later if an org needs per-deployment tuning; no behavior is lost by starting hardcoded. |
| A4 | In-memory (non-durable) seen-nonce set as Phase 33's replay defense | O-4 | If the maintainer instead wants ZERO replay defense until Phase 35 (per the PRD's own residual-risk framing), building the in-memory set is wasted/duplicate work once Phase 35 lands the durable store. Conversely, if the maintainer wants stronger guarantees now, the in-memory set alone is insufficient (doesn't survive restart). Either direction requires explicit sign-off before planning. |

## Open Questions

1. **Does `PushEnvelope.Signature` need a `MachineID` field distinct from `SigningBlock.Issuer`?**
   - What we know: `Issuer` currently doubles as "who pushed this" for both signing provenance and (per this research's Pattern 3/O-3) fleet-corroboration source identity.
   - What's unclear: whether overloading one field for both purposes is fine long-term, or whether Phase 34/35's fan-out/re-signing will want a cleaner separation (e.g., `Issuer` becomes the aggregator's org key identity after re-signing, while the ORIGINAL pushing machine's identity needs to survive fan-out under a different field).
   - Recommendation: use `Issuer` for both in Phase 33 (simplest, matches the existing frozen schema with zero new fields) but flag this coupling for the Phase 34 planner/researcher to revisit when org re-signing is designed.

2. **Should the fleet corroboration store cap total distinct indicators (memory bound)?**
   - What we know: the store is in-memory-only and unbounded by indicator count (bounded only by how many distinct `package@version` pairs get pushed).
   - What's unclear: whether a malicious/buggy fleet machine could push many distinct fabricated package/version pairs to grow the map unboundedly, since indicator KEYS (unlike rate-limiter keys) are attacker-influenced content, not a bounded enrolled-machine set.
   - Recommendation: worth a bounded LRU or a total-entry cap with eviction (oldest-first) as defense-in-depth, but this wasn't asked for by any success criterion — flag as a nice-to-have hardening item for the planner to size against SDEF-02's fuzz gate (a fuzz target that also drives `FleetStore.Record` with many distinct random keys would catch this if it's ever a problem in practice).

## Metadata

**Confidence breakdown:**
- Standard stack: HIGH — one new dependency (`golang.org/x/time/rate`), explicitly pre-sanctioned by the maintainer in `CLAUDE.md`/`32-CONTEXT.md`, live-verified on the module proxy
- Architecture: HIGH — every pattern is grounded in the real Phase 32 code read this session (`server.go`, `signer.go`, `ca.go`, `enroll_flow.go`, `corroboration.go`), not summaries
- Pitfalls: HIGH for the crypto/schema-boundary findings (Issuer-not-signed, corpus-signing-key exclusion, schema freeze) — these were verified by reading the actual struct literals and doc comments, not inferred
- Open Decisions: correctly flagged as LOW/undecided rather than silently resolved — rate-limit numbers and the nonce-replay-defense-in-Phase-33 question in particular have no source-of-truth anywhere in the repo

**Research date:** 2026-07-06
**Valid until:** 30 days (stable internal APIs; the one external dependency, `golang.org/x/time`, is a low-churn Go team module)
