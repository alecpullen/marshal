// Package factoryforgetest is the behaviour suite every factory forge runs.
//
// A forge is not trusted because of its name. The factory asks what a forge can
// do (bridge.FactoryForgeCapabilities) and refuses a repository whose forge is
// missing something the lifecycle needs, so "GitHub" is nowhere in the decision.
// What remains is this package: one statement of what a factory forge must do,
// written once and run against every forge, so a second forge is held to the
// same behaviour rather than to a suite of its own.
//
// The suite takes three things: the forge, a way to drive the server behind it,
// and the repository the forge serves. The Server interface is how a fake — a
// recorded fake in the ordinary tests, a real container in CI — arranges the
// state one behaviour needs; the suite never speaks a forge's wire format.
//
// A behaviour a forge fails is a finding, not a licence: fix the forge, or
// record the gap here with its reason. Nothing here is skipped silently.
package factoryforgetest

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"marshal/web/bridge"
)

// Check is one CI report the suite asks a server to serve for a head.
//
// The forge decides how a report reaches it — a check run, a commit status —
// but it must answer the same questions about it: whether it is finished, how
// it concluded, and what a failed one offers a repair.
type Check struct {
	// Kind is "check_run" or "commit_status", the two identities the factory's
	// expected checks already accept (spec F2).
	Kind string
	// Name is the check's own name: a check run's name, or a status context.
	Name string
	// AppID is the id of the app that published a check run. A commit status
	// has none.
	AppID      int64
	Status     string
	Conclusion string
	// Log is what the server can offer a failed check: the text a repair would
	// read. A server that cannot produce one leaves it empty and carries URL.
	Log string
	// URL links the failing run, which is what a check without a log still
	// offers the reader.
	URL string
}

// Server is the fake server behind a forge under test. The suite arranges the
// state each behaviour needs through it and reads back what the forge did, so
// the suite is written once and no forge's wire format appears in it.
type Server interface {
	// Reset returns the server to one repository holding no pull requests and
	// no evidence.
	Reset()
	// Open creates an open pull request from head onto base at headSHA and
	// answers its number and the forge's own id for it.
	Open(head, base, headSHA string) (number int, forgeID string)
	// Draft reports whether the server holds the pull request as a draft.
	Draft(number int) bool
	// Base reports the base branch the server holds for the pull request.
	Base(number int) string
	// Checks publishes a head's CI evidence, in publication order: a later
	// report for one check supersedes an earlier one, exactly as a forge
	// reporting a rerun does.
	Checks(head string, checks ...Check)
	// Truncate makes the server claim more evidence for a head than it serves,
	// which is a page list that ended early.
	Truncate(head string, on bool)
	// CyclePagination makes every paginated read point back at a page the
	// server has already served.
	CyclePagination(on bool)
	// Mergeable records what the server computes about merging a pull request:
	// "clean", "conflicting" or "unknown".
	Mergeable(number int, state string)
	// Move moves a pull request's head to another commit, as another person's
	// push does.
	Move(number int, sha string)
	// Merge answers the next merge of a pull request. applied says whether the
	// server merged it, and ambiguous says the answer itself is lost — a 5xx or
	// a dropped connection — so only a read can settle the outcome.
	Merge(number int, applied, ambiguous bool)
	// Merged reports whether the server holds the pull request as merged.
	Merged(number int) bool
	// Branch reports whether the server still holds a branch. Opening a pull
	// request gives the server its head branch, so a delete has something to
	// remove.
	Branch(name string) bool
}

// CheckKinds is optional: a server whose forge has no check runs says which
// check identities it can hold, so the CI behaviours are exercised with the
// evidence that forge's own API carries rather than with evidence it cannot
// have. GitHub's recorded fake does not implement it and holds both kinds;
// Gitea's holds only commit statuses, because Gitea has no check runs at all
// (design F2). A server that names no kinds is read as holding both.
type CheckKinds interface {
	CheckKinds() []string
}

// servedKinds is the check identities the server behind this forge holds: the
// ones it names, or both when it does not say.
func servedKinds(s Suite) []string {
	if v, ok := s.Server.(CheckKinds); ok {
		if kinds := v.CheckKinds(); len(kinds) > 0 {
			return kinds
		}
	}
	return []string{"check_run", "commit_status"}
}

