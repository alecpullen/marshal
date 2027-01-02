package bridge

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// Why a factory item stopped, as the Studio words it (legibility spec D2).
//
// A cause refines a decision kind only where the kind covers more than one
// situation: a worker that failed says whether its report was rejected or its
// step failed, and a forge that could not be read says whether a check blocks
// the work, the forge is being retried, or it cannot be reached at all. Every
// other kind is its own cause, so a client switches on one closed vocabulary
// and never parses the bridge's prose.
const (
	factoryCauseWorkerStopped        = "worker_stopped"
	factoryCausePublishFailed        = "publish_failed"
	factoryCauseReportRejected       = "report_rejected"
	factoryCauseStepFailed           = "step_failed"
	factoryCauseChecksBlocked        = "checks_blocked"
	factoryCauseForgeRetrying        = "forge_retrying"
	factoryCauseForgeUnreachable     = "forge_unreachable"
	factoryCauseRepositoryUnreadable = "repository_unreadable"
	// A recovery stop whose effect recorded which failure held it says so
	// rather than the catch-all recovery: the review was on an older checkout,
	// or the worker's outcome could not be confirmed (factory stop recovery
	// R3, R4).
	factoryCauseReviewCheckoutChanged = "review_checkout_changed"
	factoryCauseOutcomeUnconfirmed    = "outcome_unconfirmed"
)

// The machine-readable failure codes a journaled effect records when a worker
// effect's result cannot be used (factory stop recovery R3, D3). They are
// stable codes, never derived by parsing a reason's prose, and they are
// projected through FactoryItemStatus.Cause.
const (
	factoryFailureReviewCheckoutChanged = "review_checkout_changed"
	factoryFailureOutcomeUnconfirmed    = "outcome_unconfirmed"
	// factoryFailurePublishRewind is a publication refused because the
	// checkout's head is an ancestor of the delivery branch's head: publishing
	// it would move the branch backwards. Nothing was pushed, so the outcome
	// is definite, and the implementer catches its checkout up in the round it
	// is already in (publish never rewinds a branch).
	factoryFailurePublishRewind = "publish_rewind"
	// factoryFailureReportUnwritable is a finished worker turn whose report no
	// approved model could write. The step finished and its work stands; the
	// outcome stays uncertain only because the report could not be read, and
	// Check again asks the models again without running the step again.
	factoryFailureReportUnwritable = "report_unwritable"
)

// The newest worker's state, as the fleet holds it (legibility spec D1).
const (
	// factoryWorkerLive: a runtime is running for the worker.
	factoryWorkerLive = "live"
	// factoryWorkerParked: the item gave the worker back and keeps its
	// checkout, so the work survives without a runtime.
	factoryWorkerParked = "parked"
	// factoryWorkerStopped: neither a runtime nor a park.
	factoryWorkerStopped = "stopped"
)

// factoryChecksBlockedReason is the reason advanceFactory writes for a
// `ci_unavailable` decision it raises when EvaluateFactoryCI found required
// evidence that cannot pass: a check that was cancelled, skipped or timed out,
// or one that needs approval on the forge. It is the one such reason that is
// about the checks rather than about reading them, which is what separates
// `checks_blocked` from the forge causes.
const factoryChecksBlockedReason = "CI evidence unavailable or blocked"

// factoryStopCause names why the item stopped, in the closed vocabulary above.
// It is empty when the item holds no decision: an item that is running has not
// stopped, and an empty cause is how a client tells the two apart.
func factoryStopCause(i FactoryItem) string {
	if i.Decision == nil {
		return ""
	}
	if factoryDecisionIsPublish(i) {
		return factoryCausePublishFailed
	}
	switch i.Decision.Kind {
	case "worker_failed":
		// An operator attestation is a person's word that the worker stopped,
		// so it is not the factory's step that failed (D2). It is checked
		// through the same rule the recovery path uses, never re-derived here:
		// what counts as an attested last effect is that function's business.
		if factoryLastAttested(i) {
			return factoryCauseWorkerStopped
		}
		if last := factoryLastNonParkEffect(i); last != nil && last.Outcome != nil &&
			strings.HasPrefix(last.Outcome.Error, ErrFactoryInvalidResult.Error()) {
			return factoryCauseReportRejected
		}
		if strings.HasPrefix(i.Decision.Reason, ErrFactoryInvalidResult.Error()) {
			return factoryCauseReportRejected
		}
		return factoryCauseStepFailed
	case "invalid_result":
		// A report the controller's own checks rejected: the worker finished
		// its turn, but what it reported does not stand.
		return factoryCauseReportRejected
	case "ci_unavailable":
		switch {
		case i.Decision.Reason == factoryChecksBlockedReason:
			return factoryCauseChecksBlocked
		case strings.HasPrefix(i.Decision.Reason, factoryTransientReasonPrefix):
			// The factory is waiting a persistent transient failure out and
			// clears the decision itself on the next good read, so the person
			// is told to keep trying rather than to repair anything.
			return factoryCauseForgeRetrying
		case factoryRepositoryUnreadable(i.Decision):
			return factoryCauseRepositoryUnreadable
		default:
			return factoryCauseForgeUnreachable
		}
	case "recovery":
		// The effect's own failure code refines a recovery stop where the
		// bridge recorded one, so a client shows the stale-checkout case and
		// the step whose outcome is unconfirmed rather than a catch-all
		// recovery (factory stop recovery R3, R4). A legacy decision with
		// no code keeps the unconfirmed cause (legibility D2).
		if last := factoryLastNonParkEffect(i); last != nil &&
			last.FailureCode == factoryFailureReviewCheckoutChanged {
			return factoryCauseReviewCheckoutChanged
		}
		return factoryCauseOutcomeUnconfirmed
	}
	return i.Decision.Kind
}

