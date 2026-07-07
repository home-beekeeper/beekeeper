# Pitfalls Research

**Domain:** Signed fleet push containment + self-hosted aggregator added to a local-first security tool
**Milestone:** v1.6.0 "Corpus Flywheel / Team-Enterprise First Responder"
**Researched:** 2026-06-30
**Confidence:** HIGH — derived from: the real beekeeper-self key-rotation incident (THREAT-MODEL §6), the 2026-06-15 security remediation audit (§14), the `internal/corpus/signer.go` nonce design, `internal/corpus/action_hint.go` compile-time guard, and PRD §8 risk register; corroborated against CLAUDE.md self-defense non-negotiables and prior-milestone lessons.

---

## Mandatory Read Before Planning

PRD §8 states: "The host is a remote-influence channel into stranger machines and is treated as the highest-blast-radius component in the product." Every pitfall below maps to that framing. The CLAUDE.md self-defense non-negotiable — "every phase includes self-defense work, never defer these" — applies without exception: every v1.6.0 phase must carry an explicit blast-radius guard, not just the first one.

Separator: **first-slice-mandatory** = must be addressed in v1.6.0 before any signed push leaves a machine. **Hardening band** = v1.7.0+ iterations.

---

## Critical Pitfalls

### Pitfall 1: The Fleet Action Channel Is Itself the Attack Surface

**What goes wrong:**
Adding a push channel into N machines creates the highest-value attack target in the product. A single compromised push — forged signature, compromised aggregator, or replayed valid push — reaches every enrolled machine simultaneously. The blast radius is proportional to fleet size. The local enforcement design (fail-closed, offline-protective) that makes the existing architecture safe does not automatically transfer to a remote channel, which has fundamentally different trust properties.

**Why it happens:**
Implementers focus on "what does one push do to one machine" (well-bounded) and under-invest in "what does an attacker who controls the push channel do to all machines" (catastrophic). The four blast-radius guards defined in PRD §8 are treated as independent features rather than a coupled invariant where ALL four must hold simultaneously.

**How to avoid:**
Enforce all four guards at EVERY layer — sender, aggregator, and receiver — not just at one of them:

1. `watch_and_block` is the only pushable `ActionHint`. The compile-time typed-constant guard in `internal/corpus/action_hint.go` already holds at the Go sender. The aggregator's push formatter and the receiver's envelope validator must apply the SAME constraint independently as a string-equality check (not a type assertion, because envelopes arrive as bytes over the network). One guard at one layer is insufficient.

2. Corroboration-before-enforce on the push path: one-source corpus entries push at `watch` (detection + arm card) only. Two independent sources are required before `enforce` weight. The receiver must re-derive this from the verified `source_count` field in the envelope — it must NOT trust the aggregator's `confidence_tier` claim.

3. Every push is signed and verified before acting. Verification is not optional and not skippable via config.

4. Purge stays local and human-or-org-policy gated, never fleet-pushable. The aggregator must refuse any member-machine request to push a purge action even if the requester authenticates.

**Warning signs:**
- Any receiver code path that accepts arbitrary JSON for `action_hint` without a string-equality check against `"watch_and_block"`.
- Any receiver code that grants `enforce` weight to an envelope with `source_count: 1`.
- Any config knob that makes pushes destructive without a full binary rebuild.

**Phase to address:**
First slice (v1.6.0, mandatory). The receiver-side `action_hint` check and the corroboration re-check from `source_count` must exist before any end-to-end push is tested.

---

### Pitfall 2: The Nonce Is Not in the Signing Input — Pushes Are Trivially Replayable

**What goes wrong:**
The current `canonicalSigningInput` in `internal/corpus/signer.go` includes envelope content fields (`Signature`, `TrueLabel`, `ConfidenceTier`, `SourceCount`, `Scope`, `ActionHint`) but NOT `Nonce` or `IssuedAt`. The comment explicitly states: "Signing.Nonce/IssuedAt are NOT included in the input (they are output fields)."

This is correct for v1 (local only, no transport). It becomes a trivially exploitable replay attack vector the moment transport exists. An attacker who intercepts a valid signed push can:

1. Copy the `EnvelopeSignature`, `TrueLabel`, `ConfidenceTier`, `SourceCount`, `Scope`, `ActionHint`, and the Ed25519 signature verbatim.
2. Replace `Nonce` with a fresh CSPRNG value (to avoid nonce-dedup on the receiver).
3. Replace `IssuedAt` with the current timestamp (to pass the freshness window).
4. Submit to the receiver.

The Ed25519 signature verifies (the signed content is unchanged). The receiver sees a fresh nonce and a current timestamp — dedup and freshness checks both pass. The push is accepted as legitimate. The `SigningBlock.Nonce` comment "CSPRNG-generated nonce to prevent replay attacks" does not actually prevent replay because the nonce is not in the signed payload.

