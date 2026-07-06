package aggregate

// Internal test package (package aggregate, not aggregate_test) so tests can
// reach unexported symbols. Builds its OWN dedicated test server (rather than
// mutating the shared startPushAggServer helper in push_handler_test.go) that
// sets orgSigningKey and registers the GET /api/v1/org-key route, reusing the
// existing cert helpers (testCerts, newTestCerts, buildMTLSClient,
// enrollTestMachine, postEnroll, enrollResponse) from server_test.go /
// push_handler_test.go.

import (
	"crypto/ed25519"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/home-beekeeper/beekeeper/internal/corpus"
)

// orgKeyResponse is the JSON response from GET /api/v1/org-key.
type orgKeyResponse struct {
	OrgPublicKeyHex string `json:"org_public_key_hex"`
}

// startOrgKeyAggServer builds a *server with an org signing key loaded and
// registers the routes needed for org-key tests (ca.crt, enroll, whoami,
// org-key), starting a TLS listener on a random port. Returns the listener
// address, the server pointer, and the org private key (for assertion).
func startOrgKeyAggServer(t *testing.T, tc *testCerts) (addr string, agg *server, orgPriv ed25519.PrivateKey) {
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

	orgKeyPath := filepath.Join(tc.dir, "org-signing.key")
	orgPriv, err = corpus.LoadOrCreateSigningKey(orgKeyPath)
	if err != nil {
		t.Fatalf("corpus.LoadOrCreateSigningKey: %v", err)
	}

	agg = &server{
		cfg:           tc.cfg,
		caCertPEM:     caCertPEM,
		caCertDER:     caCertDER,
		caPriv:        caPriv,
		store:         store,
		orgSigningKey: orgPriv,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/ca.crt", agg.handleGetCACert)
	mux.HandleFunc("POST /api/v1/enroll", agg.handleEnroll)
	mux.HandleFunc("GET /api/v1/whoami", requireClientCert(agg.handleWhoami))
	mux.HandleFunc("GET /api/v1/org-key", requireClientCert(agg.handleOrgKey))

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	addr = l.Addr().String()

	tlsL := tls.NewListener(l, tlsCfg)
	t.Cleanup(func() { _ = tlsL.Close() })

	go func() { _ = http.Serve(tlsL, mux) }()

	return addr, agg, orgPriv
}

// TestOrgKeyEndpointRequiresClientCert verifies:
//   - A request with NO client cert to GET /api/v1/org-key returns 401
//     (requireClientCert).
//   - An enrolled-machine mTLS request returns 200 with org_public_key_hex
//     equal to hex(orgPriv.Public()) — the key the aggregator itself loaded,
//     never a client-supplied value.
func TestOrgKeyEndpointRequiresClientCert(t *testing.T) {
	tc := newTestCerts(t)
	addr, agg, orgPriv := startOrgKeyAggServer(t, tc)

	t.Run("no_client_cert_rejected_401", func(t *testing.T) {
		client := buildMTLSClient(t, tc.caCertPEM, nil)
		resp, err := client.Get("https://" + addr + "/api/v1/org-key")
		if err != nil {
			t.Fatalf("GET /api/v1/org-key (no cert): %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			body, _ := io.ReadAll(resp.Body)
			t.Errorf("no client cert: got %d, want 401; body: %q", resp.StatusCode, body)
		}
	})

	t.Run("enrolled_machine_gets_org_public_key", func(t *testing.T) {
		machineID := "org-key-test-machine"
		_, machineCert := enrollTestMachine(t, addr, tc, machineID)

		client := buildMTLSClient(t, tc.caCertPEM, &machineCert)
		resp, err := client.Get("https://" + addr + "/api/v1/org-key")
		if err != nil {
			t.Fatalf("GET /api/v1/org-key (enrolled): %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("enrolled machine: got %d, want 200; body: %q", resp.StatusCode, body)
		}

		var result orgKeyResponse
		if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
			t.Fatalf("decode org-key response: %v", err)
		}

		wantHex := hex.EncodeToString(orgPriv.Public().(ed25519.PublicKey))
		if result.OrgPublicKeyHex != wantHex {
			t.Errorf("org_public_key_hex = %q, want %q (the key loaded from OrgSigningKeyPath)",
				result.OrgPublicKeyHex, wantHex)
		}
	})

	_ = agg // agg retained for potential future direct-store assertions
}

// TestOrgKeyEndpointRevokedMachineRejected verifies that a revoked machine's
// mTLS request to GET /api/v1/org-key returns 403 (mirrors handleWhoami).
func TestOrgKeyEndpointRevokedMachineRejected(t *testing.T) {
	tc := newTestCerts(t)
	addr, agg, _ := startOrgKeyAggServer(t, tc)

	machineID := "org-key-revoked-machine"
	_, machineCert := enrollTestMachine(t, addr, tc, machineID)

	if err := agg.store.Revoke(machineID, time.Now().UTC()); err != nil {
		t.Fatalf("store.Revoke: %v", err)
	}

	client := buildMTLSClient(t, tc.caCertPEM, &machineCert)
	resp, err := client.Get("https://" + addr + "/api/v1/org-key")
	if err != nil {
		t.Fatalf("GET /api/v1/org-key (revoked): %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		body, _ := io.ReadAll(resp.Body)
		t.Errorf("revoked machine: got %d, want 403; body: %q", resp.StatusCode, body)
	}
}
