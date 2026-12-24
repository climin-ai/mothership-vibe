package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

// Phase 9 MR-12 — evaluation criteria, declarative check mapping and Brief
// freezing (HARDENING.md §B.4/B.10).
//
// Criteria are declarative data only. They never carry shell commands: Go maps
// a small enum of check types plus a safe target identifier onto permitted
// runners (fixed argv, no shell). The approved Brief version is frozen before
// dispatch; evidence is bound to its version and objective digest, so a
// changed objective requires a new revision and invalidates prior evidence.

const (
	// MaxCriterionChecks bounds check entries per criterion.
	MaxCriterionChecks = 12
	// MaxCriterionEvidence bounds evidence requirements per criterion.
	MaxCriterionEvidence = 8
	// MaxCheckTargetChars bounds a declarative check target.
	MaxCheckTargetChars = 200
)

// Criterion categories (correctness, edge cases, regressions, end-to-end).
const (
	CriterionCategoryCorrectness = "correctness"
	CriterionCategoryEdgeCase    = "edge_case"
	CriterionCategoryRegression  = "regression"
	CriterionCategoryEndToEnd    = "end_to_end"
)

// CriterionCategories is the canonical category list.
var CriterionCategories = []string{
	CriterionCategoryCorrectness,
	CriterionCategoryEdgeCase,
	CriterionCategoryRegression,
	CriterionCategoryEndToEnd,
}

// Declarative check types. Go maps these to permitted runners; the model never
// supplies a command.
const (
	CheckTypeUnit        = "unit"
	CheckTypeIntegration = "integration"
	CheckTypeLint        = "lint"
	CheckTypeType        = "type"
	CheckTypeBuild       = "build"
	CheckTypeE2E         = "e2e"
)

// CriterionCheckTypes is the canonical check-type list.
var CriterionCheckTypes = []string{
	CheckTypeUnit, CheckTypeIntegration, CheckTypeLint,
	CheckTypeType, CheckTypeBuild, CheckTypeE2E,
}

var categoryAliases = map[string]string{
	"correctness": CriterionCategoryCorrectness,
	"edge_case":   CriterionCategoryEdgeCase,
	"edge_cases":  CriterionCategoryEdgeCase,
	"edge-case":   CriterionCategoryEdgeCase,
	"edge":        CriterionCategoryEdgeCase,
	"regression":  CriterionCategoryRegression,
	"regressions": CriterionCategoryRegression,
	"end_to_end":  CriterionCategoryEndToEnd,
	"end-to-end":  CriterionCategoryEndToEnd,
	"e2e":         CriterionCategoryEndToEnd,
}

var checkTypeAliases = map[string]string{
	"unit":        CheckTypeUnit,
	"integration": CheckTypeIntegration,
	"lint":        CheckTypeLint,
	"type":        CheckTypeType,
	"typecheck":   CheckTypeType,
	"type_check":  CheckTypeType,
	"build":       CheckTypeBuild,
	"e2e":         CheckTypeE2E,
	"end_to_end":  CheckTypeE2E,
	"end-to-end":  CheckTypeE2E,
}

// checkTargetPattern keeps targets declarative (test id / relative path /
// package selector): no whitespace, shell operators, quotes or traversal.
var checkTargetPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:@#/+-]*$`)

// BriefCheck is one declarative check in a criterion.
type BriefCheck struct {
	Type   string `json:"type"`
	Target string `json:"target,omitempty"`
}

func normalizeCategory(raw string) (string, bool) {
	key := strings.ToLower(strings.TrimSpace(raw))
	if value, ok := categoryAliases[key]; ok {
		return value, true
	}
	return "", false
}

func normalizeCheckType(raw string) (string, bool) {
	key := strings.ToLower(strings.TrimSpace(raw))
	if value, ok := checkTypeAliases[key]; ok {
		return value, true
	}
	return "", false
}

func validCheckTarget(target string) error {
	if target == "" {
		return nil
	}
	if len([]rune(target)) > MaxCheckTargetChars {
		return fmt.Errorf("target is longer than %d characters", MaxCheckTargetChars)
	}
	if strings.HasPrefix(target, "/") || strings.Contains(target, "..") || strings.Contains(target, "\\") {
		return errors.New("target must be a workspace-relative path or test identifier")
	}
	if tools.ContainsProtectedSegment(target) {
		return errors.New("target refers to a protected path")
	}
	if !checkTargetPattern.MatchString(target) {
		return errors.New("target contains unsupported characters (commands/operators are not allowed)")
	}
	return nil
}

