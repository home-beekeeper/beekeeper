package aggregate

// Internal test package (package aggregate, not aggregate_test) so that tests
// can access unexported symbols: buildTLSConfig, loadTLSConfig, requireClientCert,
// and the server struct used in startAggServer.

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testCerts holds all crypto material generated for a single test run.
type testCerts struct {
	dir       string
	caCertDER []byte
	caCertPEM []byte
	caPriv    ed25519.PrivateKey
	cfg       Config
}

// newTestCerts generates a throwaway CA + serving cert in t.TempDir() and returns
// a Config pointing at those files. All errors are fatal.
func newTestCerts(t *testing.T) *testCerts {
	t.Helper()
	dir := t.TempDir()

	caCertDER, err := GenerateCA("test-org", filepath.Join(dir, "ca.key"), filepath.Join(dir, "ca.crt"))
	if err != nil {
		t.Fatalf("GenerateCA: %v", err)
	}
	caPriv, _, err := LoadCA(filepath.Join(dir, "ca.key"), filepath.Join(dir, "ca.crt"))
	if err != nil {
		t.Fatalf("LoadCA: %v", err)
	}
	if err := GenerateServingCert(caPriv, caCertDER, "127.0.0.1",
		filepath.Join(dir, "srv.key"), filepath.Join(dir, "srv.crt")); err != nil {
		t.Fatalf("GenerateServingCert: %v", err)
	}
	caCertPEM, err := os.ReadFile(filepath.Join(dir, "ca.crt"))
	if err != nil {
		t.Fatalf("read CA cert PEM: %v", err)
	}

	return &testCerts{
		dir:       dir,
		caCertDER: caCertDER,
		caCertPEM: caCertPEM,
		caPriv:    caPriv,
		cfg: Config{
			CACertPath:           filepath.Join(dir, "ca.crt"),
			CAKeyPath:            filepath.Join(dir, "ca.key"),
			ServingCertPath:      filepath.Join(dir, "srv.crt"),
			ServingKeyPath:       filepath.Join(dir, "srv.key"),
			EnrolledMachinesPath: filepath.Join(dir, "enrolled.json"),
			EnrollmentToken:      "test-enrollment-token-secure",
		},
	}
}

// startAggServer builds a server struct with the given config, registers all
// routes, and starts a TLS listener on a random port. Returns the listener
// address and the server pointer (for direct store manipulation in tests).
// The listener is closed via t.Cleanup.
func startAggServer(t *testing.T, tc *testCerts) (addr string, agg *server) {
	t.Helper()

	tlsCfg, err := loadTLSConfig(tc.cfg)
	if err != nil {
		t.Fatalf("loadTLSConfig: %v", err)
	}

	caPriv, caCertDER, err := LoadCA(tc.cfg.CAKeyPath, tc.cfg.CACertPath)
	if err != nil {
		t.Fatalf("LoadCA: %v", err)
	}
	caCertPEM, err := os.ReadFile(tc.cfg.CACertPath)
	if err != nil {
		t.Fatalf("read CA cert PEM: %v", err)
	}
	store, err := LoadStore(tc.cfg.EnrolledMachinesPath)
	if err != nil {
		t.Fatalf("LoadStore: %v", err)
	}

	agg = &server{
		cfg:       tc.cfg,
		caCertPEM: caCertPEM,
		caCertDER: caCertDER,
		caPriv:    caPriv,
		store:     store,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/ca.crt", agg.handleGetCACert)
	mux.HandleFunc("POST /api/v1/enroll", agg.handleEnroll)
	mux.HandleFunc("GET /api/v1/whoami", requireClientCert(agg.handleWhoami))

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	addr = l.Addr().String()

	tlsL := tls.NewListener(l, tlsCfg)
	t.Cleanup(func() { _ = tlsL.Close() })

	go func() { _ = http.Serve(tlsL, mux) }()

	return addr, agg
}

// buildOrgCAPool returns an x509.CertPool containing only the org CA cert from tc.
func buildOrgCAPool(t *testing.T, tc *testCerts) *x509.CertPool {
	t.Helper()
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(tc.caCertPEM) {
		t.Fatal("failed to append org CA cert to pool")
	}
	return pool
}

// ed25519PrivToPKCS8PEM converts a raw ed25519.PrivateKey to PKCS#8 PEM,
// which is the format required by tls.X509KeyPair.
func ed25519PrivToPKCS8PEM(t *testing.T, priv ed25519.PrivateKey) []byte {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatalf("MarshalPKCS8PrivateKey: %v", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

// generateTestCSR creates a fresh Ed25519 keypair, generates a CSR for machineID,
// and returns the private key + PEM-encoded CSR.
func generateTestCSR(t *testing.T, machineID string) (ed25519.PrivateKey, []byte) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	template := &x509.CertificateRequest{
		Subject: pkix.Name{CommonName: machineID},
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, template, priv)
	if err != nil {
		t.Fatalf("CreateCertificateRequest: %v", err)
	}
	return priv, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})
}

