package bridge

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

var errFactoryPublishRemoteMoved = errors.New("remote branch changed")
var errFactoryPublishHeld = errors.New("factory publication held")
var errFactoryPublishRetry = errors.New("factory publication can retry")

// errFactoryImplementationHeadDiffers says the checkout stands somewhere other
// than the head the journal recorded for the finished implementation. The words
// are the decision's reason, so they stay as a person has read them.
var errFactoryImplementationHeadDiffers = errors.New("the checkout head or tree differs from the recorded implementation")

const factoryPublishRetryEvent = "publish_retry"

// factoryPublishCandidate accepts the finished implementation named by this
// round and publish intent. A stale result from a replaced worker or an
// earlier implementation in the round is not evidence for the current one.
func factoryPublishCandidate(item FactoryItem, publish FactoryEffect) *FactoryOutcome {
	if publish.Worker == nil || publish.WorkerRole != "implementer" || !factoryPROnBranch(item) || len(item.Rounds) == 0 {
		return nil
	}
	worker := factoryWorker(item, "implementer")
	if !factorySamePublishWorker(worker, publish.Worker) {
		return nil
	}
	round := item.Rounds[len(item.Rounds)-1]
	for n := len(item.Effects) - 1; n >= 0; n-- {
		e := item.Effects[n]
		if e.Kind != "implement" {
			continue
		}
		o := e.Outcome
		if e.Status != "completed" || e.Round != round.Number ||
			e.ApprovalRevision != publish.ApprovalRevision || !factorySamePublishWorker(e.Worker, worker) ||
			o == nil || !o.Confirmed || o.EffectID != e.ID || o.Error != "" || o.Report == nil ||
			o.Report.OperationID != e.ID || o.Report.Outcome != "complete" ||
			!factoryCommitPattern.MatchString(o.HeadSHA) || !factoryCommitPattern.MatchString(o.TreeSHA) ||
			o.HeadSHA != publish.ExpectedHead || o.HeadSHA != round.HeadSHA || o.TreeSHA != round.TreeSHA {
			return nil
		}
		return o
	}
	return nil
}

func factorySamePublishWorker(a, b *FactoryWorker) bool {
	return a != nil && b != nil && a.Role == "implementer" && b.Role == a.Role &&
		a.AgentID != "" && a.AgentID == b.AgentID && a.SessionID != "" && a.SessionID == b.SessionID &&
		a.SpawnEffectID != "" && a.SpawnEffectID == b.SpawnEffectID && !a.Parked && !b.Parked
}

type factoryPublishCheckout struct {
	dir, head, tree, branch, localBranch, remote string
	dirty                                        bool
	cred                                         Credential
	preparation                                  FactoryPublishPreparation
}

