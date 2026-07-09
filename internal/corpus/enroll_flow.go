package corpus

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// EnrollConfig holds the parameters for the machine-side enrollment flow.
//
// Path fields (EnrollmentKeyPath, EnrollmentCertPath, OrgCACertPath) must be
// resolved by the CLI (plan 32-05) to absolute paths under StateDir before calling
// Enroll. The corpus package must NOT call platform.StateDir directly — it is the
// CLI's responsibility to resolve and pass these paths.
type EnrollConfig struct {
	// AggregatorURL is the base URL of the org aggregator (e.g. "https://agg.corp.example.com:4100").
	AggregatorURL string

	// CAFingerprintHex is the SHA-256 fingerprint of the org CA's SubjectPublicKeyInfo
	// in colon-separated hex (case-insensitive; from 'beekeeper aggregate init' output).
	// Obtained out-of-band from the org admin.
	CAFingerprintHex string

	// EnrollmentToken is the shared secret for Authorization: Bearer <token> on POST /api/v1/enroll.
	EnrollmentToken string

	// EnrollmentKeyPath is the path where the per-machine enrollment key is loaded or created.
	// Corresponds to <StateDir>/corpus/corpus-push-enrollment.key (resolved by CLI).
	EnrollmentKeyPath string

	// EnrollmentCertPath is the path where the issued enrollment certificate (PEM) is written.
	// Corresponds to <StateDir>/corpus/corpus-push-enrollment.crt (resolved by CLI).
	EnrollmentCertPath string

	// OrgCACertPath is the path where the pinned org CA cert (PEM) is written after enrollment.
	// Corresponds to <StateDir>/corpus/org-ca.crt (resolved by CLI).
	OrgCACertPath string

	// Hostname is the machine's hostname used to derive the stable machine ID.
	// If empty, os.Hostname() is used.
	Hostname string

	// Stdin is the reader for operator confirmation input (typically cmd.InOrStdin()).
	Stdin io.Reader

	// Stdout is the writer for status messages and prompts (typically cmd.OutOrStdout()).
	Stdout io.Writer
}

