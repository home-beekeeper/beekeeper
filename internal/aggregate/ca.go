package aggregate

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/home-beekeeper/beekeeper/internal/platform"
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
// Returns the DER-encoded certificate bytes for downstream signing operations and
// fingerprint display. The private key never leaves the host — callers use LoadCA
// to read it back.
//
// ENROLL-04: key bytes are generated at runtime by crypto/rand; no literal key
// is embedded in this package. The returned DER is the certificate only (public).
func GenerateCA(orgName, keyPath, certPath string) ([]byte, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("aggregate: generate CA Ed25519 key: %w", err)
	}

	if err := writeOwnerOnlyKey(keyPath, priv); err != nil {
		return nil, fmt.Errorf("aggregate: persist CA key: %w", err)
	}

	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject: pkix.Name{
			Organization: []string{orgName},
			CommonName:   "beekeeper-org-ca",
		},
		NotBefore:             time.Now().UTC(),
		NotAfter:              time.Now().UTC().Add(caValidityDays * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            0,
		MaxPathLenZero:        true, // explicitly zero — only leaf certs may be issued (T-32-05)
	}

	// Self-signed: parent == template; ed25519.PrivateKey implements crypto.Signer.
	derBytes, err := x509.CreateCertificate(rand.Reader, template, template, pub, priv)
	if err != nil {
		return nil, fmt.Errorf("aggregate: create CA certificate: %w", err)
	}

	if err := writeCertPEM(certPath, derBytes); err != nil {
		return nil, fmt.Errorf("aggregate: persist CA certificate: %w", err)
	}

	return derBytes, nil
}

// LoadCA reads the CA private key and certificate from the given paths and returns
// them for use in signing operations. The returned PrivateKey implements crypto.Signer.
func LoadCA(keyPath, certPath string) (ed25519.PrivateKey, []byte, error) {
	keyData, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, nil, fmt.Errorf("aggregate: read CA key: %w", err)
	}
	if len(keyData) != ed25519.PrivateKeySize {
		return nil, nil, fmt.Errorf("aggregate: CA key at %q is %d bytes, want %d (Ed25519 private key size)",
			keyPath, len(keyData), ed25519.PrivateKeySize)
	}
	priv := ed25519.PrivateKey(keyData)

	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		return nil, nil, fmt.Errorf("aggregate: read CA certificate: %w", err)
	}
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return nil, nil, fmt.Errorf("aggregate: CA certificate at %q contains no valid PEM block", certPath)
	}
	// Validate that the cert parses — fail-closed on corrupt file.
	if _, err := x509.ParseCertificate(block.Bytes); err != nil {
		return nil, nil, fmt.Errorf("aggregate: CA certificate invalid: %w", err)
	}

	return priv, block.Bytes, nil
}

// GenerateServingCert issues a TLS serving certificate for the aggregator, signed by
// the org CA. The serving cert has ExtKeyUsageServerAuth and SAN = hostname.
//
// caPriv: the CA's Ed25519 private key (from LoadCA or GenerateCA).
// caCertDER: the CA's self-signed certificate DER bytes.
// hostname: the DNS name (or IP address) the aggregator will be reached at.
// keyPath/certPath: where to write the serving key (owner-only) and certificate.
//
// The serving cert is issued FROM the CA, so enrolled machines validate it against
// the same root they already pin (one trust anchor — AGG-02).
func GenerateServingCert(caPriv ed25519.PrivateKey, caCertDER []byte, hostname, keyPath, certPath string) error {
	caCert, err := x509.ParseCertificate(caCertDER)
	if err != nil {
		return fmt.Errorf("aggregate: parse CA certificate for serving cert issuance: %w", err)
	}

	// Generate a fresh keypair for the serving cert (separate from the CA key).
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return fmt.Errorf("aggregate: generate serving Ed25519 key: %w", err)
	}
	if err := writeOwnerOnlyKey(keyPath, priv); err != nil {
		return fmt.Errorf("aggregate: persist serving key: %w", err)
	}

	// Determine SANs: always add the hostname as a DNS name; also add as IP if parseable.
	dnsNames := []string{hostname}
	var ipAddresses []net.IP
	if ip := net.ParseIP(hostname); ip != nil {
		ipAddresses = []net.IP{ip}
	}

	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return fmt.Errorf("aggregate: generate serving cert serial: %w", err)
	}

	template := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName: hostname,
		},
		NotBefore:   time.Now().UTC(),
		NotAfter:    time.Now().UTC().Add(caValidityDays * 24 * time.Hour),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:    dnsNames,
		IPAddresses: ipAddresses,
	}

	// Issue from CA: parent=caCert, signer=caPriv (ed25519.PrivateKey implements crypto.Signer).
	derBytes, err := x509.CreateCertificate(rand.Reader, template, caCert, pub, caPriv)
	if err != nil {
		return fmt.Errorf("aggregate: create serving certificate: %w", err)
	}

	if err := writeCertPEM(certPath, derBytes); err != nil {
		return fmt.Errorf("aggregate: persist serving certificate: %w", err)
	}

	return nil
}

