package aggregate

// Internal test package (package aggregate, not aggregate_test) so that tests
// can access unexported symbols: buildTLSConfig, loadTLSConfig, requireClientCert,
// and the server struct used in startAggServer.

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

// ---------------------------------------------------------------------------
// Task 2 tests: CA-cert endpoint, enrollment endpoint, revocation gate
// ---------------------------------------------------------------------------

// enrollRequest is the JSON body for POST /api/v1/enroll.
type enrollRequest struct {
	CSRPEM    string `json:"csr_pem"`
	MachineID string `json:"machine_id"`
}

// enrollResponse is the JSON response from POST /api/v1/enroll.
type enrollResponse struct {
	CertPEM   string `json:"cert_pem"`
	CACertPEM string `json:"ca_cert_pem"`
}

// postEnroll sends a POST /api/v1/enroll to addr with the given token + body.
// Returns the raw HTTP response.
func postEnroll(t *testing.T, client *http.Client, addr, token string, body enrollRequest) *http.Response {
	t.Helper()
	payload, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("json.Marshal enroll body: %v", err)
	}
	req, err := http.NewRequest("POST", "https://"+addr+"/api/v1/enroll", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("http.NewRequest enroll: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST /api/v1/enroll: %v", err)
	}
	return resp
}

// TestGetCACertEndpoint verifies that GET /api/v1/ca.crt returns 200 and
// a valid PEM-encoded certificate (the org CA cert) with no authentication.
func TestGetCACertEndpoint(t *testing.T) {
	tc := newTestCerts(t)
	addr, _ := startAggServer(t, tc)

	// Unauthenticated client (no client cert): only trusts the server cert.
	client := buildMTLSClient(t, tc.caCertPEM, nil)
	resp, err := client.Get("https://" + addr + "/api/v1/ca.crt")
	if err != nil {
		t.Fatalf("GET /api/v1/ca.crt: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("GET /api/v1/ca.crt status: got %d, want 200", resp.StatusCode)
	}

	body, _ := io.ReadAll(resp.Body)
	block, _ := pem.Decode(body)
	if block == nil {
		t.Fatalf("GET /api/v1/ca.crt: body is not valid PEM, got: %q", string(body))
	}
	if _, err := x509.ParseCertificate(block.Bytes); err != nil {
		t.Errorf("GET /api/v1/ca.crt: PEM is not a valid certificate: %v", err)
	}
}

// TestEnrollmentEndpointSignsCSR verifies that POST /api/v1/enroll with a valid
// bearer token and CSR:
//   - Returns 200 with cert_pem and ca_cert_pem JSON fields.
//   - The returned leaf cert chains to the org CA.
//   - The enrolled-machines store gains the machine entry.
func TestEnrollmentEndpointSignsCSR(t *testing.T) {
	tc := newTestCerts(t)
	addr, agg := startAggServer(t, tc)

	machineID := "test-machine-enroll-01"
	_, csrPEM := generateTestCSR(t, machineID)

	// No-cert client (enrollment is bearer-token auth, not mTLS).
	client := buildMTLSClient(t, tc.caCertPEM, nil)
	resp := postEnroll(t, client, addr, tc.cfg.EnrollmentToken, enrollRequest{
		CSRPEM:    string(csrPEM),
		MachineID: machineID,
	})
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("POST /api/v1/enroll: got %d, want 200; body: %q", resp.StatusCode, body)
	}

	var result enrollResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decode enroll response: %v", err)
	}
	if result.CertPEM == "" {
		t.Error("enroll response: cert_pem must not be empty")
	}
	if result.CACertPEM == "" {
		t.Error("enroll response: ca_cert_pem must not be empty")
	}

	// Verify the returned leaf cert chains to the org CA.
	leafBlock, _ := pem.Decode([]byte(result.CertPEM))
	if leafBlock == nil {
		t.Fatal("cert_pem is not valid PEM")
	}
	leaf, err := x509.ParseCertificate(leafBlock.Bytes)
	if err != nil {
		t.Fatalf("parse leaf cert: %v", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(tc.caCertPEM) {
		t.Fatal("failed to build org CA pool")
	}
	if _, err := leaf.Verify(x509.VerifyOptions{
		Roots:     pool,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}); err != nil {
		t.Errorf("leaf cert does not chain to org CA: %v", err)
	}

	// Verify the store gained the machine entry.
	m, ok := agg.store.Get(machineID)
	if !ok {
		t.Errorf("enrolled-machines store: machine %q not found after enroll", machineID)
	} else if m.MachineID != machineID {
		t.Errorf("store machine_id: got %q, want %q", m.MachineID, machineID)
	}
}

// TestEnrollWrongTokenRejected verifies that POST /api/v1/enroll with a wrong
// or absent bearer token returns 401 and leaves the store unchanged.
func TestEnrollWrongTokenRejected(t *testing.T) {
	tc := newTestCerts(t)
	addr, agg := startAggServer(t, tc)
	client := buildMTLSClient(t, tc.caCertPEM, nil)

	_, csrPEM := generateTestCSR(t, "machine-wrong-token")

	tests := []struct {
		name  string
		token string
	}{
		{"wrong token", "totally-wrong-token"},
		{"absent token", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := postEnroll(t, client, addr, tt.token, enrollRequest{
				CSRPEM:    string(csrPEM),
				MachineID: "machine-wrong-token",
			})
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusUnauthorized {
				body, _ := io.ReadAll(resp.Body)
				t.Errorf("POST /api/v1/enroll with wrong token: got %d, want 401; body: %q",
					resp.StatusCode, body)
			}
			// Store must be untouched.
			if _, ok := agg.store.Get("machine-wrong-token"); ok {
				t.Error("store must be unchanged after rejected enrollment (zero state mutation)")
			}
		})
	}
}

