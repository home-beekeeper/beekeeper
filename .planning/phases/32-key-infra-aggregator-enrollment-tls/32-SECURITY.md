---
phase: 32
slug: key-infra-aggregator-enrollment-tls
status: verified
threats_total: 17
threats_closed: 17
threats_open: 0
asvs_level: 2
created: 2026-07-01
---

# Phase 32 — Security

> Per-phase security contract: threat register, accepted risks, and audit trail.

---

## Trust Boundaries

| Boundary | Description | Data Crossing |
|----------|-------------|---------------|
| network → machine (future) | Signed push envelopes arrive from the aggregator; signed bytes are the only integrity anchor | PushEnvelope + SigningBlock (Ed25519 signature, nonce, issuedAt) |
| operator → aggregator host | CA + serving keys generated on the aggregator host; CA private key never leaves | Ed25519 private keys (owner-only, 0600) |
| repo → running binary | Key material must never travel in the source tree; only runtime-generated keys on the host are trusted | No key literals in source |
| network → aggregator | Untrusted enrolling machines connect over the network; TLS is the only confidentiality/integrity layer | CSR DER, bearer token, enrollment cert PEM |
| revoked machine → aggregator | A previously-enrolled, now-revoked machine must be rejected even though its cert still chains to the org CA | Client TLS certificate CommonName → revocation-set lookup |
| project repo → config loader | A `.beekeeper/config.json` in a (potentially hostile) project is an untrusted layer; must not redirect aggregator CA/key paths | PushConfig, AggregateConfig (trusted-only) |
| signed envelope → verifier | VerifyEnvelopeSignature is the integrity gate the receive side depends on | PushEnvelope, SigningBlock |
| operator → CLI | Operator runs aggregate init/serve/revoke; machine owner runs enroll; CLI flags + StateDir paths are the configuration surface | CA fingerprint (out-of-band), enrollment bearer token |
| aggregator CA (untrusted on first contact) → machine | On first enrollment the machine has no prior trust in the org CA; the only anchor is the out-of-band fingerprint + typed confirmation | CA fingerprint (operator-distributed) |

---

## Threat Register