// normalizeCriterion validates one criterion's category, check types, target
// fields and evidence requirements, filling backward-compatible defaults from
// the legacy kind/evidence fields.
func normalizeCriterion(criterion *BriefCriterion, verified bool) error {
	if criterion == nil {
		return errors.New("criterion is missing")
	}
	criterion.ID = strings.TrimSpace(criterion.ID)
	if criterion.ID == "" {
		return errors.New("criterion id is required")
	}
	if len([]rune(criterion.ID)) > 80 {
		return fmt.Errorf("criterion %q id is too long", criterion.ID)
	}

	kindRaw := strings.ToLower(strings.TrimSpace(criterion.Kind))
	kindCategory, kindIsCategory := normalizeCategory(kindRaw)
	kindCheck, kindIsCheck := normalizeCheckType(kindRaw)

	categoryRaw := strings.TrimSpace(criterion.Category)
	category := ""
	if categoryRaw != "" {
		value, ok := normalizeCategory(categoryRaw)
		if !ok {
			return fmt.Errorf("criterion %q has an unsupported category %q", criterion.ID, criterion.Category)
		}
		category = value
	} else if kindIsCategory {
		category = kindCategory
	} else {
		category = CriterionCategoryCorrectness
	}
	criterion.Category = category

	if kindRaw == "" {
		if criterion.CheckType == "" && len(criterion.Checks) == 0 && len(criterion.CheckTypes) == 0 && categoryRaw == "" {
			return fmt.Errorf("criterion %q is missing its kind", criterion.ID)
		}
		if kindIsCheck || kindIsCategory {
			criterion.Kind = kindCheck
		} else {
			criterion.Kind = category
		}
	} else if !kindIsCheck && !kindIsCategory {
		return fmt.Errorf("criterion %q has an unsupported kind %q (use a check type or criterion category)", criterion.ID, criterion.Kind)
	} else {
		criterion.Kind = strings.TrimSpace(kindRaw)
	}

	if criterion.Checks != nil && len(criterion.Checks) == 0 {
		return fmt.Errorf("criterion %q has an empty checks list", criterion.ID)
	}
	checks := make([]BriefCheck, 0, len(criterion.Checks)+2)
	appendCheck := func(checkType, target string) error {
		normalized, ok := normalizeCheckType(checkType)
		if !ok {
			return fmt.Errorf("criterion %q has an unsupported check type %q", criterion.ID, checkType)
		}
		target = strings.TrimSpace(target)
		if err := validCheckTarget(target); err != nil {
			return fmt.Errorf("criterion %q check target %q is invalid: %v", criterion.ID, target, err)
		}
		checks = append(checks, BriefCheck{Type: normalized, Target: target})
		return nil
	}
	for _, check := range criterion.Checks {
		if err := appendCheck(check.Type, check.Target); err != nil {
			return err
		}
	}
	if strings.TrimSpace(criterion.CheckType) != "" {
		if err := appendCheck(criterion.CheckType, ""); err != nil {
			return err
		}
	}
	for _, rawType := range criterion.CheckTypes {
		if err := appendCheck(rawType, ""); err != nil {
			return err
		}
	}
	if len(checks) == 0 && kindIsCheck {
		checks = append(checks, BriefCheck{Type: kindCheck})
	}
	if len(checks) == 0 && kindIsCategory {
		// Legacy MR-3 Briefs used kind: "regression" as the declared category
		// with a free-text evidence field; keep that shape valid by mapping it
		// to the default unit runner instead of rejecting historical Briefs.
		if verified && kindRaw != "regression" && kindRaw != "regressions" {
			return fmt.Errorf("criterion %q has an empty check list", criterion.ID)
		}
		checks = append(checks, BriefCheck{Type: CheckTypeUnit})
	}
	if len(checks) == 0 {
		if verified {
			return fmt.Errorf("criterion %q has an empty check list", criterion.ID)
		}
		checks = append(checks, BriefCheck{Type: CheckTypeUnit})
	}
	if len(checks) > MaxCriterionChecks {
		return fmt.Errorf("criterion %q has %d checks; the limit is %d", criterion.ID, len(checks), MaxCriterionChecks)
	}
	// Stable check identity: dedupe exact repeats without reordering.
	seen := make(map[string]bool, len(checks))
	deduped := make([]BriefCheck, 0, len(checks))
	for _, check := range checks {
		key := check.Type + "\x00" + check.Target
		if seen[key] {
			continue
		}
		seen[key] = true
		deduped = append(deduped, check)
	}
	criterion.Checks = deduped
	criterion.CheckType = deduped[0].Type
	criterion.CheckTypes = make([]string, 0, len(deduped))
	for _, check := range deduped {
		found := false
		for _, existing := range criterion.CheckTypes {
			if existing == check.Type {
				found = true
				break
			}
		}
		if !found {
			criterion.CheckTypes = append(criterion.CheckTypes, check.Type)
		}
	}

	criterion.Expected = strings.TrimSpace(criterion.Expected)
	if criterion.Expected == "" {
		return fmt.Errorf("criterion %q is missing an expected result", criterion.ID)
	}
	criterion.Evidence = strings.TrimSpace(criterion.Evidence)
	requirements, err := normalizeBriefStrings("criterion."+criterion.ID+".evidence_requirements", criterion.EvidenceRequirements)
	if err != nil {
		return err
	}
	if len(requirements) > MaxCriterionEvidence {
		return fmt.Errorf("criterion %q has %d evidence requirements; the limit is %d", criterion.ID, len(requirements), MaxCriterionEvidence)
	}
	if len(requirements) == 0 && criterion.Evidence != "" {
		requirements = []string{criterion.Evidence}
	}
	if criterion.Evidence == "" && len(requirements) > 0 {
		criterion.Evidence = strings.Join(requirements, "; ")
	}
	criterion.EvidenceRequirements = requirements
	if verified && criterion.Required && len(requirements) == 0 {
		return fmt.Errorf("criterion %q is required but has no evidence requirement", criterion.ID)
	}
	return nil
}

