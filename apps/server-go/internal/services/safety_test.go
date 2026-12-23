package services

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestSafetyReviewDetectsSecretBlocksAndClearsAfterFix(t *testing.T) {
	dir := initRepo(t)
	te := newSnapshotTestEnv(t, dir)
	ctx := context.Background()
	safety := NewSafetyService(te.q, te.svc)

	fakeKey := "sk-proj-" + strings.Repeat("A1b2", 6)
	writeFile(t, dir, "src/config.ts", "export const apiKey = \""+fakeKey+"\";\n")

	review, err := safety.Review(ctx, te.wsID)
	if err != nil {
		t.Fatalf("Review: %v", err)
	}
	if !review.Blocked || review.BlockedReason == "" {
		t.Fatalf("review should be blocked: %+v", review)
	}
	found := false
	for _, finding := range review.Findings {
		if finding.Kind != SafetyKindSecret || finding.Severity != SafetySeverityHigh {
			continue
		}
		if finding.File != "src/config.ts" || finding.Line != 1 {
			t.Fatalf("secret location = %s:%d, want src/config.ts:1", finding.File, finding.Line)
		}
		if finding.Title == "" || finding.PlainExplanation == "" || finding.SuggestedFix == "" {
			t.Fatalf("secret finding is not plain-language: %+v", finding)
		}
		found = true
	}
	if !found {
		t.Fatalf("secret finding missing: %+v", review.Findings)
	}

	// The finding never carries the secret value (or any visible slice of it).
	raw, err := json.Marshal(review)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	serialized := string(raw)
	if strings.Contains(serialized, fakeKey) || strings.Contains(serialized, "A1b2A1b2") {
		t.Fatalf("ship review leaked the secret: %s", serialized)
	}

	// Fixing the file and re-running clears the block.
	writeFile(t, dir, "src/config.ts", "export const apiKey = process.env.API_KEY;\n")
	clean, err := safety.Review(ctx, te.wsID)
	if err != nil {
		t.Fatalf("Review fixed: %v", err)
	}
	if clean.Blocked {
		t.Fatalf("fixed review should not be blocked: %+v", clean)
	}
	for _, finding := range clean.Findings {
		if finding.Kind == SafetyKindSecret {
			t.Fatalf("fixed review still reports secret: %+v", finding)
		}
	}
}

func TestSafetyReviewListsNewDependencies(t *testing.T) {
	dir := initRepo(t)
	te := newSnapshotTestEnv(t, dir)
	ctx := context.Background()
	safety := NewSafetyService(te.q, te.svc)

	writeFile(t, dir, "package.json", `{
  "name": "demo",
  "dependencies": {
    "express": "^4.18.0",
    "event-stream": "^3.3.6",
    "local-lib": "file:../local-lib"
  }
}
`)
	writeFile(t, dir, "requirements.txt", "flask==3.0.0\nrequests @ https://example.invalid/requests.whl\n")
	writeFile(t, dir, "pnpm-lock.yaml", "lockfileVersion: 9\npackages:\n  express@4.18.0:\n  event-stream@3.3.6:\n")

	review, err := safety.Review(ctx, te.wsID)
	if err != nil {
		t.Fatalf("Review: %v", err)
	}
	if review.Blocked {
		t.Fatalf("dependencies alone must not block: %+v", review)
	}
	deps := map[string]string{}
	for _, dep := range review.Dependencies {
		deps[dep.Name] = dep.Change
	}
	for _, name := range []string{"express", "event-stream", "local-lib", "flask", "requests"} {
		if deps[name] != "added" {
			t.Fatalf("dependency %s = %q, want added (all: %v)", name, deps[name], review.Dependencies)
		}
	}

	flagged := map[string]bool{}
	for _, finding := range review.Findings {
		if finding.Kind == SafetyKindDependency {
			flagged[finding.Title] = true
		}
	}
	for _, want := range []string{"Review new dependency: event-stream", "Review new dependency: local-lib", "Review new dependency: requests"} {
		if !flagged[want] {
			t.Fatalf("suspicious dependency finding missing %q: %+v", want, review.Findings)
		}
	}
	if flagged["Review new dependency: express"] {
		t.Fatal("normal dependency should not be flagged as suspicious")
	}
	sawLowExpress := false
	for _, finding := range review.Findings {
		if finding.Kind == SafetyKindDependency && finding.Title == "New dependency: express" && finding.Severity == SafetySeverityLow {
			sawLowExpress = true
		}
	}
	if !sawLowExpress {
		t.Fatalf("normal dependency confirmation finding missing: %+v", review.Findings)
	}
}