// A recovery decision from a legacy journal may lack a bound effect ID.
// The newest unresolved publish still identifies the step without parsing
// the old daemon's reason.
func factoryDecisionIsPublish(i FactoryItem) bool {
	if i.Decision == nil || i.Decision.Kind != "recovery" {
		return false
	}
	last := factoryLastNonParkEffect(i)
	return last != nil && last.Kind == "publish" && (last.Status == "uncertain" || last.Status == "dispatched")
}

// factoryLastNonParkEffect returns the newest effect before any trailing park
// effects that did not themselves fail. parkWaiting appends a completed park
// effect (with an empty Outcome.Error) after a worker_failed decision so the
// idle worker yields its lane while stopped; walking past those parks keeps
// the failed step visible to stop-cause classification.
func factoryLastNonParkEffect(i FactoryItem) *FactoryEffect {
	for n := len(i.Effects) - 1; n >= 0; n-- {
		e := &i.Effects[n]
		if e.Kind == "park" && (e.Outcome == nil || e.Outcome.Error == "") {
			continue
		}
		return e
	}
	return nil
}

// factoryLastRoundGrant is the newest grant that adds rounds to the item's
// allowance, beyond the initial one. The initial grant is the first in the
// journal: it is how many rounds the approval allowed, so it is the allowance
// itself rather than an extension of it.
//
// It exists because a retry may grant no rounds (legibility spec D4). Such a
// grant is journalled — the person's action is recorded — but it must never be
// read as "the allowance was extended", which is the question the no_progress
// rule asks of the grants when it decides whether a repair was attempted after
// the round it is looking at.
func factoryLastRoundGrant(i FactoryItem) (FactoryGrant, bool) {
	for n := len(i.Grants) - 1; n >= 1; n-- {
		if i.Grants[n].AdditionalRounds > 0 {
			return i.Grants[n], true
		}
	}
	return FactoryGrant{}, false
}

// factoryNoRoundGrantSince reports whether no grant has extended the item's
// allowance since t. It is the no_progress rule's question: a repair round that
// changed nothing is only worth stopping for when nobody has since granted
// more rounds. A zero-round retry grants nothing, so it never answers yes here
// — which is exactly why the rule reads the grants this way and not the newest
// one.
func factoryNoRoundGrantSince(i FactoryItem, t time.Time) bool {
	g, ok := factoryLastRoundGrant(i)
	return !ok || !g.At.After(t)
}

// factoryNextRound is the round number a `next` of `implement` would run, and 0
// for any other step: only an implementation step has a round. Rounds still
// number every round, for history; a turn that continues the round the item is
// already in runs that round's number rather than the next one (design D2).
func factoryNextRound(i FactoryItem, next string) int {
	if next != "implement" {
		return 0
	}
	if n, continues := factoryRoundContinues(i, ""); continues {
		return n
	}
	return len(i.Rounds) + 1
}

// factoryRetryNeedsRounds reports whether a retry of this item must grant
// rounds (legibility spec D4).
//
// It is true when the item stopped because its allowance is spent — an
// `exhausted` or `no_progress` decision — because a retry then has nothing left
// to run. It is also true when the step the item continues into would open an
// implementation round that repairs beyond the allowance, which is the same fact
// reached from the schedule rather than from the decision. Every other stop is a
// one-click retry: the work it continues into is already allowed — a turn that
// stays in its round, a merge and an answer all spend nothing (design D1, D2).
func factoryRetryNeedsRounds(i FactoryItem, next string) bool {
	if i.Decision != nil && (i.Decision.Kind == "exhausted" || i.Decision.Kind == "no_progress") {
		return true
	}
	if next != "implement" {
		return false
	}
	round := factoryNextRound(i, next)
	if !factoryRoundOpensRepair(i, round, len(i.Effects)) {
		return false
	}
	return factoryRepairRounds(i)+1 > factoryAllowance(i)
}

