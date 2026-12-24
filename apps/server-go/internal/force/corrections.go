package force

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

// Phase 9 MR-14 — Force correction routing.
//
// Actionable findings are routed to the owning Private (matching the Brief
// step's files against the private branch changes, then claimed task text,
// then a single-private fallback). One shared parent-turn correction budget is
// enforced by agent.RunCorrectionLoop; the Captain stays read-only and nothing
// is applied automatically.

// PrivateCorrectionTarget builds the correction target for one Force private.
func PrivateCorrectionTarget(member *db.ForceMember) agent.CorrectionTarget {
	if member == nil {
		return agent.DefaultExecutorTarget()
	}
	return agent.CorrectionTarget{
		Kind: "private", Role: "private", MemberID: member.ID, MemberName: member.Name,
	}
}

// BuildPrivateCorrectionPrompt renders precise findings for the responsible
// Private. It asks for a new verified commit in the member's own worktree and
// never instructs replaying prior tool calls or side effects.
func BuildPrivateCorrectionPrompt(memberName string, findings []agent.CorrectionFinding) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Correction round for %s. Fix ONLY the actionable findings below in your own worktree/branch, using the existing tools and policy. Do not replay prior tool calls or repeat side effects that already succeeded; inspect the current branch state first. Do not weaken or reinterpret the frozen Brief criteria.\n\nFindings:\n", memberName)
	if len(findings) == 0 {
		b.WriteString("- (none)\n")
	}
	for _, finding := range findings {
		fmt.Fprintf(&b, "- [%s] %s: %s", finding.CriterionID, finding.Status, finding.Finding)
		if len(finding.EvidenceRefs) > 0 {
			fmt.Fprintf(&b, " (evidence: %s)", strings.Join(finding.EvidenceRefs, ", "))
		}
		b.WriteString("\n")
	}
	b.WriteString("\nCommit the correction to your branch, post a concise board update for @major, and finish with a short summary of what changed.")
	return b.String()
}

// ResolveCorrectionAssignments maps actionable findings to the owning Private
// of this Force run. The result groups findings by target worker and keeps the
// one shared budget decision to the caller/controller.
func (r *Runtime) ResolveCorrectionAssignments(ctx context.Context, runID string, brief *agent.Brief, findings []agent.ActionableFinding) ([]agent.CorrectionAssignment, error) {
	if r.deps.Queries == nil {
		return nil, services.UnprocessableErr("Force runtime is not configured")
	}
	if brief == nil {
		return nil, errors.New("frozen Brief is required to route correction findings")
	}
	run, err := r.deps.Queries.GetForceRun(ctx, strings.TrimSpace(runID))
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, services.NotFoundErr("Force run not found")
		}
		return nil, err
	}
	members, err := r.deps.Queries.ListForceMembers(ctx, run.ID)
	if err != nil {
		return nil, err
	}
	privates := make([]*db.ForceMember, 0)
	for i := range members {
		if members[i].Role == "private" {
			privates = append(privates, &members[i])
		}
	}
	if len(privates) == 0 {
		return nil, services.UnprocessableErr("Force run has no private worker to receive correction findings")
	}
	sort.SliceStable(privates, func(i, j int) bool { return privates[i].Name < privates[j].Name })
	ws, err := r.deps.Queries.GetWorkspace(ctx, run.WorkspaceID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, services.NotFoundErr("Workspace not found")
		}
		return nil, err
	}
	gitBinary := r.gitBinary()
	timeout := r.gitTimeout()
	repoRoot, err := services.RepoRoot(ctx, gitBinary, ws.LocalPath)
	if err != nil {
		if errors.Is(err, services.ErrNotGitRepository) {
			return nil, services.UnprocessableErr("Workspace is not a git repository")
		}
		return nil, err
	}
	head, err := services.HeadCommit(ctx, gitBinary, repoRoot)
	if err != nil {
		return nil, err
	}
	if head == "" {
		return nil, services.ConflictErr("The workspace has no commits yet")
	}
	changedByMember := make(map[string]map[string]bool, len(privates))
	for _, member := range privates {
		changed := map[string]bool{}
		if member.BranchName != nil && strings.TrimSpace(*member.BranchName) != "" {
			branch := strings.TrimSpace(*member.BranchName)
			if exists, berr := services.BranchExists(ctx, gitBinary, repoRoot, branch); berr == nil && exists {
				if out, _, derr := services.RunGit(ctx, gitBinary, repoRoot, timeout, nil,
					"diff", "--name-only", "-z", "--no-renames", head, branch); derr == nil {
					for _, p := range strings.Split(out, "\x00") {
						if p = strings.TrimSpace(p); p != "" {
							changed[p] = true
						}
					}
				}
			}
		}
		changedByMember[member.ID] = changed
	}
	tasks, _ := r.deps.Queries.ListForceTasks(ctx, run.ID)
	tasksByMember := map[string][]db.ForceTask{}
	for _, task := range tasks {
		if task.ClaimedByMemberID != nil && *task.ClaimedByMemberID != "" {
			tasksByMember[*task.ClaimedByMemberID] = append(tasksByMember[*task.ClaimedByMemberID], task)
		}
	}
	stepByID := map[string]agent.BriefStep{}
	for _, step := range brief.Steps {
		stepByID[step.ID] = step
	}
	criterionByID := map[string]agent.BriefCriterion{}
	for _, criterion := range brief.Criteria {
		criterionByID[criterion.ID] = criterion
	}
	ownerFor := func(finding agent.ActionableFinding) *db.ForceMember {
		criterion, ok := criterionByID[finding.CriterionID]
		var files []string
		var stepTitle string
		if ok {
			if step, sok := stepByID[criterion.StepID]; sok {
				files = append(files, step.Files...)
				stepTitle = strings.ToLower(step.Title)
			}
		}
		if len(files) > 0 {
			for _, member := range privates {
				for path := range changedByMember[member.ID] {
					for _, file := range files {
						cleanFile := strings.TrimSuffix(filepathToSlash(file), "/")
						if cleanFile == "" {
							continue
						}
						if path == cleanFile || strings.HasPrefix(path, cleanFile+"/") {
							return member
						}
					}
				}
			}
		}
		needle := strings.ToLower(finding.CriterionID)
		if stepTitle != "" {
			for _, member := range privates {
				for _, task := range tasksByMember[member.ID] {
					text := strings.ToLower(task.Title + " " + task.Description)
					if (stepTitle != "" && strings.Contains(text, stepTitle)) || (needle != "" && strings.Contains(text, needle)) {
						return member
					}
				}
			}
		}
		if len(privates) == 1 {
			return privates[0]
		}
		// Deterministic owning fallback: the private that changed the most
		// files (first by name on a tie). Callers can also pre-set Target.
		best := privates[0]
		bestFiles := len(changedByMember[best.ID])
		for _, member := range privates[1:] {
			if n := len(changedByMember[member.ID]); n > bestFiles {
				best, bestFiles = member, n
			}
		}
		return best
	}
	withTargets := make([]agent.ActionableFinding, 0, len(findings))
	for _, finding := range findings {
		if finding.Target.Kind == "" {
			finding.Target = PrivateCorrectionTarget(ownerFor(finding))
		}
		withTargets = append(withTargets, finding)
	}
	return agent.GroupCorrectionAssignments(withTargets), nil
}

func filepathToSlash(p string) string {
	return strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
}