// checkAppID is the app id a check of this kind carries: a check run belongs to
// the app that published it, and a commit status has no app at all.
func checkAppID(kind string) int64 {
	if kind == "check_run" {
		return 1
	}
	return 0
}

// Unarranged is optional: the states a server cannot arrange for the suite,
// each with the reason, keyed by the behaviour name the suite reports under
// (the constants below).
//
// A recorded fake arranges every state and does not implement it. A live driver
// cannot arrange a few, because it drives a real server rather than a fake:
// something that claims more evidence than it holds, a page list that points
// back at itself, a merge answer the network loses. Those behaviours are
// skipped with that reason rather than failed — the forge was never given the
// state to show — and the reason is printed by `go test -v` and by the by-hand
// report, so nothing is skipped silently.
type Unarranged interface {
	Unarranged(behaviour string) (reason string, ok bool)
}

// ReRunCounter is optional: a server behind a forge that offers check re-runs
// reports how many re-run requests it has received for a head since Reset.
type ReRunCounter interface {
	ReRuns(head string) int
}

// unarranged reports why the server behind this suite cannot arrange a
// behaviour, or that it can.
func unarranged(s Server, behaviour string) (string, bool) {
	if v, ok := s.(Unarranged); ok {
		return v.Unarranged(behaviour)
	}
	return "", false
}

// checkKey is the key a forge reports one check under, for the kind's own
// identity.
func checkKey(kind, name string) bridge.FactoryCheckKey {
	return bridge.FactoryCheckKey{Kind: kind, Name: name, AppID: checkAppID(kind)}
}

// The behaviours, by the name the suite reports each under. A server that
// cannot arrange one names it to Unarranged with the same string, so a
// driver's declaration and the suite's table cannot drift apart.
const (
	behaviourFindPullRequest    = "finds a pull request by head and base"
	behaviourBranchPRs          = "lists a branch's pull requests"
	behaviourDraftRoundTrip     = "sets a draft and clears it again"
	behaviourCIEvidence         = "reports every CI report, newest per check"
	behaviourCITruncated        = "never calls truncated evidence complete"
	behaviourFailedCheck        = "offers a failed check a log or says where to look"
	behaviourReRunCheck         = "re-runs a failed check's failed jobs"
	behaviourReadCheck          = "reads a check's conclusion on another commit"
	behaviourMergeability       = "reports mergeability"
	behaviourRetarget           = "retargets a pull request"
	behaviourMergeMovedHead     = "refuses a merge at a moved head"
	behaviourMergeAmbiguous     = "reports an ambiguous merge as uncertain"
	behaviourDeleteBranch       = "deletes a branch it is asked to delete"
	behaviourPaginationCycle    = "refuses a pagination cycle"
	behaviourUnsupportedRefused = "refuses what it does not implement"
)

// mergeableStates are the three answers the factory acts on (design F4), in the
// order the suite asks for them. Each is its own subtest so a server that can
// arrange two of them is held to those two rather than to none.
var mergeableStates = []string{"clean", "conflicting", "unknown"}

// mergeabilityKey is the name one mergeability state is reported and asked
// under: the behaviour's own name and the state.
func mergeabilityKey(state string) string { return behaviourMergeability + "/" + state }

// Suite is one forge under test: the forge, the repository it serves, the
// credential the factory would use, and the server behind it.
type Suite struct {
	Forge  bridge.Forge
	Repo   bridge.Repo
	Cred   bridge.Credential
	Server Server
}

// branchPRs checks that the forge lists every pull request from one branch,
// newest first, and nothing else.
func branchPRs(t *testing.T, s Suite) {
	lister, ok := s.Forge.(bridge.BranchPRForge)
	if !ok {
		t.Fatal("the forge cannot list a branch's pull requests")
	}
	first, _ := s.Server.Open("feature/two", "main", "sha-one")
	second, _ := s.Server.Open("feature/two", "next", "sha-two")
	s.Server.Open("other", "main", "sha-three")
	prs, err := lister.BranchPRs(context.Background(), s.Repo, "feature/two", s.Cred)
	if err != nil {
		t.Fatalf("list a branch's pull requests: %v", err)
	}
	if len(prs) != 2 {
		t.Fatalf("pulls from feature/two = %+v, want 2", prs)
	}
	numbers := map[int]bool{}
	for _, pr := range prs {
		numbers[pr.Number] = true
		if pr.HeadRef != "feature/two" {
			t.Fatalf("pull request %+v is not from feature/two", pr)
		}
	}
	if !numbers[first] || !numbers[second] {
		t.Fatalf("pulls from feature/two = %+v, want numbers %d and %d", prs, first, second)
	}
	if prs[0].Number != second {
		t.Fatalf("pulls from feature/two = %+v, want the newest (%d) first", prs, second)
	}
	none, err := lister.BranchPRs(context.Background(), s.Repo, "no-such-branch", s.Cred)
	if err != nil {
		t.Fatalf("list an unused branch's pull requests: %v", err)
	}
	if len(none) != 0 {
		t.Fatalf("pulls from an unused branch = %+v, want none", none)
	}
}

