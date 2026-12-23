package services

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

// VB-5 ship-review contract (vibe.md VB-5, docs/API.md §5.15–5.16).
const (
	// SafetyOverridePhrase is the typed confirmation Go requires to ship
	// despite a high-severity secret finding. Matching is case-insensitive
	// after trimming whitespace.
	SafetyOverridePhrase = "ship anyway"

	SafetySeverityHigh   = "high"
	SafetySeverityMedium = "medium"
	SafetySeverityLow    = "low"

	SafetyKindSecret     = "secret"
	SafetyKindDependency = "dependency"
	SafetyKindAudit      = "audit"

	maxDependencyChanges = 100
	maxAuditFindings     = 50
	maxAuditDiffBytes    = 80 * 1024
)

// SafetyFinding is one plain-language ship-review finding. Secret findings
// carry file/line/type only — the matched value is never stored here.
type SafetyFinding struct {
	Severity         string `json:"severity"` // high | medium | low
	File             string `json:"file"`
	Line             int    `json:"line"`
	Title            string `json:"title"`
	PlainExplanation string `json:"plain_explanation"`
	SuggestedFix     string `json:"suggested_fix"`
	Kind             string `json:"kind"` // secret | dependency | audit
}

// DependencyChange is one added/removed/updated dependency detected in a
// manifest or lockfile.
type DependencyChange struct {
	Name   string `json:"name"`
	Change string `json:"change"` // added | removed | updated
}

// ShipReview is the 200 body of GET /workspaces/{id}/ship-review.
type ShipReview struct {
	WorkspaceID           string             `json:"workspace_id,omitempty"`
	SnapshotID            string             `json:"snapshot_id,omitempty"`
	Blocked               bool               `json:"blocked"`
	BlockedReason         string             `json:"blocked_reason,omitempty"`
	Findings              []SafetyFinding    `json:"findings"`
	Dependencies          []DependencyChange `json:"dependencies"`
	DependenciesTruncated bool               `json:"dependencies_truncated,omitempty"`
}

// SafetyService scans a workspace diff for secrets and dependency changes,
// and wraps the read-only security-audit review turn (VB-5). Go decides
// whether shipping is blocked; the UI only renders the result.
type SafetyService struct {
	q         *db.Queries
	snapshots *SnapshotService
}

// NewSafetyService wires the ship-review service.
func NewSafetyService(q *db.Queries, snapshots *SnapshotService) *SafetyService {
	return &SafetyService{q: q, snapshots: snapshots}
}

// Review scans the current working-tree diff (against HEAD) for secrets and
// dependency changes and returns the deterministic ship review.
func (s *SafetyService) Review(ctx context.Context, workspaceID string) (*ShipReview, error) {
	review, baseTree, targetTree, err := s.snapshots.reviewWithTrees(ctx, workspaceID, DiffOptions{})
	if err != nil {
		return nil, err
	}
	ws, err := s.q.GetWorkspace(ctx, workspaceID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Workspace not found")
		}
		return nil, err
	}
	repoRoot, err := s.snapshots.repoRoot(ctx, ws.LocalPath)
	if err != nil {
		return nil, err
	}
	ship, _, _, err := s.reviewDiff(ctx, repoRoot, review, baseTree, targetTree)
	return ship, err
}

// checkForShip is the PR/commit gate: a high-severity secret blocks shipping
// unless the caller supplied the exact typed confirmation phrase.
func (s *SafetyService) checkForShip(ctx context.Context, workspaceID, repoRoot string, review *DiffResult, baseTree, targetTree, override string) error {
	ship, _, _, err := s.reviewDiff(ctx, repoRoot, review, baseTree, targetTree)
	if err != nil {
		return err
	}
	if !ship.Blocked {
		return nil
	}
	if strings.EqualFold(strings.TrimSpace(override), SafetyOverridePhrase) {
		return nil
	}
	return serviceErrDetails(ErrPolicyBlocked, map[string]any{
		"stage":           "safety_review",
		"blocked":         true,
		"retryable":       false,
		"reason":          ship.BlockedReason,
		"findings":        ship.Findings,
		"dependencies":    ship.Dependencies,
		"override_phrase": SafetyOverridePhrase,
	}, "High-severity secrets were found in the changes. Fix them, or confirm shipping by typing %q.", SafetyOverridePhrase)
}

// AuditRunner executes the read-only security-audit review turn for a prompt
// and returns the model's raw response text.
type AuditRunner func(ctx context.Context, prompt string) (string, error)

