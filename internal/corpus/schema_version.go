package corpus

// CorpusSchemaVersion is the current version of the CorpusRecord JSON schema.
// It is embedded in every CorpusRecord as the corpus_schema_version field.
//
// BREAKING CHANGE WARNING: Bumping this constant is a breaking schema change.
// Any change to the CorpusRecord field set, json tag names, or CorpusScope
// values requires a version bump AND a migration plan before the store can
// accept mixed-version records.
//
// Schema history:
//   - "1.0" — Phase 22 freeze (2026-06-13).
//   - "1.1" — Phase 32 PUSH-01 wire-format fix (2026-07-01): two breaking changes
//     batched into a single bump:
//     (1) canonicalSigningInput now commits nonce+issued_at to the signed bytes
//         (replay prevention; signer.go). Any signed envelope from "1.0" will not
//         verify against the "1.1" signing input — this is intentional.
//     (2) normalizeNetworkDest is now bracket-aware (behavior_sig.go): bare IPv6
//         addresses (e.g. "::1") are preserved unchanged instead of mis-normalizing
//         to "::". Records written under "1.0" retain their old BehaviorSignatureHash;
//         the schema boundary is clean. RESOLVED: the deferred IPv6 issue accepted at
//         the Phase 22 freeze sign-off is now fixed in this bump.
const CorpusSchemaVersion = "1.1"