// buildMTLSClient builds an http.Client that trusts caCertPEM for server
// verification and optionally presents a client cert (pass nil for no client cert).
func buildMTLSClient(t *testing.T, caCertPEM []byte, clientCert *tls.Certificate) *http.Client {
	t.Helper()
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caCertPEM) {
		t.Fatal("buildMTLSClient: failed to append CA cert to pool")
	}
	cfg := &tls.Config{
		RootCAs:    pool,
		MinVersion: tls.VersionTLS13,
	}
	if clientCert != nil {
		cfg.Certificates = []tls.Certificate{*clientCert}
	}
	return &http.Client{
		Transport: &http.Transport{TLSClientConfig: cfg},
	}
}

// ---------------------------------------------------------------------------
// Task 1 tests: TLS gate, mTLS config, mutual TLS handshake
// ---------------------------------------------------------------------------

// TestAggregateServeRefusesWithoutTLS verifies that Start returns an error
// containing "TLS configuration required" when the serving cert/key paths are
// empty, and never binds a port (AGG-02).
func TestAggregateServeRefusesWithoutTLS(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Empty Config: ServingCertPath == "" and ServingKeyPath == "".
	cfg := Config{}
	err := Start(ctx, cfg)
	if err == nil {
		t.Fatal("Start with empty serving-cert paths must return an error (AGG-02)")
	}
	if !strings.Contains(err.Error(), "TLS configuration required") {
		t.Fatalf("error must contain 'TLS configuration required', got: %q", err.Error())
	}
}

// TestBuildTLSConfigTLS13AndPool verifies that buildTLSConfig produces a
// tls.Config with:
//   - MinVersion == tls.VersionTLS13
//   - ClientAuth == tls.VerifyClientCertIfGiven
//   - InsecureSkipVerify == false
//   - ClientCAs non-nil (org CA pool populated)
func TestBuildTLSConfigTLS13AndPool(t *testing.T) {
	tc := newTestCerts(t)

	// Read the serving cert (already PEM); convert raw key to PKCS#8 PEM.
	caCertPEM := tc.caCertPEM
	servingCertPEM, err := os.ReadFile(tc.cfg.ServingCertPath)
	if err != nil {
		t.Fatalf("read serving cert: %v", err)
	}
	rawKey, err := os.ReadFile(tc.cfg.ServingKeyPath)
	if err != nil {
		t.Fatalf("read serving key: %v", err)
	}
	srvPriv := ed25519.PrivateKey(rawKey)
	servingKeyPEM := ed25519PrivToPKCS8PEM(t, srvPriv)

	tlsCfg, err := buildTLSConfig(caCertPEM, servingCertPEM, servingKeyPEM)
	if err != nil {
		t.Fatalf("buildTLSConfig: %v", err)
	}

	if tlsCfg.MinVersion != tls.VersionTLS13 {
		t.Errorf("MinVersion got %v, want tls.VersionTLS13 (%v)", tlsCfg.MinVersion, tls.VersionTLS13)
	}
	if tlsCfg.ClientAuth != tls.VerifyClientCertIfGiven {
		t.Errorf("ClientAuth got %v, want tls.VerifyClientCertIfGiven (%v)",
			tlsCfg.ClientAuth, tls.VerifyClientCertIfGiven)
	}
	if tlsCfg.InsecureSkipVerify {
		t.Error("InsecureSkipVerify must be false on the server TLS config")
	}
	if tlsCfg.ClientCAs == nil {
		t.Error("ClientCAs must be non-nil (org CA pool)")
	}
}

