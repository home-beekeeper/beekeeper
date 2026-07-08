---
phase: 36-end-to-end-two-machine-containment-proof-threat-model-blast-
plan: 06
subsystem: docs
tags: [threat-model, fleet-push, aggregator, mtls, org-key, install-posture, honesty-convention]

# Dependency graph
requires:
  - phase: 36-02
    provides: "S1 enrollment identity hardening (two-gate CN allowlist + AddIfAbsentOrRevoked) — the fix credited/closed in the new S15"
  - phase: 36-03
    provides: "S2 rate-limiter ordering DoS fix — the fix credited/closed in the new S15"
  - phase: 32-35
    provides: "The whole aggregator/enrollment/mTLS/org-key/SSE fan-out/receive surface documented in S15"
provides:
  - "docs/THREAT-MODEL.md section 15 'Fleet Push Containment (v1.6.0)': 7-route aggregator surface table, three named trust boundaries, honest time-to-containment framing, credited sound controls, S1/S2 findings-fixed table, precisely-named residual risks"
  - "docs/THREAT-MODEL.md section 1 Attack Surface Summary: four new High-risk fleet-push rows cross-referenced to section 15"
  - "docs/THREAT-MODEL.md section 8: new 'Destructive Actions Are Unrepresentable in the Fleet-Push Envelope' subsection cross-referenced to section 15"
  - "docs/THREAT-MODEL.md section 11: install-posture subsection refreshed from stale v1.1.0-only framing to the shipped v1.5.0 three-layer state (hook rules + SENTRY-009, posture view, scoped override/per-rule severity)"
affects: [v1.6.0-release-gate, release-docs-sync]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "Section 15 mirrors the section 10-14 structural template (numbered subsections, 'Honesty note'-style disclosure) and the document's established convention: name the gap, state root cause, name the mitigation, never silently edit a discrepancy away"
    - "Precise verified-and-used vs verified-but-re-derived trust framing (source_count vs confidence_tier) stated explicitly to avoid an overclaim regression the document's own honesty convention would flag"

key-files:
  created: []
  modified:
    - docs/THREAT-MODEL.md

key-decisions:
  - "S1 and S2 are framed as CLOSED (not residual) in section 15's 'Findings fixed this phase' table, per the accuracy note in this plan's prompt — both shipped with adversarial tests in 36-02/36-03"
  - "Receiver-trust framing states precisely: source_count is trusted as a cryptographically verified number and used directly for corroboration counting; confidence_tier is never trusted as an asserted label, always re-derived locally via policy.ConfidenceTierFromCount — explicitly avoids the 'trusts nothing from the aggregator' overclaim named in the plan's prohibitions"
  - "Section 11 heading version marker changed from the stale/ambiguous '(v1.1.0)' to '(v1.5.0)' (the GSD milestone that shipped the full three-layer posture model), with the public v1.1.0 release tag called out explicitly alongside it to disambiguate the two numbering lines per the project's known milestone/release-line collision pattern"
  - "Section 1's four new fleet-push rows and section 8's new destructive-action subsection were verified against current source (internal/aggregate/server.go mux registration, push_handler.go, fleet_actuate.go, internal/corpus/action_hint.go) before being written, not just copied from RESEARCH.md, to catch any drift between the audit's findings and what actually shipped in 36-01..36-05"

patterns-established:
  - "Doc-accuracy refresh pattern: before writing an updated claim, re-verify it against current source with a targeted grep/read rather than trusting the phase's RESEARCH.md snapshot verbatim, since RESEARCH.md predates several same-phase code changes (S1/S2 fixes)"

requirements-completed: [SDEF-05]

# Metrics
duration: 25min
completed: 2026-07-08
status: complete
---

# Phase 36 Plan 06: THREAT-MODEL Rewrite — Fleet Push Containment (v1.6.0) Summary

**New docs/THREAT-MODEL.md section 15 honestly documents the entire v1.6.0 fleet-push surface (7 routes, 3 trust boundaries, S1/S2 fixes credited as closed, precise source_count-vs-confidence_tier trust framing, named residuals) plus a refreshed section 11 install-posture (v1.1.0 to v1.5.0) and new section 1/8 cross-references.**

## Performance

- **Duration:** ~25 min
- **Tasks:** 3 completed
- **Files modified:** 1 (docs/THREAT-MODEL.md)

## Accomplishments

