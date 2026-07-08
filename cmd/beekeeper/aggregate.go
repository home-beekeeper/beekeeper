// aggregate.go — Cobra wiring for the 'beekeeper aggregate' command family.
//
// Subcommands: init (CA bootstrap), serve (aggregator daemon), revoke (machine revocation).
// All business logic lives in internal/aggregate. This file is thin Cobra wiring only,
// per the architecture constraint in CLAUDE.md.
//
// AGG-01: 'beekeeper aggregate serve' runs the plan-32-04 server from the same binary.
// AGG-02: aggregate serve enforces TLS — there is NO --no-tls / --insecure flag here
// or in internal/aggregate/server.go. The aggregator refuses to start without a cert.
package main

import (
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/home-beekeeper/beekeeper/internal/aggregate"
	"github.com/home-beekeeper/beekeeper/internal/platform"
)

// newAggregateCmd returns the parent 'beekeeper aggregate' command with init/serve/revoke/allow
// subcommands. This mirrors the newGatewayCmd structure (main.go:1386) per AGG-01.
func newAggregateCmd() *cobra.Command {
	aggregateCmd := &cobra.Command{
		Use:   "aggregate",
		Short: "Manage the Beekeeper org fleet aggregator",
		Long: `Manage the Beekeeper org fleet aggregator — the self-hosted hub that enrolls
machines into the fleet and (in later phases) aggregates push telemetry.

Subcommands:
  init   — bootstrap the org CA keypair + aggregator serving cert (run once on the aggregator host)
  serve  — start the aggregator daemon (foreground, Ctrl+C to stop; TLS required)
  revoke — revoke a machine's enrollment (marks it in the enrolled-machines registry)
  allow  — pre-authorize a machine CommonName for enrollment (S1 fix: CN allowlist gate)`,
	}
	aggregateCmd.AddCommand(
		newAggregateInitCmd(),
		newAggregateServeCmd(),
		newAggregateRevokeCmd(),
		newAggregateAllowCmd(),
	)
	return aggregateCmd
}