// TestRevokedMachineRejected verifies the ENROLL-05 revocation check:
//   - An active enrolled machine receives 200 from GET /api/v1/whoami.
//   - After revocation, the same client cert produces 403 (T-32-13).
//
// The TLS handshake still succeeds for the revoked machine (the cert is
// cryptographically valid); the 403 is an application-layer revocation check.
func TestRevokedMachineRejected(t *testing.T) {
	tc := newTestCerts(t)
	addr, agg := startAggServer(t, tc)

	machineID := "machine-to-revoke"
	machinePriv, csrPEM := generateTestCSR(t, machineID)

	// Enroll the machine (bearer-token path).
	client := buildMTLSClient(t, tc.caCertPEM, nil)
	resp := postEnroll(t, client, addr, tc.cfg.EnrollmentToken, enrollRequest{
		CSRPEM:    string(csrPEM),
		MachineID: machineID,
	})
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Fatalf("enroll failed: status %d, body %q", resp.StatusCode, body)
	}
	var result enrollResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		resp.Body.Close()
		t.Fatalf("decode enroll response: %v", err)
	}
	resp.Body.Close()

	// Build an mTLS client with the newly issued enrollment cert.
	leafBlock, _ := pem.Decode([]byte(result.CertPEM))
	if leafBlock == nil {
		t.Fatal("cert_pem is not valid PEM")
	}
	machineCert, err := tls.X509KeyPair(
		pem.EncodeToMemory(leafBlock),
		ed25519PrivToPKCS8PEM(t, machinePriv),
	)
	if err != nil {
		t.Fatalf("X509KeyPair for enrolled machine: %v", err)
	}
	mtlsClient := buildMTLSClient(t, tc.caCertPEM, &machineCert)

	// Active machine: whoami must return 200.
	whoamiResp, err := mtlsClient.Get("https://" + addr + "/api/v1/whoami")
	if err != nil {
		t.Fatalf("GET /api/v1/whoami (active): %v", err)
	}
	whoamiResp.Body.Close()
	if whoamiResp.StatusCode != http.StatusOK {
		t.Errorf("active machine: got %d, want 200", whoamiResp.StatusCode)
	}

	// Revoke the machine directly via the store (same store the handler uses).
	if err := agg.store.Revoke(machineID, time.Now().UTC()); err != nil {
		t.Fatalf("store.Revoke: %v", err)
	}

	// Revoked machine: same client cert, same TLS handshake, but whoami must return 403.
	revokedResp, err := mtlsClient.Get("https://" + addr + "/api/v1/whoami")
	if err != nil {
		t.Fatalf("GET /api/v1/whoami (revoked): %v", err)
	}
	defer revokedResp.Body.Close()
	if revokedResp.StatusCode != http.StatusForbidden {
		body, _ := io.ReadAll(revokedResp.Body)
		t.Errorf("revoked machine: got %d, want 403; body: %q", revokedResp.StatusCode, body)
	}
	body, _ := io.ReadAll(revokedResp.Body)
	if !strings.Contains(string(body), "machine revoked") {
		t.Errorf("revoked machine 403 body %q must contain 'machine revoked'", string(body))
	}
}

