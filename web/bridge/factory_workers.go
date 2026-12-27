package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

type factoryWorkers struct {
	fleet *Fleet
	// pictures is the picture store the host running this worker reaches. It is
	// set beside the git's when the factory's effects are wired to their store;
	// a host without one (a peer host, which P4 puts out of scope) seeds without
	// pictures, so the prompt must not name them either (pictures P2, P6).
	pictures *factoryPictureStore
	// synthesize turns a finished turn into its canonical FactoryReport. Nil
	// means the production call (host/synthesize_report on the control
	// agent); a test states the answer instead of standing up a provider.
	synthesize func(ctx context.Context, req factorySynthRequest) (factorySynthResponse, error)
	// reportBackoff is the wait before the nth synthesis retry of the same
	// finished turn (1-based). Nil uses factoryResolveReportBackoff; a test
	// sets it so a retry is proved without waiting the real backoff out.
	reportBackoff func(retry int) time.Duration
}

// resolveReportBackoff is the wait before the nth synthesis retry of one
// finished turn.
func (w *factoryWorkers) resolveReportBackoff(retry int) time.Duration {
	if w != nil && w.reportBackoff != nil {
		return w.reportBackoff(retry)
	}
	return factoryResolveReportBackoff(retry)
}

// factoryRolePhase maps a worker role to the lifecycle phase its turn's usage
// is attributed to.
func factoryRolePhase(role string) string {
	if role == "reviewer" {
		return UsagePhaseReview
	}
	return UsagePhaseImplement
}

// factoryUsageDriver is the trusted dispatch attribution for one Factory
// effect's turn: the item, the approval revision it ran under, the effect and
// the phase. A continuation keeps its effect's phase. It answers nil when the
// identity names nothing, so a test fixture with no item/effect sends no
// metadata.
func factoryUsageDriver(item FactoryItem, effect FactoryEffect, phase string) *UsageDriver {
	rev := effect.ApprovalRevision
	if rev == 0 && len(item.Approvals) > 0 {
		rev = item.Approvals[len(item.Approvals)-1].Revision
	}
	d := &UsageDriver{ItemID: item.ID, ApprovalRevision: rev, EffectID: effect.ID, Phase: phase}
	if d.ItemID == "" && d.EffectID == "" {
		return nil
	}
	return d
}

func newFactoryWorkers(fleet *Fleet) *factoryWorkers { return &factoryWorkers{fleet: fleet} }

// factoryWorkerExitCause is the stall cause a step whose prompt was lost to
// its worker's child process exiting is re-dispatched with: it names the exit
// the journal never saw before, so a repeated stall is still the same step.
const factoryWorkerExitCause = "the worker process exited before the step started"

// factoryChildExited reports whether err is a worker request a worker child
// process exit lost: the bridge's own exit errors, a failed respawn, or an
// EPIPE or ECONNRESET on the control socket (factory worker exit, R2). The
// error chain decides first, where it still reaches the syscall errno; the
// wording is the fallback, because an uncertain wrap keeps only the text.
func factoryChildExited(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET) {
		return true
	}
	text := err.Error()
	for _, marker := range []string{
		"bridge: child exited",
		"bridge: respawn:",
		"broken pipe",
		"connection reset by peer",
	} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

// factoryWorkerExitedError is what a worker effect answers when the request
// that carried its prompt failed because the worker's child process exited.
// TurnID names the turn the restored session showed, which is collected the
// way a restarted daemon collects one; it is empty when the session proved
// the prompt never ran, which is re-dispatched within the bounded stall
// budget. It is settled by the controller and never wrapped as an uncertain
// outcome.
type factoryWorkerExitedError struct {
	Err    error
	TurnID string
}

func (e *factoryWorkerExitedError) Error() string {
	return fmt.Sprintf("factory: the worker's process exited while the step was dispatched: %v", e.Err)
}

// Unwrap is the transport failure the exit produced, so errors.Is still
// reaches the syscall errno where the chain holds it.
func (e *factoryWorkerExitedError) Unwrap() error { return e.Err }

// factoryWorkerExited extracts the typed error from err's chain.
func factoryWorkerExited(err error) (*factoryWorkerExitedError, bool) {
	var exited *factoryWorkerExitedError
	if errors.As(err, &exited) {
		return exited, true
	}
	return nil, false
}

func isFactoryWorkerExited(err error) bool {
	_, ok := factoryWorkerExited(err)
	return ok
}

// lostDispatch classifies a worker request that failed, answering the error
// the controller settles in its place. A request lost because the worker's
// child process exited is settled from the restored session's turn state —
// the evidence Collect already uses — and every other failure, or one whose
// state cannot be read, is not handled here (factory worker exit, R2).
//
// Nothing new in the session — nothing running, and a stack exactly what the
// dispatcher read before the prompt — proves the prompt never ran, so the
// error re-dispatches the step. A turn the session names is journalled on the
// effect, so the controller collects it. Neither proves nothing: the caller
// keeps the failure it already had.
func (w *factoryWorkers) lostDispatch(ctx context.Context, item FactoryItem, effect FactoryEffect, worker FactoryWorker, rt *agentRuntime, before json.RawMessage, err error) (error, bool) {
	if !factoryChildExited(err) {
		return nil, false
	}
	state, terr := rt.reg.Turn(ctx, worker.SessionID)
	if terr != nil {
		// The turn state cannot be read: nothing is proven, and the caller's
		// ordinary handling stands.
		return nil, false
	}
	if state.Running != nil && state.Running.TurnID != "" {
		// A turn is running that the journal does not name: the session
		// names it, so the effect is collected from it.
		w.recordTurn(item, effect, state.Running.TurnID, factoryPreTurn(before))
		return &factoryWorkerExitedError{Err: err, TurnID: state.Running.TurnID}, true
	}
	after, serr := rt.reg.Stack(ctx, worker.SessionID, 0)
	if serr != nil {
		return nil, false
	}
	if factoryStackUnchanged(before, after) {
		// Nothing ran: the prompt never reached the agent, so the step is
		// re-dispatched within the bounded stall budget.
		return &factoryWorkerExitedError{Err: err}, true
	}
	if state.Last == nil || state.Last.TurnID == "" {
		// A stack that moved with no turn the session names proves nothing.
		return nil, false
	}
	// A turn finished after the dispatch: the session names it, so the effect
	// is collected from it.
	w.recordTurn(item, effect, state.Last.TurnID, factoryPreTurn(before))
	return &factoryWorkerExitedError{Err: err, TurnID: state.Last.TurnID}, true
}

// factoryStackUnchanged reports whether the stack after a prompt is exactly
// what the dispatcher read before it: the same last final message, the same
// node count and the same subagent children. A stack that cannot be read is
// not proven unchanged.
func factoryStackUnchanged(before, after json.RawMessage) bool {
	if len(before) == 0 || len(after) == 0 {
		return false
	}
	oldFinal, _, _ := factoryFinal(before)
	newFinal, _, _ := factoryFinal(after)
	return oldFinal == newFinal &&
		factoryStackNodes(before) == factoryStackNodes(after) &&
		len(factoryStackChildren(before)) == len(factoryStackChildren(after))
}

// factoryStallRetryLimit is how many times an effect whose model provider
// stalled its stream is re-dispatched before the turn is confirmed a worker
// failure. It is journalled on the effect (StallRetries), so the budget is
// bounded and survives a daemon restart.
const factoryStallRetryLimit = 2

// factoryStreamStalled reports the transport cause of a worker result its model
// provider's stream cut off. The worker turn's transport error reaches the
// bridge either wrapped in a factory sentinel (a synthesis refusal) or raw, as
// the agent's ACP session/prompt error ("turn failed: <err>") that wraps no
// factory sentinel, so the agent's own stall wording is what classifies it:
// silence past the idle bound, the reconnect budget, the request ceiling, or
// failTurn's interrupted response. Generic deadline text is not matched on its
// own, so an unrelated timeout is not retried as a stall.
func factoryStreamStalled(err error) (string, bool) {
	if err == nil {
		return "", false
	}
	text := err.Error()
	for _, marker := range []string{
		"no stream activity from",
		"reconnect budget of",
		"request ceiling exceeded",
		"read stream: context deadline exceeded",
		"the provider's response was interrupted before it finished",
	} {
		if strings.Contains(text, marker) {
			return text, true
		}
	}
	return "", false
}

// factoryDiskFull reports whether a worker result failed because a filesystem
// was full, and names the text that says so. A build that ran out of space
// reports "no space left on device", a report may name ENOSPC, and a
// synthesizer's reason may say "disk exhaustion" or "disk full": all of them
// are the same failure, which the worker's own temp root can answer once the
// space it needs is reclaimed (factory-worker-tmp, R4).
func factoryDiskFull(err error) (string, bool) {
	if err == nil {
		return "", false
	}
	if isEnospc(err) {
		return err.Error(), true
	}
	text := err.Error()
	lower := strings.ToLower(text)
	for _, marker := range []string{
		"no space left on device",
		"enospc",
		"disk exhaustion",
		"disk full",
	} {
		if strings.Contains(lower, marker) {
			return text, true
		}
	}
	return "", false
}

// factoryDiskFullCause is the stall cause a worker turn that failed because a
// filesystem was full is re-dispatched with. The settlement path re-dispatches
// it within the stall budget (factoryStallRetryLimit) and, past the budget,
// confirms a worker failure whose reason names the full filesystem.
const factoryDiskFullCause = "disk full: "

// resumeCheckpoint resets the worker's checkout to the checkpoint head a
// stalled turn recorded, so the retry continues from the committed work rather
// than from an uncommitted worktree. The checkout is resolved and verified
// through factoryGit.checkout, the same ownership check a checkpoint takes, and
// git runs through factoryGit.git so both the item ownership and
// --no-replace-objects are enforced here too.
func (w *factoryWorkers) resumeCheckpoint(ctx context.Context, item FactoryItem, worker FactoryWorker, effect FactoryEffect) error {
	if w == nil || w.fleet == nil || w.fleet.git == nil {
		return fmt.Errorf("factory: git unavailable")
	}
	return newFactoryGit(w.fleet).resumeCheckpoint(ctx, item, worker, effect)
}