// newAggregateInitCmd bootstraps the org CA and aggregator serving certificate.
// Run once on the aggregator host before starting 'aggregate serve'.
func newAggregateInitCmd() *cobra.Command {
	var org, hostname string
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Bootstrap the org CA keypair and aggregator serving certificate",
		Long: `Bootstrap the org CA keypair and aggregator serving certificate on the aggregator host.

This command generates three artifacts in <StateDir>/aggregate/:
  ca.key          — org CA private key (owner-only, 0600; stays on aggregator host)
  ca.crt          — org CA self-signed certificate (PEM; distribute out-of-band)
  aggregator.key  — aggregator TLS serving private key (owner-only, 0600)
  aggregator.crt  — aggregator TLS serving certificate (PEM; issued by org CA)

After init, distribute the CA fingerprint printed below to all machines via a
secure out-of-band channel (Slack, email, etc.) before running 'beekeeper enroll'.

Refusing to overwrite an existing ca.key. Delete it manually to re-initialize.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			stateDir, err := platform.StateDir()
			if err != nil {
				return fmt.Errorf("aggregate init: resolve state directory: %w", err)
			}
			aggDir := filepath.Join(stateDir, "aggregate")

			caKeyPath := filepath.Join(aggDir, "ca.key")
			caCertPath := filepath.Join(aggDir, "ca.crt")
			servingKeyPath := filepath.Join(aggDir, "aggregator.key")
			servingCertPath := filepath.Join(aggDir, "aggregator.crt")

			// Refuse to overwrite existing CA key (operator must delete manually).
			if _, statErr := os.Stat(caKeyPath); statErr == nil {
				return fmt.Errorf(
					"aggregate init: CA key already exists at %q — delete it manually to re-initialize.\n"+
						"WARNING: re-initializing invalidates all enrolled machine certificates.",
					caKeyPath)
			}

			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "Generating org CA keypair for %q...\n", org)
			caDER, err := aggregate.GenerateCA(org, caKeyPath, caCertPath)
			if err != nil {
				return fmt.Errorf("aggregate init: generate org CA: %w", err)
			}
			fmt.Fprintf(out, "  CA key:  %s\n  CA cert: %s\n", caKeyPath, caCertPath)

			// Load the CA key to sign the serving cert.
			caPriv, _, err := aggregate.LoadCA(caKeyPath, caCertPath)
			if err != nil {
				return fmt.Errorf("aggregate init: reload CA after generation: %w", err)
			}

			fmt.Fprintf(out, "Generating aggregator serving certificate (hostname: %q)...\n", hostname)
			if err := aggregate.GenerateServingCert(caPriv, caDER, hostname, servingKeyPath, servingCertPath); err != nil {
				return fmt.Errorf("aggregate init: generate serving cert: %w", err)
			}
			fmt.Fprintf(out, "  Serving key:  %s\n  Serving cert: %s\n", servingKeyPath, servingCertPath)

			// Print the CA fingerprint for out-of-band distribution.
			fp, err := aggregate.FingerprintHex(caDER)
			if err != nil {
				return fmt.Errorf("aggregate init: compute CA fingerprint: %w", err)
			}
			fmt.Fprintf(out,
				"\nOrg CA fingerprint (distribute out-of-band to all machines):\n  %s\n\n"+
					"Machines enroll with:\n  beekeeper enroll --aggregator <url> --ca-fingerprint %q --token <token>\n",
				fp, fp)

			return nil
		},
	}
	cmd.Flags().StringVar(&org, "org", "", "Organization name for the org CA certificate (required)")
	cmd.Flags().StringVar(&hostname, "hostname", "localhost", "Hostname or IP for the aggregator serving certificate SAN")
	_ = cmd.MarkFlagRequired("org")
	return cmd
}

// newAggregateServeCmd starts the aggregator daemon (foreground until Ctrl+C).
//
// AGG-02: There is NO --no-tls / --insecure flag. The aggregator requires a valid
// serving cert and CA cert before binding any port. See internal/aggregate/server.go
// for the TLS-required startup gate.
func newAggregateServeCmd() *cobra.Command {
	var listenAddr string
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Start the org fleet aggregator daemon (enrollment + push ingestion; Ctrl+C to stop)",
		Long: `Start the Beekeeper org fleet aggregator daemon (foreground, Ctrl+C to stop).

The aggregator serves over mutual TLS only. It requires a valid org CA certificate
and aggregator serving cert/key before starting. Run 'beekeeper aggregate init' to
generate them.

There is NO --no-tls flag. A plaintext aggregator is a security non-starter (AGG-02):
the enrollment token would travel in cleartext, allowing any network observer to
enroll arbitrary machines into the fleet.

Default listen address: 0.0.0.0:4100 (configurable via --listen or aggregate.listen_addr in config).`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			stateDir, err := platform.StateDir()
			if err != nil {
				return fmt.Errorf("aggregate serve: resolve state directory: %w", err)
			}
			aggDir := filepath.Join(stateDir, "aggregate")

			// CODE-05: load layered config (system → user → project → env → flags).
			cfg, err := resolveConfig(cmd)
			if err != nil {
				return fmt.Errorf("aggregate serve: load config: %w", err)
			}

			// Resolve aggregate/* paths: prefer config values; fall back to StateDir defaults.
			aggCfg := aggregate.Config{
				ListenAddr: listenAddr,
			}
			if cfg.Aggregate != nil {
				// Paths from trusted config layers take precedence.
				if cfg.Aggregate.CACertPath != "" {
					aggCfg.CACertPath = cfg.Aggregate.CACertPath
				}
				if cfg.Aggregate.CAKeyPath != "" {
					aggCfg.CAKeyPath = cfg.Aggregate.CAKeyPath
				}
				if cfg.Aggregate.ServingCertPath != "" {
					aggCfg.ServingCertPath = cfg.Aggregate.ServingCertPath
				}
				if cfg.Aggregate.ServingKeyPath != "" {
					aggCfg.ServingKeyPath = cfg.Aggregate.ServingKeyPath
				}
				if cfg.Aggregate.EnrolledMachinesPath != "" {
					aggCfg.EnrolledMachinesPath = cfg.Aggregate.EnrolledMachinesPath
				}
				// AGG-05: propagate the org signing key path so Start() can load
				// (or generate once) the aggregator's org-level Ed25519 signing key.
				if cfg.Aggregate.OrgSigningKeyPath != "" {
					aggCfg.OrgSigningKeyPath = cfg.Aggregate.OrgSigningKeyPath
				}
				// ENROLL-01: propagate the enrollment bearer token so handleEnroll
				// can authenticate CSR requests. Without this, cfg.EnrollmentToken
				// is "" at the server and every enroll returns 503 (endpoint closed).
				if cfg.Aggregate.EnrollmentToken != "" {
					aggCfg.EnrollmentToken = cfg.Aggregate.EnrollmentToken
				}
				// Listen address: --listen flag overrides config (flag already parsed).
				if listenAddr == "" && cfg.Aggregate.ListenAddr != "" {
					aggCfg.ListenAddr = cfg.Aggregate.ListenAddr
				}
			}
			// Apply StateDir defaults for any still-empty paths.
			if aggCfg.CACertPath == "" {
				aggCfg.CACertPath = filepath.Join(aggDir, "ca.crt")
			}
			if aggCfg.CAKeyPath == "" {
				aggCfg.CAKeyPath = filepath.Join(aggDir, "ca.key")
			}
			if aggCfg.ServingCertPath == "" {
				aggCfg.ServingCertPath = filepath.Join(aggDir, "aggregator.crt")
			}
			if aggCfg.ServingKeyPath == "" {
				aggCfg.ServingKeyPath = filepath.Join(aggDir, "aggregator.key")
			}
			if aggCfg.EnrolledMachinesPath == "" {
				aggCfg.EnrolledMachinesPath = filepath.Join(aggDir, "enrolled-machines.json")
			}
			if aggCfg.OrgSigningKeyPath == "" {
				aggCfg.OrgSigningKeyPath = filepath.Join(aggDir, "org-signing.key")
			}
			// S1 fix (D-01, T-36-S1): production `aggregate serve` ALWAYS
			// resolves AllowlistPath so the CN allowlist gate is active by
			// default (empty allowlist = deny). There is no config override
			// for this path today (no AggregateConfig.AllowlistPath field
			// exists yet) — the StateDir-relative path is the single source
			// of truth, mirrored by `aggregate allow` below.
			aggCfg.AllowlistPath = filepath.Join(aggDir, "allowlist.json")

			effectiveListen := aggCfg.ListenAddr
			if effectiveListen == "" {
				effectiveListen = "0.0.0.0:4100"
			}
			fmt.Fprintf(cmd.OutOrStdout(),
				"Starting Beekeeper aggregator on %s (mutual TLS required; Ctrl+C to stop)...\n",
				effectiveListen)

			ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()

			return aggregate.Start(ctx, aggCfg)
		},
	}
	cmd.Flags().StringVar(&listenAddr, "listen", "",
		"Listen address host:port (default 0.0.0.0:4100; TLS required; no --no-tls flag exists)")
	// NOTE: there is intentionally no --no-tls, --insecure, or plaintext flag (AGG-02, T-32-16).
	return cmd
}

// newAggregateRevokeCmd marks a machine's enrollment as revoked in the
// enrolled-machines registry AND withdraws its enrollment authorization by
// removing its CommonName from the allowlist (T-36-UNREVOKE, NEW-2 fix).
//
// Without the allowlist removal, a revoked machine that still holds the
// shared enrollment token and is still on the allowlist could simply
// re-enroll and un-revoke itself (Store.AddIfAbsentOrRevoked intentionally
// allows a revoked CN to supersede its own record with a fresh active one —
// see T-36-S1b). Removing the CN from the allowlist closes that: a
// subsequent re-enrollment attempt is rejected 403 by the allowlist gate
// until an operator explicitly re-allows the CN.
func newAggregateRevokeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "revoke <machine-id>",
		Short: "Revoke a machine's fleet enrollment",
		Long: `Mark a machine's enrollment as revoked in the enrolled-machines registry, and
remove its CommonName from the enrollment allowlist so it cannot silently
re-enroll and un-revoke itself.

The machine's cert is NOT immediately invalid (Go's stdlib TLS does not auto-check
CRLs), but a running aggregator re-reads the registry AND the allowlist on a short
interval and will begin returning 403 for the revoked machine — both for its
existing whoami/push requests and for any re-enrollment attempt — and stop fanning
out to its live SSE stream, within a few seconds, without needing a restart.

