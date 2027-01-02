package bridge

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

var ErrFactoryInvalidResult = errors.New("factory worker result invalid")

// ErrFactoryTurnEndedNoReport marks a collection of a turn the journal proves
// ended — it is the session's last turn and nothing is running — whose workspace
// left no new final report behind. The collection proved the turn ended without a
// report, so the controller settles the step through the bounded stall
// re-dispatch rather than leaving it dispatched as a collection that proved
// nothing (factoryNoNewReport) does. It still wraps ErrFactoryInvalidResult, so
// every other caller classifies it as before.
var ErrFactoryTurnEndedNoReport = fmt.Errorf("%w: the turn ended without a report", ErrFactoryInvalidResult)
var ErrFactoryWorkerFailed = errors.New("factory worker turn failed")
var ErrFactoryRefused = errors.New("factory effect refused before dispatch")
var ErrFactoryUncertain = errors.New("factory effect outcome uncertain")

// factoryStopOwnershipChanged is the stop reason a set_ready carries when the pull
// request it was about to mark ready is no longer the one the round stands on: its
// identity, branch, base or head moved outside factory ownership. It is the one
// refusal of that step that is a conflict, which is what keeps `conflict` meaning
// ownership and nothing else (design D2): every other refusal the step can make
// names its own cause.
const factoryStopOwnershipChanged = "ownership_changed"

// ErrFactoryYielded is a worker turn the operator asked to pause: the turn ended
// with `cancelled` because the drain's yield was recorded on it, not because it
// failed (fast restart 5, R5). The step is neither completed nor failed — its
// round and the checkout's work stay — and the controller settles it as
// `yielded` with a parked worker that resumes into the same kind of step.
var ErrFactoryYielded = errors.New("factory worker turn yielded at a safe point")

// ErrFactoryNotStarted marks a dispatch the worker's own process refused before it
// admitted the turn: the owner's drain gate answered the typed daemon_draining
// (acpwire.CodeDraining) and ran nothing. It is also what a worker turn whose
// context was cancelled before its prompt was sent reports — a daemon restart
// mid-step that had not reached the prompt yet, such as an OCR pass. It is
// definite, unlike an error that arrives after the prompt may have been
// admitted, so the controller returns the effect to the state the scheduler
// dispatches from instead of calling its outcome uncertain and asking a person
// (docs/daemon/durable-restart-drain.md, "Work that gets to finish").
var ErrFactoryNotStarted = errors.New("factory effect not started: the worker's process is draining")

// factoryDrainRefusedWire is the text a worker's refused dispatch carried in the
// journal before the refusal had a type: the bridge's JSON-RPC error rendering of
// the daemon_draining refusal (acpwire.DrainRefusalError, sent as code -32000
// "server error: <message>"). An effect journalled uncertain with this text in
// its recovery event is that refusal and nothing else, because only the drain
// gate, before it admits a turn, answers with it. It is the only evidence such an
// item still holds, so it is matched whole.
const factoryDrainRefusedWire = "jsonrpc error -32000: server error: the process is draining: new work is refused until the drain is withdrawn"

type FactoryEffects interface {
	Execute(context.Context, FactoryItem, FactoryEffect) (FactoryOutcome, error)
	Observe(context.Context, FactoryItem) (FactoryObservation, error)
}
type factoryEffects struct {
	fleet   *Fleet
	workers *factoryWorkers
	git     *factoryGit
	hosts   map[string]factoryHost
	// hostOrder is the peer hosts in the order SetPeerHost registered them:
	// the order the operator listed them in, which placement's last tie-break
	// reads (multi-host factory design H5, choice order 3).
	hostOrder []string
	// publishResult is the home's push of a result a host produced. Nil uses
	// the home's own git; it is a seam so a test can observe the split.
	publishResult func(ctx context.Context, item FactoryItem, worker FactoryWorker, head, tree, expectedRemote string, lease bool) (string, string, error)
	openForge     func(context.Context, FactoryItem) (Repo, Forge, FactoryForge, Credential, error)
	// previewSource reads the preview-environment report a description
	// renders. It is a seam so a test can state the report without a forge.
	previewSource func(context.Context, Repo, PreviewFilter) (*PreviewReport, error)
	// freshTree reads the tree of a head a fresh run's means pushed, which
	// no worker checkout holds (design D6, fresh-ci-run). Nil uses the home's
	// own git; a test states the tree through this seam.
	freshTree func(ctx context.Context, item FactoryItem, head string) (string, error)
	// mergedTarget answers whether a new head is only a clean merge of the
	// item's target into the old one. Nil uses git's MergedTarget.
	mergedTarget func(ctx context.Context, item FactoryItem, oldHead, newHead string) bool
	// freshCommit pushes the empty commit that starts a fresh run on a forge that offers
	// none. Nil uses the home's own git; a test states the pushed head through this seam.
	freshCommit func(ctx context.Context, item FactoryItem, head, effectID string) (newHead, tree string, err error)
	// prePublish runs one approved verification profile before a push. Nil uses
	// session/verification_run on the worker's own session; a test states the
	// typed evidence through this seam.
	prePublish factoryPrePublishExecutor
	// acceptance runs one approved acceptance criterion against the committed
	// candidate. Nil uses session/verification_run on the worker's own session;
	// a test states the typed evidence through this seam.
	acceptance factoryAcceptanceExecutor
	// pictures runs a project's picture review and answers with its check. Nil
	// means no picture review, so adapters built as literals in tests are
	// unchanged.
	pictures *factoryPictureReviews
	// markChecks stamps what is known about pending checks on evidence just
	// read from the forge. Nil stamps nothing.
	markChecks func(item FactoryItem, ci *FactoryCI)
}

func NewFactoryEffects(fleet *Fleet) FactoryEffects {
	fx := &factoryEffects{fleet: fleet, workers: newFactoryWorkers(fleet), git: newFactoryGit(fleet)}
	fx.hosts = map[string]factoryHost{factoryHostLocal: fx.localHost()}
	return fx
}

// localHost builds the local implementation around whatever the adapter holds.
// Effects adapters constructed as literals in tests have no hosts map; they
// still read through the local host, which is the one implementation plan 2
// ships (design H2, decision 3).
func (f *factoryEffects) localHost() factoryHost {
	h := newFactoryLocalHost(f.fleet, f.workers, f.git)
	h.runPrePush = f.factoryRunPrePushForPush
	return h
}

// setPictureStore hands the store of picture bytes to every git the effects'
// local host reads through, so the seed can commit an approved picture beside
// the plan (pictures P2) and a completed turn can collect its rendered screens
// (pictures P3, P4).
func (f *factoryEffects) setPictureStore(p *factoryPictureStore) {
	if f == nil || p == nil {
		return
	}
	if f.git != nil {
		f.git.pictures = p
	}
	if f.workers != nil {
		f.workers.pictures = p
	}
	for _, h := range f.hosts {
		if local, ok := h.(*factoryLocalHost); ok && local.git != nil {
			local.git.pictures = p
		}
	}
}

// setMarkChecks installs the controller's stamp for evidence read from the
// forge. A nil fn stamps nothing.
func (f *factoryEffects) setMarkChecks(fn func(item FactoryItem, ci *FactoryCI)) {
	if f == nil {
		return
	}
	f.markChecks = fn
}

// CheckpointWorkerWorktree commits a stalled worker's uncommitted worktree
// changes to its effect's WIP ref, leaving the worker's branch untouched. It is
// the seam the controller calls from the stream-stalled settlement path before
// the retry is journalled.
func (f *factoryEffects) CheckpointWorkerWorktree(ctx context.Context, item FactoryItem, worker FactoryWorker, effect FactoryEffect) (string, error) {
	if f == nil || f.git == nil {
		return "", fmt.Errorf("factory: git unavailable")
	}
	return f.git.checkpointWorkerWorktree(ctx, item, worker, effect)
}

// SweepWorkerTmpFor reclaims worker temp space for a worker whose turn failed
// because a filesystem was full: the orphan and stale go-build sweep, and the
// failed attempt's own root (factory-worker-tmp, R4).
func (f *factoryEffects) SweepWorkerTmpFor(agentID string) {
	if f == nil || f.fleet == nil {
		return
	}
	f.fleet.SweepWorkerTmpFor(agentID)
}

// factoryHosts answers the host map the controller holds beside its effects.
func (f *factoryEffects) factoryHosts() map[string]factoryHost {
	if f == nil {
		return nil
	}
	if f.hosts != nil {
		return f.hosts
	}
	return map[string]factoryHost{factoryHostLocal: f.localHost()}
}

// factoryHostOrder answers the order the operator listed the home's peer hosts
// in, as SetPeerHost registered them (multi-host factory design H5, choice
// order 3). The local host is always read first, so it is not listed.
func (f *factoryEffects) factoryHostOrder() []string {
	if f == nil {
		return nil
	}
	return append([]string(nil), f.hostOrder...)
}

// hostFor resolves one host by id, defaulting an item from before placement to
// the local host.
func (f *factoryEffects) hostFor(hostID string) (factoryHost, error) {
	if hostID == "" {
		hostID = factoryHostLocal
	}
	if h := f.hosts[hostID]; h != nil {
		return h, nil
	}
	if hostID == factoryHostLocal {
		return f.localHost(), nil
	}
	return nil, fmt.Errorf("%w: unknown factory host %q", ErrFactoryRefused, hostID)
}

func (f *factoryEffects) hostForItem(item FactoryItem) (factoryHost, error) {
	return f.hostFor(factoryItemHost(item))
}

