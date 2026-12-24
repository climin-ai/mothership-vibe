package agent

import (
	"archive/tar"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/policy"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

// Phase 9 MR-11 — independent candidate verification evidence
// (HARDENING.md §B.10).
//
// Go identifies the exact candidate, copies it to a disposable directory
// (Force combines selected branches in a temporary snapshot), maps the frozen
// Brief's declarative checks to permitted runners and executes them through
// the existing tools run_command sandbox and policy/approval path. Every check
// records its identity, exit status, duration, sandbox layer, bounded redacted
// output and the candidate digest. The agent's model context and the Force
// Captain never execute shell commands; the Captain stays read-only.

const (
	// DefaultEvidenceOutputBytes bounds one check's recorded output.
	DefaultEvidenceOutputBytes = 8 * 1024
	// DefaultVerificationTimeout bounds one check when not configured.
	DefaultVerificationTimeout = 60 * time.Second
	// MaxVerificationTimeout mirrors tools.RunCommandMaxTimeout.
	MaxVerificationTimeout = tools.RunCommandMaxTimeout
)

// Verification report statuses (packages/shared evidence.schema.ts).
const (
	VerificationStatusPassed     = "passed"
	VerificationStatusFailed     = "failed"
	VerificationStatusBlocked    = "blocked"
	VerificationStatusIncomplete = "incomplete"
	VerificationStatusCancelled  = "cancelled"
	VerificationStatusConflict   = "conflict"
)

// Evidence check statuses.
const (
	EvidenceStatusPassed      = "passed"
	EvidenceStatusFailed      = "failed"
	EvidenceStatusUnavailable = "unavailable"
	EvidenceStatusDenied      = "denied"
	EvidenceStatusTimedOut    = "timed_out"
	EvidenceStatusCancelled   = "cancelled"
	EvidenceStatusError       = "error"
	EvidenceStatusSkipped     = "skipped"
)

// EvidenceCheckTypeBrowser is explicitly unavailable until BR-4.
const EvidenceCheckTypeBrowser = "browser"

// BrowserChecksUnavailableReason is recorded when a browser check is asked for.
const BrowserChecksUnavailableReason = "Browser checks are unavailable until BR-4."

// CandidateBranch identifies one selected Force branch tip.
type CandidateBranch struct {
	MemberID  string `json:"member_id"`
	Name      string `json:"name"`
	Branch    string `json:"branch"`
	TipCommit string `json:"tip_commit"`
}

// CandidateIdentity identifies the exact candidate checked by MR-11.
type CandidateIdentity struct {
	Kind              string            `json:"kind"`
	WorkspaceID       string            `json:"workspace_id,omitempty"`
	BaseCommit        string            `json:"base_commit"`
	CandidateDigest   string            `json:"candidate_digest"`
	WorkingDiffDigest string            `json:"working_diff_digest,omitempty"`
	Branches          []CandidateBranch `json:"branches,omitempty"`
	BriefVersion      int               `json:"brief_version,omitempty"`
	ObjectiveHash     string            `json:"objective_hash,omitempty"`
	CriteriaDigest    string            `json:"criteria_digest,omitempty"`
}

// EvidenceCheck is one recorded check result bound to the candidate.
type EvidenceCheck struct {
	ID              string   `json:"id"`
	CriterionID     string   `json:"criterion_id"`
	StepID          string   `json:"step_id,omitempty"`
	Attempt         int      `json:"attempt"`
	Category        string   `json:"category,omitempty"`
	Required        bool     `json:"required"`
	CheckType       string   `json:"check_type"`
	Runner          string   `json:"runner,omitempty"`
	Target          string   `json:"target,omitempty"`
	Command         []string `json:"command,omitempty"`
	Status          string   `json:"status"`
	ExitCode        *int     `json:"exit_code,omitempty"`
	DurationMS      int64    `json:"duration_ms"`
	Output          string   `json:"output,omitempty"`
	Truncated       bool     `json:"truncated,omitempty"`
	SandboxLayer    string   `json:"sandbox_layer,omitempty"`
	EvidenceRef     string   `json:"evidence_ref"`
	Reason          string   `json:"reason,omitempty"`
	CandidateDigest string   `json:"candidate_digest"`
}

// VerificationReport is the bounded evidence report for one verification run.
type VerificationReport struct {
	ID           string            `json:"id"`
	RunID        string            `json:"run_id,omitempty"`
	Attempt      int               `json:"attempt"`
	BriefVersion int               `json:"brief_version,omitempty"`
	Candidate    CandidateIdentity `json:"candidate"`
	Status       string            `json:"status"`
	Checks       []EvidenceCheck   `json:"checks"`
	StartedAt    string            `json:"started_at"`
	FinishedAt   string            `json:"finished_at"`
	DurationMS   int64             `json:"duration_ms"`
	Reason       string            `json:"reason,omitempty"`
}

// PreparedCandidate is a disposable copy of the exact candidate.
type PreparedCandidate struct {
	Root     string
	Identity CandidateIdentity
	cleanup  func() error
}

// NewPreparedCandidate builds a prepared candidate for callers (Force) that
// implement their own disposable candidate directory and cleanup.
func NewPreparedCandidate(root string, identity CandidateIdentity, cleanup func() error) *PreparedCandidate {
	return &PreparedCandidate{Root: root, Identity: identity, cleanup: cleanup}
}

// Close removes the disposable candidate directory (idempotent).
func (p *PreparedCandidate) Close() error {
	if p == nil || p.cleanup == nil {
		return nil
	}
	return p.cleanup()
}

// VerificationRequest configures one independent verification run.
type VerificationRequest struct {
	RunID         string
	SessionID     string
	Attempt       int
	Brief         *Brief
	Prepared      *PreparedCandidate
	CandidateRoot string
	Candidate     CandidateIdentity
	// Checks defaults to agent.MapBriefChecks(req.Brief, candidate root).
	Checks []MappedCheck
	// RequestedTypes optionally requires coverage of specific check types;
	// missing types are recorded unavailable instead of silently omitted.
	RequestedTypes []string
	// Policy, Mode, Rules and Grants flow through policy.Evaluate exactly as
	// run_command tool calls do.
	Policy policy.Config
	Mode   policy.PermissionMode
	Rules  policy.RuleSet
	Grants []policy.Grant
	// SandboxMode/SandboxCaps configure the existing run_command sandbox when
	// no Registry is supplied. Empty SandboxMode keeps the safe auto default.
	SandboxMode string
	SandboxCaps *tools.SandboxCapabilities
	// Registry optionally supplies the existing locked tool registry.
	Registry *tools.Registry
	// Timeout bounds one check (default 60s, max 600s).
	Timeout time.Duration
	// OutputLimit bounds recorded output bytes (default 8 KiB).
	OutputLimit int
	// Approvals + OnApproval are the existing approval paths for policy asks.
	// OnApproval wins when both are set; it receives the orchestrator-shaped
	// ApprovalRequest with the stable check id as ToolCallID.
	Approvals  *policy.ApprovalManager
	OnApproval func(ctx context.Context, req ApprovalRequest) ApprovalResult
	OnCheck    func(EvidenceCheck)
}

// VerificationOption is accepted by Force helpers in a later slice.
type VerificationOption func(*VerificationRequest)

// NewVerificationID returns a unique evidence/report id.
func NewVerificationID(prefix string) string {
	if prefix == "" {
		prefix = "vr"
	}
	var b [12]byte
	if _, err := rand.Read(b[:]); err == nil {
		return prefix + "_" + hex.EncodeToString(b[:])
	}
	return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
}

// DigestCandidateDir hashes the candidate's sorted regular files (path, mode,
// content). Symlinks and special files are ignored; protected paths are never
// expected in a prepared candidate.
func DigestCandidateDir(root string) (string, error) {
	canon, err := tools.CanonicalRoot(root)
	if err != nil {
		return "", err
	}
	type entry struct {
		rel  string
		mode os.FileMode
		path string
	}
	entries := make([]entry, 0)
	err = filepath.WalkDir(canon, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == canon {
			return nil
		}
		rel, rerr := filepath.Rel(canon, path)
		if rerr != nil {
			return rerr
		}
		rel = filepath.ToSlash(rel)
		if tools.ContainsProtectedSegment(rel) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if isHeavyCandidateDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 || !d.Type().IsRegular() {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		entries = append(entries, entry{rel: rel, mode: info.Mode().Perm(), path: path})
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].rel < entries[j].rel })
	h := sha256.New()
	for _, e := range entries {
		fmt.Fprintf(h, "file\x00%s\x00%o\x00", e.rel, e.mode)
		f, oerr := os.Open(e.path)
		if oerr != nil {
			return "", oerr
		}
		if _, cerr := io.Copy(h, f); cerr != nil {
			_ = f.Close()
			return "", cerr
		}
		_ = f.Close()
		h.Write([]byte{0})
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

func verificationGitEnv() []string {
	blocked := map[string]bool{
		"GIT_DIR": true, "GIT_WORK_TREE": true, "GIT_INDEX_FILE": true,
		"GIT_OBJECT_DIRECTORY": true, "GIT_ALTERNATE_OBJECT_DIRECTORIES": true,
		"GIT_COMMON_DIR": true, "GIT_EXTERNAL_DIFF": true, "GIT_DIFF_OPTS": true,
		"GIT_PAGER": true, "GIT_TERMINAL_PROMPT": true, "GIT_OPTIONAL_LOCKS": true,
	}
	out := make([]string, 0, len(os.Environ())+4)
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if blocked[key] {
			continue
		}
		out = append(out, entry)
	}
	return append(out, "GIT_TERMINAL_PROMPT=0", "GIT_PAGER=cat", "GIT_EXTERNAL_DIFF=", "GIT_OPTIONAL_LOCKS=0")
}

func verificationGitOutput(ctx context.Context, dir string, timeout time.Duration, args ...string) ([]byte, error) {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	gitArgs := append([]string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null"}, args...)
	cmd := exec.CommandContext(runCtx, "git", gitArgs...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = verificationGitEnv()
	var out, stderr strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if runCtx.Err() != nil {
			return nil, runCtx.Err()
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, errors.New(msg)
	}
	return []byte(out.String()), nil
}

func isHeavyCandidateDir(name string) bool {
	switch name {
	case ".git", "node_modules", ".venv", "target", "dist", ".next":
		return true
	default:
		return false
	}
}

func copyCandidateTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == src {
			return nil
		}
		rel, rerr := filepath.Rel(src, path)
		if rerr != nil {
			return rerr
		}
		relSlash := filepath.ToSlash(rel)
		if tools.ContainsProtectedSegment(relSlash) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if isHeavyCandidateDir(d.Name()) {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		if d.Type()&os.ModeSymlink != 0 || !d.Type().IsRegular() {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		target := filepath.Join(dst, rel)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		in, oerr := os.Open(path)
		if oerr != nil {
			return oerr
		}
		mode := info.Mode().Perm()
		if mode == 0 {
			mode = 0o644
		}
		out, cerr := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if cerr != nil {
			_ = in.Close()
			return cerr
		}
		_, copyErr := io.Copy(out, in)
		_ = in.Close()
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	})
}

// PrepareWorkspaceCandidate copies a workspace's working tree (including
// eligible local changes, excluding protected paths/heavy caches/.git) into a
// disposable directory. The original workspace is never modified.
func PrepareWorkspaceCandidate(ctx context.Context, workspaceID, workspaceRoot string) (*PreparedCandidate, error) {
	canon, err := tools.CanonicalRoot(workspaceRoot)
	if err != nil {
		return nil, err
	}
	base := ""
	if out, gerr := verificationGitOutput(ctx, canon, 15*time.Second, "rev-parse", "--verify", "--quiet", "HEAD"); gerr == nil {
		base = strings.TrimSpace(string(out))
	}
	dir, err := os.MkdirTemp("", "vibe-verify-*")
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	if err := copyCandidateTree(canon, dir); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	digest, err := DigestCandidateDir(dir)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	closed := false
	return &PreparedCandidate{
		Root: dir,
		Identity: CandidateIdentity{
			Kind: "workspace", WorkspaceID: strings.TrimSpace(workspaceID), BaseCommit: base,
			CandidateDigest: digest, WorkingDiffDigest: digest,
		},
		cleanup: func() error {
			if closed {
				return nil
			}
			closed = true
			return os.RemoveAll(dir)
		},
	}, nil
}

// ExtractArchive is a bounded, path-safe tar extractor used by candidate
// preparation (git archive output). It rejects absolute paths, traversal and
// special files and skips protected paths.
func ExtractArchive(r io.Reader, root string) error {
	canonRoot, err := tools.CanonicalRoot(root)
	if err != nil {
		return err
	}
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.ToSlash(strings.TrimSpace(hdr.Name))
		name = strings.TrimPrefix(name, "./")
		if name == "" || name == "." {
			continue
		}
		if strings.HasPrefix(name, "/") || strings.Contains(name, "..") || strings.ContainsRune(name, 0) {
			return fmt.Errorf("unsafe archive path %q", hdr.Name)
		}
		if tools.ContainsProtectedSegment(name) {
			continue
		}
		target := filepath.Join(canonRoot, filepath.FromSlash(name))
		if target != canonRoot && !strings.HasPrefix(target, canonRoot+string(filepath.Separator)) {
			return fmt.Errorf("archive path escapes candidate: %q", name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if hdr.Size > 64<<20 {
				return fmt.Errorf("archive member %q exceeds the 64 MiB candidate file limit", name)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(hdr.Mode).Perm()
			if mode == 0 {
				mode = 0o644
			}
			f, oerr := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if oerr != nil {
				return oerr
			}
			if _, cerr := io.Copy(f, tr); cerr != nil {
				_ = f.Close()
				return cerr
			}
			if cerr := f.Close(); cerr != nil {
				return cerr
			}
		case tar.TypeSymlink, tar.TypeLink:
			// Never materialize links from a repository archive in the
			// disposable candidate; verification must not follow them out.
			continue
		default:
			continue
		}
	}
}

func shellJoin(args []string) string {
	quoted := make([]string, 0, len(args))
	for _, arg := range args {
		quoted = append(quoted, "'"+strings.ReplaceAll(arg, "'", "'\\''")+"'")
	}
	return strings.Join(quoted, " ")
}

var (
	evidenceSecretPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)(authorization\s*:\s*bearer\s+)\S+`),
		regexp.MustCompile(`\b(?:sk|pk)-[A-Za-z0-9_-]{8,}\b`),
		regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{8,}\b`),
		regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{8,}\b`),
		regexp.MustCompile(`\bAKIA[0-9A-Z]{12,}\b`),
		regexp.MustCompile(`(?i)\b(password|passwd|secret|token|api[_-]?key)\s*[=:]\s*\S+`),
	}
)

func redactEvidenceOutput(output string, limit int) (string, bool) {
	if limit <= 0 {
		limit = DefaultEvidenceOutputBytes
	}
	redacted := output
	for i, pattern := range evidenceSecretPatterns {
		if i == 0 {
			redacted = pattern.ReplaceAllString(redacted, "${1}[redacted]")
		} else if i == 5 {
			redacted = pattern.ReplaceAllString(redacted, "${1}=[redacted]")
		} else {
			redacted = pattern.ReplaceAllString(redacted, "[redacted]")
		}
	}
	redacted = strings.TrimRight(redacted, " \t\r\n")
	truncated := false
	if len(redacted) > limit {
		redacted = redacted[:limit]
		// Do not split a UTF-8 rune.
		for len(redacted) > 0 && redacted[len(redacted)-1]&0xc0 == 0x80 {
			redacted = redacted[:len(redacted)-1]
		}
		truncated = true
	}
	return redacted, truncated
}

func normalizedCheckType(raw string) string {
	key := strings.ToLower(strings.TrimSpace(raw))
	if key == "browser" || key == "browser_visual" || key == "visual" {
		return EvidenceCheckTypeBrowser
	}
	if value, ok := normalizeCheckType(key); ok {
		return value
	}
	return key
}

func resolveVerificationChecks(req VerificationRequest, root string) ([]MappedCheck, error) {
	var checks []MappedCheck
	if len(req.Checks) > 0 {
		checks = append(checks, req.Checks...)
	} else if req.Brief != nil {
		mapped, err := MapBriefChecks(req.Brief, root)
		if err != nil {
			return nil, err
		}
		checks = mapped
	}
	ecosystems := detectRunnerEcosystems(root)
	for i := range checks {
		check := &checks[i]
		check.CheckType = normalizedCheckType(check.CheckType)
		if check.CheckType == EvidenceCheckTypeBrowser {
			check.Available = false
			check.Runner = ""
			check.Command = nil
			check.UnavailableReason = BrowserChecksUnavailableReason
			continue
		}
		if len(check.Command) == 0 && check.CheckType != "" {
			for _, eco := range ecosystems {
				runner, argv, reason := mapCheckToRunner(eco.name, check.CheckType, check.Target)
				if runner != "" {
					check.Runner = runner
					check.Command = argv
					check.Available = true
					check.UnavailableReason = ""
					break
				}
				if check.UnavailableReason == "" {
					check.UnavailableReason = reason
				}
			}
			if len(check.Command) == 0 {
				check.Available = false
				if check.UnavailableReason == "" {
					check.UnavailableReason = fmt.Sprintf("no permitted runner for %s checks in this workspace", check.CheckType)
				}
			}
		}
	}
	for _, rawType := range req.RequestedTypes {
		requested := normalizedCheckType(rawType)
		found := false
		for i := range checks {
			if normalizedCheckType(checks[i].CheckType) == requested {
				found = true
				break
			}
		}
		if !found {
			checks = append(checks, MappedCheck{
				CriterionID: "requested:" + requested, Required: true,
				CheckType: requested, Available: false,
				UnavailableReason: fmt.Sprintf("no declared check covers requested %s check", requested),
			})
		}
	}
	return checks, nil
}

func evidenceStatusFromTool(ctx context.Context, checkCtx context.Context, res tools.ToolResult) string {
	switch {
	case ctx.Err() != nil:
		return EvidenceStatusCancelled
	case errors.Is(checkCtx.Err(), context.DeadlineExceeded) || strings.HasPrefix(strings.TrimSpace(res.Output), "Command timed out"):
		return EvidenceStatusTimedOut
	case res.Blocked != "":
		return EvidenceStatusDenied
	case res.OK && (res.ExitCode == nil || *res.ExitCode == 0):
		return EvidenceStatusPassed
	default:
		return EvidenceStatusFailed
	}
}

// VerifyCandidate executes approved declarative checks against the exact
// candidate in an isolated disposable directory (when req.Prepared is set it
// is always cleaned up). The original workspace is never changed.
func VerifyCandidate(ctx context.Context, req VerificationRequest) (*VerificationReport, error) {
	started := time.Now().UTC()
	attempt := req.Attempt
	if attempt <= 0 {
		attempt = 1
	}
	reportID := NewVerificationID("vr")
	var prepared *PreparedCandidate
	root := strings.TrimSpace(req.CandidateRoot)
	candidate := req.Candidate
	if req.Prepared != nil {
		prepared = req.Prepared
		root = req.Prepared.Root
		candidate = req.Prepared.Identity
		defer prepared.Close()
	}
	if root == "" {
		return nil, errors.New("verification candidate root is required")
	}
	canonRoot, err := tools.CanonicalRoot(root)
	if err != nil {
		return nil, fmt.Errorf("candidate root is invalid: %w", err)
	}
	// A raw candidate root is copied again so checks can never mutate the
	// caller's workspace; a PreparedCandidate is already a disposable copy.
	if prepared == nil {
		workDir, werr := os.MkdirTemp("", "vibe-verify-run-*")
		if werr != nil {
			return nil, werr
		}
		if werr := os.Chmod(workDir, 0o700); werr != nil {
			_ = os.RemoveAll(workDir)
			return nil, werr
		}
		if werr := copyCandidateTree(canonRoot, workDir); werr != nil {
			_ = os.RemoveAll(workDir)
			return nil, werr
		}
		defer os.RemoveAll(workDir)
		canonRoot = workDir
	}
	if candidate.Kind == "" {
		candidate.Kind = "workspace"
	}
	if candidate.CandidateDigest == "" {
		digest, derr := DigestCandidateDir(canonRoot)
		if derr != nil {
			return nil, derr
		}
		candidate.CandidateDigest = digest
	}
	if req.Brief != nil {
		candidate.BriefVersion = req.Brief.Version
		candidate.ObjectiveHash = ObjectiveHash(req.Brief.Goal)
		candidate.CriteriaDigest = CriteriaDigest(req.Brief.Criteria)
	}
	checks, err := resolveVerificationChecks(req, canonRoot)
	if err != nil {
		return nil, err
	}
	report := &VerificationReport{
		ID: reportID, RunID: strings.TrimSpace(req.RunID), Attempt: attempt,
		BriefVersion: candidate.BriefVersion, Candidate: candidate,
		Checks:    make([]EvidenceCheck, 0, len(checks)),
		StartedAt: started.Format("2006-01-02T15:04:05.000Z"),
	}
	limit := req.OutputLimit
	if limit <= 0 {
		limit = DefaultEvidenceOutputBytes
	}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = DefaultVerificationTimeout
	}
	if timeout > MaxVerificationTimeout {
		timeout = MaxVerificationTimeout
	}
	mode := req.Mode
	if mode == "" {
		mode = policy.ModeFolderJail
	}
	// Ensure evaluations use an existing run id for approval binding.
	approvalRunID := report.RunID
	if approvalRunID == "" {
		approvalRunID = reportID
	}

	for idx, mapped := range checks {
		check := EvidenceCheck{
			ID:          fmt.Sprintf("%s:%s:%d", mapped.CriterionID, normalizedCheckType(mapped.CheckType), idx+1),
			CriterionID: mapped.CriterionID, StepID: mapped.StepID, Attempt: attempt,
			Category: mapped.Category, Required: mapped.Required,
			CheckType: normalizedCheckType(mapped.CheckType), Runner: mapped.Runner,
			Target: mapped.Target, Command: append([]string(nil), mapped.Command...),
			EvidenceRef:     reportID + "#" + fmt.Sprintf("%s:%s:%d", mapped.CriterionID, normalizedCheckType(mapped.CheckType), idx+1),
			CandidateDigest: candidate.CandidateDigest,
		}
		appendAndNotify := func() {
			report.Checks = append(report.Checks, check)
			if req.OnCheck != nil {
				req.OnCheck(check)
			}
		}
		if ctx.Err() != nil {
			check.Status = EvidenceStatusCancelled
			check.Reason = "verification cancelled"
			appendAndNotify()
			continue
		}
		if check.CheckType == EvidenceCheckTypeBrowser {
			check.Status = EvidenceStatusUnavailable
			check.Reason = BrowserChecksUnavailableReason
			appendAndNotify()
			continue
		}
		if mapped.Available == false || len(check.Command) == 0 {
			check.Status = EvidenceStatusUnavailable
			check.Reason = mapped.UnavailableReason
			if check.Reason == "" {
				check.Reason = fmt.Sprintf("no permitted runner for %s checks", check.CheckType)
			}
			appendAndNotify()
			continue
		}
		command := shellJoin(check.Command)
		if reason := tools.CheckShellCommand(command); reason != "" {
			check.Status = EvidenceStatusDenied
			check.Reason = reason
			appendAndNotify()
			continue
		}
		argsJSON, _ := json.Marshal(map[string]string{"command": command})
		decision := policy.Evaluate(req.Policy, policy.Request{
			Mode: mode, Tool: "run_command", Resource: command, Path: canonRoot,
			Workspace: canonRoot, Rules: req.Rules, Grants: req.Grants,
		})
		if decision.Effect == policy.EffectDeny {
			check.Status = EvidenceStatusDenied
			check.Reason = decision.Reason
			appendAndNotify()
			continue
		}
		if decision.Effect == policy.EffectAsk {
			checkStart := time.Now()
			approved := false
			if req.OnApproval != nil {
				res := req.OnApproval(ctx, ApprovalRequest{
					ToolCallID: check.ID, ToolName: "run_command", Arguments: string(argsJSON),
				})
				approved = res.Approved
				if !approved {
					check.Status = EvidenceStatusDenied
					check.Reason = res.Reason
					if check.Reason == "" {
						check.Reason = "approval denied"
					}
					if res.Blocked != "" && check.Reason == "" {
						check.Reason = res.Blocked
					}
				}
			} else if req.Approvals != nil {
				_, decisionCh := req.Approvals.RequestForCall(
					approvalRunID, req.SessionID, check.ID, "run_command", mode, command, decision.Reason,
				)
				select {
				case d, ok := <-decisionCh:
					if ok && d == policy.DecisionApprove {
						approved = true
					} else {
						check.Status = EvidenceStatusDenied
						check.Reason = "Approval denied by the user"
					}
				case <-ctx.Done():
					req.Approvals.DiscardRun(approvalRunID)
					check.Status = EvidenceStatusCancelled
					check.Reason = "verification cancelled while waiting for approval"
				}
			} else {
				check.Status = EvidenceStatusDenied
				check.Reason = "Approval required but no approval handler is configured"
			}
			if !approved {
				check.DurationMS = time.Since(checkStart).Milliseconds()
				if check.Status == "" {
					check.Status = EvidenceStatusDenied
				}
				appendAndNotify()
				continue
			}
		}

		registry := req.Registry
		if registry == nil {
			registry = tools.NewRegistryWithOptions(tools.Options{
				ShellEnabled: true, ShellTimeout: timeout,
				SandboxMode: req.SandboxMode, SandboxCaps: req.SandboxCaps,
			})
		}
		checkCtx, cancel := context.WithTimeout(ctx, timeout)
		start := time.Now()
		result := registry.Execute(checkCtx, "run_command", canonRoot, argsJSON)
		elapsed := time.Since(start).Milliseconds()
		status := evidenceStatusFromTool(ctx, checkCtx, result)
		deadlineHit := errors.Is(checkCtx.Err(), context.DeadlineExceeded)
		cancel()
		output, outTruncated := redactEvidenceOutput(result.Output, limit)
		check.Status = status
		check.ExitCode = result.ExitCode
		check.DurationMS = elapsed
		check.Output = output
		check.Truncated = result.Truncated || outTruncated
		check.SandboxLayer = result.SandboxLayer
		if status == EvidenceStatusTimedOut {
			check.Reason = fmt.Sprintf("check timed out after %s", timeout)
			if deadlineHit && !strings.HasPrefix(strings.TrimSpace(result.Output), "Command timed out") && strings.TrimSpace(result.Output) == "" {
				check.Output = fmt.Sprintf("Check timed out after %s", timeout)
			}
		} else if status == EvidenceStatusCancelled {
			check.Reason = "verification cancelled"
		} else if status == EvidenceStatusDenied {
			check.Reason = result.Output
		}
		appendAndNotify()
	}

	finished := time.Now().UTC()
	report.FinishedAt = finished.Format("2006-01-02T15:04:05.000Z")
	report.DurationMS = finished.Sub(started).Milliseconds()
	status, reason := deriveVerificationStatus(ctx, report.Checks)
	report.Status = status
	report.Reason = reason
	return report, nil
}

func deriveVerificationStatus(ctx context.Context, checks []EvidenceCheck) (string, string) {
	if ctx.Err() != nil {
		return VerificationStatusCancelled, "verification cancelled"
	}
	if len(checks) == 0 {
		return VerificationStatusIncomplete, "no verification checks were declared"
	}
	hasFailed, hasTimedOut, hasDenied, hasUnavailable, hasError, hasCancelled := false, false, false, false, false, false
	for _, check := range checks {
		switch check.Status {
		case EvidenceStatusFailed:
			hasFailed = true
		case EvidenceStatusTimedOut:
			hasTimedOut = true
		case EvidenceStatusDenied:
			hasDenied = true
		case EvidenceStatusUnavailable:
			hasUnavailable = true
		case EvidenceStatusError:
			hasError = true
		case EvidenceStatusCancelled:
			hasCancelled = true
		}
	}
	switch {
	case hasCancelled:
		return VerificationStatusCancelled, "verification cancelled"
	case hasFailed:
		return VerificationStatusFailed, "one or more checks failed"
	case hasTimedOut:
		return VerificationStatusFailed, "one or more checks timed out"
	case hasError:
		return VerificationStatusFailed, "one or more checks errored"
	case hasDenied:
		return VerificationStatusBlocked, "one or more checks were denied by policy or approval"
	case hasUnavailable:
		return VerificationStatusIncomplete, "one or more requested checks are unavailable"
	default:
		return VerificationStatusPassed, ""
	}
}

// RunVerification is an alias for VerifyCandidate.
func RunVerification(ctx context.Context, req VerificationRequest) (*VerificationReport, error) {
	return VerifyCandidate(ctx, req)
}

// VerifyWorkspaceCandidate prepares a disposable workspace copy, runs the
// verification and always cleans the copy up.
func VerifyWorkspaceCandidate(ctx context.Context, workspaceID, workspaceRoot string, req VerificationRequest) (*VerificationReport, error) {
	prepared, err := PrepareWorkspaceCandidate(ctx, workspaceID, workspaceRoot)
	if err != nil {
		return nil, err
	}
	req.Prepared = prepared
	return VerifyCandidate(ctx, req)
}