- Added top-level `## 15. Fleet Push Containment (v1.6.0)` section covering: the 7-route aggregator surface as a table (route/auth/purpose, verified against `internal/aggregate/server.go`'s actual mux registration); three explicitly named trust boundaries (machine-to-aggregator enrollment identity, the org-signing key as a single-point fan-out root, the enrollment CA fingerprint-pin TOFU); an honest time-to-containment framing (faster containment for confirmed incidents within an opted-in fleet only, explicitly not a broader or more authoritative catalog than OSV); a "Controls verified sound" subsection crediting the fail-closed receive pipeline, mTLS-CN-only identity, durable bbolt nonce store, canonical signing-completeness ordering, warn-tier-only overlay, leaf-only CA, and the release-gated fuzz/`-race` coverage; a "Findings fixed this phase" table framing both S1 (enrollment identity/Sybil + identity-takeover) and S2 (rate-limiter ordering DoS) as CLOSED; and a precisely-worded residual-risks list (overlay signing deferred, no CRL/OCSP for leaf certs or the CA itself, in-memory aggregator ingest replay set, org-key single point of trust with no re-pin change detection, and the exact verified-and-used vs verified-but-re-derived receiver trust distinction for `source_count` vs `confidence_tier`).
- Extended the Table of Contents with the section 15 entry and refreshed the document's top-of-file "Covers" / audit-date / remediation-date lines to include v1.5.0 and v1.6.0.
- Added four new High-risk rows to the section 1 Attack Surface Summary table (fleet-push enrollment, mTLS push ingest, org-key distribution, SSE fan-out/state), each cross-referenced to section 15.
- Added a new `#### Destructive Actions Are Unrepresentable in the Fleet-Push Envelope (v1.6.0)` subsection to section 8, naming the sender-compile-time / aggregator-string-equality / receiver-string-equality triple check and the absence of any purge-related mux route, cross-referenced to section 15.
- Rewrote section 11's "Install posture" subsection from the stale single-layer v1.1.0 description into the three-layer model actually shipped in the v1.5.0 milestone (Phases 26-31): Layer 1 hook enforcement (three rules, unchanged) plus SENTRY-009 detection-only install observation; Layer 2 the read-only `beekeeper posture` comparison view; Layer 3 scoped override (`posture allow`) and per-rule severity/block opt-up (`posture enforce`), including the tighten-only untrusted-layer constraint and the posture-scoped-vs-catalog-block independence guarantee. Updated the section 11 heading and ToC anchor from the ambiguous `(v1.1.0)` marker to `(v1.5.0)`, with the public v1.1.0 release tag called out explicitly to disambiguate the milestone-vs-release-line numbering.

## Task Commits

1. **Task 1: New section 15 "Fleet Push Containment (v1.6.0)"** — `05a9d82` (docs)
2. **Task 2: Section 1 Attack Surface Summary rows + destructive-action note** — `e823117` (docs)
3. **Task 3: Section 11 install-posture refresh (v1.1.0 -> v1.5.0)** — `0497caa` (docs)

## Files Created/Modified

- `docs/THREAT-MODEL.md` — new section 15 (7-route table, three trust boundaries, time-to-containment framing, credited controls, findings-fixed table, residual risks), section 1 four new rows, section 8 new destructive-action subsection, section 11 install-posture refresh, ToC entries, top-of-file version metadata

## Decisions Made

- Framed S1 and S2 as CLOSED, not residual, per the plan's explicit accuracy directive — both were independently confirmed shipped by reading `36-02-SUMMARY.md` / `36-03-SUMMARY.md` frontmatter and re-verifying the actual fix shape against current source (`internal/aggregate/allowlist.go`, `store.go` `AddIfAbsentOrRevoked`, `push_handler.go`'s reordered rate-limit call site) before writing the claim.
- Kept the receiver-trust framing to the precise verified-and-used (`source_count`) vs verified-but-re-derived-never-trusted (`confidence_tier`) distinction throughout, both in section 15's residual-risks list and the section 1 fan-out row, to avoid the "trusts nothing from the aggregator" overclaim the plan explicitly prohibits.
- Disambiguated the section 11 version marker to `(v1.5.0)` (the GSD milestone) while explicitly naming the public `v1.1.0` release tag alongside it, since this project has a known milestone-number-vs-public-release-line collision pattern (a separate, parked GSD milestone was also once tracked as "v1.1.0 Pollen").

## Deviations from Plan

None — plan executed exactly as written. All claims in the new/refreshed sections were independently re-verified against current source (`internal/aggregate/server.go` mux registration, `push_handler.go`, `cmd/beekeeper/fleet_actuate.go`, `internal/corpus/action_hint.go`, `internal/aggregate/allowlist.go`, `store.go`) rather than copied verbatim from `36-RESEARCH.md`, since the research predates the same-phase S1/S2 fixes; no discrepancy was found between the research's projected post-fix state and what actually shipped in 36-02/36-03.

## Issues Encountered

None.

## User Setup Required

None — docs-only change, no external service configuration required.

## Next Phase Readiness

`docs/THREAT-MODEL.md` is current through v1.6.0 (section 15) and v1.5.0 (section 11 refresh). This is the SDEF-05 release-gate documentation deliverable; it does not block any other 36-xx plan. No blockers for the remaining phase 36 plans (36-04 E2E harness, 36-05 blast-radius audit, if not already complete) or for the eventual v1.6.0 release, which will separately require the `/release-docs-sync` checklist (README/SECURITY/docs version bumps across both repos) once the release is actually cut.

---
*Phase: 36-end-to-end-two-machine-containment-proof-threat-model-blast-*
*Completed: 2026-07-08*

## Self-Check: PASSED

- FOUND: `docs/THREAT-MODEL.md`
- FOUND: `.planning/phases/36-end-to-end-two-machine-containment-proof-threat-model-blast-/36-06-SUMMARY.md`
- FOUND commit `05a9d82` (Task 1: section 15)
- FOUND commit `e823117` (Task 2: section 1 + section 8)
- FOUND commit `0497caa` (Task 3: section 11 refresh)
- FOUND commit `f4a002b` (SUMMARY.md + REQUIREMENTS.md)