// RunAudit builds the security-audit prompt from the current diff, invokes
// run (the read-only model turn), parses the fixed-shape findings, redacts any
// secret value, and returns the sanitized list.
func (s *SafetyService) RunAudit(ctx context.Context, workspaceID string, run AuditRunner) ([]SafetyFinding, error) {
	review, baseTree, targetTree, err := s.snapshots.reviewWithTrees(ctx, workspaceID, DiffOptions{})
	if err != nil {
		return nil, err
	}
	ws, err := s.q.GetWorkspace(ctx, workspaceID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Workspace not found")
		}
		return nil, err
	}
	repoRoot, err := s.snapshots.repoRoot(ctx, ws.LocalPath)
	if err != nil {
		return nil, err
	}
	ship, diff, rawSecrets, err := s.reviewDiff(ctx, repoRoot, review, baseTree, targetTree)
	if err != nil {
		return nil, err
	}
	content, err := run(ctx, buildAuditPrompt(ship, diff, rawSecrets))
	if err != nil {
		return nil, err
	}
	findings := ParseAuditFindings(content)
	if len(findings) > maxAuditFindings {
		findings = findings[:maxAuditFindings]
	}
	for i := range findings {
		findings[i].Title = RedactSensitiveText(findings[i].Title, rawSecrets)
		findings[i].PlainExplanation = RedactSensitiveText(findings[i].PlainExplanation, rawSecrets)
		findings[i].SuggestedFix = RedactSensitiveText(findings[i].SuggestedFix, rawSecrets)
		findings[i].File = RedactSensitiveText(findings[i].File, rawSecrets)
	}
	sortFindings(findings)
	return findings, nil
}

// reviewDiff is the shared deterministic scan. rawSecrets is only for
// redacting audit output in memory; it is never returned over the API.
func (s *SafetyService) reviewDiff(ctx context.Context, repoRoot string, review *DiffResult, baseTree, targetTree string) (*ShipReview, *DiffResult, []string, error) {
	findings, rawSecrets := scanDiffForSecrets(review)
	// Lockfiles are collapsed in the diff payload (hunks omitted), but a
	// secret added to one must still block shipping. Scan their added lines
	// from git directly, bounded by the same preview cap.
	collapsedFindings, collapsedSecrets, cerr := s.scanCollapsedSecrets(ctx, repoRoot, review.CollapsedFiles, baseTree, targetTree)
	if cerr != nil {
		return nil, nil, nil, cerr
	}
	findings = append(findings, collapsedFindings...)
	rawSecrets = append(rawSecrets, collapsedSecrets...)
	rawSecrets = dedupeStrings(rawSecrets)
	// Protected paths (.env*, .git, hooks.json, …) are filtered out of the
	// review diff payload and therefore never scanned as text. Surface any
	// that would be committed so the checklist cannot say "No problems found."
	if protectedPaths, perr := changedProtectedTreePaths(ctx, s.snapshots, repoRoot, baseTree, targetTree); perr != nil {
		return nil, nil, nil, perr
	} else {
		if len(protectedPaths) > 20 {
			protectedPaths = protectedPaths[:20]
		}
		for _, protectedPath := range protectedPaths {
			findings = append(findings, SafetyFinding{
				Severity:         SafetySeverityHigh,
				File:             protectedPath,
				Line:             0,
				Title:            "Protected file in changes",
				PlainExplanation: "This change adds or edits " + protectedPath + ", a protected file that can hold keys or run commands. It cannot be shipped.",
				SuggestedFix:     "Remove " + protectedPath + " from the changes and add it to .gitignore before shipping.",
				Kind:             SafetyKindAudit,
			})
		}
	}
	if review.Truncated {
		findings = append(findings, SafetyFinding{
			Severity:         SafetySeverityLow,
			File:             "",
			Line:             0,
			Title:            "Changes too large to fully scan",
			PlainExplanation: "The diff is larger than the 250 KB review limit, so some added lines were not scanned for secrets.",
			SuggestedFix:     "Split the change into smaller pieces or review the remaining files manually before shipping.",
			Kind:             SafetyKindAudit,
		})
	}

	deps, depFindings, depsTruncated := s.scanDependencies(ctx, repoRoot, review, baseTree, targetTree)
	findings = append(findings, depFindings...)
	sortFindings(findings)
	sortDependencies(deps)

	blocked := false
	for _, f := range findings {
		if f.Kind == SafetyKindSecret && f.Severity == SafetySeverityHigh {
			blocked = true
			break
		}
	}
	ship := &ShipReview{
		WorkspaceID:           review.WorkspaceID,
		SnapshotID:            review.SnapshotID,
		Blocked:               blocked,
		Findings:              findings,
		Dependencies:          deps,
		DependenciesTruncated: depsTruncated,
	}
	if blocked {
		ship.BlockedReason = "High-severity secret detected in the changes."
	}
	if ship.Findings == nil {
		ship.Findings = []SafetyFinding{}
	}
	if ship.Dependencies == nil {
		ship.Dependencies = []DependencyChange{}
	}
	return ship, review, rawSecrets, nil
}

// ---------------------------------------------------------------------------
// Secret scan (patterns + entropy)
// ---------------------------------------------------------------------------

