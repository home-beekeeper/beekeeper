// aggregate_test.go — flag-absence guard tests for the aggregate and enroll commands.
//
// These tests assert the ABSENCE of prohibited security-weakening flags:
//   - aggregate serve must NOT have --no-tls / --insecure (AGG-02, T-32-16)
//   - enroll must NOT have --skip-verification / --no-confirm (T-32-15)
//
// They also verify command registration (AGG-01) and required-flag enforcement.
package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
)

// TestNoNoTLSFlag asserts that 'beekeeper aggregate serve' does NOT register a
// --no-tls or --insecure flag (AGG-02, T-32-16). A plaintext aggregator is
// prohibited; the serve command must fail before binding if TLS material is absent.
func TestNoNoTLSFlag(t *testing.T) {
	aggregateCmd := newAggregateCmd()

	// Find the serve subcommand.
	serveCmd := findSubcommand(aggregateCmd, "serve")
	if serveCmd == nil {
		t.Fatal("newAggregateCmd: 'serve' subcommand not found")
	}

	// Assert absence of prohibited flags.
	if f := serveCmd.Flags().Lookup("no-tls"); f != nil {
		t.Error("aggregate serve: --no-tls flag must NOT be registered (AGG-02, T-32-16)")
	}
	if f := serveCmd.Flags().Lookup("insecure"); f != nil {
		t.Error("aggregate serve: --insecure flag must NOT be registered (AGG-02, T-32-16)")
	}
	if f := serveCmd.Flags().Lookup("plaintext"); f != nil {
		t.Error("aggregate serve: --plaintext flag must NOT be registered (AGG-02, T-32-16)")
	}
	if f := serveCmd.Flags().Lookup("no-tls-required"); f != nil {
		t.Error("aggregate serve: --no-tls-required flag must NOT be registered (AGG-02, T-32-16)")
	}

	// Assert that --listen IS registered (expected).
	if f := serveCmd.Flags().Lookup("listen"); f == nil {
		t.Error("aggregate serve: --listen flag must be registered")
	}
}

// TestEnrollNoSkipVerificationFlag asserts that 'beekeeper enroll' does NOT register
// a --skip-verification or --no-confirm flag (T-32-15). The typed confirmation is
// mandatory with no bypass.
func TestEnrollNoSkipVerificationFlag(t *testing.T) {
	enrollCmd := newEnrollCmd()

	// Assert absence of skip-verification variants.
	if f := enrollCmd.Flags().Lookup("skip-verification"); f != nil {
		t.Error("enroll: --skip-verification flag must NOT be registered (T-32-15)")
	}
	if f := enrollCmd.Flags().Lookup("no-confirm"); f != nil {
		t.Error("enroll: --no-confirm flag must NOT be registered (T-32-15)")
	}
	if f := enrollCmd.Flags().Lookup("skip-confirm"); f != nil {
		t.Error("enroll: --skip-confirm flag must NOT be registered (T-32-15)")
	}
	if f := enrollCmd.Flags().Lookup("insecure"); f != nil {
		t.Error("enroll: --insecure flag must NOT be registered (T-32-15)")
	}
	if f := enrollCmd.Flags().Lookup("no-verify"); f != nil {
		t.Error("enroll: --no-verify flag must NOT be registered (T-32-15)")
	}

	// Assert required flags ARE registered.
	requiredFlags := []string{"aggregator", "ca-fingerprint", "token"}
	for _, name := range requiredFlags {
		if f := enrollCmd.Flags().Lookup(name); f == nil {
			t.Errorf("enroll: --%s flag must be registered", name)
		}
	}
}

// TestAggregateAndEnrollRegistered verifies that newRootCmd has both 'aggregate' and
// 'enroll' commands, and that 'aggregate' has init/serve/revoke subcommands (AGG-01).
func TestAggregateAndEnrollRegistered(t *testing.T) {
	root := newRootCmd()

	// Verify 'aggregate' command is registered.
	aggregateCmd := findSubcommand(root, "aggregate")
	if aggregateCmd == nil {
		t.Fatal("newRootCmd: 'aggregate' command not registered (AGG-01)")
	}

	// Verify 'enroll' command is registered.
	if findSubcommand(root, "enroll") == nil {
		t.Fatal("newRootCmd: 'enroll' command not registered (AGG-01)")
	}

	// Verify aggregate subcommands.
	expectedSubs := []string{"init", "serve", "revoke"}
	for _, sub := range expectedSubs {
		if findSubcommand(aggregateCmd, sub) == nil {
			t.Errorf("newAggregateCmd: subcommand %q not registered (AGG-01)", sub)
		}
	}
}