// resumeCheckpoint is factoryWorkers.resumeCheckpoint's implementation over
// one factory git. A checkpoint that names no commit is refused, and a
// checkpoint that is not a descendant of the checkout head is refused too: a
// reset to a stale checkpoint would move the branch back off a later retry's
// commits, and the normal resume moves the branch forward to the checkpoint
// the stalled turn committed its work from.
func (g *factoryGit) resumeCheckpoint(ctx context.Context, item FactoryItem, worker FactoryWorker, effect FactoryEffect) error {
	checkpoint := strings.TrimSpace(effect.Checkpoint)
	if checkpoint == "" {
		return nil
	}
	a, _, err := g.checkout(item, worker)
	if err != nil {
		return err
	}
	dir := a.Project
	if _, err := g.git(ctx, dir, "cat-file", "-e", checkpoint+"^{commit}"); err != nil {
		return fmt.Errorf("factory: checkpoint %s is not a commit", checkpoint)
	}
	head, err := g.git(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if head == checkpoint {
		return nil
	}
	if _, err := g.git(ctx, dir, "merge-base", "--is-ancestor", head, checkpoint); err != nil {
		return fmt.Errorf("factory: checkpoint %s is not a descendant of the checkout head", checkpoint)
	}
	if _, err := g.git(ctx, dir, "reset", "--hard", checkpoint); err != nil {
		return err
	}
	return nil
}

// factoryWorkerTurnRoute is the route this worker turn runs on: the route its
// approval's provider pool admitted the turn on, as the ACP turn routing
// parameter, or nil for a turn outside a pool. The turn runs on that route
// while its session keeps the route it recorded (factory provider pools
// design).
func factoryWorkerTurnRoute(effect FactoryEffect) json.RawMessage {
	if effect.PoolRoute == nil || strings.TrimSpace(effect.PoolRoute.Model) == "" {
		return nil
	}
	if _, isAgent := factoryPoolAgentRoute(*effect.PoolRoute); isAgent {
		// An agent's session takes no model routing: the agent runs on the
		// options it was started with (provider lists L6).
		return nil
	}
	raw, err := json.Marshal(map[string]string{"model": effect.PoolRoute.Model, "thinking": effect.PoolRoute.Thinking})
	if err != nil {
		return nil
	}
	return raw
}

// providerBudgets is the host's provider budgets, or nil when no controller
// stands behind this adapter: a test double names no profile, so nothing is
// classified by a configured capacity code.
func (w *factoryWorkers) providerBudgets() map[string]FactoryProviderBudget {
	if w == nil || w.fleet == nil || w.fleet.factory == nil {
		return nil
	}
	return w.fleet.factory.factoryHostProviderBudgets()
}

// factoryProviderTurnProgressed reports whether the turn a provider refused
// did anything before the refusal: the transcript stack after the failure
// holds more nodes than the pre-turn read. A stack that cannot be read is
// treated as progressed, which is the conservative direction: the existing
// recovery handling is preserved rather than replaying a prompt that may have
// done tool work.
func factoryProviderTurnProgressed(before, after json.RawMessage, err error) bool {
	if err != nil {
		return true
	}
	count := func(raw json.RawMessage) (int, bool) {
		var tree struct {
			Nodes []json.RawMessage `json:"nodes"`
		}
		if json.Unmarshal(raw, &tree) != nil {
			return 0, false
		}
		return len(tree.Nodes), true
	}
	a, ok := count(before)
	b, ok2 := count(after)
	if !ok || !ok2 {
		return true
	}
	return b > a
}

// ErrFactoryUnsupported reports the one thing that makes an approved snapshot
// unenforceable: a runtime that cannot bind a session's child settings. The
// worker is refused before it starts rather than run under the runtime's
// global settings, which is not what was approved.
var ErrFactoryUnsupported = errors.New("factory worker settings unsupported")

// legacyFactoryWorker was the worker object a journal written before approved
// subagent settings carried. It moved into the contract with FactoryWorker,
// because its marshaller is a method of that type (contract/factory.go).
//
// factorySubagentSettingsSupported reports whether the runtime binds and
// enforces a session's child-settings snapshot. It reads the same control
// session's session/status that factoryAPI.factorySessionSubagents reads, so
// the capability costs no session of its own. An agent that does not answer the
// method, answers {}, or reports settings false cannot enforce a snapshot, and
// says so here rather than at the first child it fails to limit.
func (f *Fleet) factorySubagentSettingsSupported(ctx context.Context) bool {
	if f == nil {
		return false
	}
	raw, err := f.controlCall(ctx, "session/status", nil, true)
	if err != nil {
		return false
	}
	var status struct {
		SubagentControls *struct {
			Settings bool `json:"settings"`
		} `json:"subagentControls"`
	}
	if json.Unmarshal(raw, &status) != nil {
		return false
	}
	return status.SubagentControls != nil && status.SubagentControls.Settings
}

// factorySessionSubagents is session/new's subagentSettings payload for one
// factory worker: the approval's resolved settings, plus the pin that makes the
// model they name the only one its children may run on, and with no model named
// the session's own route that model (design D7). Every other client sends the
// settings alone, so a person's own session keeps normal child routing.
//
// The pin travels beside the settings rather than inside the approval because
// it is not a choice the approval makes: it is what being a factory worker
// means. It rides this seam because the settings already do.
type factorySessionSubagents struct {
	Enabled     bool   `json:"enabled"`
	Model       string `json:"model,omitempty"`
	Concurrency int    `json:"concurrency"`
	Pinned      bool   `json:"pinned"`
}

func pinFactorySessionSubagents(s FactorySubagentSettings) factorySessionSubagents {
	return factorySessionSubagents{
		Enabled:     s.Enabled,
		Model:       s.Model,
		Concurrency: s.Concurrency,
		Pinned:      true,
	}
}

func (f *Fleet) SpawnFactoryWorker(ctx context.Context, item FactoryItem, role, effectID string) (FactoryWorker, error) {
	return f.spawnFactoryWorkerFrom(ctx, item, role, effectID, "")
}

// SpawnFactoryWorkerFrom is SpawnFactoryWorker for a worker another daemon's
// factory runs on this host: the agent carries the home's instance identity,
// so the host's own Studio shows whose work it is (multi-host factory design
// H4, decision 4). The local factory's own workers carry none.
func (f *Fleet) SpawnFactoryWorkerFrom(ctx context.Context, item FactoryItem, role, effectID, origin string) (FactoryWorker, error) {
	return f.spawnFactoryWorkerFrom(ctx, item, role, effectID, origin)
}

func (f *Fleet) spawnFactoryWorkerFrom(ctx context.Context, item FactoryItem, role, effectID, origin string) (FactoryWorker, error) {
	if item.ID == "" || effectID == "" || (role != "implementer" && role != "reviewer") {
		return FactoryWorker{}, fmt.Errorf("factory: invalid worker identity")
	}
	if len(item.Approvals) == 0 {
		return FactoryWorker{}, fmt.Errorf("factory: missing approval")
	}
	approval := item.Approvals[len(item.Approvals)-1]
	conf := approval.Config
	if conf.Native && conf.Workspace != "" {
		return FactoryWorker{}, fmt.Errorf("factory: native and workspace cannot both be selected")
	}
	if conf.RepoID == "" || item.BaseSHA == "" {
		return FactoryWorker{}, fmt.Errorf("factory: repository and base SHA required")
	}
	ref, branch := item.BaseSHA, ""
	if role == "implementer" && factoryPROnBranch(item) {
		branch = item.Branch
		if !factoryGitBranchOwned(item) {
			return FactoryWorker{}, fmt.Errorf("factory: unsafe delivery branch")
		}
		ref = factoryPublishExpected(item)
		if len(item.Rounds) > 0 && item.Rounds[len(item.Rounds)-1].HeadSHA != "" {
			ref = item.Rounds[len(item.Rounds)-1].HeadSHA
		}
		if !factoryCommitPattern.MatchString(ref) {
			return FactoryWorker{}, fmt.Errorf("factory: missing recorded delivery commit")
		}
	}
	mode := "act"
	// Every implementer starts in Act without Auto, on any route: Act already
	// allows its work in the checkout, and Auto would add System access to the
	// whole computer.
	auto := false
	routing := conf.ImplementerRouting
	if role == "implementer" {
		// A pool that chose an agent for this spawn starts the worker on it
		// (provider lists L5).
		if pooled := factoryEffectPoolRoute(item, effectID); pooled != nil {
			if _, isAgent := factoryPoolAgentRoute(*pooled); isAgent {
				routing = factoryPoolAgentRouting(*pooled)
			}
		}
	}
	// verify is the build-and-test grant beside the starting tuple. Only a
	// reviewer carries it: running a check is ordinary review work, and without
	// the grant its only way to run one is a mode request that also grants
	// editing (design D1, D3). An implementer runs in Act and needs nothing
	// extra, so it sends no verify key at all.
	var verify *bool
	// The snapshot a worker runs under is the one its own role's approval
	// froze. The other role's snapshot is neither this worker's to run under
	// nor this worker's to change.
	subagents := approval.ImplementerSubagents
	if role == "reviewer" {
		mode = "ask"
		grant := true
		verify = &grant
		routing = factoryReviewerRouteFor(item, approval.Revision, 0, conf)
		subagents = approval.ReviewerSubagents
		if len(item.Rounds) == 0 || item.Rounds[len(item.Rounds)-1].HeadSHA == "" {
			return FactoryWorker{}, fmt.Errorf("factory: missing reviewer candidate head")
		}
		ref = item.Rounds[len(item.Rounds)-1].HeadSHA
	}
	// A worker whose approved route names an external agent runs on that agent:
	// the same check a person's own start makes runs again here, since a
	// permission can be withdrawn between approval and start (D4). Marshal's
	// subagent settings bind Marshal's own children and never reach an external
	// agent (D7), so no snapshot is bound for it.
	workerAgent, onAgent, err := factoryWorkerAgent(ctx, f, conf, role, routing)
	if err != nil {
		return FactoryWorker{}, err
	}
	// An approval that froze settings states what the worker must run under; a
	// runtime that cannot bind them is refused before any worker starts. A
	// legacy approval carries the zero value and sends nothing, which is the
	// behaviour it always had.
	var snapshot *FactorySubagentSettings
	if !onAgent && subagents != (FactorySubagentSettings{}) {
		if !f.factorySubagentSettingsSupported(ctx) {
			return FactoryWorker{}, fmt.Errorf("%w: the runtime cannot bind the approved %s subagent settings", ErrFactoryUnsupported, role)
		}
		snapshot = &subagents
	}
	// The clone a checkout is cut from must contain the commit it starts on: a
	// stacked item's base is a need's head or an integration commit, which
	// lives on a branch of its own, and a clone that fetched before that branch
	// existed cannot check it out (spec §4.2).
	if err := f.factoryFetchBase(ctx, item, ref); err != nil {
		return FactoryWorker{}, err
	}
	opts := SpawnOptions{Name: "Factory " + role + " " + item.ID, Mode: mode, Auto: &auto, Verify: verify, RepoID: conf.RepoID, Ref: ref, Routing: factoryWorkerRoute(routing, role), Subagents: snapshot, Workspace: conf.Workspace, NoSlotWait: true}
	if workerAgent != nil {
		opts.Agent = workerAgent.Agent
		opts.AgentTitle = workerAgent.Title
		opts.AgentOptions = workerAgent.Options
		opts.AgentProject = workerAgent.Project
	}
	if role == "reviewer" && conf.OCR != nil && factoryOCRModeActive(conf.OCR.Mode) {
		opts.OCRWorker = &factoryOCRWorkerBinding{
			Project: conf.ProjectRoot,
			Worker:  role + ":" + effectID,
		}
	}
	id, err := f.spawn(ctx, conf.ProjectRoot, opts, &factorySpawnTag{itemID: item.ID, role: role, effectID: effectID, native: conf.Native, branch: branch, origin: origin})
	if err != nil {
		return FactoryWorker{}, err
	}
	a, ok := f.ws.Agent(id)
	if !ok || a.SessionID == "" {
		return FactoryWorker{}, fmt.Errorf("factory: spawned worker has no saved session")
	}
	host := factoryItemHost(item)
	worker := FactoryWorker{AgentID: id, SessionID: a.SessionID, Role: role, SpawnEffectID: effectID, ApprovalRevision: approval.Revision, Subagents: subagents, Host: host, Agent: factoryRouteAgentLabel(routing)}
	if role == "implementer" {
		// A new implementer that replaces an agent's worker takes its unfinished
		// work before its first turn (provider lists L8). A failure is logged and
		// does not fail the spawn.
		f.handOverUnfinishedWork(ctx, item, worker)
	}
	return worker, nil
}

// builtOnNeeds answers what a stacked item's reviewer is told it builds on:
// each need its stack records, read through the controller's store, with its
// title, its delivery pull request and the issue and approach its last
// implementation round narrated. An item with no stack, and a fleet without a
// controller to ask, answer nothing: the reviewer then sees no section.
func (w *factoryWorkers) builtOnNeeds(item FactoryItem) []factoryBuiltOn {
	if w == nil || w.fleet == nil || w.fleet.factory == nil || item.Stack == nil || len(item.Stack.Needs) == 0 {
		return nil
	}
	view := w.fleet.factory.factoryNeedView()
	out := make([]factoryBuiltOn, 0, len(item.Stack.Needs))
	for _, need := range item.Stack.Needs {
		other, ok := factoryEdgeTarget(view, need.ItemID)
		if !ok {
			continue
		}
		out = append(out, factoryBuiltOnOf(other))
	}
	return out
}

// factoryFetchBase makes the base commit a spawn will check out visible to the
// clone it is cut from. A stacked item's base is a need's published head or an
// integration commit, and an older mirror that fetched before that branch
// existed cannot check it out (spec §4.2). Nothing is fetched when the clone
// already has the commit, or when there is no clone yet: a fresh one carries
// every branch.
func (f *Fleet) factoryFetchBase(ctx context.Context, item FactoryItem, ref string) error {
	if ref == "" || item.RepoID == "" || f.git == nil {
		return nil
	}
	repo, ok := f.ws.Repo(item.RepoID)
	if !ok {
		return nil
	}
	mirror := f.mirrorDirForSource(item.RepoID)
	if _, err := os.Stat(filepath.Join(mirror, "HEAD")); err != nil {
		return nil
	}
	// The checkout's ref is not always the item's base. A first round starts on
	// the base, which for a stacked item is a need's head or an integration
	// commit and lives on the branch the pull request targets; a later round and
	// a reviewer start on the item's own candidate head, which lives on the
	// item's branch. Fetch whichever one actually carries the commit, or the
	// candidate is looked for on the base branch and never found.
	branch := factoryPRBase(item)
	if item.Branch != "" && ref != item.BaseSHA {
		branch = item.Branch
	}
	return f.factoryFetchBranch(ctx, repo, mirror, branch, ref)
}

// factoryFetchBranch makes want visible in the mirror by fetching branch from
// the repository's origin. It takes the mirror's lock for the whole check and
// fetch, so a base fetch and a source read can never run one against the other;
// the lock is the one EnsureMirrorCapped holds.
//
// Nothing is fetched for a full commit id the mirror already holds: a commit
// cannot move, and a fresh clone carries every branch. A branch, by contrast, is
// always fetched — its head is what a source read means, and the mirror may hold
// an older one. Git's own output is never returned: a caller's refusal is the
// bridge's own words, and the cause travels beside it for the log (plan 2,
// decision 2). A want that nothing carries is reported as a plain error, and the
// caller decides whether that is a configuration refusal or a "not in the
// repository" message.
func (f *Fleet) factoryFetchBranch(ctx context.Context, repo Repo, mirror, branch, want string) error {
	if f.git == nil {
		return fmt.Errorf("factory: git is unavailable")
	}
	mu := f.git.mirrorMutex(mirror)
	mu.Lock()
	defer mu.Unlock()
	if plannerCommitPattern.MatchString(want) {
		if _, err := f.git.runCtx(ctx, mirror, Credential{}, "cat-file", "-e", want+"^{commit}"); err == nil {
			return nil
		}
	}
	if branch == "" {
		return fmt.Errorf("%s is not in the repository", want)
	}
	cred, err := f.creds.Resolve(ctx, DefaultOwnerID, repo.CredRef)
	if err != nil {
		return err
	}
	// Forced because a branch is republished after a restack, which rewinds the
	// mirror's copy as the mirror's own fetch --prune does.
	if _, err := f.git.runCtx(ctx, mirror, cred, "fetch", "origin", "+refs/heads/"+branch+":refs/heads/"+branch); err != nil {
		return fmt.Errorf("fetch %s: %w", branch, err)
	}
	if _, err := f.git.runCtx(ctx, mirror, Credential{}, "cat-file", "-e", want+"^{commit}"); err != nil {
		return fmt.Errorf("%s is not on %s", want, branch)
	}
	return nil
}

// factoryTurnAdmitTimeout bounds the wait for a freshly admitted turn to appear
// in session/turn. The agent records the turn before it runs any step, so this
// is one round trip in practice; the bound only stops a wedged agent from
// holding the dispatcher.
const factoryTurnAdmitTimeout = 2 * time.Second

// factoryPreTurn is what the dispatcher read from the stack before its prompt:
// the last assistant message it held, how many nodes the stack had, and the
// subagent children it already showed. Collecting a finished turn resolves its
// report against these, exactly as the turn's own dispatcher did (fast restart,
// R2 decision 5 and 6).
func factoryPreTurn(before json.RawMessage) *FactoryPreTurn {
	oldFinal, _, _ := factoryFinal(before)
	children := factoryStackChildren(before)
	ids := make([]int64, 0, len(children))
	for id := range children {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return &FactoryPreTurn{OldFinalID: oldFinal, StackIndex: factoryStackNodes(before), Children: ids}
}

// factoryStackNodes is how many nodes a stack holds, which session/turn reports
// as its position and a collected turn compares against.
func factoryStackNodes(raw json.RawMessage) int {
	var tree struct {
		Nodes []json.RawMessage `json:"nodes"`
	}
	if json.Unmarshal(raw, &tree) != nil {
		return 0
	}
	return len(tree.Nodes)
}

// recordTurn journals the turn this effect started and the pre-turn facts its
// dispatcher read. It is one write after admission and before the result is
// awaited: a failure leaves the turn unnamed, which is what every effect had
// before this existed, so it is logged and never fatal to the step.
func (w *factoryWorkers) recordTurn(item FactoryItem, effect FactoryEffect, turnID string, pre *FactoryPreTurn) {
	if turnID == "" || w == nil || w.fleet == nil || w.fleet.factory == nil {
		return
	}
	if err := w.fleet.factory.recordWorkerTurn(item.ID, effect.ID, turnID, pre); err != nil {
		slog.Default().Warn("webbridge: record the worker turn", "item", item.ID, "effect", effect.ID, "err", err)
	}
}

// recordCheckoutSynced journals the checkout the bridge fast-forwarded onto the
// head the journal adopted for the delivery pull request, before the
// implementer's turn is sent. The event is evidence about the checkout, not
// about the step's outcome: a write that loses its race with the item's own
// move changes nothing, so it is logged and never fails the turn.
func (w *factoryWorkers) recordCheckoutSynced(item FactoryItem, effect FactoryEffect, head string) {
	if head == "" || w == nil || w.fleet == nil || w.fleet.factory == nil || w.fleet.factory.store == nil {
		return
	}
	c := w.fleet.factory
	latest, err := c.store.Get(item.ID)
	if err != nil {
		return
	}
	_, err = c.internalUpdate(latest, "checkout_synced", func(dst *FactoryItem) error {
		if len(dst.Effects) == 0 {
			return ErrFactoryConflict
		}
		last := dst.Effects[len(dst.Effects)-1]
		if last.ID != effect.ID || last.Status != "dispatched" {
			// The step moved on while the checkout was synced: another
			// writer owns it, and there is nothing to record.
			return ErrFactoryConflict
		}
		dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "checkout_synced", EffectID: effect.ID,
			Message: "the checkout was fast-forwarded onto the adopted head " + factorySeedShortSHA(head)})
		return nil
	})
	if err != nil && !errors.Is(err, ErrFactoryConflict) {
		slog.Default().Warn("webbridge: record the synced checkout", "item", item.ID, "effect", effect.ID, "err", err)
	}
}

// factoryReviewCheckoutChangedError is the definite invalid review a reviewer's
// own turn proves when the exact worker is owned, its turn and active work are
// idle, and its checkout head is readable and off the head the review was
// dispatched for (factory stop recovery F2, R2). It unwraps to
// ErrFactoryInvalidResult, so Execute and Continue never wrap it as an
// uncertain outcome, and the controller recognises it by type and never by its
// prose.
type factoryReviewCheckoutChangedError struct {
	Expected string
	Head     string
}

func (e *factoryReviewCheckoutChangedError) Error() string {
	return "factory: reviewer checkout head changed"
}

func (e *factoryReviewCheckoutChangedError) Unwrap() error { return ErrFactoryInvalidResult }

// factoryReviewCheckoutStaleError is the reviewer checkout mismatch when the
// checkout head is readable and off the one the review was dispatched for, but
// the worker's idle state is not proven: the outcome stays uncertain and the
// recovery decision stands (factory stop recovery R2). It records the
// outcome_unconfirmed code, never the review_checkout_changed code a proved
// idle mismatch carries, because the copy must not claim a replacement the
// bridge cannot promise while the reviewer may still be running.
type factoryReviewCheckoutStaleError struct {
	Expected string
	Head     string
}

func (e *factoryReviewCheckoutStaleError) Error() string {
	return "factory: reviewer checkout head changed"
}

// factoryReviewerIdleStale reports whether the observation proves the reviewer
// between turns on a checkout head off the one the review was dispatched for:
// the runtime, the turn and the active work are known idle, and the checkout
// head is readable and differs from the effect's expected head. Any unknown
// reading is no proof.
func factoryReviewerIdleStale(obs FactoryObservation, effect FactoryEffect) bool {
	if !obs.RuntimeKnown || !obs.TurnIdle || !obs.ActiveWorkKnown || !obs.WorkIdle {
		return false
	}
	return obs.HeadSHA != "" && obs.HeadSHA != effect.ExpectedHead
}