type secretRule struct {
	title    string
	severity string
	re       *regexp.Regexp
}

// Provider-prefix rules are checked before the generic entropy check. Order
// matters when a line contains more than one suspicious token.
var secretRules = []secretRule{
	{"Private key", SafetySeverityHigh, regexp.MustCompile(`(?i)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)},
	{"Anthropic API key", SafetySeverityHigh, regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_-]{20,}\b`)},
	{"OpenAI-style API key", SafetySeverityHigh, regexp.MustCompile(`\bsk-(?:proj-|svcacct-|test-|live-)?[A-Za-z0-9_-]{12,}\b`)},
	{"Stripe API key", SafetySeverityHigh, regexp.MustCompile(`\b(?:sk|rk)_(?:live|test)_[A-Za-z0-9]{12,}\b`)},
	{"GitHub token", SafetySeverityHigh, regexp.MustCompile(`\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}\b`)},
	{"GitHub fine-grained token", SafetySeverityHigh, regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}\b`)},
	{"AWS access key", SafetySeverityHigh, regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`)},
	{"Google API key", SafetySeverityHigh, regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{30,}\b`)},
	{"Slack token", SafetySeverityHigh, regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b`)},
	{"JSON Web Token", SafetySeverityHigh, regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`)},
}

var credentialAssignmentRe = regexp.MustCompile(`(?i)(?:api[_-]?key|apikey|secret(?:[_-]?key)?|client[_-]?secret|auth[_-]?token|access[_-]?key|private[_-]?key|token|password|passwd|pwd)\s*[:=]\s*["']?([A-Za-z0-9_./+=!@#$%^&*-]{8,})`)

var hunkNewStartRe = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,\d+)? @@`)

func scanDiffForSecrets(review *DiffResult) ([]SafetyFinding, []string) {
	if review == nil {
		return nil, nil
	}
	var findings []SafetyFinding
	var rawSecrets []string
	seen := map[string]bool{}
	for _, file := range review.Files {
		if file.Status == "deleted" {
			continue
		}
		for _, hunk := range file.Hunks {
			newLine := 0
			if m := hunkNewStartRe.FindStringSubmatch(hunk.Header); len(m) == 2 {
				newLine, _ = strconv.Atoi(m[1])
			}
			for _, line := range hunk.Lines {
				switch line.Kind {
				case "add":
					finding, raws := scanSecretLine(file.Path, newLine, line.Text)
					rawSecrets = append(rawSecrets, raws...)
					if finding != nil {
						key := file.Path + ":" + strconv.Itoa(newLine) + ":" + finding.Kind
						if !seen[key] {
							seen[key] = true
							findings = append(findings, *finding)
						}
					}
					newLine++
				case "context":
					newLine++
				}
			}
		}
	}
	return findings, dedupeStrings(rawSecrets)
}

// scanCollapsedSecrets reads the added lines of collapsed lockfiles (whose
// hunks are omitted from the review payload) directly from git, so a secret
// in a lockfile still blocks shipping. The per-file diff is bounded by the
// review preview cap; a larger diff is marked truncated by the caller and
// cannot be shipped.
func (s *SafetyService) scanCollapsedSecrets(ctx context.Context, repoRoot string, collapsed []DiffFile, baseTree, targetTree string) ([]SafetyFinding, []string, error) {
	if len(collapsed) == 0 || baseTree == "" || targetTree == "" {
		return nil, nil, nil
	}
	var findings []SafetyFinding
	var raws []string
	seen := map[string]bool{}
	for _, file := range collapsed {
		if file.Status == "deleted" {
			continue
		}
		out, _, _, err := s.snapshots.gitCapped(ctx, repoRoot, DiffPreviewCapBytes, "diff",
			"--no-color", "--no-ext-diff", "--no-textconv", "--no-renames", "--unified=0",
			baseTree, targetTree, "--", file.Path)
		if err != nil {
			return nil, nil, err
		}
		fileFindings, fileRaws := scanUnifiedDiffAddedLines(file.Path, string(out))
		for _, finding := range fileFindings {
			key := finding.File + ":" + strconv.Itoa(finding.Line) + ":" + finding.Kind
			if seen[key] {
				continue
			}
			seen[key] = true
			findings = append(findings, finding)
		}
		raws = append(raws, fileRaws...)
	}
	return findings, raws, nil
}

// scanUnifiedDiffAddedLines scans only '+' lines of a unified diff (for
// example one collapsed lockfile) and reports findings with new-file line
// numbers. Header lines are skipped and the next `diff --git` ends a hunk.
func scanUnifiedDiffAddedLines(filePath, diff string) ([]SafetyFinding, []string) {
	var findings []SafetyFinding
	var raws []string
	seen := map[string]bool{}
	inHunk := false
	newLine := 0
	for _, raw := range strings.Split(diff, "\n") {
		line := strings.TrimRight(raw, "\r")
		if strings.HasPrefix(line, "diff --git ") {
			inHunk = false
			continue
		}
		if !inHunk {
			if strings.HasPrefix(line, "@@ ") {
				inHunk = true
				if m := hunkNewStartRe.FindStringSubmatch(line); len(m) == 2 {
					newLine, _ = strconv.Atoi(m[1])
				} else {
					newLine = 0
				}
			}
			continue
		}
		if line == "" {
			continue
		}
		switch line[0] {
		case '+':
			finding, findingRaws := scanSecretLine(filePath, newLine, line[1:])
			raws = append(raws, findingRaws...)
			if finding != nil {
				key := finding.File + ":" + strconv.Itoa(finding.Line) + ":" + finding.Kind
				if !seen[key] {
					seen[key] = true
					findings = append(findings, *finding)
				}
			}
			newLine++
		case '-':
			// Deleted lines do not advance the new-file line counter.
		case ' ':
			newLine++
		case '\\':
			// "\ No newline at end of file" — metadata.
		}
	}
	return findings, raws
}

// changedProtectedTreePaths lists protected paths that differ between the two
// reviewed trees and would still exist in the target tree (additions and
// modifications, not deletions). Paths only — never file contents.
func changedProtectedTreePaths(ctx context.Context, snapshots *SnapshotService, repoRoot, baseTree, targetTree string) ([]string, error) {
	if snapshots == nil || baseTree == "" || targetTree == "" {
		return nil, nil
	}
	out, _, err := snapshots.git(ctx, repoRoot, nil, "diff-tree", "-r", "--no-renames", "--name-status", "-z", baseTree, targetTree)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, entry := range parseNameStatusZ(out) {
		if entry.status == "D" {
			continue
		}
		if tools.ContainsProtectedSegment(entry.path) {
			paths = append(paths, entry.path)
		}
	}
	return paths, nil
}

func scanSecretLine(file string, line int, text string) (*SafetyFinding, []string) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil, nil
	}
	var raws []string
	for _, rule := range secretRules {
		matches := rule.re.FindAllString(text, -1)
		if len(matches) == 0 {
			continue
		}
		raws = append(raws, matches...)
		return &SafetyFinding{
			Severity:         rule.severity,
			File:             file,
			Line:             line,
			Title:            rule.title,
			PlainExplanation: secretExplanation(rule.title),
			SuggestedFix:     "Remove the real value from the code, load it from Settings or an environment variable, and rotate the key.",
			Kind:             SafetyKindSecret,
		}, raws
	}

	if m := credentialAssignmentRe.FindStringSubmatch(text); len(m) == 2 {
		value := strings.Trim(m[1], `"'`+"`")
		if value == "" || isPlaceholderSecret(value) {
			return nil, nil
		}
		entropy := shannonEntropy(value)
		severity := ""
		switch {
		case len(value) >= 12 && (entropy >= 3.0 || len(value) >= 24):
			severity = SafetySeverityHigh
		case len(value) >= 8 && entropy >= 2.2:
			severity = SafetySeverityMedium
		}
		if severity == "" {
			return nil, nil
		}
		title := "Possible hard-coded secret"
		return &SafetyFinding{
			Severity:         severity,
			File:             file,
			Line:             line,
			Title:            title,
			PlainExplanation: "A hard-coded password, token or key was added in this change. Anyone with the file can read it.",
			SuggestedFix:     "Replace the value with an environment variable or a setting, and rotate the credential if it was real.",
			Kind:             SafetyKindSecret,
		}, []string{value}
	}
	return nil, nil
}

func secretExplanation(title string) string {
	lower := strings.ToLower(title)
	switch {
	case strings.Contains(lower, "private key"):
		return "A private key was added in this change. Anyone with the file can impersonate or decrypt with it."
	case strings.Contains(lower, "token") || strings.Contains(lower, "key") || strings.Contains(lower, "secret"):
		return "A value that looks like this " + title + " was added in this change. Anyone with the file can use it."
	default:
		return "A value that looks like a secret was added in this change."
	}
}

func isPlaceholderSecret(value string) bool {
	lower := strings.ToLower(value)
	for _, marker := range []string{
		"your_", "your-", "example", "placeholder", "changeme", "change_me", "replace_me",
		"replace-me", "dummy", "xxxx", "***", "redacted", "not_real", "notreal", "sample",
		"process.env", "os.environ", "import.meta", "getenv", "${", "{{", "<", ">", "todo",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	// Pure repetitions like "aaaaaaaa" or "00000000" are not real secrets.
	if len(dedupeStringRunes(lower)) <= 2 {
		return true
	}
	return false
}

func dedupeStringRunes(s string) string {
	seen := map[rune]bool{}
	var b strings.Builder
	for _, r := range s {
		if !seen[r] {
			seen[r] = true
			b.WriteRune(r)
		}
	}
	return b.String()
}

func shannonEntropy(s string) float64 {
	if s == "" {
		return 0
	}
	counts := map[rune]int{}
	runes := []rune(s)
	for _, r := range runes {
		counts[r]++
	}
	var entropy float64
	for _, count := range counts {
		p := float64(count) / float64(len(runes))
		entropy -= p * math.Log2(p)
	}
	return entropy
}

// RedactSensitiveText removes known secret values and anything matching a
// secret pattern from model-produced text before it reaches the API.
func RedactSensitiveText(text string, secrets []string) string {
	if text == "" {
		return text
	}
	ordered := append([]string(nil), secrets...)
	sort.Slice(ordered, func(i, j int) bool { return len(ordered[i]) > len(ordered[j]) })
	for _, secret := range ordered {
		if len(secret) < 6 {
			continue
		}
		text = strings.ReplaceAll(text, secret, "[redacted]")
	}
	for _, rule := range secretRules {
		text = rule.re.ReplaceAllString(text, "[redacted]")
	}
	return text
}

// ---------------------------------------------------------------------------
// Dependency check
// ---------------------------------------------------------------------------

type depSpec struct {
	value string
	line  int
}

type manifestDeps map[string]depSpec

var knownProblemPackages = map[string]bool{
	"event-stream":   true,
	"flatmap-stream": true,
	"ua-parser-js":   true,
	"node-ipc":       true,
	"peacenotwar":    true,
	"colors":         true,
	"faker":          true,
	"eslint-scope":   true,
}

func (s *SafetyService) scanDependencies(ctx context.Context, repoRoot string, review *DiffResult, baseTree, targetTree string) ([]DependencyChange, []SafetyFinding, bool) {
	allFiles := make([]DiffFile, 0, len(review.Files)+len(review.CollapsedFiles))
	allFiles = append(allFiles, review.Files...)
	allFiles = append(allFiles, review.CollapsedFiles...)
	sort.Slice(allFiles, func(i, j int) bool { return allFiles[i].Path < allFiles[j].Path })

	var changes []DependencyChange
	var findings []SafetyFinding
	seen := map[string]bool{}
	addChange := func(name, change string) {
		name = strings.TrimSpace(name)
		if name == "" {
			return
		}
		key := name + "\x00" + change
		if seen[key] {
			return
		}
		seen[key] = true
		changes = append(changes, DependencyChange{Name: name, Change: change})
	}

	for _, file := range allFiles {
		base := filepath.Base(file.Path)
		if !isDependencyFile(base) {
			continue
		}
		oldContent := s.fileAtTree(ctx, repoRoot, baseTree, file.Path)
		newContent := s.fileAtTree(ctx, repoRoot, targetTree, file.Path)

		switch base {
		case "package.json":
			oldDeps := parsePackageJSONDeps(oldContent)
			newDeps := parsePackageJSONDeps(newContent)
			for name, spec := range newDeps {
				old, existed := oldDeps[name]
				switch {
				case !existed:
					addChange(name, "added")
					if finding, ok := dependencyFinding(file.Path, name, spec.value, findDepLine(newContent, name)); ok {
						findings = append(findings, finding)
					}
				case old.value != spec.value:
					addChange(name, "updated")
				}
			}
			for name := range oldDeps {
				if _, exists := newDeps[name]; !exists {
					addChange(name, "removed")
				}
			}
		case "requirements.txt":
			oldDeps := parseRequirementsTxt(oldContent)
			newDeps := parseRequirementsTxt(newContent)
			for name, spec := range newDeps {
				old, existed := oldDeps[name]
				switch {
				case !existed:
					addChange(name, "added")
					if finding, ok := dependencyFinding(file.Path, name, spec.value, spec.line); ok {
						findings = append(findings, finding)
					}
				case old.value != spec.value:
					addChange(name, "updated")
				}
			}
			for name := range oldDeps {
				if _, exists := newDeps[name]; !exists {
					addChange(name, "removed")
				}
			}
		default:
			oldNames := parseLockfileDeps(base, oldContent)
			newNames := parseLockfileDeps(base, newContent)
			for name := range newNames {
				if !oldNames[name] {
					addChange(name, "added")
				}
			}
			for name := range oldNames {
				if !newNames[name] {
					addChange(name, "removed")
				}
			}
		}
		if len(changes) > maxDependencyChanges*2 {
			break
		}
	}

	truncated := false
	if len(changes) > maxDependencyChanges {
		changes = changes[:maxDependencyChanges]
		truncated = true
	}
	return changes, findings, truncated
}

func (s *SafetyService) fileAtTree(ctx context.Context, repoRoot, tree, path string) string {
	if tree == "" {
		return ""
	}
	out, _, err := s.snapshots.git(ctx, repoRoot, nil, "show", tree+":"+path)
	if err != nil {
		return ""
	}
	return out
}

func isDependencyFile(base string) bool {
	switch base {
	case "package.json", "requirements.txt",
		"package-lock.json", "pnpm-lock.yaml", "yarn.lock",
		"npm-shrinkwrap.json", "Cargo.lock", "go.sum", "poetry.lock", "uv.lock", "Pipfile.lock":
		return true
	default:
		return false
	}
}

func parsePackageJSONDeps(content string) manifestDeps {
	out := manifestDeps{}
	if strings.TrimSpace(content) == "" {
		return out
	}
	var root struct {
		Dependencies         map[string]string `json:"dependencies"`
		DevDependencies      map[string]string `json:"devDependencies"`
		OptionalDependencies map[string]string `json:"optionalDependencies"`
		PeerDependencies     map[string]string `json:"peerDependencies"`
	}
	if err := json.Unmarshal([]byte(content), &root); err != nil {
		return out
	}
	collect := func(m map[string]string) {
		for name, spec := range m {
			if strings.TrimSpace(name) == "" {
				continue
			}
			if _, exists := out[name]; !exists {
				out[name] = depSpec{value: spec}
			}
		}
	}
	collect(root.Dependencies)
	collect(root.DevDependencies)
	collect(root.OptionalDependencies)
	collect(root.PeerDependencies)
	return out
}

var requirementNameRe = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9._-]*)`)