// factoryRetryNeedsMerges reports whether a retry of this item must grant merges
// (design D3): it is true when the item stopped on the merge cap, and when the
// step it continues into would open a conflict round past the cap. A retry that
// grants nothing where merges are needed would be refused and offered to nobody.
func factoryRetryNeedsMerges(i FactoryItem, next string) bool {
	if i.Decision != nil && i.Decision.Kind == "merge_cap" {
		return true
	}
	if next != "implement" {
		return false
	}
	round := factoryNextRound(i, next)
	if !factoryRoundOpensConflict(i, round, len(i.Effects)) {
		return false
	}
	return factoryConflictCapSpent(i)
}

// factoryRetryMergesNeeded is how many merges a retry of the item must grant for
// it to continue past the merge cap. It is one for the ordinary stop past the
// cap, and more when a journal already carries more conflict rounds than its
// cap allows.
func factoryRetryMergesNeeded(i FactoryItem) int {
	need := factoryConflictMerges(i) + 1 - factoryMergeAllowance(i)
	if need < 1 {
		need = 1
	}
	return need
}

// factoryStepWorker is the worker the item's current step runs on: the worker
// of the newest dispatched or uncertain effect that names one. It is nil when no
// such step is in flight, and then the item's last listed worker is what a
// status reports.
func factoryStepWorker(i FactoryItem) *FactoryWorker {
	for n := len(i.Effects) - 1; n >= 0; n-- {
		e := i.Effects[n]
		if e.Status != "dispatched" && e.Status != "uncertain" {
			continue
		}
		if e.Worker == nil {
			continue
		}
		w := *e.Worker
		return &w
	}
	return nil
}

// factoryWorkerFacts reports the item's newest worker as the fleet holds it, and
// what the retained checkout of its newest implementer contains (legibility spec
// D1).
//
// It reads local state only: the fleet's in-memory runtimes, the agent record and
// git in the checkout that record names. It never starts a runtime — a status
// read must not bring an agent up, and must not depend on the guard that path has
// for factory workers — and it never fetches, so a Studio poll costs no network
// and no forge quota.
//
// A checkout that cannot be read says so and nothing more. When the head cannot
// be read, head and known stay at their zero values: "the checkout could not be
// read" is a fact a client can show, and it is never spelled as a head of ""
// with zero unpushed commits that looks settled. When the head was read and only
// the count against the pull request's head could not be taken, the head is
// served with known false: the contract promises HEAD "or empty when it cannot
// be read", so a head that was read is kept rather than thrown away with the
// count it is still missing.
func (f *Fleet) factoryWorkerFacts(ctx context.Context, i FactoryItem) (worker *FactoryWorkerStatus, head string, unpushed int, known bool) {
	if f == nil || len(i.Workers) == 0 {
		return nil, "", 0, false
	}
	newest := factoryStepWorker(i)
	if newest == nil {
		last := i.Workers[len(i.Workers)-1]
		newest = &last
	}
	state := factoryWorkerStopped
	if rt, err := f.runtimeForAgent(newest.AgentID); err == nil && rt != nil {
		// A runtime is the only thing that makes a worker live: a parked worker
		// whose resume failed and whose stop was not confirmed still has one, and
		// it is running whether or not the park was journalled.
		state = factoryWorkerLive
	} else if newest.Parked {
		state = factoryWorkerParked
	}
	worker = &FactoryWorkerStatus{AgentID: newest.AgentID, Role: newest.Role, State: state}

	if f.ws == nil || f.git == nil {
		return worker, "", 0, false
	}
	impl := factoryWorker(i, "implementer")
	if impl == nil {
		return worker, "", 0, false
	}
	a, ok := f.ws.Agent(impl.AgentID)
	if !ok || a.Project == "" {
		// The worker's record is gone, so the checkout cannot be named: the item
		// keeps its worker facts and says nothing about a tree it cannot find.
		return worker, "", 0, false
	}
	// The head is read from git's own files, which costs no process: this runs
	// for every item on every poll (fast statuses spec D3). The process is the
	// fallback for a checkout whose files this cannot follow, never the path a
	// steady read takes.
	head, err := factoryCheckoutHead(a.Project)
	if err != nil {
		out, runErr := f.git.runCtx(ctx, a.Project, Credential{}, "rev-parse", "HEAD")
		if runErr != nil {
			return worker, "", 0, false
		}
		head = strings.TrimSpace(string(out))
	}

	// Unpushed is measured against the head the delivery pull request carries: a
	// commit in the checkout that the pull request does not have is work the
	// person would otherwise not know was kept.
	prHead := ""
	for n := len(i.PRs) - 1; n >= 0; n-- {
		if i.PRs[n].HeadSHA != "" {
			prHead = i.PRs[n].HeadSHA
			break
		}
	}
	if prHead == "" {
		return worker, head, 0, false
	}
	n, ok := f.factoryUnpushedCount(ctx, a.Project, head, prHead)
	if !ok {
		return worker, head, 0, false
	}
	return worker, head, n, true
}

