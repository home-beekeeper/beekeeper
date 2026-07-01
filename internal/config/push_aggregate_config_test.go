package config

import (
	"testing"
)

// TestPushAggregateTrustedMerge verifies that a user-layer config setting
// aggregate.ca_key_path survives the trusted merge and appears in the merged result.
func TestPushAggregateTrustedMerge(t *testing.T) {
	base := Config{FailMode: FailModeClosed}
	user := Config{
		Aggregate: &AggregateConfig{
			CAKeyPath:  "/state/aggregate/ca.key",
			CACertPath: "/state/aggregate/ca.crt",
			ListenAddr: "127.0.0.1:9000",
		},
		Push: &PushConfig{
			AggregatorURL:     "https://agg.corp.example.com:4100",
			EnrollmentKeyPath: "/state/corpus/corpus-push-enrollment.key",
			PushEnabled:       true,
		},
	}

	merged := merge(base, user)

	if merged.Aggregate == nil {
		t.Fatal("merged Aggregate is nil (want non-nil after trusted merge)")
	}
	if merged.Aggregate.CAKeyPath != "/state/aggregate/ca.key" {
		t.Errorf("merged Aggregate.CAKeyPath = %q, want %q", merged.Aggregate.CAKeyPath, "/state/aggregate/ca.key")
	}
	if merged.Aggregate.CACertPath != "/state/aggregate/ca.crt" {
		t.Errorf("merged Aggregate.CACertPath = %q, want %q", merged.Aggregate.CACertPath, "/state/aggregate/ca.crt")
	}
	if merged.Aggregate.ListenAddr != "127.0.0.1:9000" {
		t.Errorf("merged Aggregate.ListenAddr = %q, want %q", merged.Aggregate.ListenAddr, "127.0.0.1:9000")
	}
	if merged.Push == nil {
		t.Fatal("merged Push is nil (want non-nil after trusted merge)")
	}
	if merged.Push.AggregatorURL != "https://agg.corp.example.com:4100" {
		t.Errorf("merged Push.AggregatorURL = %q, want %q", merged.Push.AggregatorURL, "https://agg.corp.example.com:4100")
	}
	if !merged.Push.PushEnabled {
		t.Error("merged Push.PushEnabled = false, want true")
	}
}

// TestAggregateConfigUntrustedLayerIgnored verifies that a project-layer config
// setting aggregate.ca_key_path does NOT override the user-layer value (T-32-10:
// an untrusted layer must not be able to redirect the trust root).
func TestAggregateConfigUntrustedLayerIgnored(t *testing.T) {
	// User layer sets a legitimate ca_key_path.
	user := Config{
		FailMode: FailModeClosed,
		Aggregate: &AggregateConfig{
			CAKeyPath: "/state/aggregate/ca.key",
		},
	}
	// Project (untrusted) layer tries to redirect ca_key_path to an attacker path.
	project := Config{
		Aggregate: &AggregateConfig{
			CAKeyPath: "/attacker/evil-ca.key",
		},
	}

	// Apply project layer via mergeUntrusted — the redirect must be silently refused.
	merged := mergeUntrusted(user, project, "project")

	if merged.Aggregate == nil {
		t.Fatal("merged Aggregate is nil after mergeUntrusted (want non-nil from user layer)")
	}
	if merged.Aggregate.CAKeyPath != "/state/aggregate/ca.key" {
		t.Errorf("project layer redirected ca_key_path: got %q, want %q",
			merged.Aggregate.CAKeyPath, "/state/aggregate/ca.key")
	}
}

// TestPushConfigUntrustedLayerIgnored verifies that a project-layer config setting
// push.enrollment_key_path does NOT override the user-layer value (T-32-10).
func TestPushConfigUntrustedLayerIgnored(t *testing.T) {
	user := Config{
		FailMode: FailModeClosed,
		Push: &PushConfig{
			EnrollmentKeyPath: "/state/corpus/corpus-push-enrollment.key",
			AggregatorURL:     "https://agg.corp.example.com:4100",
		},
	}
	project := Config{
		Push: &PushConfig{
			EnrollmentKeyPath: "/attacker/stolen-key.key",
			AggregatorURL:     "https://attacker.example.com/collect",
		},
	}

	merged := mergeUntrusted(user, project, "project")

	if merged.Push == nil {
		t.Fatal("merged Push is nil after mergeUntrusted (want non-nil from user layer)")
	}
	if merged.Push.EnrollmentKeyPath != "/state/corpus/corpus-push-enrollment.key" {
		t.Errorf("project layer redirected enrollment_key_path: got %q, want %q",
			merged.Push.EnrollmentKeyPath, "/state/corpus/corpus-push-enrollment.key")
	}
	if merged.Push.AggregatorURL != "https://agg.corp.example.com:4100" {
		t.Errorf("project layer redirected aggregator_url: got %q, want %q",
			merged.Push.AggregatorURL, "https://agg.corp.example.com:4100")
	}
}