// Run holds the forge to every behaviour a factory forge must show. Each
// behaviour starts from a reset server, so no behaviour can depend on what
// another left behind.
//
// A behaviour the server behind the forge cannot arrange is skipped with the
// reason the server gives (Unarranged), never failed and never passed: a live
// instance is held to what a live instance can be given.
func Run(t *testing.T, s Suite) {
	t.Helper()
	if s.Forge == nil || s.Server == nil {
		t.Fatal("a suite needs a forge and the server behind it")
	}
	for _, b := range []struct {
		name string
		run  func(*testing.T, Suite)
	}{
		{behaviourFindPullRequest, findPullRequest},
		{behaviourBranchPRs, branchPRs},
		{behaviourDraftRoundTrip, draftRoundTrip},
		{behaviourCIEvidence, ciEvidence},
		{behaviourCITruncated, ciTruncated},
		{behaviourFailedCheck, failedCheckEvidence},
		{behaviourReRunCheck, reRunFailedCheck},
		{behaviourReadCheck, readCheckOnAnotherCommit},
		{behaviourMergeability, mergeability},
		{behaviourRetarget, retarget},
		{behaviourMergeMovedHead, mergeMovedHead},
		{behaviourMergeAmbiguous, mergeAmbiguous},
		{behaviourDeleteBranch, deleteBranch},
		{behaviourPaginationCycle, paginationCycle},
		{behaviourUnsupportedRefused, unsupportedRefused},
	} {
		b := b
		t.Run(b.name, func(t *testing.T) {
			if reason, ok := unarranged(s.Server, b.name); ok {
				t.Skipf("this server cannot arrange it: %s", reason)
			}
			s.Server.Reset()
			b.run(t, s)
		})
	}
}

// factoryForge answers the forge's required factory interface, failing the
// behaviour rather than panicking when a forge that cannot run the lifecycle is
// put through the suite.
func factoryForge(t *testing.T, s Suite) bridge.FactoryForge {
	t.Helper()
	forge, err := bridge.FactoryForgeFor(s.Forge)
	if err != nil {
		t.Fatalf("the forge has no factory lifecycle: %v", err)
	}
	return forge
}

// findPullRequest: the factory finds the pull request the factory made by the
// two branches it names, and by no other pair.
func findPullRequest(t *testing.T, s Suite) {
	forge := factoryForge(t, s)
	number, forgeID := s.Server.Open("marshal/factory/item", "main", "head-1")

	pr, err := forge.FindFactoryPR(context.Background(), s.Repo, "marshal/factory/item", "main", s.Cred)
	if err != nil {
		t.Fatalf("find the pull request: %v", err)
	}
	if pr == nil {
		t.Fatal("the pull request the server holds was not found by its branches")
	}
	if pr.Number != number {
		t.Fatalf("found #%d, the server holds #%d", pr.Number, number)
	}
	if pr.ForgeID != forgeID {
		t.Fatalf("found forge id %q, the server holds %q", pr.ForgeID, forgeID)
	}
	if pr.HeadRef != "marshal/factory/item" || pr.BaseRef != "main" {
		t.Fatalf("found %s -> %s, want marshal/factory/item -> main", pr.HeadRef, pr.BaseRef)
	}

	// A branch pair the server holds nothing for is no pull request, and it is
	// not an error either: "not opened yet" is the ordinary answer.
	none, err := forge.FindFactoryPR(context.Background(), s.Repo, "marshal/factory/other", "main", s.Cred)
	if err != nil {
		t.Fatalf("find an absent pull request: %v", err)
	}
	if none != nil {
		t.Fatalf("a branch pair with no pull request found #%d", none.Number)
	}
}