// factoryCheckoutHead reads the HEAD a checkout is on from git's own files,
// without starting a process (fast statuses spec D3).
//
// A status read is made for every item on every poll, and two git processes per
// item is what made the full read take tens of seconds on a busy host. The head
// is written down: HEAD names a ref or holds a sha, a symbolic ref names a file
// under the git directory (or the packed-refs file behind it), and a worktree's
// .git is a file naming the git directory it shares its refs with. Reading those
// files is the whole answer, and it costs no fork.
//
// When the files cannot be read — a checkout that is gone, a git directory this
// cannot follow, a future layout — the error is reported and the caller falls
// back to `git rev-parse`: the files are the fast path, never the only path.
func factoryCheckoutHead(project string) (string, error) {
	gitDir, err := factoryGitDir(project)
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return "", fmt.Errorf("read %s: %w", filepath.Join(gitDir, "HEAD"), err)
	}
	head := strings.TrimSpace(string(raw))
	const refPrefix = "ref: "
	if !strings.HasPrefix(head, refPrefix) {
		// A detached HEAD holds the sha itself, and nothing is followed.
		if !factoryObjectName(head) {
			return "", fmt.Errorf("%s holds neither a ref nor a sha: %q", filepath.Join(gitDir, "HEAD"), head)
		}
		return head, nil
	}
	return factoryRefValue(gitDir, strings.TrimSpace(strings.TrimPrefix(head, refPrefix)))
}

// factoryGitDir answers the directory a checkout's git state lives in: .git
// itself when it is a directory, and the directory a .git file names when it is
// not, which is what a worktree and a submodule have.
func factoryGitDir(project string) (string, error) {
	dotGit := filepath.Join(project, ".git")
	info, err := os.Stat(dotGit)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return dotGit, nil
	}
	raw, err := os.ReadFile(dotGit)
	if err != nil {
		return "", err
	}
	const prefix = "gitdir:"
	line := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(line, prefix) {
		return "", fmt.Errorf("%s names no git directory: %q", dotGit, line)
	}
	target := strings.TrimSpace(strings.TrimPrefix(line, prefix))
	if !filepath.IsAbs(target) {
		// A .git file's path is relative to the checkout that holds it.
		target = filepath.Join(project, target)
	}
	return filepath.Clean(target), nil
}

// factoryCommonDir answers the directory a git directory shares its refs with.
// A worktree's own directory holds its HEAD and an index, and a commondir file
// naming the repository's git directory, which is where every ref lives. A
// checkout that names none is its own common directory.
func factoryCommonDir(gitDir string) string {
	raw, err := os.ReadFile(filepath.Join(gitDir, "commondir"))
	if err != nil {
		return gitDir
	}
	common := strings.TrimSpace(string(raw))
	if common == "" {
		return gitDir
	}
	if !filepath.IsAbs(common) {
		// As with a .git file, a commondir is relative to the directory holding it.
		common = filepath.Join(gitDir, common)
	}
	return filepath.Clean(common)
}

// factoryRefValue answers the sha a ref names, reading the loose ref first and
// the packed-refs file behind it second, which is the order git itself reads
// them in.
//
// The worktree's own directory is read before the common one because a
// per-worktree ref (refs/bisect, for instance) lives there; an ordinary branch
// is only in the common directory.
func factoryRefValue(gitDir, ref string) (string, error) {
	if !factoryRefName(ref) {
		return "", fmt.Errorf("HEAD names %q, which is not a ref path", ref)
	}
	dirs := []string{gitDir}
	if common := factoryCommonDir(gitDir); common != gitDir {
		dirs = append(dirs, common)
	}
	for _, dir := range dirs {
		raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(ref)))
		if err != nil {
			continue
		}
		if value := strings.TrimSpace(string(raw)); factoryObjectName(value) {
			return value, nil
		}
	}
	for _, dir := range dirs {
		if sha, ok := factoryPackedRef(dir, ref); ok {
			return sha, nil
		}
	}
	return "", fmt.Errorf("the ref %s is in neither the loose refs nor packed-refs", ref)
}

// factoryPackedRef answers the sha a packed-refs file gives the ref, and
// whether it names it at all. A packed-refs line is `<sha> <ref>`, with `#`
// comments and `^` peeled-tag lines around them.
func factoryPackedRef(dir, ref string) (string, bool) {
	raw, err := os.ReadFile(filepath.Join(dir, "packed-refs"))
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "^") {
			continue
		}
		sha, name, ok := strings.Cut(line, " ")
		if !ok || !factoryObjectName(sha) || strings.TrimSpace(name) != ref {
			continue
		}
		return sha, true
	}
	return "", false
}

