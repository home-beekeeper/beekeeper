// Package scan implements the Beekeeper scan orchestrator (EDXT-04).
// It invokes the Pollen CLI when present, reads its NDJSON stdout, and merges
// it with Beekeeper-own per-extension catalog/release-age findings into one NDJSON
// stream. When Pollen is unavailable, a scan_status record is emitted and the
// Beekeeper-own scan continues uninterrupted.
package scan

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/home-beekeeper/beekeeper/internal/audit"
	"github.com/home-beekeeper/beekeeper/internal/catalog"
	"github.com/home-beekeeper/beekeeper/internal/policy"
	"github.com/home-beekeeper/beekeeper/internal/policyloader"
	"github.com/home-beekeeper/beekeeper/internal/watch"
)

// Config holds parameters for a Scan call.
type Config struct {
	Deep          bool
	ExtensionDirs []string
	IndexPath     string
	CacheDir      string
	AuditPath     string
	SocketToken   string
	HTTPClient    *http.Client
	Now           func() time.Time
}

// FindingRecord is one beekeeper-own extension-scan result emitted to the NDJSON stream.
type FindingRecord struct {
	RecordType  string   `json:"record_type"`
	ScannerName string   `json:"scanner_name"`
	Publisher   string   `json:"publisher,omitempty"`
	Name        string   `json:"name,omitempty"`
	Version     string   `json:"version,omitempty"`
	DisplayName string   `json:"display_name,omitempty"`
	Decision    string   `json:"decision"`
	Reason      string   `json:"reason"`
	RuleIDs     []string `json:"rule_ids"`
}

// Package-level injectable vars for tests.

// resolveScannerBinary locates the external inventory scanner on PATH, preferring
// upstream bumblebee (the recommended macOS/Linux tool) and falling back to pollen
// (the Windows-support fork — which is what resolves on Windows, where bumblebee has
// no native build). It returns the resolved executable path, the logical scanner
// name ("bumblebee" or "pollen") for provenance labelling, and an error if neither
// is on PATH. lookPath is injected so the resolution order is unit-testable.
func resolveScannerBinary(lookPath func(string) (string, error)) (path, name string, err error) {
	for _, candidate := range []string{"bumblebee", "pollen"} {
		if p, lerr := lookPath(candidate); lerr == nil {
			return p, candidate, nil
		}
	}
	return "", "", exec.ErrNotFound
}

// lookPollenFn resolves the inventory scanner binary (bumblebee-preferred,
// pollen-fallback, per resolveScannerBinary). The historical name is retained for
// continuity; it returns (path, scannerName, err) and is injectable for tests.
var lookPollenFn = func() (string, string, error) { return resolveScannerBinary(exec.LookPath) }

// runPollenFn is replaced in tests to yield canned lines without spawning a real process.
// Returns (channel, true) when the scanner is available, (nil, false) otherwise.
var runPollenFn = func(ctx context.Context, deep bool) (<-chan []byte, bool) {
	return defaultRunPollen(ctx, deep)
}

// pollenScanArgs builds the argument vector for the pollen scan subprocess.
// When deep is set, pollen's incident-response "deep" profile requires at least
// one explicit --root (it exits non-zero otherwise), so beekeeper supplies the
// user's home directory. home is os.UserHomeDir() ("" if it could not be resolved,
// in which case no --root is appended and pollen will report the missing-root error
// — which defaultRunPollen surfaces as an observable scan_error).
func pollenScanArgs(deep bool, home string) []string {
	args := []string{"scan"}
	if deep {
		args = append(args, "--profile", "deep")
		if home != "" {
			args = append(args, "--root", home)
		}
	}
	return args
}

// pollenCommand builds the *exec.Cmd that runs pollen. It is a package var so tests
// can substitute a helper process without spawning a real pollen binary.
var pollenCommand = func(ctx context.Context, bin string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, bin, args...)
}