// TestAggregatorHTTPServerTimeouts verifies WR-04: the aggregator server sets a
// bounded ReadHeaderTimeout (slowloris guard) and IdleTimeout, but leaves
// ReadTimeout and WriteTimeout zero so the intentionally-unbounded SSE fan-out
// stream is never killed by a whole-request/response deadline.
func TestAggregatorHTTPServerTimeouts(t *testing.T) {
	srv := newAggregatorHTTPServer("127.0.0.1:0", http.NewServeMux(), &tls.Config{})

	if srv.ReadHeaderTimeout <= 0 {
		t.Error("ReadHeaderTimeout must be set (>0) to bound slowloris header dribbling")
	}
	if srv.IdleTimeout <= 0 {
		t.Error("IdleTimeout must be set (>0) to reclaim idle keep-alive connections")
	}
	if srv.ReadTimeout != 0 {
		t.Errorf("ReadTimeout must be 0 (unbounded) so SSE streaming is not killed; got %v", srv.ReadTimeout)
	}
	if srv.WriteTimeout != 0 {
		t.Errorf("WriteTimeout must be 0 (unbounded) so SSE streaming is not killed; got %v", srv.WriteTimeout)
	}
}

// ---------------------------------------------------------------------------
// Task 2 (S1 fix, D-01, T-36-S1) TDD RED tests: handleEnroll two-gate +
// Store.AddIfAbsentOrRevoked. These are the minimal RED-phase tests proving
// the handler-level behavior; the full adversarial suite (with
// zero-state-mutation assertions and the officially-named test functions)
// lives in enroll_security_test.go (Task 3).
// ---------------------------------------------------------------------------

// TestServerHandleEnrollAllowlistGate verifies the S1 fix's fine-grained gate:
// with a non-nil allowlist configured, a CSR whose CommonName is NOT on the
// allowlist is rejected 403; the same CN, once added to the allowlist,
// succeeds 200.
func TestServerHandleEnrollAllowlistGate(t *testing.T) {
	tc := newTestCerts(t)
	addr, agg := startAggServer(t, tc)

	allowlist, err := LoadAllowlist(filepath.Join(t.TempDir(), "allowlist.json"))
	if err != nil {
		t.Fatalf("LoadAllowlist: %v", err)
	}
	agg.allowlist = allowlist

	machineID := "task2-not-allowlisted"
	_, csrPEM := generateTestCSR(t, machineID)
	client := buildMTLSClient(t, tc.caCertPEM, nil)

	resp := postEnroll(t, client, addr, tc.cfg.EnrollmentToken, enrollRequest{
		CSRPEM:    string(csrPEM),
		MachineID: machineID,
	})
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("enroll non-allowlisted CN: got %d, want 403; body: %q", resp.StatusCode, body)
	}
	if _, ok := agg.store.Get(machineID); ok {
		t.Error("store must be unchanged after allowlist rejection (zero state mutation)")
	}

	// Now allowlist the CN and retry — must succeed.
	if err := allowlist.Add(machineID); err != nil {
		t.Fatalf("allowlist.Add: %v", err)
	}
	resp2 := postEnroll(t, client, addr, tc.cfg.EnrollmentToken, enrollRequest{
		CSRPEM:    string(csrPEM),
		MachineID: machineID,
	})
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp2.Body)
		t.Fatalf("enroll allowlisted CN: got %d, want 200; body: %q", resp2.StatusCode, body)
	}
}