func parseRequirementsTxt(content string) manifestDeps {
	out := manifestDeps{}
	for idx, raw := range strings.Split(content, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimSpace(strings.SplitN(line, "#", 2)[0])
		if line == "" {
			continue
		}
		namePart := line
		if strings.HasPrefix(namePart, "-") {
			// Editable / URL / option lines do not carry a plain package
			// name; keep them as a synthetic requirement so the listing can
			// still flag them.
			namePart = strings.TrimSpace(strings.TrimPrefix(line, "-e"))
			if idx := strings.IndexAny(namePart, "@ \t"); idx >= 0 {
				namePart = namePart[:idx]
			}
		}
		if m := requirementNameRe.FindStringSubmatch(namePart); len(m) == 2 {
			name := strings.ToLower(m[1])
			if _, exists := out[name]; !exists {
				out[name] = depSpec{value: line, line: idx + 1}
			}
		}
	}
	return out
}

var pnpmKeyRe = regexp.MustCompile(`^\s{2}'?(@?[^@'\s:]+(?:/[^@'\s:]+)?)@[^:'\n]+'?:`)
var yarnKeyRe = regexp.MustCompile(`^"?(@?[^@\s"]+(?:/[^@\s"]+)?)@`)
var cargoNameRe = regexp.MustCompile(`^name\s*=\s*"([^"]+)"`)