**Why it happens:**
The v1 signer was correctly designed to freeze the wire format before transport existed. "Output fields" is the right framing for nonce/issued_at in a local corpus record. But when transport is wired, the signing contract must change: the nonce must commit the signature to a specific push event, which requires it to be in the signing input.

**How to avoid:**
Before wiring any transport in the first slice, update `canonicalSigningInput` to include `Nonce` and `IssuedAt`. The signing input becomes: `{envelope content fields} + nonce + issued_at`. Then on the receiver:

1. Verify the Ed25519 signature over the updated canonical form.
2. Check `IssuedAt` is within `[now - max_age, now + max_skew_forward]` (e.g., 15 minutes back, 5 minutes forward — see Pitfall 3 for skew detail).
3. Maintain a nonce dedup store (in-memory TTL map) for the duration of `max_age`. Reject any push whose nonce has been seen before.

An intercepted push cannot now have its nonce or timestamp replaced without invalidating the signature. Replay within the freshness window is caught by nonce dedup.

Note: this change to `canonicalSigningInput` is a breaking wire-format change. It must ride the `CorpusSchemaVersion` bump if any already-signed local records exist. Address this at first transport wire-up before any v1.6.0 push envelope has been signed with the old form.

**Warning signs:**
- Any receiver that verifies the Ed25519 signature but does not enforce a freshness window on `IssuedAt`.
- Any receiver that does not maintain a nonce dedup store.
- The `Issuer` field in `SigningBlock` is still `"local"` after transport is wired — the issuer must identify the org aggregator, and the receiver must validate it against the enrolled key.

**Phase to address:**
First slice (v1.6.0, mandatory). Fix `canonicalSigningInput` BEFORE any transport code is written. Retrofitting replay prevention after the first integration test requires a schema bump and a migration, and sets the wrong precedent.

---

### Pitfall 3: Clock Skew Breaks Freshness Windows Asymmetrically

**What goes wrong:**
A freshness window assumes all clocks agree. In a self-hosted fleet, developer machines drift by minutes — particularly on Windows where NTP sync is less aggressive. A machine whose clock is 8 minutes behind the aggregator will reject all incoming pushes as "stale" the moment they arrive. A machine whose clock is fast will accept pushes that haven't been signed yet from the aggregator's perspective. Without a diagnostic, operators see "push rejected" errors with no explanation and route around the freshness check entirely.

**Why it happens:**
Security engineers focus on the "too old" direction (rejecting replays) and forget the "too new" direction and the asymmetric skew problem.

**How to avoid:**
Use an explicit asymmetric window: `issued_at` must be within `[now - 15 minutes, now + 5 minutes]`. These are constants, not magic numbers. Surface clock-skew rejections explicitly in `beekeeper diag` with the message "push from aggregator rejected: issued_at <value> is outside freshness window [<lower>, <upper>]; check NTP sync on this machine or the aggregator." Without this diagnostic, the first skew failure will be indistinguishable from a network error.

**Warning signs:**
- Freshness window limits are magic numbers in the receiver, not named constants.
- A push rejection due to expired `IssuedAt` is logged at the same level as a signature failure (they are different problems with different mitigations).
- No `beekeeper diag` output for freshness-window rejection.

**Phase to address:**
First slice (v1.6.0, mandatory). Window constants and the diagnostic path are required before any fleet test is run. Debugging freshness rejections without a diagnostic costs days.

---

### Pitfall 4: Compromised Aggregator Forges Actions Across the Fleet

**What goes wrong:**
If the org aggregator is compromised, an attacker controls its signing key. Every enrolled machine trusts pushes signed by the aggregator. The attacker can push `watch_and_block` for legitimate packages across the fleet — false-positive watch alerts, quarantine cards armed for benign packages, developer workflow disrupted at scale. This is the coordinated false-positive poisoning attack from THREAT-MODEL §4 applied to a remote channel, with the aggregator as the single compromised source rather than one of N catalogs.

**Why it happens:**
The aggregator is a single point of trust for the org. Adding a remote-trust relationship naturally bypasses the existing two-source corroboration guarantee if the receiver trusts the aggregator's `confidence_tier` field without independently checking `source_count`.

**How to avoid:**
The corroboration re-check on the receiver is the primary mitigation and must be independent of the aggregator's claim. The receive-side actuator must:

1. Extract `source_count` from the verified envelope.
2. Apply the local corroboration threshold independently: `if source_count >= 2 { enforce } else { watch only }`.
3. NEVER trust `confidence_tier: "enforce"` from the signed envelope as a substitute for this check. The aggregator may have computed `confidence_tier` correctly, but a compromised aggregator can set it to anything. `source_count` is a fact (how many sources reported); `confidence_tier` is a derived field that the receiver must re-derive.

