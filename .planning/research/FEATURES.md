# Feature Research

**Domain:** Team/enterprise self-hosted threat-intel aggregation + signed push containment for a local-first agent safety harness
**Milestone:** v1.6.0 "Corpus Flywheel / Team-Enterprise First Responder"
**Researched:** 2026-06-30
**Confidence:** HIGH (PRD §6 is authoritative; prior-art claims verified against MISP, STIX/TAXII 2.1, CrowdStrike/SentinelOne EDR, Sigstore/Rekor, Headscale/Tailscale, signed-webhook conventions)

---

## Scope Boundary

This file covers ONLY the NEW features introduced in v1.6.0. The following are already shipped and must NOT be re-specced here:

- Four-layer corpus schema + frozen push-envelope wire format (CorpusSchemaVersion 1.0) — Phase 22
- Append-only local corpus store + off-hot-path adjudication engine — Phase 23
- First Responder TUI quarantine card + confirmed-malicious → Sentry watch + local catalog overlay — Phase 24
- `auto_purge` compile-time exclusion from pushable envelope — Phase 22 (SCHEMA-02)
- `org_only` default scope tag on every record — Phase 22 (SCOPE-01)
- Ed25519 signer stub in push envelope (empty `signing` block) — Phase 23 (ENV-01..03)
- Local overlay for `beekeeper check` hot path — Post-audit quick task 260615-ky4

**What v1.6.0 is:** wiring the transport and the receive-side actuator onto the already-frozen schema. Not redesign.

---

## Prior-Art Survey

### MISP Push Synchronization

MISP (Malware Information Sharing Platform) is the clearest prior art for org-scoped threat-intel distribution. It supports three sync methods: push, pull, and cherry-pick between federated instances. Push operations apply `push_rules` filters — sharing groups with `distribution = 4` control which events flow to which servers. A sharing group explicitly lists servers and org members; sync only occurs if the remote server or its org is in the group. MISP's push is event-level, not attribute-level — the entire MISP Event object is pushed, not individual IOCs.

**Key patterns to adopt:** sharing-group–gated fan-out (maps to org enrollment); filter-before-send (push only `org_only` or `community_shareable` per scope tag); push is authenticated (API key per remote server). **Key patterns to NOT adopt:** MISP's PHP/MySQL architecture is heavyweight; MISP uses mutable event objects with version counters — Beekeeper is append-only.

**Confidence: HIGH** (MISP project docs, DeepWiki MISP/MISP server-synchronization)

### STIX/TAXII 2.1 Push Channels

TAXII 2.1 defines two primary services: Collections (request-response pull) and Channels (publisher-subscriber push). A TAXII server pushes data to consumers who subscribe to a channel; access to a channel can be restricted to authenticated clients. All transfer over HTTPS. TAXII does NOT define a connection protocol — it defers to WebSocket or SSE for the actual channel subscription. Rate limits and plan-based availability are common.

**Key patterns to adopt:** separate pull (Collections) and push (Channels) — Beekeeper already has pull (`beekeeper catalogs sync`); v1.6.0 adds push. Authenticated subscription per machine. **Key patterns to NOT adopt:** TAXII Channels require a persistent connection (WebSocket/SSE) — for first-slice, HTTP POST fan-out to enrolled machine endpoints is simpler and stateless; WebSocket/SSE is a later-band hardening.

**Confidence: HIGH** (OASIS TAXII v2.1 spec, Kraven Security STIX/TAXII guide, Cyware blog)

### EDR Fleet Console Push: CrowdStrike / SentinelOne

EDR fleet consoles push containment actions in two modes: human-initiated (operator clicks "contain" in the console, agent receives command via cloud channel) and automated (SOAR playbooks trigger containment on rule match). CrowdStrike Fusion SOAR can auto-contain OR require human approval, configured per policy. SentinelOne similarly supports auto-remediation rules. The canonical fleet-pushable action is **network containment** (full host isolation) — not package uninstall. Mean Time to Contain (MTTC) with automated playbooks drops from 22 minutes to 15 minutes in manual flows; automated SOAR achieves sub-second block (0.78s median block delay).