func parseLockfileDeps(base, content string) map[string]bool {
	out := map[string]bool{}
	if strings.TrimSpace(content) == "" {
		return out
	}
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name != "" {
			out[name] = true
		}
	}
	switch base {
	case "package-lock.json", "npm-shrinkwrap.json":
		var lock struct {
			Packages map[string]json.RawMessage `json:"packages"`
			Deps     map[string]json.RawMessage `json:"dependencies"`
		}
		if json.Unmarshal([]byte(content), &lock) == nil {
			for key := range lock.Packages {
				if key == "" {
					continue
				}
				if idx := strings.LastIndex(key, "node_modules/"); idx >= 0 {
					add(key[idx+len("node_modules/"):])
				}
			}
			var walk func(map[string]json.RawMessage)
			walk = func(deps map[string]json.RawMessage) {
				for name, raw := range deps {
					add(name)
					var nested struct {
						Dependencies map[string]json.RawMessage `json:"dependencies"`
					}
					if json.Unmarshal(raw, &nested) == nil && len(nested.Dependencies) > 0 {
						walk(nested.Dependencies)
					}
				}
			}
			walk(lock.Deps)
		}
	case "pnpm-lock.yaml", "yarn.lock":
		for _, raw := range strings.Split(content, "\n") {
			line := strings.TrimRight(raw, "\r")
			if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
				if base == "yarn.lock" {
					// yarn entries sit at column 0; indented lines are fields.
					continue
				}
				if m := pnpmKeyRe.FindStringSubmatch(line); len(m) == 2 {
					add(m[1])
				}
				continue
			}
			if base == "yarn.lock" {
				if m := yarnKeyRe.FindStringSubmatch(line); len(m) == 2 {
					add(m[1])
				}
			}
		}
	case "Cargo.lock", "poetry.lock", "uv.lock":
		for _, raw := range strings.Split(content, "\n") {
			if m := cargoNameRe.FindStringSubmatch(strings.TrimSpace(raw)); len(m) == 2 {
				add(m[1])
			}
		}
	case "go.sum":
		for _, raw := range strings.Split(content, "\n") {
			fields := strings.Fields(raw)
			if len(fields) >= 2 {
				add(fields[0])
			}
		}
	case "Pipfile.lock":
		var lock struct {
			Default map[string]json.RawMessage `json:"default"`
			Develop map[string]json.RawMessage `json:"develop"`
		}
		if json.Unmarshal([]byte(content), &lock) == nil {
			for name := range lock.Default {
				add(name)
			}
			for name := range lock.Develop {
				add(name)
			}
		}
	}
	return out
}