// completeWorkerTurn finishes a worker turn from the stack it left behind: the
// delegated children it launched, the report it wrote, the checkout evidence
// and the integration proof. Execute and Collect both end here, so a step
// collected after a restart reaches exactly the outcome its own dispatcher would
// have reached (fast restart, R2 decision 6).
func (w *factoryWorkers) completeWorkerTurn(ctx context.Context, result FactoryOutcome, item FactoryItem, effect FactoryEffect, worker FactoryWorker, rt *agentRuntime, prior map[int64]bool, after json.RawMessage, oldFinal string) (FactoryOutcome, error) {
	// A turn that launched children is not finished when its own report arrives:
	// the children are the work, so until they are proven settled the report is
	// early. The effect keeps its dispatch and its candidate identity, and the
	// delegated turn beside it is what a continuation resolves.
	if delegated, waiting := w.delegatedTurnFrom(ctx, rt, worker, effect, prior, after); waiting {
		result.Delegated = delegated
		return result, nil
	}
	// The turn's report is synthesized from what the turn actually wrote, and
	// only an older control agent — or a bridge with none — falls back to the
	// JSON block workers used to serialize themselves.
	resolved, err := w.resolveTurnReport(ctx, item, effect, worker, after, oldFinal)
	if err != nil {
		return result, err
	}
	report := resolved.Report
	result.Report = &report
	result.ReportEvent = resolved.ReportEvent
	result.Worker = &worker
	if effect.Delegated != nil {
		// A continuation report answers this iteration: a synthesized report is
		// bound by the synchronous turn, and the legacy JSON fallback is read
		// for the identity it names (matching Continue).
		if !resolved.Synthesized {
			if got := factoryReportContinuationID(resolved.Turn.FinalMessage); got != effect.Delegated.ContinuationID {
				return result, fmt.Errorf("%w: continuation report names %q, want %q", ErrFactoryInvalidResult, got, effect.Delegated.ContinuationID)
			}
		}
		result.Continuation = effect.Delegated.ContinuationID
	}
	if report.Outcome == "needs_input" {
		result.Confirmed = true
		return result, nil
	}
	obs, err := w.Observe(ctx, item)
	if err != nil {
		return result, err
	}
	result.HeadSHA, result.TreeSHA, result.BaseSHA = obs.HeadSHA, obs.TreeSHA, item.BaseSHA
	if obs.HeadSHA == "" || obs.TreeSHA == "" {
		return result, fmt.Errorf("factory: checkout Git state unavailable")
	}
	if worker.Role == "reviewer" && obs.HeadSHA != effect.ExpectedHead {
		result.Report = nil
		if factoryReviewerIdleStale(obs, effect) {
			// The exact reviewer is owned and idle and its checkout stands on a
			// head other than the one the review was dispatched for: a definite
			// invalid review, not an unknown outcome (factory stop recovery
			// F2, R2). The report is discarded as evidence no one can use.
			result.FailureCode = factoryFailureReviewCheckoutChanged
			return result, &factoryReviewCheckoutChangedError{Expected: effect.ExpectedHead, Head: obs.HeadSHA}
		}
		// Without the idle proof the recovery decision stands, so the outcome
		// is the one the bridge cannot confirm — never the replacement the
		// copy for a proved stale checkout promises (factory stop recovery
		// R2, R3, D2).
		result.FailureCode = factoryFailureOutcomeUnconfirmed
		return result, &factoryReviewCheckoutStaleError{Expected: effect.ExpectedHead, Head: obs.HeadSHA}
	}
	if effect.Kind == "describe" && (effect.ExpectedHead == "" || obs.HeadSHA != effect.ExpectedHead) {
		// The describe step only rewrites the narration; a head that moved while
		// it ran is the worker editing the branch, so the report is refused as
		// an edit rather than describing a change nobody asked it to make.
		return result, fmt.Errorf("%w: describe step moved the head from %s to %s; it must not edit or commit", ErrFactoryInvalidResult, effect.ExpectedHead, obs.HeadSHA)
	}
	// A reviewer's checks write — caches, test output, a rendered screen — so the
	// checkout it finishes in is not by itself evidence that it edited the code.
	// git's own status separates the two: a tracked file a check changed and a
	// file it left behind are named in the item's history and in the review's
	// summary, and undone before the reviewer is parked (design D4).
	if worker.Role == "reviewer" {
		if err := w.reviewerCheckoutAfterReview(ctx, worker, effect, &result); err != nil {
			return result, err
		}
	}
	// A completed implementation is published as this head, so every child of
	// the worker session that owned an isolated workspace must have reached it.
	// The check reads the session's own evidence, never the worker's word
	// (design D2). A reviewer is not checked: its checkout staying clean already
	// covers its children.
	if worker.Role == "implementer" {
		if err := w.factoryDelegatedIntegration(ctx, item, worker, factoryChildSession(obs, worker.SessionID), obs.HeadSHA, result.Report); err != nil {
			return result, fmt.Errorf("%w: %v", ErrFactoryInvalidResult, err)
		}
		if effect.Kind == "implement" {
			result.StepCommits = w.factoryStepCommits(ctx, item, worker)
		}
	}
	result.Confirmed = true
	if worker.Role == "reviewer" {
		result.ChangedPaths = w.reviewChangedPaths(ctx, item, worker, effect, obs.HeadSHA)
	}
	return result, nil
}

// Collect completes a worker effect whose turn outlived the daemon that started
// it. It reads session/turn for the turn the journal names:
//
//   - still running: it waits for that turn to end, then completes the step
//     exactly as Execute would, from the stack after and the recorded PreTurn;
//   - finished: it completes the step at once, the same way;
//   - not found, or a different turn running: the step stays uncertain, as every
//     in-flight step does today.
//
// A turn that launched children settles the same way Execute's does: the effect
// keeps its dispatch and the delegated turn it returns is what a continuation
// resolves (fast restart, R2 decision 6).
func (w *factoryWorkers) Collect(ctx context.Context, item FactoryItem, effect FactoryEffect) (FactoryOutcome, error) {
	result := FactoryOutcome{EffectID: effect.ID}
	worker, ok := factoryEffectWorkerFor(item, effect)
	if !ok {
		return result, fmt.Errorf("factory: effect has no worker")
	}
	if effect.Kind != "implement" && effect.Kind != "review" && effect.Kind != "describe" {
		return result, fmt.Errorf("factory: unsupported worker effect %s", effect.Kind)
	}
	if worker.Role != factoryEffectRole(effect.Kind) {
		return result, fmt.Errorf("factory: worker role mismatch")
	}
	if effect.TurnID == "" || effect.PreTurn == nil {
		// Nothing names a turn to collect: no proof, so the step stays uncertain.
		return result, fmt.Errorf("factory: the dispatched effect names no turn")
	}
	if effect.Delegated != nil {
		// A delegated continuation is collected from its own turn when that
		// turn ran on through the restart: the continuation's identity is the
		// worker's own, and what the turn wrote answers this iteration.
		if effect.Delegated.State != factoryDelegatedDispatched && effect.Delegated.State != factoryDelegatedUncertain {
			return result, fmt.Errorf("factory: the effect is waiting on delegated work")
		}
		if effect.Delegated.WorkerID != worker.AgentID || effect.Delegated.SessionID != worker.SessionID {
			return result, fmt.Errorf("factory: continuation identity mismatch")
		}
	}
	rt, err := w.workerRuntime(item, worker)
	if err != nil {
		return result, err
	}
	state, err := rt.reg.Turn(ctx, worker.SessionID)
	if err != nil {
		return result, fmt.Errorf("factory: read the turn: %w", err)
	}
	if state.Running != nil {
		if state.Running.TurnID != effect.TurnID {
			return result, fmt.Errorf("factory: a different turn is running")
		}
		if err := w.waitForTurnEnd(ctx, rt, worker.SessionID, effect.TurnID); err != nil {
			return result, err
		}
	}
	state, err = rt.reg.Turn(ctx, worker.SessionID)
	if err != nil {
		return result, fmt.Errorf("factory: read the turn: %w", err)
	}
	if state.Running != nil || state.Last == nil || state.Last.TurnID != effect.TurnID {
		// The turn the journal names is neither running nor the one that just
		// finished: nothing proves what this step did.
		return result, fmt.Errorf("factory: the recorded turn is no longer the session's")
	}
	result.StopReason = state.Last.StopReason
	// Unlike Execute, an absent stop reason is accepted here: a collected turn
	// reads its reason from session/turn, whose last.stopReason is omitempty,
	// so the wire may legitimately carry none for a turn that ended normally.
	// A reason that is present and is not end_turn still fails the step.
	if result.StopReason != "" && result.StopReason != "end_turn" {
		if result.StopReason == "cancelled" && w.yieldRequested(item, effect) {
			// A collected turn that ended where the operator paused it is a
			// yield: the journal already holds the request, so a daemon that
			// restarted mid-yield settles it as one (R5 decision 4).
			return result, ErrFactoryYielded
		}
		return result, fmt.Errorf("%w: worker turn ended with %q", ErrFactoryWorkerFailed, result.StopReason)
	}
	after, err := rt.reg.Stack(ctx, worker.SessionID, 0)
	if err != nil {
		return result, fmt.Errorf("factory: read post-turn stack: %w", err)
	}
	prior := make(map[int64]bool, len(effect.PreTurn.Children))
	for _, id := range effect.PreTurn.Children {
		prior[id] = true
	}
	out, err := w.completeWorkerTurn(ctx, result, item, effect, worker, rt, prior, after, effect.PreTurn.OldFinalID)
	if err != nil && factoryNoNewReport(err) {
		// The turn the journal names is proven ended (it is the session's last
		// turn and nothing is running), so a collection with no new final
		// report proved the turn ended without one: a definite outcome the
		// controller settles through the bounded stall re-dispatch rather than
		// leaving the step dispatched as a collection that proved nothing.
		return out, fmt.Errorf("%w: %w", ErrFactoryTurnEndedNoReport, err)
	}
	return out, err
}

