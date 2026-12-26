package bridge

import (
	"context"
	"errors"
	"sort"
	"time"
)

// FactoryForge is optional: unsupported forges must not simulate successful evidence.
type FactoryForge interface {
	ObserveFactoryCI(context.Context, Repo, string, Credential) (FactoryCI, error)
	FindFactoryPR(context.Context, Repo, string, string, Credential) (*FactoryPR, error)
	GetFactoryPR(context.Context, Repo, int, Credential) (FactoryPR, error)
	SetFactoryDraft(context.Context, Repo, FactoryPR, bool, Credential) error
}

// BranchPRForge is a forge that can list the pull requests of one branch.
// Both supported forges are.
type BranchPRForge interface {
	// BranchPRs answers the pull requests from head in repo itself, in every
	// state, newest first, at most 10.
	BranchPRs(ctx context.Context, repo Repo, head string, cred Credential) ([]FactoryPR, error)
}

// factoryNewestPRsFirst orders one branch's pull requests by number, highest
// first. A forge lists them by when they last changed, and answers two that
// changed in the same second in either order.
func factoryNewestPRsFirst(prs []FactoryPR) {
	sort.SliceStable(prs, func(i, j int) bool { return prs[i].Number > prs[j].Number })
}

// FactoryForgeOperation names one operation the factory asks a forge to
// perform. These names are the words a refusal uses, so they say what the
// person reading it would have to find another way to do.
type FactoryForgeOperation string

const (
	// FactoryOperationObserveCI reads the CI evidence for a head.
	FactoryOperationObserveCI FactoryForgeOperation = "observe CI"
	// FactoryOperationCILogs reads a failed check's log.
	FactoryOperationCILogs FactoryForgeOperation = "CI logs"
	// FactoryOperationFind finds the pull request from a head onto a base.
	FactoryOperationFind FactoryForgeOperation = "find"
	// FactoryOperationRead reads one pull request.
	FactoryOperationRead FactoryForgeOperation = "read"
	// FactoryOperationDraft marks a pull request as a draft, and ready again.
	FactoryOperationDraft FactoryForgeOperation = "draft"
	// FactoryOperationDescription writes a pull request's description.
	FactoryOperationDescription FactoryForgeOperation = "description"
	// FactoryOperationRetarget moves a pull request onto another base branch.
	FactoryOperationRetarget FactoryForgeOperation = "retarget"
	// FactoryOperationDeleteBranch deletes a branch.
	FactoryOperationDeleteBranch FactoryForgeOperation = "delete branch"
	// FactoryOperationMerge merges a reviewed pull request.
	FactoryOperationMerge FactoryForgeOperation = "merge"
	// FactoryOperationMergeHeadGuard merges only while the pull request is
	// still at the reviewed head, so one somebody else pushed to is refused
	// rather than merged.
	FactoryOperationMergeHeadGuard FactoryForgeOperation = "merge with head guard"
	// FactoryOperationReRunCheck re-runs a failed check's failed jobs, so a
	// flaky failure is confirmed before it costs a round (design D6).
	FactoryOperationReRunCheck FactoryForgeOperation = "re-run check"
	// FactoryOperationReadCheck reads one check's conclusion on a commit that
	// is not the item's head, so a failure the target branch's head also has
	// is known to be the target's (design D6).
	FactoryOperationReadCheck FactoryForgeOperation = "read check"
)

// FactoryForgeOperations is every operation a capability report may name, in
// the order a report lists them.
var FactoryForgeOperations = []FactoryForgeOperation{
	FactoryOperationObserveCI,
	FactoryOperationCILogs,
	FactoryOperationFind,
	FactoryOperationRead,
	FactoryOperationDraft,
	FactoryOperationDescription,
	FactoryOperationRetarget,
	FactoryOperationDeleteBranch,
	FactoryOperationMerge,
	FactoryOperationMergeHeadGuard,
	FactoryOperationReRunCheck,
	FactoryOperationReadCheck,
}

// FactoryRequiredOperations is what a repository's forge must support for the
// factory lifecycle to run at all. The rest are optional: a forge without one
// is used for what it has, and the operation that needs the missing one is
// refused when it is reached.
var FactoryRequiredOperations = []FactoryForgeOperation{
	FactoryOperationObserveCI,
	FactoryOperationFind,
	FactoryOperationRead,
	FactoryOperationDraft,
	FactoryOperationMergeHeadGuard,
}

