package bridge

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type factoryGit struct {
	fleet *Fleet
	// beforeSeedWrite runs before each selected file a seed applies, so a test
	// can interrupt a seed at an exact point instead of racing a real failure.
	// A seed that stops here has already changed the worktree, which is what
	// makes the effect journal record an uncertain outcome.
	beforeSeedWrite func(path string) error
	// pictures is the store the seed reads an approved picture's bytes from, so
	// the item's branch holds the pictures beside the plan (pictures P2). It is
	// nil on a git value a test built without a store, which is fine for an
	// approval that carries no pictures.
	pictures *factoryPictureStore
}

func newFactoryGit(fleet *Fleet) *factoryGit { return &factoryGit{fleet: fleet} }

var factorySafeID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]{0,79}$`)
var factoryDeliveryRoundPattern = regexp.MustCompile(`^[1-9][0-9]*$`)

// factoryGitIdentity is the committer identity the factory supplies to git
// commands that create commits (merge, rebase) under gitEnv's
// GIT_CONFIG_GLOBAL=/dev/null isolation, so they never depend on local or
// machine git config.
var factoryGitIdentity = []string{"-c", "user.name=Marshal Factory", "-c", "user.email=factory@marshal.invalid"}

func factoryGitArgs(args ...string) []string {
	out := make([]string, 0, len(factoryGitIdentity)+len(args))
	out = append(out, factoryGitIdentity...)
	out = append(out, args...)
	return out
}

func factoryGitBranchOwned(item FactoryItem) bool {
	if !factorySafeID.MatchString(item.ID) || !factoryBranchOwned(item) {
		return false
	}
	if item.Branch == "marshal/factory/"+item.ID {
		return true
	}
	suffix, ok := strings.CutPrefix(item.Branch, "marshal/factory/"+item.ID+"-r")
	return ok && factoryDeliveryRoundPattern.MatchString(suffix)
}

func (g *factoryGit) ownedCheckout(item FactoryItem, worker FactoryWorker) (Agent, error) {
	if !factoryGitBranchOwned(item) {
		return Agent{}, fmt.Errorf("factory: unsafe item ID or branch")
	}
	a, ok := g.fleet.ws.Agent(worker.AgentID)
	if !ok || a.FactoryItemID != item.ID || a.FactoryRole != worker.Role || a.FactorySpawnEffectID != worker.SpawnEffectID || a.SessionID != worker.SessionID || a.FactoryParked || a.SourceKind != "git" || a.SourceRef != item.RepoID {
		return Agent{}, fmt.Errorf("factory: checkout ownership mismatch")
	}
	return a, nil
}

func (g *factoryGit) checkout(item FactoryItem, worker FactoryWorker) (Agent, *agentRuntime, error) {
	a, err := g.ownedCheckout(item, worker)
	if err != nil {
		return Agent{}, nil, err
	}
	rt, err := g.fleet.runtimeForAgent(worker.AgentID)
	if err != nil {
		return Agent{}, nil, err
	}
	if g.fleet.sessionIDFor(rt) != worker.SessionID || g.fleet.git == nil {
		return Agent{}, nil, fmt.Errorf("factory: checkout runtime mismatch")
	}
	return a, rt, nil
}

// factoryWIPRef names the WIP ref a stalled worker's uncommitted worktree is
// checkpointed to: one per item and effect, so one effect's checkpoint never
// overwrites another's and a closed item's refs stay readable until the item is
// closed.
func factoryWIPRef(itemID, effectID string) string {
	return "refs/marshal/factory-wip/" + itemID + "/" + effectID
}

// checkpointWorkerWorktree commits the worker's uncommitted worktree changes
// (tracked and untracked) to the effect's WIP ref and returns the checkpoint
// commit. The worker's own branch, index and worktree are left as they were, so
// the retry starts from the same work and no item head, PR or round head moves.
// It returns "" when the worktree has nothing uncommitted to preserve.
func (g *factoryGit) checkpointWorkerWorktree(ctx context.Context, item FactoryItem, worker FactoryWorker, effect FactoryEffect) (string, error) {
	if !factorySafeID.MatchString(item.ID) || !factorySafeID.MatchString(effect.ID) {
		return "", fmt.Errorf("factory: unsafe item or effect ID for a checkpoint")
	}
	a, _, err := g.checkout(item, worker)
	if err != nil {
		return "", err
	}
	dir := a.Project
	head, err := g.git(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	status, err := g.git(ctx, dir, "-c", "core.quotePath=false", "status", "--porcelain", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil {
		return "", err
	}
	if status == "" {
		return "", nil
	}
	if _, err := g.git(ctx, dir, "add", "-A"); err != nil {
		return "", err
	}
	tree, err := g.git(ctx, dir, "write-tree")
	if err != nil {
		return "", err
	}
	message := "Factory checkpoint of the worker's work for " + item.ID + " (" + effect.ID + ")"
	checkpoint, err := g.git(ctx, dir, factoryGitArgs("commit-tree", tree, "-p", head, "-m", message)...)
	if err != nil {
		return "", err
	}
	if _, err := g.git(ctx, dir, "update-ref", factoryWIPRef(item.ID, effect.ID), checkpoint); err != nil {
		return "", err
	}
	// Restore the index to the worker's head: the branch and worktree stay
	// untouched, so the retry starts from the same uncommitted work, and the
	// checkpoint commit stays readable on the WIP ref.
	if _, err := g.git(ctx, dir, "reset", "--quiet", "HEAD"); err != nil {
		return "", err
	}
	return checkpoint, nil
}

// releaseWorkerWIPRefs removes the WIP refs a stalled turn checkpointed for
// one item once it is closed and its checkout is reclaimed. A discarded item's
// refs stay readable: only a closed item releases them.
func (g *factoryGit) releaseWorkerWIPRefs(ctx context.Context, item FactoryItem, dir string) {
	if g == nil || g.fleet == nil || g.fleet.git == nil || !factorySafeID.MatchString(item.ID) {
		return
	}
	if item.State != "closed" {
		// A discarded or running item keeps its WIP refs readable: only a
		// closed item releases them.
		return
	}
	prefix := "refs/marshal/factory-wip/" + item.ID + "/"
	out, err := g.git(ctx, dir, "for-each-ref", "--format=%(refname)", prefix)
	if err != nil || out == "" {
		return
	}
	for _, ref := range strings.Split(out, "\n") {
		ref = strings.TrimSpace(ref)
		if ref == "" || !strings.HasPrefix(ref, prefix) {
			continue
		}
		if _, err := g.git(ctx, dir, "update-ref", "-d", ref); err != nil {
			slog.Default().Warn("webbridge: delete a factory WIP ref failed", "ref", ref, "err", err)
		}
	}
}

func (g *factoryGit) git(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := g.fleet.git.runCtx(ctx, dir, Credential{}, append([]string{"--no-replace-objects"}, args...)...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func (g *factoryGit) state(ctx context.Context, dir string) (head, tree, branch string, dirty bool, err error) {
	if head, err = g.git(ctx, dir, "rev-parse", "HEAD"); err != nil {
		return
	}
	if tree, err = g.git(ctx, dir, "rev-parse", "HEAD^{tree}"); err != nil {
		return
	}
	if branch, err = g.git(ctx, dir, "symbolic-ref", "--quiet", "--short", "HEAD"); err != nil {
		if !isGitExit(err, 1) {
			return
		}
		branch, err = "", nil
	}
	var status string
	if status, err = g.git(ctx, dir, "status", "--porcelain", "--untracked-files=all", "--ignore-submodules=none"); err != nil {
		return
	}
	dirty = status != ""
	return
}

// factorySeedEdit is one selected file a seed will apply: where it goes, what
// it becomes, and the bytes the approval froze. A delete carries no content.
type factorySeedEdit struct {
	Path       string
	Operation  string
	Content    []byte
	Executable bool
}

// Seed creates the one owned branch and commits the exact approved inputs via ACP.
//
// A snapshot-bearing approval is applied as well: every selected file is
// verified against the blob store and the approved base commit before anything
// is written, so a selection that cannot be applied exactly leaves the checkout
// untouched. Bytes come from this bridge's own store, never from the planner's
// workspace, which may no longer exist.
func (g *factoryGit) Seed(ctx context.Context, item FactoryItem, worker FactoryWorker) (head, tree string, err error) {
	a, rt, err := g.checkout(item, worker)
	if err != nil {
		return "", "", factorySeedRefused(err)
	}
	if worker.Role != "implementer" || item.BaseSHA == "" || len(item.Approvals) == 0 {
		return "", "", factorySeedRefused(fmt.Errorf("factory: seed requires an approved implementer and base"))
	}
	old, _, _, dirty, err := g.state(ctx, a.Project)
	status := ""
	if err != nil { // A prepared checkout starts detached; read HEAD without a branch.
		old, err = g.git(ctx, a.Project, "rev-parse", "HEAD")
		if err != nil {
			return "", "", factorySeedRefused(err)
		}
		if status, err = g.git(ctx, a.Project, "status", "--porcelain", "--untracked-files=all"); err != nil {
			return "", "", factorySeedRefused(err)
		}
		dirty = status != ""
	} else if dirty {
		// Only the failing case needs the paths: state reports the tree dirty
		// without keeping what git listed.
		if status, err = g.git(ctx, a.Project, "status", "--porcelain", "--untracked-files=all"); err != nil {
			return "", "", factorySeedRefused(err)
		}
	}
	if dirty || old != item.BaseSHA {
		return "", "", factorySeedRefused(factorySeedCheckoutRefusal(status, old, item.BaseSHA))
	}
	ap := item.Approvals[len(item.Approvals)-1]
	if ap.EditSnapshot != nil && ap.EditSnapshot.BaseCommit != item.BaseSHA {
		return "", "", factorySeedRefused(fmt.Errorf("factory: snapshot base does not match approved base"))
	}
	// The whole selection is verified before the branch is created: a seed that
	// cannot be applied in full must not leave a half-written branch behind.
	edits, err := g.preflightSeed(ctx, a.Project, item.BaseSHA, ap.EditSnapshot)
	if err != nil {
		return "", "", factorySeedRefused(err)
	}
	// So is every approved input. The seed commits each one into the item's
	// factory folder at the path it was read from, with the bytes the approval
	// bound, so a worker never depends on a commit its clone cannot fetch
	// (design D5).
	inputs, err := factorySeedInputs(a.Project, item.ID, ap, g.pictures)
	if err != nil {
		return "", "", factorySeedRefused(err)
	}
	if _, err = g.git(ctx, a.Project, "show-ref", "--verify", "refs/heads/"+item.Branch); err == nil {
		return "", "", factorySeedRefused(fmt.Errorf("factory: branch already exists"))
	}
	// The branch is created here: every refusal above changed nothing, and
	// everything from this point on is an outcome the journal must treat as
	// uncertain rather than retryable (Decision 6).
	if _, err = g.git(ctx, a.Project, "switch", "-c", item.Branch); err != nil {
		return "", "", err
	}
	base := filepath.Join(a.Project, "docs", "marshal-factory")
	dir := filepath.Join(base, item.ID)
	for _, p := range []string{filepath.Join(a.Project, "docs"), base, dir} {
		info, e := os.Lstat(p)
		if e == nil && (!info.IsDir() || info.Mode()&os.ModeSymlink != 0) {
			return "", "", fmt.Errorf("factory: unsafe docs path %s", p)
		}
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			return "", "", e
		}
	}
	if err = os.MkdirAll(dir, 0o755); err != nil {
		return "", "", err
	}
	staged := make([]string, 0, 2+len(edits)+len(inputs))
	for name, data := range map[string]string{"plan.md": ap.Plan, "spec.md": ap.Spec} {
		p := filepath.Join(dir, name)
		if _, e := os.Lstat(p); e == nil {
			return "", "", fmt.Errorf("factory: seed file already exists")
		} else if !errors.Is(e, os.ErrNotExist) {
			return "", "", e
		}
		if err = os.WriteFile(p, []byte(data), 0o644); err != nil {
			return "", "", err
		}
		staged = append(staged, "docs/marshal-factory/"+item.ID+"/"+name)
	}
	// Every approved input is written beside the plan and spec, with the bytes
	// the approval bound. applySeedEdit creates the input's directories, refuses
	// a path outside the checkout or through a symlink, and writes through a
	// temp file so the destination never resolves one.
	for _, input := range inputs {
		if err = applySeedEdit(a.Project, input); err != nil {
			return "", "", err
		}
		staged = append(staged, input.Path)
	}
	for _, edit := range edits {
		if g.beforeSeedWrite != nil {
			if err = g.beforeSeedWrite(edit.Path); err != nil {
				return "", "", err
			}
		}
		if err = applySeedEdit(a.Project, edit); err != nil {
			return "", "", err
		}
		staged = append(staged, edit.Path)
	}
	// Exactly the intended paths are staged. Never "git add -A": a seed applies
	// an approved selection, not whatever the checkout happens to hold.
	if _, err = g.git(ctx, a.Project, append([]string{"add", "--"}, staged...)...); err != nil {
		return "", "", err
	}
	if _, err = g.fleet.commitSession(ctx, rt, "Seed factory plan and spec for "+item.ID); err != nil {
		return "", "", err
	}
	head, tree, branch, dirty, err := g.state(ctx, a.Project)
	if err != nil {
		return "", "", err
	}
	if branch != item.Branch || dirty || head == old {
		return "", "", fmt.Errorf("factory: seed commit did not produce a clean owned branch")
	}
	if err = g.verifySeed(ctx, a.Project, head, append(edits, inputs...)); err != nil {
		return "", "", err
	}
	return head, tree, nil
}

// factorySeedRefused marks a seed error as a refusal: the seed stopped before it
// created the branch, so nothing changed and the effect is retryable rather
// than uncertain (Decision 6).
func factorySeedRefused(err error) error {
	if errors.Is(err, ErrFactoryRefused) {
		return err
	}
	return fmt.Errorf("%w: %v", ErrFactoryRefused, err)
}

// factorySeedCheckoutRefusal explains why a seed refused its checkout: a dirty
// tree names up to three of the paths git status listed, and a head that is not
// the approved base names both commits.
func factorySeedCheckoutRefusal(status, head, base string) error {
	var why []string
	if paths := factorySeedStatusPaths(status, 3); len(paths) > 0 {
		why = append(why, "dirty: "+strings.Join(paths, ", "))
	}
	if head != base {
		why = append(why, fmt.Sprintf("head %s is not the approved base %s", factorySeedShortSHA(head), factorySeedShortSHA(base)))
	}
	if len(why) == 0 {
		why = append(why, "not at approved base")
	}
	return fmt.Errorf("factory: seed checkout is not usable: %s", strings.Join(why, "; "))
}

// factorySeedStatusPaths names at most limit paths from `git status --porcelain`
// output. A rename keeps the whole "old -> new" field: either side identifies
// the change.
func factorySeedStatusPaths(status string, limit int) []string {
	var paths []string
	for _, line := range strings.Split(status, "\n") {
		if len(line) < 4 {
			continue
		}
		if p := strings.TrimSpace(line[3:]); p != "" {
			paths = append(paths, p)
		}
		if len(paths) == limit {
			break
		}
	}
	return paths
}

func factorySeedShortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	if sha == "" {
		return "(none)"
	}
	return sha
}

// raw runs git and returns its output untrimmed, because a seed compares bytes.
func (g *factoryGit) raw(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return g.fleet.git.runCtx(ctx, dir, Credential{}, append([]string{"--no-replace-objects"}, args...)...)
}

// baseFileAt reads one repository-relative path as it was at commit. A path
// that commit does not hold is reported as absent rather than as an error.
func (g *factoryGit) baseFileAt(ctx context.Context, dir, commit, rel string) ([]byte, bool, error) {
	spec := commit + ":" + rel
	// The commit must resolve before a failed lookup can be read as absence;
	// otherwise a repository error would pass a create over a tracked file.
	if _, err := g.raw(ctx, dir, "cat-file", "-e", commit+"^{commit}"); err != nil {
		return nil, false, fmt.Errorf("factory: base commit %s does not resolve: %v", commit, err)
	}
	if _, err := g.raw(ctx, dir, "cat-file", "-e", spec); err != nil {
		return nil, false, nil
	}
	data, err := g.raw(ctx, dir, "show", spec)
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

// preflightSeed checks every selected file before the seed mutates anything: the
// approved base is the one the snapshot was taken against, the path stays inside
// the checkout and traverses no symlink, the blob store holds the exact bytes the
// file must become, and the file is at the base commit exactly as the approval
// recorded it. Only a selection that passes all of this is written.
func (g *factoryGit) preflightSeed(ctx context.Context, dir, base string, snap *EditSnapshot) ([]factorySeedEdit, error) {
	if snap == nil {
		return nil, nil
	}
	if err := factoryValidateSnapshot(snap); err != nil {
		return nil, err
	}
	blobs := filepath.Join(g.fleet.stateDir, plannerDirName, plannerBlobDirName)
	edits := make([]factorySeedEdit, 0, len(snap.Files))
	for _, file := range snap.Files {
		if err := factoryInsideCheckout(dir, file.Path); err != nil {
			return nil, err
		}
		if err := factoryNoSymlinkComponent(dir, file.Path); err != nil {
			return nil, err
		}
		atBase, present, err := g.baseFileAt(ctx, dir, base, file.Path)
		if err != nil {
			return nil, err
		}
		switch file.Operation {
		case plannerFileCreate:
			if present {
				return nil, fmt.Errorf("factory: snapshot creates %s, which the approved base already holds", file.Path)
			}
			// The worktree can hold a file the base does not (an untracked or
			// ignored one). Writing over it would lose bytes the user never
			// reviewed, so a create requires the path to be absent.
			if _, statErr := os.Lstat(filepath.Join(dir, filepath.FromSlash(file.Path))); statErr == nil {
				return nil, fmt.Errorf("factory: snapshot creates %s, which the checkout already holds", file.Path)
			} else if !errors.Is(statErr, os.ErrNotExist) {
				return nil, statErr
			}
		case plannerFileModify, plannerFileDelete:
			if !present {
				return nil, fmt.Errorf("factory: snapshot %ss %s, which the approved base does not hold", file.Operation, file.Path)
			}
			if plannerDigest(atBase) != file.BaseSHA256 {
				return nil, fmt.Errorf("factory: %s changed since the snapshot was taken", file.Path)
			}
		}
		edit := factorySeedEdit{Path: file.Path, Operation: file.Operation, Executable: file.Executable}
		if file.Operation != plannerFileDelete {
			data, err := os.ReadFile(filepath.Join(blobs, file.ContentSHA256))
			if err != nil {
				return nil, fmt.Errorf("factory: snapshot blob for %s is missing: %v", file.Path, err)
			}
			if plannerDigest(data) != file.ContentSHA256 {
				return nil, fmt.Errorf("factory: snapshot blob for %s does not hash to what the approval recorded", file.Path)
			}
			edit.Content = data
		}
		edits = append(edits, edit)
	}
	return edits, nil
}

// factoryInsideCheckout refuses a path that does not resolve inside root. The
// repository-relative rule already forbids "..", and this is the check that
// holds even if that one is ever relaxed.
func factoryInsideCheckout(root, rel string) error {
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if abs != root && !strings.HasPrefix(abs, root+string(os.PathSeparator)) {
		return fmt.Errorf("factory: selected path %q is outside the checkout", rel)
	}
	return nil
}

// factoryNoSymlinkComponent refuses a path whose existing elements are symlinks.
// A capture refuses a symlink, so a component that is now one appeared after the
// selection was reviewed, and writing through it would change a file the user
// never selected.
func factoryNoSymlinkComponent(root, rel string) error {
	cur := root
	for _, part := range strings.Split(rel, "/") {
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("factory: selected path %q traverses a symlink", rel)
		}
	}
	return nil
}

// applySeedEdit writes or removes exactly one selected file, through a temp file
// in the same directory so the destination never resolves through a symlink, and
// with the one mode the selection recorded.
func applySeedEdit(root string, edit factorySeedEdit) error {
	if err := factoryInsideCheckout(root, edit.Path); err != nil {
		return err
	}
	if err := factoryNoSymlinkComponent(root, edit.Path); err != nil {
		return err
	}
	abs := filepath.Join(root, filepath.FromSlash(edit.Path))
	info, err := os.Lstat(abs)
	present := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if present && (info.IsDir() || info.Mode()&os.ModeSymlink != 0) {
		return fmt.Errorf("factory: selected path %q is not a regular file", edit.Path)
	}
	if present && edit.Operation == plannerFileCreate {
		// Preflight already refused this; re-checking here closes the window
		// between the two, which is the one a concurrent writer could use.
		return fmt.Errorf("factory: selected path %q is present, so it cannot be created", edit.Path)
	}
	if edit.Operation == plannerFileDelete {
		if !present {
			return fmt.Errorf("factory: selected path %q is not present to delete", edit.Path)
		}
		return os.Remove(abs)
	}
	parent := filepath.Dir(abs)
	if err = os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	// Re-check after creating the directory: MkdirAll follows whatever it
	// finds, so a component that became a symlink in the meantime is refused
	// here rather than written through.
	if err = factoryNoSymlinkComponent(root, edit.Path); err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if edit.Executable {
		mode = 0o755
	}
	tmp, err := os.CreateTemp(parent, ".marshal-seed-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	fail := func(cause error) error {
		_ = tmp.Close()
		_ = os.Remove(name)
		return cause
	}
	if _, err = tmp.Write(edit.Content); err != nil {
		return fail(err)
	}
	if err = tmp.Chmod(mode); err != nil {
		return fail(err)
	}
	if err = tmp.Sync(); err != nil {
		return fail(err)
	}
	if err = tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err = os.Rename(name, abs); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

// factorySeedInputPath is where the seed commits one recorded input: under the
// item's factory folder, at the path it was read from. It is the path a prompt
// names, so a worker reads the approved bytes from its own checkout.
func factorySeedInputPath(itemID, rawPath string) string {
	rel, err := factorySourcePath(rawPath)
	if err != nil {
		// An approval the bridge would have refused: name the path as recorded
		// rather than inventing one, so the prompt does not claim a file it
		// never wrote.
		rel = rawPath
	}
	return "docs/marshal-factory/" + itemID + "/inputs/" + rel
}

// factorySeedFilePath is where the seed commits the plan or the spec itself,
// beside the inputs it was read from.
func factorySeedFilePath(itemID, name string) string {
	return "docs/marshal-factory/" + itemID + "/" + name
}

// factorySeedInput is one approved input as the seed writes it: the checkout
// path under the item's factory folder, and the approved bytes. It is a seed
// edit so the same writer, the same refusals and the same after-commit
// verification apply to an input as to a reviewed file selection.
//
// factorySeedInputs answers them for one approval, before the seed creates the
// branch: an input whose path leaves the checkout, or would be written twice
// with different bytes, is a refusal that changes nothing (design D5).
func factorySeedInputs(root, itemID string, ap FactoryApproval, pictures *factoryPictureStore) ([]factorySeedEdit, error) {
	inputs := factoryApprovalInputs(ap.Plan, ap.Spec, ap.PlanFrom, ap.SpecFrom)
	edits := make([]factorySeedEdit, 0, len(inputs)+len(ap.Pictures))
	seen := make(map[string][]byte, len(inputs))
	for _, input := range inputs {
		rel, err := factorySourcePath(input.Source.Path)
		if err != nil {
			return nil, err
		}
		target := factorySeedInputPath(itemID, rel)
		if prior, ok := seen[target]; ok {
			// A plan and a spec read from one file are one input. Only the same
			// bytes, though: two different approvals of one path would make the
			// second write the first's bytes, so the seed refuses instead.
			if !bytes.Equal(prior, []byte(input.Text)) {
				return nil, fmt.Errorf("factory: the plan and the spec both name %s, with different bytes", rel)
			}
			continue
		}
		seen[target] = []byte(input.Text)
		if err := factoryInsideCheckout(root, target); err != nil {
			return nil, err
		}
		if err := factoryNoSymlinkComponent(root, target); err != nil {
			return nil, err
		}
		edits = append(edits, factorySeedEdit{Path: target, Operation: plannerFileCreate, Content: []byte(input.Text)})
	}
	// Each approved picture rides beside the plan, its exact approved bytes read
	// from the picture store (pictures P2). A picture the store cannot supply, or
	// whose bytes no longer match what was approved, refuses the seed before the
	// branch is created.
	//
	// A host without the home's picture store — a peer host running an item
	// whose approval carries pictures, which P4 puts out of scope — seeds
	// without them rather than refusing: a missing picture never stops an item
	// (pictures P6).
	if pictures == nil || pictures.dir == "" {
		return edits, nil
	}
	for _, pic := range ap.Pictures {
		name, err := factoryValidatePictureName(pic.Name)
		if err != nil {
			return nil, err
		}
		rc, _, err := pictures.open(pic.SHA256)
		if err != nil {
			return nil, fmt.Errorf("factory: approved picture %s is unavailable: %v", name, err)
		}
		data, err := io.ReadAll(io.LimitReader(rc, factoryPictureMaxBytes+1))
		_ = rc.Close()
		if err != nil {
			return nil, err
		}
		if len(data) != pic.Bytes || factoryDigest(data) != pic.SHA256 {
			return nil, fmt.Errorf("factory: approved picture %s does not match what was approved", name)
		}
		target := factorySeedFilePath(itemID, "pictures/"+name)
		if err := factoryInsideCheckout(root, target); err != nil {
			return nil, err
		}
		if err := factoryNoSymlinkComponent(root, target); err != nil {
			return nil, err
		}
		edits = append(edits, factorySeedEdit{Path: target, Operation: plannerFileCreate, Content: data})
	}
	return edits, nil
}

// verifySeed holds the commit to the selection it applied: every selected file's
// committed bytes are the frozen bytes, and every deleted path is gone.
func (g *factoryGit) verifySeed(ctx context.Context, dir, head string, edits []factorySeedEdit) error {
	if len(edits) == 0 {
		return nil
	}
	// Status is read once more after the commit: an unselected change the
	// session commit did not take would otherwise leave a silent residue.
	status, err := g.git(ctx, dir, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return err
	}
	if status != "" {
		return fmt.Errorf("factory: seed left uncommitted changes")
	}
	for _, edit := range edits {
		committed, present, err := g.baseFileAt(ctx, dir, head, edit.Path)
		if err != nil {
			return err
		}
		if edit.Operation == plannerFileDelete {
			if present {
				return fmt.Errorf("factory: seed did not delete %s", edit.Path)
			}
			continue
		}
		if !present || !bytes.Equal(committed, edit.Content) {
			return fmt.Errorf("factory: seed committed different bytes for %s", edit.Path)
		}
	}
	return nil
}

func (g *factoryGit) remoteHead(ctx context.Context, dir, branch string, cred Credential) (string, error) {
	out, err := g.fleet.git.runCtx(ctx, dir, cred, "ls-remote", "origin", "refs/heads/"+branch)
	if err != nil {
		return "", err
	}
	line := strings.TrimSpace(string(out))
	if line == "" {
		return "", nil
	}
	fields := strings.Fields(line)
	if len(fields) != 2 || fields[1] != "refs/heads/"+branch {
		return "", fmt.Errorf("factory: unexpected remote ref response")
	}
	return fields[0], nil
}

// Publish only sends the observed local HEAD when the remote still equals the
// controller's expected SHA. A lost push response is resolved by rereading it.
// A head that is not built on the expected remote head is sent with the lease
// PublishLease uses, because a plain push of it could only be rejected.
func (g *factoryGit) Publish(ctx context.Context, item FactoryItem, worker FactoryWorker, expectedRemote string) (head, tree string, err error) {
	return g.publish(ctx, item, worker, expectedRemote, false)
}

// PublishLease is Publish with the one force the factory ever uses: the push is
// leased on the head the item published before, so a restacked branch replaces
// that head and nothing else (spec §4.3). A remote that moved under the item is
// refused rather than overwritten, and a lost push response is resolved by
// rereading the remote exactly as Publish resolves one.
func (g *factoryGit) PublishLease(ctx context.Context, item FactoryItem, worker FactoryWorker, expectedRemote string) (head, tree string, err error) {
	return g.publish(ctx, item, worker, expectedRemote, true)
}

// publish is the one publication path: the checkout's own clean branch, pushed
// to the item's branch only from the remote head the controller expects, with
// the remote read back afterwards so an uncertain push is settled by evidence.
func (g *factoryGit) publish(ctx context.Context, item FactoryItem, worker FactoryWorker, expectedRemote string, lease bool) (head, tree string, err error) {
	a, _, err := g.checkout(item, worker)
	if err != nil {
		return "", "", err
	}
	if worker.Role != "implementer" {
		return "", "", fmt.Errorf("factory: only implementer can publish")
	}
	head, tree, branch, dirty, err := g.state(ctx, a.Project)
	if err != nil {
		return "", "", err
	}
	if branch != item.Branch || dirty {
		return "", "", fmt.Errorf("factory: publication requires clean owned branch")
	}
	return g.pushAt(ctx, a.Project, item, head, tree, expectedRemote, lease)
}

// pushResult is the home's push of a result a host produced (design H2,
// decision 2). On the home's own host the checkout and the home are the same
// machine, so the push is today's push from that checkout; plan 3 changes only
// the transport. The checkout is checked again for ownership and cleanliness
// and must still stand on the produced head and tree.
func (g *factoryGit) pushResult(ctx context.Context, item FactoryItem, worker FactoryWorker, head, tree, expectedRemote string, lease bool) (string, string, error) {
	a, _, err := g.checkout(item, worker)
	if err != nil {
		return "", "", err
	}
	if worker.Role != "implementer" {
		return "", "", fmt.Errorf("factory: only implementer can publish")
	}
	current, currentTree, branch, dirty, err := g.state(ctx, a.Project)
	if err != nil {
		return "", "", err
	}
	if branch != item.Branch || dirty {
		return "", "", fmt.Errorf("factory: publication requires clean owned branch")
	}
	if current != head || currentTree != tree {
		return "", "", fmt.Errorf("factory: checkout does not match the produced result")
	}
	return g.pushAt(ctx, a.Project, item, head, tree, expectedRemote, lease)
}

// pushHostResult is the home's push of a peer host's result (design H3,
// decision 2). The host sends a bundle of the commits from the base the home
// named up to the head it produced; the home verifies the bundle, fetches it
// into its own mirror, and pushes from there with the same expected-remote
// checks every other publication makes. A bundle that fails any check is
// refused and nothing is pushed (design H3, decision 5).
func (g *factoryGit) pushHostResult(ctx context.Context, item FactoryItem, worker FactoryWorker, res factoryHostResult, base, expectedRemote string, lease bool) (string, string, error) {
	if worker.Role != "implementer" {
		return "", "", fmt.Errorf("factory: only implementer can publish")
	}
	if res.Bundle == nil {
		return "", "", fmt.Errorf("factory: the host produced no result bundle")
	}
	mirror, err := g.receiveResult(ctx, item, res, base)
	if err != nil {
		return "", "", err
	}
	// The item's branch in the home's mirror now stands on the verified head,
	// and nothing else in that mirror moved, so the push from there is the push
	// the checkout would have made.
	return g.pushRefAt(ctx, mirror, "refs/heads/"+item.Branch, item, res.HeadSHA, res.TreeSHA, expectedRemote, lease)
}

// receiveResult verifies a peer host's result bundle and fetches it into the
// home's mirror (design H3, decision 2). Every rule decision 2 names is checked
// here, before anything can be pushed:
//
//   - the bundle's prerequisites are commits the home already holds — git's
//     own bundle verify answers that — and the base the home named is the one
//     it was made from;
//   - the head the host claims is in the bundle, and it is the only head the
//     bundle carries: a foreign head is refused;
//   - that head descends from the base the home named, and its tree is the one
//     the host claimed.
//
// A bundle that fails any of them is refused and the home's mirror keeps the
// refs it had (decision 5): the objects that arrived are left unreferenced for
// git to prune, and no ref can push them.
func (g *factoryGit) receiveResult(ctx context.Context, item FactoryItem, res factoryHostResult, base string) (string, error) {
	if g == nil || g.fleet == nil || g.fleet.git == nil {
		return "", fmt.Errorf("factory: git unavailable")
	}
	// The home is the receiving side of the result bundle, so it closes the
	// stream whether the bundle is accepted or refused: a file-backed bundle
	// removes its temporary file, and a peer's stream is released.
	if res.Bundle != nil && res.Bundle.Body != nil {
		defer func() { _ = res.Bundle.Body.Close() }()
	}
	if !factoryCommitPattern.MatchString(res.HeadSHA) || !factoryCommitPattern.MatchString(res.TreeSHA) {
		return "", fmt.Errorf("factory: result names %q/%q, not full commits", res.HeadSHA, res.TreeSHA)
	}
	if !factoryCommitPattern.MatchString(base) {
		return "", fmt.Errorf("factory: result base %q is not a full commit", base)
	}
	if !factoryGitBranchOwned(item) {
		return "", fmt.Errorf("factory: unsafe item ID or branch")
	}
	offer := res.Bundle.Offer
	if len(distinctSHAs(offer.Refs)) != 1 || !factoryOfferNamesSHA(offer, res.HeadSHA) {
		return "", fmt.Errorf("factory: result bundle does not carry the produced head %s and nothing else", res.HeadSHA)
	}
	if !factoryOfferHasPrereq(offer, base) {
		return "", fmt.Errorf("factory: result bundle is not made from the base %s the home named", base)
	}
	mirror := g.fleet.mirrorDirForSource(item.RepoID)
	if _, err := os.Stat(filepath.Join(mirror, "HEAD")); err != nil {
		return "", fmt.Errorf("factory: the home has no mirror of %s to verify a result against", item.RepoID)
	}
	git := g.fleet.git
	mu := git.mirrorMutex(mirror)
	mu.Lock()
	defer mu.Unlock()
	if _, err := git.runCtx(ctx, mirror, Credential{}, "cat-file", "-e", base+"^{commit}"); err != nil {
		return "", fmt.Errorf("factory: the home does not hold the base %s the result was made from", base)
	}
	// The bundle is received under the ref its own offer names, so a refusal
	// below never leaves the item's branch moved in the home's mirror.
	if err := factoryReceiveBundle(ctx, git, mirror, *res.Bundle, g.fleet.factoryBundleLimit()); err != nil {
		return "", err
	}
	headRef := offerRefFor(offer, res.HeadSHA)
	drop := func() {
		_, _ = git.runCtx(context.WithoutCancel(ctx), mirror, Credential{}, "update-ref", "-d", headRef)
	}
	if _, err := git.runCtx(ctx, mirror, Credential{}, "merge-base", "--is-ancestor", base, res.HeadSHA); err != nil {
		drop()
		return "", fmt.Errorf("factory: result head %s does not descend from the base %s the home named", res.HeadSHA, base)
	}
	tree, err := git.runCtx(ctx, mirror, Credential{}, "rev-parse", res.HeadSHA+"^{tree}")
	if err != nil || strings.TrimSpace(string(tree)) != res.TreeSHA {
		drop()
		return "", fmt.Errorf("factory: result head %s is not the tree %s the host claimed", res.HeadSHA, res.TreeSHA)
	}
	if _, err := git.runCtx(ctx, mirror, Credential{}, "update-ref", "refs/heads/"+item.Branch, res.HeadSHA); err != nil {
		drop()
		return "", fmt.Errorf("factory: record the result in the home's mirror: %w", err)
	}
	drop()
	return mirror, nil
}

// factoryOfferHasPrereq reports whether an offer names this commit as one the
// bundle excludes: the base it was made from.
func factoryOfferHasPrereq(offer factoryBundleOffer, sha string) bool {
	for _, pre := range offer.Prereqs {
		if pre == sha {
			return true
		}
	}
	return false
}

// offerRefFor answers the ref an offer moves this commit to.
func offerRefFor(offer factoryBundleOffer, sha string) string {
	refs := make([]string, 0, len(offer.Refs))
	for ref, named := range offer.Refs {
		if named == sha {
			refs = append(refs, ref)
		}
	}
	sort.Strings(refs)
	if len(refs) == 0 {
		return ""
	}
	return refs[0]
}

// pushAt sends one produced head to the item's branch only from the remote head
// the controller expects, with the remote read back afterwards so an uncertain
// push is settled by evidence. The checkout pushes its own HEAD; a peer host's
// result is pushed from the home's mirror by pushHostResult.
func (g *factoryGit) pushAt(ctx context.Context, dir string, item FactoryItem, head, tree, expectedRemote string, lease bool) (string, string, error) {
	return g.pushRefAt(ctx, dir, "HEAD", item, head, tree, expectedRemote, lease)
}

// errFactoryPublishRewind says the checkout's head is an ancestor of the
// delivery branch's head, so publishing it would move the branch backwards.
// Nothing was pushed: this is a definite refusal, not an uncertain outcome.
var errFactoryPublishRewind = errors.New("factory: publish would rewind the delivery branch")

// factoryPublishRewindError is the refusal errFactoryPublishRewind names: the
// checkout's head, the delivery branch's head it is an ancestor of, and what
// publishing it would discard. It unwraps to errFactoryPublishRewind, so a
// caller asks for a rewind without reading its words.
type factoryPublishRewindError struct {
	Head    string
	Remote  string
	Discard string
}

func (e *factoryPublishRewindError) Error() string {
	return fmt.Sprintf("%s: the checkout stands on %s, an ancestor of %s; publishing it would discard %s",
		errFactoryPublishRewind, factorySeedShortSHA(e.Head), factorySeedShortSHA(e.Remote), e.Discard)
}

func (e *factoryPublishRewindError) Unwrap() error { return errFactoryPublishRewind }

// pushRefAt is the one publication push: source names the local ref that
// carries head (HEAD in a checkout, the fetched result branch in the home's
// mirror). The remote head is read, compared with the one the controller
// expects, and read back after the push, so an uncertain push is settled by
// evidence whichever repository it came from.
func (g *factoryGit) pushRefAt(ctx context.Context, dir, ref string, item FactoryItem, head, tree, expectedRemote string, lease bool) (string, string, error) {
	repo, ok := g.fleet.ws.Repo(item.RepoID)
	if !ok {
		return "", "", ErrUnknownRepo
	}
	cred, err := g.fleet.creds.Resolve(ctx, DefaultOwnerID, repo.CredRef)
	if err != nil {
		return "", "", err
	}
	remote, err := g.remoteHead(ctx, dir, item.Branch, cred)
	if err != nil {
		return "", "", err
	}
	if remote == head {
		return head, tree, nil
	}
	if err := g.publishRewindRefusal(ctx, dir, item.Branch, cred, head, remote); err != nil {
		return "", "", err
	}
	if remote != expectedRemote {
		return "", "", fmt.Errorf("factory: remote branch changed from expected SHA")
	}
	// A head that does not descend from the published one — an implementer that
	// rewrote history — cannot be a fast-forward, so a plain push would be
	// rejected every time. It is sent leased on the head the item published,
	// which replaces exactly that head and nothing else.
	if !lease && expectedRemote != "" && !g.descends(ctx, dir, expectedRemote, head) {
		lease = true
	}
	var pushErr error
	if ref == "HEAD" {
		// A checkout's own publication is unchanged: the same push the factory
		// has always made from the worker's tree.
		if lease && expectedRemote != "" {
			_, pushErr = g.fleet.git.PushLease(dir, item.Branch, expectedRemote, cred)
		} else {
			_, pushErr = g.fleet.git.Push(dir, item.Branch, cred)
		}
	} else if lease && expectedRemote != "" {
		_, pushErr = g.fleet.git.PushRefLease(dir, ref, item.Branch, expectedRemote, cred)
	} else {
		_, pushErr = g.fleet.git.PushRef(dir, ref, item.Branch, cred)
	}
	remote, readErr := g.remoteHead(ctx, dir, item.Branch, cred)
	if readErr == nil && remote == head {
		return head, tree, nil
	}
	if pushErr != nil {
		return "", "", fmt.Errorf("factory: push outcome uncertain: %w", pushErr)
	}
	if readErr != nil {
		return "", "", fmt.Errorf("factory: pushed branch but remote verification failed: %w", readErr)
	}
	return "", "", fmt.Errorf("factory: remote did not reach expected head")
}

// publishRewindRefusal answers whether the checkout's head, head, is an ancestor
// of the delivery branch's head, remote: publishing it would discard the commits
// the branch carries past the checkout. It returns a definite refusal for that
// case, and nil otherwise.
//
// The remote head is named by ls-remote and the checkout may not hold it yet, so
// the branch is fetched before the ancestry is read. A remote commit that still
// cannot be read is not assumed to be a rewind: the publication goes on as it
// always did.
func (g *factoryGit) publishRewindRefusal(ctx context.Context, dir, branch string, cred Credential, head, remote string) error {
	if remote == "" || remote == head || !factoryCommitPattern.MatchString(remote) || !factoryCommitPattern.MatchString(head) {
		return nil
	}
	if _, err := g.git(ctx, dir, "cat-file", "-e", remote+"^{commit}"); err != nil {
		if _, err := g.fleet.git.runCtx(ctx, dir, cred, "fetch", "--no-tags", "origin", branch); err != nil {
			return nil
		}
		if _, err := g.git(ctx, dir, "cat-file", "-e", remote+"^{commit}"); err != nil {
			return nil
		}
	}
	if !g.descends(ctx, dir, head, remote) {
		return nil
	}
	discard := "commits"
	if out, err := g.git(ctx, dir, "rev-list", "--count", head+".."+remote); err == nil {
		if n := strings.TrimSpace(out); n != "" {
			discard = n + " commits"
		}
	}
	return &factoryPublishRewindError{Head: head, Remote: remote, Discard: discard}
}

// syncAdoptedHead fast-forwards the implementer's checkout onto the head the
// journal adopted for the delivery pull request, when the checkout stands
// clean on the item's branch behind it. It reports whether it moved the
// checkout.
//
// It only ever fast-forwards: the checkout's head must be an ancestor of the
// adopted head, and the tree clean on the item's own branch. A dirty
// checkout and a head with commits of its own are left alone, and the
// implementer's prompt names both heads instead. The adopted head was pushed
// outside the factory, so a commit the checkout does not hold is fetched
// first.
func (g *factoryGit) syncAdoptedHead(ctx context.Context, item FactoryItem, worker FactoryWorker) (bool, error) {
	if len(item.PRs) == 0 {
		return false, nil
	}
	adopted := strings.TrimSpace(item.PRs[len(item.PRs)-1].HeadSHA)
	if adopted == "" || !factoryCommitPattern.MatchString(adopted) {
		return false, nil
	}
	a, _, err := g.checkout(item, worker)
	if err != nil {
		return false, err
	}
	head, _, branch, dirty, err := g.state(ctx, a.Project)
	if err != nil {
		return false, err
	}
	if branch != item.Branch || dirty || head == adopted {
		return false, nil
	}
	repo, ok := g.fleet.ws.Repo(item.RepoID)
	if !ok {
		return false, ErrUnknownRepo
	}
	cred, err := g.fleet.creds.Resolve(ctx, DefaultOwnerID, repo.CredRef)
	if err != nil {
		return false, err
	}
	if _, err := g.git(ctx, a.Project, "cat-file", "-e", adopted+"^{commit}"); err != nil {
		if _, err := g.fleet.git.runCtx(ctx, a.Project, cred, "fetch", "--no-tags", "origin", item.Branch); err != nil {
			return false, err
		}
		if _, err := g.git(ctx, a.Project, "cat-file", "-e", adopted+"^{commit}"); err != nil {
			return false, err
		}
	}
	if !g.descends(ctx, a.Project, head, adopted) {
		// The checkout has commits of its own: merging the adopted head is
		// the implementer's work, never a fast-forward.
		return false, nil
	}
	if _, err := g.git(ctx, a.Project, "merge", "--ff-only", adopted); err != nil {
		return false, err
	}
	return true, nil
}

// adoptedHeadBehind reads the worker's checkout and answers the two heads the
// implementer's prompt names when the checkout could not be fast-forwarded
// onto the adopted head: the head the journal adopted for the delivery pull
// request and the checkout's own head. A checkout already on the adopted
// head answers none.
func (g *factoryGit) adoptedHeadBehind(ctx context.Context, item FactoryItem, worker FactoryWorker) (remote, head string, ok bool, err error) {
	if len(item.PRs) == 0 {
		return "", "", false, nil
	}
	remote = strings.TrimSpace(item.PRs[len(item.PRs)-1].HeadSHA)
	if remote == "" || !factoryCommitPattern.MatchString(remote) {
		return "", "", false, nil
	}
	a, _, err := g.checkout(item, worker)
	if err != nil {
		return "", "", false, err
	}
	head, _, branch, _, err := g.state(ctx, a.Project)
	if err != nil {
		return "", "", false, err
	}
	if branch != item.Branch || head == "" || head == remote {
		return "", "", false, nil
	}
	return remote, head, true, nil
}

// descends reports whether head is expectedRemote or built on it, so that
// pushing head is a fast-forward of the remote. A commit the checkout does not
// have cannot be an ancestor, and a check that fails for any reason is not a
// proof of descent: both read as a rewrite, which only ever takes the leased
// push.
func (g *factoryGit) descends(ctx context.Context, dir, expectedRemote, head string) bool {
	_, err := g.git(ctx, dir, "merge-base", "--is-ancestor", expectedRemote, head)
	return err == nil
}

// factoryCommitPattern is a full commit name, SHA-1 or SHA-256. Only a full
// name is handed to git as a revision here, so nothing a forge reports can be
// read as an option or a revision expression.
var factoryCommitPattern = regexp.MustCompile(`^[0-9a-f]{40}(?:[0-9a-f]{24})?$`)

// ConfirmsConflict reports whether git's own trial merge of head into base
// conflicts, computed in the repository's mirror.
//
// It is the question a Gitea-like forge cannot answer for itself: its mergeable
// is a boolean that reads false both for a conflict and for a value the server
// has not computed (design F4). The answer is git's, and it changes nothing: a
// merge tree is written into the object database and no working tree is
// touched, so a confirmation never disturbs a worker's checkout.
//
// Every way this can fail answers "not confirmed", which is the safe direction:
// the factory waits on an unconfirmed conflict, and waiting costs a round while
// a wrong conflict costs a repair of a branch that was fine.
func (g *factoryGit) ConfirmsConflict(ctx context.Context, item FactoryItem, head, base string) (bool, error) {
	if g == nil || g.fleet == nil || g.fleet.git == nil || g.fleet.ws == nil || g.fleet.creds == nil {
		return false, fmt.Errorf("factory: git unavailable")
	}
	if !factoryCommitPattern.MatchString(head) || !factoryCommitPattern.MatchString(base) {
		return false, fmt.Errorf("factory: a trial merge needs two full commits")
	}
	repo, ok := g.fleet.ws.Repo(item.RepoID)
	if !ok {
		return false, ErrUnknownRepo
	}
	cred, err := g.fleet.creds.Resolve(ctx, DefaultOwnerID, repo.CredRef)
	if err != nil {
		return false, err
	}
	mirror, err := g.fleet.git.EnsureMirrorCapped(ctx, g.fleet.stateDir, repo.URL, cred, g.fleet.limits.MaxCloneMB<<20)
	if err != nil {
		return false, err
	}
	for _, sha := range []string{base, head} {
		if _, err := g.git(ctx, mirror, "cat-file", "-e", sha+"^{commit}"); err != nil {
			return false, fmt.Errorf("factory: %s is not in the checkout", factorySeedShortSHA(sha))
		}
	}
	if _, err := g.fleet.git.runCtx(ctx, mirror, Credential{}, "merge-tree", "--write-tree", base, head); err != nil {
		// merge-tree exits 1 when its merge has conflicts, which is the answer
		// being asked for; anything else is git failing, which proves nothing
		// about the pull request.
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return true, nil
		}
		return false, err
	}
	return false, nil
}

// factoryBaseProof is what the bridge's git could say about whether one commit
// descends from another.
type factoryBaseProof int

const (
	// factoryBaseUnknown is no answer: git could not be asked, or did not have
	// what it needed. A momentary failure is this, and a later pass asks again.
	factoryBaseUnknown factoryBaseProof = iota
	// factoryBaseDescends is a proof that the newer commit descends from the
	// older: the target branch moved forward.
	factoryBaseDescends
	// factoryBaseDiverged is a proof that it does not: git had both commits and
	// the older one is not an ancestor, or the names are not commits at all.
	factoryBaseDiverged
)

// BaseDescent answers whether newBase descends from oldBase in the repository
// as the remote has it now: the target branch moved forward from the base the
// journal recorded for a delivery PR, rather than being rewritten or swapped
// for another branch. It reads the repository's mirror, which it refreshes from
// the remote first, because the target's new tip is on the remote and in no
// worker's checkout, and the question needs no worker at all.
//
// Only git's own "no" is a disproof (factoryBaseDiverged): both commits present
// and merge-base --is-ancestor exiting 1, or names that are not full commits.
// A refresh that failed, a commit the mirror lacks even after the refresh (the
// forge can name a tip before the remote's git side serves it) and any other
// failure are factoryBaseUnknown, which the controller waits on rather than
// reading as a change somebody else made. A caller that has no mirror to ask
// (no repository, no credential) answers diverged, as it always did: there is
// nothing a later pass would find.
func (g *factoryGit) BaseDescent(ctx context.Context, item FactoryItem, oldBase, newBase string) factoryBaseProof {
	if g == nil || g.fleet == nil || g.fleet.git == nil || g.fleet.ws == nil || g.fleet.creds == nil {
		return factoryBaseDiverged
	}
	if oldBase == newBase || !factoryCommitPattern.MatchString(oldBase) || !factoryCommitPattern.MatchString(newBase) {
		return factoryBaseDiverged
	}
	repo, ok := g.fleet.ws.Repo(item.RepoID)
	if !ok {
		return factoryBaseDiverged
	}
	cred, err := g.fleet.creds.Resolve(ctx, DefaultOwnerID, repo.CredRef)
	if err != nil {
		return factoryBaseDiverged
	}
	mirror, err := g.fleet.git.EnsureMirrorCapped(ctx, g.fleet.stateDir, repo.URL, cred, g.fleet.limits.MaxCloneMB<<20)
	if err != nil {
		return factoryBaseUnknown
	}
	for _, c := range []string{oldBase, newBase} {
		if _, err := g.git(ctx, mirror, "cat-file", "-e", c+"^{commit}"); err != nil {
			return factoryBaseUnknown
		}
	}
	_, err = g.git(ctx, mirror, "merge-base", "--is-ancestor", oldBase, newBase)
	switch {
	case err == nil:
		return factoryBaseDescends
	case isGitExit(err, 1):
		return factoryBaseDiverged
	default:
		return factoryBaseUnknown
	}
}

// BaseAdvanced reports whether git proved newBase descends from oldBase.
func (g *factoryGit) BaseAdvanced(ctx context.Context, item FactoryItem, oldBase, newBase string) bool {
	return g.BaseDescent(ctx, item, oldBase, newBase) == factoryBaseDescends
}

// HeadDescent answers whether newHead descends from oldHead in the repository as
// the remote has it now: the head the forge reports for the item's delivery PR
// moved forward from the head the journal recorded, rather than being rewritten.
// It is the same question BaseDescent asks of a base, and it is asked of the
// same mirror; only the meaning differs, so it answers in the same three values
// and a caller reads no proof as "the person's" (design D2).
func (g *factoryGit) HeadDescent(ctx context.Context, item FactoryItem, oldHead, newHead string) factoryBaseProof {
	return g.BaseDescent(ctx, item, oldHead, newHead)
}

// MergedTarget reports whether newHead is only a clean merge of branch into oldHead.
func (g *factoryGit) MergedTarget(ctx context.Context, item FactoryItem, oldHead, newHead, branch string) bool {
	if g == nil || g.fleet == nil || g.fleet.git == nil || g.fleet.ws == nil || g.fleet.creds == nil || branch == "" || !factoryCommitPattern.MatchString(oldHead) || !factoryCommitPattern.MatchString(newHead) {
		return false
	}
	repo, ok := g.fleet.ws.Repo(item.RepoID)
	if !ok {
		return false
	}
	cred, err := g.fleet.creds.Resolve(ctx, DefaultOwnerID, repo.CredRef)
	if err != nil {
		return false
	}
	mirror, err := g.fleet.git.EnsureMirrorCapped(ctx, g.fleet.stateDir, repo.URL, cred, g.fleet.limits.MaxCloneMB<<20)
	if err != nil {
		return false
	}
	fetch := func(name string) bool {
		ref := "refs/heads/" + name
		if _, err := g.git(ctx, mirror, "check-ref-format", ref); err != nil {
			return false
		}
		_, err := g.fleet.git.runCtx(ctx, mirror, cred, "fetch", "origin", "+"+ref+":"+ref)
		return err == nil
	}
	for _, head := range []string{oldHead, newHead} {
		if _, err := g.git(ctx, mirror, "cat-file", "-e", head+"^{commit}"); err != nil {
			branch := item.Branch
			if len(item.PRs) > 0 && item.PRs[len(item.PRs)-1].HeadRef != "" {
				branch = item.PRs[len(item.PRs)-1].HeadRef
			}
			if !fetch(branch) {
				return false
			}
			break
		}
	}
	out, err := g.git(ctx, mirror, "rev-list", "--parents", "-n", "1", newHead)
	parents := strings.Fields(out)
	if err != nil || len(parents) != 3 || parents[1] != oldHead || !fetch(branch) {
		return false
	}
	if _, err := g.git(ctx, mirror, "merge-base", "--is-ancestor", parents[2], "refs/heads/"+branch); err != nil {
		return false
	}
	merged, err := g.git(ctx, mirror, "merge-tree", "--write-tree", oldHead, parents[2])
	if err != nil {
		return false
	}
	mergedTree, _, _ := strings.Cut(strings.TrimSpace(merged), "\n")
	tree, err := g.git(ctx, mirror, "rev-parse", newHead+"^{tree}")
	return err == nil && mergedTree == strings.TrimSpace(tree)
}

// holdCommits answers how many commits the branch added since oldHead and their
// subject lines, at most 20, from the repository's mirror. A mirror or range
// git cannot read answers none, so the release still applies with what the
// branch's own head names.
func (g *factoryGit) holdCommits(ctx context.Context, item FactoryItem, oldHead, newHead string) (int, []string) {
	if g == nil || g.fleet == nil || g.fleet.git == nil || g.fleet.ws == nil || g.fleet.creds == nil {
		return 0, nil
	}
	if !factoryCommitPattern.MatchString(oldHead) || !factoryCommitPattern.MatchString(newHead) {
		return 0, nil
	}
	repo, ok := g.fleet.ws.Repo(item.RepoID)
	if !ok {
		return 0, nil
	}
	cred, err := g.fleet.creds.Resolve(ctx, DefaultOwnerID, repo.CredRef)
	if err != nil {
		return 0, nil
	}
	mirror, err := g.fleet.git.EnsureMirrorCapped(ctx, g.fleet.stateDir, repo.URL, cred, g.fleet.limits.MaxCloneMB<<20)
	if err != nil {
		return 0, nil
	}
	count := 0
	if out, err := g.git(ctx, mirror, "rev-list", "--count", oldHead+".."+newHead); err == nil {
		if n, err := strconv.Atoi(strings.TrimSpace(out)); err == nil && n > 0 {
			count = n
		}
	}
	var subjects []string
	if out, err := g.git(ctx, mirror, "log", "--format=%s", oldHead+".."+newHead); err == nil {
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			if s := strings.TrimSpace(line); s != "" {
				subjects = append(subjects, s)
				if len(subjects) == 20 {
					break
				}
			}
		}
	}
	if count == 0 {
		count = len(subjects)
	}
	return count, subjects
}

// TreeOf answers the tree the commit sha names in the repository as the remote
// has it now: the tree a fresh run's head carries, where the forge made the
// merge commit itself and no worker checkout holds it (design D6,
// fresh-ci-run). It reads the repository's mirror, which it refreshes from the
// remote first, because the commit is the forge's own and is in no checkout.
func (g *factoryGit) TreeOf(ctx context.Context, item FactoryItem, sha string) (string, error) {
	if g == nil || g.fleet == nil || g.fleet.git == nil || g.fleet.ws == nil || g.fleet.creds == nil {
		return "", fmt.Errorf("factory: git unavailable")
	}
	if !factoryCommitPattern.MatchString(sha) {
		return "", fmt.Errorf("factory: %s is not a commit", factorySeedShortSHA(sha))
	}
	repo, ok := g.fleet.ws.Repo(item.RepoID)
	if !ok {
		return "", ErrUnknownRepo
	}
	cred, err := g.fleet.creds.Resolve(ctx, DefaultOwnerID, repo.CredRef)
	if err != nil {
		return "", err
	}
	mirror, err := g.fleet.git.EnsureMirrorCapped(ctx, g.fleet.stateDir, repo.URL, cred, g.fleet.limits.MaxCloneMB<<20)
	if err != nil {
		return "", err
	}
	if _, err := g.git(ctx, mirror, "cat-file", "-e", sha+"^{commit}"); err != nil {
		// The mirror's refresh did not bring a commit the forge just made:
		// fetch the branch it was pushed to once, by name, as a restack
		// fetches a base a need moved. A push run's commit is on no branch
		// of the item, and is fetched by its sha instead. Both fetches carry
		// the repository's credential: the mirror may be of a private
		// repository whose remote refuses an anonymous fetch.
		fetched := false
		if len(item.PRs) > 0 && item.PRs[len(item.PRs)-1].HeadRef != "" {
			branch := item.PRs[len(item.PRs)-1].HeadRef
			if _, ferr := g.fleet.git.runCtx(ctx, mirror, cred, "fetch", "origin", "+refs/heads/"+branch+":refs/heads/"+branch); ferr == nil {
				fetched = true
			}
		}
		if !fetched {
			if _, ferr := g.fleet.git.runCtx(ctx, mirror, cred, "fetch", "origin", sha); ferr != nil {
				return "", fmt.Errorf("factory: %s is not in the mirror", factorySeedShortSHA(sha))
			}
		}
		if _, err := g.git(ctx, mirror, "cat-file", "-e", sha+"^{commit}"); err != nil {
			return "", fmt.Errorf("factory: %s is not in the mirror", factorySeedShortSHA(sha))
		}
	}
	return g.git(ctx, mirror, "rev-parse", "--verify", sha+"^{tree}")
}

// FreshCommit pushes one commit with head's own tree and head as its only parent
// to the item's branch, so the forge runs the checks again, and answers the new
// head and its tree. The commit's message ends with the line
// "Marshal-Effect: <effectID>". When the branch already stands on a commit whose
// parent is head and whose message has that line, nothing is pushed and that
// commit is the answer. A branch that stands anywhere else is refused and left
// as it is.
func (g *factoryGit) FreshCommit(ctx context.Context, item FactoryItem, head, effectID string) (newHead, tree string, err error) {
	if g == nil || g.fleet == nil || g.fleet.git == nil || g.fleet.ws == nil || g.fleet.creds == nil {
		return "", "", fmt.Errorf("factory: git unavailable")
	}
	if !factoryCommitPattern.MatchString(head) {
		return "", "", fmt.Errorf("factory: %s is not a commit", factorySeedShortSHA(head))
	}
	if item.Branch == "" {
		return "", "", fmt.Errorf("factory: item has no branch")
	}
	repo, ok := g.fleet.ws.Repo(item.RepoID)
	if !ok {
		return "", "", ErrUnknownRepo
	}
	cred, err := g.fleet.creds.Resolve(ctx, DefaultOwnerID, repo.CredRef)
	if err != nil {
		return "", "", err
	}
	mirror, err := g.fleet.git.EnsureMirrorCapped(ctx, g.fleet.stateDir, repo.URL, cred, g.fleet.limits.MaxCloneMB<<20)
	if err != nil {
		return "", "", err
	}
	fetchBranch := func() error {
		_, ferr := g.fleet.git.runCtx(ctx, mirror, cred, "fetch", "origin", "+refs/heads/"+item.Branch+":refs/heads/"+item.Branch)
		return ferr
	}
	fetchHead := func() error {
		if _, ferr := g.git(ctx, mirror, "cat-file", "-e", head+"^{commit}"); ferr == nil {
			return nil
		}
		fetched := false
		if len(item.PRs) > 0 && item.PRs[len(item.PRs)-1].HeadRef != "" {
			branch := item.PRs[len(item.PRs)-1].HeadRef
			if _, ferr := g.fleet.git.runCtx(ctx, mirror, cred, "fetch", "origin", "+refs/heads/"+branch+":refs/heads/"+branch); ferr == nil {
				fetched = true
			}
		}
		if !fetched {
			if _, ferr := g.fleet.git.runCtx(ctx, mirror, cred, "fetch", "origin", head); ferr != nil {
				return fmt.Errorf("factory: %s is not in the mirror", factorySeedShortSHA(head))
			}
		}
		if _, ferr := g.git(ctx, mirror, "cat-file", "-e", head+"^{commit}"); ferr != nil {
			return fmt.Errorf("factory: %s is not in the mirror", factorySeedShortSHA(head))
		}
		return nil
	}
	effectLine := "Marshal-Effect: " + effectID
	remote, err := g.remoteHead(ctx, mirror, item.Branch, cred)
	if err != nil {
		return "", "", err
	}
	if remote != head {
		if remote == "" {
			return "", "", fmt.Errorf("factory: branch stands on %s, not the expected commit %s", factorySeedShortSHA(remote), factorySeedShortSHA(head))
		}
		if err := fetchBranch(); err != nil {
			return "", "", err
		}
		if _, err := g.git(ctx, mirror, "cat-file", "-e", remote+"^{commit}"); err != nil {
			return "", "", fmt.Errorf("factory: %s is not in the mirror", factorySeedShortSHA(remote))
		}
		parents, perr := g.git(ctx, mirror, "rev-list", "--parents", "-n", "1", remote)
		message, merr := g.git(ctx, mirror, "log", "-1", "--format=%B", remote)
		match := false
		if perr == nil && merr == nil {
			fields := strings.Fields(parents)
			if len(fields) == 2 && fields[1] == head {
				for _, line := range strings.Split(message, "\n") {
					if strings.TrimSpace(line) == effectLine {
						match = true
						break
					}
				}
			}
		}
		if !match {
			return "", "", fmt.Errorf("factory: branch stands on %s, not the expected commit %s", factorySeedShortSHA(remote), factorySeedShortSHA(head))
		}
		if err := fetchHead(); err != nil {
			return "", "", err
		}
		remoteTree, terr := g.git(ctx, mirror, "rev-parse", "--verify", remote+"^{tree}")
		if terr != nil {
			return "", "", terr
		}
		oldTree, oerr := g.git(ctx, mirror, "rev-parse", "--verify", head+"^{tree}")
		if oerr != nil {
			return "", "", oerr
		}
		if remoteTree != oldTree {
			return "", "", fmt.Errorf("factory: branch stands on %s with a tree that is not %s's", factorySeedShortSHA(remote), factorySeedShortSHA(head))
		}
		return remote, remoteTree, nil
	}
	if err := fetchHead(); err != nil {
		return "", "", err
	}
	oldTree, err := g.git(ctx, mirror, "rev-parse", "--verify", head+"^{tree}")
	if err != nil {
		return "", "", err
	}
	message := "Run the checks again\n\n" + effectLine
	commit, err := g.git(ctx, mirror, factoryGitArgs("commit-tree", oldTree, "-p", head, "-m", message)...)
	if err != nil {
		return "", "", err
	}
	pushed, pushedTree, err := g.pushRefAt(ctx, mirror, commit, item, commit, oldTree, head, false)
	if err != nil {
		return "", "", err
	}
	return pushed, pushedTree, nil
}

// factoryGitAbortTimeout bounds the cleanup git commands a cancelled rebase or
// merge still has to run: the caller's context may already be cancelled, and an
// abort that inherits it fails immediately with context.Canceled, leaving
// .git/rebase-merge or MERGE_HEAD on disk and wedging every later step.
const factoryGitAbortTimeout = 15 * time.Second

// factoryGitAbortCtx detaches cleanup from the caller's cancellation so
// --abort always runs, with a bound so a stuck git cannot outlive the turn.
func factoryGitAbortCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), factoryGitAbortTimeout)
}

// factoryGitAbortRetry is how long an abort waits before it tries again while
// another git command holds the index lock.
const factoryGitAbortRetry = 200 * time.Millisecond

// factoryIndexLocked reports whether git's output says the index lock is held.
func factoryIndexLocked(out []byte) bool {
	return bytes.Contains(out, []byte("index.lock")) && bytes.Contains(out, []byte("File exists"))
}

// abort runs `git <operation> --abort` in dir, trying again while the index
// lock is held and until ctx ends. It logs an abort that did not happen.
// Operation is "rebase" or "merge".
func (g *factoryGit) abort(ctx context.Context, dir, operation string) {
	var out []byte
	var err error
retry:
	for {
		out, err = g.raw(ctx, dir, operation, "--abort")
		if err == nil {
			return
		}
		if !factoryIndexLocked(out) || ctx.Err() != nil {
			break
		}
		select {
		case <-ctx.Done():
			break retry
		case <-time.After(factoryGitAbortRetry):
		}
	}
	slog.Default().Warn("webbridge: factory git abort failed",
		"dir", filepath.Base(dir), "operation", operation,
		"output", factoryMaskError(string(out)), "err", err)
}

// isGitExit reports whether err is git exiting with the given status, as
// opposed to failing to run, being cancelled or timing out.
func isGitExit(err error, code int) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == code
}

// factoryRestackNotOnBase is the refusal Restack answers, before it changes
// anything, when the checkout does not descend from the base the restack
// replays from. Recovery reads the journalled text of that refusal back
// (factoryRestackRefusedOnBase), so the one constant is what both sides name.
const factoryRestackNotOnBase = "the checkout does not stand on"

// factoryRestackRequiresClean is the refusal Restack answers, before it changes
// anything, when the implementer's checkout is not clean on the item's own
// branch. Recovery reads the journalled text of that refusal back
// (factoryRestackRefusedUnclean), so the one constant is what both sides name.
const factoryRestackRequiresClean = "restack requires clean owned branch"

// factoryGitScratchPath is the factory's own scratch path in a worker's
// checkout: files a check or a worker leaves under it are never the item's work.
const factoryGitScratchPath = ".gotmp"

// cleanScratch removes the untracked ignored files under the factory's own
// scratch path (.gotmp/) before a rebase or target merge replays commits over
// the checkout. A commit the replay carries may once have tracked a scratch
// path (ML-04), and git refuses to check it out over the untracked file, which
// stops the restack before it starts. The clean-checkout check cannot see the
// ignored file, because git status leaves ignored paths out. Only ignored
// files under .gotmp are removed (-X, never -x), and every other untracked
// file is left untouched.
func (g *factoryGit) cleanScratch(ctx context.Context, dir string) error {
	if _, err := os.Stat(filepath.Join(dir, factoryGitScratchPath)); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if _, err := g.git(ctx, dir, "clean", "-fdX", "--", factoryGitScratchPath); err != nil {
		return fmt.Errorf("factory: could not remove scratch under %s: %v", factoryGitScratchPath, err)
	}
	return nil
}

// Restack replays the item's own commits — everything after oldBase — onto
// newBase in the implementer's checkout, and publishes nothing: the controller
// journales the new base and the item's next step publishes it (spec §4.3).
//
// A rebase git cannot apply is aborted, which leaves the checkout exactly as it
// was, and answers the paths that conflicted so an implementer turn can resolve
// them. Both bases must be present in the checkout; the new base is fetched
// from the base branch it was published on, because a need that moved after the
// checkout was cut lives on a branch the clone has not seen.
func (g *factoryGit) Restack(ctx context.Context, item FactoryItem, worker FactoryWorker, oldBase, newBase string) (head, tree string, conflicts []string, err error) {
	a, _, err := g.checkout(item, worker)
	if err != nil {
		return "", "", nil, err
	}
	if worker.Role != "implementer" {
		return "", "", nil, fmt.Errorf("factory: only implementer can restack")
	}
	if oldBase == "" || newBase == "" {
		return "", "", nil, fmt.Errorf("factory: a restack needs both bases")
	}
	head, tree, branch, dirty, err := g.state(ctx, a.Project)
	if err != nil {
		return "", "", nil, err
	}
	if branch != item.Branch || dirty {
		return "", "", nil, fmt.Errorf("factory: %s", factoryRestackRequiresClean)
	}
	repo, ok := g.fleet.ws.Repo(item.RepoID)
	if !ok {
		return "", "", nil, ErrUnknownRepo
	}
	cred, err := g.fleet.creds.Resolve(ctx, DefaultOwnerID, repo.CredRef)
	if err != nil {
		return "", "", nil, err
	}
	if err = g.restackHave(ctx, a.Project, item, cred, oldBase); err != nil {
		return "", "", nil, err
	}
	if err = g.restackHave(ctx, a.Project, item, cred, newBase); err != nil {
		return "", "", nil, err
	}
	// Only the commits after the base the item stands on are its own: a
	// checkout that does not descend from oldBase would replay someone else's.
	if _, err := g.git(ctx, a.Project, "merge-base", "--is-ancestor", oldBase, "HEAD"); err != nil {
		if !isGitExit(err, 1) {
			return "", "", nil, fmt.Errorf("factory: restack could not read whether the checkout stands on %s: %v", factorySeedShortSHA(oldBase), err)
		}
		return "", "", nil, g.restackOffBase(ctx, a.Project, oldBase, newBase)
	}
	// A branch that already merged its base has a merge commit after it.
	// Rebasing linearizes that merge and replays the base branch's own
	// commits on top of themselves, which conflict; the branch takes the
	// new base by a merge, as a branch off its base does.
	merges, err := g.git(ctx, a.Project, factoryGitArgs("rev-list", "--merges", "--count", oldBase+"..HEAD")...)
	if err != nil {
		return "", "", nil, fmt.Errorf("factory: restack could not read whether the checkout merged %s: %v", factorySeedShortSHA(oldBase), err)
	}
	if merges != "0" {
		return "", "", nil, g.restackMerged(ctx, a.Project, oldBase, newBase)
	}
	if err := g.cleanScratch(ctx, a.Project); err != nil {
		return "", "", nil, err
	}
	if err := g.rebaseOnto(ctx, a.Project, newBase, oldBase); err != nil {
		// Cleanup runs on a detached context: a cancelled restack must still
		// abort, or .git/rebase-merge stays behind and wedges the checkout.
		// NUL-separated, so a path that holds a space or a non-ASCII byte is
		// reported whole and the implementer is told the file it must resolve.
		abortCtx, cancel := factoryGitAbortCtx(ctx)
		unmerged, _ := g.raw(abortCtx, a.Project, "diff", "--name-only", "-z", "--diff-filter=U")
		g.abort(abortCtx, a.Project, "rebase")
		cancel()
		if ctx.Err() != nil {
			return "", "", nil, &factoryRestackRebaseFailed{Err: err}
		}
		paths := factoryPathList(unmerged)
		if len(paths) == 0 {
			// A rebase that left nothing unmerged was aborted: if the
			// checkout is still clean on the item's own branch at the head
			// read before the rebase, nothing was rewritten and the branch
			// takes the new base by a merge as a branch off its base does.
			// A checkout that moved, is dirty or cannot be read stays
			// uncertain.
			if after, _, afterBranch, afterDirty, stateErr := g.state(ctx, a.Project); stateErr == nil &&
				afterBranch == item.Branch && !afterDirty && after == head {
				return "", "", nil, g.restackOffBase(ctx, a.Project, oldBase, newBase)
			}
			return "", "", nil, &factoryRestackRebaseFailed{Err: err}
		}
		return "", "", paths, nil
	}
	head, tree, branch, dirty, err = g.state(ctx, a.Project)
	if err != nil {
		return "", "", nil, &factoryRestackRebaseFailed{Err: err}
	}
	if branch != item.Branch || dirty || head == oldBase {
		return "", "", nil, &factoryRestackRebaseFailed{Err: fmt.Errorf("factory: restack did not produce a clean rebased branch")}
	}
	return head, tree, nil, nil
}

// factoryRestackOffBase is Restack's answer when the checkout does not descend
// from the base the restack replays from, and so has nothing of its own to
// replay from there — or when the branch has merged that base, so a rebase
// would replay the base's own commits. It changed nothing, and it is not a
// failure to read: the journal names a base the branch never merged, which is
// the implementer's merge to make, exactly as a rebase git could not apply is.
// Paths are the files a merge of the new base into the branch would conflict
// in; none means it merges cleanly.
type factoryRestackOffBase struct {
	OldBase string
	Paths   []string
	// Merged marks a branch that stands on OldBase but already merged it: a
	// rebase would linearize the merge and replay the base's own commits, so
	// the branch takes the new base by a merge as an off-base one does.
	Merged bool
}

func (e *factoryRestackOffBase) Error() string {
	if e.Merged {
		return fmt.Sprintf("factory: the branch has merged %s and cannot be rebased", factorySeedShortSHA(e.OldBase))
	}
	return fmt.Sprintf("factory: %s %s", factoryRestackNotOnBase, factorySeedShortSHA(e.OldBase))
}

// factoryRestackRebaseFailed is Restack's answer when the rebase ran and the
// checkout cannot be proven unchanged — its head moved, the tree is dirty,
// the abort left nothing unmerged and the state cannot be read, or the
// committed result is not clean. The outcome is uncertain, and the error
// carries the bounded, masked tail of git's stderr, so the decision says why.
type factoryRestackRebaseFailed struct {
	Err error
}

func (e *factoryRestackRebaseFailed) Error() string {
	if e.Err == nil {
		return "factory: the restack rebase failed"
	}
	return e.Err.Error()
}

func (e *factoryRestackRebaseFailed) Unwrap() error { return e.Err }

// Is reports a failed rebase as the uncertain outcome it is, so a peer host's
// receipt says uncertain while the origin's effect still wraps it as one.
func (e *factoryRestackRebaseFailed) Is(target error) bool { return target == ErrFactoryUncertain }

// factoryRestackStderrLimit bounds the tail of git's stderr a failed restack
// carries into its error, so the decision says why and a noisy rebase cannot
// grow the item.
const factoryRestackStderrLimit = 1024

// rebaseOnto replays the item's own commits onto newBase. A failure carries
// a bounded, masked tail of git's stderr, so the decision text says why the
// rebase stopped ("could not apply …", "untracked working tree files would be
// overwritten", …).
func (g *factoryGit) rebaseOnto(ctx context.Context, dir, newBase, oldBase string) error {
	args := append([]string{"--no-replace-objects"}, factoryGitArgs("rebase", "--onto", newBase, oldBase)...)
	detail, err := g.fleet.git.runCtxStderr(ctx, dir, Credential{}, factoryRestackStderrLimit, args...)
	if err == nil {
		return nil
	}
	if detail = tailsanitize(factoryMaskError(detail), factoryRestackStderrLimit); detail != "" {
		return fmt.Errorf("%w: %s", err, detail)
	}
	return err
}

// restackOffBase answers why a restack whose branch is off oldBase can go on
// only as a merge: it asks git what merging newBase into the checkout's head
// would do, without touching the checkout. A branch that already holds newBase
// has nothing to merge and keeps the plain refusal, as does a merge git could
// not be asked about.
func (g *factoryGit) restackOffBase(ctx context.Context, dir, oldBase, newBase string) error {
	return g.restackByMerge(ctx, dir, oldBase, newBase, false)
}

// restackMerged answers a restack whose branch already merged the base it
// stands on: it answers it as it answers a branch off its base, because the
// branch takes the new base by a merge either way.
func (g *factoryGit) restackMerged(ctx context.Context, dir, oldBase, newBase string) error {
	return g.restackByMerge(ctx, dir, oldBase, newBase, true)
}

func (g *factoryGit) restackByMerge(ctx context.Context, dir, oldBase, newBase string, merged bool) error {
	refused := fmt.Errorf("factory: %s %s", factoryRestackNotOnBase, factorySeedShortSHA(oldBase))
	if _, err := g.git(ctx, dir, "merge-base", "--is-ancestor", newBase, "HEAD"); err == nil || !isGitExit(err, 1) {
		return refused
	}
	off := &factoryRestackOffBase{OldBase: oldBase, Merged: merged}
	out, err := g.raw(ctx, dir, "merge-tree", "--write-tree", "--name-only", "--no-messages", "-z", "HEAD", newBase)
	switch {
	case err == nil:
	case isGitExit(err, 1):
		// The tree's name, then each conflicted path, then an empty field.
		fields := bytes.Split(out, []byte{0})
		for _, field := range fields[1:] {
			if len(field) == 0 {
				break
			}
			off.Paths = append(off.Paths, string(field))
		}
	default:
		return refused
	}
	return off
}

// MergeTarget merges target — the head of the item's target branch — into the
// item's published head in the implementer's checkout, and publishes nothing:
// the update effect pushes the merge (factory_merge_target.go). A checkout that
// is not clean, not on the item's branch or not at the published head is
// refused before anything changes, so the merge is always of the factory's own
// branch. A head that already contains the target needs no merge and is
// answered as it is.
//
// A merge git cannot make is aborted, which leaves the checkout exactly as it
// was, and answers the paths that conflicted so the implementer's conflict
// repair can resolve them.
func (g *factoryGit) MergeTarget(ctx context.Context, item FactoryItem, worker FactoryWorker, head, target string) (newHead, tree string, conflicts []string, err error) {
	a, _, err := g.checkout(item, worker)
	if err != nil {
		return "", "", nil, err
	}
	if worker.Role != "implementer" {
		return "", "", nil, fmt.Errorf("factory: only implementer can update")
	}
	if head == "" || target == "" {
		return "", "", nil, fmt.Errorf("factory: an update needs the published head and the target")
	}
	current, tree, branch, dirty, err := g.state(ctx, a.Project)
	if err != nil {
		return "", "", nil, err
	}
	if branch != item.Branch || dirty {
		return "", "", nil, fmt.Errorf("factory: update requires clean owned branch")
	}
	if current != head {
		return "", "", nil, fmt.Errorf("factory: the checkout is at %s, not the published head %s", factorySeedShortSHA(current), factorySeedShortSHA(head))
	}
	repo, ok := g.fleet.ws.Repo(item.RepoID)
	if !ok {
		return "", "", nil, ErrUnknownRepo
	}
	cred, err := g.fleet.creds.Resolve(ctx, DefaultOwnerID, repo.CredRef)
	if err != nil {
		return "", "", nil, err
	}
	if err = g.restackHave(ctx, a.Project, item, cred, target); err != nil {
		return "", "", nil, err
	}
	if _, err := g.git(ctx, a.Project, "merge-base", "--is-ancestor", target, "HEAD"); err == nil {
		return current, tree, nil, nil
	}
	if err := g.cleanScratch(ctx, a.Project); err != nil {
		return "", "", nil, err
	}
	message := fmt.Sprintf("Merge %s %s into %s", factoryTargetBranch(item), factorySeedShortSHA(target), item.Branch)
	if _, err := g.git(ctx, a.Project, factoryGitArgs("merge", "--no-ff", "--no-edit", "-m", message, target)...); err != nil {
		abortCtx, cancel := factoryGitAbortCtx(ctx)
		unmerged, _ := g.raw(abortCtx, a.Project, "diff", "--name-only", "-z", "--diff-filter=U")
		g.abort(abortCtx, a.Project, "merge")
		cancel()
		if ctx.Err() != nil {
			return "", "", nil, err
		}
		paths := factoryPathList(unmerged)
		if len(paths) == 0 {
			return "", "", nil, err
		}
		return "", "", paths, nil
	}
	newHead, tree, branch, dirty, err = g.state(ctx, a.Project)
	if err != nil {
		return "", "", nil, err
	}
	if branch != item.Branch || dirty || newHead == head {
		return "", "", nil, fmt.Errorf("factory: update did not produce a clean merge")
	}
	return newHead, tree, nil, nil
}

// UndoTargetMerge puts the checkout back at head after MergeTarget made a merge
// the factory will not push, so nothing is left behind: every later step reads
// the checkout at the published head, and a merge left in it would make the next
// update refuse (factory_merge_target.go).
func (g *factoryGit) UndoTargetMerge(ctx context.Context, item FactoryItem, worker FactoryWorker, head string) error {
	a, _, err := g.checkout(item, worker)
	if err != nil {
		return err
	}
	if worker.Role != "implementer" {
		return fmt.Errorf("factory: only implementer can update")
	}
	if head == "" {
		return fmt.Errorf("factory: an undone update needs the published head")
	}
	if _, err := g.git(ctx, a.Project, factoryGitArgs("reset", "--hard", head)...); err != nil {
		return err
	}
	// reset --hard keeps untracked files, and a check may well leave some — a
	// coverage file, a log, a build cache it wrote beside the tree. The checkout
	// was clean before the merge, so anything untracked now is the merge's or the
	// check's own, and removing it is what restores the tree exactly. -x is left
	// off, so an ignored file the merge never looked at is not deleted either.
	if _, err := g.git(ctx, a.Project, factoryGitArgs("clean", "-fd")...); err != nil {
		return err
	}
	got, _, branch, dirty, err := g.state(ctx, a.Project)
	if err != nil {
		return err
	}
	if branch == item.Branch && !dirty && got == head {
		return nil
	}
	// Say what is actually wrong: reporting a dirty tree as "did not leave the
	// checkout at the published head" misstated the one thing that had worked and
	// buried the check's own failure under it.
	var wrong []string
	if got != head {
		wrong = append(wrong, fmt.Sprintf("the head is %s, not the published head %s", factorySeedShortSHA(got), factorySeedShortSHA(head)))
	}
	if branch != item.Branch {
		wrong = append(wrong, fmt.Sprintf("the branch is %q, not %q", branch, item.Branch))
	}
	if dirty {
		wrong = append(wrong, "the tree is still dirty")
	}
	return fmt.Errorf("factory: the update was not undone: %s", strings.Join(wrong, "; "))
}

// factoryPathList splits git's NUL-separated path output into whole paths. A
// path holding a space, a quote or a non-ASCII byte is one path, not several,
// which is what a conflict message has to say to be actionable.
func factoryPathList(out []byte) []string {
	fields := bytes.Split(out, []byte{0})
	paths := make([]string, 0, len(fields))
	for _, field := range fields {
		if len(field) == 0 {
			continue
		}
		paths = append(paths, string(field))
	}
	return paths
}

// restackHave makes one commit available in the checkout. A need's head lives
// on the need's branch, and a clone cut before that need moved has never seen
// it, so the base branch is fetched once before the rebase needs the commit.
func (g *factoryGit) restackHave(ctx context.Context, dir string, item FactoryItem, cred Credential, sha string) error {
	if _, err := g.git(ctx, dir, "cat-file", "-e", sha+"^{commit}"); err == nil {
		return nil
	}
	branch := factoryPRBase(item)
	// The branch a need's head used to live on may have moved or vanished:
	// a force-pushed parent or a merged one whose branch was deleted leaves
	// oldBase on no head at all. Each fallback is tried from there.
	var cause error
	if branch != "" {
		if _, err := g.fleet.git.runCtx(ctx, dir, cred, "fetch", "origin", "refs/heads/"+branch); err != nil {
			cause = err
		} else if _, err := g.git(ctx, dir, "cat-file", "-e", sha+"^{commit}"); err == nil {
			return nil
		}
	}
	// A full commit name is the only thing handed to git as a revision, so
	// nothing a forge reports can be read as an option or a ref expression.
	if factoryCommitPattern.MatchString(sha) {
		if _, err := g.fleet.git.runCtx(ctx, dir, cred, "fetch", "origin", sha); err != nil {
			cause = err
		} else if _, err := g.git(ctx, dir, "cat-file", "-e", sha+"^{commit}"); err == nil {
			return nil
		}
	}
	if err := g.restackFetchFromMirror(ctx, dir, item, sha); err != nil {
		if cause == nil {
			cause = err
		}
	} else {
		return nil
	}
	// A cancelled fetch is why nothing arrived: answer the cancellation
	// rather than reporting the base missing from a branch git never got to
	// ask about, so a timeout stays diagnosable.
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if branch == "" {
		if cause != nil {
			return fmt.Errorf("factory: base %s is not in the checkout: %v", factorySeedShortSHA(sha), cause)
		}
		return fmt.Errorf("factory: base %s is not in the checkout", factorySeedShortSHA(sha))
	}
	if cause != nil {
		return fmt.Errorf("factory: base %s is not on %s: %v", factorySeedShortSHA(sha), branch, cause)
	}
	return fmt.Errorf("factory: base %s is not on %s", factorySeedShortSHA(sha), branch)
}

// restackFetchFromMirror fetches one commit from the local bridge mirror
// through a short-lived ref: the mirror is a bare clone the bridge already
// holds, and a standard upload-pack transfers a commit only when a ref names
// it, so the ref makes the transfer work without requiring
// uploadpack.allowAnySHA1InWant on the mirror.
func (g *factoryGit) restackFetchFromMirror(ctx context.Context, dir string, item FactoryItem, sha string) error {
	// A full commit name is the only revision this path hands to git too: a
	// branch or ref expression could resolve to a different commit in the
	// checkout and report success for one that was never transferred.
	if !factoryCommitPattern.MatchString(sha) {
		return fmt.Errorf("factory: %s is not a full commit name", factorySeedShortSHA(sha))
	}
	if !factorySafeID.MatchString(item.ID) {
		return fmt.Errorf("factory: unsafe item ID for a mirror fetch")
	}
	mirror := g.fleet.mirrorDirForSource(item.RepoID)
	if _, err := os.Stat(filepath.Join(mirror, "HEAD")); err != nil {
		return fmt.Errorf("factory: the home has no mirror of %s", item.RepoID)
	}
	mu := g.fleet.git.mirrorMutex(mirror)
	mu.Lock()
	defer mu.Unlock()
	if _, err := g.git(ctx, mirror, "cat-file", "-e", sha+"^{commit}"); err != nil {
		return fmt.Errorf("factory: the mirror does not hold %s", factorySeedShortSHA(sha))
	}
	ref := "refs/marshal-fetch/" + item.ID + "-" + factorySeedShortSHA(sha)
	// The cleanup is armed before the ref is written and runs on a detached
	// context: a cancelled update-ref may still have written the ref before
	// the command was killed, and deleting unconditionally drops it either
	// way rather than leaving a temp ref behind in the shared mirror.
	cleanCtx, cancel := factoryGitAbortCtx(ctx)
	defer cancel()
	defer func() {
		_, _ = g.git(cleanCtx, mirror, "update-ref", "-d", ref)
	}()
	if _, err := g.git(ctx, mirror, "update-ref", ref, sha); err != nil {
		return err
	}
	if _, err := g.git(ctx, dir, "fetch", "--no-tags", mirror, ref); err != nil {
		return err
	}
	_, err := g.git(ctx, dir, "cat-file", "-e", sha+"^{commit}")
	return err
}

// ReviewCarried reports whether a restack replayed the same patches: the stable
// patch ids of the item's commits are identical before and after the rebase, so
// the review the round already had still describes the new head and is carried
// instead of being made again (spec §4.3).
func (g *factoryGit) ReviewCarried(ctx context.Context, item FactoryItem, worker FactoryWorker, oldBase, oldHead, newBase, newHead string) (bool, error) {
	if oldBase == "" || oldHead == "" || newBase == "" || newHead == "" || oldHead == newHead {
		return false, nil
	}
	a, _, err := g.checkout(item, worker)
	if err != nil {
		return false, err
	}
	before, err := g.patchIDs(ctx, a.Project, oldBase, oldHead)
	if err != nil {
		return false, err
	}
	after, err := g.patchIDs(ctx, a.Project, newBase, newHead)
	if err != nil {
		return false, err
	}
	if len(before) == 0 || len(before) != len(after) {
		return false, nil
	}
	for n := range before {
		if before[n] != after[n] {
			return false, nil
		}
	}
	return true, nil
}

// patchIDs answers git's stable patch ids for each commit in base..head, sorted,
// so two ranges compare as multisets. patch-id reads a diff stream rather than a
// revision range, so the range is expanded with git log and piped in through the
// same hardened binary and environment every other git call uses.
func (g *factoryGit) patchIDs(ctx context.Context, dir, base, head string) ([]string, error) {
	stream, err := g.raw(ctx, dir, "log", "--no-merges", "--format=commit %H", "--patch", base+".."+head)
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(stream)) == 0 {
		return nil, nil
	}
	if g.fleet.git == nil {
		return nil, fmt.Errorf("factory: git unavailable")
	}
	cmd := exec.CommandContext(ctx, g.fleet.git.bin, hardenedGitArgs("patch-id", "--stable")...)
	cmd.Dir = dir
	cmd.Env = gitEnv(g.fleet.git.askpassBin, Credential{})
	cmd.Stdin = bytes.NewReader(stream)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git patch-id: %w", err)
	}
	ids := make([]string, 0, len(out)/41)
	for _, line := range strings.Split(string(out), "\n") {
		if fields := strings.Fields(line); len(fields) == 2 {
			ids = append(ids, fields[0])
		}
	}
	sort.Strings(ids)
	return ids, nil
}

// MakeIntegrationBase makes one commit that merges heads, in the order given, on
// a scratch worktree of the repository's clone, pushes it as the item's
// integration branch, and answers the merge commit. A merge that conflicts
// answers the two heads that could not be merged and pushes nothing
// (spec §4.2).
//
// It runs in a scratch worktree of the repository's clone rather than in a
// worker's checkout: a stack is fixed before any worker exists, and the clone is
// the one place every need's published head is already present. worker is
// therefore the zero value here; a restack (spec §4.3) makes its base with the
// same helper beside the implementer whose checkout it moves.
func (g *factoryGit) MakeIntegrationBase(ctx context.Context, item FactoryItem, worker FactoryWorker, heads []string) (string, []string, error) {
	if !factorySafeID.MatchString(item.ID) || len(heads) == 0 {
		return "", nil, fmt.Errorf("factory: an integration base needs a safe item ID and at least one head")
	}
	if g.fleet.git == nil {
		return "", nil, fmt.Errorf("factory: git unavailable")
	}
	repo, ok := g.fleet.ws.Repo(item.RepoID)
	if !ok {
		return "", nil, ErrUnknownRepo
	}
	cred, err := g.fleet.creds.Resolve(ctx, DefaultOwnerID, repo.CredRef)
	if err != nil {
		return "", nil, err
	}
	mirror, err := g.fleet.git.EnsureMirrorCapped(ctx, g.fleet.stateDir, repo.URL, cred, g.fleet.limits.MaxCloneMB<<20)
	if err != nil {
		return "", nil, err
	}
	// A need that has merged leaves no commit of its own for the unmerged heads
	// to be merged onto: its work is in the target branch and nowhere else, so
	// the base is the unmerged heads merged on the target's head (spec §4.3).
	// The target head is the first head, which is the commit the others are
	// merged onto, so the base descends from it.
	if item.Stack != nil && factoryStackHasMerged(*item.Stack) {
		target := factoryTargetBranch(item)
		if target == "" {
			target = repo.Branch
		}
		if target == "" {
			return "", nil, fmt.Errorf("factory: an integration base over a merged need needs the target branch")
		}
		// The mirror is fetched before it is used, so the branch it holds is the
		// target's head as the forge has it now.
		head, err := g.git(ctx, mirror, "rev-parse", "--verify", "refs/heads/"+target)
		if err != nil {
			return "", nil, fmt.Errorf("factory: the target branch %s has no head", target)
		}
		heads = append([]string{head}, heads...)
	}
	dir, err := os.MkdirTemp(g.fleet.stateDir, "integration-"+item.ID+"-")
	if err != nil {
		return "", nil, err
	}
	defer os.RemoveAll(dir)
	// cloneTree repoints origin at the repository, so the push below reaches it
	// and not the mirror the tree was cut from.
	if _, err := g.fleet.git.cloneTree(dir, mirror, repo.URL, heads[0], false); err != nil {
		return "", nil, err
	}
	merged := heads[0]
	for _, head := range heads[1:] {
		if _, err := g.git(ctx, dir, factoryGitArgs("merge", "--no-ff", "-m", "Integrate factory needs for "+item.ID, head)...); err != nil {
			abortCtx, cancel := factoryGitAbortCtx(ctx)
			unmerged, _ := g.raw(abortCtx, dir, "diff", "--name-only", "-z", "--diff-filter=U")
			g.abort(abortCtx, dir, "merge")
			cancel()
			if ctx.Err() != nil {
				return "", nil, err
			}
			if len(factoryPathList(unmerged)) == 0 {
				return "", nil, err
			}
			// The two heads that could not share one tree: the one merged last
			// and the one that would not go on top of it.
			return "", []string{merged, head}, nil
		}
		merged = head
	}
	sha, err := g.git(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return "", nil, err
	}
	branch := factoryIntegrationBranch(item.ID)
	if err := g.publishIntegrationBase(ctx, dir, item, branch, sha, cred); err != nil {
		return "", nil, err
	}
	remote, err := g.remoteHead(ctx, dir, branch, cred)
	if err != nil {
		return "", nil, err
	}
	if remote != sha {
		return "", nil, fmt.Errorf("factory: integration base did not reach the remote")
	}
	return sha, nil, nil
}

// publishIntegrationBase sends the merge commit to the item's integration
// branch. The branch is the item's own, and a restack makes a commit that does
// not descend from the one it published before, so a plain push is refused as a
// non-fast-forward — which is not a question for a person (spec §4.3). The
// publish is therefore leased on the base the stack recorded while the branch
// still holds it, and a plain push makes the branch when it is new. A remote
// that holds any other commit was moved outside the factory, so it is refused
// rather than overwritten; reading the head again would make that lease pass.
func (g *factoryGit) publishIntegrationBase(ctx context.Context, dir string, item FactoryItem, branch, sha string, cred Credential) error {
	remote, err := g.remoteHead(ctx, dir, branch, cred)
	if err != nil {
		return err
	}
	switch {
	case remote == "":
		// The branch is being made: there is nothing to overwrite, and a plain
		// push is the one push that cannot take someone else's commit.
		_, err = g.fleet.git.Push(dir, branch, cred)
	case item.BaseSHA != "" && item.BaseSHA == remote:
		_, err = g.fleet.git.PushLease(dir, branch, item.BaseSHA, cred)
	default:
		return fmt.Errorf("factory: integration branch %s was moved outside the factory: remote is %s, the recorded base is %s",
			branch, factorySeedShortSHA(remote), factorySeedShortSHA(item.BaseSHA))
	}
	return err
}