func dependencyFinding(file, name, spec string, line int) (SafetyFinding, bool) {
	lowerName := strings.ToLower(name)
	lowerSpec := strings.ToLower(strings.TrimSpace(spec))
	reason := ""
	switch {
	case knownProblemPackages[lowerName]:
		reason = "is on the known-problematic package list"
	case strings.Contains(lowerSpec, "http://") || strings.Contains(lowerSpec, "https://") ||
		strings.Contains(lowerSpec, "git+") || strings.Contains(lowerSpec, "git://") ||
		strings.Contains(lowerSpec, "file:") || strings.Contains(lowerSpec, "link:") ||
		strings.Contains(lowerSpec, "workspace:") || strings.HasPrefix(lowerSpec, "./") ||
		strings.HasPrefix(lowerSpec, "../"):
		reason = "comes from a direct URL or local path instead of the package registry"
	case !validPackageName(name):
		reason = "does not look like a standard package name"
	}
	if reason != "" {
		return SafetyFinding{
			Severity:         SafetySeverityMedium,
			File:             file,
			Line:             line,
			Title:            "Review new dependency: " + name,
			PlainExplanation: "This change adds " + name + ", which " + reason + ". New packages run code on your machine.",
			SuggestedFix:     "Keep this dependency only if you trust the source; otherwise remove it from " + filepath.Base(file) + ".",
			Kind:             SafetyKindDependency,
		}, true
	}
	if filepath.Base(file) == "requirements.txt" && strings.HasPrefix(strings.TrimSpace(spec), "-e") {
		return SafetyFinding{
			Severity:         SafetySeverityMedium,
			File:             file,
			Line:             line,
			Title:            "Review new dependency: " + name,
			PlainExplanation: "This change adds " + name + " as an editable or direct requirement. New packages run code on your machine.",
			SuggestedFix:     "Keep this dependency only if you trust the source; otherwise remove it from requirements.txt.",
			Kind:             SafetyKindDependency,
		}, true
	}
	return SafetyFinding{
		Severity:         SafetySeverityLow,
		File:             file,
		Line:             line,
		Title:            "New dependency: " + name,
		PlainExplanation: "This change adds the package " + name + ". Confirm you expected to add it.",
		SuggestedFix:     "Keep it only if you trust the package; otherwise remove it from " + filepath.Base(file) + ".",
		Kind:             SafetyKindDependency,
	}, true
}

