// enroll_security_test.go — S1 adversarial test suite (Sybil + identity-takeover).
//
// This suite closes the loop on the S1 fix (D-01, T-36-S1): every case below
// asserts BOTH the reject/allow direction AND zero-state-mutation on
// rejection (no new store record, no leaf cert issued) — the fail-closed
// contract the aggregator's own doc comments already establish for every
// other rejection branch in handleEnroll/handlePush.
//
// This suite reuses the existing test harness (newTestCerts, startAggServer,
// generateTestCSR, postEnroll, enrollRequest/enrollResponse,
// buildMTLSClient) from server_test.go — it does not duplicate it.
package aggregate

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

// newAllowlistedServer is a small helper for this suite: it builds a fresh
// aggregator (newTestCerts + startAggServer) with an explicit, initially-empty
// CN allowlist loaded from a temp file and attached to the running server
// (mirroring how production Start() attaches cfg.AllowlistPath's loaded
// Allowlist to server.allowlist). Returns the address, the *server (for
// direct store/allowlist inspection), and the allowlist itself (so tests can
// Add CNs as needed).
func newAllowlistedServer(t *testing.T) (addr string, agg *server, allowlist *Allowlist) {
	t.Helper()
	tc := newTestCerts(t)
	tc.cfg.AllowlistPath = filepath.Join(t.TempDir(), "allowlist.json")

	allowlist, err := LoadAllowlist(tc.cfg.AllowlistPath)
	if err != nil {
		t.Fatalf("LoadAllowlist: %v", err)
	}

	addr, agg = startAggServer(t, tc)
	agg.allowlist = allowlist
	return addr, agg, allowlist
}

// TestEnrollRejectsNonAllowlistedCN verifies that a valid-bearer-token
// enrollment request whose CSR CommonName is NOT on the allowlist is
// rejected 403, with zero state mutation: no store record is created and no
// leaf cert is issued.
func TestEnrollRejectsNonAllowlistedCN(t *testing.T) {
	addr, agg, _ := newAllowlistedServer(t)
	client := buildMTLSClient(t, agg.caCertPEM, nil)

	machineID := "sybil-not-allowlisted"
	_, csrPEM := generateTestCSR(t, machineID)

	resp := postEnroll(t, client, addr, agg.cfg.EnrollmentToken, enrollRequest{
		CSRPEM:    string(csrPEM),
		MachineID: machineID,
	})
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusForbidden {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("non-allowlisted CN: got status %d, want 403; body: %q", resp.StatusCode, body)
	}

	var result enrollResponse
	body, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(body, &result)
	if result.CertPEM != "" {
		t.Error("non-allowlisted CN: response must not contain an issued cert (zero state mutation)")
	}
	if _, ok := agg.store.Get(machineID); ok {
		t.Error("non-allowlisted CN: store must NOT gain a record (zero state mutation)")
	}
}

// TestEnrollAllowsAllowlistedCN verifies that the SAME CN from
// TestEnrollRejectsNonAllowlistedCN succeeds (200, leaf cert issued, store
// record created) once explicitly added to the allowlist.
func TestEnrollAllowsAllowlistedCN(t *testing.T) {
	addr, agg, allowlist := newAllowlistedServer(t)
	client := buildMTLSClient(t, agg.caCertPEM, nil)

	machineID := "sybil-now-allowlisted"
	if err := allowlist.Add(machineID); err != nil {
		t.Fatalf("allowlist.Add: %v", err)
	}

	_, csrPEM := generateTestCSR(t, machineID)
	resp := postEnroll(t, client, addr, agg.cfg.EnrollmentToken, enrollRequest{
		CSRPEM:    string(csrPEM),
		MachineID: machineID,
	})
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("allowlisted CN: got status %d, want 200; body: %q", resp.StatusCode, body)
	}
	var result enrollResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decode enroll response: %v", err)
	}
	if result.CertPEM == "" {
		t.Error("allowlisted CN: response must contain an issued cert")
	}
	if _, ok := agg.store.Get(machineID); !ok {
		t.Error("allowlisted CN: store must gain a record after successful enrollment")
	}
}