// factoryRefName reports whether a ref read out of a HEAD file is one this may
// follow: a relative path under refs/, never one that climbs out of the git
// directory it is joined to.
func factoryRefName(ref string) bool {
	if ref == "" || filepath.IsAbs(ref) || strings.ContainsAny(ref, "\\\x00") {
		return false
	}
	for _, part := range strings.Split(ref, "/") {
		if part == ".." {
			return false
		}
	}
	return true
}

// factoryObjectName reports whether s is a git object name: the sha-1 and
// sha-256 forms are both accepted, because a repository may be created with
// either.
func factoryObjectName(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, c := range s {
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f':
		default:
			return false
		}
	}
	return true
}

// factoryUnpushedCount answers how many commits the checkout has that the pull
// request's head does not, keeping the answer per checkout until one of the two
// heads it was taken between moves (fast statuses spec D3).
//
// The count is a `git rev-list --count` walk, which is the one process a steady
// status read would otherwise still start per item. It is a pure function of the
// two heads, so it is kept keyed on them: the walk is taken again only when the
// worker commits or the pull request is updated, and every poll in between reads
// the answer it already has.
//
// A count that could not be taken is not kept, so a checkout that is momentarily
// unreadable is retried on the next read rather than reported as settled.
func (f *Fleet) factoryUnpushedCount(ctx context.Context, project, head, prHead string) (int, bool) {
	if n, ok := f.factoryCachedUnpushed(project, head, prHead); ok {
		return n, true
	}
	out, err := f.git.runCtx(ctx, project, Credential{}, "rev-list", "--count", prHead+"..HEAD")
	if err != nil {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return 0, false
	}
	f.factoryKeepUnpushed(project, head, prHead, n)
	return n, true
}

// factoryCachedUnpushed answers a count already taken between these two heads,
// and whether it is there.
func (f *Fleet) factoryCachedUnpushed(project, head, prHead string) (int, bool) {
	f.unpushedMu.Lock()
	defer f.unpushedMu.Unlock()
	entry, ok := f.unpushed[project]
	if !ok || entry.head != head || entry.prHead != prHead {
		return 0, false
	}
	return entry.count, true
}

// factoryKeepUnpushed keeps a count, replacing whatever the checkout held
// before: one entry per checkout, so a busy host's journal cannot grow it by
// polling.
func (f *Fleet) factoryKeepUnpushed(project, head, prHead string, count int) {
	f.unpushedMu.Lock()
	defer f.unpushedMu.Unlock()
	if f.unpushed == nil {
		f.unpushed = make(map[string]factoryUnpushed)
	}
	f.unpushed[project] = factoryUnpushed{head: head, prHead: prHead, count: count}
}

// factoryUnpushed is one checkout's kept count and the two heads it was taken
// between: the checkout's HEAD, and the head the delivery pull request carries.
type factoryUnpushed struct {
	head   string
	prHead string
	count  int
}

// factoryStatusReader is what the status routes need of the factory service. It
// is asked of the concrete API rather than added to FactoryAPI, so a transport
// that only serves the journal routes — and every fake that stands in for one —
// keeps implementing FactoryAPI unchanged, and the routes answer empty statuses
// for it.
//
// Status is the one item's answer, and the full read is the same function run
// over the journal: a client that reads one item after its frame cannot be told
// something the poll would contradict (fast statuses spec D1).
type factoryStatusReader interface {
	Statuses(context.Context) FactoryStatuses
	Status(ctx context.Context, id string) (FactoryItemStatus, error)
}

// statusNow is the instant a served `next` is derived at.
//
// It is the controller's clock whenever there is one, because the controller
// derives the same step from the same item at its own clock: a retry's refusal
// reads factoryResumeTo at c.now() before the route answers what that retry
// would continue into. Deriving at a second instant would let the note a
// client prints and the rule that enforces it disagree by a tick, and a clock a
// test pins pins the route with it. A transport with no controller — an older
// or narrower one — reads the wall clock, which is all it has.
func (a *factoryAPI) statusNow() time.Time {
	if a.controller != nil && a.controller.now != nil {
		return a.controller.now()
	}
	return time.Now().UTC()
}

// Statuses derives one status per item the factory holds (legibility spec D1).
//
// It is computed on request from three local sources only: the journal record,
// the controller's last observation of the item, and local git in the worker's
// retained checkout. It makes no forge call, so a Studio poll never spends
// GitHub quota, and it stores nothing, so the route can never disagree with the
// journal it describes.
func (a *factoryAPI) Statuses(ctx context.Context) FactoryStatuses {
	out := FactoryStatuses{Statuses: map[string]FactoryItemStatus{}}
	if a == nil || a.store == nil {
		return out
	}
	now := a.statusNow()
	// The journal's items are read once, and the same view is what every
	// item's admitted actions are probed against: approving or discarding one
	// item reads the queue the others make, and the pass must not see two
	// different journals.
	all := a.store.List()
	queue := a.controller.queueContextFor(all)
	for _, item := range all {
		if st, ok := a.factoryItemStatus(ctx, item, queue, now); ok {
			out.Statuses[item.ID] = st
		}
	}
	return out
}