// TestServerHandleEnrollRejectsActiveCNReenroll verifies the identity-takeover
// sub-fix: re-enrolling an already-active (non-revoked) CN returns 409 and
// leaves the existing record untouched.
func TestServerHandleEnrollRejectsActiveCNReenroll(t *testing.T) {
	tc := newTestCerts(t)
	addr, agg := startAggServer(t, tc)
	client := buildMTLSClient(t, tc.caCertPEM, nil)

	machineID := "task2-active-reenroll"
	_, csrPEM := generateTestCSR(t, machineID)

	resp := postEnroll(t, client, addr, tc.cfg.EnrollmentToken, enrollRequest{
		CSRPEM:    string(csrPEM),
		MachineID: machineID,
	})
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Fatalf("initial enroll: got %d, want 200; body: %q", resp.StatusCode, body)
	}
	resp.Body.Close()

	original, ok := agg.store.Get(machineID)
	if !ok {
		t.Fatal("store must have the machine after initial enroll")
	}

	// Re-submit a fresh CSR for the SAME CommonName — must be rejected.
	_, csrPEM2 := generateTestCSR(t, machineID)
	resp2 := postEnroll(t, client, addr, tc.cfg.EnrollmentToken, enrollRequest{
		CSRPEM:    string(csrPEM2),
		MachineID: machineID,
	})
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusConflict {
		body, _ := io.ReadAll(resp2.Body)
		t.Fatalf("re-enroll active CN: got %d, want 409; body: %q", resp2.StatusCode, body)
	}

	after, ok := agg.store.Get(machineID)
	if !ok {
		t.Fatal("store must still have the machine after rejected re-enroll")
	}
	if after.EnrolledAt != original.EnrolledAt || after.PublicKeyHex != original.PublicKeyHex {
		t.Error("existing record must be unchanged after a rejected active-CN re-enroll")
	}
}

// TestServerHandleEnrollAllowsRevokedCNReenroll verifies that a previously
// revoked CN CAN re-enroll (RevokedAt != nil path is still allowed).
func TestServerHandleEnrollAllowsRevokedCNReenroll(t *testing.T) {
	tc := newTestCerts(t)
	addr, agg := startAggServer(t, tc)
	client := buildMTLSClient(t, tc.caCertPEM, nil)

	machineID := "task2-revoked-reenroll"
	_, csrPEM := generateTestCSR(t, machineID)

	resp := postEnroll(t, client, addr, tc.cfg.EnrollmentToken, enrollRequest{
		CSRPEM:    string(csrPEM),
		MachineID: machineID,
	})
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Fatalf("initial enroll: got %d, want 200; body: %q", resp.StatusCode, body)
	}
	resp.Body.Close()

	if err := agg.store.Revoke(machineID, time.Now().UTC()); err != nil {
		t.Fatalf("Revoke: %v", err)
	}

	_, csrPEM2 := generateTestCSR(t, machineID)
	resp2 := postEnroll(t, client, addr, tc.cfg.EnrollmentToken, enrollRequest{
		CSRPEM:    string(csrPEM2),
		MachineID: machineID,
	})
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp2.Body)
		t.Fatalf("re-enroll revoked CN: got %d, want 200; body: %q", resp2.StatusCode, body)
	}
}

// TestStoreAddIfAbsentOrRevokedBranches unit-tests Store.AddIfAbsentOrRevoked
// directly across the absent / active / revoked branches.
func TestStoreAddIfAbsentOrRevokedBranches(t *testing.T) {
	dir := t.TempDir()
	s, err := LoadStore(filepath.Join(dir, "enrolled.json"))
	if err != nil {
		t.Fatalf("LoadStore: %v", err)
	}

	// Absent -> insert succeeds.
	if err := s.AddIfAbsentOrRevoked(EnrolledMachine{MachineID: "m1", EnrolledAt: time.Now().UTC()}); err != nil {
		t.Fatalf("AddIfAbsentOrRevoked (absent): unexpected error: %v", err)
	}
	if _, ok := s.Get("m1"); !ok {
		t.Fatal("m1 must be present after AddIfAbsentOrRevoked")
	}

	// Active (non-revoked) -> reject, no overwrite.
	if err := s.AddIfAbsentOrRevoked(EnrolledMachine{MachineID: "m1", PublicKeyHex: "attacker-key", EnrolledAt: time.Now().UTC()}); err == nil {
		t.Fatal("AddIfAbsentOrRevoked (active): expected error, got nil")
	}
	m, _ := s.Get("m1")
	if m.PublicKeyHex == "attacker-key" {
		t.Error("AddIfAbsentOrRevoked (active): must not overwrite the existing record")
	}

	// Revoked -> insert succeeds (supersedes the revoked record).
	if err := s.Revoke("m1", time.Now().UTC()); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if err := s.AddIfAbsentOrRevoked(EnrolledMachine{MachineID: "m1", PublicKeyHex: "new-key", EnrolledAt: time.Now().UTC()}); err != nil {
		t.Fatalf("AddIfAbsentOrRevoked (revoked): unexpected error: %v", err)
	}
	m2, ok := s.Get("m1")
	if !ok || m2.PublicKeyHex != "new-key" || m2.RevokedAt != nil {
		t.Errorf("AddIfAbsentOrRevoked (revoked): got %+v, want fresh non-revoked record", m2)
	}
}