// TestEnrollRejectsReenrollActiveCN verifies the identity-takeover closure:
// enrolling a CN successfully, then re-POSTing a fresh CSR for the SAME
// (still-active, non-revoked) CN returns 409, and the original record's
// identity (EnrolledAt, PublicKeyHex) is left completely unchanged — no
// un-revoke, no overwrite.
func TestEnrollRejectsReenrollActiveCN(t *testing.T) {
	addr, agg, allowlist := newAllowlistedServer(t)
	client := buildMTLSClient(t, agg.caCertPEM, nil)

	machineID := "takeover-target"
	if err := allowlist.Add(machineID); err != nil {
		t.Fatalf("allowlist.Add: %v", err)
	}

	_, csrPEM := generateTestCSR(t, machineID)
	resp := postEnroll(t, client, addr, agg.cfg.EnrollmentToken, enrollRequest{
		CSRPEM:    string(csrPEM),
		MachineID: machineID,
	})
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Fatalf("initial (victim) enroll: got %d, want 200; body: %q", resp.StatusCode, body)
	}
	resp.Body.Close()

	original, ok := agg.store.Get(machineID)
	if !ok {
		t.Fatal("store must have the victim's record after the initial enroll")
	}

	// Attacker (or a second legitimate attempt) re-submits a DIFFERENT
	// keypair's CSR for the SAME CommonName — simulating an identity
	// takeover attempt (T-36-S1b).
	_, attackerCSRPEM := generateTestCSR(t, machineID)
	resp2 := postEnroll(t, client, addr, agg.cfg.EnrollmentToken, enrollRequest{
		CSRPEM:    string(attackerCSRPEM),
		MachineID: machineID,
	})
	defer resp2.Body.Close()

	if resp2.StatusCode != http.StatusConflict {
		body, _ := io.ReadAll(resp2.Body)
		t.Fatalf("re-enroll active CN: got %d, want 409; body: %q", resp2.StatusCode, body)
	}

	after, ok := agg.store.Get(machineID)
	if !ok {
		t.Fatal("store must still have the victim's record after the rejected re-enroll")
	}
	if after.PublicKeyHex != original.PublicKeyHex {
		t.Error("re-enroll active CN: PublicKeyHex must be unchanged — the takeover attempt must not overwrite the victim's key")
	}
	if !after.EnrolledAt.Equal(original.EnrolledAt) {
		t.Error("re-enroll active CN: EnrolledAt must be unchanged")
	}
	if after.RevokedAt != nil {
		t.Error("re-enroll active CN: RevokedAt must remain nil (no un-revoke, no state change at all)")
	}
}

// TestEnrollAllowsReenrollRevokedCN verifies that a previously-revoked CN CAN
// re-enroll: revocation is not a permanent identity ban, only an active-record
// guard (RevokedAt != nil path is still allowed).
func TestEnrollAllowsReenrollRevokedCN(t *testing.T) {
	addr, agg, allowlist := newAllowlistedServer(t)
	client := buildMTLSClient(t, agg.caCertPEM, nil)

	machineID := "revoked-then-reenrolled"
	if err := allowlist.Add(machineID); err != nil {
		t.Fatalf("allowlist.Add: %v", err)
	}

	_, csrPEM := generateTestCSR(t, machineID)
	resp := postEnroll(t, client, addr, agg.cfg.EnrollmentToken, enrollRequest{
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
	resp2 := postEnroll(t, client, addr, agg.cfg.EnrollmentToken, enrollRequest{
		CSRPEM:    string(csrPEM2),
		MachineID: machineID,
	})
	defer resp2.Body.Close()

	if resp2.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp2.Body)
		t.Fatalf("re-enroll revoked CN: got %d, want 200; body: %q", resp2.StatusCode, body)
	}

	m, ok := agg.store.Get(machineID)
	if !ok {
		t.Fatal("store must have a record for the re-enrolled machine")
	}
	if m.RevokedAt != nil {
		t.Error("re-enroll revoked CN: the fresh record must be active (RevokedAt nil), not still revoked")
	}
}