// buildEnrollmentTLSConfig returns a *tls.Config with InsecureSkipVerify=true PAIRED with
// a VerifyPeerCertificate callback that returns nil only when BOTH: (a) some presented
// cert's SHA-256(SubjectPublicKeyInfo) matches expectedFingerprintHex
// (case/colon-insensitive) — that cert is treated as the pinned CA — AND (b) the leaf
// (rawCerts[0], the ONLY cert whose private-key possession the TLS handshake actually
// proves) cryptographically chains to that pinned CA.
//
// InsecureSkipVerify=true is intentional here: on first enrollment the org CA is not in
// the OS trust store, so standard chain verification would always fail. The
// VerifyPeerCertificate callback is the ONLY trust anchor — it provides equivalent
// security to CA-verified TLS when the operator has distributed the correct fingerprint
// out-of-band.
//
// T-36-MITM (NEW-1, fixed): the org CA is served unauthenticated at GET /api/v1/ca.crt,
// so an on-path attacker can always obtain it. Before this fix, a match on ANY presented
// cert's fingerprint (including a CA cert presented alongside an unrelated attacker-held
// leaf) was accepted — Go's TLS stack does not itself enforce chain linkage when
// InsecureSkipVerify=true, so the attacker never needed the CA's private key. Requiring
// the leaf to Verify() against a roots pool containing ONLY the fingerprint-matched cert
// closes that gap: an attacker can present the real (public) CA, but cannot produce a
// leaf that chains to it without the CA's private key. The self-signed single-cert case
// (leaf == CA, the common shape in unit tests and small deployments) still passes,
// because a self-signed root verifies against a pool containing itself.
//
// No DNSName is set on the VerifyOptions — this is a fingerprint pin, not a hostname
// check.
//
// WARNING — scope restriction: this TLS config MUST be used ONLY for the initial
// enrollment handshake (GET /api/v1/ca.crt, POST /api/v1/enroll). After enrollment,
// subsequent connections MUST use a standard mTLS config with InsecureSkipVerify=false
// and RootCAs set to the pinned CA pool (phase 33+). See Pitfall 1 in RESEARCH.md.
//
// T-32-17: InsecureSkipVerify=true appears in enroll_flow.go ONLY in this function,
// and only paired with VerifyPeerCertificate. No other file in corpus or aggregate
// sets InsecureSkipVerify=true.
func buildEnrollmentTLSConfig(expectedFingerprintHex string) *tls.Config {
	return &tls.Config{
		// InsecureSkipVerify=true: org CA not in OS trust store at enrollment time.
		// REQUIRED to be paired with VerifyPeerCertificate below (Pitfall 1, T-32-17).
		InsecureSkipVerify: true, //nolint:gosec // Intentional: paired with VerifyPeerCertificate fingerprint callback
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				return fmt.Errorf("enroll: aggregator presented no TLS certificate")
			}
			fingerprintMismatchErr := fmt.Errorf(
				"enroll: aggregator CA fingerprint mismatch; expected %s — verify out-of-band distribution",
				expectedFingerprintHex)

			// Find the presented cert whose SPKI fingerprint matches the pinned
			// value — this is the trust anchor the operator confirmed out-of-band.
			// For a self-signed org CA presented alone there is exactly one cert.
			var matchedCA *x509.Certificate
			for _, der := range rawCerts {
				cert, err := x509.ParseCertificate(der)
				if err != nil {
					continue
				}
				sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
				actual := formatFingerprintHex(sum[:])
				// Case- and colon-insensitive comparison (operators paste in both forms).
				if normalizeFingerprint(actual) == normalizeFingerprint(expectedFingerprintHex) {
					matchedCA = cert
					break
				}
			}
			if matchedCA == nil {
				return fingerprintMismatchErr
			}

			// T-36-MITM: the leaf is rawCerts[0] — the only cert whose key
			// possession this handshake has proven. It MUST cryptographically
			// chain to the fingerprint-matched CA above; matching the fingerprint
			// against some OTHER cert in the presented chain (as before this fix)
			// proves nothing about who holds the leaf's key.
			leaf, err := x509.ParseCertificate(rawCerts[0])
			if err != nil {
				return fmt.Errorf("enroll: parse presented leaf certificate: %w", err)
			}

			roots := x509.NewCertPool()
			roots.AddCert(matchedCA)
			if _, err := leaf.Verify(x509.VerifyOptions{
				Roots: roots,
				// KeyUsageAny: this is a fingerprint pin, not an EKU policy check —
				// the serving leaf's ExtKeyUsageServerAuth (or a self-signed CA's
				// absent EKU) must not gate a MITM-defense check that has nothing
				// to do with key-usage policy.
				KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
			}); err != nil {
				return fmt.Errorf(
					"enroll: presented leaf certificate does not chain to the pinned CA (fingerprint %s) — possible MITM; verify out-of-band distribution: %w",
					expectedFingerprintHex, err)
			}

			return nil
		},
	}
}

// normalizeFingerprint strips colons and lowercases a hex fingerprint for comparison.
func normalizeFingerprint(fp string) string {
	return strings.ToLower(strings.ReplaceAll(fp, ":", ""))
}

// formatFingerprintHex encodes a SHA-256 digest as colon-separated uppercase hex
// (e.g. "AB:CD:EF:..."), matching the OpenSSH/X.509 fingerprint display convention.
// This is the standard format used by 'beekeeper aggregate init' and displayed to
// the operator for out-of-band distribution.
func formatFingerprintHex(digest []byte) string {
	const hexChars = "0123456789ABCDEF"
	buf := make([]byte, 0, 3*len(digest)-1)
	for i, b := range digest {
		if i > 0 {
			buf = append(buf, ':')
		}
		buf = append(buf, hexChars[b>>4], hexChars[b&0xf])
	}
	return string(buf)
}