// FactoryForgeCapability is one operation's answer from a forge: whether it
// performs the operation for this repository and credential, and why not when
// it does not.
type FactoryForgeCapability struct {
	Operation FactoryForgeOperation
	Supported bool
	// Reason says why an unsupported operation is absent, in the terms the
	// forge's own instance uses, so a refusal can explain itself. It is
	// ignored for a supported operation.
	Reason string
}

// FactoryForgeCapabilities is optional: a forge that can say what it does is
// judged by the report, and one that cannot is judged by the optional
// interfaces it implements (FactoryCapabilitiesFrom).
type FactoryForgeCapabilities interface {
	FactoryCapabilities(context.Context, Repo, Credential) ([]FactoryForgeCapability, error)
}

// FactoryCapabilitySet is a capability report indexed by operation: the reason
// an operation is unsupported, which is empty when it is supported.
//
// An operation the report does not name is unsupported, because a forge that
// says nothing about an operation has not claimed it. That is what keeps an
// older forge's short report safe rather than optimistic.
type FactoryCapabilitySet map[FactoryForgeOperation]string

// Supports reports whether the forge performs op.
func (s FactoryCapabilitySet) Supports(op FactoryForgeOperation) bool {
	_, ok := s[op]
	return ok && s[op] == ""
}

// Reason answers why the forge does not perform op, and whether it performs it.
func (s FactoryCapabilitySet) Reason(op FactoryForgeOperation) (string, bool) {
	reason, ok := s[op]
	if !ok {
		return "", false
	}
	return reason, true
}

// FirstMissing names the first of required that the forge does not perform, in
// the order required lists them.
func (s FactoryCapabilitySet) FirstMissing(required []FactoryForgeOperation) (FactoryForgeOperation, bool) {
	for _, op := range required {
		if !s.Supports(op) {
			return op, true
		}
	}
	return "", false
}

// FactoryCapabilities answers what one forge does for a repository: the
// forge's own report when it gives one, and the optional interfaces it
// implements when it does not.
//
// A report cannot make callable what this bridge has no interface for, so the
// two are intersected: an operation is supported only when the report claims it
// and an interface performing it is there. A forge whose report is longer than
// its methods is therefore refused at preflight rather than failing when the
// factory reaches the operation.
func FactoryCapabilities(ctx context.Context, f Forge, repo Repo, cred Credential) (FactoryCapabilitySet, error) {
	callable := FactoryCapabilitiesFrom(f)
	reporter, ok := f.(FactoryForgeCapabilities)
	if !ok {
		return callable, nil
	}
	report, err := reporter.FactoryCapabilities(ctx, repo, cred)
	if err != nil {
		return nil, err
	}
	set := make(FactoryCapabilitySet, len(report))
	for _, c := range report {
		reason := ""
		switch {
		case !c.Supported:
			reason = c.Reason
			if reason == "" {
				reason = "unsupported"
			}
		case !callable.Supports(c.Operation):
			reason = "not implemented by this bridge"
		}
		set[c.Operation] = reason
	}
	return set, nil
}

// FactoryCapabilitiesFrom judges a forge by the optional interfaces it
// implements, which is what the factory asks before there is a report.
//
// A capability is present only when an interface that performs it is there, so
// this can only under-claim: a forge that implements an interface is taken at
// its word that it guards a merge by the head the request names, and the
// behaviour suite (factoryforgetest) is what holds it to that.
func FactoryCapabilitiesFrom(f Forge) FactoryCapabilitySet {
	set := FactoryCapabilitySet{}
	if _, ok := f.(FactoryForge); ok {
		// The evidence ObserveFactoryCI returns carries each failed check's
		// log, so observing the CI of this interface is observing its logs too.
		set[FactoryOperationObserveCI] = ""
		set[FactoryOperationCILogs] = ""
		set[FactoryOperationFind] = ""
		set[FactoryOperationRead] = ""
		set[FactoryOperationDraft] = ""
	}
	if _, ok := f.(FactoryPRDescription); ok {
		set[FactoryOperationDescription] = ""
	}
	if _, ok := f.(FactoryPRBaseSetter); ok {
		set[FactoryOperationRetarget] = ""
	}
	if _, ok := f.(FactoryBranchDeleter); ok {
		set[FactoryOperationDeleteBranch] = ""
	}
	if _, ok := f.(FactoryPRMerger); ok {
		// MergeFactoryPR is asked for one reviewed pull request at one head, so
		// a forge that can merge at all is asked to refuse a moved head.
		set[FactoryOperationMerge] = ""
		set[FactoryOperationMergeHeadGuard] = ""
	}
	if _, ok := f.(FactoryCheckRerunner); ok {
		set[FactoryOperationReRunCheck] = ""
	}
	if _, ok := f.(FactoryCheckReader); ok {
		set[FactoryOperationReadCheck] = ""
	}
	return set
}

