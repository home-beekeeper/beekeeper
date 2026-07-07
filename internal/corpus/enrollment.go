package corpus

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
)

// LoadOrCreateEnrollmentKey is the per-machine push-enrollment key primitive.
//
// Behavior is identical to LoadOrCreateSigningKey but at a distinct key path,
// ensuring zero overlap with the local corpus-signing key (ENROLL-02, ENROLL-03).
//
// The enrollment key is the machine's push/fleet identity. It MUST live at a path
// distinct from the corpus-signing key (e.g. <StateDir>/corpus/corpus-push-enrollment.key
// versus <StateDir>/corpus/corpus-signing.key). The distinct path is the ENROLL-02/03
// separation guarantee: the two keys can never be confused at the filesystem level.
//
// Key format: 64-byte raw Ed25519 private key written owner-only (0600); same format
// as LoadOrCreateSigningKey so the verify path is symmetric.
//
// The caller is responsible for resolving keyPath to an absolute path under StateDir.
// Path defaults are resolved by the CLI (plan 32-05), not here.
func LoadOrCreateEnrollmentKey(keyPath string) (ed25519.PrivateKey, error) {
	// Delegate to LoadOrCreateSigningKey — same owner-only Ed25519 primitive,
	// different path. The distinct path argument is the ENROLL-02/03 proof:
	// passing the corpus-signing key path here would defeat the separation.
	return LoadOrCreateSigningKey(keyPath)
}

// GenerateCSR generates a PKCS#10 certificate signing request (CSR) in DER format
// for the given machineID using the provided Ed25519 private key.
//
// The CSR Subject has:
//   - CommonName  = machineID (the machine's fleet identity; e.g., hex(HMAC-SHA256(pub, hostname)))
//   - Organization = ["beekeeper-fleet"] (fixed fleet marker)
//
// The CSR is self-signed by priv (ed25519 implements crypto.Signer). The aggregator
// enrollment endpoint (/api/v1/enroll) verifies CheckSignature() before signing.
//
// Returns DER-encoded CSR bytes. The caller PEM-encodes them if needed for wire transport.
func GenerateCSR(machineID string, priv ed25519.PrivateKey) ([]byte, error) {
	template := &x509.CertificateRequest{
		Subject: pkix.Name{
			CommonName:   machineID,
			Organization: []string{"beekeeper-fleet"},
		},
	}
	return x509.CreateCertificateRequest(rand.Reader, template, priv)
}