// waitForTurnEnd blocks until the turn named turnID is no longer running. The
// agent announces a turn's end, so polling session/turn is a bounded read of a
// fact that has already happened once the notification lands.
func (w *factoryWorkers) waitForTurnEnd(ctx context.Context, rt *agentRuntime, sessionID, turnID string) error {
	tick := time.NewTicker(factoryTurnCollectPoll)
	defer tick.Stop()
	for {
		state, err := rt.reg.Turn(ctx, sessionID)
		if err != nil {
			return fmt.Errorf("factory: read the turn: %w", err)
		}
		if state.Running == nil || state.Running.TurnID != turnID {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

// factoryTurnCollectPoll is how often a collected turn asks whether it is still
// running. The turn outlives a daemon restart, so this watches for minutes, not
// milliseconds; it is a var so a test can shorten it.
var factoryTurnCollectPoll = 500 * time.Millisecond

func (w *factoryWorkers) Execute(ctx context.Context, item FactoryItem, effect FactoryEffect) (result FactoryOutcome, err error) {
	result = FactoryOutcome{EffectID: effect.ID}
	dispatched := false
	defer func() {
		if err != nil && !dispatched && ctx.Err() != nil {
			// The step was cancelled before its prompt was sent, by a restart: no
			// turn exists, so the same step is sent again by the next daemon.
			result.FailureCode = ""
			if !errors.Is(err, ErrFactoryNotStarted) {
				err = fmt.Errorf("%w: %v", ErrFactoryNotStarted, err)
			}
			return
		}
		if errors.Is(err, errFrameTooLarge) {
			// The bridge refused an oversized frame before writing any of
			// it, so the prompt was never sent: the step is refused, and
			// can be retried, rather than left uncertain (design D4).
			err = fmt.Errorf("%w: %v", ErrFactoryRefused, err)
		}
		if err != nil && !errors.Is(err, ErrFactoryRefused) && !errors.Is(err, ErrFactoryNotStarted) && !errors.Is(err, ErrFactoryUncertain) && !errors.Is(err, ErrFactoryInvalidResult) && !errors.Is(err, ErrFactoryWorkerFailed) && !errors.Is(err, ErrFactoryYielded) && !isFactoryWorkerRestarted(err) && !isFactoryWorkerExited(err) && !isFactoryProviderLimited(err) && !isFactoryProviderCapacity(err) {
			if dispatched {
				err = fmt.Errorf("%w: %v", ErrFactoryUncertain, err)
			} else {
				err = fmt.Errorf("%w: %v", ErrFactoryRefused, err)
			}
		}
	}()
	if effect.Kind != "implement" && effect.Kind != "review" && effect.Kind != "describe" {
		return result, fmt.Errorf("factory: unsupported worker effect %s", effect.Kind)
	}
	if effect.Worker == nil {
		return result, fmt.Errorf("factory: effect has no worker")
	}
	worker := *effect.Worker
	if worker.Role != map[string]string{"implement": "implementer", "review": "reviewer", "describe": "implementer"}[effect.Kind] {
		return result, fmt.Errorf("factory: worker role mismatch")
	}
	a, ok := w.fleet.ws.Agent(worker.AgentID)
	if !ok || a.FactoryItemID != item.ID || a.FactoryRole != worker.Role || a.FactorySpawnEffectID != worker.SpawnEffectID || a.FactoryParked {
		return result, fmt.Errorf("factory: worker ownership or state mismatch")
	}
	rt, err := w.fleet.runtimeForAgent(worker.AgentID)
	if err != nil {
		if errors.Is(err, ErrUnknownAgent) && a.Interrupted && a.SessionID != "" && a.SessionID == worker.SessionID {
			// A restart took this worker's process and nothing has sent it a
			// turn: its agent is the item's own, interrupted, with the saved
			// session the journal names. The controller parks and resumes it.
			return result, &FactoryWorkerRestartedError{AgentID: worker.AgentID}
		}
		return result, err
	}
	if worker.SessionID == "" || worker.SessionID != w.fleet.sessionIDFor(rt) {
		return result, fmt.Errorf("factory: worker session mismatch")
	}
	if effect.Kind == "implement" && effect.DirectCIRepair != nil {
		// A direct CI repair is dispatched only onto the checkout the failure
		// was observed on, clean and at the source head. Drift is an uncertain
		// completion, which the existing recovery flow reconciles before any
		// repair prompt is sent (direct CI repair D2).
		if err := w.verifyDirectCIRepairCheckout(ctx, item, effect, worker); err != nil {
			return result, err
		}
	}
	if effect.Checkpoint != "" {
		// A retry of a stalled turn continues from the checkpoint head the
		// bridge committed its work to, so the work the stall interrupted is
		// not stranded in an uncommitted worktree.
		if err := w.resumeCheckpoint(ctx, item, worker, effect); err != nil {
			return result, err
		}
	}
	// A reviewer of a stacked item is told what its candidate is built on. The
	// needs are read through the controller's store rather than from the item
	// alone: the stack names which needs made the base, and the journal holds
	// the work each of them did. An implementer is told nothing of them.
	builtOn := []factoryBuiltOn(nil)
	if effect.Kind == "review" {
		builtOn = w.builtOnNeeds(item)
	}
	// A repair round is told which of its session's subagents have not reached
	// its branch, read from the session's own projection rather than from the
	// rejected decision's words: the decision says a report was refused, the
	// session says of what. An integrated child is only accounted for when its
	// candidate is really in the checkout, so the list reads the same ancestry
	// the rejection will read. Nothing is read on a first round, which has no
	// earlier work to account for (design D2).
	unintegrated := []FactoryRepairChild(nil)
	if effect.Kind == "implement" && factoryEffectSubagentSnapshot(item, worker).Enabled {
		checkout := ""
		if a, ok := w.fleet.ws.Agent(worker.AgentID); ok {
			checkout = a.Project
		}
		unintegrated = w.factoryRepairChildren(ctx, checkout, w.sessionChildren(ctx, rt, worker.SessionID))
	}
	describeDiff := ""
	if effect.Kind == "describe" {
		describeDiff, err = w.factoryDescribeDiff(ctx, item, worker, effect)
		if err != nil {
			return result, err
		}
	}
	// The shadow OCR pass runs after the worker's live-session checks and
	// before the review prompt is built (factory OCR D4). It is evidence only:
	// its absence, failure, busy answer or deadline never changes the review
	// prompt, the report or the decision.
	screensPrompt := ""
	if effect.Kind == "review" {
		if err := w.verifyReviewerCheckoutHead(ctx, effect, worker); err != nil {
			result.FailureCode = factoryFailureReviewCheckoutChanged
			return result, err
		}
		// Name the implementer's checkout so the throwaway sandbox can mount
		// its installed packages (B8). A failure is logged and never stops the
		// review.
		w.installReviewPackages(ctx, item, effect, worker)
		if err := w.factoryOCRShadowPass(ctx, item, effect, worker, rt); err != nil {
			return result, err
		}
		// A quick look at the round's changed pictures tells the reviewer where
		// to look (own screens V1-V8). It never fails the review.
		if look := w.screensLook(ctx, item, effect); look != nil {
			screensPrompt = factoryScreensPrompt(look)
		}
	}
	if factoryOCRPromptAssisted(item, effect) && w.fleet.factory != nil && w.fleet.factory.store != nil {
		// The assisted pass has just persisted matching evidence on the round;
		// the reviewer prompt and the synthesis both read the latest journal
		// record so they carry the same quoted evidence ids (D5). Shadow never
		// renders or adjudicates evidence, so its item stays exactly as it was.
		if latest, getErr := w.fleet.factory.store.Get(item.ID); getErr == nil {
			item = latest
		}
	}
	// An implementer's checkout is brought onto the head the journal adopted
	// for the delivery pull request before its turn is sent: a publication of
	// a checkout left behind the branch would be refused, so the checkout is
	// fast-forwarded first, and what it could not be fast-forwarded onto is
	// named in the prompt below.
	checkoutBehind, handedOver := "", ""
	if effect.Kind == "implement" && worker.Role == "implementer" {
		git := newFactoryGit(w.fleet)
		moved, err := git.syncAdoptedHead(ctx, item, worker)
		if err != nil {
			return result, err
		}
		if moved {
			if len(item.PRs) > 0 {
				w.recordCheckoutSynced(item, effect, item.PRs[len(item.PRs)-1].HeadSHA)
			}
			// Re-read the item after the checkout_synced event is journalled:
			// the prompt built below retires the refused rewind from that
			// event, so the implementer is not told to catch up a checkout
			// that already stands on the adopted head.
			if w.fleet.factory != nil && w.fleet.factory.store != nil {
				if latest, getErr := w.fleet.factory.store.Get(item.ID); getErr == nil {
					item = latest
				}
			}
		} else if remote, head, ok, serr := git.adoptedHeadBehind(ctx, item, worker); serr == nil && ok {
			// The checkout could not be fast-forwarded — it is dirty, or it
			// has commits of its own — so the implementer is told both heads
			// and catches it up itself.
			checkoutBehind = factoryCheckoutBehindSection(remote, head, item.Branch)
		}
		handedOver = git.handedOverPrompt(ctx, item, worker)
	}
	// A stored check holds only a chosen excerpt of its log and the ref naming
	// the blob with the whole log; the prompt's round-causes section hydrates
	// the newest round with checks from that blob so the worker sees the full
	// log (design D3). It comes after the last store.Get above — the re-read
	// after syncAdoptedHead moves the checkout — because that read would lose
	// the hydrated logs.
	if w.fleet.factory != nil && w.fleet.factory.store != nil {
		item = w.fleet.factory.store.HydrateCheckLogs(item)
	}
	// A review whose branch merged the target branch after the round's base is
	// told where the item's own change starts, so it does not report findings
	// in the target's own work (D5). Every other round, and a checkout git
	// cannot read, passes nothing and its prompt is unchanged.
	reviewOwnBase := ""
	if effect.Kind == "review" && effect.ExpectedBase != "" && effect.ExpectedHead != "" {
		if a, ok := w.fleet.ws.Agent(worker.AgentID); ok && a.Project != "" {
			reviewOwnBase = w.factoryReviewOwnBase(ctx, a.Project, item, effect.ExpectedBase, effect.ExpectedHead)
		}
	}
	picturesSeeded := w.pictures != nil && w.pictures.dir != ""
	// An implementer repairing for another reason is told which nits a second
	// reader thinks matter more (spec O6). A record for another review, a
	// project with the mode off, or a missing record leaves the prompt's bytes
	// unchanged.
	var raisedNits map[int]float64
	if effect.Kind == "implement" && w.fleet != nil && w.fleet.factory != nil && w.fleet.factory.store != nil && w.fleet.ws != nil {
		mode := ""
		if qc := w.fleet.ws.ProjectSettingsFor(item.ProjectRoot).QuickChecks; qc != nil {
			mode = strings.TrimSpace(qc.Nits)
		}
		raisedNits = factoryRepairRaisedNits(item, effect, w.fleet.factory.store.dir, mode)
	}
	prompt, err := buildFactoryPromptWithCheckout(item, effect, unintegrated, builtOn, factoryResumedFromYield(item, effect), describeDiff, checkoutBehind, handedOver, reviewOwnBase, picturesSeeded, raisedNits, screensPrompt)
	if err != nil {
		return result, err
	}
	before, err := rt.reg.Stack(ctx, worker.SessionID, 0)
	if err != nil {
		return result, fmt.Errorf("factory: read pre-turn stack: %w", err)
	}
	oldFinal, _, _ := factoryFinal(before)
	dispatched = true
	driver := factoryUsageDriver(item, effect, factoryRolePhase(worker.Role))
	h, err := rt.reg.StartPromptRouted(ctx, worker.SessionID, prompt, driver, factoryWorkerTurnRoute(effect))
	if err != nil {
		if lost, ok := w.lostDispatch(ctx, item, effect, worker, rt, before, err); ok {
			return result, lost
		}
		return result, err
	}
	// Name the turn and what the dispatcher read before it, in one journal
	// write after admission and before the result is awaited. A daemon that
	// restarts while this turn runs finds the effect dispatched with a turn, and
	// collects it instead of raising the recovery decision (fast restart, R2
	// decision 5).
	w.recordTurn(item, effect, h.AwaitTurnID(ctx, factoryTurnAdmitTimeout), factoryPreTurn(before))
	turn, err := h.Wait(ctx)
	result.StopReason = turn.StopReason
	if err != nil {
		if lost, ok := w.lostDispatch(ctx, item, effect, worker, rt, before, err); ok {
			// The request that carried the prompt failed because the worker's
			// child process exited: the step is settled from the restored
			// session's turn state rather than as an unknown outcome
			// (factory worker exit, R2).
			return result, lost
		}
		if ownerDrainRefusal(err) {
			// The owner's gate refused the turn before it admitted anything, so
			// nothing started: this is not an unknown outcome.
			return result, fmt.Errorf("%w: %v", ErrFactoryNotStarted, err)
		}
		if capacity := factoryProviderCapacityOf(err, w.providerBudgets()); capacity != nil {
			// The provider's profile refused the turn with one of the capacity
			// codes the operator configured for it: the route is temporarily
			// unavailable, not the provider paused. Whether the turn did
			// anything decides how it is sent again.
			after, aerr := rt.reg.Stack(ctx, worker.SessionID, 0)
			capacity.Progressed = factoryProviderTurnProgressed(before, after, aerr)
			return result, capacity
		}
		if limited := factoryResolveProviderLimit(factoryProviderLimitOf(err), item); limited != nil {
			// The agent ended the turn because its model provider refused it
			// with a limit: the turn is over, and the provider is what waits.
			return result, limited
		}
		return result, err
	}
	if turn.StopReason != "end_turn" {
		if turn.StopReason == "cancelled" && w.yieldRequested(item, effect) {
			// The operator asked this turn to pause, the journal recorded it
			// before the hold was sent, and the turn ended at the boundary it
			// was held at: this is a yield, not a failure (R5 decision 4).
			return result, ErrFactoryYielded
		}
		return result, fmt.Errorf("%w: worker turn ended with %q", ErrFactoryWorkerFailed, turn.StopReason)
	}
	after, err := rt.reg.Stack(ctx, worker.SessionID, 0)
	if err != nil {
		return result, fmt.Errorf("factory: read post-turn stack: %w", err)
	}
	return w.completeWorkerTurn(ctx, result, item, effect, worker, rt, factoryStackChildren(before), after, oldFinal)
}

// verifyReviewerCheckoutHead rejects a stale reviewer checkout before a
// review turn or OCR shadow pass runs, so the factory replaces the reviewer
// immediately instead of waiting for a whole review on the wrong commit.
// Unreadable or non-git checkouts are left to the post-turn Observe check.
func (w *factoryWorkers) verifyReviewerCheckoutHead(ctx context.Context, effect FactoryEffect, worker FactoryWorker) error {
	if effect.ExpectedHead == "" || w == nil || w.fleet == nil || w.fleet.git == nil {
		return nil
	}
	a, ok := w.fleet.ws.Agent(worker.AgentID)
	if !ok || a.Project == "" {
		return nil
	}
	checkCtx, cancel := context.WithTimeout(ctx, factoryProgressTimeout)
	defer cancel()
	out, err := w.fleet.git.runCtx(checkCtx, a.Project, Credential{}, "rev-parse", "HEAD")
	if err != nil {
		return nil
	}
	head := strings.TrimSpace(string(out))
	if head == "" || head == effect.ExpectedHead {
		return nil
	}
	return &factoryReviewCheckoutChangedError{Expected: effect.ExpectedHead, Head: head}
}

// verifyDirectCIRepairCheckout refuses a direct CI repair prompt unless the
// worker's checkout stands at the head the CI failure was observed on and is
// clean (direct CI repair D2). It reads the checkout through the same git
// observation seam the seed and restack use; anything it cannot prove — a
// missing checkout, a git error, a moved head or uncommitted changes — is an
// uncertain completion, which the existing recovery flow reconciles.
func (w *factoryWorkers) verifyDirectCIRepairCheckout(ctx context.Context, item FactoryItem, effect FactoryEffect, worker FactoryWorker) error {
	p := effect.DirectCIRepair
	if p == nil || p.SourceHead == "" {
		return fmt.Errorf("%w: direct CI repair evidence missing", ErrFactoryUncertain)
	}
	if w == nil || w.fleet == nil || w.fleet.git == nil {
		return fmt.Errorf("%w: worker checkout unavailable", ErrFactoryUncertain)
	}
	a, ok := w.fleet.ws.Agent(worker.AgentID)
	if !ok || a.Project == "" {
		return fmt.Errorf("%w: worker checkout unavailable", ErrFactoryUncertain)
	}
	checkCtx, cancel := context.WithTimeout(ctx, factoryProgressTimeout)
	defer cancel()
	out, err := w.fleet.git.runCtx(checkCtx, a.Project, Credential{}, "rev-parse", "HEAD")
	if err != nil {
		return fmt.Errorf("%w: worker checkout state: %v", ErrFactoryUncertain, err)
	}
	head := strings.TrimSpace(string(out))
	if head != p.SourceHead {
		return fmt.Errorf("%w: worker checkout head changed: the direct CI repair was observed on %s, the checkout stands at %s", ErrFactoryUncertain, p.SourceHead, head)
	}
	statusOut, err := w.fleet.git.runCtx(checkCtx, a.Project, Credential{}, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return fmt.Errorf("%w: worker checkout status: %v", ErrFactoryUncertain, err)
	}
	if strings.TrimSpace(string(statusOut)) != "" {
		return fmt.Errorf("%w: worker checkout is not clean before the direct CI repair", ErrFactoryUncertain)
	}
	return nil
}

// factoryPreviousReviewHead is the head the item's most recent complete review
// under this effect's approval read, or "" when it has none. It is the base a
// repair is measured against: the review that sent the change back. The head is
// the one the review itself read, not the round's — a restack moves the round to
// the rebased commit while the review keeps the head it saw, and the repair
// prompt names that same head. Measuring from the rebased head would count the
// restack's upstream delta as repaired, and cap a should-fix in a file the
// repair never touched (design C2).
func factoryPreviousReviewHead(item FactoryItem, effect FactoryEffect) string {
	revision := effect.ApprovalRevision
	if revision == 0 && len(item.Approvals) > 0 {
		revision = item.Approvals[len(item.Approvals)-1].Revision
	}
	for n := len(item.Rounds) - 1; n >= 0; n-- {
		r := item.Rounds[n]
		if r.Review == nil || r.Review.Outcome != "complete" || !factoryRevisionsAlike(item, r.ApprovalRevision, revision) {
			continue
		}
		if head := r.Review.HeadSHA; head != "" {
			return head
		}
		if r.HeadSHA != "" {
			return r.HeadSHA
		}
	}
	return ""
}

// factoryOCRAncestor reports whether base is an ancestor of head in the
// reviewer worker's checkout (factory OCR D6). A repair reviews from the head
// the previous complete review read only when it is an ancestor: a rebased head
// would otherwise widen OCR's merge-base diff silently. A base the checkout does
// not hold, or a git query it cannot answer, is not proven ancestry and marks
// the run unavailable rather than assuming it.
func (w *factoryWorkers) factoryOCRAncestor(ctx context.Context, project, base, head string) (bool, string) {
	if w == nil || w.fleet == nil || w.fleet.git == nil || project == "" || base == "" || head == "" {
		return false, "base_unavailable"
	}
	cctx, cancel := context.WithTimeout(ctx, factoryProgressTimeout)
	defer cancel()
	out, err := w.fleet.git.runCtx(cctx, project, Credential{}, "merge-base", base, head)
	if err != nil {
		return false, "base_unavailable"
	}
	mb := strings.TrimSpace(string(out))
	if !factoryCommitPattern.MatchString(mb) {
		return false, "base_unavailable"
	}
	if mb != base {
		return false, "not_ancestor"
	}
	return true, ""
}

// reviewChangedPaths lists the repository-relative paths a repair changed
// between the head the item's previous complete review under this approval saw
// and the head this review read. It answers nil when there is no previous
// review, and nil — with one log line — when the difference cannot be computed,
// which is also what a previous head a restack removed looks like.
//
// A nil list means "no cap": the controller records the reviewer's severities
// as given, so a diff the worker layer could not read never silently discards a
// finding. The read is `git diff --name-only` over two commits the reviewer's
// checkout already holds: it fetches nothing and writes nothing.
func (w *factoryWorkers) reviewChangedPaths(ctx context.Context, item FactoryItem, worker FactoryWorker, effect FactoryEffect, head string) []string {
	if w == nil || w.fleet == nil || w.fleet.git == nil || head == "" {
		return nil
	}
	previous := factoryPreviousReviewHead(item, effect)
	if previous == "" || previous == head {
		return nil
	}
	a, ok := w.fleet.ws.Agent(worker.AgentID)
	if !ok || a.Project == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, factoryProgressTimeout)
	defer cancel()
	// A path with non-ASCII characters would otherwise come back C-quoted
	// ("caf\303\251.go"), which never matches the finding's own path and would
	// leave that file silently uncapped.
	out, err := w.fleet.git.runCtx(ctx, a.Project, Credential{}, "-c", "core.quotePath=false", "diff", "--name-only", previous+".."+head)
	if err != nil {
		slog.Default().Warn("webbridge: factory review changed paths", "item", item.ID, "effect", effect.ID, "previous", previous, "head", head, "err", err)
		return nil
	}
	paths := make([]string, 0, 4)
	for _, line := range strings.Split(string(out), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			paths = append(paths, line)
		}
	}
	if len(paths) == 0 {
		return nil
	}
	// A merge of the target branch after the previous review puts the target's
	// own work inside previous..head; a repair is held to the paths its own
	// change touched, so the list is narrowed to the item's own change (D6).
	base := effect.ExpectedBase
	if base == "" {
		base = item.BaseSHA
	}
	if base == "" {
		return paths
	}
	own := w.factoryReviewOwnBase(ctx, a.Project, item, base, head)
	if !w.factoryMergedSince(ctx, a.Project, own, previous) {
		return paths
	}
	ownOut, err := w.fleet.git.runCtx(ctx, a.Project, Credential{}, "-c", "core.quotePath=false", "diff", "--name-only", own+".."+head)
	if err != nil {
		slog.Default().Warn("webbridge: factory review own changed paths", "item", item.ID, "effect", effect.ID, "own", own, "head", head, "err", err)
		return paths
	}
	inOwn := make(map[string]bool, 4)
	for _, line := range strings.Split(string(ownOut), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			inOwn[line] = true
		}
	}
	kept := make([]string, 0, len(paths))
	for _, p := range paths {
		if inOwn[p] {
			kept = append(kept, p)
		}
	}
	if len(kept) == 0 {
		return nil
	}
	return kept
}

// reviewerCheckoutAfterReview reads what a review's own checks left changed in
// the reviewer's checkout, resets it to the head the review read, and records
// what it found on the outcome (design D4). A reviewer's checks write — caches,
// test output, a rendered screen — so the checkout it finishes in is not
// evidence that it edited the code; git's own status is, and a tracked file it
// changed or a file it added is reported and undone before the reviewer is
// parked. A checkout the checks left as it was records nothing.
func (w *factoryWorkers) reviewerCheckoutAfterReview(ctx context.Context, worker FactoryWorker, effect FactoryEffect, result *FactoryOutcome) error {
	dirty, err := w.resetReviewerCheckout(ctx, worker, effect.ExpectedHead)
	if err != nil {
		return err
	}
	if len(dirty) == 0 {
		return nil
	}
	result.ReviewerDirtyPaths = dirty
	if result.Report != nil {
		result.Report.Summary = factoryReviewerDirtySummary(result.Report.Summary, dirty)
	}
	return nil
}