// defaultRunPollen invokes pollen and streams its stdout NDJSON lines over the
// returned channel. Returns (nil, false) if pollen is not in PATH or fails to start.
// NOTE: no --format flag is passed — NDJSON is pollen's default output format.
// A non-zero pollen exit is surfaced as a scan_error line (fail-closed/observable)
// rather than a silent empty scan, so a failed subprocess is never a false success.
func defaultRunPollen(ctx context.Context, deep bool) (<-chan []byte, bool) {
	bin, scannerName, err := lookPollenFn()
	if err != nil {
		return nil, false
	}
	home, _ := os.UserHomeDir()
	cmd := pollenCommand(ctx, bin, pollenScanArgs(deep, home)...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, false
	}
	ch := make(chan []byte, 64)
	go func() {
		defer close(ch)
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			line := sc.Bytes()
			out := make([]byte, len(line))
			copy(out, line)
			ch <- out
		}
		if werr := cmd.Wait(); werr != nil {
			// Non-zero pollen exit — emit an observable scan_error instead of a
			// silent empty scan (fail-closed). stderr carries pollen's reason
			// (e.g. "profile=deep requires at least one explicit --root").
			rec := map[string]any{
				"record_type":  "scan_error",
				"scanner_name": "beekeeper",
				"source":       scannerName,
				"error":        fmt.Sprintf("%s subprocess exited non-zero: %v", scannerName, werr),
			}
			if detail := strings.TrimSpace(stderr.String()); detail != "" {
				rec["detail"] = detail
			}
			if b, merr := json.Marshal(rec); merr == nil {
				ch <- b
			}
		}
	}()
	return ch, true
}

// pollenAllowedRecordTypes is the exhaustive set of record_type values that a
// legitimate Pollen binary may emit. Any record whose record_type is absent from
// this set is dropped before being appended to the audit log to prevent a
// PATH-hijacked pollen from injecting arbitrary record_type lines (TM-RS-07).
//
// The set covers the five documented Pollen output types (npm package, editor-
// extension, browser-extension, mcp-config, scan_summary) plus the two
// self-generated error types that Beekeeper itself synthesises when pollen exits
// non-zero or emits malformed JSON.
var pollenAllowedRecordTypes = map[string]bool{
	"package":      true, // npm, editor-extension, browser-extension, mcp-config
	"finding":      true, // pollen vulnerability finding record
	"scan_summary": true, // end-of-scan summary
	"scan_error":   true, // non-zero exit / malformed NDJSON (beekeeper-synthesised)
	"scan_status":  true, // pollen unavailable notice (beekeeper-synthesised)
}

// pollenRecordTypeAllowed reports whether a raw NDJSON line emitted by pollen
// carries a known-valid record_type. It returns false for any record with a
// missing, null, non-string, or unrecognised record_type, preventing log
// injection into beekeeper.ndjson (TM-RS-07).
func pollenRecordTypeAllowed(line []byte) bool {
	var probe struct {
		RecordType string `json:"record_type"`
	}
	if err := json.Unmarshal(line, &probe); err != nil {
		return false
	}
	return pollenAllowedRecordTypes[probe.RecordType]
}

// pollenAuditableRecordTypes is the subset of allowed pollen record types that
// carry forensic value and are therefore appended to the integrity-critical
// audit log (beekeeper.ndjson). It deliberately EXCLUDES the benign high-volume
// "package" inventory type: a single scan emits thousands of "package" records
// (the machine's full dependency inventory — >14k on a typical dev box), which
// would bloat the audit log and bury the security-relevant records. Inventory is
// still streamed to scan stdout; it simply is not part of the security audit
// trail. This is a noise-control narrowing layered ON TOP OF the TM-RS-07
// injection gate (pollenAllowedRecordTypes) — it never widens what may reach the
// audit log, only restricts it further (#13).
var pollenAuditableRecordTypes = map[string]bool{
	"finding":      true, // pollen vulnerability finding record — primary security signal
	"scan_summary": true, // one per scan: counts, roots, duration
	"scan_error":   true, // non-zero exit / malformed NDJSON (beekeeper-synthesised)
	"scan_status":  true, // pollen unavailable notice (beekeeper-synthesised)
	// "package" intentionally omitted — benign bulk inventory, see doc comment.
}

// pollenRecordTypeAuditable reports whether a known-valid pollen NDJSON line
// should be appended to the audit log. Callers must first confirm the line is
// allowed via pollenRecordTypeAllowed; this helper only further narrows the
// allowed set to the forensically-meaningful types (#13).
func pollenRecordTypeAuditable(line []byte) bool {
	var probe struct {
		RecordType string `json:"record_type"`
	}
	if err := json.Unmarshal(line, &probe); err != nil {
		return false
	}
	return pollenAuditableRecordTypes[probe.RecordType]
}

