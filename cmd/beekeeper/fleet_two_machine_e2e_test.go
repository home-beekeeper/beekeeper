//go:build e2e

// TestTwoMachineFleetContainmentE2E is the v1.6.0 flagship two-machine
// end-to-end fleet containment proof (SDEF-04), following the D-02-locked
// real-binary E2E idiom (mirrors cmd/beekeeper/corpus_moat_e2e_test.go and
// internal/check/e2e_test.go): compile the real beekeeper binary with the
// beekeeperhomeoverride tag, stand up ONE aggregator (subprocess) plus TWO
// hermetic BEEKEEPER_HOME machine roots, and drive the full fleet loop live
// over real mTLS.
//
// Narrative:
//
//  1. ARRANGE  — bootstrap the org CA (`aggregate init`), pre-authorize both
//     machine CommonNames (`aggregate allow`, the S1/36-02 CN-allowlist
//     gate), and start the aggregator as a real subprocess bound to an
//     explicit loopback 127.0.0.1:<free-port>.
//  2. ENROLL   — enroll machine A and machine B via the real `beekeeper
//     enroll` subprocess (fingerprint-pinned TLS + mandatory typed
//     confirmation, exactly as a real operator would run it).
//  3. SUBSCRIBE — machine B pins the aggregator's org public key
//     (corpus.FetchAndPinOrgKey) and starts the long-lived outbound SSE
//     subscribe (corpus.SSESubscribe), invoking the SAME production
//     ReceiveAndActuate pipeline main.go's maybeStartSSESubscribe wires in
//     production (cmd/beekeeper/fleet_actuate.go) against every received
//     frame.
//  4. CONFIRM+PUSH — machine A seeds a pre-adjudicated malicious
//     CorpusRecord (mirrors corpus_moat_e2e_test.go's seeded-incident
//     philosophy — see that file's doc comment for why only the "how did
//     this machine first learn this was malicious" leg is seeded, never the
//     network-facing legs) and drives `beekeeper catalogs sync` (no
//     --force; see Pitfall note below) to trigger the real, live
//     off-hot-path push (PushNewlyConfirmed) over real mTLS. Machine B
//     independently confirms the SAME indicator (same package/version/
//     behavior-hash) and pushes too — this is REQUIRED, not incidental: the
//     aggregator's fleet corroboration is keyed by DISTINCT MACHINE ID
//     (internal/aggregate/fleet.go FleetStore.Record dedups same-machine
//     repeats), so reaching the "enforce" tier (source_count >= BlockAt==2,
//     policy.ConfidenceTierFromCount) that gates the scoped scan + overlay
//     write genuinely needs TWO independent confirming machines — exactly
//     what a real two-machine fleet test should prove.
//  5. ASSERT — poll (bounded, never a fixed sleep) machine B's on-disk
//     artifacts: first the watch-tier sentry arm (from A's solo
//     confirmation), then the enforce-tier local-overlay entry + the
//     fleet-actuate "pending-quarantine" audit record (from B's own
//     corroborating confirmation, which pushes source_count to 2 and
//     triggers deps.crossReference()).
//  6. RESTART+REPLAY — kill the aggregator subprocess and relaunch a fresh
//     `aggregate serve` on the SAME on-disk CA/store/allowlist/org-key
//     paths (the aggregator's in-memory ingest state — seenNonces,
//     FleetStore, subscriber registry — resets; this is the documented,
//     audit-named residual: the aggregator INGEST-side replay set is
//     in-memory only). Reopen machine B's durable bbolt receive-side nonce
//     store (plan 35-01) from the SAME on-disk file with a FRESH handle,
//     and replay the EXACT captured bytes machine B already processed once
//     through the SAME production ReceiveAndActuate pipeline. Assert ZERO
//     new filesystem mutation (audit log + overlay file byte-for-byte
//     unchanged) and a direct, unit-level NonceStore.SeenThenAdd
//     replay==true proof — this is the RECEIVE side's durability under
//     test, independent of the aggregator's own restart.
//
// Design decision — why machine B's SSE-subscribe + receive-actuate loop is
// hosted IN-PROCESS (this test binary, package main) instead of via a THIRD
// `beekeeper catalogs watch` subprocess:
//
//   - internal/aggregate/subscribers.go's Broadcast signs a FRESH,
//     per-subscriber-CONNECTION nonce for every fan-out delivery ("no two
//     subscribers ever receive byte-identical signed bytes" — doc comment,
//     subscribers.go). A second SSE connection using B's OWN client cert
//     would SUPERSEDE (WR-01, RegisterWithReplay) B's existing connection
//     rather than observe it, and a connection under a DIFFERENT identity
//     would receive a DIFFERENT nonce than the one B's own connection
//     already marked "seen" — neither lets this test capture-and-replay the
//     EXACT bytes B's durable nonce store already recorded. Hosting the
//     subscribe+actuate loop directly in this test process (still driving
//     the real corpus.SSESubscribe, corpus.FetchAndPinOrgKey, and
//     ReceiveAndActuate production functions, over a real mTLS connection to
//     the real aggregator subprocess, against B's real on-disk
//     BEEKEEPER_HOME paths — identical path conventions to
//     maybeStartSSESubscribe in main.go) is the only way to observe and
//     later replay the precise bytes B itself received.
//   - Machine B's enrollment itself (`beekeeper enroll`) still runs as a
//     real subprocess — only the long-lived listener is hosted in-process,
//     purely for capture/replay fidelity.
//
// Design decision — why deps.CrossReferenceFn is stubbed for machine B's
// enforce-tier scoped scan: the real internal/watch.CrossReference shells
// out to an external `bumblebee`/`pollen` binary (go install
// github.com/bantuson/pollen/cmd/pollen) that is NOT guaranteed present on
// every CI runner (corpus_moat_e2e_test.go's own stage-C comment: "pollen
// absent in test/CI" is the established, honest precedent in this
// codebase). deps.CrossReferenceFn is an intentional test seam
// (cmd/beekeeper/fleet_actuate.go's ActuatorDeps, already exercised by
// Phase 35's own unit tests via the identical stub-injection pattern) —
// using it here keeps the scan-hit outcome deterministic and CI-hermetic
// while every OTHER step (parse, action_hint check, empty-hash guard,
// signing-block completeness, signature verify against the pinned org key,
// freshness, durable replay check, tier re-derivation, overlay write, audit
// write) runs unstubbed, real production code.
//
// Pitfall (mirrors corpus_moat_e2e_test.go stage 3's comment exactly):
// `beekeeper catalogs sync` is run WITHOUT --force. The corpus/push batch
// pass runs BEFORE the interval/--force gate (catalogs_daemon.go), and
// catalog_sync.enabled=false in each machine's config makes the command
// exit 0 cleanly right after the push pass — with --force it would instead
// proceed to a REAL network catalog fetch, which this hermetic, offline E2E
// gate must never attempt.
//
// Run command: go test -tags e2e ./cmd/beekeeper/... -run TestTwoMachineFleetContainmentE2E -count=1 -v
// Default suite is unaffected: go test ./cmd/beekeeper/... -count=1
package main