// Status derives one item's status, the same answer the full read carries for
// it (fast statuses spec D1).
//
// It is the same function the full read calls per item, so the two cannot
// disagree: a client that reads one item after its frame is told exactly what
// the next poll will say for that item. The item is read with the journal it
// sits in, because the admitted actions are probed against the queue the other
// items make.
//
// An unknown id, or an item with no status line, is ErrFactoryNotFound: a
// discarded draft never ran, so it has no step, worker or checkout to describe
// and the full read omits it (spec 1 D4). Answering a zero status for it would
// draw a settled line for an item that has none.
func (a *factoryAPI) Status(ctx context.Context, id string) (FactoryItemStatus, error) {
	if a == nil || a.store == nil {
		return FactoryItemStatus{}, ErrFactoryUnavailable
	}
	item, _, err := a.store.GetWithSizes(id)
	if err != nil {
		return FactoryItemStatus{}, err
	}
	// The queue is read from the hot list, as the full statuses read is, and
	// through the controller directly so a server built without one still
	// answers the same entry: an archived item is answered by id, and the
	// queue is every live item beside it (spec D2).
	queue := a.controller.queueContextFor(a.store.List())
	st, ok := a.factoryItemStatus(ctx, item, queue, a.statusNow())
	if !ok {
		return FactoryItemStatus{}, ErrFactoryNotFound
	}
	return st, nil
}