// factoryReviewerDirtySummary is the review's own summary with the line a
// modified checkout adds (design D4): the review is still its findings, and the
// line says in the same place that its checks ran on a checkout that changed.
func factoryReviewerDirtySummary(summary string, paths []string) string {
	line := "The review's checks ran on a modified checkout (" + strings.Join(paths, ", ") + "); the checkout was reset to the reviewed head."
	summary = strings.TrimSpace(summary)
	if summary == "" {
		return line
	}
	return summary + "\n\n" + line
}

// factoryPorcelainPaths reads the paths git's `status --porcelain` reports, one
// per line, dropping the index/worktree columns. A rename reports
// `old -> new`, and the new path is what the checkout carries now.
func factoryPorcelainPaths(out string) []string {
	paths := make([]string, 0, 4)
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if len(line) < 4 {
			continue
		}
		path := strings.TrimSpace(line[3:])
		if path == "" {
			continue
		}
		if i := strings.Index(path, " -> "); i >= 0 {
			path = path[i+4:]
		}
		paths = append(paths, path)
	}
	return paths
}

// resetReviewerCheckout reads what a review's checks left changed in the
// reviewer's checkout and puts the checkout back at the head the review read
// (design D4). It answers the paths it found — empty for a checkout the checks
// left as it was — and nothing at all is judged here: a check that wrote a
// build directory the repository ignores changed nothing git reports, so neither
// the reset nor the report touches it.
//
// The reset is git's own: a hard reset to the reviewed head restores every
// tracked file, and a clean removes the untracked files and directories. Ignored
// paths are left alone, which is what makes an ignored build directory survive.
func (w *factoryWorkers) resetReviewerCheckout(ctx context.Context, worker FactoryWorker, head string) ([]string, error) {
	if w == nil || w.fleet == nil || w.fleet.git == nil || head == "" {
		return nil, nil
	}
	a, ok := w.fleet.ws.Agent(worker.AgentID)
	if !ok || a.Project == "" {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, factoryProgressTimeout)
	defer cancel()
	// A path with non-ASCII characters would otherwise come back C-quoted
	// ("caf\303\251.go"), which names nothing a person could look for.
	out, err := w.fleet.git.runCtx(ctx, a.Project, Credential{}, "-c", "core.quotePath=false", "status", "--porcelain")
	if err != nil {
		return nil, fmt.Errorf("factory: reviewer checkout status: %w", err)
	}
	paths := factoryPorcelainPaths(string(out))
	if len(paths) == 0 {
		return nil, nil
	}
	if _, err := w.fleet.git.runCtx(ctx, a.Project, Credential{}, "reset", "--hard", head); err != nil {
		return paths, fmt.Errorf("factory: reset reviewer checkout: %w", err)
	}
	if _, err := w.fleet.git.runCtx(ctx, a.Project, Credential{}, "clean", "-fd"); err != nil {
		return paths, fmt.Errorf("factory: clean reviewer checkout: %w", err)
	}
	return paths, nil
}

