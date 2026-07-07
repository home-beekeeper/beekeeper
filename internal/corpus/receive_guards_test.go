package corpus

import (
	"testing"
	"time"
)

func TestSigningBlockComplete(t *testing.T) {
	complete := &SigningBlock{
		Issuer:    "spiffe://beekeeper/machine-01",
		Signature: "base64signaturebytes==",
		IssuedAt:  "2026-07-07T12:00:00Z",
		Nonce:     "cryptorandomnoncebytes",
	}

	tests := []struct {
		name string
		sb   *SigningBlock
		want bool
	}{
		{"nil block", nil, false},
		{"fully populated", complete, true},
		{"missing issuer", &SigningBlock{Signature: complete.Signature, IssuedAt: complete.IssuedAt, Nonce: complete.Nonce}, false},
		{"missing signature", &SigningBlock{Issuer: complete.Issuer, IssuedAt: complete.IssuedAt, Nonce: complete.Nonce}, false},
		{"missing issued_at", &SigningBlock{Issuer: complete.Issuer, Signature: complete.Signature, Nonce: complete.Nonce}, false},
		{"missing nonce", &SigningBlock{Issuer: complete.Issuer, Signature: complete.Signature, IssuedAt: complete.IssuedAt}, false},
		{"zero value", &SigningBlock{}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SigningBlockComplete(tt.sb); got != tt.want {
				t.Errorf("SigningBlockComplete(%+v) = %v, want %v", tt.sb, got, tt.want)
			}
		})
	}
}

func TestEnvelopeFresh(t *testing.T) {
	now := time.Date(2026, 7, 7, 12, 0, 0, 0, time.UTC)
	const maxAgeSec = 900
	const clockSkewSec = 30

	tests := []struct {
		name     string
		issuedAt string
		want     bool
	}{
		{"unparseable timestamp fails closed", "not-a-timestamp", false},
		{"empty timestamp fails closed", "", false},
		{"issued now is fresh", now.Format(time.RFC3339), true},
		{"issued just within max age is fresh", now.Add(-899 * time.Second).Format(time.RFC3339), true},
		{"issued exactly at max age boundary is fresh", now.Add(-maxAgeSec * time.Second).Format(time.RFC3339), true},
		{"issued past max age is stale", now.Add(-901 * time.Second).Format(time.RFC3339), false},
		{"issued slightly in the future within skew is fresh", now.Add(29 * time.Second).Format(time.RFC3339), true},
		{"issued exactly at skew boundary is fresh", now.Add(clockSkewSec * time.Second).Format(time.RFC3339), true},
		{"issued too far in the future is rejected", now.Add(31 * time.Second).Format(time.RFC3339), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := EnvelopeFresh(tt.issuedAt, now, maxAgeSec, clockSkewSec); got != tt.want {
				t.Errorf("EnvelopeFresh(%q, ...) = %v, want %v", tt.issuedAt, got, tt.want)
			}
		})
	}
}