// hostForWorker resolves the host a worker runs on: its own recorded host when
// it has one, else the item's host, else the local host for a journal written
// before either was recorded.
func (f *factoryEffects) hostForWorker(item FactoryItem, worker *FactoryWorker) (factoryHost, error) {
	if worker != nil && worker.Host != "" {
		return f.hostFor(worker.Host)
	}
	return f.hostForItem(item)
}

// pushResult is the home's half of a publication: the host produced the
// result, and the home pushes it (design H2, decision 2). Locally the result
// is read in place and pushed from the checkout exactly as it always was
// (design H3, decision 3); from a peer it arrives as a bundle the home
// verifies and pushes from its own mirror (design H3, decision 2).
func (f *factoryEffects) pushResult(ctx context.Context, item FactoryItem, worker FactoryWorker, res factoryHostResult, base, expectedRemote string, lease bool) (string, string, error) {
	if f.publishResult != nil {
		return f.publishResult(ctx, item, worker, res.HeadSHA, res.TreeSHA, expectedRemote, lease)
	}
	if f.git == nil {
		return "", "", fmt.Errorf("factory: git unavailable")
	}
	if res.Bundle != nil {
		return f.git.pushHostResult(ctx, item, worker, res, base, expectedRemote, lease)
	}
	// Nothing travels from the local host (design H3, decision 3): a worker on
	// any other host must send its result as a bundle.
	if host := factoryWorkerHost(worker); host != factoryHostLocal {
		return "", "", fmt.Errorf("factory: host %s produced no result bundle", host)
	}
	return f.git.pushResult(ctx, item, worker, res.HeadSHA, res.TreeSHA, expectedRemote, lease)
}

// ensureHostMirror makes sure a host's mirror of the item's repository holds
// the commits an operation is about to need, before the home asks the host to
// spawn or resume against them (design H3, decision 1). Nothing travels to the
// local host: its mirror is the home's own, and the home's own fetch already
// makes the commit visible where a checkout is cut (decision 3).
func (f *factoryEffects) ensureHostMirror(ctx context.Context, hostID string, item FactoryItem, wanted ...string) error {
	if hostID == "" || hostID == factoryHostLocal || f.fleet == nil || f.fleet.git == nil {
		return nil
	}
	host, err := f.hostFor(hostID)
	if err != nil {
		return err
	}
	return f.sendHostBundle(ctx, host, item, wanted)
}

// factoryHostWantedCommits names the commits a spawn or resume on a host may
// start from: the item's base, every round's base and head, and the head of
// each published pull request. A host's mirror must hold them before it is
// asked to start or restart a worker on any of them (design H3, decision 1).
func factoryHostWantedCommits(item FactoryItem) []string {
	var out []string
	seen := map[string]bool{}
	add := func(sha string) {
		if !factoryCommitPattern.MatchString(sha) || seen[sha] {
			return
		}
		seen[sha] = true
		out = append(out, sha)
	}
	add(item.BaseSHA)
	for _, r := range item.Rounds {
		add(r.BaseSHA)
		add(r.HeadSHA)
	}
	for _, pr := range item.PRs {
		add(pr.HeadSHA)
	}
	return out
}

// sendHostBundle asks the host what tips its mirror holds, makes one bundle of
// what it lacks for the wanted commits, and hands it to the host, which
// verifies and fetches it (design H3, decision 1). A host that already holds
// every wanted commit gets no bundle at all.
func (f *factoryEffects) sendHostBundle(ctx context.Context, host factoryHost, item FactoryItem, wanted []string) error {
	if item.RepoID == "" {
		return nil
	}
	wants := map[string]string{}
	for _, sha := range wanted {
		if !factoryCommitPattern.MatchString(sha) {
			continue
		}
		wants["refs/marshal/factory/want/"+sha] = sha
	}
	if len(wants) == 0 {
		return nil
	}
	tips, err := host.MirrorTips(ctx, item)
	if err != nil {
		return factoryHostBundleError(fmt.Errorf("host mirror tips: %w", err))
	}
	mirror := f.fleet.mirrorDirForSource(item.RepoID)
	// The home's mirror is shared with every fetch, push and other bundle, so
	// the offer's reads of it and the temporary refs the bundle is made from
	// are held under its lock, as receiving a result holds its own.
	offer, res, err := func() (factoryBundleOffer, factoryBundleResult, error) {
		mu := f.fleet.git.mirrorMutex(mirror)
		mu.Lock()
		defer mu.Unlock()
		// The limit is the host's own bundleLimit setting. In plan 3 the host's
		// settings are this daemon's; a peer sends its own with its tips in plan 4.
		offer, err := factoryOfferBundle(ctx, f.fleet.git, mirror, tips, wants, f.fleet.factoryBundleLimit())
		if err != nil || offer.empty() {
			return offer, factoryBundleResult{}, err
		}
		res, err := factoryWriteBundle(ctx, f.fleet.git, mirror, offer, f.fleet.stateDir)
		return offer, res, err
	}()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrFactoryRefused, err)
	}
	if offer.empty() {
		return nil
	}
	defer func() { _ = res.Body.Close() }()
	if err := host.ReceiveBundle(ctx, item, res); err != nil {
		return factoryHostBundleError(fmt.Errorf("host refused the bundle: %w", err))
	}
	return nil
}

// factoryHostBundleError classifies a host bundle call's error: a host that
// could not be reached, and an outcome the answer left unknown, stay what
// they are, because the controller settles those through recovery; a plain
// refusal is a refusal.
func factoryHostBundleError(err error) error {
	if errors.Is(err, ErrFactoryUncertain) || errors.Is(err, ErrFactoryUnreachable) {
		return err
	}
	return fmt.Errorf("%w: %v", ErrFactoryRefused, err)
}

// drainAccount is the fleet whose drain account this adapter's launches reserve
// against, or nil when it has no bridge behind it (a test's scripted adapter).
//
// The controller reaches the account through this seam rather than through a
// second copy of the fleet, so an adapter that has none — every test double —
// dispatches exactly as it did before the coordinator existed.
func (f *factoryEffects) drainAccount() *Fleet {
	if f == nil {
		return nil
	}
	return f.fleet
}

// FactoryBootID names the process generation this adapter dispatches under, so
// an effect can record which boot sent it. It reads the daemon's drain
// coordinator, which is where the activation that launched this process
// journalled the boot id. A fleet with no coordinator — a test's, or a build
// serving without durable restarts — names nothing, and every effect stays
// bootless: no boot is no proof, which is the safe direction.
func (f *factoryEffects) FactoryBootID() string {
	if f == nil || f.fleet == nil {
		return ""
	}
	d := f.fleet.drainOwners()
	if d == nil {
		return ""
	}
	return d.bootID
}

// factoryBridgeEffects are the effect kinds the bridge runs itself, in seconds:
// a seed, a push, a pull request, a stack, a restack, an update. They are the
// effects a restart drain keeps admitting while something longer holds it (R6),
// and the set is deliberately explicit.
//
// `restack` and `update` are the same class of work — the bridge replays the
// item onto a base its needs moved to, or merges a target that moved into it,
// and publishes the result — so a drain that admits one must admit the other.
// The effect catalogue grows (both of these arrived after the first draft), and a
// kind is only admitted here by being named here: `TestBridgeEffectKinds` names
// every one, so a new kind is a decision rather than an omission.
//
// `spawn` is not one of them: it starts an agent, which a drain must not do. And
// a worker's turn — `implement`, `review`, a continuation, a resume — is not
// either: it goes through the ordinary gate, because a turn is exactly the work a
// full drain waits for. Nor are `park`, `resume` or the pull-request state flips:
// they change an agent's or a forge record's state rather than making progress,
// and a drain is entitled to hold them.
var factoryBridgeEffects = map[string]bool{
	"seed":      true,
	"publish":   true,
	"create_pr": true,
	"stack":     true,
	"restack":   true,
	"update":    true,
	"rerun":     true,
	"freshrun":  true,
}

// admitDispatch reserves one Factory effect before the journal turns it from
// prepared into dispatched.
//
// The reservation names the effect rather than a worker: at this moment there
// may be no worker at all (a spawn creates one), so the coordinator sees an
// admission reservation of its own, which is exactly the work that would
// otherwise be invisible to a drain. It is released only once the outcome is the
// journal's, which is what "keep ownership until a durable outcome" means here.
//
// A bridge-run effect asks through the shorter admission, so a drain that is
// waiting on a worker turn does not also stop the push that would let the item
// reach CI. Every other effect — and a spawn above all — takes the ordinary gate.
func (f *factoryEffects) admitDispatch(item FactoryItem, e FactoryEffect) (*drainReservation, error) {
	fleet := f.drainAccount()
	if fleet == nil {
		return nil, nil
	}
	key := intakeKey{Surface: intakeSurfaceFactory, ID: item.ID + "/" + e.ID}
	if factoryBridgeEffects[e.Kind] {
		return fleet.admitShortEffect(key, e.Kind)
	}
	// A worker's turn runs inside its agent, which a hand-over keeps running, so
	// its reservation is carried over rather than waited for (fast restart, R3,
	// Decision 3). A spawn is not: it is the bridge creating a process, and it
	// still holds.
	if factoryTurnEffectKinds[e.Kind] && e.Kind != "spawn" {
		return fleet.admitCarriedEffect(key)
	}
	return fleet.admitEffect(key)
}