func factoryFinal(raw json.RawMessage) (id, message string, hasMessage bool) {
	var tree struct {
		Nodes []struct {
			ID, Kind string
			Message  *struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"nodes"`
	}
	if json.Unmarshal(raw, &tree) != nil {
		return "", "", false
	}
	for i := len(tree.Nodes) - 1; i >= 0; i-- {
		if tree.Nodes[i].Kind == "final" {
			if tree.Nodes[i].Message == nil {
				return tree.Nodes[i].ID, "", false
			}
			return tree.Nodes[i].ID, tree.Nodes[i].Message.Content, true
		}
	}
	return "", "", false
}

// EndWork.Items is omitempty in the existing ACP wire contract: {} is a
// successful empty snapshot. A present items field must be an array; null or
// an unrelated object cannot establish idleness.
func decodeFactoryWork(raw json.RawMessage) (known, idle bool) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return false, false
	}
	if len(fields) == 0 {
		return true, true
	}
	items, ok := fields["items"]
	if !ok || len(fields) != 1 {
		return false, false
	}
	items = []byte(strings.TrimSpace(string(items)))
	if len(items) == 0 || items[0] != '[' {
		return false, false
	}
	var entries []json.RawMessage
	if json.Unmarshal(items, &entries) != nil {
		return false, false
	}
	return true, len(entries) == 0
}

// factoryStackChildren names the children a session/stack snapshot shows: the
// subagent a tool row started, and the subagent a completion closed. It is how a
// dispatched turn's own children are told from the work an earlier turn left,
// because the pre-turn stack already shows every child the session had.
func factoryStackChildren(raw json.RawMessage) map[int64]bool {
	var tree struct {
		Nodes []struct {
			Tool *struct {
				SubagentID int64 `json:"subagentId"`
			} `json:"tool"`
			Completion *struct {
				SubagentID int64 `json:"subagentId"`
			} `json:"completion"`
		} `json:"nodes"`
	}
	out := make(map[int64]bool)
	if json.Unmarshal(raw, &tree) != nil {
		return out
	}
	for _, n := range tree.Nodes {
		if n.Tool != nil && n.Tool.SubagentID > 0 {
			out[n.Tool.SubagentID] = true
		}
		if n.Completion != nil && n.Completion.SubagentID > 0 {
			out[n.Completion.SubagentID] = true
		}
	}
	return out
}

// factoryStackTurn names the newest turn a session/stack snapshot shows, which
// after a prompt answer is the turn that just ran.
func factoryStackTurn(raw json.RawMessage) string {
	var tree struct {
		Roots []string `json:"roots"`
	}
	if json.Unmarshal(raw, &tree) != nil || len(tree.Roots) == 0 {
		return ""
	}
	return tree.Roots[len(tree.Roots)-1]
}

// factoryChildTerminal reports whether a child state the session's projection
// names is finished. done and failed are terminal; running is not, and a state
// the projection does not name is not terminal either, so it counts as unknown
// work rather than finished work.
func factoryChildTerminal(status string) bool {
	return status == "done" || status == "failed"
}

// factoryChildProjection decodes one worker session's session/status answer into
// its children. Known is false for an agent that does not project its children
// at all: it advertises no observation control, or answers a shape this cannot
// read. A status the session sends without that control is not a claim that the
// session has no children, so it is never read as a settled empty set.
//
// A child whose id is not a positive number, or one a second entry claims, is an
// ambiguous identity: the projection then cannot say which child is which, so it
// names none of them. A malformed workspace object is the same: the answer
// cannot be read, so the whole projection is unknown rather than partly read.
func factoryChildProjection(raw json.RawMessage) ([]FactoryChild, bool) {
	// The workspace is the agent's SubagentWorkspace. web/ is
	// standard-library-only and cannot import it, so its field names are
	// mirrored here; a field this forgets is empty, never wrong.
	type workspace struct {
		TaskKey      string `json:"taskKey"`
		Mode         string `json:"mode"`
		Branch       string `json:"branch"`
		CandidateSHA string `json:"candidateSha"`
		TargetBranch string `json:"targetBranch"`
		Integration  string `json:"integration"`
		Reason       string `json:"reason"`
	}
	var status struct {
		SubagentControls *struct {
			Observe bool `json:"observe"`
		} `json:"subagentControls"`
		Subagents []struct {
			ID        int64      `json:"id"`
			Label     string     `json:"label"`
			Status    string     `json:"status"`
			Workspace *workspace `json:"workspace"`
		} `json:"subagents"`
	}
	if json.Unmarshal(raw, &status) != nil || status.SubagentControls == nil || !status.SubagentControls.Observe {
		return nil, false
	}
	seen := make(map[int64]bool, len(status.Subagents))
	out := make([]FactoryChild, 0, len(status.Subagents))
	for _, s := range status.Subagents {
		if s.ID <= 0 || seen[s.ID] {
			return nil, false
		}
		seen[s.ID] = true
		child := FactoryChild{ID: s.ID, Label: s.Label, Status: s.Status, Terminal: factoryChildTerminal(s.Status)}
		// A child without a workspace object keeps empty workspace fields: it
		// owns no isolated worktree, or its agent never recorded one.
		if w := s.Workspace; w != nil {
			child.TaskKey, child.Mode, child.Branch = w.TaskKey, w.Mode, w.Branch
			child.Candidate, child.TargetBranch = w.CandidateSHA, w.TargetBranch
			child.Integration, child.Reason = w.Integration, w.Reason
		}
		out = append(out, child)
	}
	return out, true
}

// sessionChildren reads one worker session's child projection from that session's
// own status. A session the bridge cannot ask, or one that does not project its
// children, contributes an unknown projection: nothing in it counts as settled.
func (w *factoryWorkers) sessionChildren(ctx context.Context, rt *agentRuntime, sessionID string) FactoryChildSession {
	out := FactoryChildSession{SessionID: sessionID}
	if rt == nil || rt.child == nil || sessionID == "" {
		return out
	}
	raw, err := rt.child.Request(ctx, "session/status", map[string]any{"sessionId": sessionID})
	if err != nil {
		return out
	}
	children, known := factoryChildProjection(raw)
	if !known {
		return out
	}
	out.Known = true
	for _, child := range children {
		child.SessionID = sessionID
		out.Children = append(out.Children, child)
	}
	return out
}

// factoryParentTurn names the turn a delegated turn belongs to. The post-turn
// stack's newest root is the turn that just ran, which is an identity the bridge
// already holds; a stack that names no turn falls back to the effect's own
// identity and the dispatch time rather than to a request the bridge would
// otherwise not make.
func factoryParentTurn(after json.RawMessage, effectID string) string {
	if turn := factoryStackTurn(after); turn != "" {
		return turn
	}
	return effectID + "@" + time.Now().UTC().Format(time.RFC3339Nano)
}

// delegatedTurn decides whether a dispatched turn is finished. A turn that
// launched children owns their work: until each one is proven settled by the
// worker session's own projection, the report the turn wrote is early and the
// turn waits. Children the pre-turn stack already showed belong to an earlier
// turn and are never this turn's, and a turn that launched no child has nothing
// to wait for, so it keeps the normal path.
//
// The effect and its candidate identity are untouched: the caller persists the
// returned turn beside them instead of completing the effect.
func (w *factoryWorkers) delegatedTurn(ctx context.Context, rt *agentRuntime, worker FactoryWorker, effect FactoryEffect, before, after json.RawMessage) (*FactoryDelegatedTurn, bool) {
	return w.delegatedTurnFrom(ctx, rt, worker, effect, factoryStackChildren(before), after)
}

// delegatedTurnFrom is delegatedTurn for a caller that already knows which
// children the pre-turn stack showed — a collected turn reads them from the
// journal's PreTurn instead of from a stack it no longer holds.
func (w *factoryWorkers) delegatedTurnFrom(ctx context.Context, rt *agentRuntime, worker FactoryWorker, effect FactoryEffect, prior map[int64]bool, after json.RawMessage) (*FactoryDelegatedTurn, bool) {
	children := w.sessionChildren(ctx, rt, worker.SessionID)
	launched := make(map[int64]bool)
	for id := range factoryStackChildren(after) {
		if !prior[id] {
			launched[id] = true
		}
	}
	for _, child := range children.Children {
		if !prior[child.ID] {
			launched[child.ID] = true
		}
	}
	if len(launched) == 0 {
		return nil, false
	}
	// A child the projection does not name, a state it does not name as
	// finished, and a projection the bridge could not read are all unknown, and
	// unknown work never counts as settled.
	terminal := make(map[int64]bool, len(children.Children))
	for _, child := range children.Children {
		terminal[child.ID] = child.Terminal
	}
	settled := children.Known
	ids := make([]int64, 0, len(launched))
	for id := range launched {
		ids = append(ids, id)
		if finished, ok := terminal[id]; !ok || !finished {
			settled = false
		}
	}
	if settled {
		return nil, false
	}
	sort.Slice(ids, func(a, b int) bool { return ids[a] < ids[b] })
	return &FactoryDelegatedTurn{
		EffectID:     effect.ID,
		WorkerID:     worker.AgentID,
		SessionID:    worker.SessionID,
		ParentTurnID: factoryParentTurn(after, effect.ID),
		ChildIDs:     ids,
		State:        factoryDelegatedWaiting,
	}, true
}

// factoryEffectRole is the worker role an effect kind belongs to.
func factoryEffectRole(kind string) string {
	switch kind {
	case "implement", "describe":
		return "implementer"
	case "review":
		return "reviewer"
	}
	return ""
}

// factoryDescribeDiffLimit bounds the diff text a describe prompt carries:
// the full diffstat is always kept, the diff itself is cut at a file boundary
// past this many bytes, and the files left out are named (design D2).
const factoryDescribeDiffLimit = 200 << 10

// factoryDescribeLeftOutCap bounds how many left-out paths the prompt names.
const factoryDescribeLeftOutCap = 100

// factoryDescribeDiff reads the diff the branch carries against the item's
// base, which the describe step is shown so its narration describes the whole
// change rather than its last round (design D7).
func (w *factoryWorkers) factoryDescribeDiff(ctx context.Context, item FactoryItem, worker FactoryWorker, effect FactoryEffect) (string, error) {
	if w == nil || w.fleet == nil || w.fleet.git == nil {
		return "", fmt.Errorf("%w: git is unavailable for the description", ErrFactoryRefused)
	}
	a, ok := w.fleet.ws.Agent(worker.AgentID)
	if !ok || a.Project == "" {
		return "", fmt.Errorf("%w: describe checkout unavailable", ErrFactoryRefused)
	}
	// The round's base is the base the round, and therefore the description,
	// must be measured against: after an update or a conflict-repair round the
	// round stands on the target commit merged into the branch while the
	// item's planned base stays put. The effect carries that base first, as
	// the synthesizer and the review range read it.
	base := effect.ExpectedBase
	if base == "" {
		base = item.BaseSHA
	}
	head := effect.ExpectedHead
	if head == "" {
		head = "HEAD"
	}
	if base == "" {
		return "", fmt.Errorf("%w: describe base unavailable", ErrFactoryRefused)
	}
	ctx, cancel := context.WithTimeout(ctx, factoryProgressTimeout)
	defer cancel()
	base = w.factoryReviewOwnBase(ctx, a.Project, item, base, head)
	stat, serr := w.fleet.git.runCtx(ctx, a.Project, Credential{}, "diff", "--stat=200", base+".."+head)
	if serr != nil {
		return "", fmt.Errorf("%w: describe diffstat: %v", ErrFactoryUncertain, serr)
	}
	raw, err := w.fleet.git.runCtx(ctx, a.Project, Credential{}, "diff", base+".."+head)
	if err != nil {
		return "", fmt.Errorf("%w: describe diff: %v", ErrFactoryUncertain, err)
	}
	return factoryDescribeBoundedDiff(string(stat), raw, base, head), nil
}

// factoryReviewOwnBase is the commit the item's own change is read from in dir
// (D1): base, moved past any target work the branch has merged. It answers base
// when nothing was merged or git cannot say.
func (w *factoryWorkers) factoryReviewOwnBase(ctx context.Context, dir string, item FactoryItem, base, head string) string {
	// A branch that merged its target during the round stands behind the
	// merge, so the round's base measures the target's own work too: the
	// pull request's base moves the diff to their merge base when that is
	// newer (design D1).
	prBase := ""
	if len(item.PRs) > 0 {
		prBase = item.PRs[len(item.PRs)-1].BaseSHA
	}
	return w.factoryDescribeBase(ctx, dir, base, prBase, head)
}

// factoryMergedSince reports whether own, an own base, is newer than the
// previously reviewed head: the target was merged after that review. It answers
// false when own is previous or its ancestor, when either is empty, or when git
// cannot say.
func (w *factoryWorkers) factoryMergedSince(ctx context.Context, dir, own, previous string) bool {
	if own == "" || previous == "" || w == nil || w.fleet == nil || w.fleet.git == nil {
		return false
	}
	cctx, cancel := context.WithTimeout(ctx, factoryProgressTimeout)
	defer cancel()
	out, err := w.fleet.git.runCtx(cctx, dir, Credential{}, "merge-base", own, previous)
	if err != nil {
		return false
	}
	mb := strings.TrimSpace(string(out))
	return mb != "" && mb != own
}

// factoryDescribeBase is the base the describe step's diff is measured from.
// When the branch has since merged its target, the round's base sits behind
// the merge and the diff would carry the target's own work; the base then
// moves to the merge base of the pull request's base and the head when that
// merge base is newer than the round's base (design D1). A pull request base
// that is empty, the round's base itself or missing from this checkout
// leaves the round's base in place.
func (w *factoryWorkers) factoryDescribeBase(ctx context.Context, dir, base, prBase, head string) string {
	if prBase == "" || prBase == base || w == nil || w.fleet == nil || w.fleet.git == nil {
		return base
	}
	out, err := w.fleet.git.runCtx(ctx, dir, Credential{}, "merge-base", prBase, head)
	if err != nil {
		return base
	}
	mb := strings.TrimSpace(string(out))
	if mb == "" {
		return base
	}
	if _, err := w.fleet.git.runCtx(ctx, dir, Credential{}, "merge-base", "--is-ancestor", base, mb); err != nil {
		return base
	}
	return mb
}

// factoryDescribeBoundedDiff composes the describe prompt's diff text: the
// full diffstat first, then the whole diff of every file that fits within
// factoryDescribeDiffLimit, skipping a file that does not fit and going on to
// later, smaller ones. When any file was left out, the text ends naming them
// and the command that reads them in the worker's checkout (design D2).
func factoryDescribeBoundedDiff(stat string, raw []byte, base, head string) string {
	var b strings.Builder
	b.WriteString(stat)
	if stat != "" && !strings.HasSuffix(stat, "\n") {
		b.WriteString("\n")
	}
	total := 0
	var leftOut []string
	for _, file := range factoryDescribeDiffFiles(string(raw)) {
		if total+len(file.text) > factoryDescribeDiffLimit {
			leftOut = append(leftOut, file.path)
			continue
		}
		b.WriteString(file.text)
		total += len(file.text)
	}
	if len(leftOut) > 0 {
		fmt.Fprintf(&b, "%d files are not shown here because the change is large. Read them in the checkout with git diff %s..%s -- <path>:\n", len(leftOut), base, head)
		if len(leftOut) > factoryDescribeLeftOutCap {
			leftOut = leftOut[:factoryDescribeLeftOutCap]
		}
		for _, path := range leftOut {
			b.WriteString(path + "\n")
		}
	}
	return b.String()
}

// factoryDescribeDiffFile is one file's whole diff, split off at its header.
type factoryDescribeDiffFile struct {
	path string
	text string
}

// factoryDescribeDiffFiles splits a unified diff at the `diff --git ` lines
// that begin each file's section, answering each file's whole diff and its
// path. A diff that carries no such line is one chunk with no path. Each
// section is sliced out of raw once, so the split is linear in the diff's
// size and the describe step's time budget does not grow with it.
func factoryDescribeDiffFiles(raw string) []factoryDescribeDiffFile {
	if raw == "" {
		return nil
	}
	var files []factoryDescribeDiffFile
	sectionStart := -1
	path := ""
	for i := 0; i < len(raw); {
		next := len(raw)
		if j := strings.IndexByte(raw[i:], '\n'); j >= 0 {
			next = i + j + 1
		}
		line := raw[i:next]
		if strings.HasPrefix(line, "diff --git ") {
			if sectionStart >= 0 {
				files = append(files, factoryDescribeDiffFile{path: path, text: raw[sectionStart:i]})
			}
			sectionStart = i
			path = factoryDescribeDiffPath(line)
		}
		i = next
	}
	if sectionStart >= 0 {
		files = append(files, factoryDescribeDiffFile{path: path, text: raw[sectionStart:]})
	}
	if len(files) == 0 {
		return []factoryDescribeDiffFile{{text: raw}}
	}
	return files
}

// factoryDescribeDiffPath is the path a `diff --git` header names: the
// target side of the pair, so a renamed file is read under its new name.
func factoryDescribeDiffPath(header string) string {
	rest := strings.TrimSpace(strings.TrimPrefix(header, "diff --git "))
	if i := strings.LastIndex(rest, " b/"); i >= 0 {
		return rest[i+3:]
	}
	return rest
}

// factoryItemWorker is one recorded worker by its agent identity.
func factoryItemWorker(i FactoryItem, agentID string) (FactoryWorker, bool) {
	for _, w := range i.Workers {
		if w.AgentID == agentID {
			return w, true
		}
	}
	return FactoryWorker{}, false
}

// workerRuntime resolves the live runtime that runs one effect's own worker,
// under the ownership checks every worker call makes. A parked, replaced or
// foreign worker is not this item's to prompt.
func (w *factoryWorkers) workerRuntime(item FactoryItem, worker FactoryWorker) (*agentRuntime, error) {
	if w == nil || w.fleet == nil {
		return nil, fmt.Errorf("%w: factory runtime unavailable", ErrFactoryRefused)
	}
	a, ok := w.fleet.ws.Agent(worker.AgentID)
	if !ok || a.FactoryItemID != item.ID || a.FactoryRole != worker.Role || a.FactorySpawnEffectID != worker.SpawnEffectID || a.FactoryParked {
		return nil, fmt.Errorf("factory: worker ownership or state mismatch")
	}
	rt, err := w.fleet.runtimeForAgent(worker.AgentID)
	if err != nil {
		return nil, err
	}
	if worker.SessionID == "" || worker.SessionID != w.fleet.sessionIDFor(rt) {
		return nil, fmt.Errorf("factory: worker session mismatch")
	}
	return rt, nil
}

// factoryDelegatedChildList renders the children a continuation reports on, in
// the order the delegated turn recorded them, so the same settled set always
// produces the same prompt.
func factoryDelegatedChildList(d FactoryDelegatedTurn, projection FactoryChildSession) []FactoryChild {
	byID := make(map[int64]FactoryChild, len(projection.Children))
	for _, child := range projection.Children {
		byID[child.ID] = child
	}
	out := make([]FactoryChild, 0, len(d.ChildIDs))
	for _, id := range d.ChildIDs {
		child, ok := byID[id]
		if !ok {
			child = FactoryChild{SessionID: d.SessionID, ID: id, Status: "unknown"}
		}
		out = append(out, child)
	}
	return out
}

// BuildFactoryContinuationPrompt asks a worker for the report its first turn
// wrote too early. The continuation is a second turn of the same effect: it
// names the iteration and the children that settled since, and it asks for a
// fresh report for the original operation and candidate, so the earlier final
// message can never be read as this turn's result. The implementer branch
// carries factoryImplementerVisualPrompt too: a continuation is a second turn
// of the same effect, and it can still edit a Studio screen (L1).
func BuildFactoryContinuationPrompt(item FactoryItem, effect FactoryEffect, delegated FactoryDelegatedTurn, children []FactoryChild) (string, error) {
	if effect.ID == "" || (effect.Kind != "implement" && effect.Kind != "review" && effect.Kind != "describe") {
		return "", fmt.Errorf("factory: unsupported continuation effect")
	}
	if delegated.ContinuationID == "" || delegated.EffectID != effect.ID {
		return "", fmt.Errorf("factory: continuation identity mismatch")
	}
	if len(item.Approvals) == 0 {
		return "", fmt.Errorf("factory: missing approval")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Factory operation ID: %s\nContinuation ID: %s\n", effect.ID, delegated.ContinuationID)
	fmt.Fprintf(&b, "Task: %s\n", item.Title)
	b.WriteString("The child work this turn started has finished. Read each child's report, incorporate what it established, and do not repeat work a child already completed.\n")
	for _, child := range children {
		label := child.Label
		if label == "" {
			label = "child"
		}
		fmt.Fprintf(&b, "Child %d (%s): %s\n", child.ID, label, child.Status)
	}
	b.WriteString("Assess every child that failed or was stopped: state what it did not finish and what that means for this work.\n")
	if effect.Kind == "review" {
		fmt.Fprintf(&b, "Review base SHA: %s\nCandidate head SHA: %s\n", effect.ExpectedBase, effect.ExpectedHead)
		b.WriteString(factoryReviewerVerifyPrompt)
		b.WriteString(factoryReviewerVisualPrompt)
	} else if effect.Kind == "describe" {
		b.WriteString("Make no commits and change no files; describe the whole change only.\n")
	} else {
		b.WriteString("Stay inside the approved scope; do not push or merge.\n")
		b.WriteString(factoryImplementerVisualPrompt)
	}
	fmt.Fprintf(&b, "Write a fresh plain-markdown report for the original operation %s and the same candidate, incorporating what the children established; no JSON block is required. The report written before the children settled is not this result.\n", effect.ID)
	b.WriteString(factoryReportFieldsPrompt(effect.Kind))
	return b.String(), nil
}

// factoryReportContinuationID reads the continuation identity a report names.
// An empty result is a report that does not say which iteration it answers,
// which is never evidence for a continuation.
func factoryReportContinuationID(message string) string {
	block, ok := factoryReportBlock(message)
	if !ok {
		return ""
	}
	var wire struct {
		ContinuationID string `json:"continuationId"`
	}
	if json.Unmarshal([]byte(block), &wire) != nil {
		return ""
	}
	return wire.ContinuationID
}

// Continue runs the one continuation a delegated turn takes once its children
// settle. It is a second turn of the same effect, never a new effect: the
// prompt asks for a fresh report for the original operation and candidate, and
// the result is bound to the continuation identity that asked for it.
func (f *factoryEffects) Continue(ctx context.Context, item FactoryItem, effect FactoryEffect) (FactoryOutcome, error) {
	if f == nil {
		return FactoryOutcome{EffectID: effect.ID}, fmt.Errorf("%w: fleet unavailable", ErrFactoryRefused)
	}
	host, err := f.hostForWorker(item, effect.Worker)
	if err != nil {
		return FactoryOutcome{EffectID: effect.ID}, err
	}
	return host.ContinueTurn(withFactoryEffect(ctx, effect.ID), item, effect)
}

// ObserveChildren reads one delegated turn's session projection. It costs one
// session/status call and no checkout work: a tick that asks only whether the
// children settled does not need the rest of an observation.
func (f *factoryEffects) ObserveChildren(ctx context.Context, item FactoryItem, delegated FactoryDelegatedTurn) (FactoryChildSession, error) {
	if f == nil {
		return FactoryChildSession{SessionID: delegated.SessionID}, fmt.Errorf("%w: fleet unavailable", ErrFactoryRefused)
	}
	var host factoryHost
	var err error
	if worker, ok := factoryItemWorker(item, delegated.WorkerID); ok {
		host, err = f.hostForWorker(item, &worker)
	} else {
		host, err = f.hostForItem(item)
	}
	if err != nil {
		return FactoryChildSession{SessionID: delegated.SessionID}, err
	}
	return host.ObserveChildren(ctx, item, delegated)
}

// CancelChildren stops the children one delegated turn owns.
func (f *factoryEffects) CancelChildren(ctx context.Context, item FactoryItem) error {
	if f == nil {
		return fmt.Errorf("%w: fleet unavailable", ErrFactoryRefused)
	}
	host, err := f.hostForItem(item)
	if err != nil {
		return err
	}
	return host.CancelChildren(ctx, item)
}

// ContinuationEvidence reads what the worker session's own transcript proves
// about a delegated continuation.
func (f *factoryEffects) ContinuationEvidence(ctx context.Context, item FactoryItem, effect FactoryEffect) (factoryContinuationEvidence, error) {
	if f == nil {
		return factoryContinuationEvidence{}, fmt.Errorf("%w: fleet unavailable", ErrFactoryRefused)
	}
	host, err := f.hostForWorker(item, effect.Worker)
	if err != nil {
		return factoryContinuationEvidence{}, err
	}
	return host.ContinuationEvidence(withFactoryEffect(ctx, effect.ID), item, effect)
}

// Continue is the worker-turn half of a continuation. Nothing is sent until the
// continuation's children are proven settled again. The reply is bound to this
// iteration by the prompt the bridge sent: the turn is synchronous, its final
// message is newer than the pre-turn one, and the identity is stamped on the
// result — so the turn that wrote the early report can never answer for the
// continuation. Only the legacy JSON fallback — an older control agent — is
// still read for the identity it names.
func (w *factoryWorkers) Continue(ctx context.Context, item FactoryItem, effect FactoryEffect) (result FactoryOutcome, err error) {
	result = FactoryOutcome{EffectID: effect.ID}
	dispatched := false
	defer func() {
		if err != nil && !dispatched && ctx.Err() != nil {
			// The step was cancelled before its prompt was sent, by a restart: no
			// turn exists, so the same step is sent again by the next daemon.
			result.FailureCode = ""
			if !errors.Is(err, ErrFactoryNotStarted) {
				err = fmt.Errorf("%w: %v", ErrFactoryNotStarted, err)
			}
			return
		}
		if errors.Is(err, errFrameTooLarge) {
			// The bridge refused an oversized frame before writing any of
			// it, so the prompt was never sent: the step is refused, and
			// can be retried, rather than left uncertain (design D4).
			err = fmt.Errorf("%w: %v", ErrFactoryRefused, err)
		}
		if err != nil && !errors.Is(err, ErrFactoryRefused) && !errors.Is(err, ErrFactoryNotStarted) && !errors.Is(err, ErrFactoryUncertain) && !errors.Is(err, ErrFactoryInvalidResult) && !errors.Is(err, ErrFactoryWorkerFailed) && !errors.Is(err, ErrFactoryYielded) && !isFactoryProviderLimited(err) && !isFactoryProviderCapacity(err) {
			if dispatched {
				err = fmt.Errorf("%w: %v", ErrFactoryUncertain, err)
			} else {
				err = fmt.Errorf("%w: %v", ErrFactoryRefused, err)
			}
		}
	}()
	d := effect.Delegated
	if d == nil || d.ContinuationID == "" {
		return result, fmt.Errorf("factory: no continuation to run")
	}
	if effect.Worker == nil {
		return result, fmt.Errorf("factory: effect has no worker")
	}
	worker := *effect.Worker
	if worker.Role != factoryEffectRole(effect.Kind) || worker.Role == "" {
		return result, fmt.Errorf("factory: worker role mismatch")
	}
	if d.EffectID != effect.ID || d.WorkerID != worker.AgentID || d.SessionID != worker.SessionID {
		return result, fmt.Errorf("factory: continuation identity mismatch")
	}
	rt, err := w.workerRuntime(item, worker)
	if err != nil {
		return result, err
	}
	children := w.sessionChildren(ctx, rt, worker.SessionID)
	if !factoryDelegatedSettled(*d, FactoryObservation{Children: []FactoryChildSession{children}}) {
		// The children are not proven settled: nothing is sent, and the turn
		// waits for a projection that says otherwise.
		waiting := *d
		waiting.State = factoryDelegatedWaiting
		result.Delegated = &waiting
		return result, nil
	}
	prompt, err := BuildFactoryContinuationPrompt(item, effect, *d, factoryDelegatedChildList(*d, children))
	if err != nil {
		return result, err
	}
	before, err := rt.reg.Stack(ctx, worker.SessionID, 0)
	if err != nil {
		return result, fmt.Errorf("factory: read pre-continuation stack: %w", err)
	}
	oldFinal, _, _ := factoryFinal(before)
	dispatched = true
	// A continuation is the same effect's next turn, so it keeps the effect's
	// phase and attribution; a replacement worker is dispatched through the
	// same path with the same effect identity.
	driver := factoryUsageDriver(item, effect, factoryRolePhase(worker.Role))
	h, err := rt.reg.StartPromptRouted(ctx, worker.SessionID, prompt, driver, factoryWorkerTurnRoute(effect))
	if err != nil {
		return result, err
	}
	// A continuation names its turn exactly as Execute does, so a restart that
	// lands mid-continuation collects it rather than leaving the iteration
	// uncertain (fast restart, R2 decision 5).
	w.recordTurn(item, effect, h.AwaitTurnID(ctx, factoryTurnAdmitTimeout), factoryPreTurn(before))
	turn, err := h.Wait(ctx)
	result.StopReason = turn.StopReason
	if err != nil {
		if ownerDrainRefusal(err) {
			// The owner's gate refused the turn before it admitted anything, so
			// nothing started: this is not an unknown outcome.
			return result, fmt.Errorf("%w: %v", ErrFactoryNotStarted, err)
		}
		if capacity := factoryProviderCapacityOf(err, w.providerBudgets()); capacity != nil {
			// The provider's profile refused the continuation with one of the
			// capacity codes the operator configured for it: the route is
			// temporarily unavailable, not the provider paused.
			after, aerr := rt.reg.Stack(ctx, worker.SessionID, 0)
			capacity.Progressed = factoryProviderTurnProgressed(before, after, aerr)
			return result, capacity
		}
		if limited := factoryResolveProviderLimit(factoryProviderLimitOf(err), item); limited != nil {
			// The agent ended the turn because its model provider refused it
			// with a limit: the turn is over, and the provider is what waits.
			return result, limited
		}
		return result, err
	}
	if turn.StopReason != "end_turn" {
		if turn.StopReason == "cancelled" && w.yieldRequested(item, effect) {
			// The operator asked this turn to pause and the journal recorded the
			// request before the hold was sent. A delegated continuation is a
			// dispatched worker turn like any other, so it is recorded as
			// yielded — the same round continues on the new build and no
			// decision is raised (R5 decision 4).
			return result, ErrFactoryYielded
		}
		return result, fmt.Errorf("%w: worker turn ended with %q", ErrFactoryWorkerFailed, turn.StopReason)
	}
	after, err := rt.reg.Stack(ctx, worker.SessionID, 0)
	if err != nil {
		return result, fmt.Errorf("factory: read post-continuation stack: %w", err)
	}
	// A continuation that launched children of its own is waiting again: the
	// cycle repeats with a fresh identity, and no report is accepted while
	// those children run.
	if delegated, waiting := w.delegatedTurn(ctx, rt, worker, effect, before, after); waiting {
		result.Delegated = delegated
		return result, nil
	}
	// A synthesized report is this continuation's by construction: the turn was
	// sent synchronously and its final message is newer than the pre-turn one,
	// which is what proves it answers this iteration, and the continuation
	// identity is stamped below. Only the legacy JSON fallback — an older
	// control agent — is still read for the identity it names.
	resolved, err := w.resolveTurnReport(ctx, item, effect, worker, after, oldFinal)
	if err != nil {
		return result, err
	}
	if !resolved.Synthesized {
		if got := factoryReportContinuationID(resolved.Turn.FinalMessage); got != d.ContinuationID {
			return result, fmt.Errorf("%w: continuation report names %q, want %q", ErrFactoryInvalidResult, got, d.ContinuationID)
		}
	}
	report := resolved.Report
	result.Report = &report
	result.ReportEvent = resolved.ReportEvent
	result.Worker = &worker
	result.Continuation = d.ContinuationID
	if report.Outcome == "needs_input" {
		result.Confirmed = true
		return result, nil
	}
	obs, err := w.Observe(ctx, item)
	if err != nil {
		return result, err
	}
	result.HeadSHA, result.TreeSHA, result.BaseSHA = obs.HeadSHA, obs.TreeSHA, item.BaseSHA
	if obs.HeadSHA == "" || obs.TreeSHA == "" {
		return result, fmt.Errorf("factory: checkout Git state unavailable")
	}
	if worker.Role == "reviewer" && obs.HeadSHA != effect.ExpectedHead {
		result.Report = nil
		if factoryReviewerIdleStale(obs, effect) {
			// The exact reviewer is owned and idle and its checkout stands on a
			// head other than the one the review was dispatched for: a definite
			// invalid review, not an unknown outcome (factory stop recovery
			// F2, R2). The report is discarded as evidence no one can use.
			result.FailureCode = factoryFailureReviewCheckoutChanged
			return result, &factoryReviewCheckoutChangedError{Expected: effect.ExpectedHead, Head: obs.HeadSHA}
		}
		// Without the idle proof the continuation's recovery decision stands:
		// the outcome is unconfirmed, never the replacement a proved stale
		// checkout promises (factory stop recovery R2, R3, D2).
		result.FailureCode = factoryFailureOutcomeUnconfirmed
		return result, &factoryReviewCheckoutStaleError{Expected: effect.ExpectedHead, Head: obs.HeadSHA}
	}
	if effect.Kind == "describe" && (effect.ExpectedHead == "" || obs.HeadSHA != effect.ExpectedHead) {
		return result, fmt.Errorf("%w: describe step moved the head from %s to %s; it must not edit or commit", ErrFactoryInvalidResult, effect.ExpectedHead, obs.HeadSHA)
	}
	// A continuation is the same review's second turn, so it is held to the same
	// checkout rule: what its checks changed is named and undone before the
	// reviewer is parked (design D4).
	if worker.Role == "reviewer" {
		if err := w.reviewerCheckoutAfterReview(ctx, worker, effect, &result); err != nil {
			return result, err
		}
	}
	// A continuation completes the same implementation, so it is subject to the
	// same integration check: every isolated child of the session must have
	// reached the head the continuation reports (design D2).
	if worker.Role == "implementer" {
		if err := w.factoryDelegatedIntegration(ctx, item, worker, factoryChildSession(obs, worker.SessionID), obs.HeadSHA, result.Report); err != nil {
			return result, fmt.Errorf("%w: %v", ErrFactoryInvalidResult, err)
		}
		if effect.Kind == "implement" {
			result.StepCommits = w.factoryStepCommits(ctx, item, worker)
		}
	}
	result.Confirmed = true
	// A continuation completes the same review, so it reports the same repair's
	// paths: the review is the effect's result whichever turn wrote it.
	if worker.Role == "reviewer" {
		result.ChangedPaths = w.reviewChangedPaths(ctx, item, worker, effect, obs.HeadSHA)
	}
	return result, nil
}

// observeChildren reads one delegated turn's session projection.
func (w *factoryWorkers) observeChildren(ctx context.Context, item FactoryItem, delegated FactoryDelegatedTurn) (FactoryChildSession, error) {
	worker, ok := factoryItemWorker(item, delegated.WorkerID)
	if !ok {
		return FactoryChildSession{SessionID: delegated.SessionID}, fmt.Errorf("factory: worker ownership unconfirmed")
	}
	rt, err := w.workerRuntime(item, worker)
	if err != nil {
		return FactoryChildSession{SessionID: delegated.SessionID}, err
	}
	return w.sessionChildren(ctx, rt, delegated.SessionID), nil
}

// cancelChildren asks every child the delegated turn owns to stop, through the
// existing session/subagent_cancel control. The pair (session, child) is what
// names a child, so it is sent exactly as the turn recorded it: child ids are
// session-local and a bare id would name another session's work in a second
// session. An acknowledgement is not a terminal outcome, which is why nothing
// here reports a child stopped.
func (w *factoryWorkers) cancelChildren(ctx context.Context, item FactoryItem) error {
	e, ok := factoryDelegatedEffect(item)
	if !ok || e.Delegated == nil || len(e.Delegated.ChildIDs) == 0 {
		return nil
	}
	d := *e.Delegated
	worker, ok := factoryItemWorker(item, d.WorkerID)
	if !ok {
		return fmt.Errorf("%w: child ownership unconfirmed", ErrFactoryUncertain)
	}
	rt, err := w.workerRuntime(item, worker)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrFactoryUncertain, err)
	}
	for _, id := range d.ChildIDs {
		if _, err := rt.child.Request(ctx, "session/subagent_cancel", map[string]any{"sessionId": d.SessionID, "subagentId": id}); err != nil {
			return fmt.Errorf("%w: child %d cancel: %v", ErrFactoryUncertain, id, err)
		}
	}
	return nil
}

// continuationEvidence reads what the worker session's own transcript proves
// about one delegated continuation: whether a turn after the delegated parent
// turn exists at all, and the fresh final report of the turn this continuation's
// own prompt opened — with the JSON continuationId kept as the answer for a turn
// dispatched before the upgrade.
//
// A transcript the bridge cannot read proves nothing, and nothing is ever
// inferred from its absence: the caller marks the turn uncertain instead of
// sending a second prompt.
func (w *factoryWorkers) continuationEvidence(ctx context.Context, item FactoryItem, effect FactoryEffect) (factoryContinuationEvidence, error) {
	d := effect.Delegated
	if d == nil || d.ContinuationID == "" || effect.Worker == nil {
		return factoryContinuationEvidence{}, fmt.Errorf("factory: no continuation to reconcile")
	}
	rt, err := w.workerRuntime(item, *effect.Worker)
	if err != nil {
		return factoryContinuationEvidence{}, err
	}
	raw, err := rt.reg.Stack(ctx, d.SessionID, 0)
	if err != nil {
		return factoryContinuationEvidence{}, err
	}
	var tree struct {
		Roots []string `json:"roots"`
		Nodes []struct {
			ID      string `json:"id"`
			Kind    string `json:"kind"`
			Parent  string `json:"parent"`
			Message *struct {
				Content string `json:"content"`
				Role    string `json:"role"`
			} `json:"message"`
		} `json:"nodes"`
	}
	if json.Unmarshal(raw, &tree) != nil {
		return factoryContinuationEvidence{}, fmt.Errorf("factory: unreadable worker transcript")
	}
	// A transcript that names no turn cannot say the dispatch is absent, and an
	// unread one says even less.
	ev := factoryContinuationEvidence{Known: len(tree.Roots) > 0}
	for _, root := range tree.Roots {
		if root != "" && root != d.ParentTurnID {
			ev.Dispatched = true
		}
	}
	// The continuation turn is identified by the bridge's own line in its user
	// message, not by anything the worker wrote (decision D9). The prompt still
	// carries "Continuation ID: <id>", so the turn that answered it is a fact of
	// the transcript even when the worker reported in plain markdown.
	continuationTurns := make(map[string]bool)
	marker := "Continuation ID: " + d.ContinuationID
	for _, node := range tree.Nodes {
		if node.Kind != "message" || node.Message == nil || node.Message.Role != "user" {
			continue
		}
		if !strings.Contains(node.Message.Content, marker) {
			continue
		}
		if node.Parent == "" || node.Parent == d.ParentTurnID {
			continue
		}
		continuationTurns[node.Parent] = true
	}
	if len(continuationTurns) > 0 {
		ev.Dispatched = true
	}
	for _, node := range tree.Nodes {
		if node.Kind != "final" || node.Message == nil || strings.TrimSpace(node.Message.Content) == "" {
			continue
		}
		if node.Parent == "" || node.Parent == d.ParentTurnID {
			continue
		}
		// Structural binding first: the final node belongs to a turn whose own
		// prompt named this continuation. The JSON continuationId is kept as the
		// backwards-compatible answer for a turn dispatched before the upgrade.
		if !continuationTurns[node.Parent] && factoryReportContinuationID(node.Message.Content) != d.ContinuationID {
			continue
		}
		ev.Dispatched = true
		ev.Accepted = true
		ev.Report = node.Message.Content
		ev.Turn = node.Parent
	}
	return ev, nil
}

func (w *factoryWorkers) Observe(ctx context.Context, item FactoryItem) (FactoryObservation, error) {
	obs := FactoryObservation{ObservedAt: time.Now().UTC(), BaseSHA: item.BaseSHA}
	// Every matched worker contributes to the idle conjunction below, but a
	// parked worker has no runtime, so the loop skips it and contributes
	// nothing. When every matched worker is parked there is then no runtime to
	// be busy: the turn and the active work are known-idle. Leaving the flags
	// unknown there made a fully parked item — which is what a ready item
	// always is, its implementer parked after the last publish and its reviewer
	// after the review — unable to reach a safe boundary at all.
	matched, live, unaccounted := 0, 0, 0
	for _, worker := range item.Workers {
		a, ok := w.fleet.ws.Agent(worker.AgentID)
		if !ok || a.FactoryItemID != item.ID || a.FactoryRole != worker.Role || a.FactorySpawnEffectID != worker.SpawnEffectID {
			// A worker the registry cannot account for is unobserved work. The
			// item's own record may still say it is parked — that is how a row
			// survives its agent being pruned — in which case it contributes no
			// runtime. A row the journal does not already record as parked may
			// be running, so the shortcut below cannot speak for it.
			if !worker.Parked {
				unaccounted++
			}
			continue
		}
		matched++
		if !a.FactoryParked {
			live++
		}
	}
	if matched > 0 && live == 0 && unaccounted == 0 {
		obs.RuntimeKnown, obs.TurnIdle, obs.ActiveWorkKnown, obs.WorkIdle = true, true, true, true
	}
	// The shortcut above says nothing about runtimes, only that none of the
	// matched workers is recorded as running. Which of the item's workers has
	// a runtime in the fleet is read separately, for every row and whether it
	// is parked or not: a resume whose runtime stop was not confirmed leaves
	// one behind a worker that is still recorded parked.
	for _, worker := range item.Workers {
		if _, err := w.fleet.runtimeForAgent(worker.AgentID); err == nil {
			obs.LiveRuntimes = append(obs.LiveRuntimes, worker.AgentID)
		}
	}
	gitRole := ""
	// The four idle flags are the conjunction over every live (matched,
	// unparked) worker: the item is idle only when each live worker has a
	// readable runtime, a known idle turn and known idle active work, and
	// unknown is never idle. Parked workers contribute nothing, so a fully
	// parked item keeps the shortcut's true values above.
	runtimeKnown, turnIdle, activeKnown, workIdle := true, true, true, true
	liveWorkers := 0
	for _, worker := range item.Workers {
		a, ok := w.fleet.ws.Agent(worker.AgentID)
		if !ok || a.FactoryItemID != item.ID || a.FactoryRole != worker.Role || a.FactorySpawnEffectID != worker.SpawnEffectID {
			continue
		}
		worker.SessionID = a.SessionID
		worker.Parked = a.FactoryParked
		obs.Workers = append(obs.Workers, worker)
		if worker.Parked {
			continue
		}
		// Git evidence comes from the retained checkout, not the runtime, so it
		// stays available while a worker is interrupted or reattaching.
		//
		// The observation carries one checkout's evidence, and more than one
		// worker can be live at once: a reviewer is only parked after its
		// review's round has finished, so a repair's implementer resumes beside
		// it. The implementer's checkout is the one the factory records and
		// publishes, so it is the one read when both run; the last worker read
		// used to win, which recorded the reviewer's reviewed head as the head
		// of the repair the implementer had just committed.
		if w.fleet.git != nil && (worker.Role == "implementer" || gitRole != "implementer") {
			gitRole = worker.Role
			obs.HeadSHA, obs.TreeSHA, obs.Dirty, obs.Branch, obs.InProgress, obs.RemoteHead = "", "", false, "", false, ""
			out, err := w.fleet.git.runCtx(ctx, a.Project, Credential{}, "rev-parse", "HEAD")
			if err == nil {
				obs.HeadSHA = strings.TrimSpace(string(out))
			}
			out, err = w.fleet.git.runCtx(ctx, a.Project, Credential{}, "rev-parse", "HEAD^{tree}")
			if err == nil {
				obs.TreeSHA = strings.TrimSpace(string(out))
			}
			out, err = w.fleet.git.runCtx(ctx, a.Project, Credential{}, "status", "--porcelain")
			if err == nil {
				obs.Dirty = strings.TrimSpace(string(out)) != ""
			}
			out, err = w.fleet.git.runCtx(ctx, a.Project, Credential{}, "symbolic-ref", "--quiet", "--short", "HEAD")
			if err == nil {
				obs.Branch = strings.TrimSpace(string(out))
			}
			obs.InProgress = w.checkoutMidOperation(ctx, a.Project)
			if a.SourceKind == "git" {
				if repo, ok := w.fleet.ws.Repo(item.RepoID); ok {
					if cred, e := w.fleet.creds.Resolve(ctx, DefaultOwnerID, repo.CredRef); e == nil {
						obs.RemoteHead, _ = newFactoryGit(w.fleet).remoteHead(ctx, a.Project, item.Branch, cred)
					}
				}
			}
		}
		liveWorkers++
		rt, err := w.fleet.runtimeForAgent(worker.AgentID)
		if err != nil {
			if errors.Is(err, ErrUnknownAgent) && a.Interrupted && a.SessionID != "" {
				obs.AbsentWorkers = append(obs.AbsentWorkers, worker.AgentID)
			}
			// A live worker whose runtime cannot be read contributes an
			// unknown, and unknown is never idle.
			runtimeKnown, turnIdle, activeKnown, workIdle = false, false, false, false
			continue
		}
		// A worker whose agent runs an older marshal than the daemon's moves to
		// the current build at its next step boundary (fast restart, R4
		// decision 2): the controller reads this beside the idle flags it
		// already has. The runtime is the one resolved above, so the record is
		// read once per worker per tick.
		if w.fleet.agentStaleAt(rt) {
			obs.StaleWorkers = append(obs.StaleWorkers, worker.AgentID)
		}
		if _, ok := rt.reg.lookup(worker.SessionID); ok {
			// A cached "running" unchanged for longer than the stale bound
			// is confirmed with the agent itself: an agent that answers
			// idle, or whose recorded process is gone, is treated as idle
			// and the record corrected, so the item is not held by it.
			turnIdle = turnIdle && !w.fleet.workerRunning(ctx, rt, worker.SessionID) && rt.reg.Pending(worker.SessionID) == ""
		} else {
			turnIdle = false
		}
		if raw, err := rt.child.Request(ctx, "session/end_work", map[string]any{"sessionId": worker.SessionID}); err == nil {
			known, idle := decodeFactoryWork(raw)
			activeKnown = activeKnown && known
			workIdle = workIdle && known && idle
		} else {
			activeKnown, workIdle = false, false
		}
		// The children are a separate projection from the work snapshot above:
		// end_work's boolean idle says nothing about which children a turn
		// started, so every live session contributes its own child list.
		obs.Children = append(obs.Children, w.sessionChildren(ctx, rt, worker.SessionID))
	}
	if liveWorkers > 0 {
		obs.RuntimeKnown, obs.TurnIdle, obs.ActiveWorkKnown, obs.WorkIdle = runtimeKnown, turnIdle, activeKnown, workIdle
	}
	return obs, nil
}

// revisionTarget resolves the live runtime that runs one item's worker, which
// is what a delivery or a pause reaches. The ownership checks mirror Observe: a
// parked, replaced or foreign worker is not this item's to steer.
// revisionTarget takes the newest live worker, and deliberately ignores an
// assessment's AffectedWorkerID: the id is a per-proposal fact, while this
// method is reached through a per-item seam that status, send and pause share,
// so honouring it in one of them alone would journal one worker's session and
// steer another. Two live workers would be needed for the order to matter, and
// a worker parks once its effect completes, so the item's effects serialize
// them; when that stops holding, the fix is to resolve the session once and
// pass it to every method rather than to prefer a worker here.
func (w *factoryWorkers) revisionTarget(item FactoryItem) (*Registry, string, error) {
	if w == nil || w.fleet == nil {
		return nil, "", fmt.Errorf("%w: factory runtime unavailable", ErrFactoryRefused)
	}
	for n := len(item.Workers) - 1; n >= 0; n-- {
		worker := item.Workers[n]
		if worker.Parked || worker.SessionID == "" {
			continue
		}
		a, ok := w.fleet.ws.Agent(worker.AgentID)
		if !ok || a.FactoryItemID != item.ID || a.FactoryRole != worker.Role || a.FactorySpawnEffectID != worker.SpawnEffectID || a.FactoryParked {
			continue
		}
		rt, err := w.fleet.runtimeForAgent(worker.AgentID)
		if err != nil || rt.reg == nil {
			continue
		}
		if w.fleet.sessionIDFor(rt) != worker.SessionID {
			continue
		}
		if _, ok := rt.reg.lookup(worker.SessionID); !ok {
			continue
		}
		return rt.reg, worker.SessionID, nil
	}
	return nil, "", fmt.Errorf("%w: no live worker runtime for item %s", ErrFactoryRefused, item.ID)
}

// RevisionSession is the session a delivery or a pause is aimed at.
func (w *factoryWorkers) RevisionSession(_ context.Context, item FactoryItem) (string, error) {
	_, session, err := w.revisionTarget(item)
	return session, err
}

// RevisionSteeringStatus reads the worker session's Send now snapshot.
func (w *factoryWorkers) RevisionSteeringStatus(ctx context.Context, item FactoryItem) (RevisionSteeringState, error) {
	reg, session, err := w.revisionTarget(item)
	if err != nil {
		return RevisionSteeringState{}, err
	}
	return reg.RevisionSteeringStatus(ctx, session)
}

// RevisionSendNow submits one Send now request to the worker session.
func (w *factoryWorkers) RevisionSendNow(ctx context.Context, item FactoryItem, turnID, requestID, text string) (RevisionSteeringReceipt, error) {
	reg, session, err := w.revisionTarget(item)
	if err != nil {
		return RevisionSteeringReceipt{}, err
	}
	return reg.RevisionSendNow(ctx, session, turnID, requestID, text)
}

// RevisionPause asks the worker session to stop through the one existing cancel
// path. It is not the factory's terminal stop: nothing is parked or discarded.
func (w *factoryWorkers) RevisionPause(ctx context.Context, item FactoryItem) error {
	reg, session, err := w.revisionTarget(item)
	if err != nil {
		return err
	}
	return reg.Cancel(ctx, session)
}

// RevisionReceipt reads the newest receipt this registry observed for a request.
func (w *factoryWorkers) RevisionReceipt(item FactoryItem, requestID string) (RevisionSteeringReceipt, bool) {
	reg, session, err := w.revisionTarget(item)
	if err != nil {
		return RevisionSteeringReceipt{}, false
	}
	return reg.revisionReceipt(session, requestID)
}

func (f *Fleet) ParkFactoryWorker(ctx context.Context, worker FactoryWorker) error {
	a, ok := f.ws.Agent(worker.AgentID)
	if !ok || a.FactoryItemID == "" || a.FactoryRole != worker.Role || a.FactorySpawnEffectID != worker.SpawnEffectID || a.SessionID == "" || a.SessionID != worker.SessionID {
		return fmt.Errorf("factory: worker ownership or saved session unconfirmed")
	}
	if a.FactoryParked {
		// Replaying a park after the agent was already marked parked with no
		// live runtime is safe and idempotent; refuse only if a runtime is
		// somehow still attached.
		if _, err := f.runtimeForAgent(worker.AgentID); errors.Is(err, ErrUnknownAgent) {
			return nil
		}
		return fmt.Errorf("factory: worker ownership or saved session unconfirmed")
	}
	rt, err := f.runtimeForAgent(worker.AgentID)
	if errors.Is(err, ErrUnknownAgent) && a.Interrupted {
		return f.parkAbsentFactoryWorker(a)
	}
	if err != nil || rt.child == nil {
		return fmt.Errorf("factory: runtime unavailable for parking: %v", err)
	}
	if f.sessionIDFor(rt) != worker.SessionID {
		return fmt.Errorf("factory: live session mismatch")
	}
	if err := f.confirmFactoryRuntimeIdle(ctx, rt, worker); err != nil {
		return err
	}
	return f.endFactoryRuntime(rt, a, worker)
}

// confirmFactoryRuntimeIdle reads that the live runtime of worker is between
// turns with no active work: the evidence a park, and the person's stop of a
// worker's runtime, are both held to. A turn that is running, a request waiting
// for an answer, work whose state cannot be read and work that is not idle are
// all refused, so a stop never ends a turn on a guess.
func (f *Fleet) confirmFactoryRuntimeIdle(ctx context.Context, rt *agentRuntime, worker FactoryWorker) error {
	_, ok := rt.reg.lookup(worker.SessionID)
	if !ok {
		return errFactoryWorkerBusy
	}
	// A pending question is a request waiting for an answer, and the refusal
	// names it rather than calling the turn merely unconfirmed idleness
	// (factory worker questions D4).
	if rt.reg.Pending(worker.SessionID) != "" {
		if note := factoryPendingQuestionRefusal(rt.reg, worker.SessionID); note != "" {
			return fmt.Errorf("factory: %s", note)
		}
		return fmt.Errorf("factory: turn is not confirmed idle")
	}
	if f.workerRunning(ctx, rt, worker.SessionID) {
		return errFactoryWorkerBusy
	}
	raw, err := rt.child.Request(ctx, "session/end_work", map[string]any{"sessionId": worker.SessionID})
	if err != nil {
		return fmt.Errorf("factory: active work unknown: %w", err)
	}
	known, idle := decodeFactoryWork(raw)
	if !known || !idle {
		return fmt.Errorf("factory: active work is unknown or non-idle")
	}
	return nil
}

// endFactoryRuntime stops the process of an idle factory worker, confirms it is
// gone, records the worker as parked and drops the runtime from the fleet.
//
// The order is what keeps the runtime from coming back. The child is stopped with
// its supervision turned off (stopConfirmed), because a process that is merely
// signalled is started again by its supervisor within seconds; the agent record
// is marked parked, because that is what reattach and restore read to leave a
// worker alone; and only then is the runtime forgotten. The checkout, the saved
// session and the agent record are untouched, which is all a later resume needs.
func (f *Fleet) endFactoryRuntime(rt *agentRuntime, a Agent, worker FactoryWorker) error {
	if err := rt.child.stopConfirmed(); err != nil {
		return fmt.Errorf("factory: runtime stop unconfirmed: %w", err)
	}
	if c, ok := rt.child.Transport.(*containerTransport); ok {
		names, err := c.listAgentContainers()
		if err != nil {
			return fmt.Errorf("factory: container exit unconfirmed: %w", err)
		}
		for _, n := range names {
			if n == c.cfg.Name {
				return fmt.Errorf("factory: container still running")
			}
		}
	}
	a.FactoryParked = true
	if err := f.ws.PutAgent(a); err != nil {
		return fmt.Errorf("factory: persist parked worker: %w", err)
	}
	// The worker's temp root ends with the runtime that built in it
	// (factory-worker-tmp, R2): the process is stopped and confirmed gone
	// above, so nothing builds there any more, and a resume recreates it.
	f.removeWorkerTmp(worker.AgentID)
	f.closeTerminals(worker.AgentID)
	rt.stopTimeout()
	if f.egress != nil {
		f.egress.remove(worker.AgentID)
	}
	f.mu.Lock()
	dropped := false
	if f.runtimes[worker.AgentID] == rt {
		delete(f.runtimes, worker.AgentID)
		delete(f.sessionAgent, worker.SessionID)
		dropped = true
	}
	f.mu.Unlock()
	if dropped {
		// The process was stopped and confirmed gone above, so the owner holds
		// nothing: the drain account is told now rather than waiting for a gate
		// pass to prove it. The slot goes with the runtime this teardown
		// dropped: a runtime another path already removed has had its slot
		// returned, and releasing a second time would hand the pool a slot that
		// belongs to a worker still running.
		f.drainOwnerProcessGone(worker.AgentID)
		f.slots.release()
	}
	return nil
}

// factoryLiveRuntimeTarget resolves one worker of an item to the live runtime
// the fleet holds for it, and the agent record that runtime belongs to. It
// answers ok false for a worker with no runtime, and an error for a runtime the
// item does not own: the agent must carry this item, this role and this spawn,
// and the runtime must be serving the worker's saved session.
func (f *Fleet) factoryLiveRuntimeTarget(item FactoryItem, worker FactoryWorker) (*agentRuntime, Agent, bool, error) {
	rt, err := f.runtimeForAgent(worker.AgentID)
	if err != nil {
		return nil, Agent{}, false, nil
	}
	a, ok := f.ws.Agent(worker.AgentID)
	if !ok || a.FactoryItemID != item.ID || a.FactoryRole != worker.Role || a.FactorySpawnEffectID != worker.SpawnEffectID {
		return nil, Agent{}, true, fmt.Errorf("factory: runtime of %s is not confirmed to belong to this item's %s", worker.AgentID, worker.Role)
	}
	if rt.child == nil {
		return nil, Agent{}, true, fmt.Errorf("factory: runtime of %s has no process of its own to stop", worker.AgentID)
	}
	if a.SessionID == "" || a.SessionID != worker.SessionID || f.sessionIDFor(rt) != worker.SessionID {
		return nil, Agent{}, true, fmt.Errorf("factory: live session of %s does not match the saved one", worker.AgentID)
	}
	return rt, a, true, nil
}

// FactoryLiveWorkerRuntimes names the item's workers that have a runtime in the
// fleet now, and reports why stopping them would be unsafe: the first runtime
// that is not between turns, or that the item does not own. It reads and
// changes nothing, so a caller can refuse before it journals anything.
func (f *Fleet) FactoryLiveWorkerRuntimes(ctx context.Context, item FactoryItem) ([]string, error) {
	var live []string
	var refusal error
	for _, worker := range item.Workers {
		rt, _, ok, err := f.factoryLiveRuntimeTarget(item, worker)
		if !ok {
			continue
		}
		live = append(live, worker.AgentID)
		if refusal != nil {
			continue
		}
		if err != nil {
			refusal = err
			continue
		}
		if err := f.confirmFactoryRuntimeIdle(ctx, rt, worker); err != nil {
			refusal = fmt.Errorf("worker %s: %w", worker.AgentID, err)
		}
	}
	return live, refusal
}

// StopFactoryWorkerRuntimes ends the runtime of every worker of the item that
// has one, and answers the workers it stopped. It is the factory's own stop,
// reached only through the controller; the fleet's guarded actions are not
// involved, so a worker the factory owns is stopped without the ownership guard
// that keeps a person's own discard away from it.
//
// Every runtime is confirmed idle before the first is stopped, so a worker in the
// middle of a turn refuses the whole call and nothing is ended. What is stopped
// is the process: the agent record, the saved session and the retained checkout
// are kept, and each worker is recorded parked so nothing starts it again
// (endFactoryRuntime).
func (f *Fleet) StopFactoryWorkerRuntimes(ctx context.Context, item FactoryItem) ([]string, error) {
	if _, err := f.FactoryLiveWorkerRuntimes(ctx, item); err != nil {
		return nil, err
	}
	var stopped []string
	for _, worker := range item.Workers {
		rt, a, ok, err := f.factoryLiveRuntimeTarget(item, worker)
		if !ok {
			continue
		}
		if err != nil {
			return stopped, err
		}
		if err := f.endFactoryRuntime(rt, a, worker); err != nil {
			return stopped, fmt.Errorf("worker %s: %w", worker.AgentID, err)
		}
		stopped = append(stopped, worker.AgentID)
	}
	return stopped, nil
}

// parkAbsentFactoryWorker parks a worker whose runtime a restart took: the agent
// is interrupted and the fleet holds no runtime for it, so there is no turn to
// confirm idle and no process of this daemon's to stop. Its checkout and saved
// session are untouched, which is all a later resume needs. A containerized
// worker whose container is still running, or one whose container cannot be
// listed, is refused: that process is not accounted for, and parking over it
// would hide it.
func (f *Fleet) parkAbsentFactoryWorker(a Agent) error {
	child, err := f.newRuntime(a)
	if err != nil || child == nil {
		return fmt.Errorf("factory: runtime for parking unconfirmed: %v", err)
	}
	if child.Containerized {
		transport, ok := child.Transport.(*containerTransport)
		if !ok {
			return fmt.Errorf("factory: container exit unconfirmed")
		}
		names, err := transport.listAgentContainers()
		if err != nil {
			return fmt.Errorf("factory: container exit unconfirmed: %w", err)
		}
		for _, n := range names {
			if n == transport.cfg.Name {
				return fmt.Errorf("factory: container still running")
			}
		}
	}
	a.FactoryParked = true
	if err := f.ws.PutAgent(a); err != nil {
		return fmt.Errorf("factory: persist parked worker: %w", err)
	}
	f.closeTerminals(a.ID)
	return nil
}

// stopFactoryRuntimeForRetry removes only the newly started compute after a
// saved-session load failure. The parked workspace and session record survive.
func (f *Fleet) stopFactoryRuntimeForRetry(rt *agentRuntime, a Agent) error {
	if rt == nil || rt.child == nil {
		return fmt.Errorf("factory: missing runtime to stop")
	}
	if err := rt.child.stopConfirmed(); err != nil {
		return err
	}
	if c, ok := rt.child.Transport.(*containerTransport); ok {
		names, err := c.listAgentContainers()
		if err != nil {
			return err
		}
		for _, name := range names {
			if name == c.cfg.Name {
				return fmt.Errorf("factory: resumed container still running")
			}
		}
	}
	f.closeTerminals(a.ID)
	rt.stopTimeout()
	if f.egress != nil {
		f.egress.remove(a.ID)
	}
	f.mu.Lock()
	if f.runtimes[a.ID] != rt {
		f.mu.Unlock()
		return fmt.Errorf("factory: runtime bookkeeping changed during failed resume")
	}
	delete(f.runtimes, a.ID)
	delete(f.sessionAgent, a.SessionID)
	f.mu.Unlock()
	// The resumed container was stopped and confirmed gone above, so this owner
	// holds no process and holds no work.
	f.drainOwnerProcessGone(a.ID)
	f.slots.release()
	return nil
}

// checkoutMidOperation reports whether the checkout at dir is in the middle of
// a rebase or a merge: the state files git keeps for them exist. A read that
// fails says nothing was found, which is the answer a checkout git cannot
// describe gives every other proof here too (its HEAD would not read either).
func (w *factoryWorkers) checkoutMidOperation(ctx context.Context, dir string) bool {
	for _, name := range []string{"rebase-merge", "rebase-apply", "MERGE_HEAD", "CHERRY_PICK_HEAD"} {
		out, err := w.fleet.git.runCtx(ctx, dir, Credential{}, "rev-parse", "--git-path", name)
		if err != nil {
			continue
		}
		path := strings.TrimSpace(string(out))
		if path == "" {
			continue
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		if _, err := os.Stat(path); err == nil {
			return true
		}
	}
	return false
}
