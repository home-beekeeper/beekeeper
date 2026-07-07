package corpus

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

// pushHTTPTimeout bounds the outbound push HTTP call. Push is best-effort
// telemetry (PUSH-02 fail-open contract) — a slow or hanging aggregator must
// never block `beekeeper check` or `runCatalogsSync` indefinitely.
const pushHTTPTimeout = 10 * time.Second

// PushClientConfig holds the parameters for the machine-side push flow
// (PushNewlyConfirmed). It mirrors EnrollConfig's path-resolution contract:
// all path fields must be resolved absolute paths supplied by the CLI.
// corpus must NOT call platform.StateDir internally.
type PushClientConfig struct {
	// AggregatorURL is the base URL of the org aggregator (e.g.
	// "https://agg.corp.example.com:4100"). An empty value is the PUSH-02
	// no-op gate: PushNewlyConfirmed makes zero HTTP calls and returns nil.
	AggregatorURL string

	// EnrollmentKeyPath is the path to the per-machine enrollment key (raw
	// 64-byte Ed25519 private key). This is the ENROLLMENT key — distinct
	// from corpus-signing.key — and is the only key ever used to sign a
	// push envelope (three-key model, 33-CONTEXT).
	EnrollmentKeyPath string

	// EnrollmentCertPath is the path to the issued enrollment certificate
	// (PEM). Its Subject.CommonName is the machine identity used to
	// populate SigningBlock.Issuer, and the cert is presented as the mTLS
	// client certificate on the push connection.
	EnrollmentCertPath string

	// OrgCACertPath is the path to the pinned org CA cert (PEM), used as
	// the trust anchor (RootCAs) for the push connection's server
	// verification. Standard chain verification stays ON — this is the
	// post-enrollment successor to enroll_flow.go's fingerprint-pinned
	// config, never the fingerprint-pinned config itself.
	OrgCACertPath string

	// OrgSigningPublicKeyPath is the path to the pinned aggregator org
	// Ed25519 public key (raw 32 bytes). FetchAndPinOrgKey writes this file
	// after fetching the key over the SAME mTLS-verified connection as the
	// rest of this config; Phase 35 reads it to verify re-signed fan-out
	// envelopes received over SSESubscribe. Never accepted over an
	// unverified channel (T-34-13).
	OrgSigningPublicKeyPath string
}

// buildPushTLSConfig constructs an mTLS *tls.Config for the outbound push
// connection from PEM-encoded client cert/key and org CA cert files.
//
// The enrollment key is stored on disk as raw 64-byte Ed25519 bytes (the same
// format LoadOrCreateSigningKey / LoadOrCreateEnrollmentKey write). It is
// converted to PKCS#8 PEM before tls.X509KeyPair, mirroring the exact
// raw-64-byte -> PKCS8 conversion in aggregate/server.go loadTLSConfig
// (Don't-Hand-Roll: reuse the established conversion, do not invent a new one).
//
// The returned config has InsecureSkipVerify left at its zero value (false):
// standard chain verification against RootCAs stays ON. This is deliberately
// distinct from enroll_flow.go's buildEnrollmentTLSConfig, whose
// InsecureSkipVerify=true + VerifyPeerCertificate fingerprint-pin is scoped
// ONLY to the pre-enrollment handshake and must never be reused here
// (T-33-01).
func buildPushTLSConfig(certPath, keyPath, caCertPath string) (*tls.Config, error) {
	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		return nil, fmt.Errorf("corpus: push: read enrollment cert %q: %w", certPath, err)
	}

	rawKey, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, fmt.Errorf("corpus: push: read enrollment key %q: %w", keyPath, err)
	}
	if len(rawKey) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf(
			"corpus: push: enrollment key %q is %d bytes, want %d (Ed25519 private key size)",
			keyPath, len(rawKey), ed25519.PrivateKeySize)
	}
	pkcs8DER, err := x509.MarshalPKCS8PrivateKey(ed25519.PrivateKey(rawKey))
	if err != nil {
		return nil, fmt.Errorf("corpus: push: marshal enrollment key to PKCS#8: %w", err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8DER})

	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, fmt.Errorf("corpus: push: load enrollment cert/key pair: %w", err)
	}

	caCertPEM, err := os.ReadFile(caCertPath)
	if err != nil {
		return nil, fmt.Errorf("corpus: push: read org CA cert %q: %w", caCertPath, err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caCertPEM) {
		return nil, fmt.Errorf(
			"corpus: push: RootCAs pool: no valid PEM certificates found in org CA cert %q", caCertPath)
	}

	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		RootCAs:      pool,
		MinVersion:   tls.VersionTLS13,
		// InsecureSkipVerify is false by default — never set it here (T-33-01).
		// Standard chain verification against RootCAs stays ON.
	}, nil
}