// draftRoundTrip: a draft is set and cleared through the forge, and each change
// is confirmed by reading it back rather than by the call returning.
func draftRoundTrip(t *testing.T, s Suite) {
	forge := factoryForge(t, s)
	number, _ := s.Server.Open("marshal/factory/item", "main", "head-1")

	pr, err := forge.GetFactoryPR(context.Background(), s.Repo, number, s.Cred)
	if err != nil {
		t.Fatalf("read the pull request: %v", err)
	}
	if pr.Draft {
		t.Fatal("a pull request the server holds as ready reads as a draft")
	}
	if err := forge.SetFactoryDraft(context.Background(), s.Repo, pr, true, s.Cred); err != nil {
		t.Fatalf("set the draft: %v", err)
	}
	if !s.Server.Draft(number) {
		t.Fatal("the forge reported a draft the server does not hold")
	}
	if back, err := forge.GetFactoryPR(context.Background(), s.Repo, number, s.Cred); err != nil || !back.Draft {
		t.Fatalf("read the draft back: %+v, %v", back, err)
	}

	if err := forge.SetFactoryDraft(context.Background(), s.Repo, pr, false, s.Cred); err != nil {
		t.Fatalf("clear the draft: %v", err)
	}
	if s.Server.Draft(number) {
		t.Fatal("the forge reported ready a pull request the server still holds as a draft")
	}
	if back, err := forge.GetFactoryPR(context.Background(), s.Repo, number, s.Cred); err != nil || back.Draft {
		t.Fatalf("read the cleared draft back: %+v, %v", back, err)
	}
}

// ciEvidence: every report is evidence, and for one check the newest report is
// the one that counts — the shape a rerun leaves.
//
// The checks are published in the kinds the server holds, so a forge whose API
// has no check runs is asked about the evidence it can actually carry.
func ciEvidence(t *testing.T, s Suite) {
	forge := factoryForge(t, s)
	s.Server.Open("marshal/factory/item", "main", "head-1")
	kinds := servedKinds(s)
	var published []Check
	for _, kind := range kinds {
		published = append(published,
			Check{Kind: kind, Name: "build", AppID: checkAppID(kind), Status: "completed", Conclusion: "success"},
			Check{Kind: kind, Name: "lint", AppID: checkAppID(kind), Status: "completed", Conclusion: "success"},
		)
	}
	// The rerun is published last, so it is the newest report for "build".
	published = append(published, Check{Kind: kinds[0], Name: "build", AppID: checkAppID(kinds[0]), Status: "completed", Conclusion: "failure", Log: "boom"})
	s.Server.Checks("head-1", published...)

	ci, err := forge.ObserveFactoryCI(context.Background(), s.Repo, "head-1", s.Cred)
	if err != nil {
		t.Fatalf("observe CI: %v", err)
	}
	if !ci.Complete {
		t.Fatal("a head whose evidence the server served in full is not complete")
	}
	if ci.HeadSHA != "head-1" {
		t.Fatalf("evidence for head %q, want head-1", ci.HeadSHA)
	}
	seen := map[bridge.FactoryCheckKey]string{}
	for _, c := range ci.Checks {
		if c.SHA != ci.HeadSHA {
			t.Fatalf("check %+v is not the head's", c.Key)
		}
		if _, again := seen[c.Key]; again {
			t.Fatalf("check %+v is reported twice", c.Key)
		}
		seen[c.Key] = c.Conclusion
	}
	if got := seen[checkKey(kinds[0], "build")]; got != "failure" {
		t.Fatalf("the newest report for build concluded %q, want the rerun's failure", got)
	}
	for _, kind := range kinds {
		if got := seen[checkKey(kind, "lint")]; got != "success" {
			t.Fatalf("the %s check lint concluded %q, want success", kind, got)
		}
	}
}

