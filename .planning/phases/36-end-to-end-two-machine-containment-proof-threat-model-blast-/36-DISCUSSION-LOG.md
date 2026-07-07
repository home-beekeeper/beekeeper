# Phase 36: End-to-End Two-Machine Containment Proof + THREAT-MODEL + Blast-Radius Audit - Discussion Log

> **Audit trail only.** Do not use as input to planning, research, or execution agents.
> Decisions are captured in CONTEXT.md — this log preserves the alternatives considered.

**Date:** 2026-07-07
**Phase:** 36-End-to-End Two-Machine Containment Proof + THREAT-MODEL + Blast-Radius Audit
**Areas discussed:** S1/S2 security-remediation scope, minor hardening folds

Context was seeded by today's pre-Phase-36 audit (memory `pre-phase36-audit-2026-07-07`), all findings verified first-hand against source. The roadmap already locks most of the phase (SDEF-03..06 + the SC-4 blast-radius checks), so only the genuinely-open forks were surfaced.

---

## S1/S2 security-remediation scope

The audit found two HIGH issues MORE serious than the residual risks the roadmap planned to merely document (it anticipated only lower-severity gaps like "unsigned overlay is warn-tier").

| Option | Description | Selected |
|--------|-------------|----------|
| Fix S2 now, document S1 | S2 one-line reorder + test now; S1 (Sybil) documented as residual, fix deferred to a hardening phase | |
| Document both as residual | Roadmap-faithful "first slice": name S1 + S2 as honest known-gaps, confirm §8 guards still hold, defer both fixes | |
| Fix both S1 + S2 now | Expand Phase 36 to remediate S1 (per-machine single-use enrollment secret / CN allowlist + reject re-enroll of active CN) AND S2 (rate-limiter reorder) | ✓ |

**User's choice:** Fix both S1 + S2 now.
**Notes:** Ships the fleet with no Sybil path before public announcement. Larger scope than the roadmap's document-only framing, but the maintainer chose to close the identity/DoS weaknesses rather than carry them as residual risk into a public release. Captured as D-01 in CONTEXT.md.

---

## Minor hardening folds (multi-select)

Tangential to SDEF-03..06 but improve the release gate. (FetchAndPinOrgKey wiring + the mergePushConfig fix were NOT offered here — they are mandatory E2E prerequisites, already in scope.)

| Option | Description | Selected |
|--------|-------------|----------|
| De-flake the 2 flaky tests | TestHandlePushRateLimit429 + TestWatchFirstRunEmptyState → injected clock so the E2E gate can't flake | ✓ |
| Refresh THREAT-MODEL §11 | Install-posture section still says v1.1.0; v1.5.0 shipped — doc-accuracy fix alongside the SDEF-05 rewrite | ✓ |

**User's choice:** Both.
**Notes:** De-flake is partly forced anyway — S2's fix reorders the rate-limit path that `TestHandlePushRateLimit429` covers. Captured as D-06 in CONTEXT.md.

## Claude's Discretion

- FetchAndPinOrgKey wiring point (Enroll vs first-connect subscribe).
- S1 fix mechanism (single-use secret vs CN allowlist).
- E2E aggregator hosting (in-process vs subprocess) + clock-injection seam shape.

## Deferred Ideas

- Overlay-entry signing (warn-tier residual, later hardening band).
- CRL/OCSP for enrollment certs.
- Durable aggregator ingest-side replay store (receive-side is already durable).
- `ReceiveAndActuate` relocation out of `package main`.
- PRD §7 community shared feed / maintained cloud (later milestone).