// FingerprintHex returns the SHA-256 fingerprint of the certificate's
// SubjectPublicKeyInfo in colon-separated uppercase hex (e.g. "AB:CD:EF:...").
//
// This is the value operators distribute out-of-band for `beekeeper enroll
// --ca-fingerprint` pinning. It is stable for the same cert and differs for
// any cert with a different public key.
//
// IMPORTANT: The hash is computed over cert.RawSubjectPublicKeyInfo (the SPKI
// blob), NOT cert.Raw (which includes cert metadata and would change if the cert
// is re-issued with new validity dates even if the key is unchanged).
func FingerprintHex(certDER []byte) (string, error) {
	cert, err := x509.ParseCertificate(certDER)
	if err != nil {
		return "", fmt.Errorf("aggregate: FingerprintHex: parse certificate: %w", err)
	}
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	const hexChars = "0123456789ABCDEF"
	buf := make([]byte, 0, 3*len(sum)-1)
	for i, b := range sum {
		if i > 0 {
			buf = append(buf, ':')
		}
		buf = append(buf, hexChars[b>>4], hexChars[b&0xf])
	}
	return string(buf), nil
}

// SignCSR parses a DER-encoded certificate signing request, verifies its self-signature,
// and issues a leaf enrollment certificate signed by the org CA.
//
// The issued certificate:
//   - Has a cryptographically random 128-bit serial number
//   - Copies Subject from the CSR (preserving the machine's CommonName as machine ID)
//   - Has KeyUsageDigitalSignature + ExtKeyUsageClientAuth (enrollment cert only)
//   - Is NOT a CA (no IsCA, no KeyUsageCertSign)
//   - Verifies against a CertPool containing only the org CA root
//
// A CSR with an invalid self-signature is rejected fail-closed with a wrapped error.
// All errors are prefixed with "aggregate:" for log clarity.
//
// validityDays is typically machineValidityDays (365); passed as a parameter so that
// callers (CLI, tests) control the window without importing this constant.
func SignCSR(csrDER, caCertDER []byte, caPriv ed25519.PrivateKey, validityDays int) ([]byte, error) {
	csr, err := x509.ParseCertificateRequest(csrDER)
	if err != nil {
		return nil, fmt.Errorf("aggregate: SignCSR: parse CSR: %w", err)
	}
	// Reject CSRs with an invalid self-signature (T-32-05).
	if err := csr.CheckSignature(); err != nil {
		return nil, fmt.Errorf("aggregate: SignCSR: CSR signature invalid: %w", err)
	}

	caCert, err := x509.ParseCertificate(caCertDER)
	if err != nil {
		return nil, fmt.Errorf("aggregate: SignCSR: parse CA certificate: %w", err)
	}

	// Cryptographically random 128-bit serial (prevents serial collisions).
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, fmt.Errorf("aggregate: SignCSR: generate serial: %w", err)
	}

	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      csr.Subject, // preserve CommonName as machine identity
		NotBefore:    time.Now().UTC(),
		NotAfter:     time.Now().UTC().Add(time.Duration(validityDays) * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		// No IsCA, no KeyUsageCertSign — leaf cert only (T-32-05).
	}

	// Issue from CA: parent=caCert, pub=csr.PublicKey, signer=caPriv.
	derBytes, err := x509.CreateCertificate(rand.Reader, template, caCert, csr.PublicKey, caPriv)
	if err != nil {
		return nil, fmt.Errorf("aggregate: SignCSR: create certificate: %w", err)
	}
	return derBytes, nil
}

// writeOwnerOnlyKey writes the raw Ed25519 private key bytes to path with owner-only
// permissions (0600). Mirrors LoadOrCreateSigningKey in internal/corpus/signer.go.
func writeOwnerOnlyKey(path string, key ed25519.PrivateKey) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create key directory: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("create key file %q: %w", path, err)
	}
	if _, err := f.Write([]byte(key)); err != nil {
		_ = f.Close()
		return fmt.Errorf("write key: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close key file: %w", err)
	}
	return platform.SetOwnerOnly(path)
}

// writeCertPEM PEM-encodes a DER certificate and writes it to path.
// Certificates are public material and use standard permissions (0644).
func writeCertPEM(path string, derBytes []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create cert directory: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("create cert file %q: %w", path, err)
	}
	if err := pem.Encode(f, &pem.Block{Type: "CERTIFICATE", Bytes: derBytes}); err != nil {
		_ = f.Close()
		return fmt.Errorf("encode cert PEM: %w", err)
	}
	return f.Close()
}