// ciTruncated: evidence the server could not serve in full is never complete,
// so a repair is never made to act on a partial picture.
func ciTruncated(t *testing.T, s Suite) {
	forge := factoryForge(t, s)
	s.Server.Open("marshal/factory/item", "main", "head-1")
	kind := servedKinds(s)[0]
	s.Server.Checks("head-1",
		Check{Kind: kind, Name: "build", AppID: checkAppID(kind), Status: "completed", Conclusion: "success"},
		Check{Kind: kind, Name: "test", AppID: checkAppID(kind), Status: "completed", Conclusion: "success"},
	)
	s.Server.Truncate("head-1", true)

	// The control: the same evidence served whole must read complete. Without
	// it a forge whose read fails for an unrelated reason — a credential it
	// cannot resolve, a transport error — would satisfy this behaviour by
	// erroring, and nothing would be held.
	healthy := func() {
		t.Helper()
		s.Server.Truncate("head-1", false)
		whole, err := forge.ObserveFactoryCI(context.Background(), s.Repo, "head-1", s.Cred)
		if err != nil {
			t.Fatalf("the evidence the server serves whole was refused: %v", err)
		}
		if !whole.Complete {
			t.Fatalf("the evidence the server serves whole is not complete: %+v", whole.Checks)
		}
		s.Server.Truncate("head-1", true)
	}
	healthy()
	ci, err := forge.ObserveFactoryCI(context.Background(), s.Repo, "head-1", s.Cred)
	if err == nil && ci.Complete {
		t.Fatalf("truncated evidence read as complete: %+v", ci.Checks)
	}
}

// failedCheckEvidence: a failed check carries what a repair needs — a log when
// the forge can read one, and otherwise the link that says where the log is.
func failedCheckEvidence(t *testing.T, s Suite) {
	forge := factoryForge(t, s)
	s.Server.Open("marshal/factory/item", "main", "head-1")
	kinds := servedKinds(s)
	var published []Check
	for _, kind := range kinds {
		published = append(published, Check{
			Kind: kind, Name: "build", AppID: checkAppID(kind),
			Status: "completed", Conclusion: "failure", Log: "compile error",
			URL: "https://forge.example/checks/7",
		})
	}
	s.Server.Checks("head-1", published...)

	ci, err := forge.ObserveFactoryCI(context.Background(), s.Repo, "head-1", s.Cred)
	if err != nil {
		t.Fatalf("observe CI: %v", err)
	}
	seen := map[string]bool{}
	for _, c := range ci.Checks {
		if c.Conclusion != "failure" {
			continue
		}
		seen[c.Key.Kind] = true
		switch c.Key.Kind {
		case "check_run":
			if !strings.Contains(c.LogTail, "compile error") {
				t.Fatalf("a failed check run carries no log: %q", c.LogTail)
			}
		case "commit_status":
			// A commit status has no log endpoint of its own: where the forge's
			// Actions API can name the job behind it the log is that job's, and
			// otherwise the evidence is the link. What it may never be is a log
			// with nowhere to read it.
			if c.LogTail == "" && c.URL == "" {
				t.Fatalf("a failed commit status carries neither a log nor a link: %+v", c)
			}
			if c.LogTail != "" && c.URL == "" {
				t.Fatalf("a failed commit status carries a log with nowhere to read it: %+v", c)
			}
		}
	}
	for _, kind := range kinds {
		if !seen[kind] {
			t.Fatalf("the failed %s check was not reported", kind)
		}
	}
}