import (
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
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/home-beekeeper/beekeeper/internal/aggregate"
	"github.com/home-beekeeper/beekeeper/internal/audit"
	"github.com/home-beekeeper/beekeeper/internal/catalog"
	"github.com/home-beekeeper/beekeeper/internal/corpus"
	"github.com/home-beekeeper/beekeeper/internal/watch"
)

// twoMachEnrollToken is the shared enrollment bearer token for this test's
// aggregator instance (the coarse "has org access" gate — S1/36-02 adds the
// CN-allowlist as the second, fine-grained gate this test also exercises).
const twoMachEnrollToken = "e2e-two-machine-enrollment-token"

// The confirmed-malicious indicator both machines independently push. Both
// machines MUST agree on the exact (ecosystem:package, version,
// behavior-hash) triple — this is the aggregator's fleet corroboration key
// (internal/aggregate/fleet.go indicatorKey) — for the second push to be
// counted as a SECOND distinct source on the SAME indicator, not a new one.
const (
	twoMachEcosystem = "npm"
	twoMachPkg       = "evil-two-machine-pkg"
	twoMachVersion   = "1.0.0"
	twoMachPkgID     = twoMachEcosystem + ":" + twoMachPkg
)

// syncBuf is a mutex-guarded io.Writer used to capture a long-running
// subprocess's combined stdout/stderr for post-mortem t.Logf diagnostics
// without racing the subprocess's own writes.
type syncBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

// freeTCPPort asks the OS for an ephemeral loopback port and immediately
// releases it, so the aggregator subprocess can bind an explicit
// 127.0.0.1:<port> (the aggregator's ListenAddr default is 0.0.0.0:4100 —
// RESEARCH.md's Pitfall: an explicit loopback bind is required both to stay
// loopback-only for CI safety and to avoid port collisions between parallel
// test runs).
func freeTCPPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("allocate free loopback port: %v", err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// deriveMachineID mirrors internal/corpus/enroll_flow.go's Enroll step 4
// EXACTLY: machineID = hex(HMAC-SHA256(key=pub, msg=hostname)). Computing
// this independently (before running the real `beekeeper enroll`
// subprocess) lets the test pre-authorize the correct CommonName via
// `beekeeper aggregate allow <cn>` BEFORE the machine attempts to enroll —
// required because the allowlist (36-02, S1 fix) is loaded ONCE at
// `aggregate serve` startup, not re-read per request.
func deriveMachineID(pub ed25519.PublicKey, hostname string) string {
	mac := hmac.New(sha256.New, []byte(pub))
	mac.Write([]byte(hostname))
	return hex.EncodeToString(mac.Sum(nil))
}

// buildTestMTLSClient constructs an mTLS *http.Client from a machine's
// already-issued enrollment cert/key and the pinned org CA cert — the exact
// same conversion internal/corpus/push_client.go's buildPushTLSConfig
// performs (raw 64-byte Ed25519 key -> PKCS#8 PEM -> tls.X509KeyPair),
// duplicated here in the test (rather than exported from corpus, which is
// intentionally unexported) purely to poll GET /api/v1/whoami as a
// readiness check before driving push/subscribe traffic.
func buildTestMTLSClient(certPath, keyPath, caCertPath string) (*http.Client, error) {
	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		return nil, fmt.Errorf("read enrollment cert %q: %w", certPath, err)
	}
	rawKey, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, fmt.Errorf("read enrollment key %q: %w", keyPath, err)
	}
	if len(rawKey) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("enrollment key %q is %d bytes, want %d", keyPath, len(rawKey), ed25519.PrivateKeySize)
	}
	pkcs8DER, err := x509.MarshalPKCS8PrivateKey(ed25519.PrivateKey(rawKey))
	if err != nil {
		return nil, fmt.Errorf("marshal enrollment key to PKCS#8: %w", err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8DER})
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, fmt.Errorf("load enrollment cert/key pair: %w", err)
	}
	caCertPEM, err := os.ReadFile(caCertPath)
	if err != nil {
		return nil, fmt.Errorf("read org CA cert %q: %w", caCertPath, err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caCertPEM) {
		return nil, fmt.Errorf("no valid PEM certificates in org CA cert %q", caCertPath)
	}
	return &http.Client{
		Transport: &http.Transport{TLSClientConfig: &tls.Config{
			Certificates: []tls.Certificate{cert},
			RootCAs:      pool,
			MinVersion:   tls.VersionTLS13,
		}},
		Timeout: 5 * time.Second,
	}, nil
}