Second mitigation: surface the push rate in `beekeeper diag`. A compromised aggregator pushing hundreds of distinct packages to `watch_and_block` in minutes is anomalous. A hard rate cap (Pitfall 6) is the hardening-band implementation; the diagnostic is the first-slice implementation.

**Warning signs:**
- The receiver uses `envelope.ConfidenceTier == "enforce"` as the condition for enforce-weight actions.
- No push-rate anomaly surfaced in audit or diag.

**Phase to address:**
First slice (v1.6.0, mandatory): corroboration re-check from `source_count`. Hardening band: rate-limit circuit breaker.

---

### Pitfall 5: Signing-Key Compromise and Rotation Without Bricking the Fleet

**What goes wrong:**
The beekeeper-self key-rotation incident (THREAT-MODEL §6, `internal/catalog/selfkey.go` ROTATION comment) is the canonical example at smaller blast radius. The private half of the embedded Ed25519 key was the committed test key in `selfcatalog_test.go` — any repo clone holder had the signing key. The private half was effectively public for the entire pre-v1.1.2 period. Rotating to a new key immediately surfaced the single-feed bricking problem: "a feed signed with the new key fails verification on every pre-rotation binary (a `SelfCatalogFailClosed` result that blocks enforcement). The new-key feed must not be published until pre-rotation binaries are retired."

Applied to the fleet push channel at larger blast radius: if the org aggregator's signing key is compromised (leaked, committed, discovered in a CI artifact), the rotation path must exist BEFORE the first deployment. Without it, the options on compromise are "keep using the compromised key" or "brick every enrolled machine until a new binary is deployed."

**Why it happens:**
Key rotation is treated as a low-frequency maintenance operation and receives no engineering investment during initial build. The incident model assumes "we'll rotate if we need to." The need arrives without a rotation protocol.

**How to avoid:**
Build the rotation model into the first slice, not the hardening band:

1. The receiver must NOT embed the org public key at compile time (unlike `selfCatalogKeyHex` in `internal/catalog/selfkey.go`, which is appropriate for the single-maintainer beekeeper-self model). The org key is a runtime-configurable value loaded from the self-protected StateDir (`~/.beekeeper/config.json` or a dedicated key store file, owner-only).

2. Support a key overlap grace period during rotation: the aggregator signs with BOTH old and new keys simultaneously for a defined window (e.g., 7 days). The receiver accepts a push verified by EITHER enrolled key. After the window, the old key is removed from the receiver's accepted-key set. Machines that have not updated reject subsequent pushes — they miss alerts rather than bricking enforcement. Define which failure mode is acceptable and document it before first deployment.

3. Key distribution is out-of-band and happens at enrollment (Pitfall 6), not via the push channel itself (circular dependency: verifying a key-update push requires the key being updated).

4. The org aggregator's private key must NEVER be committed, embedded in a build artifact, or shared with a test key. The beekeeper-self incident's root cause was test/prod key co-location. For the aggregator: the test suite uses a generated test key (generated fresh in CI, discarded after the run, never committed). The production key is held by the org admin, stored outside the repository.

**Warning signs:**
- Any test file contains the org aggregator's private key as a hex literal.
- The org public key is embedded at compile time in the receiver binary.
- No rotation procedure is documented before the first org deployment.
- `beekeeper corpus enroll` does not support rotating the enrolled key for an existing machine.

**Phase to address:**
First slice (v1.6.0, mandatory): runtime-configurable key (not compile-time embedded) and test/prod key separation. Hardening band: grace-period dual-key rotation, M-of-N signing for the aggregator key.

---

### Pitfall 6: Trust-on-First-Use Enrollment Is a Silent MITM Window

**What goes wrong:**
When a new machine enrolls with the org aggregator, it must acquire the aggregator's Ed25519 public key. If this acquisition happens over an unauthenticated channel — `GET /api/v1/pubkey` over HTTP, or HTTPS with no certificate pinning, or a key distributed in a README — an attacker positioned as a MITM during enrollment substitutes their own public key. The machine then trusts all pushes signed by the attacker for the lifetime of that machine's enrollment, with no way to detect the substitution after the fact.

**Why it happens:**
TOFU is the default assumption for self-hosted systems. In practice the fingerprint verification step is skipped during rushed first-run setups, and once skipped it is never retroactively verified.

**How to avoid:**
Make fingerprint verification unavoidable, not optional:

1. The enrollment command (`beekeeper corpus enroll --aggregator https://corp-agg.example.com`) fetches the aggregator's public key.
2. It displays the key fingerprint in human-readable form (e.g., SHA256 in colon-separated hex, matching OpenSSH convention) and prints explicit instructions to verify this fingerprint out-of-band with the aggregator admin.
3. It requires typed confirmation before storing the key: `Enter the fingerprint shown above to confirm: `. No `--yes` or `--skip-verification` flag exists. If it does, it will be used in scripted deployments.
4. The enrolled key is stored in the self-protected StateDir under owner-only permissions. The agent cannot read or write it through the hook (existing StateDir self-protection covers this).