// inspectPublishRecovery only reads evidence. A legacy attached publish
// keeps the ordinary publish path. An already prepared recovery is always
// checked against its immutable receipt.
func (g *factoryGit) inspectPublishRecovery(ctx context.Context, item FactoryItem, e FactoryEffect) (factoryPublishCheckout, bool, error) {
	var co factoryPublishCheckout
	if e.Worker == nil || !factoryPROnBranch(item) {
		return co, false, nil
	}
	candidate := factoryPublishCandidate(item, e)
	a, err := g.ownedCheckout(item, *e.Worker)
	if err != nil {
		return co, e.PublishPreparation != nil || candidate != nil, fmt.Errorf("the implementer's checkout ownership or session could not be verified: %w", err)
	}
	co.dir = a.Project
	var dirty bool
	co.head, co.tree, co.branch, dirty, err = g.state(ctx, co.dir)
	co.dirty = dirty
	if err != nil {
		return co, e.PublishPreparation != nil || candidate != nil, fmt.Errorf("the implementer's checkout could not be read: %w", err)
	}
	if e.PublishPreparation == nil && co.branch == item.Branch {
		if candidate != nil && (co.head != candidate.HeadSHA || co.tree != candidate.TreeSHA) {
			return co, true, errFactoryImplementationHeadDiffers
		}
		return co, false, nil
	}
	if candidate == nil {
		return co, true, errors.New("the publish has no matching completed implementation and checkout identity")
	}
	if co.branch != "" && co.branch != item.Branch {
		return co, true, fmt.Errorf("the implementer is on local branch %q; expected the delivery branch", co.branch)
	}

	expected := factoryPublishExpected(item)
	if !factoryCommitPattern.MatchString(expected) {
		return co, true, errors.New("the delivery branch has no recorded remote head")
	}
	co.preparation = FactoryPublishPreparation{Candidate: candidate.HeadSHA, CandidateTree: candidate.TreeSHA,
		ExpectedRemote: expected, Target: candidate.HeadSHA, TargetTree: candidate.TreeSHA}
	if p := e.PublishPreparation; p != nil {
		if p.Candidate != candidate.HeadSHA || p.CandidateTree != candidate.TreeSHA || p.ExpectedRemote != expected ||
			!factoryCommitPattern.MatchString(p.Target) || !factoryCommitPattern.MatchString(p.TargetTree) {
			return co, true, errors.New("the prepared publish no longer matches the recorded implementation or delivery head")
		}
		co.preparation = *p
	}
	if co.branch == "" && (co.head != candidate.HeadSHA || co.tree != candidate.TreeSHA) ||
		co.branch != "" && (co.head != co.preparation.Target || co.tree != co.preparation.TargetTree) {
		return co, true, errors.New("the checkout head or tree differs from the recorded publish")
	}
	co.localBranch, err = g.fleet.git.factoryBranchHead(ctx, co.dir, item.Branch)
	if err != nil {
		return co, true, err
	}
	if co.localBranch != "" && co.localBranch != expected && co.localBranch != co.preparation.Target {
		return co, true, errors.New("the local delivery branch points to a different commit")
	}
	grafts, err := g.git(ctx, co.dir, "rev-parse", "--git-path", "info/grafts")
	if err != nil {
		return co, true, errors.New("the checkout's commit ancestry could not be verified")
	}
	if !filepath.IsAbs(grafts) {
		grafts = filepath.Join(co.dir, grafts)
	}
	if _, err := os.Lstat(grafts); !errors.Is(err, os.ErrNotExist) {
		return co, true, errors.New("the checkout's commit ancestry may be overridden by grafts")
	}

	repo, ok := g.fleet.ws.Repo(item.RepoID)
	if !ok {
		return co, true, ErrUnknownRepo
	}
	origin, err := g.git(ctx, co.dir, "remote", "get-url", "origin")
	if err != nil || origin != repo.URL {
		return co, true, errors.New("the checkout remote does not match the registered repository")
	}
	pushURL, err := g.git(ctx, co.dir, "remote", "get-url", "--push", "origin")
	if err != nil || pushURL != origin {
		return co, true, errors.New("the checkout push remote does not match the registered repository")
	}
	co.cred, err = g.fleet.creds.Resolve(ctx, DefaultOwnerID, repo.CredRef)
	if err != nil {
		return co, true, fmt.Errorf("delivery credentials could not be resolved: %w", err)
	}
	co.remote, err = g.remoteHead(ctx, co.dir, item.Branch, co.cred)
	if err != nil {
		return co, true, fmt.Errorf("the remote delivery branch could not be verified: %w", err)
	}
	// A journaled target already present on the registered remote requires no
	// checkout write or worker activity. Local edits left by runtime reattachment
	// cannot invalidate a commit already published to the remote.
	if e.PublishPreparation != nil && co.remote == co.preparation.Target && co.branch == item.Branch {
		return co, true, nil
	}
	if dirty {
		return co, true, errors.New("the implementer's checkout contains uncommitted changes")
	}
	if newFactoryWorkers(g.fleet).checkoutMidOperation(ctx, co.dir) {
		return co, true, errors.New("the implementer's checkout has a Git operation in progress")
	}

	if co.remote != expected && co.remote != co.preparation.Target {
		return co, true, fmt.Errorf("%w from %s to %s", errFactoryPublishRemoteMoved, factorySeedShortSHA(expected), factorySeedShortSHA(co.remote))
	}
	rt, err := g.fleet.runtimeForAgent(e.Worker.AgentID)
	if err != nil || g.fleet.sessionIDFor(rt) != e.Worker.SessionID {
		return co, true, errors.New("the implementer's runtime or session could not be verified")
	}
	if rt.root != co.dir || rt.reg == nil || rt.child == nil {
		return co, true, errors.New("the implementer runtime does not match the owned checkout")
	}
	if _, ok := rt.reg.lookup(e.Worker.SessionID); !ok || g.fleet.workerRunning(ctx, rt, e.Worker.SessionID) || rt.reg.Pending(e.Worker.SessionID) != "" {
		return co, true, errors.New("the implementer's turn could not be verified idle")
	}
	raw, err := rt.child.Request(ctx, "session/end_work", map[string]any{"sessionId": e.Worker.SessionID})
	known, idle := decodeFactoryWork(raw)
	if err != nil || !known || !idle {
		return co, true, errors.New("the implementer's active work could not be verified idle")
	}

	return co, true, nil
}