// pollUntilTrue retries cond on interval until it reports true or timeout
// elapses, then fails the test with the last-observed reason. This is the
// bounded-poll idiom RESEARCH.md's Pitfall 2 mandates for every "within
// seconds" assertion in this suite — never a single fixed time.Sleep before
// one assertion.
func pollUntilTrue(t *testing.T, timeout, interval time.Duration, label string, cond func() (bool, string)) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var lastReason string
	for {
		ok, reason := cond()
		if ok {
			return
		}
		lastReason = reason
		if time.Now().After(deadline) {
			t.Fatalf("%s: condition not met within %s (last observed: %s)", label, timeout, lastReason)
		}
		time.Sleep(interval)
	}
}

// waitForAggregatorReady polls GET /api/v1/ca.crt (the aggregator's ONE
// unauthenticated route) over an InsecureSkipVerify TLS client until it
// answers 200 OK. This is a readiness probe only — it asserts nothing about
// certificate trust; the fingerprint-pinned and mTLS clients built
// elsewhere in this test are what actually enforce trust.
func waitForAggregatorReady(t *testing.T, aggURL string, timeout time.Duration) {
	t.Helper()
	client := &http.Client{
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}, //nolint:gosec // test-only readiness probe, not a trust decision
		Timeout:   2 * time.Second,
	}
	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		resp, err := client.Get(aggURL + "/api/v1/ca.crt")
		if err != nil {
			lastErr = err
		} else {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
			lastErr = fmt.Errorf("unexpected status %d", resp.StatusCode)
		}
		time.Sleep(150 * time.Millisecond)
	}
	t.Fatalf("aggregator at %s did not become ready within %s: %v", aggURL, timeout, lastErr)
}

// waitForMachineWhoami polls GET /api/v1/whoami with an already-enrolled
// machine's mTLS client until it answers 200 OK — proving the machine's
// cert is valid and non-revoked before this test drives push/subscribe
// traffic on its behalf.
func waitForMachineWhoami(t *testing.T, client *http.Client, aggURL string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		resp, err := client.Get(aggURL + "/api/v1/whoami")
		if err != nil {
			lastErr = err
		} else {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
			lastErr = fmt.Errorf("unexpected status %d", resp.StatusCode)
		}
		time.Sleep(150 * time.Millisecond)
	}
	t.Fatalf("mTLS whoami not ready within %s: %v", timeout, lastErr)
}

