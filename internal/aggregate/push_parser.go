// Package aggregate implements the org aggregator server: mTLS enrollment,
// push-envelope ingestion, fleet corroboration, and per-machine rate
// limiting.
//
// This file contains the bounded JSON decode of an inbound push envelope. It
// is isolated here so that FuzzParsePushEnvelope in push_parser_fuzz_test.go
// can target it precisely without needing a running server, mirroring the
// discipline of internal/gateway/parser.go's ParseMessage.
package aggregate

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/home-beekeeper/beekeeper/internal/corpus"
)

// Push-envelope parser bounds (SDEF-02 fuzz-gate spec).
const (
	maxPushBody      = 1 << 20 // 1MB body cap, matches gateway.maxRequestBody convention
	maxIOCDomains    = 50      // hard cap on IOCs.Domains slice length
	maxPushStringLen = 4096    // hard cap on package ID / version / behavior-hash string fields
)

// parsePushEnvelope decodes and bounds-checks an inbound push envelope from r.
//
// This function performs decode + bounds-checking ONLY. It does NOT perform
// any network, store, or signature verification work — those live in the
// ingestion handler (plan 33-05).
//
// Bounds enforced:
//   - body larger than maxPushBody (1MB)                       → error
//   - empty body / invalid JSON                                → error
//   - missing required PackageOrExtensionID (e.g. `{}` body)   → error
//   - IOCs.Domains longer than maxIOCDomains                   → error
//   - PackageOrExtensionID/Version/BehaviorSignatureHash longer
//     than maxPushStringLen                                    → error
//
// parsePushEnvelope never panics. Every return path is either
// (env, nil) or (corpus.PushEnvelope{}, error) — this is the fuzz contract
// verified by FuzzParsePushEnvelope.
func parsePushEnvelope(r io.Reader) (corpus.PushEnvelope, error) {
	limited := io.LimitReader(r, maxPushBody+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		return corpus.PushEnvelope{}, fmt.Errorf("push envelope: read error: %w", err)
	}
	if len(body) > maxPushBody {
		return corpus.PushEnvelope{}, fmt.Errorf("push envelope: body exceeds %d bytes", maxPushBody)
	}
	if len(body) == 0 {
		return corpus.PushEnvelope{}, errors.New("push envelope: empty body")
	}

	var env corpus.PushEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return corpus.PushEnvelope{}, fmt.Errorf("push envelope: invalid JSON: %w", err)
	}

	if env.Signature.PackageOrExtensionID == "" {
		return corpus.PushEnvelope{}, errors.New("push envelope: package_or_extension_id is required")
	}
	if len(env.Signature.IOCs.Domains) > maxIOCDomains {
		return corpus.PushEnvelope{}, fmt.Errorf("push envelope: IOCs.Domains exceeds %d entries", maxIOCDomains)
	}
	if len(env.Signature.PackageOrExtensionID) > maxPushStringLen {
		return corpus.PushEnvelope{}, fmt.Errorf("push envelope: PackageOrExtensionID exceeds %d bytes", maxPushStringLen)
	}
	if len(env.Signature.Version) > maxPushStringLen {
		return corpus.PushEnvelope{}, fmt.Errorf("push envelope: Version exceeds %d bytes", maxPushStringLen)
	}
	if len(env.Signature.BehaviorSignatureHash) > maxPushStringLen {
		return corpus.PushEnvelope{}, fmt.Errorf("push envelope: BehaviorSignatureHash exceeds %d bytes", maxPushStringLen)
	}

	return env, nil
}