// Enroll executes the machine-side enrollment flow, pinning the org CA by fingerprint
// with mandatory typed confirmation (ENROLL-01, AGG-02, T-32-15).
//
// Steps:
//  1. Load or create the enrollment key at cfg.EnrollmentKeyPath.
//  2. GET {AggregatorURL}/api/v1/ca.crt using a fingerprint-pinned TLS client
//     (buildEnrollmentTLSConfig). Connection is rejected if the server's cert
//     SubjectPublicKeyInfo fingerprint does not match cfg.CAFingerprintHex.
//  3. Parse the returned CA cert, compute and display its fingerprint to cfg.Stdout,
//     then require a typed confirmation from cfg.Stdin that matches the displayed
//     fingerprint (case/colon-insensitive). There is NO flag to skip this step.
//     A wrong confirmation aborts with an error before any CSR is submitted.
//  4. Derive machineID = hex(HMAC-SHA256(key=enrollmentPublicKeyBytes, msg=hostname)).
//     Call GenerateCSR(machineID, enrollmentKey).
//  5. POST {AggregatorURL}/api/v1/enroll with Authorization: Bearer {token} and
//     JSON body {"csr_pem": "...", "machine_id": "..."}.
//  6. On 200, write the org CA cert PEM to cfg.OrgCACertPath and the issued cert PEM
//     to cfg.EnrollmentCertPath (both owner-only, 0600). Print machine ID + success.
func Enroll(ctx context.Context, cfg EnrollConfig) error {
	// Step 1: load or create enrollment key (distinct from corpus-signing.key — ENROLL-02/03).
	priv, err := LoadOrCreateEnrollmentKey(cfg.EnrollmentKeyPath)
	if err != nil {
		return fmt.Errorf("enroll: load/create enrollment key at %q: %w", cfg.EnrollmentKeyPath, err)
	}
	pub := priv.Public().(ed25519.PublicKey)

	// Step 2: Fetch org CA cert using fingerprint-pinned TLS client.
	// InsecureSkipVerify=true is safe here: VerifyPeerCertificate enforces the fingerprint.
	enrollmentTLS := buildEnrollmentTLSConfig(cfg.CAFingerprintHex)
	httpClient := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: enrollmentTLS,
		},
	}

	caCertURL := strings.TrimRight(cfg.AggregatorURL, "/") + "/api/v1/ca.crt"
	getReq, err := http.NewRequestWithContext(ctx, http.MethodGet, caCertURL, nil)
	if err != nil {
		return fmt.Errorf("enroll: build CA cert request: %w", err)
	}
	getResp, err := httpClient.Do(getReq)
	if err != nil {
		// The error from the fingerprint-pinned VerifyPeerCertificate callback propagates here.
		return fmt.Errorf("enroll: fetch org CA cert from %q: %w", caCertURL, err)
	}
	defer getResp.Body.Close()

	if getResp.StatusCode != http.StatusOK {
		return fmt.Errorf("enroll: fetch org CA cert: unexpected HTTP status %d", getResp.StatusCode)
	}
	caCertPEM, err := io.ReadAll(getResp.Body)
	if err != nil {
		return fmt.Errorf("enroll: read org CA cert response: %w", err)
	}

	// Parse the fetched CA cert to display its fingerprint for confirmation.
	caBlock, _ := pem.Decode(caCertPEM)
	if caBlock == nil {
		return fmt.Errorf("enroll: org CA cert from aggregator contains no valid PEM block")
	}
	caCert, err := x509.ParseCertificate(caBlock.Bytes)
	if err != nil {
		return fmt.Errorf("enroll: parse org CA cert: %w", err)
	}
	sum := sha256.Sum256(caCert.RawSubjectPublicKeyInfo)
	displayedFingerprint := formatFingerprintHex(sum[:])

	// Step 3: Display fingerprint and require typed confirmation (mandatory — no skip).
	// Operator must type the full fingerprint as received out-of-band from the org admin.
	fmt.Fprintf(cfg.Stdout, "\nOrg CA fingerprint: %s\n", displayedFingerprint)
	fmt.Fprintf(cfg.Stdout, "Enter CA fingerprint to confirm enrollment: ")

	scanner := bufio.NewScanner(cfg.Stdin)
	var confirmInput string
	if scanner.Scan() {
		confirmInput = strings.TrimSpace(scanner.Text())
	}

	if normalizeFingerprint(confirmInput) != normalizeFingerprint(displayedFingerprint) {
		return fmt.Errorf(
			"enroll: confirmation input %q does not match displayed fingerprint %s; aborting enrollment",
			confirmInput, displayedFingerprint)
	}

	// Step 4: Derive machine ID and generate CSR.
	hostname := cfg.Hostname
	if hostname == "" {
		hostname, err = os.Hostname()
		if err != nil || hostname == "" {
			hostname = "unknown"
		}
	}
	// machineID = hex(HMAC-SHA256(key=enrollmentPublicKeyBytes, msg=hostname))
	// Stable: same public key + hostname always produce the same machine ID.
	mac := hmac.New(sha256.New, []byte(pub))
	mac.Write([]byte(hostname))
	machineID := hex.EncodeToString(mac.Sum(nil))

	csrDER, err := GenerateCSR(machineID, priv)
	if err != nil {
		return fmt.Errorf("enroll: generate CSR for machine %q: %w", machineID, err)
	}
	csrPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER})

	// Step 5: POST /api/v1/enroll with bearer token.
	reqBody, err := json.Marshal(struct {
		CSRPEM    string `json:"csr_pem"`
		MachineID string `json:"machine_id"`
	}{
		CSRPEM:    string(csrPEM),
		MachineID: machineID,
	})
	if err != nil {
		return fmt.Errorf("enroll: marshal enroll request: %w", err)
	}

	enrollURL := strings.TrimRight(cfg.AggregatorURL, "/") + "/api/v1/enroll"
	enrollReq, err := http.NewRequestWithContext(ctx, http.MethodPost, enrollURL, bytes.NewReader(reqBody))
	if err != nil {
		return fmt.Errorf("enroll: build enroll POST request: %w", err)
	}
	enrollReq.Header.Set("Content-Type", "application/json")
	enrollReq.Header.Set("Authorization", "Bearer "+cfg.EnrollmentToken)

	enrollResp, err := httpClient.Do(enrollReq)
	if err != nil {
		return fmt.Errorf("enroll: POST /api/v1/enroll: %w", err)
	}
	defer enrollResp.Body.Close()

	if enrollResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(enrollResp.Body)
		return fmt.Errorf("enroll: enrollment endpoint returned HTTP %d: %s", enrollResp.StatusCode, strings.TrimSpace(string(body)))
	}

	var result struct {
		CertPEM   string `json:"cert_pem"`
		CACertPEM string `json:"ca_cert_pem"`
	}
	if err := json.NewDecoder(enrollResp.Body).Decode(&result); err != nil {
		return fmt.Errorf("enroll: parse enrollment response: %w", err)
	}
	if result.CertPEM == "" {
		return fmt.Errorf("enroll: enrollment response missing cert_pem")
	}

	// Step 6: Write org CA cert and enrollment cert (owner-only, 0600 — T-32-17).
	if err := enrollWriteFile(cfg.OrgCACertPath, []byte(result.CACertPEM)); err != nil {
		return fmt.Errorf("enroll: write org CA cert to %q: %w", cfg.OrgCACertPath, err)
	}
	if err := enrollWriteFile(cfg.EnrollmentCertPath, []byte(result.CertPEM)); err != nil {
		return fmt.Errorf("enroll: write enrollment cert to %q: %w", cfg.EnrollmentCertPath, err)
	}

	fmt.Fprintf(cfg.Stdout, "\nEnrollment successful!\n  Machine ID:      %s\n  Enrollment cert: %s\n  Org CA cert:     %s\n",
		machineID, cfg.EnrollmentCertPath, cfg.OrgCACertPath)

	return nil
}

// enrollWriteFile writes data to path with owner-only permissions (0600).
// Creates parent directories as needed. Used only by Enroll for cert files.
func enrollWriteFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create directory %q: %w", filepath.Dir(path), err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("create file %q: %w", path, err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("write to %q: %w", path, err)
	}
	return f.Close()
}