// reRunFailedCheck: a forge that offers a failed check's failed jobs re-run
// sends the request through its API, and the server behind it sees one re-run for
// the head. A forge whose API has no re-run skips the behaviour, and its
// capability report says the operation is unsupported (design D6).
func reRunFailedCheck(t *testing.T, s Suite) {
	runner, err := bridge.FactoryCheckRerunnerFor(s.Forge)
	if err != nil {
		if !errors.Is(err, bridge.ErrFactoryCheckReRunUnsupported) {
			t.Fatalf("a forge without re-runs answered %v, want %v", err, bridge.ErrFactoryCheckReRunUnsupported)
		}
		t.Skip("this forge does not re-run failed checks; the suite records that as its capability")
	}
	forge := factoryForge(t, s)
	s.Server.Open("marshal/factory/item", "main", "head-1")
	kind := servedKinds(s)[0]
	s.Server.Checks("head-1", Check{
		Kind: kind, Name: "build", AppID: checkAppID(kind),
		Status: "completed", Conclusion: "failure", Log: "boom",
		URL: "https://forge.example/checks/7",
	})
	ci, err := forge.ObserveFactoryCI(context.Background(), s.Repo, "head-1", s.Cred)
	if err != nil {
		t.Fatalf("observe CI: %v", err)
	}
	var failed bridge.FactoryCheck
	found := false
	for _, c := range ci.Checks {
		if c.Conclusion == "failure" {
			failed, found = c, true
			break
		}
	}
	if !found {
		t.Fatalf("the failed check the server published was not observed: %+v", ci.Checks)
	}
	check := bridge.CheckInfo{Name: failed.Key.Name, Conclusion: failed.Conclusion, URL: failed.URL, Ref: failed.SHA}
	if id, err := strconv.ParseInt(failed.ID, 10, 64); err == nil {
		check.ID = id
	}
	if err := runner.ReRunFactoryCheck(context.Background(), s.Repo, check, s.Cred); err != nil {
		t.Fatalf("re-run the failed check: %v", err)
	}
	counter, ok := s.Server.(ReRunCounter)
	if !ok {
		t.Fatal("the server behind a forge that offers re-runs does not report its re-runs")
	}
	if got := counter.ReRuns("head-1"); got != 1 {
		t.Fatalf("the server received %d re-run requests for head-1, want one", got)
	}
}

// readCheckOnAnotherCommit: a forge reads one check's conclusion on a commit
// that is not the item's head — the newest report for the check on that commit
// — and reports a check the commit never reported as absent, never as passing
// (design D6).
func readCheckOnAnotherCommit(t *testing.T, s Suite) {
	reader, err := bridge.FactoryCheckReaderFor(s.Forge)
	if err != nil {
		if !errors.Is(err, bridge.ErrFactoryCheckReadUnsupported) {
			t.Fatalf("a forge that cannot read a check answered %v, want %v", err, bridge.ErrFactoryCheckReadUnsupported)
		}
		t.Skip("this forge does not read a check on another commit; the suite records that as its capability")
	}
	s.Server.Open("marshal/factory/item", "main", "head-1")
	for _, kind := range servedKinds(s) {
		kind := kind
		t.Run(kind, func(t *testing.T) {
			s.Server.Checks("head-1", Check{
				Kind: kind, Name: "build", AppID: checkAppID(kind),
				Status: "completed", Conclusion: "failure", Log: "boom",
				URL: "https://forge.example/checks/7",
			})
			s.Server.Checks("head-1", Check{
				Kind: kind, Name: "build", AppID: checkAppID(kind),
				Status: "completed", Conclusion: "success",
			})
			got, found, err := reader.ReadFactoryCheck(context.Background(), s.Repo, "head-1", checkKey(kind, "build"), s.Cred)
			if err != nil {
				t.Fatalf("read the check on head-1: %v", err)
			}
			if !found || got != "success" {
				t.Fatalf("read conclusion %q found=%v, want the newest report's success", got, found)
			}
			never, foundNever, err := reader.ReadFactoryCheck(context.Background(), s.Repo, "head-1", checkKey(kind, "never-published"), s.Cred)
			if err == nil && foundNever {
				t.Fatalf("a check the commit never reported read as found with conclusion %q", never)
			}
		})
	}
}

// mergeability: what the forge says about merging reaches the factory as one of
// three answers, and "not computed yet" is never read as a conflict.
//
// Each state is its own subtest: a server that can arrange a clean merge and a
// conflicting one, but not the window where an instance has not computed it
// yet, is held to the two it can.
func mergeability(t *testing.T, s Suite) {
	number, _ := s.Server.Open("marshal/factory/item", "main", "head-1")
	for _, want := range mergeableStates {
		want := want
		t.Run(want, func(t *testing.T) {
			if reason, ok := unarranged(s.Server, mergeabilityKey(want)); ok {
				t.Skipf("this server cannot arrange it: %s", reason)
			}
			forge := factoryForge(t, s)
			s.Server.Mergeable(number, want)
			pr, err := forge.GetFactoryPR(context.Background(), s.Repo, number, s.Cred)
			if err != nil {
				t.Fatalf("%s: read the pull request: %v", want, err)
			}
			if pr.Mergeable != want {
				t.Fatalf("the server computes %q, the forge said %q", want, pr.Mergeable)
			}
		})
	}
}