// factoryItemStatus derives one item's status line, and reports whether the
// item has one at all.
//
// It is the body both the full read and the single-item route call, so the two
// answers are one answer. queue is what the queue's reasons derived once for
// this read — the journal snapshot, the host's gates and the waits the
// scheduler remembers — so the admitted actions and the wait are read from one
// journal rather than re-read per item.
func (a *factoryAPI) factoryItemStatus(ctx context.Context, item FactoryItem, queue *factoryQueueContext, now time.Time) (FactoryItemStatus, bool) {
	if item.State == "discarded" {
		// A discarded draft never ran, so there is no step, worker or
		// checkout to describe. It has no status line (spec 1 D4).
		return FactoryItemStatus{}, false
	}
	next := factoryResumeTo(item, now)
	priority := queue.priorities()[item.ID]
	blockedQueuedCount, blockedQueuedIDs := queue.blockedQueued(item.ID)
	st := FactoryItemStatus{
		ItemID:            item.ID,
		Cause:             factoryStopCause(item),
		Next:              next,
		NextRound:         factoryNextRound(item, next),
		RetryNeedsRounds:  factoryRetryNeedsRounds(item, next),
		RetryNeedsMerges:  factoryRetryNeedsMerges(item, next),
		RetryBrief:        factoryRetryBrief(item),
		Actions:           factoryAdmittedActions(item, nil, queue.itemsFunc(), now),
		Priority:          priority.Own,
		EffectivePriority: priority.Effective,
		InheritedFrom:     priority.InheritedFrom,
		// The route the implementer turn runs on, when its approved pool
		// admitted it on one (factory provider pools design).
		Route:              factoryItemPoolRoute(item),
		RouteReason:        factoryItemPoolReason(item),
		HostReach:          queue.hostReach(item),
		BlockedQueuedCount: blockedQueuedCount,
		BlockedQueuedIDs:   blockedQueuedIDs,
	}
	if item.Hold != nil {
		ownerActor := item.Hold.Owner
		if factoryHoldOwnerUnnamed(*item.Hold) {
			// An unnamed owner cannot be probed as itself: the caller that
			// may let it go or extend it is an unidentified one (design D1).
			ownerActor = contract.Actor{Kind: contract.ActorUnidentified}
		}
		owner := &factoryPrincipal{Actor: ownerActor}
		// A signed-in caller who is not the owner: no caller at all is refused
		// every hold command; an unidentified caller may release a hold with no
		// name, which a named caller may not; and a client with no name owns no
		// hold.
		stranger := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorClient}}
		st.Actions = factoryAdmittedActionsBy(item, nil, queue.itemsFunc(), now, stranger)
		st.OwnerActions = factoryAdmittedActionsBy(item, nil, queue.itemsFunc(), now, owner)
		st.Handover = factoryHoldHandover(item)
	}
	if continuing, ok := factoryContinuing(item); ok {
		// The item is working through a hand-back: the status line says how
		// much of the plan is left rather than showing a finished round.
		st.Continuing = continuing
	}
	live := false
	if a.fleet != nil {
		for _, w := range item.Workers {
			if _, err := a.fleet.runtimeForAgent(w.AgentID); err == nil {
				live = true
				break
			}
		}
	}
	st.Actions = factoryKeepStopWorker(st.Actions, live)
	st.OwnerActions = factoryKeepStopWorker(st.OwnerActions, live)
	// The stop is told plainly from the actions the item admits now, so its
	// recommendation is one the status offers and never one it refuses; the
	// need view is this read's own snapshot, so a need_conflict says it is
	// waiting on a need the factory still owns (factory decision cards R1).
	st.Explain = factoryExplain(item, st.Actions, queue.needView())
	if a.fleet != nil {
		st.Worker, st.CheckoutHead, st.Unpushed, st.UnpushedKnown = a.fleet.factoryWorkerFacts(ctx, item)
		var pause *contract.FactoryPause
		if a.controller != nil {
			pause = a.controller.factoryPause()
		}
		st.Held = a.fleet.factoryHold(item, pause)
	}
	if a.controller != nil {
		st.WaitingOn, st.WaitingSince = queue.waitingOn(item, now)
		if item.Decision == nil && st.WaitingOn == contract.FactoryWaitingForge {
			if rec, ok := a.controller.forgeWaitRecord(item.ID); ok {
				st.WaitingReason = rec.reason
				if !rec.since.IsZero() {
					st.WaitingSince = rec.since
				}
			} else if factoryUsesForge(item) {
				if ref, ok := a.controller.tokenRefusal(item.RepoID); ok {
					st.WaitingReason = tokenRefusedReason(ref.forge)
					if !ref.since.IsZero() {
						st.WaitingSince = ref.since
					}
				}
			}
		}
		if next == "" && st.WaitingOn == contract.FactoryWaitingNeed {
			if id, paused := factoryPausedNeed(queue.needView(), item); paused {
				// The item waits on a need that is paused: the status says
				// which need it is and offers resume, rather than leaving the
				// person to read it from the queue's reason (factory pause
				// and close D5).
				st.WaitingReason = factoryNeedPausedReason(queue.needView(), id)
			}
		}
		if next == "" && st.WaitingOn == contract.FactoryWaitingNeed {
			if id, held := factoryHeldNeed(queue.needView(), item); held {
				st.WaitingReason = factoryNeedHeldReason(queue.needView(), id)
			}
		}
		if st.WaitingOn == contract.FactoryWaitingNeed || st.WaitingOn == contract.FactoryWaitingNotAlongside {
			// The queue names the items a need or a not-alongside wait waits
			// for, so the status carries them (design D3).
			_, st.WaitingItems = queue.waiting(item)
			if len(st.WaitingItems) == 0 && st.WaitingOn == contract.FactoryWaitingNeed {
				// A finished item the queue names no need for still waits for
				// the needs that keep it from ready (W1).
				st.WaitingItems = queue.readyNeeds(item)
			}
		}
		if next == "" && st.WaitingOn == contract.FactoryWaitingNeed && st.WaitingReason == "" {
			if ids := queue.readyNeeds(item); len(ids) > 0 {
				// A held or paused need has said more above and wins.
				st.WaitingReason = readyNeedsReason(queue.needView(), ids)
			}
		}
		// The plan change the person has to answer travels with the status so
		// a client opens the one thing being asked without reading the item's
		// whole proposal history (plan change review plan, task 1). It is
		// reported whether or not it is what the item waits on: an item can
		// hold a decision and a plan change at once, and both are the person's.
		st.PendingRevision = factoryPendingPlanChange(item)
		if next == "" && st.WaitingOn == contract.FactoryWaitingWorker {
			if reason := factoryCollectingTurn(item); reason != "" {
				// The recovery pass is collecting a live worker's turn that
				// kept running through a restart: the item waits on its worker
				// and not on the person, and says so while the turn finishes.
				st.WaitingReason = reason
			} else if queue.checksAnswered(item, st.WaitingSince, now) {
				// The scheduler owes the item its next step: its checks
				// answered and the derivation made no step. The status says
				// what it is about to do rather than leaving the person to
				// guess (design D6).
				st.WaitingReason = checksAnsweredReason(item)
			}
		}
		// The request the worker is parked on travels with the status the
		// item page already reads, so a person answers it there and the
		// card leaves on the next read that no longer reports it. An item
		// holding its own decision asks through that, not through the
		// worker's request.
		if st.WaitingOn == contract.FactoryWaitingChecks && item.State == "checking" {
			if check, ok := queue.optionalCheck(item); ok {
				oc := &contract.FactoryOptionalCheck{Key: check.Key, URL: check.URL}
				expected, _ := factoryRequiredChecks(item)
				if len(expected) > 0 && check.StartedAt != nil && !check.StartedAt.IsZero() {
					until := check.StartedAt.Add(factoryOptionalPendingLimit)
					oc.Until = &until
				}
				st.OptionalCheck = oc
			}
		}
		if st.WaitingOn == contract.FactoryWaitingPerson && item.Decision == nil {
			st.Asks = a.controller.factoryWorkersAsking(item)
			// The awaited check is named only when it is the sole wait: a
			// worker ask or a plan change waiting for the person is the thing
			// they answer, and the contract says awaitedCheck is nil otherwise.
			if item.State == "checking" && len(st.Asks) == 0 && st.PendingRevision == nil {
				if check, ok := queue.awaitedCheck(item); ok {
					st.AwaitedCheck = &contract.FactoryAwaitedCheck{
						Name:   check.Key.Name,
						Detail: check.Awaits,
						URL:    check.URL,
					}
				}
			}
		}
		if obs, at, ok := a.controller.LastObservation(item.ID); ok {
			if obs.PR != nil {
				st.Mergeable = obs.PR.Mergeable
			}
			st.ObservedAt = at
		}
	}
	return st, true
}