An operator must run 'beekeeper aggregate allow <machine-cn>' again before the
machine can enroll a fresh certificate.

Future: CRL distribution to make revocation propagate to all enrolled machines
during mTLS handshake (deferred to the hardening band).`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			machineID := args[0]

			stateDir, err := platform.StateDir()
			if err != nil {
				return fmt.Errorf("aggregate revoke: resolve state directory: %w", err)
			}
			storePath := filepath.Join(stateDir, "aggregate", "enrolled-machines.json")
			allowlistPath := filepath.Join(stateDir, "aggregate", "allowlist.json")

			// Allow config override for enrolled-machines path.
			cfg, err := resolveConfig(cmd)
			if err != nil {
				return fmt.Errorf("aggregate revoke: load config: %w", err)
			}
			if cfg.Aggregate != nil && cfg.Aggregate.EnrolledMachinesPath != "" {
				storePath = cfg.Aggregate.EnrolledMachinesPath
			}

			store, err := aggregate.LoadStore(storePath)
			if err != nil {
				return fmt.Errorf("aggregate revoke: load enrolled-machines store: %w", err)
			}

			now := time.Now().UTC()
			if err := store.Revoke(machineID, now); err != nil {
				return fmt.Errorf("aggregate revoke: %w", err)
			}

			// T-36-UNREVOKE (NEW-2): withdraw enrollment authorization so the
			// revoked CN cannot re-enroll until an operator explicitly re-allows
			// it. This runs AFTER the store revocation succeeds — revocation is
			// the durable, primary effect; allowlist removal is a defense-in-depth
			// second effect, but a failure here must still be surfaced.
			allowlist, err := aggregate.LoadAllowlist(allowlistPath)
			if err != nil {
				return fmt.Errorf("aggregate revoke: load allowlist: %w", err)
			}
			if err := allowlist.Remove(machineID); err != nil {
				return fmt.Errorf("aggregate revoke: remove %q from allowlist: %w", machineID, err)
			}

			fmt.Fprintf(cmd.OutOrStdout(),
				"Machine %q revoked at %s and removed from the enrollment allowlist.\n"+
					"A running aggregator picks this up within a few seconds (or on next restart).\n",
				machineID, now.Format(time.RFC3339))
			return nil
		},
	}
}

// newAggregateAllowCmd pre-authorizes a machine CommonName (CN) for enrollment
// by adding it to the operator-managed CN allowlist (S1 fix, D-01, T-36-S1).
//
// This is the second, fine-grained enrollment gate: the shared bearer token
// proves "has org access at all"; the allowlist proves "is this specific
// machine". `beekeeper aggregate serve` always loads the allowlist, so an
// empty (never-populated) allowlist denies every enrollment attempt
// (fail-closed) — an operator MUST run `aggregate allow <machine-cn>` before
// a machine can enroll.
func newAggregateAllowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "allow <machine-cn>",
		Short: "Pre-authorize a machine CommonName for enrollment (CN allowlist)",
		Long: `Pre-authorize a machine's CommonName (CN) for enrollment into the fleet by