func TestSafetyPRBlocksHighSecretUntilOverriddenOrFixed(t *testing.T) {
	e := newPRTestEnv(t)
	e.svc.Safety = NewSafetyService(e.q, e.snapshots)
	ctx := context.Background()
	fakeKey := "sk-proj-" + strings.Repeat("Z9y8", 6)
	writeFile(t, e.dir, "src/config.ts", "export const apiKey = \""+fakeKey+"\";\n")
	review := e.reviewSnapshot(t)
	headBefore := gitOut(t, e.dir, "rev-parse", "HEAD")

	_, err := e.svc.Create(ctx, e.wsID, PRCreateInput{SnapshotID: review.SnapshotID, Title: "Ship it"})
	if !errors.Is(err, ErrPolicyBlocked) {
		t.Fatalf("Create with secret err = %v, want ErrPolicyBlocked", err)
	}
	var se *ServiceError
	if !errors.As(err, &se) || se.Details["stage"] != "safety_review" || se.Details["blocked"] != true {
		t.Fatalf("safety error details = %+v", se)
	}
	if strings.Contains(se.Message+findingDetails(se), fakeKey) || strings.Contains(findingDetails(se), "Z9y8Z9y8") {
		t.Fatalf("safety block leaked the secret: %v / %s", se, findingDetails(se))
	}
	if got := gitOut(t, e.dir, "rev-parse", "HEAD"); got != headBefore {
		t.Fatalf("blocked Create moved HEAD: %q -> %q", headBefore, got)
	}
	if got := gitOut(t, e.dir, "branch", "--list", "vibe/demo"); got != "" {
		t.Fatalf("blocked Create created branch: %q", got)
	}
	if e.github.callCount() != 0 {
		t.Fatalf("blocked Create called GitHub %d times", e.github.callCount())
	}

	// The wrong confirmation is still blocked.
	_, err = e.svc.Create(ctx, e.wsID, PRCreateInput{SnapshotID: review.SnapshotID, Title: "Ship it", OverrideConfirmation: "yes"})
	if !errors.Is(err, ErrPolicyBlocked) {
		t.Fatalf("wrong override err = %v, want ErrPolicyBlocked", err)
	}

	// Fixing the secret and re-running clears the block without override.
	writeFile(t, e.dir, "src/config.ts", "export const apiKey = process.env.API_KEY;\n")
	fixed := e.reviewSnapshot(t)
	if fixed.SnapshotID == review.SnapshotID {
		t.Fatal("snapshot_id did not change after the fix")
	}
	dto, err := e.svc.Create(ctx, e.wsID, PRCreateInput{SnapshotID: fixed.SnapshotID, Title: "Ship fixed code"})
	if err != nil {
		t.Fatalf("Create after fix: %v", err)
	}
	if dto.CommitSHA == "" || dto.PRNumber == nil {
		t.Fatalf("dto after fix = %+v", dto)
	}
}