// admitContinuation reserves the dependent worker prompt a settled delegated
// turn hands back, using the coordinator's transfer rule because it crosses from
// the live turn to the worker that will run it.
//
// The destination is the worker's own owner, and the same owner is the parent:
// the prompt continues the turn that owner just finished. The coordinator
// invalidates that owner's empty acknowledgement in the same step, so a child
// that reported itself settled a moment ago is not counted as settled while the
// continuation is in flight to it.
func (f *factoryEffects) admitContinuation(item FactoryItem, e FactoryEffect) (*drainReservation, error) {
	fleet := f.drainAccount()
	if fleet == nil || e.Delegated == nil {
		return nil, nil
	}
	key := intakeKey{Surface: intakeSurfaceContinuation, ID: item.ID + "/" + e.ID + "/" + e.Delegated.ContinuationID}
	owner := fleet.drainOwnerForAgent(e.Delegated.WorkerID)
	if owner == "" {
		// The worker keeps no child of its own — a parked or completed agent. The
		// prompt still runs on its session, so the reservation names the
		// continuation itself rather than a process nobody can ask.
		return fleet.admitEffect(key)
	}
	return fleet.admitTransfer(key, owner, owner, "factory continuation "+e.Delegated.ContinuationID)
}

// releaseDispatch hands one dispatch's reservation back, once its outcome is
// durable.
func (f *factoryEffects) releaseDispatch(res *drainReservation) {
	if fleet := f.drainAccount(); fleet != nil {
		fleet.settleEffect(res)
	}
}

// factoryForgeNamer names the forge a factory item's repository uses, in the
// words its refusal messages use. An effects adapter that offers none leaves
// the controller with a generic name.
type factoryForgeNamer interface {
	ForgeName(FactoryItem) string
}

// ForgeName answers the forge's own name for the item's repository: GitHub,
// Gitea or Forgejo.
func (f *factoryEffects) ForgeName(item FactoryItem) string {
	if f == nil || f.fleet == nil || f.fleet.ws == nil {
		return ""
	}
	repo, ok := f.fleet.ws.Repo(item.RepoID)
	if !ok {
		return ""
	}
	return factoryForgeDisplayName(repo.Forge)
}

// factoryForgeDisplayName is the forge kind in the words the factory's
// messages use.
func factoryForgeDisplayName(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "github":
		return "GitHub"
	case "gitea":
		return "Gitea"
	case "forgejo":
		return "Forgejo"
	case "":
		return "The forge"
	}
	return strings.ToUpper(kind[:1]) + kind[1:]
}

func (f *factoryEffects) forge(ctx context.Context, item FactoryItem) (Repo, Forge, FactoryForge, Credential, error) {
	if f.openForge != nil {
		return f.openForge(ctx, item)
	}
	if f.fleet == nil {
		return Repo{}, nil, nil, Credential{}, fmt.Errorf("%w: fleet unavailable", ErrFactoryRefused)
	}
	repo, ok := f.fleet.ws.Repo(item.RepoID)
	if !ok {
		return Repo{}, nil, nil, Credential{}, fmt.Errorf("%w: %w", ErrFactoryRefused, ErrUnknownRepo)
	}
	base, cred, err := f.fleet.forgeFor(ctx, repo)
	if err != nil {
		return Repo{}, nil, nil, Credential{}, err
	}
	factory, err := FactoryForgeFor(base)
	if err != nil {
		return repo, base, factory, cred, err
	}
	// A forge whose server cannot tell a conflict from a value it has not
	// computed asks the factory's own checkout (design F4). The forge is built
	// per call, so the answer is bound to this item's repository and to git as
	// the bridge has it now.
	if f.git != nil {
		SetFactoryConflictConfirmation(base, func(ctx context.Context, head, baseSHA string) (bool, error) {
			return f.git.ConfirmsConflict(ctx, item, head, baseSHA)
		})
	}
	return repo, base, factory, cred, nil
}

// preview resolves the preview-environment source the description reads,
// defaulting to the fleet exactly as forge defaults to it.
func (f *factoryEffects) preview(ctx context.Context, repo Repo, filter PreviewFilter) (*PreviewReport, error) {
	if f.previewSource != nil {
		return f.previewSource(ctx, repo, filter)
	}
	if f.fleet == nil {
		return nil, fmt.Errorf("%w: fleet unavailable", ErrFactoryRefused)
	}
	return f.fleet.PreviewEnvironments(ctx, repo, filter)
}

// factoryPublishExpected is the remote head a publish of item may replace: the
// head its pull request was last published at, else the base of its newest
// round, else nothing (a first publish onto a branch that does not exist yet).
func factoryPublishExpected(item FactoryItem) string {
	expected := ""
	if len(item.Rounds) > 0 {
		expected = item.Rounds[len(item.Rounds)-1].BaseSHA
	}
	if len(item.PRs) > 0 {
		expected = item.PRs[len(item.PRs)-1].HeadSHA
	}
	return expected
}

// ObserveWorkers reads the item's workers from the fleet alone: which run, and
// whether their turns and active work are idle. It makes no forge API call, so
// the scheduler can ask it while the forge is paused.
func (f *factoryEffects) ObserveWorkers(ctx context.Context, item FactoryItem) (FactoryObservation, error) {
	host, err := f.hostForItem(item)
	if err != nil {
		return FactoryObservation{}, err
	}
	return host.ObserveWorkers(ctx, item)
}

// factoryExpectedChecksNeedAnotherApp reports whether the newest approval expects
// a check run of an app other than GitHub Actions, which a read replaced by
// Actions jobs cannot see.
func factoryExpectedChecksNeedAnotherApp(item FactoryItem) bool {
	if len(item.Approvals) == 0 {
		return false
	}
	expected, _ := factoryRequiredChecks(item)
	for _, k := range expected {
		if k.Kind == "check_run" && k.AppID != 0 && k.AppID != githubActionsAppID {
			return true
		}
	}
	return false
}

func (f *factoryEffects) Observe(ctx context.Context, item FactoryItem) (FactoryObservation, error) {
	host, err := f.hostForItem(item)
	if err != nil {
		return FactoryObservation{}, err
	}
	o, err := host.Observe(ctx, item)
	if err != nil {
		return o, err
	}
	// The spawn-recovery scan lives in the host's Observe: a worker spawned on
	// another host must be recovered from that host's fleet, not the home's.
	repo, baseForge, forge, cred, err := f.forge(ctx, item)
	if err != nil {
		o.setError(err)
		return o, err
	}
	if _, rerr := FactoryCheckRerunnerFor(baseForge); rerr == nil {
		o.CheckReRunnable = true
	}
	if _, ferr := FactoryCheckFreshRunnerFor(baseForge); ferr == nil {
		o.CheckFreshRunnable = true
	} else if f.freshCommit != nil || f.git != nil {
		o.CheckFreshCommit = true
	}
	if item.Branch != "" && o.RemoteHead == "" && f.fleet.git != nil {
		gitRepo, ok := f.fleet.ws.Repo(item.RepoID)
		if !ok {
			return o, fmt.Errorf("%w: repository unavailable", ErrFactoryRefused)
		}
		head, e := f.fleet.git.remoteRef(ctx, cred, gitRepo.URL, item.Branch)
		if e != nil {
			o.setError(e)
		} else {
			o.RemoteHead = head
		}
	}
	// A stacked item's base was fixed when its stack was made, so the target
	// branch's head is never read for it: reading it would move the base a
	// round's review and diff stand on (spec §4.2, decision 5). A legacy item
	// has no stack, and its base is still the target branch's head.
	if item.BaseSHA == "" && item.Stack == nil && len(item.Approvals) > 0 && f.fleet.git != nil {
		sha, e := f.targetHead(ctx, item, repo, cred)
		if e != nil {
			o.setError(e)
		} else if sha != "" {
			o.BaseSHA = sha
		} else {
			o.BaseMissing = true
		}
	}
	if len(item.PRs) > 0 {
		p, e := forge.GetFactoryPR(ctx, repo, item.PRs[len(item.PRs)-1].Number, cred)
		if e != nil {
			o.setError(e)
		} else {
			o.PR = &p
			// The target branch's head is read only for a delivery PR that
			// conflicts with it, which is the one case that merges it. A read
			// that fails leaves it empty, and the item waits as it did before
			// the conflict was known to mean anything.
			if p.State == "open" && (p.Mergeable == "conflicting" || factoryConflictRepairOwed(item) || factoryUpdateAwaited(item)) && f.fleet.git != nil {
				if sha, e := f.targetHead(ctx, item, repo, cred); e == nil {
					o.TargetHead = sha
				}
			}
			o.BaseAdvance, o.BaseUnproven = f.baseAdvance(ctx, item, p, o.RemoteHead)
			o.HeadAdvance = f.headAdvance(ctx, item, p, o.RemoteHead)
			if advance := o.HeadAdvance; advance != nil {
				o.HeadMergedTarget = f.headMergedTarget(ctx, item, advance.From, advance.To)
			}
		}
	} else if item.Branch != "" {
		p, e := forge.FindFactoryPR(ctx, repo, item.Branch, factoryPRBase(item), cred)
		if e != nil {
			o.setError(e)
		} else {
			o.PR = p
		}
	}
	sha := o.RemoteHead
	if o.PR != nil {
		sha = o.PR.HeadSHA
	}
	if sha != "" {
		ci, e := forge.ObserveFactoryCI(ctx, repo, sha, cred)
		if e != nil {
			o.setError(e)
			return o, e
		}
		if ci.ChecksRefused != nil {
			if factoryExpectedChecksNeedAnotherApp(item) {
				o.setError(ci.ChecksRefused)
				return o, ci.ChecksRefused
			}
			ci.ChecksRefused = nil
		}
		if f.markChecks != nil {
			f.markChecks(item, &ci)
		}
		if f.pictures != nil {
			if check, ok := f.pictures.check(ctx, item, ci); ok {
				ci.Checks = append(ci.Checks, check)
			}
		}
		o.CI = &ci
	}
	// A round whose checks failed may be failing on the head of the branch its
	// delivery pull request merges into as well: read the same check there so
	// the item waits on that branch rather than starting a round (design D6).
	// An answer that cannot be read — no head, no reader, a failed read — leaves
	// TargetFailed empty, and the item goes back as today.
	if o.CI != nil && len(item.Rounds) > 0 && len(item.Approvals) > 0 && f.fleet.git != nil {
		r := item.Rounds[len(item.Rounds)-1]
		if r.HeadSHA != "" && o.CI.HeadSHA == r.HeadSHA {
			expected, acknowledged := factoryRequiredChecks(item)
			state, _ := EvaluateFactoryCI(*o.CI, expected, acknowledged)
			if state == "failed" || r.TargetWait != nil {
				o.TargetChecked = true
				if head, e := f.checkBaseHead(ctx, item, repo, cred); e == nil && head != "" {
					o.TargetCheckHead = head
					if reader, rerr := FactoryCheckReaderFor(baseForge); rerr == nil {
						for _, c := range factoryRoundFailedChecks(FactoryRound{HeadSHA: r.HeadSHA, CI: o.CI}) {
							if factoryPictureCheck(c.Key) {
								continue
							}
							conclusion, found, rerr := reader.ReadFactoryCheck(ctx, repo, head, c.Key, cred)
							if rerr != nil || !found {
								continue
							}
							if conclusion == "failure" || conclusion == "error" {
								o.TargetFailed = append(o.TargetFailed, c.Key)
							}
						}
					}
				}
			}
		}
	}
	return o, nil
}