// Scan orchestrates the Pollen CLI (when available) and the Beekeeper-own
// per-extension catalog/release-age scan, writing merged NDJSON results to out.
func Scan(ctx context.Context, cfg Config, out io.Writer) error {
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 4 * time.Second}
	}
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}

	ch, ok := runPollenFn(ctx, cfg.Deep)
	if ok {
		for line := range ch {
			if len(line) == 0 {
				continue
			}
			// Validate JSON — fail-closed on malformed subprocess output.
			var probe json.RawMessage
			if err := json.Unmarshal(line, &probe); err != nil {
				warn := map[string]any{
					"record_type":  "scan_error",
					"scanner_name": "beekeeper",
					"source":       "scanner",
					"error":        "malformed NDJSON from the inventory scanner subprocess",
				}
				_ = writeJSONLine(out, warn)
				continue
			}
			// TM-RS-07: validate record_type against allowlist before appending to
			// the audit log. A PATH-hijacked pollen could otherwise inject arbitrary
			// record_type lines into beekeeper.ndjson. Unknown types are still passed
			// through to out (scan consumers can decide), but are never written to the
			// integrity-critical audit log.
			if !pollenRecordTypeAllowed(line) {
				// Unknown record_type: pass through to scan output for transparency
				// but skip audit-log append to prevent forensic spoofing.
				_, _ = fmt.Fprintf(out, "%s\n", line)
				continue
			}
			// Known record_type: always pass through to scan output. Append to the
			// integrity-critical audit log ONLY for forensically-meaningful types
			// (finding / scan_summary / scan_* status). Benign bulk "package"
			// inventory (thousands of records per scan) is excluded to prevent
			// audit-log bloat + signal dilution — it lives in scan stdout only (#13).
			_, _ = fmt.Fprintf(out, "%s\n", line)
			if cfg.AuditPath != "" && pollenRecordTypeAuditable(line) {
				_ = appendRawAuditLine(cfg.AuditPath, line)
			}
		}
	} else {
		// Pollen not in PATH or failed to start — degrade gracefully.
		status := map[string]any{
			"record_type":        "scan_status",
			"pollen_unavailable": true,
			"scanner_name":       "beekeeper",
		}
		if err := writeJSONLine(out, status); err != nil {
			return fmt.Errorf("write pollen_unavailable status: %w", err)
		}
		if cfg.AuditPath != "" {
			if b, err := json.Marshal(status); err == nil {
				_ = appendRawAuditLine(cfg.AuditPath, b)
			}
		}
	}

	return beekeeperScan(ctx, cfg, out)
}

// beekeeperScan walks cfg.ExtensionDirs, evaluates each extension via catalog
// and release-age policy, and emits a FindingRecord per extension to out.
func beekeeperScan(ctx context.Context, cfg Config, out io.Writer) error {
	if len(cfg.ExtensionDirs) == 0 {
		return nil
	}

	// Open the mmap index; if unavailable, proceed with nil (OSV/Socket only).
	var bbIdx *catalog.Index
	if cfg.IndexPath != "" {
		if idx, err := catalog.OpenIndex(cfg.IndexPath); err == nil {
			bbIdx = idx
			defer bbIdx.Close()
		} else {
			_ = writeJSONLine(out, map[string]any{
				"record_type":  "scan_error",
				"scanner_name": "beekeeper",
				"error":        fmt.Sprintf("catalog index unavailable: %v", err),
			})
		}
	}

	for _, dir := range cfg.ExtensionDirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			extPath := filepath.Join(dir, entry.Name())
			manifest, err := watch.ParseManifest(extPath)
			if err != nil {
				continue // ErrNoManifest: not an extension
			}
			if err := evaluateExtension(ctx, cfg, bbIdx, manifest, extPath, out); err != nil {
				return err
			}
		}
	}
	return nil
}