var ErrFactoryForgeUnsupported = errors.New("forge does not support factory CI and draft lifecycle")

// FactoryCheckRerunner is optional: a forge that can re-run a failed check's
// failed jobs. A forge whose API offers none does not implement it, and its
// capability report says so; the factory skips the re-run and sends the item
// back as it always has (design D6).
type FactoryCheckRerunner interface {
	ReRunFactoryCheck(ctx context.Context, repo Repo, check CheckInfo, cred Credential) error
}

// ErrFactoryCheckReRunUnsupported reports a forge that cannot re-run a failed
// check, or a check its API has no failed jobs to re-run.
var ErrFactoryCheckReRunUnsupported = errors.New("forge does not support re-running a failed check")

// ErrFactoryCheckReRunDeferred reports a re-run the forge refused only because
// the workflow run is still running (GitHub answers 403 "This workflow is
// already running" to a run-level re-run while any of the run's jobs is in
// progress). It is a wait, not a failure: nothing was requested, and the
// factory asks again once the run has finished.
var ErrFactoryCheckReRunDeferred = errors.New("forge cannot re-run the check while its workflow is still running")

// FactoryCheckRerunnerFor answers the forge's check re-run capability, or the
// typed unsupported error. A check the forge cannot re-run is skipped rather
// than simulated.
func FactoryCheckRerunnerFor(f Forge) (FactoryCheckRerunner, error) {
	v, ok := f.(FactoryCheckRerunner)
	if !ok {
		return nil, ErrFactoryCheckReRunUnsupported
	}
	return v, nil
}

// FactoryCheckReader is optional: a forge that can read one check's conclusion
// on a commit that is not the item's head — the target branch's current head.
// A forge that cannot say returns an error, and the item goes back as it always
// has (design D6).
type FactoryCheckReader interface {
	ReadFactoryCheck(ctx context.Context, repo Repo, sha string, key FactoryCheckKey, cred Credential) (conclusion string, found bool, err error)
}

// ErrFactoryCheckReadUnsupported reports a forge that cannot read a check's
// conclusion on another commit.
var ErrFactoryCheckReadUnsupported = errors.New("forge does not support reading a check on another commit")

// FactoryCheckReaderFor answers the forge's check-read capability, or the typed
// unsupported error.
func FactoryCheckReaderFor(f Forge) (FactoryCheckReader, error) {
	v, ok := f.(FactoryCheckReader)
	if !ok {
		return nil, ErrFactoryCheckReadUnsupported
	}
	return v, nil
}

// FactoryCheckFreshRunner is optional: a forge that can ask for a fresh CI run
// of the item's head merged with the target branch as it is now (design D6,
// fresh-ci-run). D6's confirmation asks for one instead of re-running in place
// a failed check whose run merged with an older target, because a re-run tests
// the merge the forge made when the run was created (FreshFactoryCheck).
//
// The adapter chooses the means: on GitHub that is a new pull_request event for
// the same head, by updating the branch with the target when it merges cleanly.
// What the means did to the item's head is what the answer says: a head that
// moved is the item's new head (journalled like any push), and Pending says the
// forge accepted the request while the new head is still on its way.
type FactoryCheckFreshRunner interface {
	FreshFactoryCheck(ctx context.Context, repo Repo, pr FactoryPR, check CheckInfo, cred Credential) (FactoryFreshRun, error)
}

// FactoryFreshRun is what a fresh run's means did to the item's head: the head
// and base the forge reports after it, or that the forge accepted the request
// and has not shown the new head yet. The fresh run effect reads the moved
// head's tree itself, through the bridge's git.
type FactoryFreshRun struct {
	HeadSHA string
	BaseSHA string
	// Pending says the forge accepted the request and has not shown the new
	// head yet. HeadSHA is empty then. The fresh run was asked for, not
	// skipped.
	Pending bool
}

// ErrFactoryCheckFreshUnsupported reports a forge that cannot ask for a fresh
// run of the item's head, or a branch the forge would not update.
var ErrFactoryCheckFreshUnsupported = errors.New("forge does not support a fresh CI run")

// FactoryCheckFreshRunnerFor answers the forge's fresh-run capability, or the
// typed unsupported error. A rely on a fresh run a forge cannot ask for sends
// the item back as it always did.
func FactoryCheckFreshRunnerFor(f Forge) (FactoryCheckFreshRunner, error) {
	v, ok := f.(FactoryCheckFreshRunner)
	if !ok {
		return nil, ErrFactoryCheckFreshUnsupported
	}
	return v, nil
}