// baseAdvance asks the bridge's git whether the base the forge reports for the
// item's delivery PR descends from the base the journal recorded, when that is
// the only way the pull request differs from the record
// (factoryBaseAdvanceCandidate). The question costs a refresh of the
// repository's mirror, so it is asked only where the answer can be used: on an
// item that is stopped on nothing and has no step in flight, which is the only
// state advanceFactory reads the pull request's base in. Once the base is
// recorded the candidate no longer holds, and nothing is asked again until the
// target moves under another publish. An answer git could not give (a refresh
// that failed, a commit the mirror lacks) is reported as unproven, which is not
// the same as disproved: the controller waits on it.
func (f *factoryEffects) baseAdvance(ctx context.Context, item FactoryItem, p FactoryPR, remoteHead string) (advance *FactoryBaseAdvance, unproven bool) {
	if f.git == nil || item.Decision != nil {
		return nil, false
	}
	if n := len(item.Effects); n > 0 && item.Effects[n-1].Status != "completed" {
		return nil, false
	}
	from, ok := factoryBaseAdvanceCandidate(item, p, remoteHead)
	if !ok {
		return nil, false
	}
	switch f.git.BaseDescent(ctx, item, from, p.BaseSHA) {
	case factoryBaseDescends:
		return &FactoryBaseAdvance{From: from, To: p.BaseSHA}, false
	case factoryBaseUnknown:
		return nil, true
	}
	return nil, false
}

// headAdvance asks the bridge's git whether the head the forge reports for the
// item's delivery PR descends from the head the journal recorded for it, when
// that is the one way the pull request differs from the record
// (factoryHeadAdvanceCandidate). It is the base's question asked of the head
// (design D2): a head that descends from the recorded one is a push on top of
// the factory's own work, which the factory adopts; a head that does not descend
// from it is the person's, and so is one git could not settle, so only a proof
// is answered here and the two noes fall to the ownership check as they always
// did. The question costs a refresh of the mirror, so it is asked only where the
// answer can be used: on an item that is stopped on nothing and has no step in
// flight.
func (f *factoryEffects) headAdvance(ctx context.Context, item FactoryItem, p FactoryPR, remoteHead string) *FactoryBaseAdvance {
	if f.git == nil || item.Decision != nil {
		return nil
	}
	if n := len(item.Effects); n > 0 && item.Effects[n-1].Status != "completed" {
		return nil
	}
	from, ok := factoryHeadAdvanceCandidate(item, p, remoteHead)
	if !ok {
		return nil
	}
	if f.git.HeadDescent(ctx, item, from, p.HeadSHA) != factoryBaseDescends {
		return nil
	}
	return &FactoryBaseAdvance{From: from, To: p.HeadSHA}
}

// targetHead reads the head of the item's approved target branch from the
// remote, the way the base of a queued item is read.
func (f *factoryEffects) targetHead(ctx context.Context, item FactoryItem, repo Repo, cred Credential) (string, error) {
	if len(item.Approvals) == 0 {
		return "", nil
	}
	// The URL is read from the repository the item names, never from whichever
	// record the forge resolved to: a forge seam may answer one without its ID.
	if repo.ID == "" {
		repo.ID = item.RepoID
	}
	return f.fleet.targetHead(ctx, repo, item.Approvals[len(item.Approvals)-1].Config.TargetBranch, cred)
}

// checkBaseHead reads the head of the branch the item's delivery pull request
// merges into, which is the commit a current run of its checks merged the
// item's head with. For a stacked item that is its stack's base branch. It is
// the target branch's head for an item with no stack, and also when the remote
// has no such base branch. An error is the read's own.
func (f *factoryEffects) checkBaseHead(ctx context.Context, item FactoryItem, repo Repo, cred Credential) (string, error) {
	if len(item.Approvals) == 0 {
		return f.targetHead(ctx, item, repo, cred)
	}
	branch := factoryPRBase(item)
	if branch == factoryTargetBranch(item) {
		return f.targetHead(ctx, item, repo, cred)
	}
	if repo.ID == "" {
		repo.ID = item.RepoID
	}
	head, err := f.fleet.targetHead(ctx, repo, branch, cred)
	if err != nil {
		return "", err
	}
	if head == "" {
		return f.targetHead(ctx, item, repo, cred)
	}
	return head, nil
}

// targetHead reads one branch's head from the repository's remote, through the
// bridge's own git runner. An empty branch is the repository's own. It is
// empty when the remote has no such branch: a branch that does not exist yet
// is not an error, and the caller decides what an absent head means.
func (f *Fleet) targetHead(ctx context.Context, repo Repo, branch string, cred Credential) (string, error) {
	if branch == "" {
		branch = repo.Branch
	}
	if branch == "" {
		return "", nil
	}
	if f == nil || f.git == nil {
		return "", fmt.Errorf("git is not available in this bridge")
	}
	url := repo.URL
	if f.ws != nil {
		if gitRepo, ok := f.ws.Repo(repo.ID); ok {
			url = gitRepo.URL
		}
	}
	return f.git.remoteRef(ctx, cred, url, branch)
}

// stackBase answers the commit a stacked item starts on, and the needs that
// could not be merged into one base (spec §4.2). One unmerged need's own head
// is the base and needs no work; several are merged in a scratch worktree of
// the repository's clone and pushed, so every later step reads the same commit;
// every need merged is the target branch's head, as an item with no needs has.
func (f *factoryEffects) stackBase(ctx context.Context, item FactoryItem) (string, []string, error) {
	if item.Stack == nil {
		return "", nil, fmt.Errorf("%w: stack plan missing", ErrFactoryRefused)
	}
	stack := *item.Stack
	switch stack.Kind {
	case factoryStackNeed:
		heads := factoryStackHeads(stack)
		if len(heads) != 1 {
			return "", nil, fmt.Errorf("%w: a need stack names %d heads", ErrFactoryRefused, len(heads))
		}
		return heads[0], nil, nil
	case factoryStackTarget:
		// Every need merged: the base is the target branch's head, read the way
		// a queued item's base has always been read.
		repo, cred, err := f.repoCred(ctx, item)
		if err != nil {
			return "", nil, err
		}
		sha, err := f.targetHead(ctx, item, repo, cred)
		if err != nil {
			return "", nil, fmt.Errorf("%w: target head: %v", ErrFactoryUncertain, err)
		}
		if sha == "" {
			return "", nil, fmt.Errorf("%w: the target branch has no head", ErrFactoryRefused)
		}
		return sha, nil, nil
	case factoryStackIntegration:
		heads := factoryStackHeads(stack)
		if len(heads) == 0 {
			return "", nil, fmt.Errorf("%w: an integration stack names %d heads", ErrFactoryRefused, len(heads))
		}
		// One unmerged need is enough when another has merged: MakeIntegrationBase
		// puts the target branch's head underneath it, because that is the only
		// place the merged need's work is (spec §4.3).
		if len(heads) < 2 && !factoryStackHasMerged(stack) {
			return "", nil, fmt.Errorf("%w: an integration stack names %d heads", ErrFactoryRefused, len(heads))
		}
		if f.git == nil {
			return "", nil, fmt.Errorf("%w: git unavailable", ErrFactoryRefused)
		}
		sha, conflict, err := f.git.MakeIntegrationBase(ctx, item, FactoryWorker{}, heads)
		if err != nil {
			return "", nil, fmt.Errorf("%w: integration base: %v", ErrFactoryUncertain, err)
		}
		if len(conflict) > 0 {
			return "", conflict, nil
		}
		return sha, nil, nil
	}
	return "", nil, fmt.Errorf("%w: unsupported stack kind %s", ErrFactoryRefused, stack.Kind)
}

