package aggregate

import (
	"bytes"
	"strings"
	"testing"
)

// TestParsePushEnvelope exercises the bounded decode contract of
// parsePushEnvelope (Task 1, SDEF-02 fuzz-gate plan): every return path is
// either (env, nil) or (corpus.PushEnvelope{}, error) — never a panic.
func TestParsePushEnvelope(t *testing.T) {
	t.Run("valid envelope within bounds", func(t *testing.T) {
		body := `{
			"signature": {
				"package_or_extension_id": "npm:malicious-pkg",
				"version": "1.2.3",
				"behavior_signature_hash": "deadbeef"
			},
			"true_label": "malicious",
			"confidence_tier": "watch",
			"source_count": 1,
			"scope": "org_only",
			"action_hint": "watch_and_block"
		}`
		env, err := parsePushEnvelope(strings.NewReader(body))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if env.Signature.PackageOrExtensionID != "npm:malicious-pkg" {
			t.Errorf("PackageOrExtensionID = %q, want npm:malicious-pkg", env.Signature.PackageOrExtensionID)
		}
		if env.Signature.Version != "1.2.3" {
			t.Errorf("Version = %q, want 1.2.3", env.Signature.Version)
		}
	})

	t.Run("oversized body rejected", func(t *testing.T) {
		oversized := bytes.Repeat([]byte("a"), maxPushBody+1)
		env, err := parsePushEnvelope(bytes.NewReader(oversized))
		if err == nil {
			t.Fatal("expected error for oversized body, got nil")
		}
		if env.Signature.PackageOrExtensionID != "" {
			t.Errorf("expected zero-value env on error, got %+v", env)
		}
	})

	t.Run("empty body rejected", func(t *testing.T) {
		env, err := parsePushEnvelope(strings.NewReader(""))
		if err == nil {
			t.Fatal("expected error for empty body, got nil")
		}
		if env.Signature.PackageOrExtensionID != "" {
			t.Errorf("expected zero-value env on error, got %+v", env)
		}
	})

	t.Run("empty JSON object rejected", func(t *testing.T) {
		env, err := parsePushEnvelope(strings.NewReader("{}"))
		if err == nil {
			t.Fatal("expected error for {}, got nil")
		}
		if env.Signature.PackageOrExtensionID != "" {
			t.Errorf("expected zero-value env on error, got %+v", env)
		}
	})

	t.Run("invalid JSON rejected", func(t *testing.T) {
		env, err := parsePushEnvelope(strings.NewReader("{not json"))
		if err == nil {
			t.Fatal("expected error for invalid JSON, got nil")
		}
		if env.Signature.PackageOrExtensionID != "" {
			t.Errorf("expected zero-value env on error, got %+v", env)
		}
	})

	t.Run("too many IOC domains rejected", func(t *testing.T) {
		var domains []string
		for i := 0; i < maxIOCDomains+1; i++ {
			domains = append(domains, `"evil.example"`)
		}
		body := `{
			"signature": {
				"package_or_extension_id": "npm:malicious-pkg",
				"version": "1.2.3",
				"behavior_signature_hash": "deadbeef",
				"iocs": {"domains": [` + strings.Join(domains, ",") + `]}
			},
			"action_hint": "watch_and_block"
		}`
		env, err := parsePushEnvelope(strings.NewReader(body))
		if err == nil {
			t.Fatal("expected error for over-count IOC domains, got nil")
		}
		if env.Signature.PackageOrExtensionID != "" {
			t.Errorf("expected zero-value env on error, got %+v", env)
		}
	})

	t.Run("oversized PackageOrExtensionID rejected", func(t *testing.T) {
		longID := strings.Repeat("a", maxPushStringLen+1)
		body := `{"signature": {"package_or_extension_id": "` + longID + `", "version": "1.0.0", "behavior_signature_hash": "deadbeef"}, "action_hint": "watch_and_block"}`
		env, err := parsePushEnvelope(strings.NewReader(body))
		if err == nil {
			t.Fatal("expected error for oversized PackageOrExtensionID, got nil")
		}
		if env.Signature.PackageOrExtensionID != "" {
			t.Errorf("expected zero-value env on error, got %+v", env)
		}
	})

	t.Run("oversized Version rejected", func(t *testing.T) {
		longVersion := strings.Repeat("1", maxPushStringLen+1)
		body := `{"signature": {"package_or_extension_id": "npm:x", "version": "` + longVersion + `", "behavior_signature_hash": "deadbeef"}, "action_hint": "watch_and_block"}`
		env, err := parsePushEnvelope(strings.NewReader(body))
		if err == nil {
			t.Fatal("expected error for oversized Version, got nil")
		}
		if env.Signature.PackageOrExtensionID != "" {
			t.Errorf("expected zero-value env on error, got %+v", env)
		}
	})
}