// evaluateExtension runs catalog + release-age evaluation for a single extension
// and writes a FindingRecord to out and an AuditRecord if configured.
func evaluateExtension(
	ctx context.Context,
	cfg Config,
	bbIdx *catalog.Index,
	manifest watch.ExtensionManifest,
	_ string,
	out io.Writer,
) error {
	publisher := strings.ToLower(manifest.Publisher)
	name := strings.ToLower(manifest.Name)
	version := manifest.Version
	pkg := publisher + "." + name

	// Per-extension network timeout.
	netCtx, netCancel := context.WithTimeout(ctx, 3*time.Second)
	defer netCancel()

	var osvAdapter policy.MultiCatalogLookup = &catalog.OSVAdapter{
		Client:   cfg.HTTPClient,
		CacheDir: cfg.CacheDir,
		Ctx:      netCtx,
	}
	var socketAdapter policy.MultiCatalogLookup
	if cfg.SocketToken != "" {
		socketAdapter = catalog.SocketAdapter{
			Client:   cfg.HTTPClient,
			CacheDir: cfg.CacheDir,
			Token:    cfg.SocketToken,
			Ctx:      netCtx,
		}
	}
	// The overlay is a fourth optional source (local-overlay; nil when absent →
	// fail-closed-safe, no overlay match = no escalation). NewMultiIndexWithOverlay
	// silently leaves Overlay=nil when overlayPath is empty or the file cannot be
	// opened, so a first-run machine with no local-overlay.idx proceeds exactly as
	// before — no error, no fail-open, no behavior change (FRB-05 fail-closed guard).
	var overlayPath string
	if cfg.CacheDir != "" {
		overlayPath = filepath.Join(cfg.CacheDir, "local-overlay.idx")
	}
	multiIdx := catalog.NewMultiIndexWithOverlay(bbIdx, osvAdapter, socketAdapter, overlayPath)
	// Close ONLY the overlay index in a dedicated defer (scoped to this call —
	// evaluateExtension runs once per extension). bbIdx is a caller-owned handle
	// opened once in RunScan and closed there; calling multiIdx.Close() here
	// would double-close it — DO NOT do that.
	defer func() {
		if multiIdx.Overlay != nil {
			_ = multiIdx.Overlay.Close()
		}
	}()

	// Load policy overlay files and derive corroboration thresholds (INT-WARN-1).
	// Missing/unreadable policies dir = no overlay (non-fatal for scan).
	var policyFiles []policyloader.PolicyFile
	if cfg.CacheDir != "" {
		policiesDir := filepath.Join(filepath.Dir(cfg.CacheDir), "policies")
		policyFiles, _ = policyloader.LoadPolicyDir(policiesDir)
	}
	thresholds := policyloader.ThresholdsFromPolicyFiles(policyFiles)
	// CORR-02: thread catalog sanity state into thresholds.
	thresholds.CatalogHealthy = resolveCatalogHealthy(cfg.CacheDir)

	tc := policy.ToolCall{
		ToolName: "scan",
		ToolInput: map[string]any{
			"ecosystem": "editor-extension",
			"package":   pkg,
			"version":   version,
		},
	}
	catalogDecision := policy.Evaluate(tc, multiIdx, thresholds, policy.AgentContext{})

	// Apply policy overlay (package_allowlist / sensitive_path rules).
	if len(policyFiles) > 0 {
		catalogDecision = policyloader.ApplyPolicyOverlay(policyFiles, tc, catalogDecision)
	}

	now := cfg.Now()
	ageMinutes, missing, _ := catalog.FetchMarketplaceAge(netCtx, cfg.HTTPClient, cfg.CacheDir, publisher, name, version, now)
	ageDecision := policy.EvaluateReleaseAge(policy.ReleaseAgeInput{
		Ecosystem:        "editor-extension",
		Package:          pkg,
		AgeMinutes:       ageMinutes,
		TimestampMissing: missing,
	}, policy.DefaultReleaseAgeConfig())

	// hit is true if the age evaluation blocks, OR the catalog decision found
	// ANY match at all (including "warn"-tier, e.g. a single-source, unsigned
	// local-overlay entry — CatalogSignature=="" per CTLG-07). Without this,
	// evaluateExtension would silently collapse a warn-tier finding (like the
	// FRB-05/ACT-06 overlay escalation this scan surface must now report) back
	// into a generic "allow" finding, defeating the purpose of consulting the
	// overlay here at all.
	hit := catalogDecision.Level != "allow" || !ageDecision.Allow
	effectiveDecision := catalogDecision
	if !ageDecision.Allow && catalogDecision.Allow {
		effectiveDecision = ageDecision
	}

	ruleIDs := []string{"EDXT-04"}
	decision := "allow"
	reason := "no catalog match"
	if hit {
		decision = effectiveDecision.Level
		reason = effectiveDecision.Reason
		ruleIDs = append(ruleIDs, effectiveDecision.RuleIDs...)
	}

	rec := FindingRecord{
		RecordType:  "finding",
		ScannerName: "beekeeper",
		Publisher:   manifest.Publisher,
		Name:        manifest.Name,
		Version:     version,
		DisplayName: manifest.DisplayName,
		Decision:    decision,
		Reason:      reason,
		RuleIDs:     ruleIDs,
	}
	if err := writeJSONLine(out, rec); err != nil {
		return fmt.Errorf("write finding record: %w", err)
	}

	if cfg.AuditPath != "" {
		cleanDecision := policy.Decision{
			Allow:   true,
			Level:   "allow",
			Reason:  "no catalog match",
			RuleIDs: []string{"EDXT-04"},
		}
		auditDecision := effectiveDecision
		if !hit {
			auditDecision = cleanDecision
		}
		auditRec := audit.FromDecision(tc, auditDecision, generateScanID(), time.Now().UTC().Format(time.RFC3339), policy.AgentContext{})
		if w, err := audit.NewWriter(cfg.AuditPath); err == nil {
			_ = w.Write(auditRec)
			w.Close()
		}
	}
	return nil
}

func writeJSONLine(w io.Writer, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s\n", data)
	return err
}

func appendRawAuditLine(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(data, '\n'))
	return err
}

func generateScanID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("scan-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}