// repoCred answers the repository and credential a base is made from, without
// opening a forge: a base is a git question, and a stack must work on a
// repository the forge cannot be recognised for.
func (f *factoryEffects) repoCred(ctx context.Context, item FactoryItem) (Repo, Credential, error) {
	if f.fleet == nil {
		return Repo{}, Credential{}, fmt.Errorf("%w: fleet unavailable", ErrFactoryRefused)
	}
	repo, ok := f.fleet.ws.Repo(item.RepoID)
	if !ok {
		return Repo{}, Credential{}, fmt.Errorf("%w: %w", ErrFactoryRefused, ErrUnknownRepo)
	}
	cred, err := f.fleet.creds.Resolve(ctx, DefaultOwnerID, repo.CredRef)
	if err != nil {
		return Repo{}, Credential{}, fmt.Errorf("%w: %v", ErrFactoryRefused, err)
	}
	return repo, cred, nil
}

func (f *factoryEffects) Execute(ctx context.Context, item FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	// The effect's identity travels with the context, so a peer host keys its
	// request by (origin, item, effect) (multi-host factory design H4).
	ctx = withFactoryEffect(ctx, e.ID)
	out := FactoryOutcome{EffectID: e.ID}
	// An acceptance evaluation runs through its verifier seam or the worker's
	// session, so its switch case is reachable without a fleet or forge: a
	// scripted circle that supplies the verifier needs neither.
	if f.fleet == nil && f.openForge == nil && e.Kind != "verify_criteria" {
		return out, fmt.Errorf("%w: fleet unavailable", ErrFactoryRefused)
	}
	switch e.Kind {
	case "verify_criteria":
		return f.verifyCriteria(ctx, item, e), nil
	case "spawn":
		host, err := f.hostForItem(item)
		if err != nil {
			return out, err
		}
		hostID := factoryItemHost(item)
		// The host's mirror holds the commits the worker will start on before
		// it is asked to start (design H3, decision 1).
		if err := f.ensureHostMirror(ctx, hostID, item, factoryHostWantedCommits(item)...); err != nil {
			return out, err
		}
		w, err := host.Spawn(ctx, item, e.WorkerRole, e.ID)
		if err != nil {
			return out, factorySpawnFailure(err)
		}
		out.Worker = &w
	case "seed":
		if e.Worker == nil {
			return out, fmt.Errorf("%w: seed worker missing", ErrFactoryRefused)
		}
		host, err := f.hostForWorker(item, e.Worker)
		if err != nil {
			return out, err
		}
		head, tree, err := host.Seed(ctx, item, *e.Worker)
		if err != nil {
			// A refusal changed nothing, so it is retryable; only a seed that
			// may have started writing keeps the uncertain classification.
			if errors.Is(err, ErrFactoryRefused) {
				return out, fmt.Errorf("seed: %w", err)
			}
			return out, fmt.Errorf("%w: seed: %v", ErrFactoryUncertain, err)
		}
		out.HeadSHA = head
		out.TreeSHA = tree
	case "publish":
		return f.executePublish(ctx, item, e, nil)
	case "create_pr":
		repo, base, forge, cred, err := f.forge(ctx, item)
		if err != nil {
			return out, fmt.Errorf("%w: %v", ErrFactoryRefused, err)
		}
		// A stacked item's delivery pull request is based on its stack's
		// branch, which is the target branch only when it needs nothing
		// (spec §4.2, decision 7).
		prBase := factoryPRBase(item)
		p, err := forge.FindFactoryPR(ctx, repo, item.Branch, prBase, cred)
		if err != nil {
			return out, fmt.Errorf("%w: lookup PR: %v", ErrFactoryUncertain, err)
		}
		if p == nil {
			_, err = base.CreatePR(ctx, repo, PRRequest{Title: item.Title, Body: "Factory plan and specification are seeded. Implementation is in progress.", Head: item.Branch, Base: prBase, Draft: true}, cred)
			if err != nil {
				p, _ = forge.FindFactoryPR(ctx, repo, item.Branch, prBase, cred)
				if p == nil {
					return out, fmt.Errorf("%w: create PR: %v", ErrFactoryUncertain, err)
				}
			} else {
				p, err = forge.FindFactoryPR(ctx, repo, item.Branch, prBase, cred)
				if err != nil || p == nil {
					return out, fmt.Errorf("%w: created PR confirmation unavailable", ErrFactoryUncertain)
				}
			}
		}
		if !p.Draft || p.HeadSHA == "" {
			return out, fmt.Errorf("%w: draft PR evidence invalid", ErrFactoryUncertain)
		}
		out.PR = p
	case "stack":
		sha, conflict, err := f.stackBase(ctx, item)
		if err != nil {
			return out, err
		}
		if len(conflict) > 0 {
			// Nothing was pushed: two needs cannot share one base, which is a
			// question for the person rather than an uncertain outcome.
			// The heads ride along so the controller, which holds the journal,
			// writes the reason with each need's title (finishEffect).
			out.StackConflict = conflict
			out.Error = factoryStackConflictReason(nil, *item.Stack, conflict)
			out.Confirmed = true
			return out, nil
		}
		out.BaseSHA = sha
	case "restack":
		if e.Worker == nil {
			return out, fmt.Errorf("%w: restack worker missing", ErrFactoryRefused)
		}
		if item.Stack == nil {
			return out, fmt.Errorf("%w: restack without a stack", ErrFactoryRefused)
		}
		// The plan the restack was derived with is journalled on the item, so
		// the base this effect makes is exactly the base the journal names: the
		// needs' current heads, merged into one commit when several of them
		// have to share a base (spec §4.2, §4.3).
		newBase, conflict, err := f.stackBase(ctx, item)
		if err != nil {
			return out, err
		}
		if len(conflict) > 0 {
			// The needs cannot share one base any more: that is the person's
			// question, raised again exactly as the first stack raises it.
			// The heads ride along so the controller, which holds the journal,
			// writes the reason with each need's title (finishEffect).
			out.StackConflict = conflict
			out.Error = factoryStackConflictReason(nil, *item.Stack, conflict)
			out.Confirmed = true
			return out, nil
		}
		oldBase, oldHead := e.ExpectedBase, e.ExpectedHead
		if len(item.PRs) > 0 && item.PRs[len(item.PRs)-1].HeadSHA != "" {
			oldHead = item.PRs[len(item.PRs)-1].HeadSHA
		}
		host, err := f.hostForWorker(item, e.Worker)
		if err != nil {
			return out, err
		}
		head, tree, conflicts, err := host.Restack(ctx, item, *e.Worker, oldBase, newBase)
		var offBase *factoryRestackOffBase
		if errors.As(err, &offBase) {
			// The branch does not stand on the base the journal replays from, so
			// there is nothing to rebase and nothing was changed. That is not an
			// outcome nobody can read: the branch has to take the new base by the
			// merge the implementer makes, as it does for a rebase git could not
			// apply, and the paths a merge would conflict in are named for it.
			out.BaseSHA = newBase
			if offBase.Merged {
				out.Error = factoryRestackMergedReason(newBase, offBase.Paths)
			} else {
				out.Error = factoryRestackOffBaseReason(newBase, offBase.OldBase, offBase.Paths)
			}
			out.Confirmed = true
			return out, nil
		}
		if err != nil {
			return out, fmt.Errorf("%w: restack: %v", ErrFactoryUncertain, err)
		}
		if len(conflicts) > 0 {
			// Nothing was published and the checkout is back where it was: the
			// paths are the implementer's turn to resolve, on the new base.
			out.BaseSHA = newBase
			out.Error = factoryRestackConflictReason(newBase, conflicts)
			out.Confirmed = true
			return out, nil
		}
		res, err := host.ProduceResult(ctx, item, *e.Worker, newBase)
		if err != nil {
			return out, fmt.Errorf("%w: restack publish: %v", ErrFactoryUncertain, err)
		}
		if head, tree, err = f.pushResult(ctx, item, *e.Worker, res, newBase, oldHead, true); err != nil {
			return out, fmt.Errorf("%w: restack publish: %v", ErrFactoryUncertain, err)
		}
		out.HeadSHA, out.TreeSHA, out.BaseSHA = head, tree, newBase
		if len(item.Rounds) > 0 && (item.Rounds[len(item.Rounds)-1].Review != nil || item.Rounds[len(item.Rounds)-1].PlanEvidence != nil) {
			// The round carries the review of the old head when the rebase
			// replayed the same patches; the report names the range that review
			// saw, which is what the round journals as carried (§4.3). The plan
			// evidence rides the same comparison, unchecked on a new head (R6).
			carried, err := host.ReviewCarried(ctx, item, *e.Worker, oldBase, oldHead, newBase, head)
			if err != nil {
				return out, fmt.Errorf("%w: restack patch ids: %v", ErrFactoryUncertain, err)
			}
			if carried {
				r := item.Rounds[len(item.Rounds)-1]
				if r.Review != nil {
					out.Report = &FactoryReport{OperationID: e.ID, Outcome: "complete", BaseSHA: oldBase, HeadSHA: oldHead, InputsAccessible: true, Summary: "the restack replayed the reviewed patches"}
				}
				if r.PlanEvidence != nil {
					ev := *r.PlanEvidence
					ev.BaseSHA, ev.HeadSHA = newBase, head
					ev.Checked = false
					ev.Commands = nil
					out.PlanEvidence = &ev
				}
			}
		}
	case "rerun":
		repo, baseForge, _, cred, err := f.forge(ctx, item)
		if err != nil {
			return out, fmt.Errorf("%w: %v", ErrFactoryRefused, err)
		}
		runner, err := FactoryCheckRerunnerFor(baseForge)
		if err != nil {
			return out, fmt.Errorf("%w: %v", ErrFactoryRefused, err)
		}
		if len(item.Rounds) == 0 {
			return out, fmt.Errorf("%w: re-run without a round", ErrFactoryRefused)
		}
		r := item.Rounds[len(item.Rounds)-1]
		var failed []FactoryCheck
		for _, c := range factoryRoundRerunnableChecks(r) {
			if factoryPictureCheck(c.Key) {
				continue
			}
			failed = append(failed, c)
		}
		if len(failed) == 0 {
			return out, fmt.Errorf("%w: re-run without a failed or unfinished check", ErrFactoryRefused)
		}
		// A run-level re-run starts every failed job of the run, so one request
		// serves all the failed checks of a run; asking again for the same run
		// is refused while the first is running. A run the forge deferred is
		// not asked about again by this effect either.
		requested := map[string]FactoryCheckRerun{}
		deferred := map[string]bool{}
		for _, c := range failed {
			if _, ok := factoryRoundRerun(r, c.Key); ok {
				continue
			}
			rec := FactoryCheckRerun{Key: c.Key, FailedID: c.ID, FailedURL: c.URL}
			run := factoryCheckRunKey(c.URL)
			if run != "" {
				if deferred[run] {
					continue
				}
				if _, ok := requested[run]; ok {
					out.Reruns = append(out.Reruns, rec)
					continue
				}
			}
			check := CheckInfo{Name: c.Key.Name, Conclusion: c.Conclusion, URL: c.URL, Ref: c.SHA}
			if id, perr := strconv.ParseInt(c.ID, 10, 64); perr == nil {
				check.ID = id
			}
			if err := runner.ReRunFactoryCheck(ctx, repo, check, cred); err != nil {
				if errors.Is(err, ErrFactoryCheckReRunUnsupported) {
					rec.Skipped = true
					out.Reruns = append(out.Reruns, rec)
					continue
				}
				if errors.Is(err, ErrFactoryCheckReRunDeferred) {
					// The run is still running, so nothing was requested and
					// nothing is recorded: the round has no re-run for the
					// check, and a later pass asks again once the run has
					// finished (factoryRoundConfirmFailedCI).
					if run != "" {
						deferred[run] = true
					}
					continue
				}
				return out, fmt.Errorf("%w: re-run %s: %v", ErrFactoryUncertain, c.Key.Name, err)
			}
			if run != "" {
				requested[run] = rec
			}
			out.Reruns = append(out.Reruns, rec)
		}
		out.Confirmed = true
		return out, nil
	case "freshrun":
		return f.freshRun(ctx, item, e)
	case "update":
		return f.update(ctx, item, e)
	case "implement", "review", "describe":
		host, err := f.hostForWorker(item, e.Worker)
		if err != nil {
			return out, err
		}
		o, err := host.ExecuteTurn(ctx, item, e)
		if err != nil {
			return o, err
		}
		return o, nil
	case "close_pr":
		// The person's close ends the pull request too: the comment the effect
		// carries is written on it and it is closed through the forge's
		// optional closer (factory pause and close D3). A forge without one
		// leaves it open and says so.
		if len(item.PRs) == 0 {
			out.Confirmed = true
			out.Error = "the item links no pull request; nothing was closed"
			return out, nil
		}
		before := item.PRs[len(item.PRs)-1]
		if before.State == "closed" || before.State == "merged" {
			out.PR = &before
			out.Confirmed = true
			return out, nil
		}
		repo, baseForge, forge, cred, err := f.forge(ctx, item)
		if err != nil {
			return out, fmt.Errorf("%w: %v", ErrFactoryRefused, err)
		}
		closer, err := FactoryPRCloserFor(baseForge)
		if err != nil {
			out.Confirmed = true
			out.Error = "the forge cannot close pull requests; it is still open"
			return out, nil
		}
		if err := closer.CloseFactoryPR(ctx, repo, before.Number, e.Comment, cred); err != nil {
			return out, fmt.Errorf("%w: close PR: %v", ErrFactoryUncertain, err)
		}
		after, err := forge.GetFactoryPR(ctx, repo, before.Number, cred)
		if err != nil {
			return out, fmt.Errorf("%w: PR postcheck: %v", ErrFactoryUncertain, err)
		}
		out.PR = &after
	case factoryRetireKind:
		if e.Worker == nil {
			return out, fmt.Errorf("%w: retire worker missing", ErrFactoryRefused)
		}
		host, err := f.hostForWorker(item, e.Worker)
		if err != nil {
			return out, err
		}
		if err := host.Release(ctx, item, *e.Worker); err != nil {
			// A checkout that could not be removed is retried by the pass that
			// journalled it (factory_retire.go), not raised as a question: the
			// item is finished and nobody is waiting on it.
			return out, fmt.Errorf("%w: retire: %v", ErrFactoryRefused, err)
		}
	case "park":
		if e.Worker == nil {
			return out, fmt.Errorf("%w: park worker missing", ErrFactoryRefused)
		}
		host, err := f.hostForWorker(item, e.Worker)
		if err != nil {
			return out, err
		}
		if err := host.Park(ctx, item, *e.Worker); err != nil {
			return out, fmt.Errorf("%w: park: %w", ErrFactoryUncertain, err)
		}
	case "resume":
		if e.Worker == nil {
			return out, fmt.Errorf("%w: resume worker missing", ErrFactoryRefused)
		}
		host, err := f.hostForWorker(item, e.Worker)
		if err != nil {
			return out, err
		}
		hostID := e.Worker.Host
		if hostID == "" {
			hostID = factoryItemHost(item)
		}
		// A resumed worker restarts on a commit its host must hold, whichever
		// runtime it comes back in (design H3, decision 1).
		if err := f.ensureHostMirror(ctx, hostID, item, factoryHostWantedCommits(item)...); err != nil {
			return out, err
		}
		if factoryFreshResume(item, e) {
			w, err := host.ResumeFresh(ctx, item, *e.Worker)
			if err != nil {
				return out, factoryResumeFailure(err)
			}
			out.Worker = &w
		} else if err := host.Resume(ctx, item, *e.Worker); err != nil {
			return out, factoryResumeFailure(err)
		}
	case "set_ready", "set_draft":
		// The central gate is rechecked at the actual effect boundary: a
		// required criterion without an exact current pass prevents the pull
		// request from being marked ready, whatever the caller derived.
		if e.Kind == "set_ready" {
			if reason := factoryCriteriaBlockReason(item); reason != "" {
				out.Confirmed = true
				out.Error = "the item is not verified: " + reason
				return out, nil
			}
		}
		repo, baseForge, forge, cred, err := f.forge(ctx, item)
		if err != nil {
			return out, fmt.Errorf("%w: %v", ErrFactoryRefused, err)
		}
		if len(item.PRs) == 0 {
			return out, fmt.Errorf("%w: missing PR", ErrFactoryRefused)
		}
		before, err := forge.GetFactoryPR(ctx, repo, item.PRs[len(item.PRs)-1].Number, cred)
		if err != nil {
			return out, fmt.Errorf("%w: PR precheck: %v", ErrFactoryUncertain, err)
		}
		stored := item.PRs[len(item.PRs)-1]
		if before.Number != stored.Number || factoryForgeID(before) != factoryForgeID(stored) || before.State != "open" {
			// The pull request the journal opened is not the one the forge reports:
			// that is ownership, so the decision it raises is a conflict (design D2).
			out.StopReason = factoryStopOwnershipChanged
			return out, fmt.Errorf("%w: PR identity or state changed", ErrFactoryRefused)
		}
		if e.Kind == "set_ready" && (!factoryPRMatches(item, before) || before.HeadSHA != e.ExpectedHead || !before.Draft || !factoryReadyBaseSeen(item, before.BaseSHA, e.ExpectedBase)) {
			// The same pull request on another branch, base or head: ownership too.
			out.StopReason = factoryStopOwnershipChanged
			return out, fmt.Errorf("%w: PR revision changed", ErrFactoryRefused)
		}
		// The description is written for the revision the pre-check confirmed
		// and before the draft flag is cleared, so a failed write leaves the
		// pull request a draft. set_draft writes no body.
		if e.Kind == "set_ready" {
			description, err := FactoryPRDescriptionFor(baseForge)
			if err != nil {
				return out, fmt.Errorf("%w: %v", ErrFactoryRefused, err)
			}
			if len(item.Rounds) == 0 {
				// No round at all is the strongest form of no narration: there
				// is nothing to describe the pull request with.
				return out, fmt.Errorf("%w: no round carries narration", ErrFactoryRefused)
			}
			// The composer itself reads the newest narrated round from the
			// item's rounds (factoryNarratedRoundIn), borrowing its narration
			// when the newest round recorded none, and describes a round with
			// none to borrow from its own report (design D2). So the body
			// always says the whole change, whichever round wrote it last, and
			// a round without narration is never a refusal.
			// The fetch is best effort (spec D11): it runs under a
			// five-second child of the effect context, which is cancelled as
			// soon as the fetch returns. A child timeout or a fetch error
			// leaves the fixed unreadable line and lets set_ready complete,
			// while parent cancellation still stops the effect normally. The
			// fetch is scoped by the pre-check head's ref, never its SHA
			// (spec D4).
			pctx, pcancel := context.WithTimeout(ctx, 5*time.Second)
			preview, previewErr := f.preview(pctx, repo, PreviewFilter{Ref: before.HeadRef})
			pcancel()
			if previewErr != nil {
				if ctxErr := ctx.Err(); ctxErr != nil && (errors.Is(ctxErr, context.Canceled) || errors.Is(ctxErr, context.DeadlineExceeded)) {
					// A done parent stops the effect normally; only the
					// child's own deadline is swallowed (spec D11).
					return out, fmt.Errorf("%w: preview fetch: %w", ErrFactoryUncertain, ctxErr)
				}
				preview = nil
			}
			body, err := composeFactoryPRBody(item.Rounds, preview, before.HeadSHA, item.LeftForPerson...)
			if err != nil {
				return out, fmt.Errorf("%w: %v", ErrFactoryRefused, err)
			}
			if line := factoryIssueLine(item); line != "" {
				body = strings.TrimRight(body, "\n") + "\n\n" + line
			}
			if err := description.UpdateFactoryPRDescription(ctx, repo, before.Number, body, cred); err != nil {
				return out, fmt.Errorf("%w: PR description: %v", ErrFactoryUncertain, err)
			}
		}
		draft := e.Kind == "set_draft"
		if err := forge.SetFactoryDraft(ctx, repo, before, draft, cred); err != nil {
			return out, fmt.Errorf("%w: PR mutation: %v", ErrFactoryUncertain, err)
		}
		after, err := forge.GetFactoryPR(ctx, repo, before.Number, cred)
		if err != nil {
			return out, fmt.Errorf("%w: PR postcheck: %v", ErrFactoryUncertain, err)
		}
		out.PR = &after
		if after.Number != stored.Number || factoryForgeID(after) != factoryForgeID(stored) {
			return out, fmt.Errorf("%w: PR identity changed after mutation", ErrFactoryUncertain)
		}
		if draft && !after.Draft {
			// The draft flag is what the caller acts on: an unconfirmed
			// mutation is not evidence the PR was returned to draft, so no
			// revision transition may be activated from it.
			return out, fmt.Errorf("%w: PR draft state unconfirmed after mutation", ErrFactoryUncertain)
		}
		if !draft {
			ci, ciErr := forge.ObserveFactoryCI(ctx, repo, e.ExpectedHead, cred)
			if ciErr == nil && f.markChecks != nil {
				f.markChecks(item, &ci)
			}
			expected, acknowledged := factoryRequiredChecks(item)
			ciState, _ := EvaluateFactoryCI(ci, expected, acknowledged)
			if !factoryPRMatches(item, after) || after.State != "open" || after.HeadSHA != e.ExpectedHead || after.BaseSHA != e.ExpectedBase || ciErr != nil || ciState != "passed" {
				if err := forge.SetFactoryDraft(ctx, repo, after, true, cred); err != nil {
					return out, fmt.Errorf("%w: ready race, draft compensation failed: %v", ErrFactoryUncertain, err)
				}
				after.Draft = true
				out.PR = &after
				out.Error = "PR revision or CI changed while marking ready; returned to draft"
				out.Confirmed = true
				return out, nil
			}
		}
	default:
		return out, fmt.Errorf("%w: unsupported effect %s", ErrFactoryRefused, e.Kind)
	}
	out.Confirmed = true
	return out, nil
}