| Threat ID | Category | Component | Disposition | Mitigation | Status | Evidence |
|-----------|----------|-----------|-------------|------------|--------|---------|
| T-32-01 | Spoofing/Replay | corpus.canonicalSigningInput | mitigate | nonce+issuedAt committed to signed bytes; captured envelope not replayable | closed | `internal/corpus/signer.go:95` — `canonicalSigningInput(env PushEnvelope, nonce, issuedAt string)`; nonce (16-byte CSPRNG hex) + issuedAt generated at signer.go:144-149 BEFORE signing; returned block carries byte-identical values; tests `TestCanonicalSigningInputRoundTrip` / `TestSignEnvelopeNonceInSignedBytes` prove nonce/ts substitution returns false |
| T-32-02 | Tampering | CorpusSchemaVersion / schema lock | mitigate | 1.0→1.1 bump; SCHEMA-06 lock re-confirmed; TestCorpusSchemaVersion pins value | closed | `internal/corpus/schema_version.go:23` — `const CorpusSchemaVersion = "1.1"`; TestCorpusSchemaVersion pins to literal "1.1"; TestSchemaLockNxConsoleTrace (SCHEMA-06) re-confirmed green with signing absent |
| T-32-03 | Tampering | behavior_signature_hash IPv6 | mitigate | Bracket-aware normalizeNetworkDest; bare IPv6 "::1"→"::1" (not "::" collision) | closed | `internal/corpus/behavior_sig.go:217` — `normalizeNetworkDest`; `strings.Contains(s, "[")` path strips only after closing `]`; non-bracketed path uses `strings.Count(s, ":") == 1` (bare IPv6 with ≥2 colons returned unchanged); `TestNormalizeNetworkDestIPv6` covers all cases in plan |
| T-32-04 | Elevation of Privilege | org CA / org-signing key | mitigate | Keys runtime-generated via ed25519.GenerateKey(rand.Reader) into operator paths, owner-only; no embedded literal | closed | `internal/aggregate/ca.go:40` — `ed25519.GenerateKey(rand.Reader)`; `writeOwnerOnlyKey` at ca.go:252 uses `os.OpenFile(..., 0o600)` + `platform.SetOwnerOnly`; grep for 64-hex key literals in ca.go returns zero matches; TestOrgKeyRuntimeLoad generates key at runtime via t.TempDir() |
| T-32-05 | Spoofing | SignCSR cert issuance | mitigate | csr.CheckSignature rejects forged CSRs; leaf ClientAuth-only, no IsCA; CA MaxPathLenZero blocks intermediate forgery | closed | `internal/aggregate/ca.go:217` — `csr.CheckSignature()` called before issuance; leaf template at ca.go:232-240: `ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}` only, no `IsCA`, no `KeyUsageCertSign`; CA template at ca.go:57-61: `MaxPathLen:0, MaxPathLenZero:true`; TestSignCSR verifies chain + negative CSR-tamper case |
| T-32-06 | Tampering | enrolled-machines.json | mitigate | Owner-only; revoked-set authoritative and durable across reload; unknown machines not implicitly trusted | closed | `internal/aggregate/store.go:107` — `os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)`; `platform.SetOwnerOnly(s.path)` at store.go:118; `IsRevoked` at store.go:160: returns `ok && m.RevokedAt != nil` (unknown ID → false, not trusted); TestRevokePersists confirms durability across reload |
| T-32-07 | Information Disclosure | CA fingerprint | accept | FingerprintHex exposes only public SubjectPublicKeyInfo digest; no secret material; intended for out-of-band pinning | closed | See Accepted Risks Log below |
| T-32-08 | Spoofing | three signing roles | mitigate | Enrollment key at distinct path + distinct pubkey; TestThreeKeyZeroOverlap asserts 3 distinct paths + 3 distinct pubkeys | closed | `internal/corpus/enrollment_test.go:106` — `TestThreeKeyZeroOverlap`: three distinct t.TempDir() paths; `bytes.Equal` false for all three pairs of public keys; `LoadOrCreateEnrollmentKey` at enrollment.go:25 delegates to `LoadOrCreateSigningKey` with different path |
| T-32-09 | Tampering/Replay | VerifyEnvelopeSignature | mitigate | Fail-closed Ed25519 verify; reconstructs committed nonce+issuedAt; tampered nonce/ts/sig/key all return false | closed | `internal/corpus/verify_envelope.go:30` — returns false on: `env.Signing==nil \|\| len(pubKey)==0` (line 32), json error (line 40), hex decode error (line 46), ed25519.Verify false (line 50); `canonicalSigningInput(env, env.Signing.Nonce, env.Signing.IssuedAt)` at line 39; tests `TestVerifyEnvelopeSignatureNonceTamper`, `TestVerifyEnvelopeSignatureIssuedAtTamper`, `TestVerifyEnvelopeSignatureNilSigning`, `TestVerifyEnvelopeSignatureWrongKey` all exercise fail-closed paths |
| T-32-10 | Elevation of Privilege | config trust-root redirection | mitigate | Push/Aggregate blocks merged only from trusted (system/user) layers; mergeUntrusted refuses both with stderr warning; not in BEEKEEPER_* env mapping | closed | `internal/config/layered.go:268,273` — `mergePushConfig` + `mergeAggregateConfig` called only inside `merge()` (trusted path); `mergeUntrusted()` at layered.go:390-406 explicitly refuses `src.Push` and `src.Aggregate` with stderr warning and does NOT update dst; `applyEnvVarsUntrusted` at layered.go:728 contains no BEEKEEPER_ENROLLMENT_TOKEN or BEEKEEPER_AGGREGATE_* mapping; TestAggregateConfigUntrustedLayerIgnored proves project layer cannot redirect ca_key_path |
| T-32-11 | Information Disclosure | plaintext listener / bearer token in clear | mitigate | TLS-required gate: Start refuses to bind without serving cert; no --no-tls; no plaintext serve call | closed | `internal/aggregate/server.go:131-137` — `loadTLSConfig(cfg)` called at top of `Start()` before any net.Listen; returns error before binding if cert absent; `srv.ListenAndServeTLS("", "")` at server.go:188 is the ONLY serve call (comment at line 187 confirms no http.ListenAndServe); TestAggregateServeRefusesWithoutTLS confirms error without port bind |
| T-32-12 | Spoofing | forged client cert | mitigate | ClientCAs pool + VerifyClientCertIfGiven rejects client cert not issued by org CA; TLS 1.3 min; server InsecureSkipVerify=false | closed | `internal/aggregate/server.go:113-119` — `buildTLSConfig`: `ClientAuth: tls.VerifyClientCertIfGiven`, `ClientCAs: pool` (org CA only), `MinVersion: tls.VersionTLS13`; comment at line 118: "InsecureSkipVerify is false by default — never set it here (T-32-12)"; TestBuildTLSConfigTLS13AndPool asserts `tlsCfg.InsecureSkipVerify == false` (server_test.go:242); TestMutualTLSWrongCAClientRejected proves foreign-CA cert rejected |
| T-32-13 | Elevation of Privilege | revoked machine reuse | mitigate | requireClientCert middleware + store.IsRevoked(CommonName) → 403 after chain verify | closed | `internal/aggregate/server.go:171` — `requireClientCert(s.handleWhoami)` wraps the whoami handler; `s.store.IsRevoked(cn)` at server.go:340 returns 403; TestRevokedMachineRejected: enroll machine (200), revoke, whoami (403); TestRevokePersists: revocation survives store reload |
| T-32-14 | Spoofing | unauthenticated enrollment | mitigate | /api/v1/enroll requires constant-time bearer token compare; wrong token → 401 + zero state change | closed | `internal/aggregate/server.go:245` — `subtle.ConstantTimeCompare([]byte(providedToken), []byte(s.cfg.EnrollmentToken)) != 1`; wrong token returns 401 at server.go:246-250 before `store.Add` is reached; EnrollmentToken wired: `config.go:670` (field added), `layered.go:1090-1092` (trusted-merge), `aggregate.go:186-188` (CLI propagation — ENROLL-01 gap closed commit 1ce8d02); TestEnrollWrongTokenRejected + TestAggregateEnrollmentTokenWirePath prove wire path |
| T-32-15 | Spoofing (MITM) | enroll first-contact trust | mitigate | Fingerprint-pinned VerifyPeerCertificate + mandatory typed confirmation; no --skip-verification | closed | `internal/corpus/enroll_flow.go:82` — `buildEnrollmentTLSConfig`: `InsecureSkipVerify: true` PAIRED with `VerifyPeerCertificate` callback returning error on SHA-256(SPKI) mismatch; confirmation at enroll_flow.go:211: `normalizeFingerprint(confirmInput) != normalizeFingerprint(displayedFingerprint)` aborts before POST; no skip path exists; `cmd/beekeeper/aggregate_test.go:51` — `TestEnrollNoSkipVerificationFlag` asserts `--skip-verification`, `--no-confirm`, `--skip-confirm`, `--insecure`, `--no-verify` all absent; TestEnrollFingerprintMismatchAborts + TestEnrollConfirmationRequired |
| T-32-16 | Information Disclosure | accidental plaintext serve | mitigate | aggregate serve has no --no-tls/--insecure flag; Start refuses without cert | closed | `cmd/beekeeper/aggregate.go:227` — NOTE comment: "no --no-tls, --insecure, or plaintext flag (AGG-02, T-32-16)"; Long help at aggregate.go:143: "There is NO --no-tls flag."; `cmd/beekeeper/aggregate_test.go:19` — `TestNoNoTLSFlag` asserts absence of `--no-tls`, `--insecure`, `--plaintext`, `--no-tls-required` on the serve subcommand |
| T-32-17 | Tampering | InsecureSkipVerify misuse | mitigate | InsecureSkipVerify=true ONLY in enroll fingerprint-pinned client paired with VerifyPeerCertificate; absent from all other production files | closed | `internal/corpus/enroll_flow.go:86` — sole occurrence of `InsecureSkipVerify: true` in non-test production code; always at the same assignment as `VerifyPeerCertificate:` callback; `internal/aggregate/server.go:118` — comment: "InsecureSkipVerify is false by default — never set it here"; grep across `internal/aggregate/server.go` and `cmd/beekeeper/` for `InsecureSkipVerify` returns zero production-code matches; `internal/aggregate/server_test.go:242` — `TestBuildTLSConfigTLS13AndPool` asserts server-side `InsecureSkipVerify == false` |