var packageNameRe = regexp.MustCompile(`^(@[a-z0-9][a-z0-9._-]*/)?[a-z0-9][a-z0-9._-]*$`)

func validPackageName(name string) bool {
	return packageNameRe.MatchString(strings.TrimSpace(name))
}

func findDepLine(content, name string) int {
	if content == "" {
		return 0
	}
	needle := `"` + name + `"`
	if idx := strings.Index(content, needle); idx >= 0 {
		return 1 + strings.Count(content[:idx], "\n")
	}
	if idx := strings.Index(content, name); idx >= 0 {
		return 1 + strings.Count(content[:idx], "\n")
	}
	return 0
}

// ---------------------------------------------------------------------------
// Security-audit review turn parsing
// ---------------------------------------------------------------------------

// ParseAuditFindings parses the model's fixed-shape JSON findings array. It
// tolerates a surrounding markdown code fence or short prose and drops
// malformed items rather than failing the review.
func ParseAuditFindings(content string) []SafetyFinding {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return []SafetyFinding{}
	}
	start := strings.Index(trimmed, "[")
	end := strings.LastIndex(trimmed, "]")
	if start < 0 || end <= start {
		return []SafetyFinding{}
	}
	var items []map[string]any
	if err := json.Unmarshal([]byte(trimmed[start:end+1]), &items); err != nil {
		return []SafetyFinding{}
	}
	out := make([]SafetyFinding, 0, len(items))
	for _, item := range items {
		title := truncateRunes(strings.TrimSpace(stringValue(item["title"])), 200)
		if title == "" {
			continue
		}
		severity := strings.ToLower(strings.TrimSpace(stringValue(item["severity"])))
		switch severity {
		case SafetySeverityHigh, SafetySeverityMedium, SafetySeverityLow:
		default:
			severity = SafetySeverityMedium
		}
		file := truncateRunes(strings.TrimSpace(stringValue(item["file"])), 300)
		out = append(out, SafetyFinding{
			Severity:         severity,
			File:             file,
			Line:             intValue(item["line"]),
			Title:            title,
			PlainExplanation: truncateRunes(strings.TrimSpace(stringValue(item["plain_explanation"])), 2000),
			SuggestedFix:     truncateRunes(strings.TrimSpace(stringValue(item["suggested_fix"])), 2000),
			Kind:             SafetyKindAudit,
		})
	}
	return out
}