// mustReadCertCommonName reads certPath and returns its Subject.CommonName.
// It returns "" on any read/parse error — it never panics.
//
// This is the ONLY sanctioned source for the push envelope's Issuer field
// (Pitfall 2 / T-33-03): the machine identity MUST come from the already-issued
// enrollment cert, never recomputed from os.Hostname(), because a renamed
// host would diverge from the cert CommonName the aggregator authenticates.
func mustReadCertCommonName(certPath string) string {
	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		return ""
	}
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return ""
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return ""
	}
	return cert.Subject.CommonName
}

// postPushEnvelope marshals env to JSON and POSTs it to
// {cfg.AggregatorURL}/api/v1/push over the mTLS connection built by
// buildPushTLSConfig. It returns an error on transport failure or any
// non-200 response status.
//
// This function itself is NOT fail-open — that contract lives in
// PushNewlyConfirmed (Task 2), which swallows every error this function
// returns.
func postPushEnvelope(ctx context.Context, cfg PushClientConfig, env PushEnvelope) error {
	body, err := json.Marshal(env)
	if err != nil {
		return fmt.Errorf("corpus: push: marshal envelope: %w", err)
	}

	tlsCfg, err := buildPushTLSConfig(cfg.EnrollmentCertPath, cfg.EnrollmentKeyPath, cfg.OrgCACertPath)
	if err != nil {
		return fmt.Errorf("corpus: push: build TLS config: %w", err)
	}

	httpClient := &http.Client{
		Transport: &http.Transport{TLSClientConfig: tlsCfg},
		Timeout:   pushHTTPTimeout,
	}

	url := strings.TrimRight(cfg.AggregatorURL, "/") + "/api/v1/push"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("corpus: push: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("corpus: push: POST %s: %w", url, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("corpus: push: POST %s: unexpected HTTP status %d", url, resp.StatusCode)
	}
	return nil
}

// postPushEnvelopeFn is the seam PushNewlyConfirmed calls to transmit the
// signed envelope. Production code always resolves to postPushEnvelope;
// tests may swap this var to count calls and inspect the transmitted
// envelope without a live aggregator. Never overridden outside _test.go files.
var postPushEnvelopeFn = postPushEnvelope

// PushNewlyConfirmed signs a newly confirmed-malicious corpus record's push
// envelope with the per-machine enrollment key and POSTs it to the org
// aggregator. It implements the PUSH-02 FAIL-OPEN contract locked in
// 33-CONTEXT: push is best-effort telemetry, and its outcome must never
// affect `beekeeper check` or `runCatalogsSync`.
//
// Every exit path other than the initial no-op gate returns nil — the
// function's error return exists only for the logger seam; production
// callers never see a non-nil error.
//
//  1. cfg.AggregatorURL == "" -> nil immediately, zero HTTP calls (PUSH-02).
//  2. rec.PushEnvelope == nil or rec.TrueLabel != "malicious" -> nil
//     (only confirmed-malicious envelopes push).
//  3. Copy the envelope (never mutate the caller's record) and sign it with
//     cfg.EnrollmentKeyPath — the ENROLLMENT key, never corpus-signing.key
//     (three-key model). On sign error, log best-effort and return nil.
//  4. Set block.Issuer from the enrollment cert CommonName AFTER signing
//     (Issuer is not part of canonicalSigningInput's signed bytes, so this
//     is safe) and attach env.Signing so all four signing fields are
//     populated (PUSH-03).
//  5. POST the envelope via postPushEnvelopeFn. On ANY error, log
//     best-effort and return nil.
func PushNewlyConfirmed(ctx context.Context, cfg PushClientConfig, rec CorpusRecord) error {
	// PUSH-02 no-op gate: no aggregator configured -> zero HTTP calls.
	if cfg.AggregatorURL == "" {
		return nil
	}

	// Defensive gate: only confirmed-malicious records with a built envelope push.
	if rec.PushEnvelope == nil || rec.TrueLabel != "malicious" {
		return nil
	}

	// Copy the envelope — never mutate the caller's record.
	env := *rec.PushEnvelope

	block, err := SignEnvelope(env, cfg.EnrollmentKeyPath)
	if err != nil {
		logPushFailure("sign", err)
		return nil
	}

	// Issuer comes from the already-issued enrollment cert CommonName, never
	// from os.Hostname() (Pitfall 2, T-33-03). Setting it AFTER signing is
	// safe: Issuer is not part of canonicalSigningInput's signed bytes.
	block.Issuer = mustReadCertCommonName(cfg.EnrollmentCertPath)
	env.Signing = &block

	if err := postPushEnvelopeFn(ctx, cfg, env); err != nil {
		logPushFailure("post", err)
		return nil
	}

	return nil
}

// logPushFailure is a best-effort logger seam for push failures. Push is
// fail-open telemetry (PUSH-02): a push failure is logged here for operator
// visibility but MUST NOT propagate as an error to any caller of
// PushNewlyConfirmed. Structurally isolating this call keeps a future
// contributor from wiring a push failure into `beekeeper check`'s exit code
// (Pitfall 1).
func logPushFailure(stage string, err error) {
	fmt.Fprintf(os.Stderr, "beekeeper: corpus push %s failed (best-effort telemetry, ignored): %v\n", stage, err)
}