**Warning signs:**
- `beekeeper corpus enroll` has a `--skip-verification` flag.
- The enrolled key is stored outside the StateDir.
- The aggregator distributes its public key in a plaintext file in the repository.

**Phase to address:**
First slice (v1.6.0, mandatory). No machine should be enrolled without this step. A fleet with unverified enrollment is equivalent to no enrollment security.

---

### Pitfall 7: Fan-out Amplification and the Push Storm

**What goes wrong:**
Two failure modes, both crashing the aggregator at the exact moment it is most needed:

Fan-out burst: the aggregator receives one confirmed incident and must push to N enrolled machines simultaneously. Without a bounded worker pool, this is N concurrent outbound TLS connections from one process. For N=500 this crashes the aggregator or saturates its network interface.

Confirmation flood: each receiving machine responds with an acknowledgment. If the actuator on the receiver re-sends a confirmation on every push (non-idempotent), a single push triggers N acknowledgments, and if the aggregator responds to each acknowledgment it amplifies into a storm.

**Why it happens:**
Fan-out is modeled as N fire-and-forget sends. Load testing with N=10 passes. N=500 is never tested before production.

**How to avoid:**
First slice requirements:

1. The aggregator fan-out uses a bounded worker pool (e.g., max 50 concurrent sends with a per-machine send timeout of 30 seconds). A machine that does not acknowledge within the timeout is skipped — its pull-sync fallback (Pitfall 8) catches it on reconnect.

2. The receiver is idempotent: if the same push arrives twice (same nonce, even if `IssuedAt` differs due to a retry), the second delivery is a no-op after the first has been processed. The actuator does not fire twice. Return a success acknowledgment to prevent the aggregator from retrying indefinitely.

Hardening band: exponential backoff on aggregator retries per machine, circuit breakers for machines that repeatedly fail.

**Warning signs:**
- No bounded worker pool in the aggregator fan-out loop.
- The receiver actuator fires on every push delivery, including duplicates.
- No send timeout per machine on the aggregator side.

**Phase to address:**
First slice (v1.6.0): bounded worker pool (50 concurrent) and idempotent receiver. Hardening band: circuit breakers, backoff.

---

### Pitfall 8: Offline Machine Divergence from Fleet State

**What goes wrong:**
A machine is offline when a critical push is sent. It reconnects 48 hours later. The push had `IssuedAt` 48 hours ago — outside the freshness window — so the push is rejected on replay. The machine's pull-sync fallback catches the upstream catalog but has no mechanism to catch the org's in-flight `watch_and_block` state. The machine is now operating without the corpus-derived watch that every other org machine has.

If the attacked package is still installed, the protection gap persists indefinitely and silently.

**Why it happens:**
Push channels are designed for the online case. Offline recovery is "future work." The integration between the push protocol and the pull-sync fallback is left undefined.

**How to avoid:**
The aggregator serves STATE (what is currently on the org watchlist) in addition to EVENT (individual push envelopes). When a machine reconnects, it queries the aggregator for the current org corpus state — the aggregate of all active `watch_and_block` entries — and applies it as a full replace. This is idempotent, does not require replaying expired push envelopes, and naturally handles the case where a false-positive `watch_and_block` has been cleared.

The state endpoint does not carry individual push signatures (which are per-event). It carries a signed state snapshot — the aggregator signs the full watchlist at a point in time, and the receiver verifies that signature before applying it. State-snapshot signatures have their own freshness window (e.g., 1 hour), regenerated periodically by the aggregator.

**Warning signs:**
- The catch-up path replays historical push envelopes, causing offline machines to reject all catch-up as stale.
- No state-snapshot endpoint on the aggregator.
- A machine that was offline does not attempt aggregator sync on reconnect — only the upstream catalog pull runs.

**Phase to address:**
First slice (v1.6.0): define whether catch-up is state-based or delta-based. A minimal first slice serves the full current watchlist on reconnect. Hardening band: efficient delta protocol.

---

### Pitfall 9: Destructive Actions Leaking Into a Push Envelope Despite the Compile-Time Guard

**What goes wrong:**
The compile-time `ActionHint` typed constant in `internal/corpus/action_hint.go` prevents well-typed Go sender code from constructing a `PushEnvelope` with `auto_purge` or any undefined action. But three leak paths bypass it:

1. The aggregator deserializes member-machine envelopes from JSON into a struct with `ActionHint string` (not `corpus.ActionHint`) — the type guard evaporates at the deserialization boundary and any string passes through.

2. A future contributor adds a new `ActionHint` constant (e.g., `ActionHintPurgeIfIsolated`) for a seemingly-safe use case without updating the receiver's string-equality allowlist. The type system allows it; the blast-radius invariant is violated.

3. The aggregator's operational tooling is written in Python or shell for convenience, bypassing the Go type system entirely.

