// enroll.go — Cobra wiring for 'beekeeper enroll'.
//
// 'beekeeper enroll' is the machine-side command that pins the org CA by fingerprint
// and obtains a per-machine enrollment certificate from the aggregator.
//
// Architecture: thin Cobra wiring only. Business logic lives in internal/corpus.Enroll.
//
// Security invariants (enforced here and asserted in aggregate_test.go):
//   - NO --skip-verification flag (the typed confirmation is mandatory — T-32-15).
//   - NO --no-confirm flag.
//   - Fingerprint-pinned TLS verification is always performed (inside corpus.Enroll).
//   - --aggregator, --ca-fingerprint, and --token are all MarkFlagRequired (fail-closed).
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/home-beekeeper/beekeeper/internal/corpus"
	"github.com/home-beekeeper/beekeeper/internal/platform"
)

// newEnrollCmd returns the 'beekeeper enroll' command, which enrolls this machine
// into the org fleet by pinning the org CA via --ca-fingerprint and obtaining a
// per-machine enrollment certificate from the aggregator.
//
// AGG-01: enrolled machines connect to the plan-32-04 aggregator (aggregate.Start).
// T-32-15: fingerprint-pinned trust + mandatory typed confirmation (enforced in corpus.Enroll).
// There is NO --skip-verification / --no-confirm flag.
func newEnrollCmd() *cobra.Command {
	var aggregatorURL, caFingerprintHex, enrollToken string
	cmd := &cobra.Command{
		Use:   "enroll",
		Short: "Enroll this machine into an org fleet via the aggregator",
		Long: `Enroll this machine into an org fleet by obtaining a per-machine enrollment
certificate from the Beekeeper aggregator.

The enrollment flow:
  1. Load or create the per-machine enrollment key (distinct from corpus-signing.key).
  2. Fetch the org CA certificate from the aggregator over TLS.
  3. Verify the CA fingerprint against --ca-fingerprint (out-of-band from org admin).
  4. Prompt for a typed confirmation of the fingerprint (mandatory; cannot be skipped).
  5. Generate a CSR and POST it to the aggregator's enrollment endpoint.
  6. Write the issued enrollment cert + org CA cert to the Beekeeper state directory.

After enrollment, this machine can connect to the aggregator over mutual TLS.

The --ca-fingerprint flag is the SHA-256 fingerprint of the org CA's public key in
colon-separated hex (printed by 'beekeeper aggregate init' on the aggregator host).
Obtain it from the org admin via a secure out-of-band channel.

There is NO --skip-verification / --no-confirm flag.
The typed confirmation is mandatory (T-32-15, AGG-02).`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			stateDir, err := platform.StateDir()
			if err != nil {
				return fmt.Errorf("enroll: resolve state directory: %w", err)
			}
			corpusDir := filepath.Join(stateDir, "corpus")

			// Resolve default paths for the per-machine corpus enrollment key/cert + org CA cert.
			// The CLI owns StateDir resolution; internal/corpus.Enroll receives explicit paths.
			enrollKeyPath := filepath.Join(corpusDir, "corpus-push-enrollment.key")
			enrollCertPath := filepath.Join(corpusDir, "corpus-push-enrollment.crt")
			orgCACertPath := filepath.Join(corpusDir, "org-ca.crt")

			// Allow config override for enrollment key/cert paths (from trusted config layers).
			cfg, cfgErr := resolveConfig(cmd)
			if cfgErr == nil && cfg.Push != nil {
				if cfg.Push.EnrollmentKeyPath != "" {
					enrollKeyPath = cfg.Push.EnrollmentKeyPath
				}
				if cfg.Push.EnrollmentCertPath != "" {
					enrollCertPath = cfg.Push.EnrollmentCertPath
				}
				if cfg.Push.OrgCACertPath != "" {
					orgCACertPath = cfg.Push.OrgCACertPath
				}
			}

			hostname, err := os.Hostname()
			if err != nil || hostname == "" {
				hostname = "unknown"
			}

			enrollCfg := corpus.EnrollConfig{
				AggregatorURL:      aggregatorURL,
				CAFingerprintHex:   caFingerprintHex,
				EnrollmentToken:    enrollToken,
				EnrollmentKeyPath:  enrollKeyPath,
				EnrollmentCertPath: enrollCertPath,
				OrgCACertPath:      orgCACertPath,
				Hostname:           hostname,
				Stdin:              cmd.InOrStdin(),
				Stdout:             cmd.OutOrStdout(),
			}

			return corpus.Enroll(cmd.Context(), enrollCfg)
		},
	}

	cmd.Flags().StringVar(&aggregatorURL, "aggregator", "",
		"Org aggregator base URL, e.g. https://agg.corp.example.com:4100 (required)")
	cmd.Flags().StringVar(&caFingerprintHex, "ca-fingerprint", "",
		"SHA-256 fingerprint of the org CA public key in colon-separated hex (from 'aggregate init'; required)")
	cmd.Flags().StringVar(&enrollToken, "token", "",
		"Enrollment bearer token from the org admin (required)")

	_ = cmd.MarkFlagRequired("aggregator")
	_ = cmd.MarkFlagRequired("ca-fingerprint")
	_ = cmd.MarkFlagRequired("token")

	// NOTE: there is intentionally NO --skip-verification, --no-confirm, or
	// --insecure flag on this command. The typed confirmation is mandatory (T-32-15).
	return cmd
}