// preparePublishTarget proves a fast-forward or creates a clean merge commit
// without touching the index or worktree. A crash before journalling the
// result leaves both original tips unchanged and can safely repeat this work.
func (g *factoryGit) preparePublishTarget(ctx context.Context, item FactoryItem, e FactoryEffect, co factoryPublishCheckout) (FactoryPublishPreparation, error) {
	p := co.preparation
	if e.PublishPreparation == nil {
		if _, err := g.git(ctx, co.dir, "cat-file", "-e", p.ExpectedRemote+"^{commit}"); err != nil {
			// Fetch the branch into the object store, without moving its local ref.
			if _, err := g.fleet.git.runCtx(ctx, co.dir, co.cred, "fetch", "--no-tags", "--no-write-fetch-head", "--refmap=", "origin", "refs/heads/"+item.Branch); err != nil {
				return p, errors.New("the recorded remote commit could not be fetched")
			}
		}
	}
	if g.descends(ctx, co.dir, p.ExpectedRemote, p.Candidate) {
		if p.Target != p.Candidate || p.TargetTree != p.CandidateTree {
			return p, errors.New("the prepared fast-forward does not match the candidate")
		}
		return p, nil
	}
	paths, err := g.publishSeedPaths(ctx, item, e, co)
	if err != nil {
		return p, err
	}
	if e.PublishPreparation == nil {
		// merge-tree uses Git's usual merge logic in the object database while
		// leaving the implementer's original candidate exactly where it is.
		p.TargetTree, err = g.git(ctx, co.dir, "merge-tree", "--write-tree", p.Candidate, p.ExpectedRemote)
		if err != nil || !factoryCommitPattern.MatchString(p.TargetTree) {
			return p, errors.New("the candidate and recorded seed could not be merged cleanly")
		}
		p.Target, err = g.git(ctx, co.dir, factoryGitArgs("commit-tree", p.TargetTree, "-p", p.Candidate,
			"-p", p.ExpectedRemote, "-m", "Preserve the Factory seed while publishing "+item.ID)...)
		if err != nil || !factoryCommitPattern.MatchString(p.Target) {
			return p, errors.New("the seed integration commit could not be created")
		}
	}
	parents, err := g.git(ctx, co.dir, "rev-list", "--parents", "-n", "1", p.Target)
	if err != nil || parents != strings.Join([]string{p.Target, p.Candidate, p.ExpectedRemote}, " ") {
		return p, errors.New("the prepared integration does not preserve both recorded tips")
	}
	tree, err := g.git(ctx, co.dir, "rev-parse", p.Target+"^{tree}")
	if err != nil || tree != p.TargetTree {
		return p, errors.New("the prepared integration tree could not be verified")
	}
	// Compare the actual tree entries, including mode and object ID. Paths are
	// literal and NUL-delimited even when a seed selected a nonstandard name.
	for _, path := range paths {
		if err := g.samePublishPath(ctx, co.dir, p.ExpectedRemote, p.Target, path); err != nil {
			return p, fmt.Errorf("the integration changed seeded path %q", path)
		}
	}
	changes, err := g.publishChangedPaths(ctx, co.dir, p.Candidate, p.Target)
	if err != nil {
		return p, errors.New("the integration changes could not be verified")
	}
	seeded := make(map[string]bool, len(paths))
	for _, path := range paths {
		seeded[path] = true
	}
	for _, path := range changes {
		if !seeded[path] {
			return p, fmt.Errorf("the integration changed candidate path %q outside the recorded seed", path)
		}
	}
	return p, nil
}