**Key patterns to adopt:** tiered action model — push only the minimal action (`watch_and_block`, not `auto_purge`); human approval gate for destructive actions. The 15-minute→seconds improvement of push over pull (catalog sync lag) is the quantitative basis for the time-to-containment claim. **Key patterns to NOT adopt:** full network host isolation (out of Beekeeper's scope — package-level, not host-level); vendor cloud aggregation.

**Confidence: HIGH** (CrowdStrike falconpy discussion #1380, Hexastrike blog on network containment, Blinkops how-to, Rapid7 MTTC fundamentals, Deepwatch threat containment)

### Sigstore/Rekor Transparency Log

Rekor is an append-only Merkle transparency log for signed software artifacts. Each signing event creates an entry containing (artifact hash, public key, signature); entries are immutable once appended; the log is periodically checkpointed with a signed Merkle tree. Verification = query for inclusion proof. Rekor v2 is GA (simpler to maintain). The key property: any third party can cryptographically verify a log entry without trusting the submitter.

**Key patterns to adopt:** append-only log semantics (Beekeeper's corpus is already append-only); per-push signed entry with hash + public key + signature; inclusion proof as the verification primitive for the aggregator's push log. **Not in first slice:** full Merkle log with inclusion proofs is hardening-band work. First slice: per-push Ed25519 signature + `issued_at` + `nonce` (the already-defined signing block). The transparency log as an audit trail for the aggregator is a later-band feature.

**Confidence: HIGH** (Sigstore docs, Chainguard Rekor introduction, alphasec immutable transparency log blog, Rekor v2 GA blog post, OpenSSF blog on catching malicious packages)

### Tailscale/Headscale Self-Hosted Coordination

Headscale is the open-source self-hosted implementation of the Tailscale control server. The coordination server distributes WireGuard public keys and IP assignments to enrolled nodes; actual traffic flows P2P between nodes (the server is not a traffic relay). Enrollment uses Pre-Authkeys for automated device join without manual approval per device. Node identity = WireGuard public key (or host identity certificate in Fleet MDM's model). The coordination server is stateless per-request for key distribution; stateful only for node registration.

**Key patterns to adopt:** pre-authkey enrollment (maps to org enrollment token); machine identity = asymmetric key pair (Ed25519, already in stdlib); aggregator is a lightweight key-distribution coordinator, not a traffic relay. The coordination-server mental model (lightweight, key-exchange-focused, stateless per-request for lookups) is the right frame for the Beekeeper org aggregator. **Key patterns to NOT adopt:** WireGuard itself (Beekeeper does not need a full VPN layer — push over existing HTTPS is sufficient).

**Confidence: HIGH** (juanfont/headscale GitHub, Headscale deployment guide, self-host setup blog, FleetDM enrollment docs)

### Signed Webhook Delivery (HMAC + Timestamp + Nonce)

HMAC webhook signatures are the standard push security primitive: the sender computes HMAC-SHA256 over the raw request body using a shared secret, encodes it in hex/base64, and includes it as a header. The receiver recomputes and compares in constant time. HMAC alone does not prevent replay attacks. Standard defense: bind the signature to a monotonic `issued_at` timestamp, reject requests outside a configurable window (typically 5 minutes), and track a one-time `nonce` to reject duplicates within the window. 65% of webhook implementations studied use HMAC-SHA256.

**Key patterns to adopt directly:** Beekeeper's push envelope already has `signing.issued_at` and `signing.nonce` fields (defined in Phase 22). The HMAC/HMAC-or-asymmetric decision: since Beekeeper already has Ed25519 keys in stdlib (used for the corpus HMAC fingerprints), use Ed25519 signatures over the serialized push envelope rather than HMAC-SHA256 — asymmetric signatures allow any enrolled machine to verify without sharing the aggregator's private key. Nonce tracking: the receiving machine tracks seen nonces within a configurable window (5-minute default). Timestamp validation: reject pushes with `issued_at` outside the window. Constant-time comparison.

**Confidence: HIGH** (Hooklistener webhook security fundamentals, Hooque webhook security best practices, Hookdeck webhook security vulnerabilities guide, GitGuardian HMAC secrets)

---

## Feature Landscape

### Table Stakes (Users Expect These)

Any org fleet-intel distribution system requires these. Missing any = the distribution system is incomplete or insecure.

| Feature | Why Expected | Complexity | Notes | Depends On (v1.4.0 shipped) |
|---------|--------------|------------|-------|-----------------------------|
| Self-hosted org aggregator endpoint | Every fleet threat-intel system (MISP, TAXII, EDR console) has a central aggregation point. Without it, there is no org-scoped distribution. | MEDIUM | HTTP server receiving signed push envelopes from org machines; builds org-scoped corpus. No maintained cloud on Beekeeper's side — org runs it. Stateless per-request for push receipt; stateful for enrolled-machine registry. | Frozen push-envelope wire format (Phase 22); append-only corpus store (Phase 23) |
| Machine-to-aggregator signed push of confirmed-malicious records | A confirmed incident is only useful fleet-wide if it can be transmitted to the aggregator. Signing is expected — unauthenticated push is a trivial forgery vector. | MEDIUM | Uses existing Ed25519 signer stub from Phase 23 (`ENV-01`). First population of the `signing` block (`issuer`, `signature`, `issued_at`, `nonce`). Only `watch_and_block` push envelopes are transmitted — `auto_purge` compile-time exclusion already in place. | Ed25519 signer stub (Phase 23, ENV-01); `auto_purge` compile-time guard (Phase 22, SCHEMA-02) |
| Aggregator fan-out: sign and deliver push envelope to all enrolled machines | A single incident should propagate to all opted-in machines. Fan-out is the core value of push over pull. | MEDIUM | For first slice: HTTP POST to each enrolled machine's registered endpoint. Signing uses aggregator's own Ed25519 key (different from submitting machine's key — aggregator re-signs). Later band: WebSocket/SSE for persistent channel. | Enrolled machine registry (new in v1.6.0) |
| Per-push signature verification on the receiving machine | A machine must be able to prove a push came from the org aggregator and that a compromised relay cannot forge actions. Standard security expectation for any authenticated push channel. | LOW | Ed25519 verify against aggregator's registered public key. Timestamp window check (5-minute default, configurable). Nonce deduplication with a bounded window store (LRU or TTL map). Constant-time comparison. | Ed25519 primitives (stdlib, already used); `signing` block fields already defined (Phase 22) |
| Receive-side scoped Bumblebee/Pollen scan on `watch_and_block` push | The receiving machine must independently verify the threat is present before arming the response. Accepting a push verdict at face value without local verification would allow a compromised aggregator to arm responses against packages not actually installed on the machine. | MEDIUM | Scoped scan: only the specific `package_or_extension_id` + `version` from the push envelope's `signature` block. Not a full catalog sync. Uses `internal/scan` subprocess seam (`runPollenFn`/`lookPollenFn`). | `internal/scan` Pollen seam (shipped Phase 4 / v1.1.0 Pollen); push-envelope `signature.package_or_extension_id` + `version` fields (Phase 22) |
| Sentry watch elevation on verified push hit | When a scoped scan hits after a verified push, Sentry should raise watch on the process tree associated with the matched package. This is what PRD §6 specifies and what EDR consoles do with confirmed IOCs. | LOW | Reuses existing Sentry watch directive from First Responder corpus binding (Phase 24, FRB-02). Triggered by push-path instead of local adjudication. No new Sentry rule required — reuse the detection-only watch elevation already wired. | First Responder corpus binding Sentry watch (Phase 24, FRB-02) |
| Block agent from pulling the pushed version | The `watch_and_block` action includes blocking the agent (via hook handler) from pulling that specific package version. This closes the window between push receipt and catalog sync for the affected version. | MEDIUM | Adds the pushed package+version to the local catalog overlay (`AddLocalOverlayEntry` from Phase 24-01) with `verdict: block`. The hook handler already reads the overlay (`NewMultiIndexWithOverlay`, wired in quick task 260615-ky4). | Local catalog overlay + `NewMultiIndexWithOverlay` (Phase 24, FRB-01; quick task 260615-ky4) |
| First Responder team quarantine card arm on push hit | When a scoped scan hits, the TUI First Responder card must arm for the affected package, showing it as a team-level (not just local) incident. Expected by any system that has a dashboard. | LOW | Reuses `internal/tui` First Responder card arm from Phase 24 (FRB-01..05). Triggered by push-path. Distinguish team-sourced arms from local arms in card display (label or provenance field). | First Responder corpus binding (Phase 24, FRB-01..05) |
| warn(1 source) vs enforce(2+ sources) gating on the push path | Users expect the same corroboration semantics on the push path as on the local path. A single machine's unverified signal should not be enough to trigger enforcement fleet-wide. This is the "2FA for threat intel" principle Beekeeper already applies locally. | LOW | Push envelope already carries `confidence_tier: watch` (1 source) or `enforce` (2+ sources) and `source_count`. Receiving machine applies the same gating: `watch` → arm First Responder card + Sentry watch only; `enforce` → additionally block the version pull. Even `enforce` never triggers auto-purge. | `confidence_tier` + `source_count` in push envelope (Phase 22, SCHEMA-01); corroboration engine (shipped v1.2.0) |
| Offline pull-sync fallback | A machine without a push channel must remain fully protective. Users expect the existing pull-based `beekeeper catalogs sync` to continue working unchanged if no aggregator is reachable or configured. | LOW | No code change required — the push channel is additive. Existing `beekeeper catalogs sync` pull behavior is the fallback. Document the fallback behavior. The enforcement-stays-local invariant already ensures offline operation. | Existing `beekeeper catalogs sync` (shipped Phase 1) |
| Fleet enrollment: opt-in machine identity + org association | Machines must opt in to org push distribution. An unenrolled machine cannot receive or send org pushes. Users expect enrollment to be explicit (not implicit). | MEDIUM | Minimal enrollment: `beekeeper fleet enroll --aggregator <url> --token <pre-authkey>`. Machine generates an Ed25519 key pair if not present; registers public key + machine ID with the aggregator via the enrollment token. Aggregator issues a machine enrollment certificate (or just records the public key). Token is a one-time pre-authkey (Headscale/FleetDM pattern). | New in v1.6.0; uses Ed25519 primitives (stdlib) |

### Differentiators (Competitive Advantage)

Features that make Beekeeper's approach distinct from MISP, TAXII, and EDR-vendor consoles, and that reinforce the local-first philosophy.

| Feature | Value Proposition | Complexity | Notes | Depends On |
|---------|-------------------|------------|-------|------------|
| No maintained cloud on Beekeeper's side — org runs the aggregator | MISP is self-hosted but complex (PHP/MySQL). TAXII services are often hosted by vendors. CrowdStrike/SentinelOne use vendor clouds. Beekeeper provides the aggregator binary; orgs run it. No data leaves the org to a Beekeeper-managed server. | LOW (concept); MEDIUM (packaging) | Aggregator ships as a subcommand of the same `beekeeper` binary (`beekeeper aggregator serve`). No additional infra to operate. Enforcement stays local even when the aggregator is unreachable. | Single static binary architecture (v1.0.0) |
| Compile-time `auto_purge` exclusion from any pushable envelope | CrowdStrike/SentinelOne support full network isolation as a pushable action. Beekeeper's compile-time guard means the binary itself cannot be instructed to push destructive actions. A compromised aggregator cannot cause remote package removal even if it tries. | LOW (already done) | `auto_purge` is unrepresentable in `PushEnvelope` — this is a compile-time invariant from Phase 22, SCHEMA-02. v1.6.0 just relies on it; no new work. | SCHEMA-02 (Phase 22) |
| Corroboration gate before enforce weight — even on push path | EDR consoles often act on single-source verdicts. Beekeeper requires `source_count >= 2` before a push carries `enforce` weight — the same 2FA principle applied to the fleet distribution layer, not just the local layer. | LOW | Enforced by the receiving machine checking `confidence_tier` on the push envelope. A push arriving with `confidence_tier: watch` cannot be used to block a version pull — only to arm Sentry watch + First Responder card. | `confidence_tier` + corroboration engine (shipped v1.2.0) |
| Receive-side independent verification (scoped scan) before arming response | Most EDR consoles push a verdict that the endpoint accepts without re-verifying. Beekeeper's receive side runs a scoped Bumblebee/Pollen scan to independently confirm the threat is present before arming the response. Defense-in-depth: even a legitimately-signed push does not arm the response if the package is not installed. | MEDIUM | Scoped scan is focused (one package+version), so latency is minimal. Avoids false-positive quarantine cards on machines where the threat is not present. | `internal/scan` Pollen seam |
| First population of the `signing` envelope block (issuer / signature / issued_at / nonce) | The schema was frozen with the `signing` block in v1.4.0 specifically to make v1.6.0 transport wiring, not redesign. No other agent-safety tool in the space ships a signed corpus push wire format before building the transport. | MEDIUM | Ed25519 signatures (stdlib `crypto/ed25519`). `issued_at` RFC3339. `nonce` UUID v4 (16 bytes, random). The signing block is now populated for the first time; v1.4.0 emitted it empty. | Ed25519 signer stub (Phase 23, ENV-01); `signing` block (Phase 22, SCHEMA-02) |
| Nonce + timestamp replay protection on receive side | Standard webhook security best practice (HMAC + timestamp + nonce), applied to Ed25519-signed push envelopes. Most MISP push and TAXII implementations rely on TLS alone for replay protection. Beekeeper adds a bounded nonce store + 5-minute timestamp window as a second layer. | LOW | LRU or TTL-bounded nonce store in the receive-side aggregator client. Window configurable (default 5 minutes). Constant-time Ed25519 verify. | `signing.nonce` + `signing.issued_at` (Phase 22) |
| Push-beats-pull time-to-containment — stated honestly per PRD §8 | For confirmed incidents within the opted-in fleet, a push channel closes the catalog lag gap (1h+ for pull-based `catalogs sync`). EDR automation literature confirms sub-second automated containment vs. 15-22 minutes for manual triage. The honest statement: this beats pull-based catalogs on containment latency FOR CONFIRMED INCIDENTS WITHIN THE OPTED-IN FLEET. It does not make Beekeeper a broader or more authoritative catalog than OSV or Bumblebee. | N/A (claim, not a feature) | Must appear in docs + threat model. The "push beats pull" win is on catalog lag, not on detection breadth. Quantify: pull lag ≥1h (catalog sync interval); push lag = network RTT + scoped scan time (~seconds). PRD §8 is explicit. | Existing `beekeeper catalogs sync` pull behavior; new push channel |
| `scope: org_only` preserved through push — no cross-org leakage | Records pushed within an org never automatically promote to `community_shareable`. An enrolled machine in Org A cannot accidentally receive pushes from Org B's aggregator. | LOW | Scope tag on every push envelope (`org_only` default from Phase 22, SCOPE-01). Aggregator enforces: only enrolled machines in the same org receive pushes. Community sharing (v2.0) requires explicit promotion + anonymization. | SCOPE-01 (Phase 22) |
| Local catalog overlay wiring for MCP gateway + scan + watch surfaces | The `beekeeper check` hot path was wired to the local overlay in quick task 260615-ky4. The MCP gateway, `beekeeper scan`, and `beekeeper watch` surfaces still use `NewMultiIndex` (no overlay). Completing this wiring means a push-driven overlay entry is enforced across ALL surfaces, not just the hook. | MEDIUM | Carried forward from v1.4.0 milestone. This is the completion of FRB-05's fix across the full surface set. | `NewMultiIndexWithOverlay` (Phase 24, FRB-01); quick task 260615-ky4 |

### Anti-Features (Deliberately NOT Building These)

| Anti-Feature | Why It Seems Good | Why It Is Problematic | Scope of Exclusion | Alternative |
|--------------|-------------------|-----------------------|--------------------|-------------|
| `auto_purge` as a fleet-pushable action | "If a package is confirmed malicious, shouldn't we remove it everywhere?" | A fleet-wide destructive action via a remote channel is itself an attack surface. A compromised aggregator, a poisoned push, or a single incorrect adjudication could silently destroy developer environments across the org. No recovery path without manual restore. | ALL versions — never. Compile-time guard already in place from Phase 22 (SCHEMA-02). | `watch_and_block` is the pushable action. Purge stays human/org-policy gated locally, never fleet-pushable. |
| Full network isolation / host quarantine as a pushable action | "CrowdStrike can fully contain a host from the console; why can't Beekeeper?" | Beekeeper's scope is package and extension containment within the coding agent's reach. Full host network isolation would prevent the developer from working at all. Beekeeper is a complement to EDR, not a replacement. | ALL versions. | `watch_and_block` blocks the agent from pulling the specific version and arms Sentry watch. If full host isolation is needed, the org's EDR handles it. |
| Becoming a maintained vendor cloud | "A shared Beekeeper-run aggregator would simplify deployment." | Running a shared aggregator means Beekeeper holds corpus data from org machines — a privacy and trust responsibility the project is not equipped to take on in the v1.x band. Creates a cloud dependency that contradicts the local-first promise. | v1.x band entirely. | Org runs its own aggregator using `beekeeper aggregator serve`. v2.0 community feed is the eventual shared path, with explicit anonymization gate. |
| Becoming a broad public threat-intel catalog | "We should compete with OSV/Bumblebee on catalog breadth." | Beekeeper's value is the outcome layer (confirmed ground truth from live incidents), not catalog breadth. Building a broad catalog requires manual threat intelligence research, not engineering. Competing on breadth is a resource trap. | ALL versions. | Consume Bumblebee, OSV, Socket, Pollen as upstream catalog sources. Contribute confirmed outcomes BACK to upstream (via community sharing in v2.0) rather than building a parallel catalog. |
| Automatic `community_shareable` promotion on push | "Confirmed malicious signals should go to the community immediately." | `community_shareable` records may contain re-identifiable behavior signatures or IOC patterns. Promotion without an anonymization step is a privacy violation. The org may not want to share intelligence about the packages their agents are using. | v1.6.0 and v1.x band. | `org_only` is the push-path default. Explicit promotion to `community_shareable` requires the anonymization pipeline (v2.0 gate). |
| Unauthenticated push channel | "For internal networks, authentication adds friction." | An unauthenticated push channel means any internal network participant can forge containment signals. A malicious developer could arm First Responder cards against legitimate packages across the org. | ALL versions. | Ed25519 per-push signatures + enrolled machine registry + nonce/timestamp window. |
| Push channel that bypasses corroboration gate | "We know the source is trusted; skip the 2-source check." | The corroboration gate is the "2FA for threat intel" principle that protects against a single compromised source — including a compromised org machine that is part of the fleet. A push from one machine alone should never trigger `enforce` weight. | ALL versions. | `confidence_tier: watch` for 1-source pushes; `enforce` requires `source_count >= 2`. The receiving machine enforces this independently of the aggregator's claim. |
| Agent-mediated push relay | "The coding agent could relay push signals between machines." | The entity being supervised (the coding agent) must never be in the push communication path. A compromised agent could intercept, forge, or suppress push signals. | ALL versions. | Push channel is direct: machine → aggregator → enrolled machines. Out-of-band from the agent's tool-call path. |
| Full authenticated pub/sub with persistent WebSocket/SSE in first slice | "Real-time push requires a persistent channel." | Persistent channels add operational complexity (connection management, reconnection logic, keepalives) before the basic push semantics are proven. First slice uses stateless HTTP POST fan-out. | First slice only. Later-band feature. | HTTP POST fan-out to enrolled machine endpoints. Each enrolled machine registers a callback URL (or polls the aggregator on a short interval). WebSocket/SSE is a later-band hardening. |
| Aggregator as a Merkle transparency log (Rekor-style) with inclusion proofs | "Every push should have a Rekor-style inclusion proof for auditability." | Full Merkle log with inclusion proofs is operationally complex and is a hardening-band feature. First slice needs only per-push Ed25519 signatures + nonce + timestamp. | First slice only. Later-band feature. | First-slice signing block: Ed25519 sig + issued_at + nonce. Merkle log is a later hardening feature for the aggregator's push log audit trail. |
| Multi-org aggregator with org-isolation in first slice | "Run one aggregator for multiple orgs." | Multi-tenancy adds access control complexity (org A must not see org B's pushes). First slice: single-org, single-aggregator. | First slice only. Later-band feature. | One aggregator per org in first slice. Multi-org isolation in the hardening band. |

---

## Feature Dependencies

```
[Org aggregator endpoint]
    └──required-by──> [Machine-to-aggregator signed push]
    └──required-by──> [Aggregator fan-out to enrolled machines]
    └──required-by──> [Fleet enrollment]
    └──depends-on──> [Frozen push-envelope wire format (Phase 22, SCHEMA-01..06)]

[Fleet enrollment (beekeeper fleet enroll)]
    └──produces──> [Machine Ed25519 key pair + registered public key in aggregator]
    └──produces──> [Enrolled machine registry in aggregator]
    └──required-by──> [Machine-to-aggregator signed push — must be enrolled first]
    └──required-by──> [Aggregator fan-out — must know enrolled endpoints]
    └──required-by──> [Per-push signature verification — must have aggregator public key]

[Machine-to-aggregator signed push]
    └──depends-on──> [Ed25519 signer stub — Phase 23, ENV-01]
    └──depends-on──> [Confirmed-malicious adjudication — Phase 23, ADJ-01..07]
    └──populates-first──> [signing.issuer, signing.signature, signing.issued_at, signing.nonce]
    └──constraint──> [watch_and_block only — compile-time guard Phase 22, SCHEMA-02]

[Aggregator fan-out]
    └──depends-on──> [Enrolled machine registry]
    └──signs-with──> [Aggregator Ed25519 private key (distinct from submitting machine key)]
    └──delivers-to──> [Each enrolled machine's registered callback endpoint]

[Per-push signature verification on receive side]
    └──depends-on──> [Aggregator public key (distributed at enrollment)]
    └──depends-on──> [signing.issued_at — timestamp window check]
    └──depends-on──> [signing.nonce — bounded nonce store (LRU/TTL)]
    └──NOT-in──> [internal/policy — pure function library invariant]

[Receive-side scoped Bumblebee/Pollen scan]
    └──depends-on──> [Per-push signature verification — must pass before scan]
    └──depends-on──> [internal/scan Pollen seam — runPollenFn/lookPollenFn]
    └──uses──> [push_envelope.signature.package_or_extension_id + version]
    └──guards──> [Sentry watch elevation + version block + First Responder arm]

[Sentry watch elevation on push hit]
    └──depends-on──> [Receive-side scoped scan — hit required]
    └──depends-on──> [confidence_tier in push envelope — watch weight arms this]
    └──reuses──> [Sentry watch directive from Phase 24, FRB-02]
    └──NOT-new-rule──> [Reuses existing detection-only watch elevation]

[Block agent from pulling pushed version]
    └──depends-on──> [Receive-side scoped scan — hit required]
    └──depends-on──> [confidence_tier: enforce (2+ sources) required for block]
    └──uses──> [AddLocalOverlayEntry — Phase 24, FRB-01]
    └──enforced-by──> [NewMultiIndexWithOverlay in beekeeper check — quick task 260615-ky4]
    └──NOT-yet-in──> [MCP gateway / beekeeper scan / beekeeper watch — deferred overlay wiring]

[First Responder team quarantine card arm on push hit]
    └──depends-on──> [Receive-side scoped scan — hit required]
    └──depends-on──> [confidence_tier: watch OR enforce (both arm the card)]
    └──reuses──> [internal/tui First Responder card arm — Phase 24, FRB-01..05]
    └──NEW──> [Team provenance label on card (distinguishes push-sourced from local adjudication)]

[warn vs enforce gating on push path]
    └──depends-on──> [confidence_tier + source_count in push envelope — Phase 22]
    └──enforced-by──> [Receiving machine, not aggregator]
    └──watch-weight──> [arm Sentry watch + First Responder card; NO version block]
    └──enforce-weight──> [arm Sentry watch + First Responder card + block version pull]
    └──NEVER──> [auto-purge, at any weight]

[Offline pull-sync fallback]
    └──depends-on──> [Existing beekeeper catalogs sync — Phase 1, shipped]
    └──NO-new-code──> [additive layer; fallback is existing behavior]

[Local catalog overlay wiring for MCP gateway + scan + watch]
    └──depends-on──> [NewMultiIndexWithOverlay — Phase 24, FRB-01]
    └──carried-from──> [v1.4.0 milestone — overlay written but not read by gateway/scan/watch]
    └──completes──> [FRB-05 fix for the gateway/scan/watch surfaces]
```

### Key Dependency Notes

- **Enrollment must precede any push.** An unenrolled machine cannot receive or send org pushes. The aggregator's enrolled-machine registry is the gating primitive.
- **Aggregator re-signs the push.** The submitting machine signs the push envelope with its own key. The aggregator re-signs before fan-out with the aggregator's own key. Receiving machines verify against the aggregator's public key (not the submitting machine's). This means enrolled machines need the aggregator's public key, not every other machine's key.
- **Scoped scan must precede arming.** Signature verification → scoped scan → (if hit) arm response. The scan is not optional — it prevents false-positive card arms on machines where the threat is not present.
- **Overlay wiring for MCP gateway / scan / watch is a carry-forward.** The `beekeeper check` hot path is already wired (quick task 260615-ky4). The other surfaces still use `NewMultiIndex`. Completing the wiring is part of v1.6.0's scope per the milestone description.
- **`confidence_tier: watch` only arms detection; `enforce` also blocks.** The receiving machine enforces this regardless of what the aggregator says the tier is — the local machine re-checks `source_count` in the envelope.
- **`internal/policy` stays pure.** All push-path logic (verification, scan trigger, overlay write, card arm) lives in adapter layers (`internal/corpus`, `internal/fleet`, or similar). The pure function libraries (`internal/policy`, `internal/pkgparse`, `internal/nudge`) are I/O-free invariant.

---

## MVP Definition (First Slice vs. Later Band)

### FIRST SLICE — Minimal End-to-End Fleet Containment Loop Across Two Machines

The goal of first slice is to prove the containment loop works across at least two machines: one machine confirms an incident → pushes to aggregator → aggregator fans out to the second machine → second machine verifies, scans, and arms the response. All blast-radius guards active.

- [x] **Frozen push-envelope wire format** — already done (Phase 22). No new work.
- [ ] **Fleet enrollment subcommand** — `beekeeper fleet enroll --aggregator <url> --token <pre-authkey>`. Generates Ed25519 key pair, registers with aggregator. LOW to MEDIUM complexity.
- [ ] **Org aggregator server** — `beekeeper aggregator serve`. Minimal HTTP server: enrollment endpoint, push-receive endpoint, fan-out to enrolled machines. Stateful only for the enrolled-machine registry (JSON file or embedded KV). MEDIUM complexity.
- [ ] **Machine-to-aggregator signed push on confirmed-malicious adjudication** — triggered by the adjudication engine (Phase 23, `RunAdjudicationBatch`). Populates `signing` block for the first time. MEDIUM complexity.
- [ ] **Per-push signature verification on receive side** — Ed25519 verify + 5-minute timestamp window + bounded nonce store. LOW complexity.
- [ ] **Receive-side scoped Bumblebee/Pollen scan** — on verified `watch_and_block` push, run `runPollenFn` scoped to the pushed package+version. MEDIUM complexity.
- [ ] **Sentry watch elevation on scan hit** — reuse existing watch directive from Phase 24 (FRB-02). LOW complexity.
- [ ] **Block agent from pulling pushed version** — `AddLocalOverlayEntry` with `verdict: block` for the pushed package+version. LOW complexity (overlay already wired to `beekeeper check`).
- [ ] **First Responder card arm on scan hit** — reuse Phase 24 (FRB-01..05) arm path. Add provenance label ("team push" vs "local adjudication"). LOW complexity.
- [ ] **warn vs enforce gating on push path** — enforced by receiving machine checking `confidence_tier`. LOW complexity (reading existing envelope field).
- [ ] **Offline pull-sync fallback documented** — no code change; document behavior when aggregator unreachable. NONE.
- [ ] **Local catalog overlay wiring for MCP gateway + scan + watch** — complete the carry-forward from v1.4.0 (FRB-05 for the remaining surfaces). MEDIUM complexity.

### LATER IN THE v1.1-1.9 HARDENING BAND

Features that iterate on the first-slice foundation. Do NOT attempt in first slice.

- [ ] **Aggregator rate limiting** — per-machine push rate limits to prevent corpus flooding. Needs measurement before calibration.
- [ ] **Poisoned-signature resistance** — multiple-verifier approach: require N-of-M enrolled machines to have confirmed the same behavior hash before the aggregator fans it out at enforce weight. Reduces blast radius from a single compromised machine.
- [ ] **Persistent WebSocket/SSE push channel** — replace HTTP POST polling / on-demand push with a persistent channel for sub-second delivery. Increases real-time capability.
- [ ] **Aggregator Merkle transparency log** — Rekor-style append-only log of every push issued by the aggregator. Enables external audit of what was pushed and when.
- [ ] **Push delivery acknowledgment and retry** — reliable delivery with at-least-once semantics. Currently fire-and-forget for first slice.
- [ ] **Machine identity certificate rotation** — Ed25519 key rotation for enrolled machines without re-enrollment.
- [ ] **Multi-org aggregator isolation** — one aggregator binary serving multiple orgs with strict cross-org isolation.
- [ ] **Aggregator monitoring / alerting** — metrics and health endpoint for the org aggregator.
- [ ] **Push log aggregation in TUI** — show aggregator push history in the Bubble Tea dashboard.
- [ ] **`community_shareable` anonymization pipeline** — promote `org_only` records to `community_shareable` with stripping of victim identity (fleet_node_id, repo_fingerprint, raw traces). Gate for v2.0 community feed.

### v2.0 FUTURE (Community Shared Corpus Feed)

- [ ] **Maintained community host** — Beekeeper runs the community ingestion and fan-out endpoint.
- [ ] **Community catalog as a pull source** — alongside Bumblebee/OSV/Socket/Pollen in `beekeeper catalogs sync`.
- [ ] **Community push fan-out** — `watch_and_block` constraint + corroboration gate + signed + verified to opted-in machines.
- [ ] **Abuse resistance** — signed pushes, rate limiting, poisoning resistance. The community host is a remote-influence channel into stranger machines — the highest blast-radius component in the product.

---

## Feature Prioritization Matrix

| Feature | Value | Cost | First-Slice | Category |
|---------|-------|------|-------------|----------|
| Fleet enrollment (`beekeeper fleet enroll`) | HIGH | MEDIUM | P1 | Table Stakes |
| Org aggregator server (`beekeeper aggregator serve`) | HIGH | MEDIUM | P1 | Table Stakes |
| Machine-to-aggregator signed push | HIGH | MEDIUM | P1 | Table Stakes |
| Per-push Ed25519 signature verification (receive side) | CRITICAL (safety) | LOW | P1 | Table Stakes |
| Nonce + timestamp replay protection | CRITICAL (safety) | LOW | P1 | Table Stakes |
| Receive-side scoped Bumblebee/Pollen scan | HIGH | MEDIUM | P1 | Table Stakes |
| Block agent from pulling pushed version | HIGH | LOW | P1 | Table Stakes |
| Sentry watch elevation on push hit | HIGH | LOW | P1 | Table Stakes |
| First Responder card arm on push hit | HIGH | LOW | P1 | Table Stakes |
| warn vs enforce gating on push path | CRITICAL (safety) | LOW | P1 | Table Stakes |
| Local catalog overlay wiring for MCP gateway / scan / watch | HIGH | MEDIUM | P1 | Differentiator (carry-forward) |
| No-maintained-cloud packaging of aggregator | HIGH | LOW | P1 | Differentiator |
| Receive-side independent scoped scan (defense-in-depth) | HIGH | MEDIUM | P1 | Differentiator |
| Aggregator rate limiting | MEDIUM | MEDIUM | NO — later band | Hardening |
| Poisoned-signature resistance (N-of-M verifiers) | HIGH | HIGH | NO — later band | Hardening |
| Persistent WebSocket/SSE channel | MEDIUM | HIGH | NO — later band | Hardening |
| Merkle transparency log for push audit | MEDIUM | HIGH | NO — later band | Hardening |
| Push delivery retry / acknowledgment | MEDIUM | MEDIUM | NO — later band | Hardening |
| Community anonymization pipeline | HIGH | HIGH | NO — v2.0 | Future |
| Community shared corpus feed | HIGH | VERY HIGH | NO — v2.0 | Future |

**Priority key:**
- P1: Required for first slice (minimal two-machine containment loop proof)
- Later band: v1.1–1.9 hardening; do NOT rush into first slice
- v2.0: Community feed; requires maintained infrastructure

---

## Time-to-Containment Claim: Honest Statement

Per PRD §8, the "push beats pull" claim must be stated precisely:

**What is true:** Push-based containment closes the catalog sync lag gap. Pull-based `beekeeper catalogs sync` runs on a configurable interval (default 1h). Push channel delivers within seconds (network RTT + scoped scan time). EDR automation literature confirms automated containment achieves sub-second block delay (0.78s median) vs. manual triage at 15-22 minutes. For confirmed incidents within the opted-in fleet, push materially reduces time-to-containment compared to waiting for the next catalog pull.

**What is NOT true:** Push does not make Beekeeper a broader or more authoritative catalog than OSV, Bumblebee, or Socket. The win is faster containment on confirmed signals across a known opted-in fleet — not broader detection coverage.

**Docs must say:** "For a confirmed incident on one opted-in machine, push containment reaches other enrolled machines within seconds rather than waiting for the next catalog sync (default 1h). This is not a claim to broader catalog coverage than Bumblebee/OSV — it is faster propagation of org-confirmed signals within a known fleet."

---

## Sources

- PRD: `beekeeper-corpus-milestone-prd.md` §6, §7, §8 — authoritative scope for v1.6.0; HIGH confidence
- MISP server synchronization: https://deepwiki.com/MISP/MISP/4.1-server-synchronization — push/pull/cherry-pick sync, sharing groups, distribution=4 gating; HIGH confidence (official MISP docs)
- MISP sharing groups: https://www.gomisp.com/post/distribution-sharing-groups-in-misp — sharing group membership and sync filter behavior; HIGH confidence
- TAXII 2.1 spec: https://docs.oasis-open.org/cti/taxii/v2.1/os/taxii-v2.1-os.html — Collections vs Channels, push/pull separation, authenticated access; HIGH confidence
- STIX/TAXII overview: https://kravensecurity.com/stix-and-taxii-a-full-guide/ — practical implementation patterns; MEDIUM confidence (secondary source)
- CrowdStrike network containment: https://hexastrike.com/resources/blog/dfir/automating-crowdstrike-network-containment/ — automated containment patterns, SOAR integration; HIGH confidence
- CrowdStrike bulk containment: https://github.com/CrowdStrike/falconpy/discussions/1380 — falconpy API patterns; HIGH confidence
- MTTC fundamentals: https://www.rapid7.com/fundamentals/mean-time-to-contain-mttc/ — definition and measurement; HIGH confidence
- Automated containment latency: https://www.deepwatch.com/glossary/threat-containment/ — 0.78s median block delay for automated orchestration; MEDIUM confidence
- Sigstore/Rekor overview: https://edu.chainguard.dev/open-source/sigstore/rekor/an-introduction-to-rekor/ — append-only Merkle log, inclusion proofs; HIGH confidence
- Rekor v2 GA: https://blog.sigstore.dev/rekor-v2-ga/ — simpler to maintain, confirmed production-ready; HIGH confidence
- OpenSSF on Rekor for catching malicious packages: https://openssf.org/blog/2025/12/19/catching-malicious-package-releases-using-a-transparency-log/ — push monitoring pattern; HIGH confidence
- Headscale (self-hosted Tailscale): https://github.com/juanfont/headscale — pre-authkeys, node identity = Ed25519 public key, coordination server pattern; HIGH confidence
- Fleet MDM enrollment: https://fleetdm.com/guides/enroll-hosts — pre-shared enrollment secrets, host identity certificates, HTTP signature verification; HIGH confidence
- Webhook HMAC + replay protection: https://www.hooklistener.com/learn/webhook-security-fundamentals — HMAC-SHA256, timestamp window, nonce deduplication; HIGH confidence
- Webhook nonce patterns: https://hooque.io/guides/webhook-security/ — nonce + timestamp best practices; HIGH confidence

---

*Feature research for: Beekeeper v1.6.0 Corpus Flywheel / Team-Enterprise First Responder*
*Researched: 2026-06-30*
