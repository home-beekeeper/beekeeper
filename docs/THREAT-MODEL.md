# Beekeeper Threat Model

**Covers:** v1.0.0 + v1.2.0 (Runtime Hardening) + v1.3.0 (Multi-Harness Hook Enforcement) + v1.4.0 (Adjudicated Corpus, Local Loop) + v1.5.0 (Install Posture, released publicly as v1.1.0) + v1.6.0 (Fleet Push Containment)  
**Originally published:** 2026-05-29 (v1.0.0, Phase 9 capstone)  
**Last full codebase audit:** 2026-07-07 (pre-Phase-36 audit; S1/S2 findings, see §15)  
**Last security remediation:** 2026-07-08 (S1 enrollment identity + S2 rate-limiter ordering + T-36-FP enrollment fingerprint-pin chain + NEW-1 enrollment leaf-chain MITM + NEW-2/CQ-1 allowlist hot-reload/revoke-un-revoke, see §15)  
**Status:** Published, refreshed for v1.2.0, v1.3.0, v1.4.0, v1.5.0, and v1.6.0; remediated 2026-06-15 and 2026-07-08

This document describes the security properties Beekeeper provides, the
attack surfaces it exposes, the known gaps in its defenses, and the
verification path an operator uses to confirm binary integrity. It is written
for a technical audience: security researchers, operators, and developers who
need to understand what they are trusting when they add Beekeeper to their
CI pipeline or developer workstation.

> **Version note.** The v1.0.0 sections below remain accurate and are preserved
> verbatim. Two new top-level sections cover the work shipped after v1.0.0:
> **§10 Multi-Harness Hook Enforcement (v1.3.0)** - the exit-2 deny protocol,
> the per-harness deny contract families, the Hermes fail-OPEN class, and the
> 15 per-harness config-file installers - and **§11 Runtime Hardening (v1.2.0):
> SPATH, CORR, and install posture (v1.1.0)**. The Attack Surface Summary (§1) and the Known Gaps
> section (§8) have been refreshed to reference these. Where a v1.0.0 claim was
> found to be stronger on paper than in code during the 2026-06-05 audit, the
> discrepancy is called out honestly in §8 rather than silently edited.

---

## Table of Contents

