package bridge

import (
	"context"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"net/http"

	"marshal/web/bridge/contract"
)

// factoryTaskCommit reads the task number out of a commit subject the way the
// factory asks an implementer to write one: "...: task <n> — <title>". The
// dash may be an em dash, an en dash or a hyphen, because a model types
// whichever it likes. A subject that merely mentions a task is not one.
var factoryTaskCommit = regexp.MustCompile(`(?i):\s*task\s+(\d+)\s*[—–-]`)

// factoryProgressTimeout bounds the one local git call a read makes.
const factoryProgressTimeout = 5 * time.Second

// factoryTasksDone returns the task numbers the commit subjects name,
// ascending and distinct.
func factoryTasksDone(subjects []string) []int {
	seen := map[int]bool{}
	var out []int
	for _, subject := range subjects {
		m := factoryTaskCommit.FindStringSubmatch(subject)
		if m == nil {
			continue
		}
		n, err := strconv.Atoi(m[1])
		if err != nil || n <= 0 || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	sort.Ints(out)
	return out
}

// factoryWorkerProgress reads how many plan tasks item's implementer has
// committed, from the implementer's retained checkout. It runs `git log` over
// the item's base to HEAD there and nothing else: no fetch, no forge call, and
// no runtime started, so it is safe for a parked worker and a stopped item.
func (a *factoryAPI) factoryWorkerProgress(ctx context.Context, item FactoryItem) contract.FactoryWorkerProgress {
	plan, _ := factoryItemPlan(item)
	steps := factoryPlanSteps(plan)
	journal := func() (contract.FactoryWorkerProgress, bool) {
		if !factoryStepJournalKnown(item) {
			return contract.FactoryWorkerProgress{}, false
		}
		return contract.FactoryWorkerProgress{
			ItemID:    item.ID,
			Known:     true,
			TasksDone: factoryDoneStepNumbers(factoryStepStates(item, steps, nil)),
		}, true
	}
	unknown := func(reason string) contract.FactoryWorkerProgress {
		if res, ok := journal(); ok {
			return res
		}
		return contract.FactoryWorkerProgress{ItemID: item.ID, Reason: reason}
	}
	if a.fleet == nil || a.fleet.git == nil {
		return unknown("the daemon has no git to read the checkout with")
	}
	worker := factoryWorker(item, "implementer")
	if worker == nil {
		return unknown("the item has no implementer yet")
	}
	agent, ok := a.fleet.ws.Agent(worker.AgentID)
	if !ok {
		return unknown("the implementer has no retained checkout")
	}
	// Isolated local agents record their worktree in Root (with Project pointing
	// at the main repository); factory git agents leave Root empty and store
	// their retained checkout in Project.
	dir := strings.TrimSpace(agent.Root)
	if dir == "" {
		dir = strings.TrimSpace(agent.Project)
	}
	if dir == "" {
		return unknown("the implementer has no retained checkout")
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return unknown("the implementer's checkout is not on disk")
	}
	if strings.TrimSpace(item.BaseSHA) == "" {
		return unknown("the item records no base commit")
	}
	work, err := a.fleet.git.readFactoryStepWork(ctx, dir, item.BaseSHA, false)
	if err != nil {
		return unknown("the checkout's commits could not be read")
	}
	out := contract.FactoryWorkerProgress{ItemID: item.ID, Known: true}
	if len(steps) == 0 && !factoryStepJournalKnown(item) {
		// An item with no plan steps keeps the commit subjects it always read.
		seen := map[int]bool{}
		for _, commit := range work.Commits {
			if !seen[commit.Number] {
				seen[commit.Number] = true
				out.TasksDone = append(out.TasksDone, commit.Number)
			}
		}
		sort.Ints(out.TasksDone)
		return out
	}
	inFlight := false
	for _, e := range item.Effects {
		if e.Kind == "implement" && factoryTimelineInFlight(e) {
			inFlight = true
			break
		}
	}
	var live *factoryStepWork
	if inFlight {
		live = &work
	}
	out.TasksDone = factoryDoneStepNumbers(factoryStepStates(item, steps, live))
	return out
}

// factoryStepJournalKnown reports whether the journal alone says something about
// the item's plan steps: a round that recorded step commits or a report with
// steps, or rule 1 holding for the newest round.
func factoryStepJournalKnown(item FactoryItem) bool {
	if factoryStepRuleOne(item) {
		return true
	}
	for _, r := range item.Rounds {
		if len(r.StepCommits) > 0 {
			return true
		}
		if r.Implementation != nil && len(r.Implementation.Steps) > 0 {
			return true
		}
		if r.Review != nil && len(r.Review.Steps) > 0 {
			return true
		}
	}
	return false
}

// factoryDoneStepNumbers is the numbers of the steps factoryStepStates calls
// done, ascending.
func factoryDoneStepNumbers(states []contract.FactoryOverviewStep) []int {
	var out []int
	for _, step := range states {
		if step.State == contract.FactoryOverviewStepDone {
			out = append(out, step.Number)
		}
	}
	sort.Ints(out)
	return out
}

// factoryWorkerProgressRoute serves GET /api/factory/items/{id}/progress.
// It is a read on an item the factory already holds; a factory API that is
// not the daemon's own has no fleet to read a checkout through and answers
// that the progress is unknown.
func (s *Server) factoryWorkerProgressRoute(api FactoryAPI) {
	s.mux.HandleFunc("GET /api/factory/items/{id}/progress", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		item, err := api.Get(id)
		if err != nil {
			factoryWriteError(w, err, id, 0)
			return
		}
		concrete, ok := api.(*factoryAPI)
		if !ok {
			writeJSON(w, http.StatusOK, contract.FactoryWorkerProgress{ItemID: id, Reason: "this factory reads no checkouts"})
			return
		}
		writeJSON(w, http.StatusOK, concrete.factoryWorkerProgress(r.Context(), item))
	})
}