// ------------------------------------------------------------------ freeze

// ObjectiveHash is the stable digest of the normalized user objective.
func ObjectiveHash(goal string) string {
	normalized := strings.Join(strings.Fields(strings.TrimSpace(goal)), " ")
	sum := sha256.Sum256([]byte(normalized))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// ObjectiveChanged reports whether two Briefs have different objectives.
func ObjectiveChanged(previous, current *Brief) bool {
	if previous == nil || current == nil {
		return previous != current
	}
	return ObjectiveHash(previous.Goal) != ObjectiveHash(current.Goal)
}

// ValidateBriefRevision enforces the revision rule: a changed objective
// requires a strictly newer Brief version (which invalidates prior evidence).
func ValidateBriefRevision(previous, current *Brief) error {
	if current == nil {
		return errors.New("current Brief is missing")
	}
	if current.Version < 1 {
		return errors.New("brief.version must be a positive integer")
	}
	if previous == nil {
		return nil
	}
	if ObjectiveChanged(previous, current) && current.Version <= previous.Version {
		return fmt.Errorf("changed objective requires a new Brief version (previous %d, got %d)", previous.Version, current.Version)
	}
	return nil
}

// EvidenceBinding ties evidence to the frozen Brief revision and objective.
type EvidenceBinding struct {
	BriefVersion   int    `json:"brief_version"`
	ObjectiveHash  string `json:"objective_hash"`
	CriteriaDigest string `json:"criteria_digest"`
}

// FrozenBrief is an immutable approved Brief snapshot for dispatch/evidence.
type FrozenBrief struct {
	Brief          *Brief          `json:"brief"`
	Version        int             `json:"version"`
	ObjectiveHash  string          `json:"objective_hash"`
	CriteriaDigest string          `json:"criteria_digest"`
	Frozen         bool            `json:"frozen"`
	Binding        EvidenceBinding `json:"binding"`
}

// CriteriaDigest is the stable digest of criterion IDs, categories, required
// flags, expected behavior, checks and evidence requirements.
func CriteriaDigest(criteria []BriefCriterion) string {
	canonical := make([]BriefCriterion, len(criteria))
	copy(canonical, criteria)
	raw, err := json.Marshal(canonical)
	if err != nil {
		raw = []byte("[]")
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// FreezeBrief validates and deep-copies a Brief into an immutable frozen
// snapshot before dispatch. Subsequent execution/evidence must bind to it.
func FreezeBrief(brief *Brief) (*FrozenBrief, error) {
	if brief == nil {
		return nil, errors.New("Brief is missing")
	}
	if brief.Version < 1 {
		return nil, errors.New("brief.version must be a positive integer")
	}
	if strings.TrimSpace(brief.Goal) == "" {
		return nil, errors.New("brief.goal is required")
	}
	raw, err := json.Marshal(brief)
	if err != nil {
		return nil, err
	}
	var snapshot Brief
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		return nil, err
	}
	objective := ObjectiveHash(snapshot.Goal)
	criteria := CriteriaDigest(snapshot.Criteria)
	snapshot.Frozen = true
	snapshot.ObjectiveHash = objective
	binding := EvidenceBinding{
		BriefVersion: snapshot.Version, ObjectiveHash: objective, CriteriaDigest: criteria,
	}
	return &FrozenBrief{
		Brief: &snapshot, Version: snapshot.Version, ObjectiveHash: objective,
		CriteriaDigest: criteria, Frozen: true, Binding: binding,
	}, nil
}

// EvidenceValidForBrief reports whether evidence bound to an earlier revision
// still belongs to the current Brief. A changed objective or criteria digest
// invalidates prior evidence.
func EvidenceValidForBrief(brief *Brief, binding EvidenceBinding) bool {
	if brief == nil {
		return false
	}
	return binding.BriefVersion == brief.Version &&
		binding.ObjectiveHash == ObjectiveHash(brief.Goal) &&
		binding.CriteriaDigest == CriteriaDigest(brief.Criteria)
}

// -------------------------------------------------------------- check map

// MappedCheck is one declarative criterion check mapped by Go to a permitted
// runner. Command is Go-derived fixed argv (never shell, never model text).
type MappedCheck struct {
	CriterionID          string   `json:"criterion_id"`
	StepID               string   `json:"step_id"`
	Category             string   `json:"category"`
	Required             bool     `json:"required"`
	Expected             string   `json:"expected"`
	CheckType            string   `json:"check_type"`
	Target               string   `json:"target,omitempty"`
	EvidenceRequirements []string `json:"evidence_requirements"`
	Runner               string   `json:"runner,omitempty"`
	Command              []string `json:"command,omitempty"`
	Available            bool     `json:"available"`
	UnavailableReason    string   `json:"unavailable_reason,omitempty"`
}

type runnerEcosystem struct {
	name string
}

// detectRunnerEcosystems inspects only fixed marker files under the workspace
// root (no shell, no execution).
func detectRunnerEcosystems(workspaceRoot string) []runnerEcosystem {
	root := strings.TrimSpace(workspaceRoot)
	if root == "" {
		return nil
	}
	exists := func(name string) bool {
		info, err := os.Stat(filepath.Join(root, name))
		return err == nil && !info.IsDir()
	}
	out := make([]runnerEcosystem, 0, 4)
	if exists("go.mod") {
		out = append(out, runnerEcosystem{name: "go"})
	}
	if exists("package.json") {
		out = append(out, runnerEcosystem{name: "node"})
	}
	if exists("pyproject.toml") || exists("pytest.ini") || exists("requirements.txt") {
		out = append(out, runnerEcosystem{name: "python"})
	}
	if exists("Cargo.toml") {
		out = append(out, runnerEcosystem{name: "rust"})
	}
	return out
}

func targetOr(target, fallback string) []string {
	if strings.TrimSpace(target) == "" {
		if fallback == "" {
			return nil
		}
		return []string{fallback}
	}
	return []string{target}
}

func mapCheckToRunner(ecosystem, checkType, target string) (runner string, argv []string, reason string) {
	switch ecosystem {
	case "go":
		switch checkType {
		case CheckTypeUnit, CheckTypeIntegration, CheckTypeE2E:
			return "go-test", append([]string{"go", "test"}, targetOr(target, "./...")...), ""
		case CheckTypeLint:
			return "go-vet", append([]string{"go", "vet"}, targetOr(target, "./...")...), ""
		case CheckTypeType, CheckTypeBuild:
			return "go-build", append([]string{"go", "build"}, targetOr(target, "./...")...), ""
		}
	case "node":
		switch checkType {
		case CheckTypeUnit, CheckTypeIntegration:
			args := []string{"pnpm", "test"}
			if strings.TrimSpace(target) != "" {
				args = append(args, "--", target)
			}
			return "pnpm-test", args, ""
		case CheckTypeLint:
			return "pnpm-lint", []string{"pnpm", "lint"}, ""
		case CheckTypeType:
			return "pnpm-typecheck", []string{"pnpm", "typecheck"}, ""
		case CheckTypeBuild:
			return "pnpm-build", []string{"pnpm", "build"}, ""
		case CheckTypeE2E:
			return "pnpm-test-e2e", []string{"pnpm", "test:e2e"}, ""
		}
	case "python":
		switch checkType {
		case CheckTypeUnit, CheckTypeIntegration, CheckTypeE2E:
			return "python-pytest", append([]string{"python3", "-m", "pytest"}, targetOr(target, "")...), ""
		case CheckTypeLint:
			return "python-ruff", append([]string{"python3", "-m", "ruff", "check"}, targetOr(target, ".")...), ""
		case CheckTypeType:
			return "python-mypy", append([]string{"python3", "-m", "mypy"}, targetOr(target, ".")...), ""
		case CheckTypeBuild:
			return "python-build", []string{"python3", "-m", "build"}, ""
		}
	case "rust":
		switch checkType {
		case CheckTypeUnit, CheckTypeIntegration, CheckTypeE2E:
			return "cargo-test", append([]string{"cargo", "test"}, targetOr(target, "")...), ""
		case CheckTypeLint:
			return "cargo-clippy", []string{"cargo", "clippy", "--", "-D", "warnings"}, ""
		case CheckTypeType, CheckTypeBuild:
			return "cargo-build", []string{"cargo", "build"}, ""
		}
	}
	return "", nil, fmt.Sprintf("no permitted runner for %s checks in this workspace", checkType)
}

// MapBriefChecks maps every declarative criterion check onto a permitted
// runner for the workspace. It never accepts or executes model-supplied
// commands: only fixed runner argv built from the check-type enum, safe target
// and detected project ecosystem is returned. Checks without an available
// runner are reported unavailable rather than executed.
func MapBriefChecks(brief *Brief, workspaceRoot string) ([]MappedCheck, error) {
	if brief == nil {
		return nil, errors.New("Brief is missing")
	}
	ecosystems := detectRunnerEcosystems(workspaceRoot)
	planned := make([]MappedCheck, 0)
	for i := range brief.Criteria {
		criterion := &brief.Criteria[i]
		if len(criterion.Checks) == 0 {
			return nil, fmt.Errorf("criterion %q has no declarative checks", criterion.ID)
		}
		for _, check := range criterion.Checks {
			if _, ok := normalizeCheckType(check.Type); !ok {
				return nil, fmt.Errorf("criterion %q has an unsupported check type %q", criterion.ID, check.Type)
			}
			if err := validCheckTarget(check.Target); err != nil {
				return nil, fmt.Errorf("criterion %q check target %q is invalid: %v", criterion.ID, check.Target, err)
			}
		}
	}
	for i := range brief.Criteria {
		criterion := &brief.Criteria[i]
		category, ok := normalizeCategory(criterion.Category)
		if !ok {
			category = CriterionCategoryCorrectness
		}
		for _, check := range criterion.Checks {
			checkType, _ := normalizeCheckType(check.Type)
			item := MappedCheck{
				CriterionID: criterion.ID, StepID: criterion.StepID, Category: category,
				Required: criterion.Required, Expected: criterion.Expected,
				CheckType: checkType, Target: strings.TrimSpace(check.Target),
				EvidenceRequirements: append([]string(nil), criterion.EvidenceRequirements...),
			}
			for _, eco := range ecosystems {
				runner, argv, reason := mapCheckToRunner(eco.name, checkType, item.Target)
				if runner != "" {
					item.Runner = runner
					item.Command = argv
					item.Available = true
					break
				}
				if item.UnavailableReason == "" && reason != "" {
					item.UnavailableReason = reason
				}
			}
			if !item.Available {
				if len(ecosystems) == 0 {
					item.UnavailableReason = fmt.Sprintf("no supported runner detected for %s checks", checkType)
				} else if item.UnavailableReason == "" {
					item.UnavailableReason = fmt.Sprintf("no permitted runner for %s checks in this workspace", checkType)
				}
			}
			planned = append(planned, item)
		}
	}
	return planned, nil
}