// freshRun asks the forge for a fresh CI run of the item's head — a new
// pull_request event for the same head, which tests the item's head merged
// with the target branch as it is now (design D6, fresh-ci-run). A re-run would
// test the merge the forge made when the failed run was created, which is the
// older target the failure was seen on, so the confirmation never re-runs that
// report in place.
//
// The head the means pushed is journalled like any push: it is the item's new
// head, the round stands on it, and the item waits for its checks. A forge that
// accepted the request and has not shown the new head yet answers Pending: the
// fresh run was asked for, so the outcome says so and records no check as
// skipped (spec N6). A forge that cannot ask for a fresh run, or an answer with
// neither a head nor a pending request, records the check as skipped, so the
// item goes back as it always did.
func (f *factoryEffects) freshRun(ctx context.Context, item FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	out := FactoryOutcome{EffectID: e.ID}
	repo, baseForge, _, cred, err := f.forge(ctx, item)
	if err != nil {
		return out, fmt.Errorf("%w: %v", ErrFactoryRefused, err)
	}
	runner, runnerErr := FactoryCheckFreshRunnerFor(baseForge)
	if len(item.Rounds) == 0 || len(item.PRs) == 0 {
		return out, fmt.Errorf("%w: fresh run without a round", ErrFactoryRefused)
	}
	r := item.Rounds[len(item.Rounds)-1]
	var failed []FactoryCheck
	for _, c := range factoryRoundFailedChecks(r) {
		if factoryPictureCheck(c.Key) {
			continue
		}
		failed = append(failed, c)
	}
	if len(failed) == 0 {
		return out, fmt.Errorf("%w: fresh run without a failed check", ErrFactoryRefused)
	}
	if runnerErr != nil {
		// The forge has no way to ask for a fresh run: push an empty commit to
		// the item's branch so the forge runs the same tree's checks again. A
		// review that already describes the tree describes this head too.
		commit := f.freshCommit
		if commit == nil && f.git != nil {
			commit = f.git.FreshCommit
		}
		if commit == nil {
			return out, fmt.Errorf("%w: %v", ErrFactoryRefused, runnerErr)
		}
		head, tree, cerr := commit(ctx, item, r.HeadSHA, e.ID)
		if cerr != nil {
			return out, fmt.Errorf("%w: fresh commit: %v", ErrFactoryUncertain, cerr)
		}
		out.HeadSHA, out.TreeSHA, out.BaseSHA = head, tree, r.BaseSHA
		if factoryRoundReviewCovers(item, r) && r.Review != nil {
			out.Report = &FactoryReport{
				OperationID:      e.ID,
				Outcome:          "complete",
				BaseSHA:          r.BaseSHA,
				HeadSHA:          r.Review.HeadSHA,
				InputsAccessible: true,
				Summary:          "the empty commit carries the review of the same tree",
			}
		}
		out.Confirmed = true
		return out, nil
	}
	// One fresh run tests the item's head as a whole, so one request serves
	// every failed check of the round.
	check := CheckInfo{}
	for _, c := range failed {
		if _, ok := factoryRoundRerun(r, c.Key); ok {
			continue
		}
		check = CheckInfo{Name: c.Key.Name, Conclusion: c.Conclusion, URL: c.URL, Ref: c.SHA}
		break
	}
	pr := item.PRs[len(item.PRs)-1]
	run, err := runner.FreshFactoryCheck(ctx, repo, pr, check, cred)
	if err != nil {
		if errors.Is(err, ErrFactoryCheckFreshUnsupported) {
			// The forge cannot ask for a fresh run of this branch: the item
			// goes back as it always did, and the check is recorded so it is
			// not asked for again (design D6).
			freshRunSkipped(&out, r, failed)
			out.Confirmed = true
			return out, nil
		}
		return out, fmt.Errorf("%w: fresh run %s: %v", ErrFactoryUncertain, check.Name, err)
	}
	if run.Pending {
		// The forge accepted the request and pushes the merge later. The
		// fresh run was asked for, not skipped: the controller records the
		// round's memory of it and waits for the head it makes (spec N6, N7).
		out.FreshRunPending = true
		out.Confirmed = true
		return out, nil
	}
	if run.HeadSHA == "" {
		// Nothing was asked for: the check is recorded as skipped, as a forge
		// that cannot ask for one is. Nothing else would stop the next pass
		// asking for the same fresh run again (design D6).
		freshRunSkipped(&out, r, failed)
		out.Confirmed = true
		return out, nil
	}
	out.HeadSHA, out.BaseSHA = run.HeadSHA, run.BaseSHA
	// The head the means pushed is the item's new head, and the journal
	// records its tree as it does any push's. A head with no tree the bridge
	// could read is not a push the journal can stand the round on: it is left
	// uncertain rather than confirmed with no evidence, which would drop the
	// moved head and ask for the fresh run all over again.
	read := f.freshTree
	if read == nil {
		read = f.git.TreeOf
	}
	tree, err := read(ctx, item, run.HeadSHA)
	if err != nil {
		return out, fmt.Errorf("%w: fresh run tree: %v", ErrFactoryUncertain, err)
	}
	if tree == "" {
		return out, fmt.Errorf("%w: fresh run tree is empty", ErrFactoryUncertain)
	}
	out.TreeSHA = tree
	if factoryRoundReviewCovers(item, r) && r.Review != nil && f.headMergedTarget(ctx, item, r.HeadSHA, run.HeadSHA) {
		out.Report = &FactoryReport{
			OperationID:      e.ID,
			Outcome:          "complete",
			BaseSHA:          r.BaseSHA,
			HeadSHA:          r.Review.HeadSHA,
			InputsAccessible: true,
			Summary:          "the fresh run merged the target branch without changing the item's own patches",
		}
	}
	out.Confirmed = true
	return out, nil
}