// factoryHold reports whether a drain is what keeps the item's next step from
// starting.
//
// While a restart drain holds admission the controller leaves every effect it
// would dispatch as the journal has it: prepared, not dispatched. The item's
// state does not move, so a client that reads the state alone sees "implementing"
// for an item that has nothing running. The hold is the fact that distinguishes
// the two, and it is derived from what the gate and the journal say now rather
// than stored: it ends the moment admission reopens, on this daemon or on the one
// that replaces it.
//
// An item that waits for a person (a decision) is held by that, not by the
// deploy, and an item that has ended has no next step.
//
// An item whose next worker turn a provider's plan holds back is held by that
// reading instead: nothing is journalled for it, so its state alone reads as
// work in progress, and the hold is what says it is waiting for a window to
// reset (subscription usage design U6, plan 4 decision 2).
//
// A person's pause holds the item next: a live drain wins over it, because it
// names the operation that blocks and carries the id a client needs, so a
// paused factory reports the deploy while one is in flight and the pause after
// it ends. The pause wins over a provider's plan, which only says when a turn
// could start, while the pause says no step starts at all.
func (f *Fleet) factoryHold(item FactoryItem, pause *contract.FactoryPause) *contract.FactoryHold {
	if held := f.drainHold(item); held != nil {
		return held
	}
	if held := factoryPauseHold(item, pause); held != nil {
		return held
	}
	return f.providerHold(item)
}

// factoryPauseDetail is the hold's one line about the pause.
func factoryPauseDetail(pause *contract.FactoryPause) string {
	by := pause.By
	if by == "" {
		by = "operator"
	}
	if pause.Reason == "" {
		return "Paused by " + by
	}
	return "Paused by " + by + ": " + pause.Reason
}

// factoryPauseHold is the hold a person's pause puts on the item's next step,
// or nil when the factory is not paused or the item has no step to hold.
func factoryPauseHold(item FactoryItem, pause *contract.FactoryPause) *contract.FactoryHold {
	if pause == nil || !factoryOwnsState(item.State) || item.State == "stopping" || item.Decision != nil {
		return nil
	}
	step, ok := factoryHoldStep(item)
	if !ok {
		return nil
	}
	return &contract.FactoryHold{Reason: contract.FactoryHoldPaused, Step: step, Detail: factoryPauseDetail(pause)}
}

// drainHold is the hold a daemon's restart drain puts on the item's next step,
// or nil when no drain holds admission.
func (f *Fleet) drainHold(item FactoryItem) *contract.FactoryHold {
	d := f.drainOwners()
	if d == nil || !d.busy() || !factoryOwnsState(item.State) || item.State == "stopping" || item.Decision != nil {
		return nil
	}
	step, ok := factoryHoldStep(item)
	if !ok {
		return nil
	}
	return &contract.FactoryHold{
		Reason:  contract.FactoryHoldDaemonUpdate,
		Step:    step,
		DrainID: d.c.Status().OperationID,
	}
}

// providerHold is the hold a fresh plan reading puts on the item's next worker
// turn, naming the provider and when the window that is full resets, or nil
// when no reading holds it (plan 4 decisions 2 and 7).
func (f *Fleet) providerHold(item FactoryItem) *contract.FactoryHold {
	if f == nil || f.factory == nil {
		return nil
	}
	hold, ok := f.factory.providerLimitWait(item)
	if !ok {
		return nil
	}
	return &contract.FactoryHold{
		Reason:   contract.FactoryHoldProviderLimit,
		Step:     hold.step,
		Provider: hold.provider,
		Until:    hold.until,
		Share:    hold.share,
	}
}