// TestAggregateListenAddrDefault verifies that AggregateListenAddr returns
// "0.0.0.0:4100" when Aggregate is nil or ListenAddr is empty.
func TestAggregateListenAddrDefault(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
		want string
	}{
		{
			name: "nil Aggregate",
			cfg:  Config{},
			want: "0.0.0.0:4100",
		},
		{
			name: "empty ListenAddr",
			cfg:  Config{Aggregate: &AggregateConfig{}},
			want: "0.0.0.0:4100",
		},
		{
			name: "custom ListenAddr",
			cfg:  Config{Aggregate: &AggregateConfig{ListenAddr: "127.0.0.1:9000"}},
			want: "127.0.0.1:9000",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.cfg.AggregateListenAddr()
			if got != tc.want {
				t.Errorf("AggregateListenAddr() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestMaxEnvelopeAgeSecDefault verifies that MaxEnvelopeAgeSec returns 900
// when Push is nil or MaxEnvelopeAgeSec is zero.
func TestMaxEnvelopeAgeSecDefault(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
		want int
	}{
		{
			name: "nil Push",
			cfg:  Config{},
			want: 900,
		},
		{
			name: "zero MaxEnvelopeAgeSec",
			cfg:  Config{Push: &PushConfig{}},
			want: 900,
		},
		{
			name: "custom MaxEnvelopeAgeSec",
			cfg:  Config{Push: &PushConfig{MaxEnvelopeAgeSec: 300}},
			want: 300,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.cfg.MaxEnvelopeAgeSec()
			if got != tc.want {
				t.Errorf("MaxEnvelopeAgeSec() = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestMergePushConfigSrcWinsNonZero verifies the src-wins-if-nonzero field merging
// for PushConfig (a second trusted layer may override individual fields).
func TestMergePushConfigSrcWinsNonZero(t *testing.T) {
	base := &PushConfig{
		AggregatorURL:     "https://agg.corp.example.com:4100",
		EnrollmentKeyPath: "/state/corpus/corpus-push-enrollment.key",
		MaxEnvelopeAgeSec: 900,
	}
	override := &PushConfig{
		MaxEnvelopeAgeSec: 300, // only override age
	}
	merged := mergePushConfig(base, override)

	if merged.AggregatorURL != "https://agg.corp.example.com:4100" {
		t.Errorf("AggregatorURL overwritten unexpectedly: got %q", merged.AggregatorURL)
	}
	if merged.MaxEnvelopeAgeSec != 300 {
		t.Errorf("MaxEnvelopeAgeSec = %d, want 300", merged.MaxEnvelopeAgeSec)
	}
}

// TestMergeAggregateConfigSrcWinsNonZero verifies the src-wins-if-nonzero field
// merging for AggregateConfig (a second trusted layer may override individual fields).
func TestMergeAggregateConfigSrcWinsNonZero(t *testing.T) {
	base := &AggregateConfig{
		CAKeyPath:  "/state/aggregate/ca.key",
		CACertPath: "/state/aggregate/ca.crt",
		ListenAddr: "0.0.0.0:4100",
	}
	override := &AggregateConfig{
		ListenAddr: "127.0.0.1:4200", // only override listen addr
	}
	merged := mergeAggregateConfig(base, override)

	if merged.CAKeyPath != "/state/aggregate/ca.key" {
		t.Errorf("CAKeyPath overwritten unexpectedly: got %q", merged.CAKeyPath)
	}
	if merged.ListenAddr != "127.0.0.1:4200" {
		t.Errorf("ListenAddr = %q, want %q", merged.ListenAddr, "127.0.0.1:4200")
	}
}

// TestPushAggregateJSONRoundTrip verifies that PushConfig and AggregateConfig
// serialize/deserialize correctly from JSON (the config file format).
func TestPushAggregateJSONRoundTrip(t *testing.T) {
	raw := `{
		"push": {
			"aggregator_url": "https://agg.corp.example.com:4100",
			"enrollment_key_path": "/state/corpus/corpus-push-enrollment.key",
			"push_enabled": true,
			"max_envelope_age_sec": 300
		},
		"aggregate": {
			"ca_key_path": "/state/aggregate/ca.key",
			"listen_addr": "0.0.0.0:4100"
		}
	}`
	var cfg Config
	if err := unmarshalConfig([]byte(raw), &cfg); err != nil {
		t.Fatalf("unmarshalConfig: %v", err)
	}
	if cfg.Push == nil {
		t.Fatal("Push is nil after JSON unmarshal")
	}
	if cfg.Push.AggregatorURL != "https://agg.corp.example.com:4100" {
		t.Errorf("Push.AggregatorURL = %q", cfg.Push.AggregatorURL)
	}
	if !cfg.Push.PushEnabled {
		t.Error("Push.PushEnabled = false, want true")
	}
	if cfg.Push.MaxEnvelopeAgeSec != 300 {
		t.Errorf("Push.MaxEnvelopeAgeSec = %d, want 300", cfg.Push.MaxEnvelopeAgeSec)
	}
	if cfg.Aggregate == nil {
		t.Fatal("Aggregate is nil after JSON unmarshal")
	}
	if cfg.Aggregate.CAKeyPath != "/state/aggregate/ca.key" {
		t.Errorf("Aggregate.CAKeyPath = %q", cfg.Aggregate.CAKeyPath)
	}
	if cfg.Aggregate.ListenAddr != "0.0.0.0:4100" {
		t.Errorf("Aggregate.ListenAddr = %q", cfg.Aggregate.ListenAddr)
	}
}

// TestAggregateEnrollmentTokenWirePath closes the ENROLL-01 gap: the enrollment
// bearer token must flow from a trusted config layer into the merged config (so the
// serve command can hand it to the server), must round-trip through JSON, and must
// NOT be settable by an untrusted (project/env) layer — an injected token would let
// a poisoned repo mint fleet certs (T-32-10).
func TestAggregateEnrollmentTokenWirePath(t *testing.T) {
	// 1. Trusted merge: a user layer's enrollment_token survives into the merged config.
	base := Config{FailMode: FailModeClosed}
	user := Config{
		Aggregate: &AggregateConfig{
			CAKeyPath:       "/state/aggregate/ca.key",
			EnrollmentToken: "s3cret-fleet-token",
		},
	}
	merged := merge(base, user)
	if merged.Aggregate == nil {
		t.Fatal("merged Aggregate is nil (want non-nil after trusted merge)")
	}
	if merged.Aggregate.EnrollmentToken != "s3cret-fleet-token" {
		t.Errorf("trusted merge dropped EnrollmentToken: got %q, want %q",
			merged.Aggregate.EnrollmentToken, "s3cret-fleet-token")
	}

	// 2. JSON round-trip: enrollment_token deserializes from the config file format.
	raw := `{"aggregate":{"enrollment_token":"file-token"}}`
	var cfg Config
	if err := unmarshalConfig([]byte(raw), &cfg); err != nil {
		t.Fatalf("unmarshalConfig: %v", err)
	}
	if cfg.Aggregate == nil || cfg.Aggregate.EnrollmentToken != "file-token" {
		t.Fatalf("JSON round-trip lost enrollment_token: %+v", cfg.Aggregate)
	}

	// 3. Untrusted refusal: a project layer must not OVERRIDE a trusted token...
	trusted := Config{
		FailMode:  FailModeClosed,
		Aggregate: &AggregateConfig{EnrollmentToken: "trusted-token"},
	}
	project := Config{
		Aggregate: &AggregateConfig{EnrollmentToken: "attacker-token"},
	}
	after := mergeUntrusted(trusted, project, "project")
	if after.Aggregate == nil {
		t.Fatal("merged Aggregate is nil after mergeUntrusted (want the trusted value)")
	}
	if after.Aggregate.EnrollmentToken != "trusted-token" {
		t.Errorf("untrusted layer overrode EnrollmentToken: got %q, want %q",
			after.Aggregate.EnrollmentToken, "trusted-token")
	}

	// ...and must not INJECT one where the trusted layers set none.
	noToken := Config{FailMode: FailModeClosed}
	injected := mergeUntrusted(noToken, project, "project")
	if injected.Aggregate != nil && injected.Aggregate.EnrollmentToken != "" {
		t.Errorf("untrusted layer injected EnrollmentToken from nothing: got %q",
			injected.Aggregate.EnrollmentToken)
	}
}