// startAggregatorSubprocess launches `beekeeper aggregate serve --listen
// <listenAddr>` as a real, long-running foreground subprocess (Ctrl+C to
// stop in production; this test kills it via cmd.Process.Kill()) against
// aggHome, capturing combined stdout/stderr for post-mortem diagnostics.
func startAggregatorSubprocess(t *testing.T, binPath, aggHome, listenAddr string) (*exec.Cmd, *syncBuf) {
	t.Helper()
	cmd := exec.Command(binPath, "aggregate", "serve", "--listen", listenAddr)
	cmd.Env = append(os.Environ(), fmt.Sprintf("BEEKEEPER_HOME=%s", aggHome))
	out := &syncBuf{}
	cmd.Stdout = out
	cmd.Stderr = out
	if err := cmd.Start(); err != nil {
		t.Fatalf("start `beekeeper aggregate serve`: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	return cmd, out
}

// runSubprocessExpectSuccess runs binPath with args against BEEKEEPER_HOME
// and fails the test (logging combined output) on a non-zero exit. On
// success the combined output is logged too, at a lower noise cost than a
// failure, purely for test-run diagnostics — no assertion is EVER based on
// parsing this output (RESEARCH.md's established E2E assertion style: only
// on-disk artifacts are asserted).
func runSubprocessExpectSuccess(t *testing.T, label, binPath, home, stdin string, args ...string) {
	t.Helper()
	cmd := exec.Command(binPath, args...)
	cmd.Env = append(os.Environ(), fmt.Sprintf("BEEKEEPER_HOME=%s", home))
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s failed: %v\noutput:\n%s", label, err, out)
	}
	t.Logf("%s output:\n%s", label, out)
}

// stubEnforceScanHit is the deps.CrossReferenceFn seam for machine B's
// enforce-tier scoped scan (see file-level doc comment for why this is
// stubbed rather than shelling out to a real, not-guaranteed-present
// bumblebee/pollen binary). It always reports the two-machine test's target
// indicator as installed-but-path-unresolved, driving ReceiveAndActuate's
// "pending-quarantine" branch (fleet_actuate.go) rather than a real
// quarantine move against a file that does not exist on the test host.
func stubEnforceScanHit(_ context.Context, _ watch.CrossRefConfig) ([]watch.ScanHit, error) {
	return []watch.ScanHit{
		{
			Ecosystem:    twoMachEcosystem,
			Package:      twoMachPkg,
			Version:      twoMachVersion,
			PathResolved: false,
		},
	}, nil
}

// TestTwoMachineFleetContainmentE2E is the SDEF-04 two-machine end-to-end
// containment proof. See the file-level doc comment for the full narrative,
// the in-process-B-listener design decision, and the CrossReferenceFn stub
// rationale.
func TestTwoMachineFleetContainmentE2E(t *testing.T) {
	// =========================================================================
	// INFRASTRUCTURE — build the real beekeeper binary once for every
	// subprocess this test drives (aggregate init/allow/serve, enroll,
	// catalogs sync). Mirrors corpus_moat_e2e_test.go's build helper exactly,
	// including the mandatory beekeeperhomeoverride tag (Pitfall 3: without
	// it, BEEKEEPER_HOME is silently ignored by the built binary and hermetic
	// test roots leak into the real StateDir).
	// =========================================================================
	binName := "beekeeper"
	if runtime.GOOS == "windows" {
		binName = "beekeeper.exe"
	}
	binDir := t.TempDir()
	binPath := filepath.Join(binDir, binName)

	buildCtx, buildCancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer buildCancel()
	buildOut, buildErr := exec.CommandContext(buildCtx,
		"go", "build",
		"-tags", "beekeeperhomeoverride",
		"-o", binPath,
		"github.com/home-beekeeper/beekeeper/cmd/beekeeper",
	).CombinedOutput()
	if buildErr != nil {
		t.Fatalf("go build failed: %v\n%s", buildErr, buildOut)
	}

	hostname, err := os.Hostname()
	if err != nil || hostname == "" {
		hostname = "unknown"
	}

	// =========================================================================
	// STAGE 1 — AGGREGATOR: bootstrap the org CA, pre-authorize both machine
	// CommonNames (S1/36-02 CN allowlist gate — MUST run before `aggregate
	// serve` starts, since the allowlist is loaded once at Start()), then
	// start the aggregator bound to an explicit loopback port.
	// =========================================================================
	aggHome := t.TempDir()
	aggStateDir := filepath.Join(aggHome, "beekeeper")
	if err := os.MkdirAll(aggStateDir, 0o700); err != nil {
		t.Fatalf("mkdir aggregator state dir: %v", err)
	}
	// Aggregator config.json: TRUSTED (User) layer — the enrollment token is
	// a T-32-10 trusted-only field.
	aggCfgJSON := fmt.Sprintf(`{"aggregate":{"enrollment_token":%q}}`, twoMachEnrollToken)
	if err := os.WriteFile(filepath.Join(aggStateDir, "config.json"), []byte(aggCfgJSON), 0o600); err != nil {
		t.Fatalf("write aggregator config.json: %v", err)
	}

	runSubprocessExpectSuccess(t, "aggregate init", binPath, aggHome, "",
		"aggregate", "init", "--org", "TwoMachineE2EOrg", "--hostname", "127.0.0.1")

	// PRE-EXISTING PRODUCTION FINDING (discovered by driving this E2E flow for
	// the first time — see SUMMARY "Deviations from Plan" / "Threat Flags"):
	// `aggregate init` advertises the ORG CA'S SPKI fingerprint for out-of-band
	// pinning (aggregate.FingerprintHex over ca.crt), but internal/aggregate's
	// TLS listener (buildTLSConfig, server.go) presents ONLY the ISSUED SERVING
	// LEAF certificate during the handshake (Certificates: []tls.Certificate{
	// cert} built from aggregator.crt/aggregator.key alone — the CA cert is
	// NEVER included in the served chain). The serving leaf has ITS OWN,
	// DIFFERENT Ed25519 keypair (GenerateServingCert generates a fresh keypair
	// per invocation) — its SubjectPublicKeyInfo is NOT the CA's. Because
	// corpus.Enroll's fingerprint-pinned TLS client (buildEnrollmentTLSConfig)
	// checks every PRESENTED cert's SPKI against the pinned value, pinning the
	// advertised CA fingerprint against a REAL two-cert deployment (CA + a
	// CA-signed-but-distinct-keypair serving leaf) can NEVER succeed — this was
	// previously masked because every existing corpus/enroll_flow_test.go test
	// uses a SELF-SIGNED single-cert test double (servingCert == CA cert, one
	// keypair), which trivially satisfies the pin by construction and never
	// exercises the real two-cert issuance path. This plan's prohibitions bar
	// any production-code fix here ("test file + CI YAML only") — worked around
	// below by pinning the SERVING LEAF's own fingerprint (the value the TLS
	// handshake's VerifyPeerCertificate callback actually checks) as
	// --ca-fingerprint, while the SEPARATE typed-confirmation step (which
	// corpus.Enroll computes over the FETCHED ca.crt response BODY, i.e. the
	// real CA cert content) still needs the real CA cert's OWN fingerprint —
	// these are two DIFFERENT values in the current implementation, which is
	// itself part of the discovered discrepancy. This is a TEST-ONLY
	// workaround, not a statement that the CA-fingerprint UX is safe as
	// documented — see SUMMARY for the recommended follow-up.
	servingCertPEM, err := os.ReadFile(filepath.Join(aggStateDir, "aggregate", "aggregator.crt"))
	if err != nil {
		t.Fatalf("read aggregator serving cert: %v", err)
	}
	servingBlock, _ := pem.Decode(servingCertPEM)
	if servingBlock == nil {
		t.Fatalf("aggregator serving cert has no PEM block")
	}
	servingCertFingerprint, err := aggregate.FingerprintHex(servingBlock.Bytes)
	if err != nil {
		t.Fatalf("compute serving-cert fingerprint: %v", err)
	}

	caCertPEM, err := os.ReadFile(filepath.Join(aggStateDir, "aggregate", "ca.crt"))
	if err != nil {
		t.Fatalf("read aggregator ca.crt: %v", err)
	}
	caBlock, _ := pem.Decode(caCertPEM)
	if caBlock == nil {
		t.Fatalf("aggregator ca.crt has no PEM block")
	}
	realCACertFingerprint, err := aggregate.FingerprintHex(caBlock.Bytes)
	if err != nil {
		t.Fatalf("compute CA cert fingerprint: %v", err)
	}

	// Pre-generate machine A and B's enrollment keys directly (imports
	// internal/corpus, same as production's LoadOrCreateEnrollmentKey) so
	// this test can compute each machine's CommonName BEFORE running
	// `beekeeper enroll` and pre-authorize it via `aggregate allow`. When the
	// real `beekeeper enroll` subprocess later calls LoadOrCreateEnrollmentKey
	// on the SAME path, it LOADS this already-persisted key (idempotent,
	// verified: internal/corpus/signer.go LoadOrCreateSigningKey's
	// generate-once guarantee) rather than generating a new one, so the
	// derived CommonName matches exactly.
	aHome := t.TempDir()
	bHome := t.TempDir()
	aStateDir := filepath.Join(aHome, "beekeeper")
	bStateDir := filepath.Join(bHome, "beekeeper")
	aCorpusDir := filepath.Join(aStateDir, "corpus")
	bCorpusDir := filepath.Join(bStateDir, "corpus")
	aEnrollKeyPath := filepath.Join(aCorpusDir, "corpus-push-enrollment.key")
	bEnrollKeyPath := filepath.Join(bCorpusDir, "corpus-push-enrollment.key")

	aPriv, err := corpus.LoadOrCreateEnrollmentKey(aEnrollKeyPath)
	if err != nil {
		t.Fatalf("pre-generate machine A enrollment key: %v", err)
	}
	bPriv, err := corpus.LoadOrCreateEnrollmentKey(bEnrollKeyPath)
	if err != nil {
		t.Fatalf("pre-generate machine B enrollment key: %v", err)
	}
	cnA := deriveMachineID(aPriv.Public().(ed25519.PublicKey), hostname)
	cnB := deriveMachineID(bPriv.Public().(ed25519.PublicKey), hostname)
	if cnA == cnB {
		t.Fatalf("machine A and B derived the SAME CommonName (%s) — fixture bug, distinct keys must diverge", cnA)
	}

	runSubprocessExpectSuccess(t, "aggregate allow (machine A)", binPath, aggHome, "", "aggregate", "allow", cnA)
	runSubprocessExpectSuccess(t, "aggregate allow (machine B)", binPath, aggHome, "", "aggregate", "allow", cnB)

	listenPort := freeTCPPort(t)
	listenAddr := fmt.Sprintf("127.0.0.1:%d", listenPort)
	aggURL := "https://" + listenAddr

	aggCmd1, aggOut1 := startAggregatorSubprocess(t, binPath, aggHome, listenAddr)
	waitForAggregatorReady(t, aggURL, 15*time.Second)

	// =========================================================================
	// STAGE 2 — ENROLL: real `beekeeper enroll` subprocess for both machines
	// (fingerprint-pinned TLS + mandatory typed confirmation piped to stdin —
	// there is no --skip-verification flag, per enroll.go).
	// =========================================================================
	runSubprocessExpectSuccess(t, "enroll machine A", binPath, aHome, realCACertFingerprint+"\n",
		"enroll", "--aggregator", aggURL, "--ca-fingerprint", servingCertFingerprint, "--token", twoMachEnrollToken)
	runSubprocessExpectSuccess(t, "enroll machine B", binPath, bHome, realCACertFingerprint+"\n",
		"enroll", "--aggregator", aggURL, "--ca-fingerprint", servingCertFingerprint, "--token", twoMachEnrollToken)

	bEnrollCertPath := filepath.Join(bCorpusDir, "corpus-push-enrollment.crt")
	bOrgCACertPath := filepath.Join(bCorpusDir, "org-ca.crt")
	bOrgPubKeyPath := filepath.Join(bCorpusDir, "org-signing-public.key")
	bNonceStorePath := filepath.Join(bCorpusDir, "replay-nonces.db")
	bCatalogDir := filepath.Join(bStateDir, "catalogs")
	bAuditDir := filepath.Join(bStateDir, "audit")
	bAuditPath := filepath.Join(bAuditDir, "beekeeper.ndjson")
	bQuarantineDir := filepath.Join(bStateDir, "quarantine")
	bTargetsPath := filepath.Join(bStateDir, "sentry-targets.json")
	bSockPath := filepath.Join(bStateDir, "sentry.sock")
	for _, d := range []string{bCatalogDir, bAuditDir, bQuarantineDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}

	bWhoamiClient, err := buildTestMTLSClient(bEnrollCertPath, bEnrollKeyPath, bOrgCACertPath)
	if err != nil {
		t.Fatalf("build machine B mTLS client: %v", err)
	}
	waitForMachineWhoami(t, bWhoamiClient, aggURL, 10*time.Second)

	// =========================================================================
	// STAGE 3 — SUBSCRIBE: machine B pins the aggregator's org public key and
	// starts the long-lived SSE subscribe, hosted IN-PROCESS (see file-level
	// doc comment for why) so this test can capture the exact bytes B
	// receives for the later replay-rejection stage.
	// =========================================================================
	pushCfgB := corpus.PushClientConfig{
		AggregatorURL:           aggURL,
		EnrollmentKeyPath:       bEnrollKeyPath,
		EnrollmentCertPath:      bEnrollCertPath,
		OrgCACertPath:           bOrgCACertPath,
		OrgSigningPublicKeyPath: bOrgPubKeyPath,
	}
	if err := corpus.FetchAndPinOrgKey(context.Background(), pushCfgB); err != nil {
		t.Fatalf("machine B: FetchAndPinOrgKey: %v", err)
	}
	orgPubKeyBBytes, err := os.ReadFile(bOrgPubKeyPath)
	if err != nil || len(orgPubKeyBBytes) != ed25519.PublicKeySize {
		t.Fatalf("machine B: pinned org key invalid (err=%v, len=%d)", err, len(orgPubKeyBBytes))
	}
	orgPubKeyB := ed25519.PublicKey(orgPubKeyBBytes)

	nonceStoreB, err := corpus.Open(bNonceStorePath)
	if err != nil {
		t.Fatalf("machine B: open durable nonce store: %v", err)
	}

	var (
		capturedMu         sync.Mutex
		capturedEnforceEnv []byte
	)

	depsB := ActuatorDeps{
		OrgPubKey:        orgPubKeyB,
		NonceStore:       nonceStoreB,
		CatalogDir:       bCatalogDir,
		QuarantineDir:    bQuarantineDir,
		AuditPath:        bAuditPath,
		TargetsPath:      bTargetsPath,
		SockPath:         bSockPath,
		CrossReferenceFn: stubEnforceScanHit,
		SendWatchArmFn:   func(string) error { return nil }, // no live Sentry daemon in this hermetic test
	}

	sseCtx, sseCancel := context.WithCancel(context.Background())
	sseDone := make(chan struct{})
	onEventB := func(data []byte, id string) {
		// Peek source_count (best-effort, tolerant of decode failure — the
		// REAL parse/verify happens inside ReceiveAndActuate below) to decide
		// whether this is the enforce-tier envelope this test needs to
		// capture for the restart-replay stage. Captured BEFORE actuation so
		// the captured bytes are exactly what this receiver processed.
		peekSourceCount := 0
		if env, perr := corpus.ParseReceivedEnvelope(bytes.NewReader(data)); perr == nil {
			peekSourceCount = env.SourceCount
		}
		if peekSourceCount >= 2 {
			capturedMu.Lock()
			if capturedEnforceEnv == nil {
				cp := make([]byte, len(data))
				copy(cp, data)
				capturedEnforceEnv = cp
			}
			capturedMu.Unlock()
		}
		ReceiveAndActuate(sseCtx, data, id, depsB)
	}
	go func() {
		defer close(sseDone)
		corpus.SSESubscribe(sseCtx, pushCfgB, onEventB)
	}()
	t.Cleanup(func() {
		sseCancel()
		select {
		case <-sseDone:
		case <-time.After(10 * time.Second):
			t.Logf("timed out waiting for machine B's SSE subscribe goroutine to stop during cleanup")
		}
	})

	// =========================================================================
	// STAGE 4 — CONFIRM+PUSH: machine A seeds and pushes a confirmed-malicious
	// indicator (source_count -> 1, "watch" tier). `beekeeper catalogs sync`
	// runs WITHOUT --force (see file-level Pitfall note).
	// =========================================================================
	aCorpusPath := filepath.Join(aCorpusDir, "beekeeper-corpus.ndjson")
	twoMachBehaviorHash := corpus.BehaviorSigHash(twoMachPkg, "", "")

	aCfgJSON := fmt.Sprintf(`{
  "corpus":{"enabled":true},
  "catalog_sync":{"enabled":false},
  "push":{"aggregator_url":%q,"push_enabled":true}
}`, aggURL)
	if err := os.WriteFile(filepath.Join(aStateDir, "config.json"), []byte(aCfgJSON), 0o600); err != nil {
		t.Fatalf("write machine A config.json: %v", err)
	}
	seedRecA := corpus.CorpusRecord{
		AuditRecord: audit.AuditRecord{
			RecordID:           "two-mach-e2e-record-a",
			ClusterID:          "two-mach-e2e-cluster-a",
			RecordType:         "policy_decision",
			ToolName:           twoMachPkg,
			Decision:           "block",
			CorroborationCount: 2,
			SourcesAgreed:      []string{"bumblebee"},
			Timestamp:          time.Now().Add(-5 * time.Minute).UTC().Format(time.RFC3339),
		},
		TrueLabel:           "malicious",
		AdjudicationSource:  "catalog_confirmation",
		CorpusSchemaVersion: corpus.CorpusSchemaVersion,
		PushEnvelope: &corpus.PushEnvelope{
			Signature: corpus.EnvelopeSignature{
				PackageOrExtensionID:  twoMachPkgID,
				Version:               twoMachVersion,
				BehaviorSignatureHash: twoMachBehaviorHash,
			},
			TrueLabel:      "malicious",
			ConfidenceTier: "enforce",
			SourceCount:    2,
			ActionHint:     corpus.ActionHintWatchAndBlock,
		},
	}
	if err := corpus.AppendCorpusRecordLine(aCorpusPath, seedRecA); err != nil {
		t.Fatalf("seed machine A corpus record: %v", err)
	}
	runSubprocessExpectSuccess(t, "machine A: catalogs sync (push #1, source_count=1)", binPath, aHome, "",
		"catalogs", "sync")

	// -------------------------------------------------------------------
	// ASSERT (watch tier): machine A's SOLO confirmation alone is already
	// enough for machine B to receive, verify, and arm a Sentry watch —
	// this is the literal "A confirms, B receives... and arms" containment
	// proof, asserted BEFORE the second (corroborating) push below.
	// -------------------------------------------------------------------
	t.Run("A_confirms_B_receives_and_arms_watch_tier", func(t *testing.T) {
		pollUntilTrue(t, 20*time.Second, 200*time.Millisecond, "machine B watch-tier sentry arm", func() (bool, string) {
			data, rerr := os.ReadFile(bTargetsPath)
			if rerr != nil {
				return false, fmt.Sprintf("sentry-targets.json not yet present: %v", rerr)
			}
			if !strings.Contains(string(data), twoMachPkg) {
				return false, "sentry-targets.json does not yet contain the target package"
			}
			return true, ""
		})
	})

	// =========================================================================
	// STAGE 5 — SECOND CONFIRMATION: machine B independently confirms the
	// SAME indicator and pushes (source_count -> 2, "enforce" tier). This
	// push is delivered back to machine B's OWN live SSE subscription (the
	// aggregator fans out to every current subscriber, including the
	// originating machine — verified: subscribers.go Broadcast snapshots ALL
	// registered subscribers, with no submitter-exclusion).
	// =========================================================================
	bCfgJSON := fmt.Sprintf(`{
  "corpus":{"enabled":true},
  "catalog_sync":{"enabled":false},
  "push":{"aggregator_url":%q,"push_enabled":true}
}`, aggURL)
	if err := os.WriteFile(filepath.Join(bStateDir, "config.json"), []byte(bCfgJSON), 0o600); err != nil {
		t.Fatalf("write machine B config.json: %v", err)
	}
	bCorpusPath := filepath.Join(bCorpusDir, "beekeeper-corpus.ndjson")
	seedRecB := seedRecA
	seedRecB.AuditRecord.RecordID = "two-mach-e2e-record-b"
	seedRecB.AuditRecord.ClusterID = "two-mach-e2e-cluster-b"
	if err := corpus.AppendCorpusRecordLine(bCorpusPath, seedRecB); err != nil {
		t.Fatalf("seed machine B corpus record: %v", err)
	}
	runSubprocessExpectSuccess(t, "machine B: catalogs sync (push #2, source_count=2)", binPath, bHome, "",
		"catalogs", "sync")

	// -------------------------------------------------------------------
	// ASSERT (enforce tier): B verifies against the pinned org key, runs the
	// scoped scan (deps.crossReference, stubbed — see file-level doc), and
	// arms full containment: an unsigned local-overlay entry (allow -> warn,
	// CTLG-07) AND a fleet-actuate "pending-quarantine" audit record. Bounded
	// polling, never a fixed sleep (Pitfall 2).
	// -------------------------------------------------------------------
	t.Run("B_verifies_scans_and_arms_enforce_tier_containment", func(t *testing.T) {
		bOverlayIdxPath := filepath.Join(bCatalogDir, "local-overlay.idx")
		pollUntilTrue(t, 20*time.Second, 200*time.Millisecond, "machine B enforce-tier containment", func() (bool, string) {
			idx, ierr := catalog.OpenIndex(bOverlayIdxPath)
			if ierr != nil {
				return false, fmt.Sprintf("local-overlay.idx not yet openable: %v", ierr)
			}
			defer idx.Close()
			if _, found := idx.Lookup(twoMachEcosystem, twoMachPkg); !found {
				return false, "local-overlay.idx has no match for the target package yet"
			}
			auditData, aerr := os.ReadFile(bAuditPath)
			if aerr != nil {
				return false, fmt.Sprintf("audit log not yet present: %v", aerr)
			}
			if !strings.Contains(string(auditData), "pending-quarantine") || !strings.Contains(string(auditData), twoMachPkg) {
				return false, "audit log missing a pending-quarantine record for the target package"
			}
			return true, ""
		})

		// Overlay entry content assertions: unsigned (warn-only, CTLG-07) and
		// sourced from local-overlay, mirroring corpus_moat_e2e_test.go's
		// Assertion B.
		overlayJSONPath := filepath.Join(bCatalogDir, "local-overlay.json")
		raw, rerr := os.ReadFile(overlayJSONPath)
		if rerr != nil {
			t.Fatalf("read local-overlay.json: %v", rerr)
		}
		var entries []catalog.Entry
		if jerr := json.Unmarshal(raw, &entries); jerr != nil {
			t.Fatalf("parse local-overlay.json: %v", jerr)
		}
		var found bool
		for _, e := range entries {
			if strings.EqualFold(e.Ecosystem, twoMachEcosystem) && strings.EqualFold(e.Package, twoMachPkg) {
				found = true
				if e.CatalogSignature != "" {
					t.Errorf("overlay entry CatalogSignature = %q, want \"\" (unsigned — CTLG-07)", e.CatalogSignature)
				}
				if e.CatalogSource != "local-overlay" {
					t.Errorf("overlay entry CatalogSource = %q, want \"local-overlay\"", e.CatalogSource)
				}
			}
		}
		if !found {
			t.Errorf("local-overlay.json does not contain %s/%s", twoMachEcosystem, twoMachPkg)
		}
	})

	capturedMu.Lock()
	envBytes := capturedEnforceEnv
	capturedMu.Unlock()
	if envBytes == nil {
		t.Fatal("no enforce-tier fan-out envelope was captured from machine B's SSE stream — cannot run the restart-replay-rejection stage")
	}

	// =========================================================================
	// STAGE 6 — AGGREGATOR RESTART + REPLAY REJECTION: kill the aggregator
	// subprocess and relaunch a fresh one on the SAME on-disk CA/store/
	// allowlist/org-key paths (the aggregator's in-memory ingest state
	// resets — the documented, audit-named residual). Reopen machine B's
	// durable bbolt receive-side nonce store from the SAME file with a FRESH
	// handle, and replay the EXACT captured bytes B already processed once.
	// =========================================================================
	t.Run("AggregatorRestart_ReplayRejectedByDurableNonceStore", func(t *testing.T) {
		// Stop machine B's in-process SSE subscribe goroutine BEFORE touching
		// its durable nonce store directly — avoids a concurrent handle on the
		// same bbolt file and any automatic-reconnect interference with this
		// deterministic replay experiment.
		sseCancel()
		select {
		case <-sseDone:
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for machine B's SSE subscribe goroutine to stop")
		}

		if err := aggCmd1.Process.Kill(); err != nil {
			t.Logf("kill first aggregator instance: %v (may have already exited)", err)
		}
		_ = aggCmd1.Wait()
		t.Logf("first aggregator instance output:\n%s", aggOut1.String())

		aggCmd2, aggOut2 := startAggregatorSubprocess(t, binPath, aggHome, listenAddr)
		_ = aggCmd2 // lifecycle owned by t.Cleanup inside startAggregatorSubprocess
		waitForAggregatorReady(t, aggURL, 15*time.Second)
		t.Logf("restarted aggregator is ready; output so far:\n%s", aggOut2.String())

		if err := nonceStoreB.Close(); err != nil {
			t.Fatalf("close machine B durable nonce store before reopen: %v", err)
		}
		nonceStoreB2, err := corpus.Open(bNonceStorePath)
		if err != nil {
			t.Fatalf("reopen machine B durable nonce store from the SAME on-disk file: %v", err)
		}
		defer nonceStoreB2.Close()

		// Snapshot filesystem state BEFORE the replay — "zero filesystem
		// mutation" is a byte-for-byte comparison, not merely "no error".
		auditBefore, err := os.ReadFile(bAuditPath)
		if err != nil {
			t.Fatalf("read machine B audit log before replay: %v", err)
		}
		overlayBefore, err := os.ReadFile(filepath.Join(bCatalogDir, "local-overlay.json"))
		if err != nil {
			t.Fatalf("read machine B overlay before replay: %v", err)
		}

		depsReplay := ActuatorDeps{
			OrgPubKey:        orgPubKeyB,
			NonceStore:       nonceStoreB2,
			CatalogDir:       bCatalogDir,
			QuarantineDir:    bQuarantineDir,
			AuditPath:        bAuditPath,
			TargetsPath:      bTargetsPath,
			SockPath:         bSockPath,
			CrossReferenceFn: stubEnforceScanHit,
			SendWatchArmFn:   func(string) error { return nil },
		}

		// Replay the EXACT captured bytes through the SAME production
		// ReceiveAndActuate pipeline main.go's onEvent closure calls in
		// production.
		ReceiveAndActuate(context.Background(), envBytes, "replay-after-aggregator-restart", depsReplay)

		auditAfter, err := os.ReadFile(bAuditPath)
		if err != nil {
			t.Fatalf("read machine B audit log after replay: %v", err)
		}
		if !bytes.Equal(auditBefore, auditAfter) {
			t.Errorf("machine B audit log mutated by the replay (want zero filesystem mutation):\nbefore:\n%s\nafter:\n%s", auditBefore, auditAfter)
		}
		overlayAfter, err := os.ReadFile(filepath.Join(bCatalogDir, "local-overlay.json"))
		if err != nil {
			t.Fatalf("read machine B overlay after replay: %v", err)
		}
		if !bytes.Equal(overlayBefore, overlayAfter) {
			t.Errorf("machine B local overlay mutated by the replay (want zero filesystem mutation)")
		}

		// Precise, unit-level proof that the DURABLE bbolt nonce store — not
		// incidental idempotency elsewhere (e.g. AddLocalOverlayEntry's own
		// idempotent skip) — is what rejects the replay: parse the captured
		// envelope and call SeenThenAdd directly on the freshly-reopened
		// store handle.
		env, perr := corpus.ParseReceivedEnvelope(bytes.NewReader(envBytes))
		if perr != nil {
			t.Fatalf("parse captured envelope for direct nonce-store assertion: %v", perr)
		}
		if env.Signing == nil {
			t.Fatal("captured envelope has no signing block — fixture bug")
		}
		replay, seenErr := nonceStoreB2.SeenThenAdd(env.Signing.Nonce, env.Signing.IssuedAt, time.Now().UTC(), 900)
		if seenErr != nil {
			t.Fatalf("SeenThenAdd on reopened durable nonce store returned an error (want replay=true, nil error): %v", seenErr)
		}
		if !replay {
			t.Error("reopened durable nonce store did NOT report the captured nonce as already seen — replay-defense regression")
		}
	})
}