func (g *factoryGit) publishSeedPaths(ctx context.Context, item FactoryItem, e FactoryEffect, co factoryPublishCheckout) ([]string, error) {
	p := co.preparation
	base, err := g.git(ctx, co.dir, "merge-base", p.Candidate, p.ExpectedRemote)
	if err != nil || base == "" || base != e.ExpectedBase {
		return nil, errors.New("the candidate and recorded remote do not share the round's base")
	}
	var seed, restack *FactoryEffect
	for n := len(item.Effects) - 1; n >= 0; n-- {
		x := &item.Effects[n]
		if x.Status != "completed" || x.Outcome == nil || !x.Outcome.Confirmed || x.Outcome.EffectID != x.ID || x.Outcome.Error != "" {
			continue
		}
		if x.Kind == "restack" && restack == nil && x.Outcome.HeadSHA == p.ExpectedRemote && x.Outcome.BaseSHA == base {
			restack = x
		}
		if x.Kind == "seed" && seed == nil {
			seed = x
		}
	}
	remoteParents, err := g.git(ctx, co.dir, "rev-list", "--parents", "-n", "1", p.ExpectedRemote)
	if err != nil || remoteParents != p.ExpectedRemote+" "+base ||
		seed == nil || restack == nil && seed.Outcome.HeadSHA != p.ExpectedRemote {
		return nil, errors.New("the divergent remote is not a recorded Factory seed or seed restack")
	}
	evidence := seed.Outcome
	if restack != nil {
		evidence = restack.Outcome
	}
	remoteTree, err := g.git(ctx, co.dir, "rev-parse", p.ExpectedRemote+"^{tree}")
	if err != nil || remoteTree != evidence.TreeSHA {
		return nil, errors.New("the divergent remote tree does not match the recorded seed or restack")
	}
	paths, err := g.publishChangedPaths(ctx, co.dir, base, p.ExpectedRemote)
	if err != nil || len(paths) == 0 {
		return nil, errors.New("the seeded paths could not be verified")
	}
	if err := g.verifyPublishSeed(ctx, item, co, *seed, paths); err != nil {
		return nil, err
	}
	changed, err := g.publishChangedPaths(ctx, co.dir, base, p.Candidate)
	if err != nil {
		return nil, errors.New("the candidate's changed paths could not be verified")
	}
	for _, seeded := range paths {
		for _, path := range changed {
			if path == seeded || strings.HasPrefix(path, seeded+"/") || strings.HasPrefix(seeded, path+"/") {
				return nil, fmt.Errorf("the candidate overlaps seeded path %q", seeded)
			}
		}
	}
	return paths, nil
}

// verifyPublishSeed demands the original seed's changed paths and results when
// its commit is available. An old seed can be unreachable in a new clone after
// a restack. In that case the approved plan, spec and input bytes still prove
// those files. Selected edits with no original seed object remain unproven.
func (g *factoryGit) verifyPublishSeed(ctx context.Context, item FactoryItem, co factoryPublishCheckout, seed FactoryEffect, paths []string) error {
	p := co.preparation
	original := seed.Outcome.HeadSHA
	if !factoryCommitPattern.MatchString(original) || !factoryCommitPattern.MatchString(seed.Outcome.TreeSHA) {
		return errors.New("the original seed's Git evidence is incomplete")
	}
	if originalTree, err := g.git(ctx, co.dir, "rev-parse", "--verify", original+"^{tree}"); err == nil {
		originalPaths, pathsErr := g.publishChangedPaths(ctx, co.dir, original+"^", original)
		if originalTree != seed.Outcome.TreeSHA || pathsErr != nil {
			return errors.New("the original seed's Git evidence could not be verified")
		}
		seeded := make(map[string]bool, len(originalPaths))
		for _, path := range originalPaths {
			if err := g.samePublishPath(ctx, co.dir, original, p.ExpectedRemote, path); err != nil {
				return fmt.Errorf("the restacked remote changed the original seeded path %q", path)
			}
			seeded[path] = true
		}
		for _, path := range paths {
			if !seeded[path] {
				return fmt.Errorf("the restacked remote changed path %q outside the recorded seed", path)
			}
		}
		return nil
	}
	for _, approval := range item.Approvals {
		if approval.Revision != seed.ApprovalRevision {
			continue
		}
		edits, err := factorySeedInputs(co.dir, item.ID, approval, g.pictures)
		if err != nil {
			break
		}
		edits = append(edits,
			factorySeedEdit{Path: factorySeedFilePath(item.ID, "plan.md"), Content: []byte(approval.Plan)},
			factorySeedEdit{Path: factorySeedFilePath(item.ID, "spec.md"), Content: []byte(approval.Spec)},
		)
		approved := make(map[string]factorySeedEdit, len(edits))
		for _, edit := range edits {
			approved[edit.Path] = edit
		}
		for _, path := range paths {
			if _, ok := approved[path]; !ok {
				return fmt.Errorf("the remote-only path %q could not be verified as part of the original seed", path)
			}
		}
		if err := g.verifySeed(ctx, co.dir, p.ExpectedRemote, edits); err != nil {
			return fmt.Errorf("the approved seed bytes could not be verified: %w", err)
		}
		return nil
	}
	return errors.New("the original seed's approval could not be verified")
}