**Why it happens:**
Compile-time guards are invisible at system boundaries. A contributor working in the aggregator may not know that `ActionHint` is a blast-radius invariant, not a naming convention.

**How to avoid:**
Receiver-side string-equality check as an independent layer:

- In the receive-side actuator, immediately after JSON deserialization: `if envelope.ActionHint != "watch_and_block" { reject with audit record, do not process }`. This is a string-equality check — not a type assertion — because envelopes arrive as bytes.
- The aggregator applies the same check to envelopes it receives FROM member machines before forwarding. The aggregator is a validation gate, not a relay.
- Document the `ActionHint` constant as a blast-radius invariant in both the `corpus` package README and the aggregator's code: "Adding a new ActionHint constant requires updating the receiver's string allowlist in <file>. The type system alone is not sufficient."
- Add a fuzz target for the receive-side envelope parser asserting that any JSON with `action_hint` not equal to `"watch_and_block"` is rejected and no filesystem mutation or Sentry call occurs.

**Warning signs:**
- The aggregator forwards member envelopes without validating `action_hint`.
- No fuzz target on the receive-side envelope parser.
- A new `ActionHint` constant is added in a PR without a corresponding receiver allowlist update.

**Phase to address:**
First slice (v1.6.0, mandatory). The fuzz target is a first-slice release gate (consistent with existing CLAUDE.md fuzz-gate pattern and PRD §4 MCP gateway fuzz-release-gate precedent).

---

### Pitfall 10: Over-claiming Time-to-Containment Against Broad Catalogs

**What goes wrong:**
"Beats pull-based catalogs on containment latency" is true within its scope (confirmed incident on an enrolled machine, aggregator running, receiving machines online and enrolled). It is not a general claim. Zero-day attacks against packages no enrolled machine has yet installed produce zero corpus entries. The push channel contributes nothing; the upstream catalog is the only defense. The org's corpus push latency advantage does not exist for threats no one in the fleet has seen first.

If the "real-time fleet containment" framing bleeds into documentation without the fine print, operators trust the push channel for threat coverage it does not provide.

**Why it happens:**
Speed comparisons are compelling and the scope qualifiers are easy to omit. The PRD §6 states the honest claim precisely: "The win is faster containment on confirmed signals across a known fleet." That precision must survive into every user-facing surface.

**How to avoid:**
Carry the PRD §6 honesty language verbatim into `docs/THREAT-MODEL.md` (new §15 for v1.6.0) and into CLI success messages. The corpus push success message should say "armed watchlist on enrolled machines for confirmed incident" — not "fleet protected against this threat." The threat model section must state explicitly: the push channel reduces containment latency for incidents already observed on an enrolled machine; it does not increase catalog coverage breadth or protect against incidents on non-enrolled machines.

**Warning signs:**
- CLI output says "fleet protected" on a successful push.
- Docs compare corpus push coverage breadth to OSV rather than comparing push latency to OSV's update latency for the same already-confirmed incident.
- `THREAT-MODEL.md` update omits the scope qualification.

**Phase to address:**
First slice (v1.6.0): the honesty language must be in the initial `THREAT-MODEL.md` §15 before the first public ship of this milestone. Not a hardening-band item.

---

### Pitfall 11: Self-Hosting Footguns — TLS, Auth, and Accidental Public Exposure

**What goes wrong:**
The aggregator is a network-accessible service by definition. The simplest path to running it is `http.ListenAndServe(":8080", mux)`. No TLS. No auth beyond a shared bearer token in a header. The aggregator is now reachable over plaintext HTTP from any machine that can route to it — the bearer token travels in cleartext, push envelopes are readable and injectable by a MITM, and a misconfigured cloud security group makes it public.

This is the existing gateway plaintext-HTTP residual from THREAT-MODEL §8 ("a deliberate `--allow-remote` bind is still plaintext HTTP, so the bearer token traverses the network in cleartext") — but the gateway has a loopback default. The aggregator has no loopback mode; it is always remote-facing by design. The footgun potential is higher.

**Why it happens:**
TLS for a self-hosted service requires certificate management, which operators perceive as complex. Self-signed certs plus `InsecureSkipVerify` on the client "make it work." The net effect is no TLS security.

**How to avoid:**
Require TLS from the first line of the aggregator:

- The aggregator refuses to start without a TLS configuration. No `--no-tls` or `--insecure` flag exists in any form.
- First-class ACME/Let's Encrypt support (`golang.org/x/crypto/acme/autocert`) for organizations with public-facing aggregators. For airgapped orgs, document the self-signed CA path with explicit instructions for pinning the cert fingerprint at enrollment.
- The member-machine client enforces certificate verification with no override. If the cert is self-signed, the cert fingerprint is pinned at the enrollment step (Pitfall 6) — the enrollment prompt shows both the key fingerprint AND the TLS cert fingerprint. A `--insecure` flag on the client does not exist.
- Auth: per-machine bearer tokens with short TTL, issued at enrollment and renewed on reconnect. Not a single shared org secret (leaked = all-machine push access, no per-machine revocation). Machine tokens are revokable individually if a machine is compromised.

