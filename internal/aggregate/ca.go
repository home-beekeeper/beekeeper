package aggregate

import (
	"crypto/ed25519"
	"fmt"
)

// caValidityDays is the validity period for the self-signed org CA certificate.
// 3650 days ≈ 10 years; operator must rotate before expiry.
const caValidityDays = 3650

// machineValidityDays is the validity period for per-machine enrollment certificates.
// 365 days = 1 year; machines must re-enroll annually.
const machineValidityDays = 365

// GenerateCA creates a new Ed25519 CA keypair and a self-signed root certificate.
//
// keyPath: where to persist the raw 64-byte Ed25519 private key (owner-only, 0600).
// certPath: where to persist the PEM-encoded self-signed certificate.
//
// Returns the DER-encoded certificate bytes.
func GenerateCA(orgName, keyPath, certPath string) ([]byte, error) {
	return nil, fmt.Errorf("aggregate: GenerateCA not implemented")
}

// LoadCA reads the CA private key and certificate from the given paths.
func LoadCA(keyPath, certPath string) (ed25519.PrivateKey, []byte, error) {
	return nil, nil, fmt.Errorf("aggregate: LoadCA not implemented")
}

// GenerateServingCert issues a TLS serving certificate for the aggregator, signed by
// the org CA.
func GenerateServingCert(caPriv ed25519.PrivateKey, caCertDER []byte, hostname, keyPath, certPath string) error {
	return fmt.Errorf("aggregate: GenerateServingCert not implemented")
}

// FingerprintHex returns the SHA-256 fingerprint of the certificate's
// SubjectPublicKeyInfo in colon-separated uppercase hex.
func FingerprintHex(certDER []byte) (string, error) {
	return "", fmt.Errorf("aggregate: FingerprintHex not implemented")
}