func (g *factoryGit) samePublishPath(ctx context.Context, dir, from, to, path string) error {
	_, err := g.git(ctx, dir, "--literal-pathspecs", "diff", "--quiet", "--no-ext-diff", "--ignore-submodules=none", from, to, "--", path)
	return err
}

func (g *factoryGit) publishChangedPaths(ctx context.Context, dir, from, to string) ([]string, error) {
	raw, err := g.raw(ctx, dir, "diff", "--name-only", "--no-renames", "--no-ext-diff", "--ignore-submodules=none", "-z", from, to, "--")
	if err != nil || len(raw) == 0 {
		return nil, err
	}
	return strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00"), nil
}

// attachPublishTarget compares and sets the local ref before switching to it.
// Both the attached and detached states are replayable from the preparation.
func (g *factoryGit) attachPublishTarget(ctx context.Context, item FactoryItem, co factoryPublishCheckout) error {
	p := co.preparation
	if co.branch == item.Branch {
		return nil
	}
	if co.localBranch != "" {
		// update-ref can move a branch even while a linked worktree holds it.
		// Check ownership before advancing the ref, as switch would afterwards.
		worktrees, err := g.git(ctx, co.dir, "for-each-ref", "--format=%(worktreepath)", "refs/heads/"+item.Branch)
		if err != nil || worktrees != "" {
			return errors.New("the local delivery branch is checked out in another working tree or could not be verified")
		}
	}

	head, tree, branch, dirty, err := g.state(ctx, co.dir)
	if err != nil || head != p.Candidate || tree != p.CandidateTree || branch != "" || dirty {
		return errors.New("the detached checkout changed during publication recovery")
	}
	old := co.localBranch
	if old == "" {
		old = strings.Repeat("0", len(p.Target))
	}
	ref := "refs/heads/" + item.Branch
	input := fmt.Sprintf("verify HEAD %s\nupdate %s %s %s\n", p.Candidate, ref, p.Target, old)
	runner := g.fleet.git
	cmd := exec.CommandContext(ctx, runner.bin, hardenedGitArgs("update-ref", "--no-deref", "--stdin")...)
	cmd.Dir = co.dir
	cmd.Env = gitEnv(runner.askpassBin, Credential{})
	cmd.Stdin = strings.NewReader(input)
	if err := cmd.Run(); err != nil {
		return errors.New("the detached checkout or local delivery branch changed during publication recovery")
	}
	// Switch only to the branch that the transaction verified. An intervening
	// deletion must not recreate it. Verify which detached head the switch
	// left behind, so a race at the checkout itself also holds publication.
	if _, err := g.git(ctx, co.dir, "-c", "core.logAllRefUpdates=true", "switch", "--no-guess", "--no-overwrite-ignore", item.Branch); err != nil {
		return errors.New("the verified local delivery branch could not be attached")
	}
	previous, err := g.git(ctx, co.dir, "rev-parse", "--verify", "HEAD@{1}")
	if err != nil || previous != p.Candidate {
		return errors.New("the detached checkout changed while attaching the delivery branch")
	}
	return nil
}

// pushPublishTarget sends the immutable target with an exact server-side
// compare-and-swap. The target has already been proven a descendant of the
// expected head, so the lease guards a fast-forward even if the remote is
// deleted or moved to another ancestor between the read and the push.
func (g *factoryGit) pushPublishTarget(ctx context.Context, item FactoryItem, co factoryPublishCheckout) error {
	p := co.preparation
	ref := "refs/heads/" + item.Branch
	raw, pushErr := g.fleet.git.runCtx(ctx, co.dir, co.cred, "push", "--no-follow-tags", "--recurse-submodules=no", "--force-with-lease="+ref+":"+p.ExpectedRemote,
		"origin", p.Target+":"+ref)
	remote, err := g.remoteHead(ctx, co.dir, item.Branch, co.cred)
	switch {
	case err != nil:
		return fmt.Errorf("the remote could not be read after the push: %w", err)
	case remote == p.Target:
		return nil
	case remote != p.ExpectedRemote:
		return fmt.Errorf("%w from %s to %s during publication", errFactoryPublishRemoteMoved, factorySeedShortSHA(p.ExpectedRemote), factorySeedShortSHA(remote))
	case pushErr != nil:
		return fmt.Errorf("%w: %v", errFactoryPublishRetry, pushFailure(item.Branch, raw, pushErr))
	default:
		return fmt.Errorf("%w: remote still holds the previous head after the push", errFactoryPublishRetry)
	}
}
