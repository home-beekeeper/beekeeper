package aggregate

import (
	"testing"
	"time"

	"github.com/home-beekeeper/beekeeper/internal/corpus"
)

// ---------------------------------------------------------------------------
// signingBlockComplete
// ---------------------------------------------------------------------------

func TestSigningBlockComplete(t *testing.T) {
	complete := &corpus.SigningBlock{
		Issuer:    "machine-01",
		Signature: "deadbeef",
		IssuedAt:  "2026-07-06T12:00:00Z",
		Nonce:     "abc123",
	}

	tests := []struct {
		name string
		sb   *corpus.SigningBlock
		want bool
	}{
		{"nil block", nil, false},
		{"all fields present", complete, true},
		{"empty Issuer", &corpus.SigningBlock{Issuer: "", Signature: "deadbeef", IssuedAt: "2026-07-06T12:00:00Z", Nonce: "abc123"}, false},
		{"empty Signature", &corpus.SigningBlock{Issuer: "machine-01", Signature: "", IssuedAt: "2026-07-06T12:00:00Z", Nonce: "abc123"}, false},
		{"empty IssuedAt", &corpus.SigningBlock{Issuer: "machine-01", Signature: "deadbeef", IssuedAt: "", Nonce: "abc123"}, false},
		{"empty Nonce", &corpus.SigningBlock{Issuer: "machine-01", Signature: "deadbeef", IssuedAt: "2026-07-06T12:00:00Z", Nonce: ""}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := signingBlockComplete(tt.sb); got != tt.want {
				t.Errorf("signingBlockComplete(%+v) = %v, want %v", tt.sb, got, tt.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// envelopeFresh
// ---------------------------------------------------------------------------

func TestEnvelopeFresh(t *testing.T) {
	now := time.Date(2026, 7, 6, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name     string
		issuedAt string
		want     bool
	}{
		{"just now", now.Format(time.RFC3339), true},
		{"5 minutes old", now.Add(-5 * time.Minute).Format(time.RFC3339), true},
		{"exactly at max age", now.Add(-time.Duration(maxPushEnvelopeAgeSec) * time.Second).Format(time.RFC3339), true},
		{"1 second past max age", now.Add(-time.Duration(maxPushEnvelopeAgeSec)*time.Second - time.Second).Format(time.RFC3339), false},
		{"far in the past", now.Add(-24 * time.Hour).Format(time.RFC3339), false},
		{"within clock skew", now.Add(10 * time.Second).Format(time.RFC3339), true},
		{"too far in the future", now.Add(5 * time.Minute).Format(time.RFC3339), false},
		{"unparseable", "not-a-timestamp", false},
		{"empty string", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := envelopeFresh(tt.issuedAt, now); got != tt.want {
				t.Errorf("envelopeFresh(%q, %v) = %v, want %v", tt.issuedAt, now, got, tt.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// seenNonceSet
// ---------------------------------------------------------------------------

func TestSeenNonce(t *testing.T) {
	now := time.Date(2026, 7, 6, 12, 0, 0, 0, time.UTC)

	t.Run("first presentation is not a replay", func(t *testing.T) {
		s := newSeenNonceSet()
		if got := s.SeenThenAdd("nonce-a", now); got != false {
			t.Errorf("first presentation: got replay=%v, want false", got)
		}
	})

	t.Run("repeat within window is a replay", func(t *testing.T) {
		s := newSeenNonceSet()
		s.SeenThenAdd("nonce-b", now)
		if got := s.SeenThenAdd("nonce-b", now.Add(1*time.Minute)); got != true {
			t.Errorf("repeat within window: got replay=%v, want true", got)
		}
	})

	t.Run("distinct nonces do not collide", func(t *testing.T) {
		s := newSeenNonceSet()
		s.SeenThenAdd("nonce-c1", now)
		if got := s.SeenThenAdd("nonce-c2", now); got != false {
			t.Errorf("distinct nonce: got replay=%v, want false", got)
		}
	})

	t.Run("entries older than the window are pruned and no longer treated as replay", func(t *testing.T) {
		s := newSeenNonceSet()
		s.SeenThenAdd("nonce-d", now)
		later := now.Add(time.Duration(maxPushEnvelopeAgeSec)*time.Second + time.Minute)
		if got := s.SeenThenAdd("nonce-d", later); got != false {
			t.Errorf("pruned nonce re-presented: got replay=%v, want false (should have been pruned)", got)
		}
	})
}
