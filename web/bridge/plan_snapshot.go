package bridge

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// PlanSnapshots freezes what a planning thread produced. This file holds only
// where an agent's files are taken from; the capture itself is
// planner_snapshot.go's, which task 3 of plan 5 renames into this file.
type PlanSnapshots struct {
	fleet    *Fleet
	stateDir string
}

func newPlanSnapshots(fleet *Fleet, stateDir string) *PlanSnapshots {
	return &PlanSnapshots{fleet: fleet, stateDir: stateDir}
}

// planWorktreesDir is where a project's agent worktrees live
// (internal/worktree.AgentDirPath). The bridge cannot import internal, so the
// shape is written here and the name is the one that directory uses.
const planWorktreesDir = ".marshal/worktrees"

// planTree is where an agent's files are captured from.
type planTree struct {
	Dir  string // resolved; inside the project's worktrees
	Base string
}

// tree answers the agent's worktree; ok is false for an agent with none.
//
// The record's path is an agent's report, so nothing here trusts its shape:
// both it and the project's worktrees directory are resolved through their
// links, and the worktree must be a directory strictly inside the other. A
// container's answer is the one bridgePath left unchanged when it named a
// place outside /work, and it is refused by that same check. A refusal never
// names the path — only the agent.
func (s *PlanSnapshots) tree(a Agent) (t planTree, ok bool, err error) {
	if !a.Isolated || a.Root == "" {
		return planTree{}, false, nil
	}
	dir, err := planTreeDir(a)
	if err != nil {
		return planTree{}, false, err
	}
	// The base is what a capture is taken against. It is an object name or
	// nothing: anything else would be handed to git as an argument.
	if !plannerCommitPattern.MatchString(a.BaseSHA) {
		return planTree{}, false, planTreeUnavailable(a, "has no commit its worktree started from")
	}
	return planTree{Dir: dir, Base: a.BaseSHA}, true, nil
}

// planTreeDir resolves the agent's recorded worktree and answers it only when
// it is a directory strictly inside the project's worktrees. Resolving first
// is what refuses a worktree that is a link out of the project: it reads as
// the place it points at, which is not inside.
func planTreeDir(a Agent) (string, error) {
	dir, err := filepath.EvalSymlinks(a.Root)
	if err != nil {
		return "", planTreeUnavailable(a, "has no worktree its files can be read from")
	}
	if info, serr := os.Stat(dir); serr != nil || !info.IsDir() {
		return "", planTreeUnavailable(a, "has no worktree its files can be read from")
	}
	parent, err := filepath.EvalSymlinks(filepath.Join(a.Project, planWorktreesDir))
	if err != nil {
		return "", planTreeUnavailable(a, "has no worktree inside its project")
	}
	rel, err := filepath.Rel(parent, dir)
	if err != nil || rel == "." || rel == ".." ||
		strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", planTreeUnavailable(a, "has no worktree inside its project")
	}
	return dir, nil
}

// errPlannerUnavailable is declared in planner_service.go, whose planner task 3
// of plan 5 removes; the capture keeps using it until then.

// planTreeUnavailable is the one refusal: what an agent reports is not trusted
// to be a path, and a container's can name any place on the host, so the
// message names the agent and never the path.
func planTreeUnavailable(a Agent, why string) error {
	return fmt.Errorf("%w: agent %s %s", errPlannerUnavailable, planAgentLabel(a), why)
}

// planAgentLabel names an agent in a refusal without naming a path.
func planAgentLabel(a Agent) string {
	if a.Name != "" {
		return fmt.Sprintf("%q (%s)", a.Name, a.ID)
	}
	return a.ID
}