// TestMutualTLSWrongCAClientRejected verifies that a client presenting a cert
// issued by a FOREIGN CA (not the org CA) is rejected at the TLS handshake.
// The server uses VerifyClientCertIfGiven with ClientCAs = org CA pool.
func TestMutualTLSWrongCAClientRejected(t *testing.T) {
	tc := newTestCerts(t)
	addr, _ := startAggServer(t, tc)

	// Generate a completely separate (foreign) CA and issue a client cert from it.
	foreignDir := t.TempDir()
	foreignCACertDER, err := GenerateCA("foreign-org",
		filepath.Join(foreignDir, "foreign-ca.key"),
		filepath.Join(foreignDir, "foreign-ca.crt"))
	if err != nil {
		t.Fatalf("GenerateCA (foreign): %v", err)
	}
	foreignCAPriv, _, err := LoadCA(
		filepath.Join(foreignDir, "foreign-ca.key"),
		filepath.Join(foreignDir, "foreign-ca.crt"))
	if err != nil {
		t.Fatalf("LoadCA (foreign): %v", err)
	}

	// Sign a machine cert from the foreign CA.
	foreignMachinePriv, foreignCSRPEM := generateTestCSR(t, "foreign-machine")
	block, _ := pem.Decode(foreignCSRPEM)
	foreignLeafDER, err := SignCSR(block.Bytes, foreignCACertDER, foreignCAPriv, 365)
	if err != nil {
		t.Fatalf("SignCSR (foreign): %v", err)
	}
	foreignLeafPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: foreignLeafDER})

	// Build a tls.Certificate: foreign leaf cert + foreign machine key.
	foreignClientCert, err := tls.X509KeyPair(foreignLeafPEM, ed25519PrivToPKCS8PEM(t, foreignMachinePriv))
	if err != nil {
		t.Fatalf("X509KeyPair (foreign): %v", err)
	}

	// Client trusts the org CA (for server cert) but MUST present the foreign-CA cert.
	// Use GetClientCertificate (not Certificates) to force the client to always send
	// the cert regardless of the server's acceptable-CA list. Without this, Go's TLS
	// client silently skips sending the cert (because the foreign CA isn't in the
	// server's CertificateRequest acceptable-CA list), and VerifyClientCertIfGiven
	// would see no cert and pass through. GetClientCertificate bypasses that check.
	orgCAPool := buildOrgCAPool(t, tc)
	foreignTransport := &http.Transport{
		TLSClientConfig: &tls.Config{
			RootCAs:    orgCAPool,
			MinVersion: tls.VersionTLS13,
			GetClientCertificate: func(_ *tls.CertificateRequestInfo) (*tls.Certificate, error) {
				return &foreignClientCert, nil
			},
		},
	}
	client := &http.Client{Transport: foreignTransport}
	_, err = client.Get("https://" + addr + "/api/v1/ca.crt")
	if err == nil {
		t.Fatal("connection with foreign-CA client cert must be rejected (T-32-12)")
	}
	t.Logf("correctly rejected foreign-CA client: %v", err)
}

// TestMutualTLSOrgClientAccepted verifies that a client presenting a cert
// issued by the org CA completes the TLS handshake successfully.
func TestMutualTLSOrgClientAccepted(t *testing.T) {
	tc := newTestCerts(t)
	addr, _ := startAggServer(t, tc)

	// Issue an org-CA client cert (as if this machine just enrolled).
	machinePriv, csrPEM := generateTestCSR(t, "org-machine")
	block, _ := pem.Decode(csrPEM)
	leafDER, err := SignCSR(block.Bytes, tc.caCertDER, tc.caPriv, 365)
	if err != nil {
		t.Fatalf("SignCSR: %v", err)
	}
	leafPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER})

	orgClientCert, err := tls.X509KeyPair(leafPEM, ed25519PrivToPKCS8PEM(t, machinePriv))
	if err != nil {
		t.Fatalf("X509KeyPair (org client): %v", err)
	}

	// Org-CA client: trusts server cert and presents a valid org-CA cert.
	// The TLS handshake must succeed (HTTP response may be any status code).
	client := buildMTLSClient(t, tc.caCertPEM, &orgClientCert)
	resp, err := client.Get("https://" + addr + "/api/v1/ca.crt")
	if err != nil {
		t.Fatalf("org-CA client must be accepted by mTLS server (T-32-12): %v", err)
	}
	resp.Body.Close()
}