**Warning signs:**
- The aggregator `start` command has a `--no-tls` flag.
- The client has an `--insecure` flag.
- Example config in docs uses `http://`.
- A single bearer token is shared across all enrolled machines.

**Phase to address:**
First slice (v1.6.0, mandatory). TLS and per-machine auth are not hardening-band items — they are the minimum viable security for a network-accessible push channel. Shipping a prototype without TLS "just for internal testing" sets an expectation that TLS is optional. The gateway plaintext-HTTP residual is already a known and documented gap; the aggregator must not repeat it.

---

## Technical Debt Patterns

| Shortcut | Immediate Benefit | Long-term Cost | When Acceptable |
|----------|-------------------|----------------|-----------------|
| Hardcode `Issuer: "local"` in `SignEnvelope` for first transport | Works for first integration test | Every v1.6.0 receiver must special-case `"local"` as an unverified issuer; creates a permanent exception path | Never carry into any shipped release; fix the issuer to the org aggregator identity before the first push leaves a lab |
| Single shared org bearer token for all machines | Easy enrollment | Leaked token grants all-machine push access; no per-machine revocation | Never for any deployed aggregator |
| Skip nonce-in-signing-input fix "until the receiver is ready" | Avoids `canonicalSigningInput` change and schema bump | First wire-up receiver is trivially replayable; fixing it after integration tests requires a schema bump and migration | Never — fix before writing a single line of transport code |
| `--no-tls` flag on aggregator "for internal pilots" | Fast iteration in lab | Sets operator expectation that TLS is optional; org will keep running without it in production | Never ship it in any form, not even gated behind `--experimental` |
| Org public key embedded at compile time (like `selfCatalogKeyHex`) | Simpler receiver code | Key rotation bricks all deployed binaries; emergency rotation requires a coordinated binary release across the fleet | Never — runtime-configurable from the start |
| Let aggregator forward member envelopes without validating `action_hint` | Simpler aggregator code | Aggregator becomes a forging relay; the compile-time type guard is bypassed at the system boundary | Never |
| Rate-limiting in the hardening band only | First slice ships faster | First push storm crashes the aggregator at the moment a real incident is occurring | Acceptable only if the bounded-worker-pool (Pitfall 7 first-slice item) is in place as a structural cap |

---

## Integration Gotchas

| Integration | Common Mistake | Correct Approach |
|-------------|----------------|------------------|
| `canonicalSigningInput` → receiver verification | Receiver verifies signature but not nonce or issued_at | All three must be checked: signature validity, nonce dedup, and freshness window |
| `source_count` in envelope → receive-side corroboration | Receiver trusts `confidence_tier` from the signed envelope | Receiver re-derives enforce/watch from `source_count` independently |
| Key enrollment → TOFU | Fetch and store key without displaying fingerprint | Display fingerprint, require typed confirmation, store in StateDir |
| Aggregator fan-out → N machines | Unbounded goroutine-per-machine | Bounded worker pool with per-machine send timeout |
| Offline reconnect → push channel | Replay expired push envelopes (rejected as stale) | Serve current org corpus STATE on reconnect (signed state snapshot) |

---

## Security Mistakes Specific to Signed Fleet Push

| Mistake | Risk | Prevention |
|---------|------|------------|
| Nonce not in canonical signing input | Any intercepted push is trivially replayable with fresh nonce + timestamp | Fix `canonicalSigningInput` before first transport wire-up |
| Aggregator private key committed or shared with test key | Full push-channel compromise by any repo reader — the exact beekeeper-self incident pattern | Test uses a generated-in-CI key, never committed; production key held only by the org admin, never in the repo |
| No receiver-side `action_hint` string check | Type guard invisible to network attackers and non-Go tooling; destructive actions injectable as JSON | String-equality check in receiver + fuzz gate as a release gate |
| Enrollment without fingerprint confirmation | TOFU MITM at enrollment = attacker trusted indefinitely | Mandatory fingerprint display + typed confirmation; no `--skip-verification` |
| TLS not required on aggregator | Bearer token and push content in cleartext; MITM injection possible | Refuse to start without TLS; no `--no-tls` flag |
| Org key embedded at compile time | Key rotation bricks all fleet machines simultaneously | Runtime-configurable key loaded from self-protected StateDir |
| `confidence_tier` trusted directly from envelope | Compromised aggregator escalates one-source pushes to enforce weight | Receiver re-derives from `source_count` |
| No send timeout per machine in fan-out | Slow/offline machine blocks the fan-out worker pool indefinitely | Per-machine timeout (30s) with skip-and-log |