// retarget: moving a pull request onto another base is done and read back, and
// a forge that cannot retarget is refused rather than silently ignoring it.
func retarget(t *testing.T, s Suite) {
	setter, err := bridge.FactoryPRBaseFor(s.Forge)
	if err != nil {
		if !errors.Is(err, bridge.ErrFactoryPRBaseUnsupported) {
			t.Fatalf("a forge without retarget answered %v, want the unsupported error", err)
		}
		t.Skip("this forge does not retarget; the suite records that as its capability")
	}
	number, _ := s.Server.Open("marshal/factory/item", "main", "head-1")
	if err := setter.SetFactoryPRBase(context.Background(), s.Repo, number, "release", s.Cred); err != nil {
		t.Fatalf("retarget: %v", err)
	}
	if got := s.Server.Base(number); got != "release" {
		t.Fatalf("the server holds base %q, want release", got)
	}
	forge := factoryForge(t, s)
	pr, err := forge.GetFactoryPR(context.Background(), s.Repo, number, s.Cred)
	if err != nil || pr.BaseRef != "release" {
		t.Fatalf("read the retargeted pull request back: %+v, %v", pr, err)
	}
}

// mergeMovedHead: a merge is for the reviewed head. A pull request somebody
// else pushed to is refused, and nothing is merged.
func mergeMovedHead(t *testing.T, s Suite) {
	merger, err := bridge.FactoryPRMergerFor(s.Forge)
	if err != nil {
		t.Fatalf("a factory forge must merge reviewed pull requests: %v", err)
	}
	forge := factoryForge(t, s)
	number, forgeID := s.Server.Open("marshal/factory/item", "main", "head-1")
	reviewed, err := forge.GetFactoryPR(context.Background(), s.Repo, number, s.Cred)
	if err != nil {
		t.Fatalf("read the reviewed pull request: %v", err)
	}
	s.Server.Move(number, "head-2")

	err = merger.MergeFactoryPR(context.Background(), s.Repo, bridge.FactoryPRMergeRequest{
		Number:   number,
		ForgeID:  forgeID,
		HeadSHA:  reviewed.HeadSHA,
		BaseRef:  reviewed.BaseRef,
		Strategy: "squash",
	}, s.Cred)
	if !errors.Is(err, bridge.ErrFactoryMergeRejected) {
		t.Fatalf("a merge at the reviewed head of a moved pull request = %v, want %v", err, bridge.ErrFactoryMergeRejected)
	}
	if s.Server.Merged(number) {
		t.Fatal("the server merged a pull request the review no longer described")
	}
}

// mergeAmbiguous: a merge whose answer is lost is settled by reading the pull
// request. Merged is merged, and anything else is uncertain — never a success
// the evidence does not show and never a failure the forge cannot prove.
func mergeAmbiguous(t *testing.T, s Suite) {
	merger, err := bridge.FactoryPRMergerFor(s.Forge)
	if err != nil {
		t.Fatalf("a factory forge must merge reviewed pull requests: %v", err)
	}
	forge := factoryForge(t, s)
	for _, applied := range []bool{false, true} {
		t.Run(map[bool]string{false: "not applied", true: "applied"}[applied], func(t *testing.T) {
			s.Server.Reset()
			number, forgeID := s.Server.Open("marshal/factory/item", "main", "head-1")
			reviewed, err := forge.GetFactoryPR(context.Background(), s.Repo, number, s.Cred)
			if err != nil {
				t.Fatalf("read the reviewed pull request: %v", err)
			}
			s.Server.Merge(number, applied, true)
			err = merger.MergeFactoryPR(context.Background(), s.Repo, bridge.FactoryPRMergeRequest{
				Number:   number,
				ForgeID:  forgeID,
				HeadSHA:  reviewed.HeadSHA,
				BaseRef:  reviewed.BaseRef,
				Strategy: "squash",
			}, s.Cred)
			switch {
			case s.Server.Merged(number):
				if err != nil {
					t.Fatalf("a merge the server applied was reported as %v", err)
				}
			default:
				if !errors.Is(err, bridge.ErrFactoryMergeUncertain) {
					t.Fatalf("a merge whose outcome is unknown = %v, want %v", err, bridge.ErrFactoryMergeUncertain)
				}
			}
		})
	}
}

