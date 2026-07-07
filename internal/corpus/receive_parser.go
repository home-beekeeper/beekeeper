// This file contains the bounded JSON decode of a push envelope received
// over the fleet SSE transport. It is isolated here so that
// FuzzParseReceivedEnvelope in receive_parser_fuzz_test.go can target it
// precisely without needing a running server, mirroring the discipline of
// internal/aggregate/push_parser.go's parsePushEnvelope (and
// internal/gateway/parser.go's ParseMessage before it).
package corpus

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// Receive-side envelope parser bounds (SDEF-01 fuzz-gate spec). These
// mirror internal/aggregate/push_parser.go's maxPushBody/maxIOCDomains/
// maxPushStringLen numeric bounds exactly — declared as package-local
// constants here rather than imported, since internal/aggregate must not be
// imported by internal/corpus (it would invert the existing dependency
// direction, internal/aggregate already imports internal/corpus).
const (
	maxReceivedBody       = 1 << 20 // 1MB body cap, matches aggregate.maxPushBody convention
	maxReceivedIOCDomains = 50      // hard cap on IOCs.Domains slice length
	maxReceivedStringLen  = 4096    // hard cap on package ID / version / behavior-hash string fields
)

// ParseReceivedEnvelope decodes and bounds-checks a push envelope received
// over the fleet SSE transport from r.
//
// This function performs DECODE + BOUNDS-CHECKING ONLY. It does NOT perform
// any network, store, signature-verification, freshness, replay, or
// actuation work — those live in the receive-side actuator pipeline. It
// also does NOT check ActionHint — the string-equality allowlist gate is a
// distinct step in the actuator, independent of this parser, so an
// unrecognized action_hint decodes cleanly here and is rejected downstream.
//
// Bounds enforced:
//   - body larger than maxReceivedBody (1MB)                    → error
//   - empty body / invalid JSON                                 → error
//   - missing required PackageOrExtensionID (e.g. `{}` body)    → error
//   - IOCs.Domains longer than maxReceivedIOCDomains             → error
//   - PackageOrExtensionID/Version/BehaviorSignatureHash longer
//     than maxReceivedStringLen                                 → error
//
// ParseReceivedEnvelope never panics. Every return path is either
// (env, nil) or (PushEnvelope{}, error) — this is the fuzz contract
// verified by FuzzParseReceivedEnvelope.
func ParseReceivedEnvelope(r io.Reader) (PushEnvelope, error) {
	limited := io.LimitReader(r, maxReceivedBody+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		return PushEnvelope{}, fmt.Errorf("received envelope: read error: %w", err)
	}
	if len(body) > maxReceivedBody {
		return PushEnvelope{}, fmt.Errorf("received envelope: body exceeds %d bytes", maxReceivedBody)
	}
	if len(body) == 0 {
		return PushEnvelope{}, errors.New("received envelope: empty body")
	}

	var env PushEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return PushEnvelope{}, fmt.Errorf("received envelope: invalid JSON: %w", err)
	}

	if env.Signature.PackageOrExtensionID == "" {
		return PushEnvelope{}, errors.New("received envelope: package_or_extension_id is required")
	}
	if len(env.Signature.IOCs.Domains) > maxReceivedIOCDomains {
		return PushEnvelope{}, fmt.Errorf("received envelope: IOCs.Domains exceeds %d entries", maxReceivedIOCDomains)
	}
	if len(env.Signature.PackageOrExtensionID) > maxReceivedStringLen {
		return PushEnvelope{}, fmt.Errorf("received envelope: PackageOrExtensionID exceeds %d bytes", maxReceivedStringLen)
	}
	if len(env.Signature.Version) > maxReceivedStringLen {
		return PushEnvelope{}, fmt.Errorf("received envelope: Version exceeds %d bytes", maxReceivedStringLen)
	}
	if len(env.Signature.BehaviorSignatureHash) > maxReceivedStringLen {
		return PushEnvelope{}, fmt.Errorf("received envelope: BehaviorSignatureHash exceeds %d bytes", maxReceivedStringLen)
	}

	return env, nil
}