---

## "Looks Done But Isn't" Checklist

- [ ] **Nonce in signing input:** `canonicalSigningInput` includes `Nonce` and `IssuedAt` — verify the signing test includes a case where the nonce changes with content unchanged and the signature differs.
- [ ] **Freshness window:** receiver checks `IssuedAt` against `[now - 15min, now + 5min]` — verify by injecting an envelope with `IssuedAt` 20 minutes in the past and asserting rejection.
- [ ] **Nonce dedup:** receiver maintains a TTL nonce store — verify by sending the same push twice and asserting the second is rejected as a duplicate nonce.
- [ ] **Receiver `action_hint` check:** string-equality check in receive-side actuator, independent of Go type system — verify by injecting `{"action_hint": "auto_purge"}` as raw JSON and asserting rejection + audit record.
- [ ] **Corroboration re-check:** receiver grants `enforce` weight only when `source_count >= 2` from the verified envelope — verify by sending `source_count: 1, confidence_tier: "enforce"` and asserting watch-weight behavior only.
- [ ] **Key separation:** aggregator test suite uses a DIFFERENT key from production — verify by checking that test key literal is NOT present in any non-test file.
- [ ] **Org key not compile-time embedded:** the enrolled org public key is loaded from `~/.beekeeper/config.json` at runtime — verify no hex literal org key constant exists in `*.go` files outside test fixtures.
- [ ] **TLS required:** aggregator exits with a clear error when no TLS configuration is provided — verify by starting without TLS config and asserting non-zero exit with an informative error.
- [ ] **Enrollment fingerprint:** `beekeeper corpus enroll` displays the key fingerprint and requires typed confirmation — verify no `--skip-verification` flag exists.
- [ ] **Fan-out idempotency:** sending the same push twice results in one actuator firing — verify by delivering two identical pushes and asserting single Sentry watch arming.
- [ ] **Offline catch-up:** a machine reconnecting after 24 hours receives the current org watchlist state, not a replay of expired envelopes — verify with an integration test that enforces `issued_at > freshness_window` on historical envelopes.
- [ ] **Purge not fleet-pushable:** aggregator HTTP mux has no endpoint that accepts or forwards a purge request — verify by checking handler registration for any path containing "purge".
- [ ] **Honesty language:** `docs/THREAT-MODEL.md` §15 contains the time-to-containment scope qualification matching PRD §6 — verify the strings "confirmed incident" and "enrolled" appear in the new section.
- [ ] **Aggregator fuzz target:** fuzz target exists for receive-side envelope parser; `action_hint` not equal to `"watch_and_block"` causes rejection — verify by running `go test -fuzz=FuzzEnvelopeParser` locally.

---

## Recovery Strategies

| Pitfall | Recovery Cost | Recovery Steps |
|---------|---------------|----------------|
| Nonce not in signing input — discovered after first pushes sent | MEDIUM | Bump `CorpusSchemaVersion`; re-sign any locally-signed envelopes; deploy updated receiver before re-enabling transport |
| Org aggregator private key exposed (committed, leaked) | HIGH | Generate new key; deploy new receiver binaries with new enrolled key; run grace-period overlap (old + new) if rotation protocol exists; revoke old key after all machines update |
| TLS disabled on a deployed aggregator | HIGH — depends on exposure | Enable TLS immediately; rotate any bearer tokens that may have been observed in cleartext; audit aggregator access logs for unexpected clients |
| `action_hint` other than `watch_and_block` found in corpus records | LOW if no transport yet | Delete affected records; add receiver-side string check + fuzz gate; audit aggregator push formatter |
| Enrollment MITM detected post-enrollment | HIGH | Re-enroll all affected machines with new key verification; rotate any tokens issued during the compromised enrollment window |
| Push storm crashes aggregator | MEDIUM | Restart aggregator; implement bounded worker pool before re-enabling fan-out; drain the pending-push queue with rate limiting |

---

## Pitfall-to-Phase Mapping

| Pitfall | First Slice (v1.6.0, mandatory) | Later in v1.1–1.9 Band |
|---------|--------------------------------|------------------------|
| 1. Fleet channel as attack surface | Typed `action_hint` check on receiver; corroboration re-check from `source_count` | Rate-limit circuit breaker on aggregator |
| 2. Nonce not in signing input | Fix `canonicalSigningInput`; add freshness window + nonce dedup on receiver | Server-issued challenge nonces (stronger anti-replay) |
| 3. Clock skew freshness asymmetry | Asymmetric window constants + `beekeeper diag` clock-skew diagnostic | NTP-sync enforcement tooling |
| 4. Compromised aggregator | Corroboration re-check from `source_count`; push-rate surfaced in diag | Multi-aggregator federation; anomaly detection |
| 5. Key rotation without bricking | Runtime-configurable key; test/prod key separation | Grace-period dual-key rotation; M-of-N signing |
| 6. TOFU enrollment MITM | Mandatory fingerprint display + typed confirmation; enrolled key in StateDir | Out-of-band key distribution channel |
| 7. Fan-out / push storm | Bounded worker pool; idempotent receiver | Exponential backoff; circuit breakers per machine |
| 8. Offline machine divergence | State-snapshot endpoint for catch-up on reconnect | Efficient delta protocol |
| 9. Destructive action leak | Receiver-side `action_hint` string check; fuzz gate as release gate | CI lint rule: new `ActionHint` constants require review |
| 10. Over-claiming time-to-containment | Honesty note in `THREAT-MODEL.md` §15 before first ship | Review at each release for scope creep |
| 11. Self-hosting TLS/auth footguns | TLS required (no `--no-tls`); per-machine token at enrollment | mTLS for airgapped orgs; token rotation automation |