*Status: open · closed*
*Disposition: mitigate (implementation verified) · accept (documented risk) · transfer (third-party)*

---

## Accepted Risks Log

| Risk ID | Threat Ref | Rationale | Accepted By | Date |
|---------|------------|-----------|-------------|------|
| AR-32-01 | T-32-07 | `FingerprintHex` computes `sha256.Sum256(cert.RawSubjectPublicKeyInfo)` — the SHA-256 of the CA's public key DER (SubjectPublicKeyInfo blob), not of any private key or certificate secret. This value is intentionally public: operators distribute it out-of-band to enrolling machines via `beekeeper aggregate init` output so machines can pin the org CA on first contact. The digest is computed over public material only (`cert.RawSubjectPublicKeyInfo`, not `cert.Raw` which includes metadata). No private key bytes or secret material are disclosed. Risk accepted as designed. | security-auditor (claude-sonnet-4-6) | 2026-07-01 |

---

## Security Audit Trail

| Audit Date | Threats Total | Closed | Open | Run By |
|------------|---------------|--------|------|--------|
| 2026-07-01 | 17 | 17 | 0 | claude-sonnet-4-6 (gsd-secure-phase) |

---

## Verification Notes

### T-32-14 (Unauthenticated Enrollment) — ENROLL-01 Gap Closure