// TestEnrollGatesOnCSRCommonNameNotBodyMachineID verifies T-36-S1c: the
// allowlist decision (and the stored identity) tracks csr.Subject.CommonName,
// NEVER the client-supplied request-body machine_id field — even when the two
// differ.
func TestEnrollGatesOnCSRCommonNameNotBodyMachineID(t *testing.T) {
	addr, agg, allowlist := newAllowlistedServer(t)
	client := buildMTLSClient(t, agg.caCertPEM, nil)

	csrCN := "csr-bound-identity"
	bodyMachineID := "attacker-chosen-body-id"

	// Case 1: allowlist the CSR CommonName but NOT the body machine_id.
	// A hardened gate must ALLOW this (it only looks at the CSR CN) and must
	// record the CSR CommonName as the stored identity, never the body value.
	if err := allowlist.Add(csrCN); err != nil {
		t.Fatalf("allowlist.Add(csrCN): %v", err)
	}
	_, csrPEM := generateTestCSR(t, csrCN)
	resp := postEnroll(t, client, addr, agg.cfg.EnrollmentToken, enrollRequest{
		CSRPEM:    string(csrPEM),
		MachineID: bodyMachineID, // deliberately different from the CSR CN
	})
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("CSR CN allowlisted (body differs): got %d, want 200; body: %q", resp.StatusCode, body)
	}
	if _, ok := agg.store.Get(csrCN); !ok {
		t.Error("stored identity must be the CSR CommonName, but no record was found for it")
	}
	if _, ok := agg.store.Get(bodyMachineID); ok {
		t.Error("stored identity must NOT be the client-supplied body machine_id field")
	}

	// Case 2: allowlist ONLY the body machine_id (not the CSR CommonName) for
	// a DIFFERENT machine. A hardened gate must REJECT this — an attacker
	// cannot bypass the allowlist by putting an authorized value in the body
	// field while presenting a CSR for an unauthorized CommonName.
	unauthorizedCSRCN := "csr-bound-identity-2"
	authorizedBodyOnly := "allowlisted-body-only"
	if err := allowlist.Add(authorizedBodyOnly); err != nil {
		t.Fatalf("allowlist.Add(authorizedBodyOnly): %v", err)
	}
	_, csrPEM2 := generateTestCSR(t, unauthorizedCSRCN)
	resp2 := postEnroll(t, client, addr, agg.cfg.EnrollmentToken, enrollRequest{
		CSRPEM:    string(csrPEM2),
		MachineID: authorizedBodyOnly, // allowlisted, but is NOT the CSR CN
	})
	defer resp2.Body.Close()

	if resp2.StatusCode != http.StatusForbidden {
		body, _ := io.ReadAll(resp2.Body)
		t.Fatalf("CSR CN not allowlisted (body IS allowlisted): got %d, want 403 — the gate must not follow the body field; body: %q", resp2.StatusCode, body)
	}
	if _, ok := agg.store.Get(unauthorizedCSRCN); ok {
		t.Error("unauthorized CSR CommonName must not gain a store record even when the body field is allowlisted")
	}
}

// TestAddIfAbsentOrRevoked directly unit-tests Store.AddIfAbsentOrRevoked
// across the absent / active / revoked branches, independent of the HTTP
// handler layer.
func TestAddIfAbsentOrRevoked(t *testing.T) {
	dir := t.TempDir()
	s, err := LoadStore(filepath.Join(dir, "enrolled.json"))
	if err != nil {
		t.Fatalf("LoadStore: %v", err)
	}

	// Absent record: insert succeeds.
	if err := s.AddIfAbsentOrRevoked(EnrolledMachine{
		MachineID:  "absent-then-added",
		EnrolledAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("AddIfAbsentOrRevoked (absent): unexpected error: %v", err)
	}
	if _, ok := s.Get("absent-then-added"); !ok {
		t.Error("AddIfAbsentOrRevoked (absent): record must be present after insert")
	}

	// Active record: reject, zero mutation.
	before, _ := s.Get("absent-then-added")
	err = s.AddIfAbsentOrRevoked(EnrolledMachine{
		MachineID:    "absent-then-added",
		PublicKeyHex: "attacker-supplied-key",
		EnrolledAt:   time.Now().UTC(),
	})
	if err == nil {
		t.Fatal("AddIfAbsentOrRevoked (active): expected an error, got nil")
	}
	after, _ := s.Get("absent-then-added")
	if after != before {
		t.Errorf("AddIfAbsentOrRevoked (active): record must be byte-for-byte unchanged; got %+v, want %+v", after, before)
	}

	// Revoked record: insert succeeds (supersedes the revoked record).
	if err := s.Revoke("absent-then-added", time.Now().UTC()); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if err := s.AddIfAbsentOrRevoked(EnrolledMachine{
		MachineID:    "absent-then-added",
		PublicKeyHex: "fresh-key-after-revoke",
		EnrolledAt:   time.Now().UTC(),
	}); err != nil {
		t.Fatalf("AddIfAbsentOrRevoked (revoked): unexpected error: %v", err)
	}
	final, ok := s.Get("absent-then-added")
	if !ok {
		t.Fatal("AddIfAbsentOrRevoked (revoked): record must be present after re-enroll")
	}
	if final.PublicKeyHex != "fresh-key-after-revoke" {
		t.Errorf("AddIfAbsentOrRevoked (revoked): PublicKeyHex got %q, want %q", final.PublicKeyHex, "fresh-key-after-revoke")
	}
	if final.RevokedAt != nil {
		t.Error("AddIfAbsentOrRevoked (revoked): the fresh record must be active (RevokedAt nil)")
	}
}