1. [Beekeeper's Own Threat Model](#1-beekeepers-own-threat-model)
2. [Build and Release Pipeline Hardening](#2-build-and-release-pipeline-hardening)
3. [Catalog Feed Integrity: The 2FA Principle](#3-catalog-feed-integrity-the-2fa-principle)
4. [Coordinated False-Positive Poisoning Attack Surface](#4-coordinated-false-positive-poisoning-attack-surface)
5. [The fanotify mmap Gap on Linux](#5-the-fanotify-mmap-gap-on-linux)
6. [The beekeeper-self Catalog](#6-the-beekeeper-self-catalog)
7. [Verification Path](#7-verification-path)
8. [Known Gaps and Explicit Non-Defenses](#8-known-gaps-and-explicit-non-defenses)
9. [Declarative Policy Overlay: Escape Hatch and Known Limitations](#9-declarative-policy-overlay-escape-hatch-and-known-limitations)
10. [Multi-Harness Hook Enforcement (v1.3.0)](#10-multi-harness-hook-enforcement-v130)
11. [Runtime Hardening (v1.2.0): SPATH, CORR, and install posture (v1.5.0)](#11-runtime-hardening-v120-spath-corr-and-install-posture-v150)
12. [First-Responder Quarantine and Catalog-to-Sentry Targeting (v1.3.0)](#12-first-responder-quarantine-and-catalog-to-sentry-targeting-v130-post-ship)
13. [Adjudicated Corpus (Local Loop) (v1.4.0)](#13-adjudicated-corpus-local-loop-v140)
14. [Security Remediation (2026-06-15)](#14-security-remediation-2026-06-15)
15. [Fleet Push Containment (v1.6.0)](#15-fleet-push-containment-v160)

---

## 1. Beekeeper's Own Threat Model

### What Beekeeper Is Defending Against

Beekeeper is a real-time safety harness that intercepts autonomous coding
agent tool calls before they execute. It defends against:

- **Malicious package installation:** an agent that installs a compromised
  npm, PyPI, or extension package as part of legitimate-looking work.
- **Sensitive path access:** an agent that reads `~/.ssh/`, `~/.aws/`, or
  other credential paths outside the project working directory.
- **Lifecycle script abuse:** a package whose `postinstall` script executes
  arbitrary code.
- **Supply-chain corroboration evasion:** a single attacker-controlled catalog
  that flags a legitimate package as malicious (or misses a truly malicious
  one).
- **Prompt injection:** adversarial content in the developer's codebase that
  hijacks the agent's next action.

### What Compromising Beekeeper Gives an Attacker

Beekeeper runs with the developer's full filesystem and network privileges. A
compromised Beekeeper binary is equivalent to compromising the developer's
account. The attacker gains:

- Read access to all files the developer can read (credentials, SSH keys,
  tokens, source code).
- Write access to all files the developer can write (source code,
  configuration, CI scripts).
- Network access to all endpoints the developer's machine can reach
  (internal services, cloud APIs, package registries).
- The ability to silently suppress block decisions, allowing the agent to
  install malicious packages or exfiltrate data undetected.

This threat is not hypothetical. It is the reason Beekeeper implements the
`beekeeper-self` self-quarantine catalog (see Section 6) and the reproducible
build + Sigstore pipeline (see Section 2).

### Attack Surface Summary (ordered by risk)

| Surface | Risk | Mitigation |
|---------|------|------------|
| Beekeeper binary supply chain | Critical | Reproducible builds, Sigstore, SLSA Level 3, `beekeeper-self` feed |
| Catalog feeds (bumblebee, OSV, Socket) | High | Corroboration semantics (see Section 3 + §11 CORR), sanity bounds, signatures |
| Harness deny delivery (does the block actually stop the tool?) | High | exit-2 universal deny + per-harness deny JSON (see §10); fail-closed on unknown harness. **Tier-3 harnesses (Kilo/Trae) leave native tools unguarded; Hermes is structurally fail-OPEN**, see §10 |
| Agent tool-call intake (`beekeeper check` stdin) | High | 1MB oversize probe, bounded JSON decode, 8s exec deadline, 256MB cap, top-level panic-recover. Every path fails **closed** |
| MCP gateway listener (`127.0.0.1:7837`) | High | constant-time bearer auth, 1MB body cap, bounded JSON-RPC parser (fuzzed), echo-back `id` correlation, token stripped before upstream. **`--bind 0.0.0.0` exposes it over plaintext HTTP, see §8** |
| Sensitive-path runtime reads (`~/.ssh`, `.env`, MCP dirs) | High | SPATH blocklist applied **after** the allowlist overlay (most-restrictive-wins) so an allowlist cannot downgrade a credential-read block, see §11 |
| Fleet-push enrollment (`POST /api/v1/enroll`, v1.6.0, opt-in) | High | Two-gate: shared bearer token + operator CN allowlist; reject re-enroll of an active CommonName (S1, fixed). **The enrollment secret is the root of fleet identity issuance**, see §15 |
| Fleet-push ingest (`POST /api/v1/push`, v1.6.0, opt-in) | High | mTLS identity, signature verify, rate-limited before verify/nonce-insert (S2, fixed), corroboration-before-enforce unchanged on the receiver, see §15 |
| Org-key distribution (`GET /api/v1/org-key`, v1.6.0, opt-in) | High | mTLS; TOFU-pinned per machine on first fetch. **The org key is a single-point fan-out root with no change-detection on re-pin**, see §15 |
| Fleet-push fan-out (`GET /api/v1/events`, `GET /api/v1/state`, v1.6.0, opt-in) | High | mTLS; every envelope re-signed by the org key before delivery; receiver re-derives enforcement tier locally, never trusting the asserted `confidence_tier`, see §15 |
| Per-harness config-file installers (15 targets) | Medium | merge-not-clobber, per-target 0600 backup, atomic temp+rename, foreign-script preservation, user privileges only, see §10 |
| Project/env config layer (`fail_mode`, `self_catalog.*`) | Medium | merged above user config and reaches every decision. A project-local `fail_mode:open` relaxes fail-closed; see §8 |
| Policy file injection | Medium | `policyloader.ValidateSchema` rejects unknown fields and `exec` actions |
| Policy allowlist override (escape hatch) | Medium | `package_allowlist` allow rules can override catalog blocks, see Section 9 |
| Audit log tampering / leakage | Low | Owner-only permissions (0600), append-only writes, redaction at check/gateway chokepoints, OTLP/syslog fan-out (see §8 for redaction field-coverage limits) |
| IPC named pipe / Unix socket | Low | SO_PEERCRED / LOCAL_PEERCRED UID check + 0600 (Unix); SDDL DACL scoped to installing-user SID (Windows); 64KB framed cap |

---

## 2. Build and Release Pipeline Hardening

### Reproducible Builds

Every Beekeeper binary is built with deterministic flags:

```
-trimpath -buildvcs=false -mod=readonly
```

`-trimpath` removes all local filesystem paths from the binary so two builds
of the same source produce byte-identical output regardless of the builder's
machine. `-buildvcs=false` prevents the VCS state from affecting the build.
`-mod=readonly` ensures no dependency changes happen at build time.

Verify locally:

```bash
make verify-release VERSION=X.Y.Z
```

### Keyless Signing (Sigstore/cosign v3)

Every released binary is keylessly signed via Sigstore/cosign v3 using GitHub
Actions OIDC. No long-lived private signing key exists to be stolen. The
signing identity is tied to the GitHub Actions workflow:

```
https://github.com/home-beekeeper/beekeeper/.github/workflows/release.yml
```

Verify with cosign:

```bash
cosign verify \
  --certificate-identity=https://github.com/home-beekeeper/beekeeper/.github/workflows/release.yml@refs/tags/v<version> \
  --certificate-oidc-issuer=https://token.actions.githubusercontent.com \
  beekeeper
```

### SLSA Level 3 Provenance

Release provenance is generated via `slsa-github-generator@v2.1.0` (full
semver tag required: pinning to `@v2` is insufficient for SLSA Level 3).
SLSA Level 3 guarantees:

- Build was triggered by a source commit the attacker cannot forge without
  write access to the repository.
- The build environment was ephemeral and not modified by the build script.
- The provenance is signed by the SLSA generator, not by the project itself.

Verify SLSA provenance:

```bash
slsa-verifier verify-artifact beekeeper \
  --provenance-path beekeeper.intoto.jsonl \
  --source-uri github.com/home-beekeeper/beekeeper
```

### Pinned Dependencies

All Go dependencies are pinned via `go.mod` + `go.sum` with `go mod verify`
enforced in CI. Dependency updates are proposed by Renovate and require human
review before merge. Indirect dependencies are covered by `go.sum` checksums.

### CycloneDX SBOM

A CycloneDX Software Bill of Materials is published with every release. It
lists all direct and transitive Go dependencies with their checksums. Use the
SBOM to verify no unexpected dependencies were introduced:

```bash
# Compare SBOM dependency list against expected
cat beekeeper.cyclonedx.json | jq '.components[].name'
```

### Install and Distribution Integrity

The install path is attack surface. Beekeeper warns developers about mutable version tags, unvetted fresh releases, and tampered packages, so its own installers and docs hold to the same standard. Four controls enforce it.

**Pin exact versions. No mutable tags.** Every documented install command pins an exact release. The `go install` examples target `cmd/beekeeper@vX.Y.Z`, never `@latest`, across the README, the docs, and the home page. The release runbook bumps the pin on every release (`docs/release-runbook.md`), so the published version, the docs, and the version badge always agree. A mutable tag resolves to whatever the registry serves at that moment. That is the path the March 2026 Trivy registry compromise took to reach downstream users in the eight-day window before it was publicly reported.

**Cool-down on fresh releases.** The signed installers (`install.sh`, `install.ps1`) read the release publish time from the GitHub API. When the resolved latest release is younger than the cool-down window, the installer warns and recommends pinning a known-good version or waiting. The default window is 24 hours, the same threshold Beekeeper's own install posture applies to package installs (`policy.DefaultReleaseAgeConfig`, 1440 minutes). `BEEKEEPER_COOLDOWN_DAYS` tunes it, `0` disables it, and pinning `BEEKEEPER_VERSION` skips it as an explicit choice.

**Fail soft on the cool-down, fail closed on the signature.** The cool-down is advisory. It warns and proceeds, and it stays silent when it cannot compute the release age. Authenticity is the hard gate. When `cosign` is present, the installer verifies the keyless signature on `checksums.txt` against the pinned release-workflow identity and aborts on a present-but-invalid signature. The signature, not the cool-down, is what stops a tampered binary.

**Immutability.** A keyless cosign signature bound to the release-workflow identity cannot be reproduced by an attacker who overwrites a tag, so the installer's verification detects a rewritten release at install time. Enabling GitHub immutable releases and tag protection on the repository closes the upstream half: a published tag then cannot be overwritten at all. The two controls compose. Verification catches tampering when a user installs, immutability prevents the rewrite in the first place.

---

## 3. Catalog Feed Integrity: The 2FA Principle

Beekeeper's threat-intel feed design treats corroboration as a second factor
for block decisions. This is the core defense against a single attacker-
controlled catalog source.

### Corroboration Semantics

By default (configurable via `corroboration_threshold` policy rules):

| Source count flagging a package | Action |
|----------------------------------|--------|
| 1 source | Warn: investigate but do not block |
| 2 sources | Block: enforce |
| 3+ sources | Block + quarantine |

An adversary who controls a single catalog source (bumblebee, OSV, or Socket)
can generate warning events for legitimate packages, but cannot escalate to a
block or quarantine decision without controlling a second independent source.
This is analogous to two-factor authentication: one compromised factor is
not sufficient.

### Signature Verification

The `beekeeper-self` self-quarantine feed is cryptographically verified against
an embedded Ed25519 public key before its entries are applied (§6); an
invalid/absent signature is an integrity failure that fails closed. For the
**primary bumblebee** catalog, integrity in the live decision path rests on
corroboration (the two-source requirement) plus the sanity bounds below. A
bumblebee entry's `signed` flag is currently a *presence* check, not Ed25519
verification (TM-B-02; see the §11 honesty note). When bumblebee's sync trips a
sanity bound the source is marked degraded and per-severity escalation overrides
are **suppressed** (the engine falls back to flat corroboration thresholds, so a
single degraded-feed match cannot escalate a `critical` to a block on its own).
The OSV and Socket sources are per-request network adapters that degrade to
*no-match* on error, so a degraded adapter contributes nothing toward escalation.
(An earlier draft of this section described a fractional "0.5 weight" for degraded
sources; that fractional weighting is **not implemented**. Escalation suppression
on canonical-feed degradation is the actual mechanism.)

### Sanity Bounds

Catalog syncs apply configurable sanity bounds on entry-count deltas. A sync
that reports a sudden drop of >50% or an implausibly large spike in entries
triggers a sanity alert or hard-block before the new index is applied. This
prevents a feed compromise that simply wipes all entries (allowing all
packages) or floods the index with false positives.

### Degraded Mode

When a catalog source cannot be fetched or fails signature verification,
Beekeeper continues operating using the last-known good cached state. The
`beekeeper diag` command shows per-source degraded status so operators can
investigate without service interruption.

---

## 4. Coordinated False-Positive Poisoning Attack Surface

**This is a known, documented gap in Beekeeper's defenses.**

### The Attack

An adversary who controls two or more catalog sources (the corroboration
threshold for a block decision) can manufacture false-positive block events
for any legitimate package. For example:

1. Attacker compromises or creates two catalog sources (e.g., bumblebee +
   Socket.dev API account).
2. Attacker adds legitimate popular packages (e.g., `react`, `lodash`) to
   both sources' threat-intel feeds as "malicious."
3. Beekeeper blocks every agent action that installs these packages.
4. The developer, frustrated by constant false blocks, disables Beekeeper
   enforcement (`fail_mode: open`) or removes the hooks.
5. With enforcement disabled, the attacker can now install genuinely malicious
   packages undetected.

This is a **denial of service / coercion attack**. The attacker does not need
to install malicious code directly; they degrade the developer's trust in
Beekeeper's signal quality until enforcement is disabled.

### Why There Is No Complete Fix at This Layer

Full defense against this attack requires human-in-the-loop review of catalog
changes. Automated systems with a fixed corroboration threshold cannot
distinguish "two independent sources both discovered this package is malicious"
from "two colluding or compromised sources manufactured this block event."

**Known mitigations (partial):**

- Sanity bounds limit how rapidly any single feed can change, reducing the
  blast radius of a sudden poisoning event.
- The audit log records every block decision with its source provenance, so
  operators can investigate patterns.
- Degraded mode and corroboration counts are surfaced to operators in `beekeeper diag`.
- Future work: human-in-the-loop review workflow, source reputation weighting,
  and independent source audits (post-v1.0.0).

**For v1.0.0:** This gap is accepted and documented. Users who operate in
adversarial environments where catalog source compromise is a realistic threat
should configure a low `corroboration_threshold` (warn-only) and manually
review catalog state changes.

---

## 5. The fanotify mmap Gap on Linux

**This is a known, documented gap in Beekeeper's Linux Sentry defenses.**

### How fanotify Works

The Linux Sentry uses `fanotify` to intercept `FAN_OPEN_PERM` events, kernel
notifications for file-open operations on watched paths. When a process opens
a file, Beekeeper's Sentry can evaluate the access before the kernel grants
the open permission.

### The Gap

`fanotify` only intercepts **new file-open operations** after the watch is
established. Files that were already mapped into a process's address space via
`mmap(2)` **before** fanotify was activated are NOT re-intercepted.

Specifically:

- A library that was `mmap`-loaded at process startup (before Beekeeper Sentry
  was installed or before the fanotify watch was placed on the library path)
  will continue executing without triggering any Sentry alert.
- An attacker with code-execution access who pre-loads a malicious shared
  library via `LD_PRELOAD` before Beekeeper's Sentry starts can evade all
  file-access-based detection.

### Scope

This gap is limited to the Sentry's file-access detection path. It does NOT
affect:

- The hook handler (`beekeeper check`) which intercepts agent tool calls at
  the protocol layer, not the kernel file-access layer.
- The catalog corroboration check, which evaluates packages by name/version.
- The MCP gateway, which intercepts JSON-RPC at the network layer.
- Quarantine decisions based on catalog matches.

### Mitigation

No complete in-process mitigation exists for this gap in v1.0.0 scope. The
Sentry is designed as a behavioral correlation layer, not a kernel rootkit
prevention system.

**Partial mitigations:**

- Install Beekeeper Sentry before the agent process starts, not after.
- Use immutable read-only bind-mounts for sensitive library paths on production
  systems (defense-in-depth at the OS layer).
- The Sentry's network-level correlation (ETW on Windows, process-tree
  tracking) provides independent detection that does not rely on fanotify.

This gap is accepted for v1.0.0 scope and will be revisited when
`FAN_MARK_FILESYSTEM` and `FAN_MARK_INODE` semantics for mmap'd regions
improve in future kernel versions.

---

## 6. The beekeeper-self Catalog

The `beekeeper-self` catalog is Beekeeper's self-defense against its own
supply-chain compromise. It is the answer to the question: "What if Beekeeper
itself is the malicious package?"

### How It Works

1. **Startup check**: Before any enforcement command runs (`beekeeper check`,
   `beekeeper gateway`, `beekeeper sentry`, `beekeeper watch`), Beekeeper
   fetches the `beekeeper-self` feed and checks whether the running binary's
   version string appears in the compromised-version list.

2. **Sync check**: After every `beekeeper catalogs sync`, the same check runs
   so that a newly-published compromise entry is acted on immediately.

3. **On a version match**: Beekeeper self-quarantines. It writes an audit
   record, prints a prominent warning to stderr with the full verification
   path, and refuses to run enforcement commands. Diagnostic commands
   (`beekeeper version`, `beekeeper diag`, `beekeeper selftest`,
   `beekeeper policy validate`) remain runnable so the developer can
   investigate.

4. **Separate signing key**: The `beekeeper-self` feed is verified against a
   distinct Ed25519 public key embedded in the binary at compile time, separate
   from the Sigstore/cosign release-signing identity. Compromising the release
   pipeline key does NOT by itself allow forging a `beekeeper-self` feed
   signature.

   **Key rotation (v1.1.x):** The key embedded through v1.1.2 (`e09f12f0...`)
   shared its private half with the committed test key in `selfcatalog_test.go`,
   so the "separate key" property did not actually hold: anyone with a clone of
   the public repository had the signing key. The impact was latent because no
   feed has ever been published (the channel only ever degraded safely), but it
   is a real defect. It is remediated by rotating to a new key whose private half
   is held only by the maintainer and is never committed, and by giving the test
   suite its own independent key. See "Feed publication status and key rotation"
   below.

5. **Fail-closed vs. transient network failure**: Beekeeper distinguishes
   between "signature invalid" (integrity failure → fail closed) and "network
   unreachable" (transient → warn and continue). An absent or stale cache is
   uncertainty, not a proven compromise. Only a bad signature triggers fail-
   closed behavior.

### Feed Schema

The `beekeeper-self` feed is a static signed JSON file:

```json
{
  "schema_version": "1",
  "entries": [
    {
      "id": "beekeeper-self-2026-001",
      "name": "Beekeeper v0.4.2 release pipeline compromise",
      "ecosystem": "beekeeper",
      "package": "beekeeper",
      "versions": ["v0.4.2"],
      "severity": "critical",
      "catalog_source": "beekeeper-self"
    }
  ],
  "catalog_signature": "<base64-ed25519-signature-over-entries-json>"
}
```

The signature is an Ed25519 signature over `json.Marshal(entries)`, the
canonical JSON encoding of the entries array, not over the full feed JSON
(which would be circular). The public key is embedded in the binary.

### Feed publication status and key rotation (v1.1.x)

No `beekeeper-self` feed is currently published at the embedded default URL, so
the startup and sync checks degrade safely (network error, warn-and-continue) on
every run. This is the intended state until the rotation below completes.

The embedded key was rotated because the pre-rotation key's private half was
committed in the repository test fixtures (see item 4 above). Two constraints
govern the rollout:

- The feed is a single global resource fetched by every binary version, and an
  Ed25519 signature validates against exactly one key. A feed signed with the new
  key therefore fails verification on every pre-rotation binary (a
  `SelfCatalogFailClosed` result that blocks enforcement). The new-key feed must
  not be published until pre-rotation binaries are retired.
- Until then, the safe degradation (no feed, warn-and-continue) is the correct
  state. Publishing a feed signed with the old, public key would be security
  theater and is explicitly avoided.

### Governance Honesty Note (v1.0.0)

**For v1.0.0, the `beekeeper-self` feed is maintained by a single maintainer
(Mzansi Agentive Pty Ltd, Mfanafuthi Mhlanga).** This means that an attacker
who compromises the maintainer's GitHub account and the feed hosting has full
control over the self-quarantine signal.

This is a single point of trust. It is documented here explicitly because
pretending it does not exist would be dishonest.

**Intent for post-v1.0.0:** Separate the `beekeeper-self` feed maintainer set
from the main repository maintainers, require multi-party approval for feed
entries (M-of-N signing), and publish a key ceremony transcript. This reduces
the single-maintainer risk to a multi-party compromise requirement.

For v1.0.0, users who cannot accept this single-maintainer governance model
can point to a self-hosted `beekeeper-self` feed by setting:

```json
{
  "self_catalog": {
    "url": "https://your-mirror.example.com/beekeeper-self.json",
    "pub_key": "<your-base64-ed25519-public-key>"
  }
}
```

in `~/.beekeeper/config.json` (or the project `.beekeeper/config.json`).

---

## 7. Verification Path

Use this path to verify a Beekeeper binary before installing it, or to
investigate a self-quarantine event.

### Step 1: Verify the build hash

```bash
make verify-release VERSION=X.Y.Z
```

This command downloads the released binary for `VERSION`, rebuilds it from the
corresponding source tag, and compares the output hash. A mismatch indicates
the released binary was not produced from the tagged source.

### Step 2: Verify the Sigstore/cosign signature

```bash
cosign verify \
  --certificate-identity=https://github.com/home-beekeeper/beekeeper/.github/workflows/release.yml@refs/tags/v<version> \
  --certificate-oidc-issuer=https://token.actions.githubusercontent.com \
  beekeeper
```

A successful `cosign verify` confirms the binary was produced by the GitHub
Actions release workflow and was signed by a GitHub OIDC token, not a manually
held key.

### Step 3: Verify SLSA provenance

```bash
slsa-verifier verify-artifact beekeeper \
  --provenance-path beekeeper.intoto.jsonl \
  --source-uri github.com/home-beekeeper/beekeeper
```

SLSA Level 3 provenance confirms the build environment was ephemeral,
the build was triggered by a signed commit, and the provenance itself was
produced by the SLSA generator (not the project's own workflow).

### Step 4: Inspect the SBOM

```bash
# List all direct and transitive dependencies
cat beekeeper.cyclonedx.json | jq '.components[] | "\(.name)@\(.version)"'
```

Compare against the expected dependency list for the release tag. Unexpected
entries indicate a dependency was added between the tagged source and the
released binary.

### Step 5: Report and recover

If verification fails at any step:

1. **Do not run the binary on any system with sensitive credentials.**
2. File a private security advisory via the process in [SECURITY.md](../SECURITY.md).
3. While waiting for a response, roll back to the last known-good version by
   re-running steps 1–4 on the previous release.

### During a self-quarantine event

If `beekeeper` refuses to run with a self-quarantine message, run the
verification steps above on the installed binary. If the binary passes all
verification steps but the self-quarantine fires, the `beekeeper-self` feed
entry may be incorrect. File a private advisory to report the false positive.

Diagnostic commands remain usable during self-quarantine:

```bash
beekeeper version          # confirm installed version
beekeeper diag             # inspect catalog and latency state
beekeeper selftest         # run adversarial corpus against the engine
beekeeper policy validate  # check policy file schemas
```

For the full disclosure and bug-report process, see [SECURITY.md](../SECURITY.md).
For build verification details, see [BUILDING.md](../BUILDING.md) (if present).

---

## 8. Known Gaps and Explicit Non-Defenses

### What Beekeeper Does NOT Defend Against

The following threats are explicitly out of scope for v1.0.0. Documenting them
here prevents false confidence.

#### Kernel Rootkits and Pre-Boot Attacks

An adversary with kernel-level access (ring-0) can intercept or modify any
process's memory, file I/O, or network operations before Beekeeper sees them.
Kernel rootkits can also patch `fanotify` event delivery, suppress audit log
writes, or modify the Beekeeper binary in memory. Beekeeper provides no
defense against an already-compromised kernel.

**Mitigation at a higher layer:** Secure Boot, measured boot (TPM), and OS
integrity verification tools (e.g., `aide`, `dm-verity`) provide defense at
the kernel layer. These are OS-level concerns outside Beekeeper's scope.

#### Pre-Existing Malware on the Developer Machine

If malicious code is already present on the developer's machine when Beekeeper
is installed, that malware can observe Beekeeper's binary, modify it, or
intercept its decisions. Beekeeper is designed to detect and block malicious
agent behavior; it is not designed to remediate an already-compromised host.

#### Direct Human Malice

If the developer themselves (or someone with their credentials) wants to
install a malicious package, Beekeeper's enforcement can be trivially bypassed
by disabling hooks, setting `fail_mode: open`, or running package managers
directly. Beekeeper is an agent safety harness, not a policy enforcement
system for humans.

#### Sophisticated Prompt Injection Beyond LlamaFirewall's Detection Capability

LlamaFirewall's CodeShield and AlignmentCheck models detect common prompt
injection patterns. Novel, highly-tailored prompt injection attacks that craft
payloads to evade the current model versions may succeed undetected. Model
detection quality improves with each LlamaFirewall release but is bounded by
training data and adversarial capability.

#### Zero-Day Agent Tool-Call Semantics

Beekeeper intercepts tool calls by tool name and argument structure. A new
agent tool or tool-call format that Beekeeper has not been updated to parse
correctly may pass through undetected. The hook handler fails closed (blocks)
on malformed or oversized input, but a new tool with a novel JSON structure
may produce an "allow" decision by default until Beekeeper's schema is updated.

#### Catalog Source Unavailability (Sustained)

If all catalog sources are simultaneously unreachable for more than 24 hours,
Beekeeper will continue in degraded mode (read from stale cache with
prominent warnings). A sustained multi-source outage does not cause Beekeeper
to block all agent actions, but it reduces the quality of threat intelligence.
This is an explicit availability vs. security tradeoff: bricking all agents
for a multi-day outage was not acceptable for v1.0.0.

#### Tier-3 Harnesses: Native Tools Are Unguarded (v1.3.0)

Beekeeper intercepts agent tool calls through one of two mechanisms: a
**pre-exec hook** (Tier 1/2 harnesses) or the **MCP gateway** (Tier 3). Two
supported harnesses, **Kilo** and **Trae**, have no upstream pre-exec hook
mechanism at all. For these, Beekeeper can only intercept tool calls that are
routed through the MCP gateway.

**The consequence:** any *native* built-in tool a Kilo or Trae agent invokes
(Bash, file read/write, shell execution) bypasses Beekeeper entirely. Coverage
is opt-in via gateway routing and is **partial by construction**. This is an
upstream limitation (e.g. Kilo FR #5827), not a Beekeeper implementation bug,
but it is a real residual coverage gap that depends on user configuration.

To a lesser degree, **Windsurf** (fail-OPEN on any non-2 exit code) and
**OpenCode** (its JS plugin does not intercept subagent `task` calls, issue
#5894, or, historically, MCP calls, issue #2319) also have coverage holes.
Users who require complete pre-exec coverage should use a Tier-1 harness. See
`docs/harness-support-matrix.md` and §10 for the full per-harness breakdown.

#### Hermes Is a Structurally Fail-OPEN Harness (v1.3.0)

**Hermes ignores hook exit codes.** A block is carried *only* by emitting
`{"action":"block","message":"..."}` on stdout; any hook timeout, crash, or
non-JSON stdout causes Hermes to **allow** the tool call. Beekeeper renders the
exact JSON Hermes expects and suppresses its own raw decision line so it cannot
leak ahead of the deny form (see §10), but there is no exit-code backstop: the
block rests entirely on Hermes parsing stdout as documented. Any future Hermes
stdout-format drift re-opens a silent-allow window. The MCP gateway is the more
reliable enforcement path for Hermes use cases.

#### Gateway Remote-Bind Exposure and the Missing `allow_remote_gateway` Gate

> **Updated 2026-06-15 (§14):** the second-factor gate **does** exist. A
> non-loopback bind is refused unless `--allow-remote` is passed (`gateway.go`
> `Start`, CLI-only, not settable from config). The residual is that a deliberate
> `--allow-remote` bind is still plaintext HTTP (no TLS), so the bearer token
> traverses the network in cleartext. The paragraph below describes the
> pre-remediation state and is retained for history.

The gateway binds to `127.0.0.1` by default. The CLI help text states that
binding to a public interface (`--bind 0.0.0.0`) "requires
`allow_remote_gateway:true` in config." **In the current code this second-factor
config gate does not exist**: there is no such config field and no validation;
`--bind` flows straight to `net.Listen`. A single `--bind` flag therefore
exposes the policy-decision proxy (and the upstream MCP server behind it) to
off-host clients, protected only by the per-session bearer token.

This is operator-initiated, not remotely triggerable (`--bind` is a CLI flag
only; it cannot be set from a config file, so a poisoned project config cannot
expose the gateway). However, two honesty caveats apply: (1) the help text
promises a gate that is not implemented, which can create false confidence; and
(2) the gateway is plain HTTP with no TLS, so a non-loopback bind sends the
bearer token over the network in cleartext. **Recommendation:** do not bind the
gateway to a non-loopback interface. This item is tracked for either
implementing the gate or correcting the help text.

#### Project/Env Config Layer Can Relax Fail-Closed Enforcement

> **Updated 2026-06-15 (§14):** the specific relaxations below are now refused
> from the project/env (untrusted) layer: a `fail_mode` relaxation (closed→open),
> LlamaFirewall `fail_mode`/`sample_rate` relaxation, remote audit-sink endpoints
> (`otlp`/`http`/`syslog`), `self_catalog.*`, and `corpus.path`. A project config
> can still *enable* posture-tightening features (it cannot weaken the posture).
> The text below describes the pre-remediation behavior and is retained for
> context; treat the project `.beekeeper/config.json` as security-relevant still.

Beekeeper merges a project-local `.beekeeper/config.json` (discovered by walking
up from the working directory) **above** the user config. In Beekeeper's own
threat model the working tree is an untrusted surface. It is exactly the
agent-cloned repository the tool exists to police. A project-local
`{"fail_mode":"open"}` (or a dependency `postinstall` that writes one) therefore
converts every fail-closed safety net (crash, timeout, oversized stdin,
missing/corrupt index) into fail-open, and the same layer can disable the
LlamaFirewall sidecar or repoint the `self_catalog` URL+key. (Install posture is
the exception: an untrusted project/env layer is tighten-only, so it can raise a
posture rule to block but never lower one below the default warn.)

The v1.0.0 model framed this under "Direct Human Malice" (the operator can
always disable enforcement). That remains true for a deliberate operator, but
the project layer is the *lowest-trust* file layer and is honored with the same
precedence as a benign override, with no ownership or integrity check. A more
defensive design would refuse fail-mode *relaxation* (closed→open) and
`self_catalog.*` overrides from the project/env layers, accepting them only from
user/system config. Until then: **treat the project `.beekeeper/config.json` as
security-relevant, and do not run agents in untrusted repositories with project
config discovery enabled if you rely on a fail-closed posture.**

#### Audit Redaction Is Field-Scoped

> **Updated 2026-06-15 (§14):** the two verbatim-write paths called out below are
> now closed. The three Sentry daemons (linux/darwin/windows) and the two
> check-handler audit writers that previously skipped redaction now route every
> record through `RedactRecord`, so Sentry-derived file paths / network
> destinations / exe paths and correlated extension IDs are redacted before they
> reach disk or any remote sink. Redaction remains field-scoped (not full content
> scanning), which is the accurate residual.

Redaction (`RedactRecord`) is applied at the `beekeeper check` and gateway
chokepoints before records fan out to remote sinks, and it covers the primary
credential carriers (the decision `Reason` and the raw/rewritten package-manager
commands). It is **field-scoped**, not content-scanning: Sentry-derived fields
(accessed file paths, network destinations, process exe paths, correlated
extension IDs) and catalog coordinates are written verbatim, and the
behavioral-watch audit path does not currently route through `RedactRecord` at
all. A credential embedded in a watched file path or network destination can
therefore reach a remote OTLP/HTTPS/syslog sink unscrubbed. The local audit file
is owner-only (0600); remote sinks emit a "data leaving this machine" warning.
Operators forwarding audit logs off-host should account for this field-coverage
limit.

#### Detection-Completeness Gaps in the Behavioral Sentry

The Sentry is a behavioral *correlation* layer (detect/audit), not an
enforcement chokepoint. The hook and gateway are where blocks happen.
SENTRY-004/005 now fire in production: all three daemons build a live extension
`InventoryStore` (mod-time-based) and pass `Snapshot(now)` into `EvaluateEvent`,
and the Linux fanotify path counts drops (`EventsDropped`). v1.3.0 (Phase 20)
added SENTRY-006 (agent-descendant credential cluster), SENTRY-007 (generalized
exfil fusion with no fresh-extension precondition), SENTRY-008 (persistence-
location write), agent-CLI ancestry, file-write ingestion, and a cloud-credential
watchlist expansion. v1.1.0 (install posture) added SENTRY-009 (install
observation): when a monitored descendant spawns a package-manager install,
including an install a person runs directly in a terminal or on a harness with no
pre-exec hook, Sentry emits a detection-only `sentry_install_observed` record
attributing the install (process PID/PPID, exe, cmdline). It adds no registry I/O
and does not evaluate posture in the privileged daemon; posture matching is the
hook's job (`internal/check/posture_adapter.go`). It records but never blocks,
kills, or quarantines. The remaining honest gaps are:

1. **Scope.** Rules require ancestry from an editor (code/cursor/windsurf/codium)
   or a known agent CLI (claude/codex/cursor-agent/gemini/copilot/qwen/aider/
   opencode/hermes). CI/CD runners and system daemons outside those trees are not
   monitored.
2. **SENTRY-003 has no domain allowlist** and is not tied to extension
   activation. It fires on the first outbound by any monitored descendant, so it
   is noisy and cannot identify the destination.
3. **DNS queries are ingested but not yet correlated; no process-memory event
   source.** DNS query events are now captured on Linux (eBPF kprobe on
   `udp_sendmsg`/`tcp_sendmsg`) and Windows (ETW DNS-Client), but no correlation
   rule consumes them yet, so DNS-TXT tunneling is ingested-but-undetected.
   `/proc/<pid>/maps` secret-scraping still has no event source and is undetected.
   (Persistence-write injection is covered by SENTRY-008 wherever file-write
   ingestion is active.)
4. **Sentry is detection-only**; no rule triggers automated containment
   (extension quarantine lives in the separate watch/scan layer).
5. **On Windows, file/network events carry no parent-PID**, so a short-lived or
   race-ordered malicious child can lose descendant attribution.

These reduce *detection coverage*; they do not relax the fail-closed enforcement
path.

#### Windows Sentry: Missing Parent-PID on File and Network Events (TM-RS-02)

**Accepted detection-completeness gap, backlog.**

The Windows ETW parser (`internal/sentry/windows/parser.go`) does not populate
the PPID field on file-access (`EventFileAccess`) or network-connect
(`EventNetworkConnect`) events. Only process-create events carry PPID in the
ETW schema consumed here. The `isEditorDescendant` check (`rules.go:84-102`)
walks the PPID chain to attribute behaviors to an editor-descended process. A
malicious child process that:

- performs a credential file read or initiates an outbound connection, AND
- is short-lived or appears before its parent's process-create event is processed
  (race-ordered event delivery), AND
- has only file/net events (no process-create event) in the correlation window

…can silently lose editor-descendant attribution, causing SENTRY-001, SENTRY-002,
and SENTRY-003 to not fire for that child on Windows.

**Impact:** Detection-completeness gap on Windows only; the enforcement (hook/gateway
block) path is unaffected. Linux and macOS carry PPID on all event types.

**Mitigation status:** No PPID-resolution fallback exists for file/net events on
Windows. A future fix would use the ETW `TcpIp`/`FileIo` extended data or a
secondary WMI/NtQuerySystemInformation snapshot to resolve PPID at event time.
This is tracked as a backlog item; it does not affect the fail-closed invariant.

#### Package-Parse Evasion Classes Accepted as Zero-Day Semantics (TM-B-06)

**Accepted limitation, specific evasion classes documented here.**

The package-manager command parser (`internal/pkgparse/pkgparse.go`) uses a
`HasPrefix`-based approach on the command string. The following input patterns
produce `ok=false` from `pkgparse.Parse`, which causes `engine.go` to return
an `allow` decision with reason "no package identified":

1. **Command chaining:** `npm install evil-pkg && curl attacker.com`. The
   `&&`, `;`, and `|` tokens are not pre-stripped. The install command
   substring matches, but the parsed package may be empty or wrong because
   the entire shell expression (including the chained command) is passed as
   the package token.

2. **Leading environment-variable assignments:** `FOO=bar npm install evil-pkg`.
   The `FOO=bar` prefix prevents the `HasPrefix("npm install")` from
   matching; the parser returns `ok=false`; the tool call is allowed.

3. **Unlisted package managers:** `deno install evil-pkg`, `mvn install:install-file`,
   `nuget install EvilPackage`. These are not in the install-prefix table
   and parse as "no package identified" → `allow`.

The result for all three classes is a fail-**OPEN** parse: the tool call is
allowed, not blocked. This is the zero-day tool-call semantics gap described
earlier in this section. Any novel agent tool or tool-call format that
Beekeeper has not been updated to handle produces an allow-by-default decision
rather than a block.

**Mitigation approach:** The corroboration layer (2+ sources → block) still
applies to correctly-parsed commands; these evasions bypass parsing entirely.
Operators who require coverage of chained commands or unlisted package managers
should use the Sentry behavioral layer (SENTRY-003 phone-home detection, SENTRY-001
credential-file access) as a second signal, and review audit logs for `allow`
decisions from `bash`/`sh` tool calls whose `command` field contains install-like
substrings.

#### Catalog Sanity Bounds Do Not Defend Against Content-Preserving Feed Tampering (TM-B-07)

**Accepted limitation, scope of sanity bounds documented here.**

The catalog sanity gate (`internal/catalog/sanity.go:CheckSanity`) validates
that a refreshed catalog snapshot does not deviate from baseline **count metrics**:
total entry count, per-ecosystem delta, and overall growth rate. These bounds
defend against bulk anomalies such as a feed wholesale-deleting entries (emptying
the catalog) or tripling its entry count in a single sync.

**What sanity bounds do NOT defend against:** a count-preserving 1:1 swap of
individual entries. An attacker who replaces exactly one real entry with one
crafted entry changes no counts and passes the sanity gate entirely. The sanity
gate is not designed to detect content-level tampering of individual entries.

**What does defend against individual-entry tampering:**

- **Corroboration:** a single tampered entry from one source produces at most a
  one-source warn (or a one-source block only for critical-severity entries with
  `SeverityOverrides[critical].BlockAt=1`). Two independent sources must agree
  before a non-critical block fires.
- **Catalog signatures:** Bumblebee entries carry a `CatalogSignature` field;
  `beekeeper-self` entries are verified with a separately-embedded Ed25519 key.
  Note that the primary Bumblebee path performs a string-presence check rather
  than cryptographic verification (TM-B-02, tracked separately).
- **SLSA Level 3 + cosign provenance** on the Beekeeper binary itself ensures
  that the code processing catalog entries has not been tampered with.

**Summary:** sanity bounds = anti-bulk-anomaly first line of defense; corroboration
+ signatures = anti-individual-entry-tampering second line of defense. These are
complementary layers, not alternatives.

#### Destructive Actions Are Unrepresentable in the Fleet-Push Envelope (v1.6.0)

`auto_purge` (or any action other than `watch_and_block`) cannot be carried by
a fleet-push envelope, and this is enforced independently at all three tiers a
push envelope crosses, not by a single check any one tier could get wrong: the
sender has no constructor path that builds an envelope with any
`ActionHint` other than `watch_and_block` (a compile-time guard — no
purge-shaped `ActionHint` value exists anywhere under `internal/corpus`); the
aggregator's ingest handler rejects any envelope whose `action_hint` is not
exactly `watch_and_block` before any other processing; and the receiver's
actuator performs the identical string-equality rejection independently,
so a compromised or buggy aggregator cannot smuggle a destructive action past
the receiver by forwarding one anyway. There is no `auto_purge` (or any purge)
endpoint in the aggregator's HTTP mux at all — see §15 for the full route list.
All three checks are standing CI gates (source-grep and adversarial unit
tests), not one-time review. See §15 "Fleet Push Containment" for the full
network-surface trust model this sits inside.

---

---

## 9. Declarative Policy Overlay: Escape Hatch and Known Limitations

### Package Allowlist Override Escape Hatch (T-09-31)

Beekeeper supports version-controlled policy files (`~/.beekeeper/policies/*.json`)
with `package_allowlist` rules. A `package_allowlist` rule whose `action` is `"allow"`
can **override a catalog-corroborated block or warn decision** for the exact listed
package.

**This is intentional behavior.** The purpose is to let operators make explicit,
version-controlled trust decisions: for example, to allowlist an internal package
that a fresh catalog source incorrectly flags, or to express that a particular
"flagged" package is a known false-positive in the operator's environment.

**Why this is a documented escape hatch:**

- A `package_allowlist` allow rule for a package silences all enforcement against
  that package, including catalog-corroborated blocks (2+ signed sources agreeing).
- A malicious or misconfigured policy file placed in `~/.beekeeper/policies/` can
  selectively disable enforcement for targeted packages.
- The override is recorded in the decision `Reason` field in every audit record, so
  it is forensically visible: any allow decision that cites a policy allowlist rule
  is immediately distinguishable from a genuine catalog-clear decision.

**Mitigations:**

- Policy files are validated by `policyloader.ValidateSchema` which rejects unknown
  fields, `exec` action values, and unknown rule types (T-09-30).
- The `~/.beekeeper/policies/` directory is governed by the same owner-only (0600)
  permission convention as the config file. An attacker who can write to this
  directory already has the developer's full filesystem access.
- Every allowlist-override allow decision includes `"policy overlay: rule ... allowlists
  this package (user-trust override — recorded for audit)"` in the `Reason` field.
  Operators monitoring audit logs can detect unexpected allowlist overrides.

**Recommendation:** Treat `~/.beekeeper/policies/` as part of your security-relevant
configuration. Place policy files in version-controlled directories and review
`allow`-action rules carefully before deploying.

### Dashboard Policy Editor (`beekeeper dashboard --admin`)

The TUI policy panel edits a **real, enforced** policy file
(`~/.beekeeper/policies/beekeeper-tui.json`), a valid typed `PolicyFile` that
`LoadPolicyDir` loads like any other. It supersedes the retired prototype
`tui_rules.json`, whose foreign schema the engine silently skipped (so its toggles
were cosmetic).

- **Last gate:** all edits are written exclusively through `policyloader.SavePolicyFile`,
  which runs `ValidateForPersist` (`ValidateSchema` + corroboration threshold-ordering
  bounds) and writes **nothing** when validation fails. An invalid edit is rejected in
  the TUI and never reaches disk, so the editor cannot put a file in `policies/` that
  the engine would reject or clamp.
- **Trust boundary:** the editor writes the same enforced `policies/` surface as a
  hand-edited file, and `package_allowlist`/`sensitive_path` entries added in the TUI
  carry the same escape-hatch semantics documented above (T-09-31). Admin-gated
  (`--admin`); the directory keeps owner-only (0600) permissions.
- **No-clobber:** the editor writes only `beekeeper-tui.json`; other policy files in the
  directory are never modified.

**Hook-protocol integrity fix:** `LoadPolicyDir`'s "skipping invalid policy file"
warning now goes to **stderr** (`internal/policyloader/enforce.go`), not stdout.
`beekeeper check` runs `LoadPolicyDir` on every hook call, so a foreign/invalid file in
`policies/` (e.g. a leftover `tui_rules.json`) previously risked emitting a stray stdout
line that could corrupt the hook's JSON/deny protocol. Regression-guarded by
`TestLoadPolicyDirNeverWritesStdout`.

### Self-Protection: Beekeeper's Own State, Binary, and Hook Entry

Beekeeper guards an agent that runs with the developer's full filesystem
permissions, so OS file permissions (0600) cannot stop the agent from tampering
with Beekeeper itself. The agent *is* the owner. The only layer that can tell
"this access is coming through the agent" is the tool-call hook, so `beekeeper
check` blocks the agent's tool calls that target Beekeeper's own footprint
(`internal/check/selfprotect.go`, `hookguard.go`; pure matcher
`internal/policy/selfpath.go`). Enforced in `beekeeper check` only (D-03), after
`ApplyPolicyOverlay` and before the install-posture merge, merged most-restrictive, so a
`package_allowlist` allow can never downgrade a self-protection block.

- **State directory (read + write).** The resolved `platform.StateDir()` prefix
  (config.json, policies/, audit/, catalogs/, quarantine/, baselines/,
  state.json) is treated as a secret: agent reads AND writes are blocked. This
  closes the policy-file-injection and config-tamper escalation paths above at
  their source. The agent cannot add a `package_allowlist` allow rule, set
  `fail_mode:open`, or truncate the audit log.
- **Binary (write).** The running executable is write-protected so the agent
  cannot overwrite the guard with a no-op. Reads are allowed; `go install`
  rebuilds from source and carries no binary-path token, so it is unaffected.
- **Hook entry (content-aware, no collateral).** Hook-config files are shared
  (e.g. `~/.claude/settings.json` also holds GSD and other tools' hooks), so the
  guard does NOT lock the file. Instead, for a write/edit targeting a hook-config
  file that currently contains Beekeeper's marker (`beekeeper check` /
  `beekeeper audit-record`), it inspects the proposed content and blocks ONLY when
  the change would remove that marker. Edits that touch other hooks, and edits to
  files without a Beekeeper entry, pass untouched. Bash rewrites of a
  Beekeeper-installed hook file are blocked conservatively (content not reliably
  inspectable).
- **CLI mutation.** The agent is blocked from invoking Beekeeper's mutating
  subcommands via Bash (`config set`, `hooks install`/`uninstall`, `protect
  install`/`uninstall`), quote-aware, so a literal phrase inside a commit message
  is not a false positive. Read-only subcommands (`scan`, `policy list`, …) pass.

**Human channels are unaffected** (none pass through the agent tool-call hook):
editing the files directly, running `beekeeper` yourself in a terminal, the
`beekeeper dashboard --admin` policy editor, and `/config`. There is deliberately
**no in-band agent bypass**: an env var or flag the agent could also set would
defeat the protection.

**Fail-safe:** self-protection prefix resolution is best-effort; a resolver error
omits that prefix and never aborts the check (no fail-closed lockout). Beekeeper's
own reads of its config/policies are plain `os.ReadFile` and do not route through
the policy engine, so protecting the state dir cannot self-deadlock the guard.

**Bonus hardening:** the write-aware Bash extraction added for this feature
(`extractBashWriteTargets`) also feeds the credential sensitive-path blocklist,
closing a prior gap where an agent could write to `~/.ssh` etc. via a shell
redirect (`echo key >> ~/.ssh/authorized_keys`).

### Overlay Limitations: `release_age` and `lifecycle_script_allowlist` Not Enforced

The declarative policy overlay (`ApplyPolicyOverlay` in `internal/policyloader/enforce.go`)
enforces `package_allowlist` and `sensitive_path` rules from policy files against live
tool calls. However, **two rule types are NOT enforced by the overlay in v1:**

- `release_age` rules (minimum package age before install is permitted)
- `lifecycle_script_allowlist` rules (allowlist of lifecycle scripts permitted to run)

**Why:** These rule types require package publication age and lifecycle-script metadata
that is NOT present in a pure `policy.ToolCall`. The overlay evaluates only data
available in the tool call itself (package name/ecosystem, target path). Release age
requires a catalog or registry API lookup; lifecycle-script data is extracted during
catalog sync.

**Enforcement path in v1:** The engine's built-in release-age and lifecycle-script
policies (configured via catalog entries and `internal/config`) remain the enforcement
path for these rule types. Declarative policy files can declare `release_age` rules
for documentation and `policy test` dry-run context, but they do not affect live
`beekeeper check` decisions in v1.

Note that this limitation is specific to the **declarative policy overlay** rule
types. Install posture (v1.1.0, §11) is a separate mechanism with its own
`PostureConfig`: it does evaluate release age and lifecycle install scripts at the
hook, but as a fail-soft **warn** (opt-up to block per rule), not an overlay
`release_age` / `lifecycle_script_allowlist` rule.

**Future work:** A v2 overlay enhancement could pass catalog-side metadata (package
publish timestamp, lifecycle-script hash) into the overlay for these rule types.
Until then, `release_age` and `lifecycle_script_allowlist` in policy files are
informational only and must not be relied upon for enforcement.

---

## 10. Multi-Harness Hook Enforcement (v1.3.0)

A block decision is only worth as much as the harness's willingness to honor
it. Beekeeper's policy engine can return a perfectly correct "block," but if the
agent runtime ("harness") ignores it and runs the tool anyway, the user is not
protected. This section documents the **deny-delivery** trust boundary, the
contract between `beekeeper check` and each of the 17 supported harnesses, which
is new in v1.3.0 and was not covered by the v1.0.0 model.

### The exit-1 → exit-2 Protocol Bug and Fix

In the v1.0.0/v1.1.0 era, `beekeeper check` signalled a block by **exiting 1**.
This was a latent silent-allow defect: most agent harnesses treat exit 1 as a
*hook error* (which they ignore or warn about), and reserve **exit 2** for an
explicit deny. The hook fired and the block was audited, but the tool still ran.

v1.3.0 fixes this with a **universal exit-2 deny contract**: on a block,
`beekeeper check --hook <name>` exits **2**, writes the human-readable reason to
stderr, and emits the harness-specific deny JSON (below) to stdout. Exit 2 is
recognized as a deny by the broadest set of harnesses; the renderer falls back
to exit 2 + stderr for any unknown harness, so an unrecognized target **fails
closed** rather than silently allowing.

### Per-Harness Deny Contract Families

Harnesses do not agree on how a hook signals a block. `RenderDeny`
(`internal/check/deny_render.go`) is table-driven over the following families:

| Family | Harnesses | Deny mechanism |
|--------|-----------|----------------|
| Nested `hookSpecificOutput` | Claude Code, Codex, Augment, CodeBuddy, Qwen | exit 2 + stderr; OR stdout `hookSpecificOutput.permissionDecision:"deny"` |
| Gemini-native `decision` | Gemini CLI, Antigravity | exit 2; OR stdout `{"decision":"deny","reason":"..."}` |
| Cursor permission JSON | Cursor | exit 2; OR `{"permission":"deny","user_message":...,"agent_message":...}` (requires `failClosed:true`; Cursor is fail-OPEN by default) |
| Flat permission JSON | Copilot | exit 2; OR flat `{"permissionDecision":"deny",...}` |
| Cline cancel JSON | Cline | exit 2; OR `{"cancel":true,"errorMessage":"..."}` (macOS/Linux only) |
| Hermes fail-OPEN (JSON-only) | Hermes | stdout `{"action":"block","message":"..."}` ONLY, **exit codes ignored** |
| exit-2-only (no stdout JSON) | Windsurf, OpenCode, Kilo, Trae | exit 2 + stderr; deny carried by exit code / plugin throw / gateway |

### Hermes: the Fail-OPEN / JSON-only Deny Path and the Raw-Decision-JSON Leak

Hermes is the one harness that **ignores hook exit codes entirely**. The block
is carried *only* by emitting `{"action":"block","message":"..."}` (with a
non-empty message) as the first JSON object on stdout. This is structurally
fail-open: a timeout, a crash, or any non-JSON stdout makes Hermes allow the
call.

A subtle silent-allow bug existed here. In `--hook` mode, the check handler also
prints its own raw machine-readable decision (e.g. `{"Allow":false,...}`) to
stdout. For Hermes, that raw line **preceded** the deny JSON, so Hermes parsed
the *first* object, the raw decision, and (mis)interpreted it as an allow. The
fix (commit f315c81) is the **`RunCheckTo(io.Discard)` seam**: in `--hook` mode
the raw Decision JSON is written to `io.Discard` instead of stdout, so the only
thing Hermes sees on stdout is the rendered harness deny form. An empty reason is
also substituted with a non-empty sentinel so the required `message` field is
never blank.

This closes the *known* leak, but the Hermes block still rests entirely on
Hermes parsing stdout as documented. There is no exit-code backstop. This class
is listed as a known gap in §8.

### The Installer Trust Boundary (15 Per-Harness Config Writers)

`beekeeper hooks install --target <harness>` writes a hook entry into each
harness's own configuration file (`~/.claude`, `~/.cursor`, `~/.hermes`, …).
These installers run **with user privileges only, no escalation**, and follow
fail-closed file-handling discipline:

- **Merge-not-clobber:** the installer appends its hook entry only if absent; it
  never overwrites an existing config. Foreign hooks (e.g. a user's own Cline
  scripts) are preserved.
- **Per-target backup:** the original config is backed up (0600) before any
  write.
- **Atomic write:** changes are written to a temp file and `rename`d into place,
  so an interrupted install cannot leave a half-written config.
- **JSONC-safe:** configs that allow comments are parsed without corrupting
  them.

Cline is **macOS/Linux only**. Its hook requires a Unix executable file, so the
Cline installer is guarded `//go:build !windows` and returns an explicit error
on Windows rather than writing a config that cannot work.

### Honest Support Ceiling: Tier 1 / 2 / 3

Beekeeper is honest about how much each harness can actually be protected. Only
**Claude Code** is *live-verified* on a real running harness (the hook was
confirmed to block a credential-read tool call and audit it). Every other
harness is implemented against published vendor documentation and validated by
contract-shape unit tests that assert the correct exit code and JSON. But those
tests **do not run a real harness**, and CI cannot verify that a given harness
actually honors the contract.

- **Tier 1 (full hook-block):** Claude Code (live-verified), plus Codex, Cursor,
  Augment, CodeBuddy, Qwen, Gemini CLI, Copilot, Antigravity, Windsurf
  (documented, not locally verified).
- **Tier 2 (hook-block with caveats):** Hermes (fail-OPEN), Cline (no Windows),
  OpenCode (plugin gaps: subagent/MCP).
- **Tier 3 (MCP gateway only, native tools UNGUARDED):** Kilo, Trae.

The full per-harness matrix, deny mechanisms, caveats, and source citations are
in **`docs/harness-support-matrix.md`**. The Tier-3 native-tool gap and the
Hermes fail-OPEN class are restated as known gaps in §8.

---

## 11. Runtime Hardening (v1.2.0): SPATH, CORR, and install posture (v1.5.0)

v1.2.0 tightened the policy engine and added runtime sensitive-path enforcement.
These controls were not present in the v1.0.0 model. The package-manager nudge
that v1.2.0 originally shipped here was removed in v1.5.0 "Install Posture"
(released publicly as v1.1.0) and replaced by the tool-agnostic install-posture
layer described at the end of this section (see also
[install-posture.md](install-posture.md)).

### SPATH: Sensitive-Path Runtime Enforcement

Beekeeper now blocks agent reads of credential and secret paths that fall
outside the project working directory. The default blocklist
(`DefaultSensitivePaths`, `internal/policy/path.go`) covers paths such as
`~/.ssh`, `~/.aws`, `~/.cargo/credentials`, `.env` globs, and editor MCP config
directories (Cursor/Windsurf), with normalization for Windows alternate data
streams and trailing-dot tricks. In the Sentry, paths are normalized with
`filepath.ToSlash` so backslash paths from Windows ETW match the same rules.

**The merge-ordering invariant (most important property):** in the check
handler, the declarative policy overlay is applied **first**, then the SPATH
(sensitive-path) block, then the install-posture decision, each merged in using
**most-restrictive-wins**. The practical guarantee is that a `package_allowlist`
`allow` escape hatch (§9) can **never downgrade a credential-read block**. The
allowlist can only relax the catalog/engine base decision, which is computed
before the SPATH and posture merges. Install posture is a fail-soft warn by
default rather than a block (an operator can opt an individual rule up to block
with `beekeeper posture enforce <rule> --block`), and because it is merged last
with most-restrictive-wins it can only ADD a warn, never downgrade a catalog,
sensitive-path, or self-protection block above it. The same parity check runs in
the MCP gateway, so a tool call cannot escape SPATH by going through the gateway
instead of the hook.

### CORR: Per-Severity Corroboration and Anti-Poisoning Sanity Bounds

The §3 corroboration model (1 source → warn, 2 → block, 3+ → quarantine) is
extended with **per-severity thresholds**. A `critical`-severity catalog match
can escalate to a block at a lower source count than a low-severity one. Two
anti-poisoning guards protect this stronger escalation:

- **All-versions wildcard guard (ALL-not-ANY):** a per-severity override is only
  honored if *every* non-dissenting match is version-specific. A single injected
  all-versions wildcard (`version: "*"`) cannot, by itself, mask a real
  version-specific match and trigger escalation.
- **Degraded-source suppression:** when the catalog is marked unhealthy
  (`CatalogHealthy=false`), the per-severity overrides are suppressed and the
  engine falls back to the flat default thresholds.

> **Honesty note (audited 2026-06-05; updated post-remediation).**
>
> **Degraded-source escalation (TM-B-01, reassessed 2026-06-06, by design):**
> `ResolveHealthy` gates per-severity escalation on the health of the **canonical
> bumblebee feed**, the only locally-synced, sanity-tracked source (the watch
> daemon writes a degradation flag only for bumblebee). This is intentional: OSV
> and Socket are per-request adapters that degrade to *no-match* (so they cannot
> drive escalation regardless of any "health" signal), and gating escalation on a
> transient OSV/Socket outage would suppress bumblebee's legitimate `critical`
> escalation, weakening true-positive detection, especially offline / on Windows.
> The "degraded source counts at most 0.5 toward corroboration" fractional weight
> once described in §3 is **not implemented, and not planned as a mechanical
> change**: it is a core decision-semantics change, and for *gross* feed poisoning
> it is already covered by the sanity-bound degradation suppression above, while
> *subtle* content-preserving single-entry tamper is the corroboration + signature
> layer's job (TM-B-07, §8). The residual is a *false-positive* single-source block
> on a `critical` entry from a tampered-but-not-sanity-tripping canonical feed, a
> coercion/DoS primitive, not a malicious-allow bypass. A prior change that made
> `ResolveHealthy` loop over all sources was reverted as a no-op (only bumblebee is
> ever present in `state.Sources`) whose comment implied a multi-source degradation
> model that does not exist.
>
> **Signature verification (TM-B-02, partially remediated 2026-06-15, see §14):**
> In the live decision
> path, a Bumblebee entry's "signed" status remains a **presence check**
> (`catalog_signature` is non-empty), **not** an Ed25519 verification. Real
> cryptographic verification (`VerifySignatureWithKey`) is wired only for the
> `beekeeper-self` feed (§6). Production Bumblebee entries are already
> `Signed:false`, so the realistic primitive is a single tampered critical entry
> → single-source false-positive block, not a malicious-allow bypass. Wiring
> Ed25519 verification into the Bumblebee decision path remains tracked for
> remediation. **2026-06-15 hardening (§14 #2):** the local overlay can no longer
> be promoted to a signed source (it is forced `Signed=false`), the catalog index
> is now written owner-only under the self-protected StateDir, the catalog dir is
> `0o700`, and `BEEKEEPER_HOME` can no longer repoint the trust root, so
> tampering the presence byte now requires defeating StateDir self-protection.
> These discrepancies are disclosed here rather than silently
> edited so the audit trail is honest.

### Install posture: package-install hardening (v1.5.0)

Install posture replaced the v1.2.0 package-manager nudge, then grew from a
single warn layer into a three-layer model across the v1.5.0 milestone
(GSD Phases 26-31; publicly released as v1.1.0). This subsection was stale at
the original v1.1.0-era single-layer description; it is refreshed here to
cover all three layers as shipped.

**Layer 1 (hook enforcement).** At the agent pre-exec hook, three tool-agnostic
structural rules evaluate every package install
(`internal/check/posture_adapter.go`, rules in `internal/posture` and
`internal/policy`): release age (a first-publish younger than 24 hours),
lifecycle install scripts, and git or remote-URL dependencies. All three **warn
by default and fail soft**: an unknown answer (a registry timeout, a missing
publish timestamp) warns rather than blocks, so a slow or offline check never
stops a legitimate install. The checks are the same regardless of which package
manager the agent reaches for, and they exec only fixed argv with never-panic,
overflow-guarded file scanners. `SENTRY-009` extends observation past the hook:
the Sentry layer records `sentry_install_observed` audit records for
package-manager installs a monitored process spawns even outside a hooked
harness, or run directly by a person in a terminal — detection-only, it never
evaluates posture or blocks, it only makes an install visible that the hook
could not intercept.

**Layer 2 (`beekeeper posture` read-only view).** `beekeeper posture` prints a
side-by-side comparison of each detected package manager's own configuration
(`.npmrc`, `pnpm-workspace.yaml`, `bunfig.toml`) against the posture Beekeeper
enforces at the hook, naming any gap the package manager's own defaults leave
open. The view is strictly read-only and machine-wide: it never writes
configuration, proven by a byte-for-byte unchanged-after-run test over fixture
config files (IPVIEW-02). The same comparison appears as a read-only card in
the `beekeeper dashboard` TUI.

**Layer 3 (scoped override + per-rule severity).** An operator can opt an
individual rule up from warn to block with `beekeeper posture enforce <rule>
--block` (IPOVR-03); the unknown / fail-soft path still warns even under
block, so a registry outage never blocks an install regardless of the opt-up.
Per-rule opt-up flows **tighten-only** from untrusted (project/env) config
layers — a project layer may raise a rule to block but can never lower one,
mirroring the fail-mode relaxation refusal in §14 finding #4. Separately, an
operator can grant a **posture-scoped** exception with `beekeeper posture
allow <package> --once` or `--always --reason "…"` (IPOVR-01/02): this allow
only silences the posture warn for the named package and is stored in its own
allow list, distinct from the general `package_allowlist` (§9). It can never
downgrade a catalog or corroboration malware block for the same package — a
posture allow and a catalog block are independent decisions, and the catalog
block always wins. Each override writes a distinct `posture_override` audit
record carrying the action taken (`allow_once`, `allow_always`,
`enforce_block`, `enforce_warn`) for the audit trail.

Posture remains a warn layer, not part of the exit-2 block set, except where a
rule has been explicitly opted up to block. The hook's exit-2 blocks are the
corroborated-malicious catalog decision (CORR) and the sensitive-path read
(SPATH); install posture adds a fail-soft warn (or an operator-opted-up block)
on top, never an exit-2 deny by default (see
[install-posture.md](install-posture.md) for the canonical enforcement
boundary).

**Known limitation (see §8 "Zero-Day Agent Tool-Call Semantics"):** install
*parsing* is fail-open for invocation forms the parser does not recognize.
Command-chaining (`&&`, `;`, `|`), leading environment-variable assignments
(`FOO=bar npm install …`), and package managers not in the table (e.g. `deno`,
`mvn`, `nuget`) parse as "no package identified" and so posture does not evaluate
them. SPATH credential-read detection runs independently of this parser.

---

## 12. First-Responder Quarantine and Catalog-to-Sentry Targeting (v1.3.0 post-ship)

The "detection-only first responder" closes the loop from a catalog sync hit to a
reversible quarantine, and feeds flagged artifacts to the Sentry correlation
engine. It introduces two new trust inputs, both reviewed and hardened (security
review 2026-06-12: 0 Critical, 1 High, 3 Medium; all actionable findings
remediated. See
`.planning/quick/260612-f80-detection-only-first-responder-sync-hit-/260612-f80-SECURITY-REVIEW.md`).

### New trust input 1: a Pollen `project_path` becomes a filesystem move source

When auto-quarantine is enabled, a corroborated scan hit moves the installed
artifact (whose on-disk path comes from a Pollen scan record) into a quarantine
directory via `os.Rename`. The move is therefore driven by attacker-influenceable
input (a malicious dependency controls its own install path). Controls:

- **Opt-in plus dry-run by default.** `auto_quarantine` defaults to
  `{enabled:false, dry_run:true, threshold:2}`. A fresh install moves nothing; two
  explicit config changes are required before any rename occurs, and dry-run
  performs zero filesystem mutation.
- **Corroboration gate.** A move only fires at `CorroborationCount >= threshold`
  (default 2 signed sources), so a single compromised catalog source cannot
  weaponize the mover (the §3/§4 2FA principle, applied to the move action).
- **Reversible, human-gated destruction.** Quarantine is a reversible directory
  move plus a `0600` owner-only manifest. The only destructive operation, purge, is
  never automatic: it is gated behind an explicit TUI `[P]` action or a CLI `y/N`
  prompt. Restore (`[R]`) is likewise a human action.
- **Source refusals (F-2/F-8).** The move source must be absolute, must not be a
  symlink/junction/reparse point (rejected via `Lstat` plus a Windows
  reparse-attribute check, closing a TOCTOU confused-deputy redirection), and must
  not be a system-critical root (filesystem/drive roots, `C:\Windows`,
  `Program Files`, the StateDir, or the quarantine directory itself).
- **Restore guard (F-3).** A restored `OriginalPath` is read from the on-disk
  manifest (which lives inside the self-protected StateDir, §9 "Self-Protection").
  The Restore guard rejects any path inside the quarantine directory, any raw `..`
  segment (checked before `filepath.Clean`), and, on Windows, drive-relative
  (`C:foo`), extended-length (`\\?\`), alternate-data-stream (`name:stream`), and
  trailing dot/space forms, so a tampered manifest cannot become an arbitrary-write
  primitive.

### New trust input 2: `sentry-targets.json` tightens live correlation

A corroborated scan hit also records the flagged artifact (name/path/expected
process) into a target list the Sentry daemon consults to tighten correlation on
that process subtree. Controls:

- **Detection-only.** Tightening can only *lower* the credential-access/CLI
  thresholds (more sensitive), never raise or loosen them, and adds no kill,
  isolate, or network-cut action. A nil/empty target list is identical to baseline
  behavior, and the change cannot be inverted into a detection-loosening primitive.
- **Corroboration gate (F-4).** A target is recorded only at
  `CorroborationCount >= threshold`, so a single compromised catalog source cannot
  tighten detection on a legitimate package (which would otherwise enable an
  alert-flood / denial-of-attention abuse).
- **Integrity and availability.** The file is written `0600` with a Windows
  owner-only DACL under the self-protected StateDir, so the agent cannot read or
  write it through the hook. A corrupt file is logged and skipped at startup
  (detection degrades to baseline, never crashes the daemon); a mid-run corruption
  keeps the last-good list.

### Audit redaction invariant (F-1)

The first-responder and cross-reference audit writes route every record through
`audit.RedactRecord` before persistence, matching the redaction chokepoint applied
by all other audit producers, so attacker-influenced package names, reasons, and
paths cannot leak credential-shaped strings into the NDJSON audit log or its remote
sinks.

### Residual

The move source remains attacker-influenceable by design (you cannot quarantine a
thing without naming where it lives); the corroboration gate plus the symlink and
system-root refusals are the controls. Writing the quarantine manifest or
`sentry-targets.json` directly still requires defeating the whole-StateDir
self-protection block (§9), which is out of scope for the monitored agent. Live
Sentry OS-tap escalation is exercised in CI only; the target-list logic itself is
unit-tested.

---

*This document was first published with the Beekeeper v1.0.0 release and has been
refreshed to cover v1.2.0 (Runtime Hardening), v1.3.0 (Multi-Harness Hook
Enforcement and the first-responder quarantine, §12), and v1.4.0 (Adjudicated
Corpus Local Loop, §13). It will be updated again when new threats are identified
or mitigations change. For the vulnerability disclosure process, see
[SECURITY.md](../SECURITY.md).*

---

## 13. Adjudicated Corpus (Local Loop): v1.4.0

The v1.4.0 corpus is local-first, append-only, and owner-only (0600 on Unix;
owner-only DACL on Windows). No corpus data leaves the machine in v1:
`StoreSink.Write` has no `net`, `net/http`, or `os/exec` import, verified by
`TestCorpusStoreHasNoNetworkImports` in `internal/corpus/store_test.go`. The
no-exfil property is a hard requirement under STORE-03 in
`.planning/REQUIREMENTS.md`.

Three residual gaps are acknowledged as out of scope for v1.4.0. Each is an
architectural limitation, not a defect in the local corpus loop. The framing
below continues the v1.0.0 through v1.3.0 honesty precedent (compare §8 "Known
Gaps and Explicit Non-Defenses"): each gap is named, its root cause is stated,
and the architectural mitigation is identified without claiming detection coverage
that does not yet exist.

### SENTRY-008 CI-runner OIDC theft

When tokens are stolen from CI runner process memory on a machine where no
editor or host agent is running, Beekeeper's `isEditorDescendant` ancestry gate
cannot observe the event. The CI runner process is not editor-descended, so the
corpus never receives a record for this class of theft. Architectural mitigation
only: hardened token scoping and short TTLs at the CI level. Out of host scope.

### GitHub API dead-drop exfil

A malicious agent that has already exfiltrated secrets can create a private GitHub
repo or gist as a dead-drop via the GitHub API. A host tool cannot reliably
distinguish a legitimate `gh repo create` from a malicious one that uses stolen
credentials. The corpus captures the outbound network event (SENTRY-003 on first
external connect), but the payload content is out of host scope: only the CI
provider or the GitHub API layer can inspect the repository payload for abuse
signals. Out of host scope.

### DNS-tunnel ingested-but-undetected

DNS query events are captured on Linux (eBPF `udp_sendmsg`/`tcp_sendmsg` kprobe)
and Windows (ETW DNS-Client), but `EvaluateEvent`'s `EventDNSQuery` case is an
explicit no-op. No correlation rule currently consumes these events. DNS-TXT
tunneling is therefore an undetected exfil channel: the corpus ingests the raw
event but produces no alert and no corpus record until a rule is written. This
is consistent with the §8 "Detection-Completeness Gaps" entry for DNS and is
named here because LAUNCH-04 treats it as a residual gap for the corpus layer
specifically.

---

## 14. Security Remediation (2026-06-15)

On 2026-06-15 a system-wide security review was run against the entire codebase:
the threat model above, the full commit history (implementation order and the
recurring fix patterns), and six parallel subsystem audits (policy engine +
pkgparse, check handler + self-protection, MCP gateway + IPC, catalog integrity,
config + audit, corpus + first-responder). The review verified the documented
gaps against the code and surfaced additional, previously-undocumented issues.

**Every finding, High through Low, was remediated the same day** on branch
`security/remediation-260615`. Validation after the fixes: the full Go test suite
(26 packages) is green, both live-binary E2E gates pass (the `internal/check`
`--hook` exit-2 / SPATH / CORR / install-posture gate and the `cmd/beekeeper` corpus moat
loop), the fuzz seed corpus is clean, and cross-platform `go vet` (linux, darwin,
windows) compiles the platform-guarded code. This section records what changed so
sections 1-13 remain accurate; the most contradictory inline claims above are
annotated with pointers here.

### Findings fixed

| # | Sev | Issue (verified in code) | Resolution |
|---|-----|--------------------------|-----------|
| 1 | High | `BEEKEEPER_HOME` repointed the entire trust root (index / policies / state / audit) in any binary, enabling an environment-influence enforcement bypass | Production builds ignore `BEEKEEPER_HOME`; it is honored only under `go test` (`testing.Testing()`) or the `beekeeperhomeoverride` build tag (which the two live-binary E2E harnesses now pass). `internal/platform/dirs.go`. |
| 2 | High | Block decisions trusted an unauthenticated on-disk `Signed` presence byte; the local overlay could be counted as a signed corroborating source | The overlay is forced `Signed=false` in `MultiIndex`; all catalog index/JSON files are written owner-only structurally (`writeFileAtomic`->`SetOwnerOnly`) and the catalog dir is `0o700`, so the on-disk byte cannot be tampered without defeating StateDir self-protection. Cryptographic Bumblebee verification stays future work (TM-B-02; see Residuals). |
| 3 | High | The scheduled `catalogs sync` daemon ignored `dry_run` and hardcoded the threshold -> live quarantine `os.Rename` moves when the operator chose observe-only | The daemon threads `AutoQuarantineDryRun()` (default true) and `AutoQuarantineThreshold()`; `RunFirstResponder`'s corpus branch enforces the dry-run gate in-function. |
| 4 | High | The untrusted (project/env) config layer relaxed LlamaFirewall `fail_mode`/`sample_rate`, defeating the adjacent `Enabled` disable gate | `mergeLlamaFirewallUntrusted` refuses a `fail_mode` relaxation and a `sample_rate` reduction from the untrusted layer. |
| 5 | High | The three Sentry daemons wrote audit records without redaction. The exact fields the redactor targets were persisted verbatim at their source | All daemons (linux/darwin/windows) route records through `RedactRecord`; the two check-handler writers that skipped it now redact too. |
| 6 / 7 | High | Self-protection guards were defeatable: neutering the hook while keeping the marker (`\|\| true`, comment-out, binary repoint), or running mutating subcommands via `sh -c` / `$(...)` / `env` / alias | The hook-entry guard blocks any edit that modifies the marker-bearing invocation (not only removal); the CLI guard recurses into `sh -c`/`bash -c` strings, command substitutions and `env`/alias indirection. StateDir prefix matching resolves a symlinked parent of a not-yet-existing leaf; `ln`/`mklink`/`of=`/`sed -i`/`tee`/`<<<` write forms are covered. |
| 8 | High | The gateway continued with default thresholds (fail-open) when the policies dir was unreadable; `FailOpen` was derivable from the untrusted config layer; the `--allow-remote` gate the docs denied actually exists | An unreadable policies dir now blocks unconditionally regardless of `FailOpen`; the untrusted layer cannot relax `fail_mode`. The `--allow-remote` gate is confirmed present (CLI-only); section 8 corrected. |
| 9 | Med | IPC Unix-socket create->`chmod 0600` TOCTOU window | The socket is created under a restrictive umask so it is never momentarily group/other-accessible; `SO_PEERCRED` + 0600 remain as defense-in-depth. |
| 10 | Med | Gateway request-smuggling: policy evaluated the parsed object while the raw bytes were forwarded (duplicate-key divergence) | The JSON-RPC parser rejects any request whose object (top-level or nested `params`) declares a duplicate key, fail-closed (`-32600`) before forwarding. |
| 11 | Med | Egress allow/deny suffix match had no label boundary (`evilpypi.org` satisfied allow `pypi.org`); host-extraction failures collapsed a block to warn | Matching requires a label boundary; deny matching additionally scans the raw URL when host extraction is ambiguous. |
| 12 | Med | Untrusted config could set remote audit-sink URLs and `corpus.path` (latent exfil/SSRF); sinks did no scheme/SSRF validation | The untrusted layer can no longer set remote-sink endpoints or `corpus.path`; `NewMultiSink` rejects non-`https` and loopback/link-local/private-range hosts. |
| 13 | Med | Self-quarantine version comparison was exact-string (missed `v`-prefix / build-metadata / case variants) | Comparison is normalized (strip leading `v`, strip build metadata, lowercase). |
| 14 | Med | The catalog sanity baseline self-poisoned: a degrading sync re-baselined to the inflated count (and `verify --clear-degraded` cleared to the poisoned value) | While degraded, the baseline `Count` is frozen at the pre-degradation floor. |
| n/a | Low | mmap record-count overflow guard; manual-forward header sanitization (hop-by-hop + `X-Beekeeper-*`); Windows pipe first-instance confirmation; corpus reader fuzz target; flag-value package extraction; overlay `sensitive_path` ADS/trailing-dot normalization; `RedactPatternsWith` helper; `extractBashWriteTargets` `of=`/`sed -i`/`tee`/`<<<`; exit-2 under `--hook` for self-quarantine/setup failures | All addressed. |

### Recurring exploitation pattern (from the commit history)

The review's central finding was a *pattern*: several fixed vulnerability classes
had **live sibling instances** that the original point-fix missed: a boundary-less
suffix/prefix match (fixed once for paths, unfixed for egress hosts), a low-trust
config layer relaxing a safety lever (gated for top-level `fail_mode`, ungated for
LlamaFirewall / audit sinks / `corpus.path`), redaction applied at a consumer but
not the source (Sentry daemons), and symlink/TOCTOU handling fixed for restore but
not move. Each is now lifted toward a structural invariant rather than a per-site
patch.

### Residuals (accepted, with compensating controls)

- **TM-B-02: Bumblebee `Signed` is a presence check, not Ed25519.** No per-source
  Bumblebee verification key is distributed, so the live path still trusts the
  presence byte. The exploitable preconditions are now closed by index integrity
  (owner-only index under the self-protected StateDir, overlay never a signed
  source, `BEEKEEPER_HOME` cannot repoint the tree). `VerifySignatureWithKey`
  exists and is tested; wiring it to a distributed key is the remaining work. The
  realistic residual is a single-source false-positive block (coercion/DoS), not a
  malicious-allow bypass.
- **Self-feed verification re-marshals parsed structs** rather than verifying the
  exact signed bytes (section 6). Not an exploitable forgery primitive (no signing
  key; re-marshal cannot change the semantic entry set; a mismatch fails closed).
  Verifying exact bytes (RawMessage / RFC 8785 JCS) is tracked.
- **Slow sub-threshold sanity staircase.** The #14 fix stops automatic
  re-baselining while degraded, but an attacker who never trips the per-tick delta
  can still grow the catalog slowly across clean ticks. This is the count-delta
  limitation already noted in TM-B-07; corroboration + signatures are the second
  line.
- **Self-quarantine network-warn-continue** (feed unreachable + no fresh cache ->
  warn, not block) is an intentional availability tradeoff (T-09-11); an attacker
  who can blackhole the feed host can suppress a *new* quarantine signal. An
  embedded floor of known-bad versions is possible future hardening.
- **Self-protection is defense-in-depth, not a hard boundary.** The agent runs as
  the owner; the hardened content/shell-string guards raise the bar, but the
  durable control is the StateDir/binary integrity boundary plus a future
  out-of-band hook-integrity check.

### Inline claims superseded by this section

- Section 8 "the second-factor config gate does not exist" -> `--allow-remote`
  exists (CLI-only); residual is plaintext HTTP on a deliberate non-loopback bind.
- Section 8 "Sentry-derived fields ... written verbatim" / "the behavioral-watch
  audit path does not currently route through `RedactRecord`" -> both now redact.
- Section 8 "Project/Env Config Layer Can Relax Fail-Closed Enforcement" ->
  `fail_mode`, LlamaFirewall `fail_mode`/`sample_rate`, remote audit-sink URLs,
  `self_catalog.*`, and `corpus.path` relaxations are now refused from the
  project/env layer (a project config can still *enable* posture-tightening
  features).
- Section 11 honesty note (TM-B-02) -> the presence-byte residual is now gated by
  index integrity and the overlay-as-signed-source vector is closed.

---

## 15. Fleet Push Containment (v1.6.0)

v1.6.0 ("Corpus Flywheel / Team-Enterprise First Responder") is the first time
Beekeeper carries confirmed-malicious signal *between machines*: a machine that
confirms an incident (via catalog corroboration or human adjudication) can push
a signed, minimal envelope to an operator-run aggregator, which fans it out to
every other enrolled machine in the same fleet. This section documents the
whole surface honestly, in the same voice as §10-14: name the boundary, name
what it does and does not protect, credit what a pre-release audit
(`pre-phase36-audit-2026-07-07`) verified sound, and name every residual that
remains after the two findings that audit surfaced (S1, S2); a third, distinct
release-blocker the two-machine E2E itself caught (T-36-FP, the enrollment
fingerprint-pin chain, plan 36-07); and a fourth round of one HIGH plus two
MEDIUM findings a subsequent three-review pass over the Phase 36 diff surfaced
on the enrollment trust anchor itself (NEW-1/T-36-MITM, NEW-2, CQ-1, plan
36-08) — all fixed the same phase (Phase 36, 2026-07-08).

**Everything in this section is opt-in.** An operator who never runs
`beekeeper aggregate serve` and never enrolls a machine has zero fleet-push
attack surface: the push client is disabled by default (`PushConfig.Enabled`),
and a machine that never calls `beekeeper enroll` never holds a client
certificate the aggregator's mTLS listener will accept.

### The 7-route aggregator surface

The aggregator (`internal/aggregate`) exposes exactly seven HTTP routes. All
but the first two require a client certificate that chains to the aggregator's
own CA (`requireClientCert`); there is no eighth, undocumented route, and no
route accepts an unauthenticated destructive action.

| Route | Auth | Purpose |
|-------|------|---------|
| `GET /api/v1/ca.crt` | none (pre-enrollment) | Fetch the org CA certificate so a new machine can compute and confirm its fingerprint before trusting it. |
| `POST /api/v1/enroll` | shared bearer token + CN allowlist (two gates, see below) | Submit a CSR; the aggregator signs it and returns an enrollment certificate. |
| `GET /api/v1/whoami` | mTLS | Enrollment status and revocation check for the calling machine's own certificate. |
| `POST /api/v1/push` | mTLS | Ingest a signed push envelope from a confirming machine. |
| `GET /api/v1/org-key` | mTLS | Distribute the org public signing key; TOFU-pinned by each machine on first fetch. |
| `GET /api/v1/events` | mTLS | Outbound Server-Sent-Events fan-out stream; each subscribed machine receives re-signed push envelopes as they arrive. |
| `GET /api/v1/state` | mTLS | Signed whole-fleet state snapshot, for a machine that reconnects after being offline and needs to catch up rather than replay the live stream. |

### Three trust boundaries

**1. Machine <-> aggregator (enrollment identity).** A machine's identity to
the rest of the fleet is exactly its mTLS certificate CommonName — nothing
else. The root of that identity is the enrollment step itself. Before Phase
36, enrollment was gated by a single org-wide shared bearer token with no
per-machine check: `SignCSR` copied the CSR's CommonName verbatim with no
uniqueness check, and `Store.Add` unconditionally overwrote any existing
record for a MachineID, including a revoked one. One token holder could mint
N distinct CommonNames (Sybil-inflating `source_count` toward the corroboration
enforce threshold) or re-submit a victim's exact CommonName to silently
un-revoke/supersede that victim's enrollment (identity takeover). This is
**S1**, fixed this phase (see "Findings fixed this phase" below): `handleEnroll`
is now a two-gate flow — the shared bearer token proves "you have org access
at all" (coarse), and a new operator-maintained CN allowlist
(`internal/aggregate/allowlist.go`, populated via `beekeeper aggregate allow
<machine-cn>`) proves "you are this specific, pre-authorized machine" (fine) —
and `Store.AddIfAbsentOrRevoked` rejects any enrollment attempt for a CommonName
that is already active and non-revoked, independent of which S1 option gates
the request. Enrollment certificates are valid 365 days; there is no CRL or
OCSP for them, so revocation is app-layer only (`Store.IsRevoked`, reloaded
every 5 seconds from `beekeeper aggregate revoke`'s on-disk writes, union-only
so a stale read can never un-revoke a machine).
`Store.AddIfAbsentOrRevoked` deliberately still lets a *revoked* CommonName
supersede its own record with a fresh active one on re-enrollment (revocation
is not a permanent identity ban at the store layer) — which meant, until this
phase's follow-up fix, that a revoked machine that still held the shared
enrollment token could simply re-enroll and un-revoke itself, because the CN
allowlist itself had no way to shrink at runtime (`aggregate allow` only ever
grew it, loaded once at `Start()`). This is **NEW-2/CQ-1**, closed the same
phase (see "Findings fixed this phase"): `beekeeper aggregate revoke` now also
removes the CommonName from the allowlist, and the allowlist hot-reloads on
the same 5-second ticker as the revocation reload (`Allowlist.Reload`,
replace — not union-only — semantics, so a removed CN actually disappears from
a running aggregator's in-memory allowlist). A revoked machine can therefore
no longer re-enroll until an operator explicitly runs `aggregate allow
<machine-cn>` again. Rotating the shared enrollment token itself, for a fully
compromised fleet, remains an operator responsibility and is not automated by
either fix (residual, see below).

**2. The aggregator org-signing key as a single-point fan-out root.** Every
envelope the aggregator fans out — whether freshly pushed or replayed from
`/api/v1/state` — is re-signed with one org-wide Ed25519 key
(`corpus.LoadOrCreateSigningKey`, generated-or-loaded once at `Start()` and
runtime-loaded from the aggregator's self-protected StateDir, never
committed). This is a deliberate concentration of trust: an attacker who
compromises this one key can forge an arbitrary `watch_and_block` fan-out
envelope to every subscribed machine in the fleet, fleet-wide false-intel
injection. There is no distributed-trust or threshold-signing scheme; the org
key is a single point of failure by design, the same way a CA's root key is.
Each machine fetches and TOFU-pins the org public key on first connect via
`GET /api/v1/org-key` (`corpus.FetchAndPinOrgKey`, wired into
`maybeStartSSESubscribe` this phase). The pin is a plain file write with **no
change-detection**: every subsequent fetch silently reclobbers the pinned key
with whatever the aggregator currently serves. This is an accepted residual
(HARD-06, grace-period dual-key rotation, deferred), not a defect fixed this
phase — see "Residual risks" below.

**3. Enrollment CA fingerprint-pin TOFU.** `beekeeper enroll` requires a
mandatory, typed confirmation of the CA's SHA-256 SPKI fingerprint before it
will trust the CA returned by `GET /api/v1/ca.crt` — there is no flag to skip
this step. What it protects: a network-path attacker who tries to substitute a
different CA at the moment of first enrollment, provided the operator obtained
the real fingerprint out-of-band correctly (e.g. read off the aggregator
operator's console, not copied from the same channel an attacker could also
control). What it does **not** protect against: a compromised aggregator
operator who is honestly running the real CA but issuing certificates for
arbitrary CommonNames — that is exactly the S1 gap fixed this phase, one layer
below the CA itself — nor a stolen or leaked CA private key, for which there is
no CRL/OCSP or other revocation-of-the-CA-itself mechanism. This is the same
class of residual as "no CRL/OCSP for leaf certs" but one level up the chain,
and is named here as a distinct residual (see below), not conflated with it.

*How the pin actually validates, mechanically:* the aggregator's TLS listener
(`buildTLSConfig`, `internal/aggregate/server.go`) presents a two-cert chain
on every handshake — the issued serving leaf **and** the org CA, in that
order. The enrollment client (`buildEnrollmentTLSConfig`,
`internal/corpus/enroll_flow.go`) first finds which presented cert's SPKI
fingerprint matches the operator-confirmed value — the org CA entry, even
though the serving leaf carries its own, different keypair
(`GenerateServingCert` mints a fresh Ed25519 key per invocation) — and then
requires the **leaf** (`rawCerts[0]`, the only cert whose private-key
possession the TLS handshake itself proves) to cryptographically chain to
that fingerprint-matched CA (`x509.Certificate.Verify` against a roots pool
containing only the matched CA). Both checks must pass. This two-part check
closed **NEW-1/T-36-MITM** (HIGH, fixed this phase — see "Findings fixed this
phase"): the CA is served unauthenticated at `GET /api/v1/ca.crt`, so any
on-path attacker can always fetch it; before this fix, VerifyPeerCertificate
accepted the handshake if the pinned fingerprint matched **any** cert in the
presented chain, including the CA entry, without ever checking that the leaf
(the cert the attacker's own TLS session actually held the key for) chained
to it — so an attacker could present `[attacker-controlled leaf, real CA]`
and pass, capturing the bearer token and CSR without ever holding the CA's
private key. Requiring the leaf to verify against the fingerprint-matched CA
means an attacker can still present the real CA (it's public), but cannot
produce a leaf that chains to it.

This mechanical check was also, separately, broken the other way in an
earlier regression the two-machine E2E (36-04) first caught: the listener
presented the serving leaf only (no CA in the chain at all), so a
CA-fingerprint-pinned client could never find *any* match against a real
(non-self-signed-single-cert) deployment — a release-blocker masked by every
unit test's self-signed test double (leaf == CA). Fixed the same phase
(36-07): the listener now appends the CA to the served chain, proven by a
distinct-cert regression test and by the E2E driving the real CA-fingerprint
path with no workaround. The TOFU boundary itself is unchanged by either fix
— the pin still only protects to the extent the operator's out-of-band
fingerprint distribution was not itself tampered with; these fixes make that
pin actually present the cert the operator confirmed (36-07) and actually
require key possession of it, not just its presence in the chain (NEW-1).

### Honest time-to-containment framing

The genuine win of fleet push is **faster containment of an already-confirmed
incident, within an opted-in fleet, for machines that are online and
subscribed.** When machine A corroborates a malicious package (through the
same catalog-corroboration or human-adjudication path that already drives its
own local enforcement) and pushes, every other enrolled, connected machine in
the same fleet receives, verifies, and acts on that signal within seconds,
without waiting for the next scheduled catalog sync against a public feed.

Fleet push is explicitly **not** a broader or more authoritative catalog than
OSV, Socket, or Bumblebee. It carries no new intelligence about packages
nobody in the fleet has seen; it only propagates an incident one machine in
this specific fleet has already confirmed. A machine outside the fleet, or a
fleet member that is offline at push time (until it reconnects and catches up
via `GET /api/v1/state`), gets no benefit at all. The corroboration semantics
that gate local enforcement (§3) still apply identically on the receiving
side — a fleet push does not bypass or lower the bar for a `watch_and_block`
decision, it only changes *how fast* a confirmed decision reaches a sibling
machine.

### Controls verified sound

The pre-Phase-36 audit (`pre-phase36-audit-2026-07-07`) independently
re-verified the following controls against the actual code, not just design
intent. They are credited here, not just the gaps, per this document's
established honesty convention:

- **Fail-closed receive pipeline at every step.** `ReceiveAndActuate`
  (`cmd/beekeeper/fleet_actuate.go`) is an ordered, nine-step rejection chain;
  every step returns before any side effect on failure. A nonce-store that
  fails to open, or errors mid-check, fails **closed** by explicit comment and
  test — nothing is actuated.
- **mTLS identity derived only from the verified certificate CommonName.**
  Both `handlePush` (aggregator ingest) and the enrollment flow derive `cn`
  exclusively from the cert the TLS handshake already verified
  (`leaf.Subject.CommonName`); no client-supplied body field is ever trusted
  for identity.
- **Durable receive-side nonce store (bbolt, Phase 35).** The two-machine
  end-to-end proof (SDEF-04, this phase) exercises this directly: a captured,
  still-fresh envelope replayed after the *receiving* machine's daemon
  restarts is rejected, because the durable store survives the restart.
- **Canonical signing-completeness gate runs before signature verification,
  at both the aggregator and the receiver.** Because `Issuer` is not part of
  the signed bytes, both `push_handler.go` and `fleet_actuate.go` check
  `SigningBlockComplete` before calling `VerifyEnvelopeSignature`, identically
  implemented at both tiers — a malformed signing block cannot slip past
  verification through an incomplete-block edge case.
- **The local overlay can never self-amplify into a signed, fleet-push-worthy
  source.** `buildFleetOverlayEntry` always writes `CatalogSignature: ""`, so
  an unsigned overlay entry is permanently warn-tier and cannot itself become
  the corroborating evidence for another machine's block.
- **The CA can only ever issue leaf certificates.** `GenerateCA` sets
  `MaxPathLenZero: true`, so a compromised or malicious enrollment cannot
  produce a subordinate CA capable of minting more certificates.
- **Both fuzz gates are wired into the release gate, with seed corpora, and
  `-race` runs on all three OSes.** `FuzzParsePushEnvelope` and
  `FuzzParseReceivedEnvelope` are release-blocking CI jobs, not optional
  checks.
- **The S1 and S2 fixes shipped this phase, with adversarial tests.** S1
  (enrollment identity/Sybil + identity-takeover) and S2 (rate-limiter
  ordering DoS, below) are both closed, not merely documented as residuals —
  see "Findings fixed this phase."

### Findings fixed this phase

| # | Sev | Issue (verified in code, audit 2026-07-07) | Resolution (Phase 36) |
|---|-----|---------------------------------------------|------------------------|
| S1 | High | `handleEnroll` was gated only by a single org-wide shared bearer token; `SignCSR` copied the CSR CommonName verbatim with no uniqueness check; `Store.Add` unconditionally overwrote any existing record. One token holder could Sybil-mint N CommonNames or re-enroll (silently un-revoke) a victim's CommonName. | Two-gate enrollment: shared bearer token (coarse, unchanged) **plus** a persisted, operator-maintained CN allowlist (`internal/aggregate/allowlist.go`, `beekeeper aggregate allow <machine-cn>`) gating on `csr.Subject.CommonName` only, never a client-supplied body field. `Store.AddIfAbsentOrRevoked` rejects enrollment for any CommonName that is already active and non-revoked. **CLOSED.** |
| S2 | High | `handlePush` ran the per-machine rate limit **last**, after signature verification and nonce-insert. One enrolled machine flooding validly-signed, unique-nonce envelopes paid full Ed25519-verify cost per rejected request and grew the in-memory `seenNonces` map unboundedly between prune cycles. | `rateLimiter.Allow(cn)` moved to immediately after the CommonName is established from the verified client certificate — before the enrolled/revoked check, before signature verification, before nonce-insert. A flooding machine is now rejected with `429` at the cheapest possible point in the pipeline. **CLOSED.** |
| T-36-FP | High | `buildTLSConfig` presented only the issued serving leaf certificate; `aggregate init` advertises the org **CA's** fingerprint for operator confirmation. A CA-fingerprint-pinned enrollment client could never find a match against a real (distinct-cert) deployment — masked by every unit test's self-signed single-cert double (leaf == CA). Caught by the two-machine E2E (36-04) driving the real, distinct-cert path for the first time. | `buildTLSConfig` now appends the CA to the served chain (`[servingLeaf, CA]`), fails closed if the CA PEM has no CERTIFICATE block. Proven by a distinct-cert regression test (config-shape + full handshake via the real `corpus.Enroll` client) and by the E2E now pinning the real CA fingerprint end to end, no workaround. **CLOSED (36-07).** |
| NEW-1 | High | `VerifyPeerCertificate` accepted the handshake if the pinned fingerprint matched **any** presented cert, including the CA — never checking that `rawCerts[0]` (the leaf whose key possession TLS actually proves) chains to it. Since the CA is served unauthenticated at `GET /api/v1/ca.crt`, an on-path attacker could present `[attacker-leaf, real-CA]`, match on the CA entry, and capture the bearer token + CSR without holding the CA's private key. | The fingerprint-matched cert is now used as the sole root in an `x509.Certificate.Verify` of the leaf (no `DNSName` check — this is a fingerprint pin, not a hostname check). Self-signed single-cert and distinct CA/serving-cert enrollment both still pass; a `[foreign-leaf, real-CA]` handshake is rejected, proven by a negative test that fails if the fix is reverted. **CLOSED (36-08).** |
| NEW-2 | Medium | `Store.AddIfAbsentOrRevoked` intentionally lets a revoked CommonName supersede its own record on re-enrollment, but `aggregate revoke` never removed the CN from the allowlist — a revoked machine that still held the shared enrollment token could re-enroll and un-revoke itself. | `aggregate revoke` now also removes the CommonName from the allowlist. Proven by an integration test: revoke, then a subsequent re-enroll attempt for that CN is denied 403. **CLOSED (36-08).** |
| CQ-1 | Medium | The allowlist was loaded once in `Start()`; `aggregate allow`/`aggregate revoke` on a running daemon had no effect until restart, even though the CLI claimed otherwise. NEW-2 and CQ-1 share one fix. | The allowlist now hot-reloads (`Allowlist.Reload`, full replace semantics — unlike the revocation reload's union-only monotonicity) on the same 5-second ticker as the revocation reload. A malformed/unreadable reload leaves the in-memory set unchanged (never widens access). **CLOSED (36-08).** |

### Residual risks

Consistent with this document's convention of naming every gap rather than
editing it away, the following residuals remain after the S1/S2/NEW-1/NEW-2/CQ-1
fixes above:

- **Overlay-entry signing is deferred; unsigned overlay stays warn-tier
  (HARD-01).** A locally-added overlay entry is never treated as a signed,
  fleet-corroborating source. This is unchanged from the pre-existing overlay
  design (§9) and remains a documented gap, not new to fleet push.
- **No CRL/OCSP for leaf enrollment certs, and no revocation mechanism for
  the CA itself.** These are two distinct residuals (see trust boundary #3
  above). Leaf-cert revocation is app-layer only (`Store.IsRevoked`), bounding
  a stolen-leaf-cert exposure window at up to 365 days if the app-layer
  revocation path is somehow never invoked. There is no transparency
  mechanism for the CA's own key beyond operator vigilance.
- **The aggregator's ingest-side replay defense (`seenNonces`) is in-memory
  only and resets on aggregator restart.** The receive-side (each machine's
  own bbolt nonce store, Phase 35) is durable and survives restart — the SDEF-04
  end-to-end proof exercises exactly this asymmetry, deliberately, to keep it
  visible rather than hide it. A durable aggregator-side ingest store is
  deferred, not shipped this phase.
- **The org-signing key is a single point of trust, and its TOFU pin silently
  reclobbers on every fetch with no change detection (HARD-06, deferred).** See
  trust boundary #2 above. A compromise of the org key is fleet-wide; there is
  no threshold-signing or dual-key rotation grace period yet.
- **The receiver trusts the org-asserted `source_count` for corroboration
  counting, but re-derives the enforcement tier locally and never trusts the
  org-asserted `confidence_tier` label.** This is a precise, deliberate
  distinction, not an oversight: `source_count` is a number carried inside a
  cryptographically verified, org-signed envelope, and is used directly as
  input to corroboration counting. The `confidence_tier` string the envelope
  also carries (for logging/audit convenience) is **never** trusted as a
  pre-computed decision — `ReceiveAndActuate` always recomputes the
  enforcement tier itself, locally, from `source_count`, via
  `policy.ConfidenceTierFromCount` (the same pure function that gates local
  §3 corroboration). It would be inaccurate to describe the receiver as
  "trusting nothing from the aggregator" — it trusts the aggregator's org-signed
  identification of *what* was flagged and by how many sources, and nothing
  about *how the aggregator itself thinks that should be enforced*.
- **The shared enrollment bearer token is not automatically rotated when a
  machine is revoked.** `aggregate revoke` closes the un-revoke vector by
  removing the CommonName from the allowlist (NEW-2/CQ-1, above), which is
  sufficient against a revoked machine that has only its own old credentials.
  It is **not** sufficient against a fully compromised fleet where an attacker
  has learned the shared token itself: that attacker can still attempt
  enrollment under any CommonName an operator has separately allowlisted.
  Rotating the enrollment token for a suspected fleet-wide compromise remains
  an explicit operator responsibility (there is no per-machine enrollment
  secret this phase).

The overall shape of this residual list, post-S1/S2/NEW-1/NEW-2/CQ-1, is
exactly the set CONTEXT.md anticipated: the findings the audit and the
subsequent review pass rated more serious than the roadmap's
originally-planned residuals are now closed; what remains is the
genuinely-deferred, explicitly out-of-scope-this-phase set (overlay signing,
CRL/OCSP, durable ingest replay, org-key rotation, enrollment-token rotation),
each of which trades a named, bounded exposure for shipping v1.6.0 now rather
than gating it on a later hardening band.