The verification phase (`32-VERIFICATION.md`) identified a BLOCKER: `aggregate.Config.EnrollmentToken` was never populated from the CLI or layered config. This rendered `handleEnroll` dead (503 on every CLI invocation). The gap was closed in commit `1ce8d02` via three additive changes:

1. `internal/config/config.go:670` — `EnrollmentToken string` added to `AggregateConfig` struct.
2. `internal/config/layered.go:1090-1092` — `mergeAggregateConfig` merges `EnrollmentToken` from trusted layers (NEVER from `mergeUntrusted`).
3. `cmd/beekeeper/aggregate.go:186-188` — `newAggregateServeCmd()` propagates `cfg.Aggregate.EnrollmentToken` into `aggCfg.EnrollmentToken`.

Test `TestAggregateEnrollmentTokenWirePath` (`internal/config/push_aggregate_config_test.go:268`) proves: trusted-layer token survives merge, untrusted layer cannot inject a token. The constant-time compare (`subtle.ConstantTimeCompare`) at `server.go:245` was present and correct before the gap was identified; the gap was purely the wiring, not the security logic. As of commit `1ce8d02`, T-32-14 is fully closed.

### T-32-12 (Forged Client Cert) — Verified Override

`buildTLSConfig` uses `tls.VerifyClientCertIfGiven` rather than `tls.RequireAndVerifyClientCert`. This is intentional and documented in `32-04-SUMMARY.md`: pre-enrollment machines reach `GET /api/v1/ca.crt` (no cert) and `POST /api/v1/enroll` (bearer-token auth). Protected routes (`GET /api/v1/whoami`, future push routes) are gated by `requireClientCert` middleware which enforces `r.TLS.VerifiedChains != nil`. `TestBuildTLSConfigTLS13AndPool` explicitly asserts `VerifyClientCertIfGiven`. The mitigation is effective for the threat as scoped (forged client cert rejected at TLS handshake for any cert not issued by org CA; routes requiring identity gate on middleware). Override accepted, per `32-VERIFICATION.md`.

---

## Sign-Off

- [x] All 17 threats have a disposition (mitigate / accept)
- [x] Accepted risk T-32-07 documented in Accepted Risks Log
- [x] `threats_open: 0` confirmed
- [x] `status: verified` set in frontmatter

**Approval:** verified 2026-07-01
