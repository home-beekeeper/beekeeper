package corpus

import (
	"bytes"
	"strings"
	"testing"
)

func TestParseReceivedEnvelope(t *testing.T) {
	valid := `{
		"signature": {
			"package_or_extension_id": "npm:malicious-pkg",
			"version": "1.2.3",
			"behavior_signature_hash": "deadbeefcafebabe",
			"iocs": {
				"domains": ["evil.example.com"],
				"dns_tunnel_pattern": "*.evil.example.com",
				"dead_drop_pattern": "https://evil.example.com/drop"
			}
		},
		"true_label": "malicious",
		"confidence_tier": "enforce",
		"source_count": 2,
		"scope": "org_only",
		"action_hint": "watch_and_block",
		"signing": {
			"issuer": "spiffe://beekeeper/machine-01",
			"signature": "base64signaturebytes==",
			"issued_at": "2026-07-07T12:00:00Z",
			"nonce": "cryptorandomnoncebytes"
		}
	}`

	t.Run("valid envelope decodes with signature and signing populated", func(t *testing.T) {
		env, err := ParseReceivedEnvelope(strings.NewReader(valid))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if env.Signature.PackageOrExtensionID != "npm:malicious-pkg" {
			t.Errorf("PackageOrExtensionID = %q", env.Signature.PackageOrExtensionID)
		}
		if env.Signing == nil {
			t.Fatal("expected Signing to be populated")
		}
		if env.Signing.Nonce != "cryptorandomnoncebytes" {
			t.Errorf("Signing.Nonce = %q", env.Signing.Nonce)
		}
	})

	t.Run("empty body returns error", func(t *testing.T) {
		_, err := ParseReceivedEnvelope(strings.NewReader(""))
		if err == nil {
			t.Fatal("expected error for empty body")
		}
	})

	t.Run("body over 1MB cap returns error", func(t *testing.T) {
		oversized := bytes.Repeat([]byte("a"), maxReceivedBody+1)
		_, err := ParseReceivedEnvelope(bytes.NewReader(oversized))
		if err == nil {
			t.Fatal("expected error for oversized body")
		}
	})

	t.Run("invalid JSON returns error", func(t *testing.T) {
		_, err := ParseReceivedEnvelope(strings.NewReader("{not json"))
		if err == nil {
			t.Fatal("expected error for invalid JSON")
		}
	})

	t.Run("missing package_or_extension_id returns error", func(t *testing.T) {
		_, err := ParseReceivedEnvelope(strings.NewReader(`{}`))
		if err == nil {
			t.Fatal("expected error for missing package_or_extension_id")
		}
	})

	t.Run("IOCs.Domains beyond cap returns error", func(t *testing.T) {
		var sb strings.Builder
		sb.WriteString(`{"signature":{"package_or_extension_id":"npm:x","iocs":{"domains":[`)
		for i := 0; i < maxReceivedIOCDomains+1; i++ {
			if i > 0 {
				sb.WriteString(",")
			}
			sb.WriteString(`"evil.example.com"`)
		}
		sb.WriteString(`]}}}`)
		_, err := ParseReceivedEnvelope(strings.NewReader(sb.String()))
		if err == nil {
			t.Fatal("expected error for IOCs.Domains beyond cap")
		}
	})

	t.Run("package id beyond field cap returns error", func(t *testing.T) {
		overlong := strings.Repeat("a", maxReceivedStringLen+1)
		body := `{"signature":{"package_or_extension_id":"` + overlong + `"}}`
		_, err := ParseReceivedEnvelope(strings.NewReader(body))
		if err == nil {
			t.Fatal("expected error for oversized package_or_extension_id")
		}
	})

	t.Run("version beyond field cap returns error", func(t *testing.T) {
		overlong := strings.Repeat("a", maxReceivedStringLen+1)
		body := `{"signature":{"package_or_extension_id":"npm:x","version":"` + overlong + `"}}`
		_, err := ParseReceivedEnvelope(strings.NewReader(body))
		if err == nil {
			t.Fatal("expected error for oversized version")
		}
	})

	t.Run("behavior_signature_hash beyond field cap returns error", func(t *testing.T) {
		overlong := strings.Repeat("a", maxReceivedStringLen+1)
		body := `{"signature":{"package_or_extension_id":"npm:x","behavior_signature_hash":"` + overlong + `"}}`
		_, err := ParseReceivedEnvelope(strings.NewReader(body))
		if err == nil {
			t.Fatal("expected error for oversized behavior_signature_hash")
		}
	})

	t.Run("never panics on malformed reader-adjacent input", func(t *testing.T) {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("ParseReceivedEnvelope panicked: %v", r)
			}
		}()
		_, _ = ParseReceivedEnvelope(strings.NewReader(`{"signature":null}`))
	})
}