func (f *factoryEffects) headMergedTarget(ctx context.Context, item FactoryItem, oldHead, newHead string) bool {
	if f.mergedTarget != nil {
		return f.mergedTarget(ctx, item, oldHead, newHead)
	}
	return f.git != nil && f.git.MergedTarget(ctx, item, oldHead, newHead, factoryPRBase(item))
}

// freshRunSkipped records every failed check of the round that has no re-run
// asked for yet as skipped, so D6's confirmation does not ask for a fresh run
// of it again and the item goes back for repair as it always did.
func freshRunSkipped(out *FactoryOutcome, r FactoryRound, failed []FactoryCheck) {
	for _, c := range failed {
		if _, ok := factoryRoundRerun(r, c.Key); ok {
			continue
		}
		out.Reruns = append(out.Reruns, FactoryCheckRerun{Key: c.Key, FailedID: c.ID, FailedURL: c.URL, Skipped: true})
	}
}

// Cancel sends the existing ACP turn cancellation after the stop command is durable.
func (f *factoryEffects) Cancel(ctx context.Context, item FactoryItem) error {
	host, err := f.hostForItem(item)
	if err != nil {
		return err
	}
	return host.Cancel(ctx, item)
}

// factorySpawnFailure classifies a spawn that returned an error. One that never
// got an agent slot persisted nothing, so it is a wait a later pass retries: it
// is neither an uncertain outcome nor a refusal a person is asked to answer. A
// spawn that waited out its own time for a slot (ErrNoAgentSlot) is the same
// refusal it always was. Anything else may have left a worker behind, and stays
// uncertain until recovery finds it or proves it absent.
func factorySpawnFailure(err error) error {
	if errors.Is(err, ErrFactoryNoSlot) {
		return fmt.Errorf("%w: spawn: %v", ErrFactoryNoSlot, err)
	}
	if errors.Is(err, ErrNoAgentSlot) {
		return fmt.Errorf("%w: spawn: %v", ErrFactoryRefused, err)
	}
	if errors.Is(err, ErrFactoryUnreachable) {
		// A host that could not be reached at all sent nothing, so the step
		// waits for the host rather than raising a question (multi-host
		// factory design H7, decision 1).
		return fmt.Errorf("%w: spawn: %v", ErrFactoryUnreachable, err)
	}
	if errors.Is(err, ErrFactoryUncertain) {
		return fmt.Errorf("%w: spawn: %v", ErrFactoryUncertain, err)
	}
	return fmt.Errorf("%w: spawn: %v", ErrFactoryUncertain, err)
}

