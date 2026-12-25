// internal/agent/swarm/orchestrator.go
package swarm

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"marshal/internal/agent"
	"marshal/internal/app/session"
	"marshal/internal/llm/schema"
	"marshal/internal/strutil"
)

// RegistryScope selects which tool registry view a role's runner receives.
type RegistryScope int

const (
	ScopeFull           RegistryScope = iota // implementer: full registry (sole writer)
	ScopeReadOnly                            // planner, scouts, reviewer
	ScopeTester                              // tester: read-only plus command execution
	ScopeArtifactWriter                      // read-only source + artifact-only writes (pipeline reviewers)
	// ScopeFallback narrows the implementer's file-write tools to a
	// declared allowlist (marshal.agent scope) while still letting the
	// agent run commands under the configured sandbox/policy.
	ScopeFallback
)

// RunnerFactory builds a role-specific agent.Runner. Implementations must
// return a fresh Runner per call: Runner tracks per-turn state (call
// history, loop nudge), so instances cannot be shared between concurrent
// scouts.
type RunnerFactory func(role agent.AgentRole, scope RegistryScope) (*agent.Runner, error)

// Orchestrator drives the swarm pipeline:
//
//	planner -> parallel read-only repo scouts -> [implementer -> tester]* -> reviewer
//
// sharing one TaskState blackboard. It satisfies the runtime's
// PipelineRunner interface so /swarm dispatch reuses the existing
// agent-turn plumbing.
type Orchestrator struct {
	State        *session.State
	NewRunner    RunnerFactory
	ScoutFocuses []ScoutFocus

	MaxFixRounds   int
	MaxTotalTokens int

	// savedRunner holds the original NewRunner factory when the
	// orchestrator is wrapped for a per-run override. The runtime's
	// RunSwarm restores the factory when the run ends so a leaked
	// override does not silently apply to every later run.
	savedRunner *originalRunner

	// tokensMu makes reading a token sum and publishing it one step. Scouts
	// report in parallel, and the state assigns what it is given: a scout that
	// read its sum first and published it last would put an older sum back.
	tokensMu sync.Mutex
}

func New(state *session.State, factory RunnerFactory) *Orchestrator {
	return &Orchestrator{State: state, NewRunner: factory, ScoutFocuses: DefaultScoutFocuses}
}

// SetForceClass satisfies ACP's AgentRunner. Swarm roles fix their own task
// classes, so forcing has no effect.
func (o *Orchestrator) SetForceClass(string) {}
func (o *Orchestrator) AnswerGate(string)    {}

// savedRunner stores the original NewRunner factory when the orchestrator
// is wrapped for a per-run override. The runtime's RunSwarm restores the
// factory when the run ends so a leaked override does not silently apply to
// every later run.
type originalRunner struct {
	factory RunnerFactory
}

// SetRunnerFactory replaces o.NewRunner with factory and saves the
// original for RestoreRunner. This is the low-level seam used by app.go
// to wrap the factory with a per-run resolver; the runtime's RunSwarm
// calls RestoreRunner when the run ends.
func (o *Orchestrator) SetRunnerFactory(factory RunnerFactory) {
	if o.savedRunner == nil {
		o.savedRunner = &originalRunner{factory: o.NewRunner}
	}
	o.NewRunner = factory
}

// RestoreRunner restores the original NewRunner factory saved by
// SetRunnerFactory. It is safe to call when no override is active.
func (o *Orchestrator) RestoreRunner() {
	if o.savedRunner != nil {
		o.NewRunner = o.savedRunner.factory
		o.savedRunner = nil
	}
}

func (o *Orchestrator) maxRounds() int {
	if o.MaxFixRounds < 1 {
		return 1
	}
	return o.MaxFixRounds
}

func (o *Orchestrator) newMeter() TokenMeter {
	return NewEstimateMeter()
}

func (o *Orchestrator) overBudget(meter TokenMeter) bool {
	return o.MaxTotalTokens > 0 && meter.Total() >= o.MaxTotalTokens
}