// FactoryConflictConfirmFunc answers whether a pull request's head really
// conflicts with its base, by a trial merge in the factory's own checkout. A
// forge whose server reports mergeability as a plain boolean that may not have
// been computed yet asks this instead of reading a false as a conflict
// (design F4).
type FactoryConflictConfirmFunc func(ctx context.Context, head, base string) (bool, error)

// FactoryConflictConfirmer is implemented by a forge that cannot tell a
// conflict from a value its server has not computed, and so asks the factory's
// own git before calling one a conflict.
type FactoryConflictConfirmer interface {
	SetFactoryConflictConfirmation(FactoryConflictConfirmFunc)
}

// SetFactoryConflictConfirmation hands a forge the factory's checkout, when the
// forge is one that needs it. A forge that answers mergeability without git
// implements neither the setter nor the question, and is left as it is.
func SetFactoryConflictConfirmation(f Forge, confirm FactoryConflictConfirmFunc) {
	if v, ok := f.(FactoryConflictConfirmer); ok {
		v.SetFactoryConflictConfirmation(confirm)
	}
}

func FactoryForgeFor(f Forge) (FactoryForge, error) {
	v, ok := f.(FactoryForge)
	if !ok {
		return nil, ErrFactoryForgeUnsupported
	}
	return v, nil
}

// FactoryPRDescription is optional: a forge that cannot update a pull request
// description must not pretend it did.
type FactoryPRDescription interface {
	UpdateFactoryPRDescription(ctx context.Context, repo Repo, number int, body string, cred Credential) error
}

var ErrFactoryPRDescriptionUnsupported = errors.New("forge does not support pull request descriptions")

// FactoryPRCloser is optional: a forge that cannot close a pull request must
// not pretend it did (factory pause and close D3). A close_pr effect comments
// the person's reason and closes the pull request through it, and a forge
// without one leaves the pull request open and says so.
type FactoryPRCloser interface {
	CloseFactoryPR(ctx context.Context, repo Repo, number int, comment string, cred Credential) error
}

var ErrFactoryPRCloserUnsupported = errors.New("forge cannot close pull requests")

func FactoryPRCloserFor(f Forge) (FactoryPRCloser, error) {
	v, ok := f.(FactoryPRCloser)
	if !ok {
		return nil, ErrFactoryPRCloserUnsupported
	}
	return v, nil
}

func FactoryPRDescriptionFor(f Forge) (FactoryPRDescription, error) {
	v, ok := f.(FactoryPRDescription)
	if !ok {
		return nil, ErrFactoryPRDescriptionUnsupported
	}
	return v, nil
}

// FactoryPRBaseSetter is optional: a forge that cannot move a pull request onto
// another base branch must not pretend it did. A dependent is built on the
// branch of the need it waits for, so the merge of that need is what moves the
// dependent's base (spec §4.5).
type FactoryPRBaseSetter interface {
	SetFactoryPRBase(ctx context.Context, repo Repo, number int, base string, cred Credential) error
}

// ErrFactoryPRBaseUnsupported reports a forge that cannot retarget a pull
// request. It is never simulated as success.
var ErrFactoryPRBaseUnsupported = errors.New("forge does not support retargeting a factory pull request")

func FactoryPRBaseFor(f Forge) (FactoryPRBaseSetter, error) {
	v, ok := f.(FactoryPRBaseSetter)
	if !ok {
		return nil, ErrFactoryPRBaseUnsupported
	}
	return v, nil
}

// FactoryBranchDeleter is the optional capability that removes a branch from
// the repository. The integration branch a stack was made on is deleted once
// its last need merges (spec §4.5); a forge without the capability leaves it
// behind, which costs a stale branch and nothing else.
type FactoryBranchDeleter interface {
	DeleteFactoryBranch(ctx context.Context, repo Repo, branch string, cred Credential) error
}

// ErrFactoryBranchDeleteUnsupported reports a forge that cannot delete a
// branch. It is never simulated as success: a forge without the capability
// says so, and the integration branch stays behind.
var ErrFactoryBranchDeleteUnsupported = errors.New("forge does not support deleting a factory branch")

// FactoryBranchDeleterFor answers the forge's branch-delete capability, or the
// typed unsupported error, so a caller never has to assert the interface and a
// forge is asked rather than assumed.
func FactoryBranchDeleterFor(f Forge) (FactoryBranchDeleter, error) {
	v, ok := f.(FactoryBranchDeleter)
	if !ok {
		return nil, ErrFactoryBranchDeleteUnsupported
	}
	return v, nil
}