---

## PRD §8 Cross-Reference

| PRD §8 Risk | Coverage in This Research | First-Slice Gate |
|-------------|--------------------------|------------------|
| "Push channel blast radius: a fleet-wide action channel is itself an attack surface" | Pitfall 1 (typed allowlist), Pitfall 4 (aggregator compromise), Pitfall 9 (action_hint leak at boundary) | All three mandatory in first slice |
| "watch_and_block as the only pushable action" | Pitfall 9 — compile-time guard alone is insufficient; receiver-side string check is the required second layer | First slice |
| "Corroboration before enforce weight" | Pitfall 4 — receiver must re-derive from `source_count`, not trust `confidence_tier` | First slice |
| "Signed and verified pushes" | Pitfall 2 (nonce-not-signed design flaw), Pitfall 3 (clock skew), Pitfall 5 (key rotation) | All three in first slice |
| "Purge kept local" | Pitfall 9 (boundary bypass), "Looks Done But Isn't" purge-endpoint check | First slice |
| (implied) Aggregator as new trust boundary | Pitfall 6 (TOFU enrollment), Pitfall 11 (TLS/auth) | Both mandatory in first slice |
| (implied) Fleet as fan-out amplifier | Pitfall 7 (push storm), Pitfall 8 (offline divergence) | First slice (bounded pool + state catch-up) |

---

## Self-Defense Phase Mapping (CLAUDE.md: "never defer")

| v1.6.0 Phase | Mandatory Self-Defense |
|--------------|------------------------|
| Aggregator scaffolding | Typed `action_hint` allowlist on aggregator push formatter; test/prod key separation; TLS-required startup gate; no `--no-tls` flag |
| Signing + transport wire-up | Fix `canonicalSigningInput` (nonce + issued_at in signing input); freshness window + nonce dedup on receiver; enrollment fingerprint confirmation; per-machine bearer tokens |
| Receive-side actuator | Receiver-side `action_hint` string-equality check; fuzz gate on envelope parser; corroboration re-check from `source_count`; idempotent delivery |
| Integration + E2E gate | Fan-out bounded worker pool; state-snapshot catch-up endpoint; `THREAT-MODEL.md` §15 honesty note committed before any public announcement of v1.6.0 features |

---

## Sources

- `internal/corpus/signer.go` — `canonicalSigningInput` omits nonce/issued_at; `SignEnvelope` issues nonce but does not include it in signed payload (verified by code inspection 2026-06-30)
- `internal/corpus/action_hint.go` — typed constant blast-radius guard (verified by code inspection 2026-06-30)
- `internal/corpus/types.go` — `PushEnvelope` and `SigningBlock` field definitions (verified 2026-06-30)
- `internal/catalog/selfkey.go` — key rotation commentary, ROTATION history, test/prod separation (verified 2026-06-30)
- `docs/THREAT-MODEL.md §6` — "Feed publication status and key rotation" (single-feed bricking lesson, private-half-committed incident)
- `docs/THREAT-MODEL.md §8` — "Gateway Remote-Bind Exposure" (plaintext HTTP residual — the TLS footgun pattern to not repeat for the aggregator)
- `docs/THREAT-MODEL.md §4` — Coordinated false-positive poisoning (applies at fleet blast radius when aggregator is the compromised source)
- `docs/THREAT-MODEL.md §14` — 2026-06-15 security remediation: "low-trust config layer relaxing a safety lever" and "boundary-less suffix/prefix match" recurring exploitation patterns
- `beekeeper-corpus-milestone-prd.md §8` — primary risk register ("highest-blast-radius component in the product")
- `beekeeper-corpus-milestone-prd.md §6` — v1.1-1.9 scope including honest time-to-containment claim
- `.planning/PROJECT.md` — v1.6.0 milestone scope, enforcement-stays-local invariants, blast-radius mandatory guards

---

*Pitfalls research for: signed fleet push containment + self-hosted aggregator (Beekeeper v1.6.0)*
*Researched: 2026-06-30*