func (o *Orchestrator) Run(ctx context.Context, goal string) error {
	ts := NewTaskState(goal)
	meter := o.newMeter()

	o.State.SetSwarmProgress(session.SwarmProgress{
		Goal:   goal,
		Active: true,
		Roles: []session.SwarmRole{
			{Name: "planner", Status: session.SwarmRolePending},
			{Name: "scouts", Status: session.SwarmRolePending},
			{Name: "implementer", Status: session.SwarmRolePending},
			{Name: "tester", Status: session.SwarmRolePending},
			{Name: "reviewer", Status: session.SwarmRolePending},
		},
		TokensMax: o.MaxTotalTokens,
	})
	defer o.State.ClearSwarmProgress()

	o.announce("Swarm run started.")

	// 1. Planner (read-only): produces the shared plan.
	o.setRole(meter, "planner", session.SwarmRoleActive, "")
	planPrompt := plannerPrompt(ts)
	plannerTask, err := o.runRole(ctx, meter, agent.RolePlanner, ScopeReadOnly, planPrompt)
	if err != nil {
		o.setRole(meter, "planner", session.SwarmRoleFailed, "")
		o.announce("Swarm aborted: planner failed.")
		return err
	}
	ts.SetPlan(planLines(plannerTask.Summary))
	o.setRole(meter, "planner", session.SwarmRoleDone, "")

	// 2. Repo scouts (read-only, parallel). Runners are constructed before
	// the goroutines start so the factory is never called concurrently.
	if !o.overBudget(meter) {
		focuses := o.focuses()
		o.setRole(meter, "scouts", session.SwarmRoleActive, fmt.Sprintf("0/%d", len(focuses)))
		type scoutJob struct {
			focus        ScoutFocus
			runner       *agent.Runner
			prompt       string
			hasRealUsage *atomic.Bool
		}
		jobs := make([]scoutJob, 0, len(focuses))
		// Parallel scouts report independently, so the roster row needs a
		// running sum rather than the last reporter's figure:
		// UpdateSwarmRoleTokens assigns, and three scouts writing their own
		// spend to one row leaves it showing roughly a third of the phase.
		scoutTokens := 0
		addScoutTokens := func(n int) {
			o.tokensMu.Lock()
			defer o.tokensMu.Unlock()
			scoutTokens += n
			o.State.UpdateSwarmRoleTokens("scouts", scoutTokens)
		}
		for _, focus := range focuses {
			runner, err := o.NewRunner(agent.RoleRepoScout, ScopeReadOnly)
			if err != nil {
				o.setRole(meter, "scouts", session.SwarmRoleFailed, "")
				o.announce("Swarm aborted: could not build repo scout.")
				return err
			}
			var hasRealUsage atomic.Bool
			runner.UsageObserver = func(usage schema.TokenUsage) {
				hasRealUsage.Store(true)
				meter.Observe(agent.RoleRepoScout, usage)
				// Scouts spend real tokens too: publish them to the roster so
				// the total and the scout row reflect the parallel phase
				// instead of lagging behind an estimate computed later.
				o.publishTokens(meter)
				// The roster names this row "scouts", not the runner's
				// "repo_scout" role, so the name is spelled out rather than
				// derived: UpdateSwarmRoleTokens matches the row name exactly
				// and silently does nothing when it does not match.
				spent := usage.TotalTokens
				if spent == 0 {
					spent = usage.PromptTokens + usage.CompletionTokens
				}
				addScoutTokens(spent)
			}
			jobs = append(jobs, scoutJob{
				focus:        focus,
				runner:       runner,
				prompt:       scoutPrompt(ts, focus),
				hasRealUsage: &hasRealUsage,
			})
		}
		var wg sync.WaitGroup
		var done int32
		var scoutErrors int32
		for _, job := range jobs {
			wg.Add(1)
			go func(j scoutJob) {
				defer wg.Done()
				// One scout panicking (a provider, a tool adapter, a
				// malformed response path) must not take down the whole
				// run: convert it into a failed scout result, exactly as a
				// returned error is handled, and let the other scouts and
				// the remaining roles proceed.
				defer func() {
					if r := recover(); r != nil {
						ts.AddFinding(Finding{Agent: "repo_scout", Area: j.focus.Area, Content: fmt.Sprintf("scout failed: panic: %v", r)})
						atomic.AddInt32(&scoutErrors, 1)
						o.State.Logger().Warn("repo scout panicked; recording a failed scout result",
							"area", j.focus.Area, "panic", r)
					}
					n := atomic.AddInt32(&done, 1)
					o.setRole(meter, "scouts", session.SwarmRoleActive, fmt.Sprintf("%d/%d", n, len(jobs)))
				}()
				task, err := j.runner.RunTask(ctx, j.prompt)
				if err != nil {
					ts.AddFinding(Finding{Agent: "repo_scout", Area: j.focus.Area, Content: "scout failed: " + err.Error()})
					atomic.AddInt32(&scoutErrors, 1)
				} else {
					ts.AddFinding(Finding{Agent: "repo_scout", Area: j.focus.Area, Content: task.Summary})
					if !j.hasRealUsage.Load() {
						o.observe(meter, agent.RoleRepoScout, j.prompt, task.Summary)
						// observe attributes the estimate to the runner's role
						// name, which is not a roster row; add it to the scouts
						// row's running sum so a mixed phase (some scouts
						// reporting real usage, some estimated) still totals.
						est := EstimateText(j.prompt) + EstimateText(task.Summary)
						addScoutTokens(est)
					}
				}
			}(job)
		}
		wg.Wait()
		if int(scoutErrors) == len(jobs) && len(jobs) > 0 {
			o.State.Logger().Warn("all scout goroutines failed; proceeding with no findings",
				"scout_count", len(jobs))
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		o.setRole(meter, "scouts", session.SwarmRoleDone, fmt.Sprintf("%d/%d", len(jobs), len(jobs)))
	} else {
		o.setRole(meter, "scouts", session.SwarmRoleDone, "skipped (budget)")
	}

	// 3. Implementer/tester loop. The implementer is the only writer; the
	// tester gets the read + command registry scope.
	rounds := o.maxRounds()
	implRounds := 0
	for round := 1; round <= rounds; round++ {
		if o.overBudget(meter) {
			break
		}
		o.setRole(meter, "implementer", session.SwarmRoleActive, fmt.Sprintf("round %d/%d", round, rounds))
		implPrompt := implementerPrompt(ts)
		implTask, err := o.runRole(ctx, meter, agent.RoleImplementer, ScopeFull, implPrompt)
		if err != nil {
			o.setRole(meter, "implementer", session.SwarmRoleFailed, "")
			o.announce("Swarm aborted: implementer failed.")
			return err
		}
		implRounds++
		if o.overBudget(meter) {
			break
		}
		ts.AddPatchNote(implTask.Summary)
		o.setRole(meter, "implementer", session.SwarmRoleDone, fmt.Sprintf("round %d/%d", round, rounds))

		o.setRole(meter, "tester", session.SwarmRoleActive, fmt.Sprintf("round %d/%d", round, rounds))
		testPrompt := testerPrompt(ts)
		testTask, err := o.runRole(ctx, meter, agent.RoleTester, ScopeTester, testPrompt)
		if err != nil {
			o.setRole(meter, "tester", session.SwarmRoleFailed, "")
			if ctx.Err() != nil {
				// The run was cancelled: the tester's error is the
				// cancellation, not a test failure. Recording a synthetic
				// finding and falling through would start the reviewer with
				// a dead context and misreport the abort as a test result.
				o.announce("Swarm aborted: run cancelled during testing.")
				return ctx.Err()
			}
			ts.AddFinding(Finding{Agent: "tester", Area: "tests", Content: "tester failed: " + err.Error()})
			break
		}
		if o.overBudget(meter) {
			break
		}
		ts.AddFinding(Finding{Agent: "tester", Area: "tests", Content: testTask.Summary})
		for _, tf := range parseTestFailures(testTask.Summary) {
			ts.AddTestFailure(tf)
		}

		pass, ok := ParseVerdict(testTask.Summary)
		if pass || !ok {
			o.setRole(meter, "tester", session.SwarmRoleDone, fmt.Sprintf("round %d/%d", round, rounds))
			break
		}
		o.setRole(meter, "tester", session.SwarmRoleDone, fmt.Sprintf("round %d/%d FAIL", round, rounds))
	}

	// 4. Reviewer (read-only). A reviewer failure is reported, not fatal:
	// the implementer's work is already in the working tree. Starting it with
	// no budget left, though, would bill another role past the ceiling, so it
	// is skipped instead — the work is complete and tested by this point, so
	// the run still finishes with its summary rather than reporting a failed
	// run for a missing review. overBudget already treats a zero ceiling as
	// unlimited.
	if o.overBudget(meter) {
		o.setRole(meter, "reviewer", session.SwarmRoleDone, "skipped (budget)")
		o.announce("Swarm stopped before the reviewer: token budget exhausted.")
		if implRounds == 0 {
			// Nothing was implemented, so there is no completed work to
			// report: finishing "Swarm complete" over an empty run would
			// claim success for a task that never started.
			return fmt.Errorf("swarm token budget exhausted before any implementation round: ~%d / %d tokens used", meter.Total(), o.MaxTotalTokens)
		}
		ts.SetFinalSummary(fmt.Sprintf("Reviewer skipped: the token budget was exhausted (~%d / %d tokens used).", meter.Total(), o.MaxTotalTokens))
	} else {
		o.setRole(meter, "reviewer", session.SwarmRoleActive, "")
		reviewPrompt := reviewerPrompt(ts)
		reviewTask, err := o.runRole(ctx, meter, agent.RoleReviewer, ScopeReadOnly, reviewPrompt)
		if err != nil {
			ts.SetFinalSummary("Reviewer failed: " + err.Error())
			o.setRole(meter, "reviewer", session.SwarmRoleFailed, "")
		} else {
			ts.SetFinalSummary(reviewTask.Summary)
			o.setRole(meter, "reviewer", session.SwarmRoleDone, "")
		}
	}

	summary := ts.Render()
	if o.MaxTotalTokens > 0 {
		summary += fmt.Sprintf("\n\n_Token budget: ~%d / %d (estimated)._", meter.Total(), o.MaxTotalTokens)
	}
	o.State.AddMessage(session.RoleSystem, "Swarm complete.\n\n"+summary, session.ContentTypeMarkdown)
	o.announce("Swarm run complete.")
	return nil
}

func (o *Orchestrator) runRole(ctx context.Context, meter TokenMeter, role agent.AgentRole, scope RegistryScope, prompt string) (*agent.Task, error) {
	runner, err := o.NewRunner(role, scope)
	if err != nil {
		return nil, err
	}
	var hasRealUsage bool
	runner.UsageObserver = func(usage schema.TokenUsage) {
		hasRealUsage = true
		meter.Observe(role, usage)
		o.publishTokens(meter)
		o.State.UpdateSwarmRoleTokens(string(role), usage.PromptTokens+usage.CompletionTokens)
	}
	task, err := runner.RunTask(ctx, prompt)
	if err != nil {
		return nil, err
	}
	if !hasRealUsage {
		o.observe(meter, role, prompt, task.Summary)
	}
	return task, nil
}

// publishTokens shows the meter's total on the roster.
func (o *Orchestrator) publishTokens(meter TokenMeter) {
	o.tokensMu.Lock()
	defer o.tokensMu.Unlock()
	o.State.UpdateSwarmTokens(meter.Total(), o.MaxTotalTokens)
}

func (o *Orchestrator) observe(meter TokenMeter, role agent.AgentRole, prompt, answer string) {
	meter.Observe(role, schema.TokenUsage{
		PromptTokens:     EstimateText(prompt),
		CompletionTokens: EstimateText(answer),
	})
	o.publishTokens(meter)
	o.State.UpdateSwarmRoleTokens(string(role), EstimateText(prompt)+EstimateText(answer))
}

func (o *Orchestrator) focuses() []ScoutFocus {
	if len(o.ScoutFocuses) > 0 {
		return o.ScoutFocuses
	}
	return DefaultScoutFocuses
}

func (o *Orchestrator) announce(text string) {
	o.State.AddMessage(session.RoleSystem, text, session.ContentTypePlain)
}

// setRole updates the swarm roster and, on a role's first terminal
// transition, prints a `·` transcript event. The persistent roster panel
// that used to carry this information was deleted in the hairline-gutter
// redesign; live progress is the one-row strip, history is the
// transcript. Repeated Done updates (the tester loop reports one per
// round) announce only once.
func (o *Orchestrator) setRole(meter TokenMeter, name string, status session.SwarmRoleStatus, detail string) {
	prev := roleStatus(o.State.SwarmProgress(), name)
	o.State.UpdateSwarmRole(name, status, detail)
	if !terminalRoleStatus(status) || terminalRoleStatus(prev) {
		return
	}
	line := name + " " + string(status)
	if detail != "" {
		line += " · " + detail
	}
	if meter != nil && meter.Total() > 0 {
		line += " · ~" + strutil.CompactTokens(meter.Total()) + " tokens"
	}
	o.announce(line)
}

func terminalRoleStatus(s session.SwarmRoleStatus) bool {
	return s == session.SwarmRoleDone || s == session.SwarmRoleFailed
}

func roleStatus(p session.SwarmProgress, name string) session.SwarmRoleStatus {
	for _, r := range p.Roles {
		if r.Name == name {
			return r.Status
		}
	}
	return session.SwarmRolePending
}

// parseTestFailures extracts the TEST_FAILURES_JSON: [...] block from
// the tester's output. Returns nil on parse error or empty input.
//
// Two payload shapes are accepted, because a model reliably emits one or the
// other and a strict parser silently drops the failures of the other:
//
//	[{"test": "TestFoo", "file": "a.go", "line": 12, "message": "boom"}]
//	["TestFoo", "TestBar"]
//
// A bare string is mapped onto the structured form's test name, which is the
// field the implementer needs to run the failing test again. testerPrompt
// documents the structured shape as the contract; the string slice stays
// accepted so a terser answer is not thrown away.
func parseTestFailures(s string) []TestFailure {
	idx := strings.Index(s, "TEST_FAILURES_JSON:")
	if idx < 0 {
		return nil
	}
	rest := s[idx+len("TEST_FAILURES_JSON:"):]
	end := strings.Index(rest, "\n")
	if end < 0 {
		end = len(rest)
	}
	payload := strings.TrimSpace(rest[:end])
	if payload == "" || payload == "[]" {
		return nil
	}
	var failures []TestFailure
	if err := json.Unmarshal([]byte(payload), &failures); err == nil {
		return failures
	}
	var names []string
	if err := json.Unmarshal([]byte(payload), &names); err == nil {
		out := make([]TestFailure, 0, len(names))
		for _, name := range names {
			out = append(out, TestFailure{Test: name})
		}
		return out
	}
	return nil
}

// planLines splits the planner's final answer into trimmed non-empty lines.
func planLines(text string) []string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}