// ErrFactoryMergeUnsupported reports a forge with no pull request merge
// capability. It is never simulated as success.
var ErrFactoryMergeUnsupported = errors.New("forge does not support merging factory pull requests")

// ErrFactoryMergeRejected reports a merge the forge refused, or evidence that
// proves no merge happened. Nothing was applied and the batch may report a
// failure.
var ErrFactoryMergeRejected = errors.New("factory pull request merge was refused")

// ErrFactoryMergeUncertain reports a merge whose outcome cannot be proven. The
// coordinator must reconcile with the forge before any further mutation.
var ErrFactoryMergeUncertain = errors.New("factory pull request merge outcome is uncertain")

func FactoryPRMergerFor(f Forge) (FactoryPRMerger, error) {
	v, ok := f.(FactoryPRMerger)
	if !ok {
		return nil, ErrFactoryMergeUnsupported
	}
	return v, nil
}

// factoryOptionalPendingLimit is how long a check that is not expected may stay pending
// before it stops holding an item (spec W6).
const factoryOptionalPendingLimit = time.Hour

// factoryOptionalPendingSpent reports whether c is pending, is not in required, waits for
// nobody, and was created more than factoryOptionalPendingLimit before observed. It answers
// false when required is empty or c has no StartedAt.
func factoryOptionalPendingSpent(c FactoryCheck, required map[FactoryCheckKey]bool, observed time.Time) bool {
	if len(required) == 0 || c.StartedAt == nil || c.Awaits != "" {
		return false
	}
	if c.Status != "pending" || required[c.Key] {
		return false
	}
	return observed.Sub(*c.StartedAt) > factoryOptionalPendingLimit
}

// EvaluateFactoryCI never treats incomplete or revision-mismatched evidence as passing.
//
// An expected check always holds the item while it is pending, but a check outside the
// plan's expected checks that has been pending for over an hour stops holding it: a job
// that runs only when a pull request closes can report pending for as long as the pull
// request is open. A pending check that waits for a person always holds, and an optional
// check that failed still counts as a failure. A pending check the plan does not expect
// and that is stamped NotWaited stops holding it at once (spec N1, N3).
func EvaluateFactoryCI(ci FactoryCI, expected []FactoryCheckKey, acknowledged bool) (string, []FactoryCheck) {
	if !ci.Complete || ci.HeadSHA == "" {
		return "unavailable", nil
	}
	if len(expected) == 0 && !acknowledged {
		return "blocked", nil
	}
	required := map[FactoryCheckKey]bool{}
	for _, k := range expected {
		required[k] = true
	}
	seen := map[FactoryCheckKey]bool{}
	state := "passed"
	var actionable []FactoryCheck
	var skippedRequired []FactoryCheck
	rank := map[string]int{"passed": 0, "waiting": 1, "failed": 2, "blocked": 3, "unavailable": 4}
	mark := func(s string, c FactoryCheck) {
		if rank[s] > rank[state] {
			state = s
		}
		actionable = append(actionable, c)
	}
	for _, c := range ci.Checks {
		if c.SHA != ci.HeadSHA {
			mark("unavailable", c)
			continue
		}
		seen[c.Key] = true
		if c.Status != "completed" {
			if c.NotWaited != "" && !required[c.Key] && c.Status == "pending" && c.Awaits == "" {
				continue
			}
			if factoryOptionalPendingSpent(c, required, ci.ObservedAt) {
				continue
			}
			mark("waiting", c)
			continue
		}
		switch c.Conclusion {
		case "success":
		case "failure", "error":
			mark("failed", c)
		case "skipped", "neutral":
			if required[c.Key] {
				skippedRequired = append(skippedRequired, c)
			}
		case "cancelled", "timed_out", "action_required", "stale", "startup_failure":
			mark("blocked", c)
		default:
			mark("blocked", c)
		}
	}
	// A required check that was skipped while another check on this head
	// failed is that failure's consequence, not a block of its own: a job that
	// needs a failed job is skipped by the forge. The failure is what a repair
	// round fixes, and the skipped job runs again on the next head. Only a
	// required check skipped with nothing failed blocks the item.
	failed := false
	for _, c := range actionable {
		if c.SHA == ci.HeadSHA && (c.Conclusion == "failure" || c.Conclusion == "error") {
			failed = true
			break
		}
	}
	if !failed {
		for _, c := range skippedRequired {
			mark("blocked", c)
		}
	}
	for k := range required {
		if !seen[k] {
			mark("waiting", FactoryCheck{Key: k, SHA: ci.HeadSHA, Status: "missing"})
		}
	}
	return state, actionable
}