func TestSafetyPRAllowsTypedOverride(t *testing.T) {
	e := newPRTestEnv(t)
	e.svc.Safety = NewSafetyService(e.q, e.snapshots)
	ctx := context.Background()
	fakeKey := "sk-proj-" + strings.Repeat("Q7w6", 6)
	writeFile(t, e.dir, "src/config.ts", "export const apiKey = \""+fakeKey+"\";\n")
	review := e.reviewSnapshot(t)

	dto, err := e.svc.Create(ctx, e.wsID, PRCreateInput{
		SnapshotID:           review.SnapshotID,
		Title:                "Ship with override",
		OverrideConfirmation: "  " + strings.ToUpper(SafetyOverridePhrase) + "  ",
	})
	if err != nil {
		t.Fatalf("Create with override: %v", err)
	}
	if dto.CommitSHA == "" {
		t.Fatalf("override dto = %+v", dto)
	}
}

func TestSafetyScansCollapsedLockfileSecrets(t *testing.T) {
	dir := initRepo(t)
	te := newSnapshotTestEnv(t, dir)
	ctx := context.Background()
	safety := NewSafetyService(te.q, te.svc)

	fakeKey := "sk-proj-" + strings.Repeat("A1b2", 6)
	writeFile(t, dir, "pnpm-lock.yaml", "lockfileVersion: 9\npackages:\n  foo@1.0.0:\n    resolution: \"https://registry.example/foo.tgz?token="+fakeKey+"\"\n")

	review, err := safety.Review(ctx, te.wsID)
	if err != nil {
		t.Fatalf("Review: %v", err)
	}
	if !review.Blocked {
		t.Fatalf("secret in collapsed lockfile must block: %+v", review)
	}
	found := false
	for _, finding := range review.Findings {
		if finding.Kind == SafetyKindSecret && finding.Severity == SafetySeverityHigh &&
			finding.File == "pnpm-lock.yaml" && finding.Line == 4 {
			found = true
		}
		if strings.Contains(findingScreen(finding), fakeKey) {
			t.Fatalf("lockfile finding leaked the secret: %+v", finding)
		}
	}
	if !found {
		t.Fatalf("lockfile secret finding missing: %+v (collapsed=%+v)", review.Findings, review.Findings)
	}
}

func TestSafetyReviewFlagsProtectedFilesAndPRBlocksThem(t *testing.T) {
	e := newPRTestEnv(t)
	e.svc.Safety = NewSafetyService(e.q, e.snapshots)
	ctx := context.Background()
	fakeKey := "sk-proj-" + strings.Repeat("C3d4", 6)
	writeFile(t, e.dir, ".env", "SECRET="+fakeKey+"\n")
	headBefore := gitOut(t, e.dir, "rev-parse", "HEAD")

	review, err := e.svc.Safety.Review(ctx, e.wsID)
	if err != nil {
		t.Fatalf("Review: %v", err)
	}
	foundProtected := false
	for _, finding := range review.Findings {
		if finding.File == ".env" && finding.Title == "Protected file in changes" {
			foundProtected = true
		}
	}
	if !foundProtected {
		t.Fatalf("protected file finding missing: %+v", review.Findings)
	}
	if strings.Contains(review.BlockedReason, fakeKey) {
		t.Fatal("blocked reason leaked secret")
	}

	diff := e.reviewSnapshot(t)
	for _, override := range []string{"", SafetyOverridePhrase} {
		_, err = e.svc.Create(ctx, e.wsID, PRCreateInput{
			SnapshotID:           diff.SnapshotID,
			Title:                "Ship protected file",
			OverrideConfirmation: override,
		})
		if !errors.Is(err, ErrPolicyBlocked) {
			t.Fatalf("Create protected file override=%q err = %v, want ErrPolicyBlocked", override, err)
		}
		var se *ServiceError
		if !errors.As(err, &se) || se.Details["reason"] != "protected_path" || se.Details["stage"] != "safety_review" {
			t.Fatalf("protected error details = %+v", se)
		}
		if strings.Contains(se.Message+findingDetails(se), fakeKey) {
			t.Fatalf("protected error leaked secret: %v / %s", se, findingDetails(se))
		}
	}
	if got := gitOut(t, e.dir, "rev-parse", "HEAD"); got != headBefore {
		t.Fatalf("blocked protected ship moved HEAD: %q -> %q", headBefore, got)
	}
	if e.github.callCount() != 0 {
		t.Fatalf("blocked protected ship called GitHub %d times", e.github.callCount())
	}
}