// TestEnrollRequiredFlags verifies that 'beekeeper enroll' returns an error when
// invoked without --aggregator, --ca-fingerprint, or --token (fail-closed).
func TestEnrollRequiredFlags(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{
			name: "no flags",
			args: []string{},
		},
		{
			name: "missing ca-fingerprint and token",
			args: []string{"--aggregator", "https://agg.example.com:4100"},
		},
		{
			name: "missing token",
			args: []string{"--aggregator", "https://agg.example.com:4100", "--ca-fingerprint", "AB:CD"},
		},
		{
			name: "missing aggregator",
			args: []string{"--ca-fingerprint", "AB:CD", "--token", "tok"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Build a root command and invoke enroll with the given args.
			root := newRootCmd()
			root.SetArgs(append([]string{"enroll"}, tc.args...))
			// SilenceErrors so the test output is not polluted.
			root.SilenceErrors = true
			root.SilenceUsage = true

			if err := root.Execute(); err == nil {
				t.Errorf("enroll %v: expected error for missing required flags, got nil", tc.args)
			}
		})
	}
}

// TestAggregateInitRequiresOrg verifies that 'beekeeper aggregate init' requires --org.
func TestAggregateInitRequiresOrg(t *testing.T) {
	root := newRootCmd()
	root.SetArgs([]string{"aggregate", "init"})
	root.SilenceErrors = true
	root.SilenceUsage = true

	if err := root.Execute(); err == nil {
		t.Error("aggregate init without --org: expected error, got nil")
	}
}

// TestAggregateAllow verifies that 'beekeeper aggregate allow <machine-cn>'
// (S1 fix, D-01, T-36-S1) persists the given CommonName to the
// StateDir-relative allowlist.json, and that running it twice (idempotent)
// leaves a single entry.
func TestAggregateAllow(t *testing.T) {
	home := t.TempDir()
	t.Setenv("BEEKEEPER_HOME", home)

	root := newRootCmd()
	root.SetArgs([]string{"aggregate", "allow", "test-machine-cn"})
	root.SilenceErrors = true
	root.SilenceUsage = true
	if err := root.Execute(); err != nil {
		t.Fatalf("aggregate allow test-machine-cn: %v", err)
	}

	allowlistPath := filepath.Join(home, "beekeeper", "aggregate", "allowlist.json")
	data, err := os.ReadFile(allowlistPath)
	if err != nil {
		t.Fatalf("read allowlist file %q: %v", allowlistPath, err)
	}
	var cns []string
	if err := json.Unmarshal(data, &cns); err != nil {
		t.Fatalf("parse allowlist file: %v", err)
	}
	if len(cns) != 1 || cns[0] != "test-machine-cn" {
		t.Errorf("allowlist contents: got %v, want [\"test-machine-cn\"]", cns)
	}

	// Idempotent: running allow again for the same CN must not duplicate it.
	root2 := newRootCmd()
	root2.SetArgs([]string{"aggregate", "allow", "test-machine-cn"})
	root2.SilenceErrors = true
	root2.SilenceUsage = true
	if err := root2.Execute(); err != nil {
		t.Fatalf("aggregate allow test-machine-cn (second run): %v", err)
	}
	data, err = os.ReadFile(allowlistPath)
	if err != nil {
		t.Fatalf("read allowlist file after second run: %v", err)
	}
	cns = nil
	if err := json.Unmarshal(data, &cns); err != nil {
		t.Fatalf("parse allowlist file after second run: %v", err)
	}
	if len(cns) != 1 {
		t.Errorf("allowlist after re-adding same CN: got %d entries, want 1: %v", len(cns), cns)
	}
}

// findSubcommand returns the subcommand with the given name or nil.
func findSubcommand(parent *cobra.Command, name string) *cobra.Command {
	for _, sub := range parent.Commands() {
		if sub.Name() == name {
			return sub
		}
	}
	return nil
}