// factoryResumeFailure classifies a resume that returned an error, on the same
// rule: a resume that found no slot started nothing, so it is a wait the next
// pass retries, while anything else may have left a runtime behind.
func factoryResumeFailure(err error) error {
	if errors.Is(err, ErrFactoryNoSlot) {
		return fmt.Errorf("%w: resume: %v", ErrFactoryNoSlot, err)
	}
	if errors.Is(err, ErrFactoryUnreachable) {
		return fmt.Errorf("%w: resume: %v", ErrFactoryUnreachable, err)
	}
	if errors.Is(err, ErrFactoryUncertain) {
		return fmt.Errorf("%w: resume: %v", ErrFactoryUncertain, err)
	}
	return fmt.Errorf("%w: resume: %v", ErrFactoryUncertain, err)
}

// slotFree answers the controller's own question before it journals a dispatch:
// whether a spawn or a resume would find an agent slot now. An adapter with no
// fleet behind it has no slots to run out of, and answers yes.
func (f *factoryEffects) slotFree() bool {
	return f.fleet == nil || f.fleet.slots.available() > 0
}

// slotsAvailable is slotFree's counted form: the host's free agent slots now,
// or no limit at all for an adapter with no fleet behind it.
func (f *factoryEffects) slotsAvailable() int {
	if f.fleet == nil {
		return math.MaxInt
	}
	return f.fleet.slots.available()
}

// slotCapacity answers how many agent slots the host has free now and how many it
// has in all: the seam the backfill pass reads to leave the host's
// reserveSlotsForPriority slots free for higher-priority work. An adapter with no
// fleet behind it reports one free slot and no limit, as an unbounded pool does.
func (f *factoryEffects) slotCapacity() (free, limit int) {
	if f == nil || f.fleet == nil {
		return 1, 0
	}
	limit, free = f.fleet.slots.capacity()
	return free, limit
}

// drainAdmissionOpen answers whether a drain holds admission for a new step now:
// it is the phase the bridge's own drain gate refuses on, asked without naming
// an effect. The backfill pass reads it before journalling anything, so a drain
// leaves no prepared backfill step holding a lane.
func (f *factoryEffects) drainAdmissionOpen() bool {
	if f == nil || f.fleet == nil {
		return true
	}
	return f.fleet.drainOwners().admissionClosed(intakeSurfaceFactory) == nil
}

// setError records a failed read on the observation, keeping the error beside
// its text. A rate limit is not overwritten by a later failure: it is the one
// the scheduler has to act on.
func (o *FactoryObservation) setError(err error) {
	if _, limited := forgeRateLimitedUntil(o.ErrorCause, time.Time{}); limited && o.ErrorCause != nil {
		return
	}
	o.Error = err.Error()
	o.ErrorCause = err
}

// executePublish keeps the pre-push check on the exact checkout to publish.
// Only the controller supplies a journal writer, because it owns the
// dispatched effect and its admission reservation.
func (f *factoryEffects) executePublish(ctx context.Context, item FactoryItem, e FactoryEffect, record func(FactoryPublishPreparation) error) (FactoryOutcome, error) {
	out := FactoryOutcome{EffectID: e.ID, Confirmed: true}
	if e.Worker == nil {
		return out, fmt.Errorf("%w: publish worker missing", ErrFactoryRefused)
	}
	if f.git != nil {
		co, recover, err := f.git.inspectPublishRecovery(ctx, item, e)
		if recover {
			return f.executeRecoveredPublish(ctx, item, e, co, err, record)
		}
	}
	host, err := f.hostForWorker(item, e.Worker)
	if err != nil {
		return out, err
	}
	if len(item.Rounds) > 0 {
		if err := host.CommitSession(ctx, item, *e.Worker, "Implement factory work for "+item.ID); err != nil {
			if errors.Is(err, ErrFactoryRefused) {
				return out, err
			}
			return out, fmt.Errorf("%w: commit: %v", ErrFactoryUncertain, err)
		}
		// The project's own quick check runs here: after the round's commit and
		// before anything is pushed, so a failure the host can find costs this
		// round minutes instead of a CI round (design C4). It runs on the host,
		// where the checkout is, whether the worker is containerized or not. The
		// host reads the exact committed candidate once, so a profile check and
		// the push that follows it are bound to the same head and tree.
		run, err := host.PrePush(ctx, item, e, *e.Worker, factoryRoundBase(item), "", "")
		if err != nil {
			if errors.Is(err, ErrFactoryUncertain) {
				return out, err
			}
			return out, fmt.Errorf("%w: %v", ErrFactoryRefused, err)
		}
		if run.Check != nil {
			out.PrePush = run.Check
		}
		if run.PlanEvidence != nil {
			out.PlanEvidence = run.PlanEvidence
		}
		if run.StopReason != "" {
			out.StopReason, out.Error, out.Output, out.Confirmed = run.StopReason, run.Error, run.Output, run.Confirmed
			return out, nil
		}
	}
	res, err := host.ProduceResult(ctx, item, *e.Worker, factoryRoundBase(item))
	if err != nil {
		return out, fmt.Errorf("%w: publish: %v", ErrFactoryUncertain, err)
	}
	head, tree, err := f.pushResult(ctx, item, *e.Worker, res, factoryRoundBase(item), factoryPublishExpected(item), false)
	if err != nil {
		if errors.Is(err, errFactoryPublishRewind) {
			// The refusal is definite and keeps its identity through the
			// uncertain classification, so the controller settles the rewind
			// as the failed publication it is rather than an uncertain
			// outcome.
			return out, fmt.Errorf("%w: publish: %w", ErrFactoryUncertain, err)
		}
		return out, fmt.Errorf("%w: publish: %v", ErrFactoryUncertain, err)
	}
	out.HeadSHA, out.TreeSHA = head, tree
	return out, nil
}

func (f *factoryEffects) executeRecoveredPublish(ctx context.Context, item FactoryItem, e FactoryEffect, co factoryPublishCheckout, inspectErr error, record func(FactoryPublishPreparation) error) (FactoryOutcome, error) {
	out := FactoryOutcome{EffectID: e.ID, Confirmed: true}
	if inspectErr != nil {
		return out, fmt.Errorf("%w: %w", errFactoryPublishHeld, inspectErr)
	}
	p, err := f.git.preparePublishTarget(ctx, item, e, co)
	if err != nil {
		return out, fmt.Errorf("%w: %w", errFactoryPublishHeld, err)
	}
	if e.PublishPreparation == nil {
		if record == nil {
			return out, fmt.Errorf("%w: the recovered target could not be journalled", errFactoryPublishHeld)
		}
		if err := record(p); err != nil {
			return out, err
		}
		e.PublishPreparation = &p
		co, _, err = f.git.inspectPublishRecovery(ctx, item, e)
		if err != nil {
			return out, fmt.Errorf("%w: %w", errFactoryPublishHeld, err)
		}
	}
	if co.remote == p.Target && co.branch == item.Branch {
		out.HeadSHA, out.TreeSHA = p.Target, p.TargetTree
		return out, nil
	}
	if err := f.git.attachPublishTarget(ctx, item, co); err != nil {
		return out, fmt.Errorf("%w: %w", errFactoryPublishHeld, err)
	}
	co, _, err = f.git.inspectPublishRecovery(ctx, item, e)
	if err != nil {
		return out, fmt.Errorf("%w: %w", errFactoryPublishHeld, err)
	}
	if co.remote != p.Target {
		if f.factoryRunPrePushForPush(ctx, item, e, *e.Worker, co.dir, factoryRoundBase(item), p.Target, p.TargetTree, &out) {
			return out, nil
		}
		co, _, err = f.git.inspectPublishRecovery(ctx, item, e)
		if err != nil {
			return out, fmt.Errorf("%w: %w", errFactoryPublishHeld, err)
		}
		if co.remote != p.Target {
			if err := f.git.pushPublishTarget(ctx, item, co); err != nil {
				if errors.Is(err, errFactoryPublishRetry) {
					return out, err
				}
				return out, fmt.Errorf("%w: %w", errFactoryPublishHeld, err)
			}
		}
	}
	out.HeadSHA, out.TreeSHA = p.Target, p.TargetTree
	return out, nil
}