func findingScreen(f SafetyFinding) string {
	raw, _ := json.Marshal(f)
	return string(raw)
}

func findingDetails(se *ServiceError) string {
	if se == nil {
		return ""
	}
	raw, _ := json.Marshal(se.Details)
	return string(raw)
}

func TestSafetyAuditParsingAndRedaction(t *testing.T) {
	content := "```json\n[{\"severity\":\"HIGH\",\"file\":\"src/a.ts\",\"line\":12,\"title\":\"Unsafe eval\",\"plain_explanation\":\"Code runs untrusted input.\",\"suggested_fix\":\"Use JSON.parse.\"},{\"title\":\"\",\"severity\":\"low\"}]\n```"
	findings := ParseAuditFindings(content)
	if len(findings) != 1 {
		t.Fatalf("parsed findings = %+v", findings)
	}
	f := findings[0]
	if f.Severity != SafetySeverityHigh || f.File != "src/a.ts" || f.Line != 12 || f.Title != "Unsafe eval" ||
		f.Kind != SafetyKindAudit || f.PlainExplanation != "Code runs untrusted input." || f.SuggestedFix != "Use JSON.parse." {
		t.Fatalf("audit finding = %+v", f)
	}
	if got := ParseAuditFindings("not json"); len(got) != 0 {
		t.Fatalf("non-json parse = %+v", got)
	}

	fakeKey := "sk-proj-" + strings.Repeat("R5t6", 6)
	redacted := RedactSensitiveText("Key is "+fakeKey+" and sk-ant-"+strings.Repeat("x", 24), []string{fakeKey})
	if strings.Contains(redacted, fakeKey) || strings.Contains(redacted, "sk-ant-") || !strings.Contains(redacted, "[redacted]") {
		t.Fatalf("redacted text = %q", redacted)
	}

	// RunAudit: the runner gets the diff prompt and its response is sanitized.
	dir := initRepo(t)
	te := newSnapshotTestEnv(t, dir)
	ctx := context.Background()
	safety := NewSafetyService(te.q, te.svc)
	writeFile(t, dir, "src/config.ts", "export const apiKey = \""+fakeKey+"\";\n")
	var sawPrompt string
	out, err := safety.RunAudit(ctx, te.wsID, func(_ context.Context, prompt string) (string, error) {
		sawPrompt = prompt
		return `[{"severity":"high","file":"src/config.ts","line":1,"title":"Secret ` + fakeKey + `","plain_explanation":"Found ` + fakeKey + `","suggested_fix":"Remove it."}]`, nil
	})
	if err != nil {
		t.Fatalf("RunAudit: %v", err)
	}
	if !strings.Contains(sawPrompt, "read-only") || !strings.Contains(sawPrompt, "src/config.ts") || !strings.Contains(sawPrompt, "plain_explanation") {
		t.Fatalf("audit prompt missing instructions/diff: %q", sawPrompt)
	}
	if strings.Contains(sawPrompt, fakeKey) {
		t.Fatalf("audit prompt leaked the secret to the provider: %q", sawPrompt)
	}
	if !strings.Contains(sawPrompt, "[redacted]") {
		t.Fatalf("audit prompt did not mark the redacted secret: %q", sawPrompt)
	}
	if len(out) != 1 || strings.Contains(out[0].Title, fakeKey) || strings.Contains(out[0].PlainExplanation, fakeKey) {
		t.Fatalf("audit output leaked secret: %+v", out)
	}
	if !strings.Contains(out[0].Title, "[redacted]") {
		t.Fatalf("audit title not redacted: %+v", out[0])
	}
}