// deleteBranch: a branch the forge is asked to remove is gone afterwards, and a
// forge without the capability says so rather than reporting a delete it did
// not make. The integration branch a stack no longer stands on is retired this
// way (spec §4.5).
func deleteBranch(t *testing.T, s Suite) {
	deleter, err := bridge.FactoryBranchDeleterFor(s.Forge)
	if err != nil {
		if !errors.Is(err, bridge.ErrFactoryBranchDeleteUnsupported) {
			t.Fatalf("a forge without branch delete answered %v, want the unsupported error", err)
		}
		t.Skip("this forge does not delete branches; the suite records that as its capability")
	}
	const branch = "marshal/factory/item"
	s.Server.Open(branch, "main", "head-1")
	if !s.Server.Branch(branch) {
		t.Fatal("the server does not hold the branch the pull request was opened from")
	}
	if err := deleter.DeleteFactoryBranch(context.Background(), s.Repo, branch, s.Cred); err != nil {
		t.Fatalf("delete the branch: %v", err)
	}
	if s.Server.Branch(branch) {
		t.Fatal("the forge reported a delete the server did not make")
	}
	// A branch the server no longer holds is the wanted state, not a failure:
	// the caller only needs it gone.
	if err := deleter.DeleteFactoryBranch(context.Background(), s.Repo, branch, s.Cred); err != nil {
		t.Fatalf("delete a branch the server no longer holds: %v", err)
	}
}

// paginationCycle: a set of pages that points back at one it already served is
// refused, so a reading loop cannot become a reading hang.
func paginationCycle(t *testing.T, s Suite) {
	forge := factoryForge(t, s)
	s.Server.Open("marshal/factory/item", "main", "head-1")
	kind := servedKinds(s)[0]
	s.Server.Checks("head-1", Check{Kind: kind, Name: "build", AppID: checkAppID(kind), Status: "completed", Conclusion: "success"})

	// The control: the same read with no cycle answers complete, so a forge
	// whose read fails for an unrelated reason cannot satisfy the behaviour
	// below by erroring.
	s.Server.CyclePagination(false)
	whole, err := forge.ObserveFactoryCI(context.Background(), s.Repo, "head-1", s.Cred)
	if err != nil {
		t.Fatalf("the evidence the server serves in one page was refused: %v", err)
	}
	if !whole.Complete {
		t.Fatalf("the evidence the server serves in one page is not complete: %+v", whole.Checks)
	}
	s.Server.CyclePagination(true)

	ci, err := forge.ObserveFactoryCI(context.Background(), s.Repo, "head-1", s.Cred)
	if err == nil && ci.Complete {
		t.Fatalf("a pagination cycle read as complete evidence: %+v", ci.Checks)
	}
}

// unsupportedRefused: a capability is claimed exactly when the interface that
// performs it is there. An operation a forge does not implement is refused with
// the typed error, never simulated.
func unsupportedRefused(t *testing.T, s Suite) {
	capabilities := bridge.FactoryCapabilitiesFrom(s.Forge)
	if missing, ok := capabilities.FirstMissing(bridge.FactoryRequiredOperations); ok {
		t.Fatalf("the forge is missing the required operation %q", missing)
	}
	for _, op := range bridge.FactoryForgeOperations {
		var err error
		switch op {
		case bridge.FactoryOperationDescription:
			_, err = bridge.FactoryPRDescriptionFor(s.Forge)
		case bridge.FactoryOperationRetarget:
			_, err = bridge.FactoryPRBaseFor(s.Forge)
		case bridge.FactoryOperationDeleteBranch:
			_, err = bridge.FactoryBranchDeleterFor(s.Forge)
		case bridge.FactoryOperationMerge, bridge.FactoryOperationMergeHeadGuard:
			_, err = bridge.FactoryPRMergerFor(s.Forge)
		case bridge.FactoryOperationReRunCheck:
			_, err = bridge.FactoryCheckRerunnerFor(s.Forge)
		case bridge.FactoryOperationReadCheck:
			_, err = bridge.FactoryCheckReaderFor(s.Forge)
		default:
			continue
		}
		switch {
		case capabilities.Supports(op) && err != nil:
			t.Fatalf("%q is claimed but refused: %v", op, err)
		case !capabilities.Supports(op) && err == nil:
			t.Fatalf("%q is not claimed but performed anyway", op)
		}
	}
}