func buildAuditPrompt(review *ShipReview, diff *DiffResult, secrets []string) string {
	var b strings.Builder
	b.WriteString("Review this change for security problems before it is committed. This review is read-only: you may inspect the workspace with read-only tools, never modify files or run commands.\n\n")
	b.WriteString("Return ONLY a JSON array (no prose, no markdown fences). Each item must have exactly these keys: ")
	b.WriteString(`{"severity":"high"|"medium"|"low","file":"relative/path","line":12,"title":"short title","plain_explanation":"one or two plain sentences","suggested_fix":"one concrete step"}`)
	b.WriteString(". Describe locations and issue types only — never reproduce a secret, token or password value. If you find no security issues, return [].\n\n")
	if review != nil && len(review.Findings) > 0 {
		b.WriteString("Deterministic findings already detected (do not repeat them unless you have new detail):\n")
		for _, f := range review.Findings {
			if f.Kind == SafetyKindAudit && strings.HasPrefix(f.Title, "Changes too large") {
				continue
			}
			b.WriteString("- [" + f.Severity + "] " + f.Title + " (" + f.File)
			if f.Line > 0 {
				b.WriteString(":" + strconv.Itoa(f.Line))
			}
			b.WriteString(")\n")
		}
		b.WriteString("\n")
	}
	// Never send detected secret values to the model provider: redact them
	// from the diff excerpt before building the audit prompt.
	diffText := RedactSensitiveText(renderDiffForAudit(diff, maxAuditDiffBytes), secrets)
	if diffText == "" {
		b.WriteString("No working-tree changes were found. Reply with [].\n")
		return b.String()
	}
	b.WriteString("Changed files diff:\n```diff\n")
	b.WriteString(diffText)
	b.WriteString("\n```\n")
	return b.String()
}

func renderDiffForAudit(diff *DiffResult, limit int) string {
	if diff == nil {
		return ""
	}
	var b strings.Builder
	for _, file := range diff.Files {
		if b.Len() > limit {
			b.WriteString("\n[diff truncated]\n")
			break
		}
		b.WriteString("diff --git a/" + file.Path + " b/" + file.Path + "\n")
		b.WriteString(file.Path + " (" + file.Status + ")\n")
		for _, hunk := range file.Hunks {
			b.WriteString(hunk.Header + "\n")
			for _, line := range hunk.Lines {
				prefix := " "
				switch line.Kind {
				case "add":
					prefix = "+"
				case "del":
					prefix = "-"
				}
				b.WriteString(prefix + line.Text + "\n")
				if b.Len() > limit {
					b.WriteString("[diff truncated]\n")
					return b.String()
				}
			}
		}
	}
	for _, file := range diff.CollapsedFiles {
		if b.Len() > limit {
			break
		}
		b.WriteString("diff --git a/" + file.Path + " b/" + file.Path + "\n")
		b.WriteString(file.Path + " (lockfile collapsed)\n")
	}
	return b.String()
}

func stringValue(v any) string {
	s, _ := v.(string)
	return s
}

func intValue(v any) int {
	switch n := v.(type) {
	case float64:
		if n < 0 {
			return 0
		}
		return int(n)
	case int:
		return n
	case string:
		if parsed, err := strconv.Atoi(strings.TrimSpace(n)); err == nil && parsed >= 0 {
			return parsed
		}
	}
	return 0
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

// ---------------------------------------------------------------------------
// Ordering helpers
// ---------------------------------------------------------------------------

func sortFindings(findings []SafetyFinding) {
	rank := map[string]int{SafetySeverityHigh: 0, SafetySeverityMedium: 1, SafetySeverityLow: 2}
	kindRank := map[string]int{SafetyKindSecret: 0, SafetyKindDependency: 1, SafetyKindAudit: 2}
	sort.SliceStable(findings, func(i, j int) bool {
		a, b := findings[i], findings[j]
		if rank[a.Severity] != rank[b.Severity] {
			return rank[a.Severity] < rank[b.Severity]
		}
		if kindRank[a.Kind] != kindRank[b.Kind] {
			return kindRank[a.Kind] < kindRank[b.Kind]
		}
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Title < b.Title
	})
}

func sortDependencies(deps []DependencyChange) {
	sort.SliceStable(deps, func(i, j int) bool {
		if deps[i].Name != deps[j].Name {
			return deps[i].Name < deps[j].Name
		}
		return deps[i].Change < deps[j].Change
	})
}

func dedupeStrings(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, value := range in {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}