adding it to the operator-managed CN allowlist.

'beekeeper aggregate serve' always loads this allowlist and gates
POST /api/v1/enroll on it as a SECOND, independent check alongside the shared
enrollment bearer token: the token proves "has org access at all"; the
allowlist proves "is this specific machine". An empty allowlist denies every
enrollment attempt (fail-closed) — this command must be run once per machine,
using the CommonName the machine's CSR will present, before that machine can
successfully enroll.

Idempotent: allowing an already-allowlisted CN succeeds with no change.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			machineCN := args[0]

			stateDir, err := platform.StateDir()
			if err != nil {
				return fmt.Errorf("aggregate allow: resolve state directory: %w", err)
			}
			allowlistPath := filepath.Join(stateDir, "aggregate", "allowlist.json")

			allowlist, err := aggregate.LoadAllowlist(allowlistPath)
			if err != nil {
				return fmt.Errorf("aggregate allow: load allowlist: %w", err)
			}

			if err := allowlist.Add(machineCN); err != nil {
				return fmt.Errorf("aggregate allow: %w", err)
			}

			fmt.Fprintf(cmd.OutOrStdout(),
				"Machine CommonName %q added to the enrollment allowlist (%s).\n"+
					"A running aggregator picks this up within a few seconds (or on next restart).\n",
				machineCN, allowlistPath)
			return nil
		},
	}
}
