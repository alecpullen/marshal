package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"marshal/web/bridge/contract"
)

// factoryCheckRunKey names the workflow run a check's link belongs to, or "" when
// the link names none. Checks of one run are re-run by one request.
func factoryCheckRunKey(url string) string {
	if m := githubRunRe.FindStringSubmatch(url); len(m) > 1 {
		return m[1]
	}
	return ""
}

// factoryRoundChecksRunning reports whether any check observed on the round's
// head has not finished. A workflow run that is still running cannot be
// re-run, so the factory re-runs a failed check once the run has finished.
func factoryRoundChecksRunning(r FactoryRound) bool {
	if r.CI == nil || r.CI.HeadSHA != r.HeadSHA {
		return false
	}
	for _, c := range r.CI.Checks {
		if (c.SHA == "" || c.SHA == r.HeadSHA) && c.Status != "completed" {
			return true
		}
	}
	return false
}

// factoryRerunAttemptsWithoutRecord is how many consecutive re-run steps may
// end with the forge having deferred every request before the item goes back as
// it would have without a re-run.
const factoryRerunAttemptsWithoutRecord = 3

// factoryRerunDeferredOut reports whether the item's newest re-run steps were
// all deferred by the forge, so that the factory stops asking.
func factoryRerunDeferredOut(i FactoryItem) bool {
	n := 0
	for k := len(i.Effects) - 1; k >= 0; k-- {
		e := i.Effects[k]
		if e.Kind != "rerun" || e.Outcome == nil || len(e.Outcome.Reruns) > 0 {
			break
		}
		n++
	}
	return n >= factoryRerunAttemptsWithoutRecord
}

// factoryRerunInFlight reports whether a re-run the factory requested on the
// round's head has not reported yet, so the evidence in hand may still be the
// first attempt's: the forge answered after the request was made, a check on
// the head is still running, or the re-run's check still shows the report it
// replaced. The wait is bounded by the checks-wait budget like every re-run wait.
func factoryRerunInFlight(r FactoryRound, conf FactoryConfig, now time.Time) bool {
	if r.CI == nil {
		return false
	}
	running := factoryRoundChecksRunning(r)
	for _, rr := range r.Reruns {
		if rr.Skipped || rr.RequestedAt == nil {
			continue
		}
		if conf.CIWaitSeconds > 0 && now.Sub(*rr.RequestedAt) > time.Duration(conf.CIWaitSeconds)*time.Second {
			continue
		}
		if running || r.CI.ObservedAt.Before(*rr.RequestedAt) {
			return true
		}
		found := false
		for _, c := range r.CI.Checks {
			if c.Key != rr.Key {
				continue
			}
			found = true
			if c.Status != "completed" || (c.ID == rr.FailedID && !(c.CompletedAt != nil && c.CompletedAt.After(*rr.RequestedAt))) {
				return true
			}
		}
		if !found {
			return true
		}
	}
	return false
}

// factoryRoundEvaluateCI is EvaluateFactoryCI with a re-run in mind: while a
// requested re-run has not reported, a check that was skipped, cancelled or
// timed out in the first attempt is the first attempt's result and not a block,
// so the round keeps waiting (design D6).
func factoryRoundEvaluateCI(r FactoryRound, conf FactoryConfig, expected []FactoryCheckKey, acknowledged bool, now time.Time) string {
	state, _ := EvaluateFactoryCI(*r.CI, expected, acknowledged)
	if (state == "blocked" || state == "unavailable") && factoryRerunInFlight(r, conf, now) {
		return "waiting"
	}
	return state
}

func factoryRoundCIState(i FactoryItem, r FactoryRound) string {
	if r.CI == nil || len(i.Approvals) == 0 || r.CI.HeadSHA != r.HeadSHA {
		return "unavailable"
	}
	expected, acknowledged := factoryRequiredChecks(i)
	state, _ := EvaluateFactoryCI(*r.CI, expected, acknowledged)
	return state
}

// factoryRoundFailedChecks returns the failed checks on r's head: completed
// checks on the round's head whose conclusion is failure or error (design D6).
func factoryRoundFailedChecks(r FactoryRound) []FactoryCheck {
	if r.CI == nil || r.HeadSHA == "" || r.CI.HeadSHA != r.HeadSHA {
		return nil
	}
	var failed []FactoryCheck
	for _, c := range r.CI.Checks {
		if c.SHA != "" && c.SHA != r.HeadSHA {
			continue
		}
		if c.Status == "completed" && (c.Conclusion == "failure" || c.Conclusion == "error") {
			failed = append(failed, c)
		}
	}
	return failed
}

// factoryRoundUnfinishedChecks returns the checks on r's head that the forge
// ended before they gave a result: completed with cancelled, timed_out or
// startup_failure. A picture review is never one.
func factoryRoundUnfinishedChecks(r FactoryRound) []FactoryCheck {
	if r.CI == nil || r.HeadSHA == "" || r.CI.HeadSHA != r.HeadSHA {
		return nil
	}
	var unfinished []FactoryCheck
	for _, c := range r.CI.Checks {
		if c.SHA != "" && c.SHA != r.HeadSHA {
			continue
		}
		if factoryPictureCheck(c.Key) {
			continue
		}
		if c.Status == "completed" && (c.Conclusion == "cancelled" || c.Conclusion == "timed_out" || c.Conclusion == "startup_failure") {
			unfinished = append(unfinished, c)
		}
	}
	return unfinished
}

// factoryRoundRerunnableChecks is what one re-run request may ask for: the
// round's failed checks, then its unfinished ones.
func factoryRoundRerunnableChecks(r FactoryRound) []FactoryCheck {
	failed := factoryRoundFailedChecks(r)
	unfinished := factoryRoundUnfinishedChecks(r)
	out := make([]FactoryCheck, 0, len(failed)+len(unfinished))
	out = append(out, failed...)
	out = append(out, unfinished...)
	return out
}

// factoryRoundConfirmBlockedCI decides what to do about a head whose checks are
// blocked before a person is asked. wait means the item waits, for the run's
// other jobs or for a re-run already requested; step "rerun" asks the forge to
// run the unfinished checks again. Neither means the block stands: something
// other than an unfinished check blocks the head, each unfinished check was
// already re-run on it, or the forge cannot re-run.
func factoryRoundConfirmBlockedCI(i *FactoryItem, r *FactoryRound, observed FactoryObservation, now time.Time) (wait bool, step string) {
	if i == nil || r == nil || len(i.Approvals) == 0 {
		return false, ""
	}
	unfinished := factoryRoundUnfinishedChecks(*r)
	if len(unfinished) == 0 {
		return false, ""
	}
	// Evaluate a copy of the round's checks in which every unfinished check
	// passed: when that is still blocked or unavailable, something other than
	// an unfinished check blocks the head, and the item stops as it does today.
	ci := *r.CI
	checks := make([]FactoryCheck, len(ci.Checks))
	copy(checks, ci.Checks)
	for n := range checks {
		c := &checks[n]
		if c.SHA != "" && c.SHA != r.HeadSHA {
			continue
		}
		if c.Status == "completed" && (c.Conclusion == "cancelled" || c.Conclusion == "timed_out" || c.Conclusion == "startup_failure") {
			c.Conclusion = "success"
		}
	}
	ci.Checks = checks
	expected, acknowledged := factoryRequiredChecks(*i)
	if state, _ := EvaluateFactoryCI(ci, expected, acknowledged); state == "blocked" || state == "unavailable" {
		return false, ""
	}
	conf := i.Approvals[len(i.Approvals)-1].Config
	for _, c := range unfinished {
		if rr, ok := factoryRoundRerun(*r, c.Key); ok && factoryRerunPending(rr, c, conf, now) {
			i.State = "checking"
			return true, ""
		}
	}
	allRerun := true
	for _, c := range unfinished {
		if _, ok := factoryRoundRerun(*r, c.Key); !ok {
			allRerun = false
			break
		}
	}
	if allRerun {
		return false, ""
	}
	if !observed.CheckReRunnable || factoryRerunDeferredOut(*i) {
		return false, ""
	}
	if factoryRoundChecksRunning(*r) {
		i.State = "checking"
		factoryNoteChecksWait(i, *r, conf, now)
		return true, ""
	}
	return false, "rerun"
}

// factoryRoundRerun answers the re-run record for key on the round, if the
// check was already re-run on this head.
func factoryRoundRerun(r FactoryRound, key FactoryCheckKey) (FactoryCheckRerun, bool) {
	for _, rr := range r.Reruns {
		if rr.Key == key {
			return rr, true
		}
	}
	return FactoryCheckRerun{}, false
}

// factoryRoundHadFreshRun reports whether the round already asked for a fresh
// run for the check, so a failure of it is never put down to an older target
// again.
func factoryRoundHadFreshRun(r FactoryRound, key FactoryCheckKey) bool {
	for _, k := range r.FreshRuns {
		if k == key {
			return true
		}
	}
	return false
}

// factoryRoundHadFreshCommit reports whether the round's current head is one a
// fresh commit pushed for it: a completed freshrun effect on the round whose
// outcome moved the round's head. The round gets one such commit however many
// checks fail (spec R4), so a check failing for the first time on that head goes
// back to the implementer instead of asking for another.
func factoryRoundHadFreshCommit(i FactoryItem, r FactoryRound) bool {
	if r.HeadSHA == "" {
		return false
	}
	for n := len(i.Effects) - 1; n >= 0; n-- {
		e := i.Effects[n]
		if e.Kind != "freshrun" || e.Status != "completed" || e.Outcome == nil {
			continue
		}
		if e.Outcome.FreshRunPending {
			continue
		}
		if e.Outcome.HeadSHA != "" && e.Outcome.HeadSHA == r.HeadSHA {
			return true
		}
	}
	return false
}

// factoryRoundPendingFreshSince answers when the pending fresh run on the
// round's head completed, from the newest completed freshrun effect and the
// journal entry that recorded its completion. The wait ends from that time,
// so a fresh run whose head never appears does not wait forever.
func factoryRoundPendingFreshSince(i FactoryItem, r FactoryRound) (time.Time, bool) {
	if r.FreshRunFrom == "" {
		return time.Time{}, false
	}
	var effectID string
	at := time.Time{}
	for n := len(i.Effects) - 1; n >= 0; n-- {
		e := i.Effects[n]
		if e.Kind == "freshrun" && e.Status == "completed" {
			effectID, at = e.ID, e.CreatedAt
			break
		}
	}
	if effectID == "" {
		return time.Time{}, false
	}
	for n := len(i.History) - 1; n >= 0; n-- {
		ev := i.History[n]
		if ev.Kind == "effect_completed" && ev.EffectID == effectID {
			at = ev.At
			break
		}
	}
	return at, true
}

// factoryRoundFlakyRecorded reports whether the round already records key as
// flaky: a re-run passed and cleared it.
func factoryRoundFlakyRecorded(r FactoryRound, key FactoryCheckKey) bool {
	for _, f := range r.Flaky {
		if f.Key == key {
			return true
		}
	}
	return false
}

// factoryRoundCheckPassed reports whether the round's evidence now shows key
// passed on the round's head.
func factoryRoundCheckPassed(r FactoryRound, key FactoryCheckKey) bool {
	if r.CI == nil || r.CI.HeadSHA != r.HeadSHA {
		return false
	}
	passed := false
	for _, c := range r.CI.Checks {
		if c.Key == key {
			passed = c.Status == "completed" && c.Conclusion == "success"
		}
	}
	return passed
}

// factoryRoundHeadsMoved journals a head the factory moved its round and its
// delivery pull request onto: the merge of a target an update made, and the
// merge a fresh run pushed (design D6, fresh-ci-run).
//
//   - The target the merge is the commit the round now stands on and the base
//     the delivery pull request records: pushing the merge makes the forge
//     report that commit, exactly as it does after a conflict repair, so the
//     next observation reads the factory's own base move
//     (factoryRoundMovedOffBase). The item's planned base is not moved, which
//     is what marks the round as moved off it.
//   - The checks of the old head ran against the old target: the item waits
//     for the forge to report on this one, so the evidence, the re-runs and the
//     target wait of the old head go.
//   - The project's check ran on the merged tree before it was pushed, so the
//     round says so exactly as it does after a publish (design C4, decision
//     6), and the review the round had describes the item's own patches still
//     when the merge left them as they were (as a restack's carried review
//     does, spec §4.3).
func factoryRoundHeadsMoved(i *FactoryItem, outcome FactoryOutcome, now time.Time, effectID, message string) {
	if len(i.PRs) > 0 {
		i.PRs[len(i.PRs)-1].HeadSHA = outcome.HeadSHA
		i.PRs[len(i.PRs)-1].BaseSHA = outcome.BaseSHA
	}
	if len(i.Rounds) > 0 {
		r := &i.Rounds[len(i.Rounds)-1]
		before := *r
		r.BaseSHA = outcome.BaseSHA
		r.HeadSHA = outcome.HeadSHA
		r.TreeSHA = outcome.TreeSHA
		r.CI = nil
		r.Reruns = nil
		r.TargetWait = nil
		r.CarriedReviewFrom = ""
		r.PlanEvidence = nil
		r.ReviewSkip = nil
		factoryRoundSetPlanEvidence(r, outcome.HeadSHA, outcome.PlanEvidence)
		// A pending fresh run's head has now moved to this one: its memory of
		// the checks that had the fresh run stays with the round (spec N7).
		r.FreshRunFrom = ""
		factoryRoundPrePushPassed(i, now, effectID, outcome)
		if outcome.Report != nil && outcome.Report.HeadSHA != "" {
			factoryRoundCarryReview(*i, r, before)
		}
		if !factoryRoundAcceptanceApplies(*i, *r) {
			r.Acceptance = nil
		}
	}
	i.State = "checking"
	i.History = append(i.History, FactoryEvent{At: now, Kind: factoryEventChecksStarted, Message: message})
}

// factoryRoundAdoptCI copies freshly observed CI evidence onto the round and
// records a re-run that passed as flaky, with the failed run's link (design D6).
func factoryRoundAdoptCI(r *FactoryRound, ci *FactoryCI) {
	if ci == nil || r.HeadSHA == "" || ci.HeadSHA != r.HeadSHA {
		return
	}
	c := factoryCopy(*ci)
	r.CI = &c
	for _, rr := range r.Reruns {
		if rr.Skipped || factoryRoundFlakyRecorded(*r, rr.Key) {
			continue
		}
		if factoryRoundCheckPassed(*r, rr.Key) {
			r.Flaky = append(r.Flaky, FactoryFlakyCheck{Key: rr.Key, FailedURL: rr.FailedURL})
		}
	}
}

// factoryRoundTargetWait answers the newest round's wait on the target branch,
// when the item is waiting on a failure the target branch's head shares (design
// D6).
func factoryRoundTargetWait(i FactoryItem) (FactoryTargetWait, bool) {
	if len(i.Rounds) == 0 {
		return FactoryTargetWait{}, false
	}
	w := i.Rounds[len(i.Rounds)-1].TargetWait
	if w == nil {
		return FactoryTargetWait{}, false
	}
	return *w, true
}

// factoryRoundClearTargetWait clears the target wait on r, journalling why when
// the wait was set (design D6).
func factoryRoundClearTargetWait(i *FactoryItem, r *FactoryRound, now time.Time, why string) {
	if r == nil || r.TargetWait == nil {
		return
	}
	r.TargetWait = nil
	if i != nil {
		i.History = append(i.History, FactoryEvent{At: now, Kind: "ci_target_cleared", Message: why})
	}
}

// factorySharedFailedChecks answers the failed checks on the round's head that
// the target branch's head also failed.
func factorySharedFailedChecks(failed []FactoryCheck, target []FactoryCheckKey) []FactoryCheckKey {
	shared := make([]FactoryCheckKey, 0, len(failed))
	for _, c := range failed {
		for _, key := range target {
			if c.Key == key {
				shared = append(shared, key)
				break
			}
		}
	}
	return shared
}

// factoryRoundFailedCheckNames names the checks a target wait holds, for the
// journal entry that records it.
func factoryRoundFailedCheckNames(keys []FactoryCheckKey) string {
	names := make([]string, 0, len(keys))
	for _, k := range keys {
		names = append(names, k.Name)
	}
	return strings.Join(names, ", ")
}

// factoryRerunPending reports whether the failed check c is still the report
// the factory re-ran, so the item waits for the re-run's own result rather than
// sending itself back. A forge that re-runs a check in place keeps its id, so a
// completed failure the forge finished after the re-run was requested is that
// re-run's own result, not the report it replaced; and a wait that outlives the
// checks-wait budget ends too, so an item can never wait on a re-run forever
// (design D6).
func factoryRerunPending(rr FactoryCheckRerun, c FactoryCheck, conf FactoryConfig, now time.Time) bool {
	if rr.Skipped || rr.FailedID != c.ID {
		return false
	}
	if rr.RequestedAt == nil {
		// A re-run journalled before RequestedAt existed cannot be timed: its
		// wait ends and the item goes back as today, rather than waiting forever
		// on a same-id forge.
		return false
	}
	if c.CompletedAt != nil && c.CompletedAt.After(*rr.RequestedAt) {
		return false
	}
	if conf.CIWaitSeconds > 0 && now.Sub(*rr.RequestedAt) > time.Duration(conf.CIWaitSeconds)*time.Second {
		return false
	}
	return true
}

// factoryConfirmStepUnavailable is step's answer when the failed checks owe
// confirmation but this pass cannot perform it: the forge offers no re-run or
// fresh run, the request was deferred, or the fresh run cannot be asked for.
// It is never read as "no confirmation is owed": a caller that takes a
// shortcut only when confirmation is not owed skips the shortcut instead.
const factoryConfirmStepUnavailable = "unavailable"

// factoryRoundConfirmFailedCI decides what to do about the failed checks on the
// round's head before the item is sent back for them (design D6). wait means the
// item waits for a re-run's, a fresh run's or the base branch's result; step is
// the confirmation step the pass derives — "rerun" for a check whose run is on
// the branch the item's pull request merges into as it is now, and "freshrun"
// for one whose run merged an older base, which is never re-run in place
// (design D6, fresh-ci-run). factoryConfirmStepUnavailable means confirmation
// is owed but cannot be performed now, which is not the same as owing none;
// neither means the item is sent back as before.
//
// The head of that branch the factory read is recorded on the round, so the
// repair this pass opens, and the round it costs, can say whether the failing
// checks ran against the branch as it is now (factoryRoundChecksStale).
func factoryRoundConfirmFailedCI(i *FactoryItem, r *FactoryRound, observed FactoryObservation, now time.Time) (wait bool, step string) {
	failed := factoryRoundFailedChecks(*r)
	if len(failed) == 0 {
		factoryRoundClearTargetWait(i, r, now, "the round's checks no longer fail; the wait on the target ends")
		return false, ""
	}
	// A failed picture review is not a forge's run: its RunBase is empty, which
	// would otherwise ask for a fresh run and push a merge for nothing. Keep
	// only the forge's failures for the confirmation logic below, so a round
	// that fails both a picture review and a forge check still gets the target
	// wait, re-run and fresh-run handling the forge check is owed. When only
	// the picture review failed, clear the target wait as the empty case does
	// and let the repair go back on it.
	forgeFailed := make([]FactoryCheck, 0, len(failed))
	for _, c := range failed {
		if !factoryPictureCheck(c.Key) {
			forgeFailed = append(forgeFailed, c)
		}
	}
	if len(forgeFailed) == 0 {
		factoryRoundClearTargetWait(i, r, now, "the round's picture review failed; the wait on the target ends")
		return false, ""
	}
	failed = forgeFailed
	// A fresh run the forge accepted whose new head has not appeared yet: the
	// item waits for the head that request makes and derives nothing for the
	// head the run started from while the wait lasts. When the head has not
	// moved for the item's checks-wait time after the effect completed, the
	// wait ends and the failure goes on as one that had its fresh run (spec N6,
	// N7).
	if r.FreshRunFrom != "" && r.FreshRunFrom == r.HeadSHA {
		conf := i.Approvals[len(i.Approvals)-1].Config
		since, ok := factoryRoundPendingFreshSince(*i, *r)
		if !ok || conf.CIWaitSeconds <= 0 || now.Sub(since) < time.Duration(conf.CIWaitSeconds)*time.Second {
			i.State = "checking"
			return true, ""
		}
		r.FreshRunFrom = ""
	}
	if observed.TargetCheckHead != "" {
		r.TargetHead = observed.TargetCheckHead
	}
	// A failure the branch's current head also has, in the same check, is that
	// branch's: the item waits on it, as it waits on a need, and starts no
	// round (design D6).
	shared := factorySharedFailedChecks(failed, observed.TargetFailed)
	if len(shared) == len(failed) {
		if r.TargetWait == nil {
			r.TargetWait = &FactoryTargetWait{Checks: shared, TargetHead: observed.TargetCheckHead, Since: now}
			failedOn, waitsOn := "the target branch's head", "the target"
			if factoryPRBase(*i) != factoryTargetBranch(*i) {
				failedOn, waitsOn = "the head of the branch it builds on", "the branch it builds on"
			}
			i.History = append(i.History, FactoryEvent{At: now, Kind: "ci_target_wait", Message: fmt.Sprintf("the failed check %s also fails on %s %s; the item waits on %s", factoryRoundFailedCheckNames(shared), failedOn, factorySeedShortSHA(observed.TargetCheckHead), waitsOn)})
		} else {
			r.TargetWait.Checks = shared
			if observed.TargetCheckHead != "" {
				r.TargetWait.TargetHead = observed.TargetCheckHead
			}
		}
		i.State = "checking"
		return true, ""
	}
	if r.TargetWait != nil {
		if !observed.TargetChecked {
			// This pass carries no answer about the target — a status
			// derivation, or a caller with no observation — so the wait stands.
			i.State = "checking"
			return true, ""
		}
		factoryRoundClearTargetWait(i, r, now, "the target branch's head no longer fails the check, or the forge could not say; the item carries on")
	}
	// The same report the factory re-ran is still showing: the re-run is
	// pending, so the item waits for its result. A newer report that fails is
	// the check that was itself a re-run, which is never re-run again.
	conf := i.Approvals[len(i.Approvals)-1].Config
	for _, c := range failed {
		if rr, ok := factoryRoundRerun(*r, c.Key); ok && factoryRerunPending(rr, c, conf, now) {
			i.State = "checking"
			return true, ""
		}
	}
	var need []FactoryCheck
	for _, c := range failed {
		if _, ok := factoryRoundRerun(*r, c.Key); ok {
			continue
		}
		if factoryRoundFlakyRecorded(*r, c.Key) {
			continue
		}
		need = append(need, c)
	}
	if len(need) == 0 {
		factoryNoteFreshRunFailed(i, *r, now)
		return false, ""
	}
	// A failed check whose run merged with a target that is no longer the
	// target branch's head is never re-run in place: the re-run would test that
	// old merge again. D6's confirmation asks for a fresh run instead (design
	// D6, fresh-ci-run), and a forge that cannot say what the run merged
	// with is treated the same.
	fresh := false
	for _, c := range need {
		if factoryRoundHadFreshRun(*r, c.Key) {
			// The same check failed again after its fresh run: the failure is
			// the work's own, however far the target has moved since (spec N1).
			continue
		}
		if factoryCheckStale(c, observed.TargetCheckHead) {
			fresh = true
			break
		}
	}
	if fresh {
		if !observed.CheckFreshRunnable {
			if observed.CheckFreshCommit && factoryRepairLeftTree(*i) && !factoryRoundHadFreshCommit(*i, *r) {
				return false, "freshrun"
			}
			return false, factoryConfirmStepUnavailable
		}
		if factoryRoundChecksRunning(*r) {
			i.State = "checking"
			factoryNoteChecksWait(i, *r, conf, now)
			return true, ""
		}
		if factoryRerunDeferredOut(*i) {
			return false, factoryConfirmStepUnavailable
		}
		return false, "freshrun"
	}
	if !observed.CheckReRunnable {
		factoryNoteFreshRunFailed(i, *r, now)
		return false, factoryConfirmStepUnavailable
	}
	// The forge refuses to re-run a workflow that is still running, so the
	// failed check is re-run once the run's other jobs have finished. A forge
	// that deferred the last few requests anyway is not asked again.
	if factoryRoundChecksRunning(*r) {
		i.State = "checking"
		factoryNoteChecksWait(i, *r, conf, now)
		return true, ""
	}
	if factoryRerunDeferredOut(*i) {
		return false, factoryConfirmStepUnavailable
	}
	return false, "rerun"
}

// factoryCheckStale reports whether the failed check c ran against an older
// base than the head of the branch the item's pull request merges into, which
// the factory read as target (design D6, fresh-ci-run). A check whose run
// merged with that branch as it is now is not stale; one whose base the forge
// could not say, or a base head the factory could not read, is treated as
// stale, because nothing says the run tested the branch it has now.
func factoryCheckStale(c FactoryCheck, target string) bool {
	return c.RunBase == "" || target == "" || c.RunBase != target
}

// factoryRoundChecksStale reports whether every failed check on the round ran
// against an older target than the one the factory read when it confirmed them
// (design D6, fresh-ci-run). A round whose checks the forge could not place,
// or whose target head was never read, is not known to be stale, so the round
// costs its allowance as it always did.
//
// The unknown base differs from factoryCheckStale on purpose: there, nothing
// says the run tested the target it has now, so D6's confirmation asks for a
// fresh run (a fresh run is "skipped" when the forge cannot ask for one, and
// the item goes back as it always did). Here, decision 4 costs no allowance
// only for a round whose checks "ran against an older target": an unknown
// base does not say that, so a forge that cannot place a run leaves the round
// costing its allowance and the item repair as it always did.
func factoryRoundChecksStale(r FactoryRound) bool {
	if r.TargetHead == "" {
		return false
	}
	failed := factoryRoundFailedChecks(r)
	if len(failed) == 0 {
		return false
	}
	for _, c := range failed {
		if factoryRoundHadFreshRun(r, c.Key) {
			// A check that failed again after its fresh run is the work's own
			// failure: the repair is a ci repair, spends the allowance and is
			// worded as one (spec N3).
			return false
		}
		if c.RunBase == "" || c.RunBase == r.TargetHead {
			return false
		}
	}
	return true
}

// factoryNoteFreshRunFailed journals that a check failed again after a fresh
// run on the round's head, once for each head, so the person sees why the item
// is being repaired rather than merged again.
func factoryNoteFreshRunFailed(i *FactoryItem, r FactoryRound, now time.Time) {
	if i == nil {
		return
	}
	// Once for each head: a new head begins a checks_started entry, so an entry
	// since then already names this head.
	for n := len(i.History) - 1; n >= 0; n-- {
		ev := i.History[n]
		if ev.Kind == "ci_fresh_failed" {
			return
		}
		if ev.Kind == factoryEventChecksStarted {
			break
		}
	}
	var names []string
	for _, c := range factoryRoundFailedChecks(r) {
		if factoryRoundHadFreshRun(r, c.Key) {
			names = append(names, c.Key.Name)
		}
	}
	if len(names) == 0 {
		return
	}
	i.History = append(i.History, FactoryEvent{At: now, Kind: "ci_fresh_failed",
		Message: fmt.Sprintf("the check %s failed again after a fresh run on %s; it is repaired", strings.Join(names, ", "), factorySeedShortSHA(r.TargetHead))})
}
func factoryAllowance(i FactoryItem) int {
	n := 0
	for _, g := range i.Grants {
		n += g.AdditionalRounds
	}
	return n
}

// factoryRoundSpends reports whether a round with these causes spends the
// approval's allowance: the repairs do — first, ci, review, continuation — and a
// round whose only causes are a merge, a question or a resume is free, so main
// moving costs the person nothing. A round with no causes at all is one
// journalled before rounds recorded them, and it counts as it always did (design
// D1).
func factoryRoundSpends(causes []string) bool {
	if len(causes) == 0 {
		return true
	}
	for _, c := range causes {
		switch c {
		case contract.FactoryRoundCauseFirst, contract.FactoryRoundCauseCI,
			contract.FactoryRoundCauseReview, contract.FactoryRoundCauseContinuation:
			return true
		}
	}
	return false
}

// factoryRepairRounds counts the rounds of the item's journal that spend its
// allowance: the repairs, and every round journalled before rounds recorded
// their causes (design D1).
func factoryRepairRounds(i FactoryItem) int {
	n := 0
	for _, r := range i.Rounds {
		if factoryRoundSpends(r.Causes) {
			n++
		}
	}
	return n
}

// factoryRetryRoundsNeeded is how many rounds a retry of the item has to buy for
// it to derive the step its stop interrupted. A round-stopping decision is only
// cleared by a grant that extends the allowance after the newest finished round,
// so the simulated grant is the difference between the repairs spent and the
// repairs allowed, counting the one the retry runs — never the raw number of
// rounds the journal holds, which merges, questions and resumes pad without
// spending anything (design D1).
func factoryRetryRoundsNeeded(i FactoryItem) int {
	need := factoryRepairRounds(i) + 1 - factoryAllowance(i)
	if need < 1 {
		need = 1
	}
	return need
}

// factoryRoundOpensRepair reports whether the implement round the pass would
// open is a new repair that spends one more of the approval's rounds. A turn
// that runs in a round the journal already holds spends nothing more — the
// round was counted when it opened (design D2) — and nor does a round whose only
// causes are a merge, a question or a resume (design D1).
func factoryRoundOpensRepair(i FactoryItem, round, at int) bool {
	for _, r := range i.Rounds {
		if r.Number == round {
			return false
		}
	}
	return factoryRoundSpends(factoryRoundCauseNames(i, round, at))
}

// factoryRoundOpensConflict reports whether the implement round the pass would
// open is a new round with the conflict cause — a merge of the target or of a
// need. The merge cap counts these, whether the merge runs alone or rides with
// a repair (design D1, D3).
func factoryRoundOpensConflict(i FactoryItem, round, at int) bool {
	for _, r := range i.Rounds {
		if r.Number == round {
			return false
		}
	}
	return factoryCauseNamed(factoryRoundCauseNames(i, round, at), contract.FactoryRoundCauseConflict)
}

// factoryRoundNumbered is the round numbered round, and whether the journal
// holds it.
func factoryRoundNumbered(i FactoryItem, round int) (FactoryRound, bool) {
	for _, r := range i.Rounds {
		if r.Number == round {
			return r, true
		}
	}
	return FactoryRound{}, false
}

// factoryEffectIDAt is the id of the effect at position at, or empty when no
// effect is journalled there yet.
func factoryEffectIDAt(i FactoryItem, at int) string {
	if at >= 0 && at < len(i.Effects) {
		return i.Effects[at].ID
	}
	return ""
}

// factoryRemainingMessage renders a hand-back's remaining list for the journal
// and for the decision a person reads: one line, each item as the turn worded
// it, so neither has to parse prose to find the work that is left. An empty
// list says so rather than leaving a blank message behind.
func factoryRemainingMessage(remaining []string) string {
	if len(remaining) == 0 {
		return "nothing named as remaining"
	}
	return strings.Join(remaining, "; ")
}

// factoryHandBackLatest reports whether the item's newest round handed part of
// the plan back, which is the work the round being derived would continue.
func factoryHandBackLatest(i FactoryItem) bool {
	if len(i.Rounds) == 0 {
		return false
	}
	impl := i.Rounds[len(i.Rounds)-1].Implementation
	return impl != nil && impl.Outcome == "partial"
}

// factoryStateContinues reports whether an item in this state is still being
// advanced by the factory. A stopping item's stop owns it, and a stopped,
// closed or discarded one is no longer worked at all: none of them is
// continuing a hand-back, however much of the plan its last finished round
// left.
func factoryStateContinues(state string) bool {
	switch state {
	case "stopping", "stopped", "closed", "discarded":
		return false
	}
	return true
}

// factoryContinuing is how many pieces of plan work the item is working
// through, and whether the item is continuing a hand-back at all.
//
// The count follows the continuation rather than the newest round: the round a
// continuation runs is appended the moment its effect is derived, so a status
// that read only the newest round said nothing while the work was in fact
// continuing, and kept saying it after the continuation had stopped. So the
// walk goes back from the newest round to the hand-back the continuation works
// through, and stops at a round that finished the plan or was reviewed — that
// round ended the continuation, and what it left is the plan's, not a list of
// what is left.
//
// An item the factory no longer advances is continuing nothing and says
// nothing. A decision covers the item stopped for a person, but not one a
// person stopped: that leaves no decision behind, clears the one it had, and
// keeps every round — so the state is what says the work has ended.
func factoryContinuing(i FactoryItem) (int, bool) {
	if i.Decision != nil || !factoryStateContinues(i.State) {
		return 0, false
	}
	for n := len(i.Rounds) - 1; n >= 0; n-- {
		r := i.Rounds[n]
		if r.Review != nil {
			return 0, false
		}
		if r.Implementation == nil {
			continue
		}
		if r.Implementation.Outcome != "partial" {
			return 0, false
		}
		return len(r.Implementation.Remaining), true
	}
	return 0, false
}

// factoryRoundBefore is the round numbered one less than n, and whether the item
// has it.
func factoryRoundBefore(i FactoryItem, n int) (FactoryRound, bool) {
	if n <= 1 {
		return FactoryRound{}, false
	}
	for _, r := range i.Rounds {
		if r.Number == n-1 {
			return r, true
		}
	}
	return FactoryRound{}, false
}

// factoryNormalizeRemainingItem is one remaining item as a comparison reads it:
// case folded and inner whitespace collapsed, so the same work worded the same
// way twice is recognised as the same work.
func factoryNormalizeRemainingItem(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(s)), " ")
}

// factorySameRemaining reports whether two hand-backs named the same remaining
// work, item by item, after normalising case and whitespace.
func factorySameRemaining(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for n := range a {
		if factoryNormalizeRemainingItem(a[n]) != factoryNormalizeRemainingItem(b[n]) {
			return false
		}
	}
	return true
}

// factoryPreviousHandBack is the report of the round before n, when that round
// handed work back too: the previous turn of this same run of continuations, and
// the list a repeat is measured against.
func factoryPreviousHandBack(i FactoryItem, n int) (FactoryReport, bool) {
	prev, ok := factoryRoundBefore(i, n)
	if !ok || prev.Implementation == nil || prev.Implementation.Outcome != "partial" {
		return FactoryReport{}, false
	}
	return *prev.Implementation, true
}

// factoryHandBackWithoutProgress reports whether the turn that just handed back
// left the checkout exactly as it found it: the head its round started from, and
// — when the journal recorded a tree — the same tree. A turn that committed
// nothing has nothing to continue from, so the item stops rather than spending
// another round on the same state.
func factoryHandBackWithoutProgress(prev FactoryRound, e FactoryEffect, outcome FactoryOutcome) bool {
	startHead := prev.HeadSHA
	if startHead == "" {
		startHead = e.ExpectedHead
	}
	if startHead == "" || outcome.HeadSHA == "" || outcome.HeadSHA != startHead {
		return false
	}
	// The same commit carries the same tree, so a recorded tree is a second
	// witness rather than the only evidence.
	if prev.TreeSHA != "" && outcome.TreeSHA != "" && outcome.TreeSHA != prev.TreeSHA {
		return false
	}
	return true
}

// factoryWorker answers the newest worker of one role that the item can still
// drive. A worker whose checkout has been retired is skipped: its agent record
// is gone and its tree with it, so a step that resumes it would find nothing —
// a run that starts again after a retirement spawns a fresh worker from the
// published head instead (factory_retire.go).
func factoryWorker(i FactoryItem, role string) *FactoryWorker {
	for n := len(i.Workers) - 1; n >= 0; n-- {
		if i.Workers[n].Role != role || factoryWorkerRetired(i, i.Workers[n].AgentID) {
			continue
		}
		w := i.Workers[n]
		return &w
	}
	return nil
}

// factoryReviewerStandsAt reports whether the item's newest reviewer worker's
// checkout stands on head: the head its spawn effect recorded.
func factoryReviewerStandsAt(i FactoryItem, w *FactoryWorker, head string) bool {
	if w == nil || w.SpawnEffectID == "" || head == "" {
		return true
	}
	for n := len(i.Effects) - 1; n >= 0; n-- {
		e := i.Effects[n]
		if e.ID != w.SpawnEffectID {
			continue
		}
		return e.ExpectedHead == "" || e.ExpectedHead == head
	}
	return true
}

func factoryApprovalConfigForRevision(i FactoryItem, rev uint64) (FactoryConfig, bool) {
	if len(i.Approvals) < 2 {
		return FactoryConfig{}, false
	}
	if rev > 0 {
		for _, a := range i.Approvals {
			if a.Revision == rev {
				return a.Config, true
			}
		}
	}
	return i.Approvals[len(i.Approvals)-2].Config, true
}

// factoryImplementerRouteChanged reports whether the implementer the item would
// continue was started under a route, native setting or workspace the latest
// approval no longer carries.
//
// The comparison is against the approval the implementer worker started under,
// so a worker that has outlived several route-only revisions is judged against
// its own, not only against the revision just before the latest. An item with
// no recorded implementer is judged against the previous revision, which is
// the comparison a retry's route change has always made.
func factoryImplementerRouteChanged(i FactoryItem) bool {
	if len(i.Approvals) < 2 {
		return false
	}
	a := i.Approvals[len(i.Approvals)-1].Config
	b := i.Approvals[len(i.Approvals)-2].Config
	if w := factoryWorker(i, "implementer"); w != nil && w.ApprovalRevision > 0 {
		if conf, ok := factoryApprovalConfigForRevision(i, w.ApprovalRevision); ok {
			b = conf
		}
	}
	return !bytes.Equal(a.ImplementerRouting, b.ImplementerRouting) || a.Native != b.Native || a.Workspace != b.Workspace
}

// factoryParkedOnAnOldRoute reports whether the item's implementer is parked and
// was started under an approval whose implementer route the latest one changed.
// A step's own revision cannot say so: a turn or a resume prepared after the
// change carries the new revision, while the worker it runs on keeps the model
// it was started with.
func factoryParkedOnAnOldRoute(i FactoryItem) bool {
	if len(i.Approvals) == 0 {
		return false
	}
	w := factoryWorker(i, "implementer")
	return w != nil && w.Parked && w.ApprovalRevision > 0 &&
		w.ApprovalRevision != i.Approvals[len(i.Approvals)-1].Revision && factoryImplementerRouteChanged(i)
}

func factoryReviewerRouteChanged(i FactoryItem, rev uint64) bool {
	b, ok := factoryApprovalConfigForRevision(i, rev)
	if !ok {
		return false
	}
	latest := i.Approvals[len(i.Approvals)-1]
	a := latest.Config
	oldRoute := factoryReviewerRouteFor(i, rev, 0, b)
	newRoute := factoryReviewerRouteFor(i, latest.Revision, 0, a)
	return !bytes.Equal(oldRoute, newRoute) ||
		!bytes.Equal(a.ReviewerRouting, b.ReviewerRouting) ||
		!bytes.Equal(a.FollowUpReviewerRouting, b.FollowUpReviewerRouting) ||
		a.Native != b.Native ||
		a.Workspace != b.Workspace
}
func factoryLastEffect(i FactoryItem) *FactoryEffect {
	if len(i.Effects) == 0 {
		return nil
	}
	return &i.Effects[len(i.Effects)-1]
}

// factoryReadyStep is the set_ready that last made the item ready: the last
// effect that is not a set_draft without a successful outcome. It is nil when
// that effect is not a set_ready.
func factoryReadyStep(i FactoryItem) *FactoryEffect {
	for n := len(i.Effects) - 1; n >= 0; n-- {
		e := &i.Effects[n]
		if e.Kind == "set_draft" && (e.Outcome == nil || !e.Outcome.Confirmed || e.Outcome.Error != "") {
			continue
		}
		if e.Kind != "set_ready" {
			return nil
		}
		return e
	}
	return nil
}

// factoryLaneEffects are the effect kinds that hold a lane while they are in
// flight: a spawn or a resume is bringing a worker up, and the lane belongs to
// the item from the moment the effect is prepared until it settles.
var factoryLaneEffects = map[string]bool{"spawn": true, "resume": true}

// factoryLaneStatuses are the effect statuses that mean "still in flight". A
// prepared spawn or resume holds its lane from the moment it is prepared: the
// item is about to start, and the lane is what it is waiting for when none is
// free.
var factoryLaneStatuses = map[string]bool{"prepared": true, "dispatched": true, "uncertain": true}

// factoryHoldsLane reports whether one item holds a lane: any worker of its
// own that is not parked, or a spawn or resume of its own that is prepared,
// dispatched or uncertain (spec §3.1). An item waiting for CI, at ready, or
// waiting on the person holds none.
//
// It is derived from the item every time it is asked, and nothing about lanes
// is journalled, so the count can never drift from the workers it describes.
func factoryHoldsLane(i FactoryItem) bool {
	for _, w := range i.Workers {
		if !w.Parked {
			return true
		}
	}
	if e := factoryLastEffect(i); e != nil && factoryLaneEffects[e.Kind] && factoryLaneStatuses[e.Status] {
		return true
	}
	return false
}

// factoryLanesHeld counts the lanes the given items hold between them.
func factoryLanesHeld(items []FactoryItem) int {
	n := 0
	for _, i := range items {
		if factoryHoldsLane(i) {
			n++
		}
	}
	return n
}
func factoryDecision(i *FactoryItem, kind, reason string, now time.Time) {
	if factoryHeld(*i) {
		// A hold leaves the factory as it was: an effect it leaves uncertain
		// stays recorded and raises no decision while the item is held.
		return
	}
	i.State = "needs_input"
	i.Decision = &FactoryDecision{ID: fmt.Sprintf("decision-%s-%d", i.ID, len(i.History)+len(i.Effects)+1), Kind: kind, Reason: reason, CreatedAt: now}
	i.History = append(i.History, FactoryEvent{At: now, Kind: kind, Message: reason})
}

// factoryCIBlockedDecision reports whether the decision is the one the factory
// raised when EvaluateFactoryCI found the round's required checks blocked: a
// check that was cancelled, skipped or timed out, or one that needs approval
// on the forge. It is the one ci_unavailable reason about the checks rather
// than about reading them, so a later healthy read clears it.
func factoryCIBlockedDecision(d *FactoryDecision) bool {
	return d != nil && d.Kind == "ci_unavailable" && d.Reason == factoryChecksBlockedReason
}

// factoryApplyAnswer applies a person's answer to the item's open question.
func factoryApplyAnswer(i *FactoryItem, c FactoryCommand, p *factoryPrincipal, now time.Time) error {
	if i.Decision != nil && i.Decision.WorkerRequest != nil {
		// A decision raised for a worker's mid-turn question is answered
		// through the host before the journal write, on the controller's own
		// command path (answerWorkerQuestion). This apply only admits the
		// probe, so the item's status still offers the answer command.
		if i.Decision.Kind != "question" {
			return fmt.Errorf("%w: the decision is a %s decision, and only a question takes an answer", ErrFactoryConflict, i.Decision.Kind)
		}
		if i.Decision.ID != c.DecisionID {
			return fmt.Errorf("%w: the decision you answered was already answered", ErrFactoryConflict)
		}
		if strings.TrimSpace(c.Answer) == "" {
			return fmt.Errorf("%w: an answer needs text", ErrFactoryConflict)
		}
		return nil
	}
	return factoryAnswerQuestion(i, c.DecisionID, c.Answer, factoryAnswerKind, p, now, c.RequestID)
}

// factoryAnswerQuestion applies one answer to the question the item is parked
// on, whichever side gave it: a person's typed or tapped answer, and the
// factory's own policy taking the recommendation the worker offered.
//
// It is the one body both paths run, so an answer is answered exactly alike
// however it was reached: the decision must still be the one named, it must be
// a question whose report is in the journal, and the answer resolves it into a
// repairing item with a journal entry naming the effect that asked. The kind
// the entry carries is the only difference — `answer` for a person and
// `answer_by_policy` for the factory — so a reader can tell the two apart while
// the step the answer unblocks is shown both the same way.
func factoryAnswerQuestion(i *FactoryItem, decisionID, answer, kind string, p *factoryPrincipal, now time.Time, requestID ...string) error {
	if i.Decision == nil {
		return fmt.Errorf("%w: the decision was already answered; the item is %s and asks nothing now", ErrFactoryConflict, i.State)
	}
	if i.Decision.ID != decisionID {
		return fmt.Errorf("%w: the decision you answered was already answered; the item now asks a %s decision", ErrFactoryConflict, i.Decision.Kind)
	}
	if i.Decision.Kind == factoryDisputeKind {
		if strings.TrimSpace(answer) == "" {
			return fmt.Errorf("%w: an answer needs text", ErrFactoryConflict)
		}
		reqID := ""
		if len(requestID) > 0 {
			reqID = requestID[0]
		}
		return factoryApplyDispute(i, decisionID, answer, kind, p, now, reqID)
	}
	if i.Decision.Kind == factoryUnreportableKind {
		reqID := ""
		if len(requestID) > 0 {
			reqID = requestID[0]
		}
		return factoryApplyUnreportableChecks(i, decisionID, answer, kind, p, now, reqID)
	}
	if i.Decision.Kind != "question" {
		return fmt.Errorf("%w: the decision is a %s decision, and only a question takes an answer", ErrFactoryConflict, i.Decision.Kind)
	}
	if strings.TrimSpace(answer) == "" {
		return fmt.Errorf("%w: an answer needs text", ErrFactoryConflict)
	}
	if len(i.Effects) == 0 || i.Decision.EffectID == "" {
		return fmt.Errorf("%w: the decision names no step that asked the question", ErrFactoryConflict)
	}
	// The question is the effect the decision names, which need not be the
	// newest one: an item waiting for the person parks its worker, and that
	// park is journalled after the report the question came from (spec §3.3).
	var e *FactoryEffect
	for n := len(i.Effects) - 1; n >= 0; n-- {
		if i.Effects[n].ID == i.Decision.EffectID {
			e = &i.Effects[n]
			break
		}
	}
	if e == nil || e.Status != "completed" || e.Outcome == nil || e.Outcome.Report == nil || e.Outcome.Report.Outcome != "needs_input" {
		return fmt.Errorf("%w: the worker's report that asked the question cannot be found in the journal", ErrFactoryConflict)
	}
	// The answer's own event carries the attribution and names the decision it
	// resolved: a nil principal writes the entry unchanged. The event names the
	// effect that asked, so the prompt of the step the answer unblocks can carry
	// the question and this answer (factoryAnsweredQuestionSection).
	answered := p.event(kind, answer, decisionID, now)
	answered.EffectID = e.ID
	i.History = append(i.History, answered)
	i.Decision = nil
	i.State = "repairing"
	return nil
}

// factoryAnswerKind is the journal entry a person's answer writes, and the one
// the step the answer unblocks is shown (factoryAnsweredQuestionSection).
const factoryAnswerKind = "answer"

// factoryAnswerPolicyKind is the journal entry the factory's own policy writes
// when it answers a worker's question with the worker's in-scope
// recommendation. It is a distinct kind so a reader can tell what the factory
// decided itself from what a person decided, while the step it unblocks is
// shown both the same way.
const factoryAnswerPolicyKind = "answer_by_policy"

// factoryQuestionDecision parks the item on a worker's needs_input report. The
// decision carries the worker's question and, apart from it, the worker's own
// reason for asking, so the person reads both. A journal written before this
// kept the question in Reason and left Question empty; readers fall back to
// Reason when Question is empty. The history event keeps both texts.
func factoryQuestionDecision(i *FactoryItem, question, reason string, now time.Time) {
	factoryDecision(i, "question", reason, now)
	i.Decision.Question = question
	msg := question
	if strings.TrimSpace(reason) != "" {
		msg = question + "\n\n" + reason
	}
	i.History[len(i.History)-1].Message = msg
}

// factoryChecksStarted records that the item now waits on the forge's checks,
// and puts it where that wait is read.
//
// It is written where the wait begins anywhere other than a publish: the
// timeline derives a checks span from a publish completion on its own
// (factoryTimelineChecks), so an entry here would only say a second time what
// the journal already told. Every other way into checking that leaves nothing
// of the item's own running — a restack that pushed the rebased head itself, a
// decision the person cleared back into the item's own work, a head adopted from
// the pull request — has no such anchor, and without this entry a timeline could
// not say when the item started waiting on checks.
func factoryChecksStarted(i *FactoryItem, now time.Time, why string) {
	i.State = "checking"
	i.History = append(i.History, FactoryEvent{At: now, Kind: factoryEventChecksStarted, Message: why})
}

func factoryNext(i *FactoryItem, kind, role string, round int, now time.Time) *FactoryEffect {
	return factoryNextBased(i, kind, role, round, "", now)
}

// factoryResumeTo is the step an item waiting for the person resumes into: the
// effect kind AdvanceFactory derives for it with the decision cleared, or empty
// when it derives none. A park records it, so the resume that follows the
// person's answer continues into the step the wait interrupted (spec §3.3).
//
// It derives with no view, because it is asked of one item alone — the item a
// park is recording, or the one the status route serves as `next`. For an item
// whose next step depends on another record, that answer is the item's own
// record's: a stacked item whose base a need moved derives `publish` here, and
// the scheduler, which holds the journal view, restacks at the boundary
// instead. `next` is therefore what the item says it continues into, and the
// restack rule can still revise it at the boundary it belongs to.
// factoryResumeTo is the kind of the step the resume at the end of the journal
// continues into, or "" when it derives none (see factoryResumeEffect).
func factoryResumeTo(i FactoryItem, now time.Time) string {
	if e := factoryResumeEffect(i, now); e != nil {
		return e.Kind
	}
	return ""
}

// factoryResumeEffect is the effect the item continues into when its next step
// is derived from the journal alone (no fresh observation): the step a status
// route names as `next` and the worker role it runs as. Its derivation clears a
// decision on a copy as a retry would, so the step is the one after the retry
// rather than the stop itself.
func factoryResumeEffect(i FactoryItem, now time.Time) *FactoryEffect {
	cleared := factoryCopy(i)
	cleared.Decision = nil
	if i.Decision != nil {
		switch i.Decision.Kind {
		case "no_progress", "not_converging", "exhausted":
			// A round-stopping decision is only cleared by a retry that extends
			// the allowance after the latest finished round. Simulate that
			// grant on the copy so AdvanceFactory derives the step a valid
			// retry would resume into instead of re-hitting the same stop.
			at := now
			for _, r := range cleared.Rounds {
				if !at.After(r.FinishedAt) {
					at = r.FinishedAt.Add(time.Nanosecond)
				}
			}
			if len(cleared.Grants) == 0 {
				// factoryLastRoundGrant and factoryGrantIsAfter treat index 0
				// as the initial approval grant.
				cleared.Grants = append(cleared.Grants, FactoryGrant{ID: "synthetic-initial"})
			}
			need := factoryRetryRoundsNeeded(cleared)
			cleared.Grants = append(cleared.Grants, FactoryGrant{
				ID:               "synthetic-retry",
				AdditionalRounds: need,
				At:               at,
			})
		case "merge_cap":
			// A merge-cap stop is cleared by a grant for merges, not rounds: the
			// simulated grant is what a valid retry would carry, so the status
			// names the step the retry continues into instead of the same stop.
			at := now
			for _, r := range cleared.Rounds {
				if !at.After(r.FinishedAt) {
					at = r.FinishedAt.Add(time.Nanosecond)
				}
			}
			if len(cleared.Grants) == 0 {
				cleared.Grants = append(cleared.Grants, FactoryGrant{ID: "synthetic-initial"})
			}
			cleared.Grants = append(cleared.Grants, FactoryGrant{
				ID:               "synthetic-retry",
				AdditionalMerges: factoryRetryMergesNeeded(cleared),
				At:               at,
			})
		case factoryDecisionRepeatedFailure:
			// A retry of a repeated failure sends the step again and journals the
			// floor the count starts from (journal-size design J3). Simulate that
			// on the copy, or the derivation would re-raise the same stop and the
			// retry would name no step at all.
			factoryJournalsRepeatedFailureRetry(&cleared, now)
		}
	}
	if last := factoryLastEffect(i); last != nil &&
		last.Kind == "implement" && last.Status == "completed" && last.WorkerRole == "implementer" &&
		last.Outcome != nil && last.Outcome.Report != nil && last.Outcome.Report.Outcome == "complete" &&
		factoryRoundUnpublished(i) {
		// Only a genuinely finished round resumes into publish (or the restack
		// its unpublished base is owed). A turn that ended with needs_input
		// asked the person a question and is not finished: its next step is the
		// round's next implement, never a publish of a head the question may
		// still change.
		step := "publish"
		if owed := factoryUnpublishedRoundStep(i); owed != "" {
			step = owed
		}
		return &FactoryEffect{Kind: step, WorkerRole: "implementer"}
	}
	_, e, err := AdvanceFactory(cleared, FactoryObservation{}, now)
	if err != nil || e == nil {
		return nil
	}
	return e
}

// factoryRoundUnpublished reports whether the item's newest round published a
// head its delivery pull request has not moved onto: the round recorded a head,
// the pull request stands on another, and no adoption names the round's head. A
// park of such a round resumes into publish, never into a wait on checks the
// remote does not have.
func factoryRoundUnpublished(i FactoryItem) bool {
	if len(i.Rounds) == 0 || len(i.PRs) == 0 {
		return false
	}
	r := i.Rounds[len(i.Rounds)-1]
	pr := i.PRs[len(i.PRs)-1]
	if r.HeadSHA == "" || pr.HeadSHA == r.HeadSHA {
		return false
	}
	short := factorySeedShortSHA(r.HeadSHA)
	for n := len(i.History) - 1; n >= 0; n-- {
		ev := i.History[n]
		if ev.Kind != "pr_head_adopted" {
			continue
		}
		if strings.Contains(ev.Message, "adopted head "+short+" ") {
			return false
		}
	}
	return true
}

// factoryUnpublishedRoundStep answers the step an unpublished round is owed
// instead of a spawn (spec D4): a restack when the round's base is not the
// item's stacked base, and a publish when it is. It stays empty when the item
// has no implementer that is not retired to run either, so a lost implementer
// still spawns.
func factoryUnpublishedRoundStep(i FactoryItem) string {
	if len(i.Rounds) == 0 || !factoryRoundUnpublished(i) {
		return ""
	}
	if factoryWorker(i, "implementer") == nil {
		return ""
	}
	// An item with no stack of its own has no stacked base to restack onto:
	// the effects layer refuses a restack without a stack. Whatever moved the
	// round's base (a conflict repair leaves an unstacked item's own base
	// alone), its unpublished round owes a publish.
	if i.Stack == nil {
		return "publish"
	}
	if r := i.Rounds[len(i.Rounds)-1]; r.BaseSHA != i.BaseSHA {
		return "restack"
	}
	return "publish"
}

// factoryRestackOldBase is the base a restack replays the item's own commits
// from: the base the newest round stood on, else the base the last completed
// stack or restack recorded on the item, never a base a plan the retry makes
// has yet to stand on.
func factoryRestackOldBase(i FactoryItem) string {
	if n := len(i.Rounds); n > 0 && i.Rounds[n-1].BaseSHA != "" {
		return i.Rounds[n-1].BaseSHA
	}
	return i.BaseSHA
}

// factoryParkedWaiting reports whether effect e is a park journalled by
// parkWaiting (which records a parked_waiting event for the park's ID) rather
// than a post-publish park waiting for CI and review.
func factoryParkedWaiting(i FactoryItem, e FactoryEffect) bool {
	if e.Kind != "park" {
		return false
	}
	for _, ev := range i.History {
		if ev.Kind == "parked_waiting" && ev.EffectID == e.ID {
			return true
		}
	}
	return false
}

// factoryStepRole is the worker role a step runs on: the implementer's for the
// steps that run in its checkout or session, and the reviewer's for a review.
func factoryStepRole(kind string) string {
	switch kind {
	case "implement", "describe", "publish", "seed", "create_pr", "spawn", "resume", "restack", "update":
		return "implementer"
	case "review":
		return "reviewer"
	}
	return ""
}

// factoryParkedResumeTo is the step the resume at the end of the journal
// continues into: the resumeTo of the park it follows, when that park handed
// the item to the person. A park or a resume is the parked state itself, so it
// names nothing a resume continues into, and the controller's own rule stands.
func factoryParkedResumeTo(i FactoryItem) string {
	if len(i.Effects) < 2 || i.Effects[len(i.Effects)-1].Kind != "resume" {
		return ""
	}
	for n := len(i.Effects) - 2; n >= 0; n-- {
		prev := i.Effects[n]
		if prev.Kind == "resume" {
			continue
		}
		if prev.Kind != "park" || prev.ResumeTo == "park" || prev.ResumeTo == "resume" {
			return ""
		}
		if prev.ResumeTo == "" && factoryRoundUnpublished(i) {
			// The park recorded no step because the round's head had never
			// reached the remote: the resumed worker publishes it.
			if step := factoryUnpublishedRoundStep(i); step != "" {
				return step
			}
			return "publish"
		}
		if prev.ResumeTo == "spawn" {
			// A spawn over an unpublished round is answered by the step the
			// round is owed (spec D4).
			if step := factoryUnpublishedRoundStep(i); step != "" {
				return step
			}
		}
		return prev.ResumeTo
	}
	return ""
}

// factoryJournalsResumedAfterWaiting journals the end of a wait (spec §3.3): a
// resume that continues the step a park handed the person records it beside the
// resume, so the wait's end is as visible as its start. The park is the effect
// immediately before the resume, or — when the resume replaces one an operator
// attested as stopped — the park that resume followed. Every other effect in
// between names no step, so nothing is written.
func factoryJournalsResumedAfterWaiting(i *FactoryItem, e *FactoryEffect, now time.Time) {
	if e == nil || e.Kind != "resume" || len(i.Effects) < 2 || i.Effects[len(i.Effects)-1].ID != e.ID {
		return
	}
	for n := len(i.Effects) - 2; n >= 0; n-- {
		prev := i.Effects[n]
		if prev.Kind == "resume" {
			continue
		}
		if prev.Kind == "park" && prev.ResumeTo != "" {
			i.History = append(i.History, FactoryEvent{At: now, Kind: "resumed_after_waiting", EffectID: e.ID, Message: prev.ResumeTo})
		}
		return
	}
}

// factoryRoundBase is the commit the next round stands on. A round starts where
// the previous one did, so a base a conflict repair moved onto the target
// branch stays moved for every later round.
func factoryRoundBase(i FactoryItem) string {
	if n := len(i.Rounds); n > 0 && i.Rounds[n-1].BaseSHA != "" {
		return i.Rounds[n-1].BaseSHA
	}
	return i.BaseSHA
}

// factoryRepairBaseUnrecorded reports whether the base the forge reports for
// the delivery PR is the one a conflict repair published but the journal never
// recorded on the PR: the latest round stands on it (and has moved off the
// item's planned base), the PR carries that round's head, and the PR's recorded
// base is something else. Any other base, or any other head, is not this.
func factoryRepairBaseUnrecorded(i FactoryItem, recorded, observed FactoryPR) bool {
	if len(i.Rounds) == 0 || !factoryPRMatches(i, observed) {
		return false
	}
	r := i.Rounds[len(i.Rounds)-1]
	return factoryRoundMovedOffBase(i, r) &&
		observed.BaseSHA == r.BaseSHA && recorded.BaseSHA != r.BaseSHA &&
		observed.HeadSHA != "" && observed.HeadSHA == recorded.HeadSHA && observed.HeadSHA == r.HeadSHA
}

// factoryBaseAdvanceCandidate answers the base the journal recorded for an
// unstacked item's delivery PR when the forge's report of that pull request
// differs from the record in its base and nothing else: the same pull request
// on the same branch and target, still open, and standing on exactly the head
// the factory recorded, which is also the head the remote branch has. That is
// what a forge reports after the target branch moved and the pull request was
// synchronised again, by a publish of the factory's own head: the base it names
// is the target's tip at that moment, not the commit the item was planned on.
// Whether the reported base descends from the recorded one is a git question
// the observation answers (FactoryObservation.BaseAdvance); this says only
// that it is the one worth asking. A stacked item keeps its own rules
// (factoryStackExplainsBase), and a pull request somebody else pushed to,
// retargeted or closed never qualifies.
func factoryBaseAdvanceCandidate(i FactoryItem, observed FactoryPR, remoteHead string) (string, bool) {
	if !factoryStandsOnTarget(i) || len(i.PRs) == 0 || !factoryPRMatches(i, observed) || observed.State != "open" {
		return "", false
	}
	recorded := i.PRs[len(i.PRs)-1]
	if recorded.BaseSHA == "" || observed.BaseSHA == "" || observed.BaseSHA == recorded.BaseSHA {
		return "", false
	}
	if observed.HeadSHA == "" || observed.HeadSHA != recorded.HeadSHA || remoteHead != observed.HeadSHA {
		return "", false
	}
	return recorded.BaseSHA, true
}

// factoryPRBaseAdvanced reports whether the base the forge reports for the
// delivery PR is the target branch moved forward from the base the journal
// recorded: the pull request is otherwise exactly as the factory left it
// (factoryBaseAdvanceCandidate), and the bridge's git proved the recorded base
// is an ancestor of the reported one. The new base is the target's own
// history, so recording it changes nothing the item's round or review stand
// on: the round keeps its base, and the pull request's base is what the ready
// step reads (factoryRoundPRBase).
func factoryPRBaseAdvanced(i FactoryItem, o FactoryObservation) bool {
	if o.PR == nil || o.BaseAdvance == nil {
		return false
	}
	from, ok := factoryBaseAdvanceCandidate(i, *o.PR, o.RemoteHead)
	return ok && o.BaseAdvance.From == from && o.BaseAdvance.To == o.PR.BaseSHA
}

// factoryHeadAdvanceCandidate answers the head the journal recorded for the
// item's delivery PR when the forge reports a different one and nothing else
// about the pull request has changed: the same pull request on the same branch
// and the same base, still open, and the remote branch standing on exactly the
// head the forge reports. That is what a push on top of the factory's head looks
// like, whoever made it. Whether it descends from the recorded head — a forward
// move, as opposed to a force-push or a reset — is a git question the observation
// answers (FactoryObservation.HeadAdvance); this says only that it is the one
// worth asking (design D2).
func factoryHeadAdvanceCandidate(i FactoryItem, observed FactoryPR, remoteHead string) (string, bool) {
	if len(i.PRs) == 0 || len(i.Approvals) == 0 || !factoryPRMatches(i, observed) || observed.State != "open" {
		return "", false
	}
	recorded := i.PRs[len(i.PRs)-1]
	if recorded.HeadSHA == "" || observed.HeadSHA == "" || observed.HeadSHA == recorded.HeadSHA {
		return "", false
	}
	if remoteHead != observed.HeadSHA {
		return "", false
	}
	return recorded.HeadSHA, true
}

// factoryPRHeadAdvanced reports whether the head the forge reports for the
// delivery PR descends from the head the journal recorded: a push on top of the
// factory's own work, which the factory adopts rather than stopping for (design
// D2). A head that does not descend from the recorded one is the person's, and so
// is one the bridge's git could not settle, so neither is adopted here.
func factoryPRHeadAdvanced(i FactoryItem, o FactoryObservation) bool {
	if o.PR == nil || o.HeadAdvance == nil {
		return false
	}
	from, ok := factoryHeadAdvanceCandidate(i, *o.PR, o.RemoteHead)
	return ok && o.HeadAdvance.From == from && o.HeadAdvance.To == o.PR.HeadSHA
}

// factoryForgeLagPatience is how long the item waits for the forge's two reads
// of its delivery branch to agree before the difference stops it (spec D3).
const factoryForgeLagPatience = 10 * time.Minute

// factoryOwnPushSettle is how long after the item's own publish or restack two
// agreeing reads of another head may still be the forge catching up (spec D2).
const factoryOwnPushSettle = 2 * time.Minute

// factoryForgeBehind reports whether the heads the forge reports can be its own
// record catching up with the factory's push: the pull request is otherwise the
// item's own and open, and either exactly one of the two reads shows the
// recorded head, or both show the same other head within factoryOwnPushSettle
// of the item's own push (spec D1, D2, D4). An unread remote head answers false.
func factoryForgeBehind(i FactoryItem, o FactoryObservation, now time.Time) bool {
	if o.PR == nil || o.PR.State != "open" || !factoryPRMatches(i, *o.PR) {
		return false
	}
	if o.RemoteHead == "" || len(i.PRs) == 0 {
		return false
	}
	recorded := i.PRs[len(i.PRs)-1].HeadSHA
	if recorded == "" {
		return false
	}
	prRecorded := o.PR.HeadSHA == recorded
	branchRecorded := o.RemoteHead == recorded
	if prRecorded != branchRecorded {
		other := o.RemoteHead
		if branchRecorded {
			other = o.PR.HeadSHA
		}
		return other != ""
	}
	if !prRecorded && o.PR.HeadSHA != "" && o.PR.HeadSHA == o.RemoteHead {
		if at, ok := factoryForgeOwnPush(i); ok && now.Sub(at) <= factoryOwnPushSettle {
			return true
		}
	}
	return false
}

// factoryForgeOwnPush answers when the item's own publish or restack completed,
// and whether the journal carries one.
func factoryForgeOwnPush(i FactoryItem) (time.Time, bool) {
	for n := len(i.History) - 1; n >= 0; n-- {
		ev := i.History[n]
		if ev.Kind == "effect_completed" && (ev.Message == "publish" || ev.Message == "restack") {
			return ev.At, true
		}
	}
	return time.Time{}, false
}

// factoryForgeBehindSince answers when the present wait began, and whether the
// item is waiting at all. A later completed publish or restack, a conflict or an
// adopted head ends a wait, so an older one never counts against a newer.
func factoryForgeBehindSince(i FactoryItem) (time.Time, bool) {
	for n := len(i.History) - 1; n >= 0; n-- {
		ev := i.History[n]
		switch ev.Kind {
		case "pr_head_unsettled":
			return ev.At, true
		case "conflict", "pr_head_adopted":
			return time.Time{}, false
		case "effect_completed":
			if ev.Message == "publish" || ev.Message == "restack" {
				return time.Time{}, false
			}
		}
	}
	return time.Time{}, false
}

// factoryOwnershipDifference says what differs between the pull request the
// journal recorded and the one observed, for the conflict's reason (spec D6).
func factoryOwnershipDifference(i FactoryItem, o FactoryObservation) string {
	if len(i.PRs) == 0 || o.PR == nil {
		return ""
	}
	saved := i.PRs[len(i.PRs)-1]
	p := *o.PR
	var parts []string
	if p.Number != saved.Number || factoryForgeID(p) != factoryForgeID(saved) {
		parts = append(parts, fmt.Sprintf("the pull request is #%d, not #%d", p.Number, saved.Number))
	}
	if p.HeadRef != saved.HeadRef {
		parts = append(parts, fmt.Sprintf("its branch is %s, not %s", p.HeadRef, saved.HeadRef))
	}
	if p.BaseRef != saved.BaseRef {
		parts = append(parts, fmt.Sprintf("it merges into %s, not %s", p.BaseRef, saved.BaseRef))
	}
	if p.State != "open" {
		parts = append(parts, "it is closed")
	}
	if p.BaseSHA != "" && p.BaseSHA != saved.BaseSHA {
		parts = append(parts, fmt.Sprintf("its base is %s, recorded %s", factorySeedShortSHA(p.BaseSHA), factorySeedShortSHA(saved.BaseSHA)))
	}
	if p.HeadSHA != saved.HeadSHA {
		parts = append(parts, fmt.Sprintf("its head is %s, recorded %s", factorySeedShortSHA(p.HeadSHA), factorySeedShortSHA(saved.HeadSHA)))
	}
	if o.RemoteHead != "" && o.RemoteHead != p.HeadSHA {
		parts = append(parts, fmt.Sprintf("the branch stands on %s", factorySeedShortSHA(o.RemoteHead)))
	}
	return strings.Join(parts, "; ")
}

// factoryRoundPRBase is the base the forge reports for the pull request that
// stands behind round r. Normally it is the round's own base. A conflict repair
// moves the round onto the target branch's head, but a forge reports a pull
// request's base as the branch stood when it last synchronised the pull
// request, so until the repair's merge is published the pull request keeps
// saying what the factory recorded when it first saw it, and the publish then
// records the merged target as the pull request's base. The check that ties the
// pull request to its round compares that; the review is tied to the round's
// own base separately.
//
// The same holds for an unstacked item whose target branch moved after the item
// was seeded: the forge reports the target's tip when the pull request was
// opened, which is not the commit the round was seeded on. The base the journal
// recorded for the pull request when it opened or linked it is what the forge
// keeps reporting, and an observation that names any other commit already stops
// the item before it reaches the ready step (the moved check in
// advanceFactory). An item stacked on a branch its needs move keeps its own rule
// (factoryStackExplainsBase); one stacked on the target is read as an unstacked
// item is (factoryStandsOnTarget).
func factoryRoundPRBase(i FactoryItem, r FactoryRound) string {
	if len(i.PRs) > 0 {
		recorded := i.PRs[len(i.PRs)-1].BaseSHA
		if factoryRoundMovedOffBase(i, r) || factoryStandsOnTarget(i) && recorded != "" {
			return recorded
		}
	}
	return r.BaseSHA
}

// factoryBaseProofPatience is how long an item waits for the bridge's git to
// answer whether a base the forge reports descends from the recorded one. The
// answer is asked on every pass, so a refresh that failed once, or a commit the
// remote had not served yet, is over long before this; past it the base is
// treated as git not proving it, which stops the item for a person.
const factoryBaseProofPatience = 30 * time.Minute

// factoryBaseUnprovenSince answers when the item began waiting for a base git
// could not prove, and whether it is waiting at all. A wait ends when the base
// is recorded (pr_base_advanced) or the item stops on a conflict, so an older
// wait never counts against a newer.
func factoryBaseUnprovenSince(i FactoryItem) (time.Time, bool) {
	for n := len(i.History) - 1; n >= 0; n-- {
		switch i.History[n].Kind {
		case "pr_base_advanced", "conflict":
			// The base was recorded, or the item stopped (and a retry starts it
			// afresh): either ends the wait.
			return time.Time{}, false
		case "pr_base_unproven":
			return i.History[n].At, true
		}
	}
	return time.Time{}, false
}

// factoryStandsOnTarget reports whether the item's pull request is made against
// the target branch itself: an item with no stack, and an item whose stack is
// the target because every need it was built on has merged. Both are in the same
// position, and a forge reports the same thing for both: the target's tip as it
// stood when the pull request was last synchronised, which moves whenever the
// factory merges something else. A stack onto a need's branch or an integration
// branch is a base the journal moves itself, and keeps its own rule
// (factoryStackExplainsBase).
//
// An item that had needs is in the second case for the rest of its life, and
// the factory builds a great many of those, so a rule that read only the first
// would stop them on every move of the target after review.
func factoryStandsOnTarget(i FactoryItem) bool {
	return i.Stack == nil || i.Stack.Kind == factoryStackTarget
}

// factoryRoundMovedOffBase reports whether round r stands on a commit other
// than the one the item was planned on: a conflict repair merged the target
// branch into it. The item's own base is never moved by that repair, so the
// difference is exactly what the repair did.
func factoryRoundMovedOffBase(i FactoryItem, r FactoryRound) bool {
	return r.BaseSHA != "" && i.BaseSHA != "" && r.BaseSHA != i.BaseSHA
}

// factoryNextBased derives the next effect. base, when it is set, is the commit
// a new implement round stands on instead of the previous round's.
func factoryNextBased(i *FactoryItem, kind, role string, round int, base string, now time.Time) *FactoryEffect {
	e := FactoryEffect{ID: fmt.Sprintf("%s-%d", i.ID, len(i.Effects)+1), Kind: kind, Status: "prepared", WorkerRole: role, Round: round, CreatedAt: now}
	if len(i.Approvals) > 0 {
		e.ApprovalRevision = i.Approvals[len(i.Approvals)-1].Revision
	}
	if w := factoryWorker(*i, role); w != nil {
		e.Worker = w
	}
	if len(i.Rounds) > 0 {
		r := i.Rounds[len(i.Rounds)-1]
		e.ExpectedHead = r.HeadSHA
		e.ExpectedBase = r.BaseSHA
		if kind == "set_ready" || kind == "set_draft" {
			e.ExpectedBase = factoryRoundPRBase(*i, r)
		}
	}
	if base != "" {
		e.ExpectedBase = base
	}
	if kind == "restack" {
		// The restack's own-commit range starts at the base the item stood on
		// before the retry planned its new one (spec D1).
		e.ExpectedBase = factoryRestackOldBase(*i)
	}
	if e.ExpectedBase == "" {
		e.ExpectedBase = i.BaseSHA
	}
	i.Effects = append(i.Effects, e)
	switch kind {
	case "implement":
		// A round that already carries an implement effect is the round this
		// turn answers: a pre-push check failure resumes the implementer inside
		// its own round rather than opening a new one (design C4), and it is a
		// repair turn all the same. A continuation numbered above 1 repairs
		// nothing: the round before it finished part of the plan on purpose, so
		// the item reads as implementing rather than as repairing a rejection.
		sameRound := false
		if n := len(i.Rounds); n > 0 {
			last := i.Rounds[n-1]
			sameRound = last.Number == round && last.ImplementEffectID != ""
		}
		if sameRound || (round > 1 && !factoryHandBackLatest(*i)) {
			i.State = "repairing"
		} else {
			i.State = "implementing"
		}
		switch {
		case sameRound:
			// The round is already in the journal and this turn answers it, so
			// there is nothing to open and nothing to append. What the round is
			// for can still change: a turn that continues it after an answered
			// question or an interruption is exactly the cause the round had not
			// recorded when it opened, so its causes are re-derived and merged in
			// (design D1, D2).
			factoryRestampRoundCauses(i, len(i.Rounds)-1, len(i.Effects)-1)
		case len(i.Rounds) > 0 && i.Rounds[len(i.Rounds)-1].Number == round && i.Rounds[len(i.Rounds)-1].ImplementEffectID == "":
			// The round a new_pr choice started (factoryDeliveryRoundAwaited) is
			// this implement's: it keeps the base and the start the choice
			// recorded, and takes the implement as its own.
			i.Rounds[len(i.Rounds)-1].ImplementEffectID = e.ID
			i.Rounds[len(i.Rounds)-1].ApprovalRevision = e.ApprovalRevision
		default:
			roundBase := base
			if roundBase == "" {
				roundBase = factoryRoundBase(*i)
			}
			i.Rounds = append(i.Rounds, FactoryRound{Number: round, ApprovalRevision: e.ApprovalRevision, ImplementEffectID: e.ID, BaseSHA: roundBase, Causes: factoryRoundCauseNames(*i, round, len(i.Effects)-1), StartedAt: now})
		}
	case "review":
		i.State = "reviewing"
	case "describe":
		i.State = "implementing"
	case "set_ready":
		i.State = "checking"
	case "verify_criteria":
		// Acceptance criteria are evaluated against the exact candidate after
		// CI passes and before the readiness decision (design D4); the item
		// keeps checking while they run.
		i.State = "checking"
	case "spawn", "seed", "create_pr":
		i.State = "preparing"
	case "rerun", "freshrun":
		i.State = "checking"
	case "resume":
		// The resume runs the step the handed-over worker resumes into: the
		// item reads as waiting on the factory for the whole hand-over, and
		// never on a person in between.
		if role == "reviewer" {
			i.State = "reviewing"
		} else {
			i.State = "implementing"
		}
	case "restack", "update":
		// The item holds its place while its commits are replayed onto the base
		// its needs moved to, or the target that moved is merged into them; the
		// new head is published by the step itself, so the item is back to
		// waiting for CI when it completes.
		i.State = "checking"
	}
	return &e
}
func factoryPRMatches(i FactoryItem, p FactoryPR) bool {
	if len(i.PRs) == 0 || len(i.Approvals) == 0 {
		return false
	}
	saved := i.PRs[len(i.PRs)-1]
	// The base is the stack's branch for a stacked item and the target branch
	// for a legacy one, so a stacked pull request is recognised as the item's
	// own by the base the factory made it against (spec §4.2, decision 7).
	base := factoryPRBase(i)
	return p.Number == saved.Number && factoryForgeID(p) == factoryForgeID(saved) && p.HeadRef == i.Branch && p.BaseRef == base && saved.HeadRef == i.Branch && saved.BaseRef == base
}

// factoryDeliveryMergeFinishes reports whether p is the delivery pull request
// the completion's own merge batch merged, under the Complete and merge the
// person pressed. That is the merge the person already decided: a run still
// going is finished where the merge left it, and no delivery decision is raised
// (design D3).
//
// Only a batch that merged this pull request itself, authorized to complete the
// item and told to keep the run, finishes it. A pull request closed outside the
// factory, one the batch never merged, and a completion that asked for the run
// to stop are something else: the merge the person decided about is not that
// one, so the closure takes the path the item's state earns.
func factoryDeliveryMergeFinishes(i FactoryItem, p FactoryPR) bool {
	if i.Completion == nil || i.Completion.Batch == nil {
		return false
	}
	b := i.Completion.Batch
	if b.RunChoice != "continue" || !b.CompleteAfter || factoryForgeID(p) == "" {
		return false
	}
	for _, s := range b.Steps {
		if s.State == "confirmed" && factoryMergeStepID(s) == factoryForgeID(p) {
			return true
		}
	}
	return false
}

// factoryRunGoing reports whether the item is a run that is still going: the
// factory owns its state, so it is neither closed nor stopping, and the
// completion the person called has not been recorded.
//
// It is read from the journal alone, which is what makes it stable across the
// passes a merge takes: a merge first seen while an effect was in flight is
// judged the same way on the later pass that asks, and a merge first seen after
// the work stopped is an ordinary closure on every pass.
func factoryRunGoing(i FactoryItem) bool {
	return factoryOwnsState(i.State) && i.State != "stopping" && factoryCompletionStatus(i) != "complete"
}

// factoryClosureMode is what a delivery pull request's closure does to the
// item's run.
type factoryClosureMode int

const (
	// factoryClosureCloses ends the item as an ordinary external closure: the
	// pull request was closed without merging, or nothing about the run is left
	// for the person to decide.
	factoryClosureCloses factoryClosureMode = iota
	// factoryClosureAsks keeps the run — its checkout, its workers and their
	// outputs — and stops the item on the delivery question: what does the run do
	// next (factoryApplyDeliveryChoice).
	factoryClosureAsks
	// factoryClosureFinishes ends the run where the merge left it, exactly as the
	// finish choice does, because the person's Complete and merge made the merge.
	factoryClosureFinishes
)

// factoryMergedWhenReady reports whether p merged the work the factory had just
// said was ready: the item's last effect is a set_ready that completed for p's
// head, and no decision is open. The item's state may still be the one before
// ready, because a later pass records it.
func factoryMergedWhenReady(i FactoryItem, p FactoryPR) bool {
	head := strings.TrimSpace(p.HeadSHA)
	if head == "" || p.Draft || i.Decision != nil {
		return false
	}
	last := factoryReadyStep(i)
	if last == nil || last.Kind != "set_ready" || last.Status != "completed" {
		return false
	}
	// Only a set_ready the derivation would itself take as making the item
	// ready counts: the step must have confirmed its head without error, and its
	// approval revision must still be the work in force. A newer revision that
	// approves more work has to be decided by the person, not dropped.
	if last.Outcome == nil || !last.Outcome.Confirmed || last.Outcome.Error != "" || !factoryRevisionCurrent(i, last.ApprovalRevision) {
		return false
	}
	if expected := strings.TrimSpace(last.ExpectedHead); expected == "" || expected != head {
		return false
	}
	// Any effect still in flight means a step did not finish, so today's rule
	// applies even when a set_ready also completed.
	return !factoryEffectInFlight(i)
}

// factoryClosureModeOf answers what the merge or closure p does to the item's
// run.
//
// A run that is still going when its delivery pull request merges asks the
// person what it does next. That is what keeps a merge nobody decided about —
// someone merging on the forge, or a completion that was asked to merge only —
// from silently cancelling work in flight and dropping a checkout the person
// may still want. The person's own Complete and merge is the answer already
// given: the factory made the merge itself, so the run is finished and nothing
// is asked (design D3). A merge of the very head a completed set_ready made
// ready asks nothing either: the factory had already said the work was done and
// the run has no step left to decide about, so it closes as a ready item's
// merge does.
func factoryClosureModeOf(i FactoryItem, p FactoryPR) factoryClosureMode {
	if p.State != "merged" {
		// A pull request closed without merging lands no work, so there is
		// nothing for a run to continue and the item closes as it always did.
		return factoryClosureCloses
	}
	if factoryDeliveryMergeFinishes(i, p) {
		return factoryClosureFinishes
	}
	if factoryMergedWhenReady(i, p) {
		return factoryClosureCloses
	}
	if factoryRunGoing(i) {
		return factoryClosureAsks
	}
	return factoryClosureCloses
}

// Record external closure before cleanup; stopping retains worker and branch
// ownership across cancellation, uncertain observations, and process restart.
//
// The merge or closure is journalled first, and factoryClosureModeOf decides
// what it does to the run: the person's own Complete and merge finishes the run
// in this same update, with no question and with the closing steps a finish
// takes (factorySettleClosedRun); a run that is still going keeps its checkout
// and its outputs, an effect in flight is allowed to settle, and the item is
// asked what the run does next instead of being closed; anything else closes
// the item as an ordinary external closure. Nothing is published or dispatched
// against a merged pull request meanwhile, because a decision blocks dispatch
// exactly as needs_input always has.
func factoryBeginClosure(i *FactoryItem, p FactoryPR, now time.Time) {
	last := len(i.PRs) - 1
	recorded := i.PRs[last].State
	i.PRs[last].State = p.State
	if factoryHeld(*i) {
		// A merge or close on the forge ends the item as usual and removes
		// the hold; the person's work is no longer waiting to be picked up.
		i.Hold = nil
	}
	switch factoryClosureModeOf(*i, p) {
	case factoryClosureFinishes:
		// The completion's record shows Complete and merge, and its own batch
		// made this merge: the person has already said what the run does, so the
		// finish choice is applied here, in the update that records the merge,
		// and the history says which decision of theirs ended it.
		factorySettleClosedRun(i, "the person's Complete and merge finished the run", now)
		i.History = append(i.History, FactoryEvent{At: now, Kind: "delivery_finished", Message: fmt.Sprintf("the person's Complete and merge merged delivery pull request #%d; the run ends here", p.Number)})
	case factoryClosureAsks:
		if recorded != p.State {
			i.History = append(i.History, FactoryEvent{At: now, Kind: "delivery_merge_continued", Message: fmt.Sprintf("delivery pull request #%d merged while the run was going; the run keeps its checkout and is asked what it does next", p.Number)})
		}
		for _, e := range i.Effects {
			if e.Status == "dispatched" || e.Status == "uncertain" {
				// The in-flight effect settles first; the closure path runs
				// again on a later pass and decides then.
				return
			}
		}
		// The choice the person made covers the merge it was asked about, not
		// every merge after it (factoryApplyDeliveryChoice): a new_pr record
		// names the branch the continued work stands on, and the pull request on
		// that branch is a new one's, so the person is asked again. The merge the
		// record answered is on the branch the work left, already journalled when
		// the question was raised, and is not asked about again. The branch tells
		// them apart once the merge is journalled, so the question is still asked
		// on a later pass when an effect in flight made this one record the merge
		// and wait.
		asks := i.Delivery == nil || i.Delivery.Branch != "" && p.HeadRef == i.Delivery.Branch
		if !asks {
			return
		}
		// Any other decision the item is parked on is about work on the merged
		// pull request, which no longer waits for anything (design D1, D2): a
		// worker's question, a recovery hold or an allowance that ran out is
		// superseded rather than left standing, and the history keeps its words
		// with the pull request's number. The delivery question itself is the
		// one decision this merge is about, so it is never superseded by it.
		superseded := false
		if i.Decision != nil && i.Decision.Kind != "delivery_decision" {
			text := i.Decision.Question
			if strings.TrimSpace(text) == "" {
				text = i.Decision.Reason
			}
			i.History = append(i.History, FactoryEvent{At: now, Kind: "question_superseded", Message: fmt.Sprintf("pull request #%d merged, so this no longer needs an answer: %s", p.Number, text)})
			superseded = true
		}
		if i.Decision == nil || superseded {
			factoryDecision(i, "delivery_decision", fmt.Sprintf("delivery pull request #%d merged while the run was going; decide what the run does next", p.Number), now)
		}
	default:
		factorySettleClosedRun(i, "PR closed before dispatch", now)
		i.History = append(i.History, FactoryEvent{At: now, Kind: "pr_closed", Message: "external PR " + p.State + "; cleaning up owned workers"})
	}
}

// factoryClosureRecorded reports whether the journal already holds this
// external closure of the item's delivery pull request, so a pass over the item
// would append nothing but a no-op entry.
//
// An ordinary closure closes the item, which the closure pass then skips: only a
// run the completion kept alive comes back here. That run records the merge, and
// either waits for the effect in flight to settle or asks the person what it does
// next; both are the closure being journalled, so neither is journalled again.
func factoryClosureRecorded(i FactoryItem, p FactoryPR) bool {
	if p.State != "closed" && p.State != "merged" {
		return false
	}
	if len(i.PRs) == 0 || i.PRs[len(i.PRs)-1].State != p.State {
		return false
	}
	if i.State == "closed" || i.State == "stopped" {
		return true
	}
	if factoryEffectInFlight(i) {
		return true
	}
	// With nothing in flight, a decision is the closure having been dealt with
	// when the pull request merged: the merge is in the journal and
	// factoryBeginClosure would find nothing left to change. Only the delivery
	// question counts there: a worker's question, a failed worker, an exhausted
	// allowance or a recovery hold is about work on a pull request that has
	// merged, so factoryBeginClosure supersedes it and asks what the run does
	// next, and the pass below falls through to that (design D1, D4). The
	// delivery choice the person made is dealt with in the same way
	// (factoryApplyDeliveryChoice): the question is not raised again, and the
	// run it continued or ended is the scheduler's to move. The case with
	// neither has to fall through, because that is the pass that raises the
	// delivery question.
	if p.State == "merged" {
		return (i.Decision != nil && i.Decision.Kind == "delivery_decision") || i.Delivery != nil
	}
	return i.Decision != nil || i.Delivery != nil
}

// AdvanceFactory derives one next effect from durable state and fresh observations.
func AdvanceFactory(item FactoryItem, observed FactoryObservation, now time.Time) (FactoryItem, *FactoryEffect, error) {
	return advanceFactory(nil, item, observed, now)
}

// advanceFactory is AdvanceFactory with the journal's view: a restack is a rule
// that spans two items — the needs the item is built on — so it reads them
// through the view the scheduler holds. A nil view (a command applied to one
// item, a resume's next step) derives everything else and treats the stack's own
// record as the only evidence of a moved need.
func advanceFactory(view factoryItemView, item FactoryItem, observed FactoryObservation, now time.Time) (FactoryItem, *FactoryEffect, error) {
	return advanceFactoryGated(view, item, observed, now, nil, nil)
}

// advanceFactoryGated is advanceFactory with the scheduler's step gate. When
// the step it derives is a spawn or a resume, which need a lane (and a spawn
// also needs room on the host's disk), it asks the gate before it journals the
// effect: a gate that answers false makes it return the item as derived so
// far, with no effect appended. What the derivation learned on the way (the
// round's CI evidence, a recorded base, history) is still in the returned item,
// and nothing about the step is: the effect must not be prepared, because a
// prepared lane effect holds a lane (see factoryHoldsLane) and items waiting
// for one another's phantom lanes would never start.
//
// It is also where a step that keeps failing the same way stops (journal-size
// design J3): the derived step is not sent when the item's last three completed
// steps are that step, each with the same masked error. The item stops for a
// person with a repeated_failure decision instead, and the derivation is thrown
// away with it, so a loop of any kind is interrupted here rather than at the
// path that happened to be retrying.
//
// mustMove answers whether a parked implementer's turn goes to a new worker
// rather than resuming the parked one (provider lists L7); nil never moves one.
func advanceFactoryGated(view factoryItemView, item FactoryItem, observed FactoryObservation, now time.Time, stepGate func(kind, role string) bool, mustMove func(FactoryItem) bool) (FactoryItem, *FactoryEffect, error) {
	next, e, err := deriveFactoryEffect(view, item, observed, now, stepGate, mustMove)
	if err != nil || e == nil {
		return next, e, err
	}
	count, repeated := factoryRepeatedFailure(item, *e)
	if !repeated {
		return next, e, nil
	}
	// The step is not sent. The decision is raised on the item as it was before
	// the derivation, because nothing the derivation learned is worth keeping
	// while the item waits: the retry derives the step again from fresh
	// evidence, and the journal never holds a prepared effect for it.
	stopped := factoryCopy(item)
	factoryRepeatedFailureDecision(&stopped, *e, count, now)
	return stopped, nil, nil
}

// deriveFactoryEffect is the derivation advanceFactoryGated guards: one next
// effect from the item's durable state and the fresh observation, or none.
func deriveFactoryEffect(view factoryItemView, item FactoryItem, observed FactoryObservation, now time.Time, stepGate func(kind, role string) bool, mustMove func(FactoryItem) bool) (FactoryItem, *FactoryEffect, error) {
	i := factoryCopy(item)
	now = now.UTC()
	if i.State == "queued" && i.BaseSHA == "" {
		if observed.BaseSHA == "" {
			return i, nil, nil
		}
		i.BaseSHA = observed.BaseSHA
	}
	// The delivery PR the factory owns is completion evidence of the factory's
	// own making: recording it here keeps the link current with what the
	// observation confirmed, and changes nothing about its ownership.
	factoryAssociateDelivery(&i, observed, now)
	// The effects observe the item's newest recorded pull request by number
	// (factory_effects.go Observe), so a merged pull request a new_pr delivery
	// choice left behind on the old branch is reported for the new branch too.
	// It is not the item's own (factoryPROnBranch) and its closure is already
	// in the journal (factoryClosureRecorded), so there is nothing to close and
	// nothing to ask: the derivation reads the observation as holding no pull
	// request of the item's own, and the new branch is seeded and given a pull
	// request of its own exactly as a first run's is. An item whose pull request
	// is on its branch never matches this, so nothing below changes for it.
	if observed.PR != nil && len(i.PRs) > 0 && !factoryPROnBranch(i) && factoryClosureRecorded(i, *observed.PR) {
		observed.PR = nil
	}
	if len(i.PRs) > 0 && observed.PR != nil && (observed.PR.State == "closed" || observed.PR.State == "merged") && i.State != "closed" && i.State != "stopping" {
		factoryBeginClosure(&i, *observed.PR, now)
		return i, nil, nil
	}
	// A held item starts nothing new and raises no decision. The pull request is
	// still read: a head that moved under the hold is recorded in PushedAt and
	// is not adopted, and a merge or close above still closes the item.
	if factoryHeld(i) {
		if len(i.PRs) > 0 && observed.PR != nil {
			p := i.PRs[len(i.PRs)-1]
			if observed.PR.HeadSHA != "" && observed.PR.HeadSHA != p.HeadSHA &&
				observed.PR.HeadSHA != i.Hold.PushedHead {
				at := now
				i.Hold.PushedAt = &at
				i.Hold.PushedHead = observed.PR.HeadSHA
				i.History = append(i.History, FactoryEvent{At: now, Kind: "hold_pushed",
					Message: fmt.Sprintf("the branch moved to %s while %s held it", factorySeedShortSHA(observed.PR.HeadSHA), factoryHoldHolder(i.Hold))})
			}
		}
		return i, nil, nil
	}
	if i.Decision != nil || i.State == "draft" || i.State == "stopped" || i.State == "stopping" || i.State == "recovering" || i.State == "closed" || i.State == "discarded" {
		return i, nil, nil
	}
	for _, e := range i.Effects {
		if e.Status != "completed" {
			return i, nil, nil
		}
	}
	if factoryUnreportableDecision(&i, observed, now) {
		return i, nil, nil
	}
	if len(i.PRs) > 0 && observed.PR == nil && i.State != "ready" && observed.Error != "" {
		factoryDecision(&i, "ci_unavailable", "PR ownership evidence unavailable: "+observed.Error, now)
		return i, nil, nil
	}
	// A pull request the forge moved onto the item's own target branch — which a
	// forge does when the branch a stacked item was opened on is deleted after the
	// need it was built on merged — is the retarget the factory's own pass makes,
	// not a change outside factory ownership. It is recorded where that pass
	// records it (pr_retargeted), the item carries on standing on the target, and
	// the restack onto that branch's head follows at the next boundary (design
	// D2). A retarget anywhere else is still somebody else's, and the ownership
	// check below stops the item for it.
	if observed.Error == "" && observed.PR != nil && factoryForgeRetarget(view, i, *observed.PR) {
		ready := i.State == "ready"
		factoryAcceptRetarget(&i, view, *observed.PR, now)
		if ready {
			// A ready pull request is never rewritten under its reviewer or its
			// checks: it returns to draft first, and the restack follows the
			// completed draft.
			e := factoryNext(&i, "set_draft", "", 0, now)
			i.State = "checking"
			return i, e, nil
		}
		// Nothing more is derived on this pass: the item stands on the base the
		// journal now names, and the next boundary derives the restack onto it.
		return i, nil, nil
	}
	// A stacked item whose base a need moved is restacked at this boundary
	// rather than conflicted (spec §4.3): no implement or review is in flight by
	// now, which is what makes this the boundary — unless the newest round's
	// implement turn ended in a question. That round has not published its head,
	// and its work stands uncommitted in the implementer's checkout, which a
	// restack refuses to rebase over; the restack waits for the round to publish
	// (factoryRoundAwaitsAnswer), while the stack goes on saying one is owed. The
	// new plan is journalled with the decision, exactly as the first stack is, so
	// the effect makes exactly the base the journal names and the steps in
	// between — the draft of a ready pull request, the resume of a parked
	// implementer — carry the state.
	restack := factoryRestackDue(view, i, observed)
	// needPending is a restack that is owed but waits for a need to be ready
	// again. The base the forge reports moved because that need moved it, so a
	// moved base below is that wait, not a change outside factory ownership.
	needPending := false
	if factoryRestackRePlanOwed(i) && factoryRestackRepairBefore(i, len(i.Effects)-1) == nil {
		// The base the restack was to make could not be made and the person
		// has answered the question it raised: the plan goes with the base it
		// could not make, so it is planned again from the needs the journal
		// holds now (factory-polish D5). The derivation re-plans here, before
		// the ownership check below, because the plan that failed is what the
		// delivery pull request's recorded base is read from.
		plan, _, err := factoryStackPlan(view, i)
		switch {
		case errors.Is(err, errFactoryNeedPending):
			// A need is not ready again: the item waits in checking, and the
			// plan is made once the need is (spec §4.3).
			i.State = "checking"
			return i, nil, nil
		case err != nil && view == nil:
			// A caller with no view cannot plan: the scheduler plans with the
			// journal's view, on its own pass.
			return i, nil, nil
		case err != nil:
			// A conflicting need that is still unmerged and owned by the
			// factory waits for its head to move or merge; only settled needs
			// raise the person's question (design C3).
			if id, ok := factoryNeedBlockID(err); ok {
				if waiting := factoryConflictNeedsWaiting(view, []string{id}); len(waiting) > 0 {
					factoryWaitNeedConflict(&i, view, waiting, now)
					return i, nil, nil
				}
			}
			// A need the item builds on is no longer one it can build on: the
			// person's question, raised as the first stack raises it.
			factoryDecision(&i, "need_conflict", factoryNeedBlockReason(view, err), now)
			return i, nil, nil
		case plan.BaseBranch != i.Stack.BaseBranch:
			// The base the item has to stand on is another branch now: the
			// controller retargets the pull request first, and the restack onto
			// that base follows the retarget (spec §4.5). The plan that failed
			// stays on the item until then, so the branch the pull request
			// records is still the one it is read against.
			if i.State == "ready" {
				// A ready pull request is never rewritten under its reviewer or
				// its checks: it returns to draft first, and the retarget and
				// the restack follow the completed draft.
				e := factoryNext(&i, "set_draft", "", 0, now)
				i.State = "checking"
				return i, e, nil
			}
			return i, nil, nil
		default:
			plan.State = factoryStackRestacking
			i.Stack = &plan
			restack = true
		}
	}
	if restack && i.Stack.State != factoryStackRestacking {
		plan, _, err := factoryStackPlan(view, i)
		switch {
		case errors.Is(err, errFactoryNeedPending):
			// A need left the merge the item moved onto and has not reached
			// ready again: the item waits for it, and the restack that rebuilds
			// on it is derived once it is (spec §4.3). Nothing is raised, because
			// there is nothing for a person to answer; the ready pull request
			// steps back to draft below, as it does for a need that left ready.
			restack = false
			needPending = true
		case err != nil && view == nil:
			// A caller with no view — the ready poll, a closed pull request's
			// observation — cannot look a need up, so every need reads as
			// missing and the plan fails for that reason alone. That is not the
			// needs parting: the restack is the scheduler's to plan, with the
			// journal's view, on its own pass. Nothing is derived here.
			return i, nil, nil
		case err != nil:
			// A conflicting need that is still unmerged and owned by the
			// factory waits for its head to move or merge; only settled needs
			// raise the person's question (design C3).
			if id, ok := factoryNeedBlockID(err); ok {
				if waiting := factoryConflictNeedsWaiting(view, []string{id}); len(waiting) > 0 {
					factoryWaitNeedConflict(&i, view, waiting, now)
					return i, nil, nil
				}
			}
			// A need the item builds on is no longer one it can build on: that
			// is the person's question, raised the way the first stack raises it.
			factoryDecision(&i, "need_conflict", factoryNeedBlockReason(view, err), now)
			return i, nil, nil
		case plan.BaseBranch != i.Stack.BaseBranch:
			// The pull request still merges into the branch this item was built
			// on, and the base it has to stand on is another branch now: the
			// controller retargets it first, and the restack onto that base
			// follows the retarget (spec §4.5). Nothing is derived until then,
			// because a restack onto a base the pull request does not record
			// would publish under a merge nobody can read.
			if i.State == "ready" {
				// A ready pull request is never rewritten under its reviewer or
				// its checks: it returns to draft first, and the retarget and
				// the restack follow the completed draft.
				e := factoryNext(&i, "set_draft", "", 0, now)
				i.State = "checking"
				i.History = append(i.History, FactoryEvent{At: now, Kind: factoryEventReadyEvidence, EffectID: e.ID,
					Message: "the ready pull request went back to draft to be retargeted onto the base a need moved to"})
				return i, e, nil
			}
			return i, nil, nil
		default:
			plan.State = factoryStackRestacking
			i.Stack = &plan
		}
	} else if restack {
		i.Stack.State = factoryStackRestacking
	}
	if i.State == "ready" && len(i.PRs) > 0 && i.Decision == nil {
		// A ready pull request that now conflicts with its base is repaired, not
		// revoked: the draft it returns to first is the repair's first step, and
		// the implementer merges the target branch in after it. The head must be
		// the one the journal recorded, so a pull request somebody else pushed to
		// is still a change outside the factory's ownership.
		if target := factoryReadyConflictTarget(i, observed); target != "" && factoryPRMatches(i, *observed.PR) && observed.PR.HeadSHA == i.PRs[len(i.PRs)-1].HeadSHA && factoryReadyNeedsMet(view, i) {
			if factoryConflictCapSpent(i) {
				factoryDecision(&i, "merge_cap", factoryConflictCapReason(i), now)
				return i, nil, nil
			}
			e := factoryNext(&i, "set_draft", "", 0, now)
			i.State = "checking"
			i.History = append(i.History, FactoryEvent{At: now, Kind: factoryEventReadyConflicting, EffectID: e.ID, Message: fmt.Sprintf("delivery PR #%d conflicts with %s; returning it to draft so the implementer can merge %s", observed.PR.Number, factoryTargetBranch(i), target)})
			return i, e, nil
		}
		// A merge the batch declined because the target moved after the
		// checks ran is answered by bringing the branch up to date: the draft
		// is the update's first step, as it is the conflict repair's, and the
		// head must still be the journal's so the update is of the factory's
		// own branch (factory_merge_target.go). A stacked item onto the target
		// is brought up to date by its restack onto the target's head.
		if factoryUpdateOwed(i) && observed.PR != nil && observed.Error == "" && observed.PR.State == "open" && factoryPRMatches(i, *observed.PR) && observed.PR.HeadSHA == i.PRs[len(i.PRs)-1].HeadSHA && factoryReadyNeedsMet(view, i) && (i.Stack == nil || i.Stack.Kind == factoryStackTarget) {
			e := factoryNext(&i, "set_draft", "", 0, now)
			i.State = "checking"
			how := "bring it up to date with " + factoryTargetBranch(i)
			if i.Stack != nil {
				i.Stack.State = factoryStackRestacking
				how = "restack it onto the head of " + factoryTargetBranch(i)
			}
			i.History = append(i.History, FactoryEvent{At: now, Kind: factoryEventReadyTargetMoved, EffectID: e.ID, Message: fmt.Sprintf("delivery PR #%d was checked against an older %s; returning it to draft to %s and run its checks again before it merges", observed.PR.Number, factoryTargetBranch(i), how)})
			return i, e, nil
		}
	}
	if len(i.PRs) > 0 && observed.PR != nil {
		if observed.Error != "" {
			if i.State == "ready" {
				e := factoryNext(&i, "set_draft", "", 0, now)
				i.State = "checking"
				i.History = append(i.History, FactoryEvent{At: now, Kind: factoryEventReadyEvidence, EffectID: e.ID,
					Message: "the ready pull request went back to draft because the observation could not be read: " + observed.Error})
				return i, e, nil
			}
			factoryDecision(&i, "ci_unavailable", "PR or remote evidence unavailable: "+observed.Error, now)
			return i, nil, nil
		}
		p := i.PRs[len(i.PRs)-1]
		// A repair published before the publish recorded the merged target as
		// the PR's base left the old base on the record, and the forge reports
		// the target. That base is the factory's own: the latest round stands
		// on it, and the PR still carries exactly that round's head.
		if factoryRepairBaseUnrecorded(i, p, *observed.PR) {
			i.PRs[len(i.PRs)-1].BaseSHA = observed.PR.BaseSHA
			i.History = append(i.History, FactoryEvent{At: now, Kind: "pr_base_recorded", Message: fmt.Sprintf("delivery PR #%d reports base %s, the target its conflict repair merged; recorded as the PR's base", p.Number, observed.PR.BaseSHA)})
			p = i.PRs[len(i.PRs)-1]
		}
		// A forge reports a pull request's base as the target branch's tip
		// when it last synchronised the pull request, so a publish after the
		// target moved makes it report a new base for an unstacked item. When
		// that is the only difference and the recorded base is an ancestor of
		// the new one, the target advanced: the base is recorded and the item
		// carries on. A retarget, a foreign push, a closed pull request or a
		// base that is not a descendant still falls to the check below.
		if factoryPRBaseAdvanced(i, observed) {
			i.PRs[len(i.PRs)-1].BaseSHA = observed.PR.BaseSHA
			i.History = append(i.History, FactoryEvent{At: now, Kind: "pr_base_advanced", Message: fmt.Sprintf("delivery PR #%d reports base %s, which descends from the recorded base %s: the target branch moved forward; recorded as the PR's base", p.Number, factorySeedShortSHA(observed.PR.BaseSHA), factorySeedShortSHA(p.BaseSHA))})
			p = i.PRs[len(i.PRs)-1]
		}
		// The same difference, with the bridge's git unable to say whether the
		// new base descends (the refresh of its mirror failed, or the commit has
		// not reached it): that is no disproof, so the item waits for a later
		// pass instead of stopping for a person. Only git's own "no" conflicts,
		// and so does a base that stays unproven past the patience, so a bridge
		// whose git is broken for good does not hold the item silently.
		if observed.BaseUnproven && !factoryPRBaseAdvanced(i, observed) {
			if _, ok := factoryBaseAdvanceCandidate(i, *observed.PR, observed.RemoteHead); ok {
				if since, waiting := factoryBaseUnprovenSince(i); !waiting {
					i.History = append(i.History, FactoryEvent{At: now, Kind: "pr_base_unproven", Message: fmt.Sprintf("delivery PR #%d reports base %s, which is not the recorded base %s; git could not yet say whether it descends from it, so the item waits and asks again", p.Number, factorySeedShortSHA(observed.PR.BaseSHA), factorySeedShortSHA(p.BaseSHA))})
					return i, nil, nil
				} else if now.Sub(since) <= factoryBaseProofPatience {
					return i, nil, nil
				}
				// Past the patience the base falls to the check below, as a
				// base git did not prove always has.
			}
		}
		// A head that moved forward from the head the journal recorded — another
		// push on top of the factory's own — is the item's own work, not a change
		// outside factory ownership: the factory adopts it exactly as a person's
		// adopt_head does (design D2), and its checks and a review of it follow
		// from the next boundary. A head that does not descend from the recorded
		// one, or one the bridge's git could not settle, is the person's, and
		// falls to the check below as it always has.
		if factoryPRHeadAdvanced(i, observed) {
			ready := i.State == "ready"
			var before FactoryRound
			if len(i.Rounds) > 0 {
				before = i.Rounds[len(i.Rounds)-1]
			}
			factoryAdoptForwardHead(&i, *observed.PR, now)
			if observed.HeadMergedTarget && len(i.Rounds) > 0 {
				factoryRoundCarryReview(i, &i.Rounds[len(i.Rounds)-1], before)
			}
			p = i.PRs[len(i.PRs)-1]
			if ready {
				// A ready pull request is never rewritten under its checks: the adopted
				// head returns it to draft, and its checks and a review of it follow.
				return i, factoryDeriveAdoptedHeadDraft(&i, now), nil
			}
		}
		// A read of one of the two heads that has not caught up with the factory's
		// own push is waited out rather than read as somebody else's change (spec
		// D1-D4): the wait is journalled once and bounded, and past its patience
		// the difference falls to the ownership check below.
		if factoryForgeBehind(i, observed, now) {
			if since, waiting := factoryForgeBehindSince(i); !waiting {
				i.History = append(i.History, FactoryEvent{At: now, Kind: "pr_head_unsettled", Message: fmt.Sprintf("delivery PR #%d reports head %s and its branch stands on %s, while the factory recorded %s; waiting for the forge to agree", p.Number, factorySeedShortSHA(observed.PR.HeadSHA), factorySeedShortSHA(observed.RemoteHead), factorySeedShortSHA(p.HeadSHA))})
				return i, nil, nil
			} else if now.Sub(since) <= factoryForgeLagPatience {
				return i, nil, nil
			}
		}
		// A stacked item's base is a branch its needs move, and the forge never
		// moves the base it reported, so a difference the stack itself explains
		// — a restack the journal made, or a head the stack records — is not a
		// change outside factory ownership (spec §4.3).
		// The same holds while the repair of a restack git could not apply is
		// owed or under way: the journal moved the item onto the new base itself,
		// and the forge reports the base it last synchronised, which names
		// neither commit. The head, the remote head and the pull request's
		// identity are still compared, so a foreign push or retarget conflicts.
		moved := observed.PR.BaseSHA != "" && observed.PR.BaseSHA != p.BaseSHA && !factoryStackExplainsBase(i, observed.PR.BaseSHA) && !factoryRestackRepairStandsOnBase(i) && !factoryRestackUncleanPending(i)
		if !factoryPRMatches(i, *observed.PR) || observed.PR.State != "open" || moved || observed.RemoteHead != "" && observed.RemoteHead != observed.PR.HeadSHA || i.State != "ready" && observed.PR.HeadSHA != p.HeadSHA {
			if i.State == "ready" {
				return i, factoryDeriveOwnershipDraft(&i, now, fmt.Sprintf("delivery PR #%d changed identity, branch, base or remote head outside factory ownership; returning it to draft before the person answers", observed.PR.Number)), nil
			}
			if !(moved && (restack || needPending)) {
				reason := "PR identity, branch, base, or remote head changed outside factory ownership"
				if diff := factoryOwnershipDifference(i, observed); diff != "" {
					reason += ": " + diff
				}
				factoryDecision(&i, "conflict", reason, now)
				return i, nil, nil
			}
		}
		// An adoption made before it moved the round left the round on a head
		// the pull request no longer carries: the round follows the head the
		// adoption named, so the checks and the reviewer read the right commit.
		if i.State != "ready" && observed.PR.HeadSHA == p.HeadSHA {
			factoryRealignAdoptedRound(&i, now)
		}
	}
	if i.State == "ready" {
		if len(i.PRs) == 0 {
			return i, nil, fmt.Errorf("factory: ready item has no PR")
		}
		if !factoryReadyNeedsMet(view, i) {
			// A need that leaves ready takes the dependent's readiness with it
			// (spec §4.4): the delivery PR returns to draft and the item waits,
			// so nothing can be merged ahead of the need it was built on. The
			// journal records which need, and the completed draft returns to
			// checking rather than raising a conflict.
			e := factoryNext(&i, "set_draft", "", 0, now)
			i.State = "checking"
			i.History = append(i.History, FactoryEvent{At: now, Kind: "needs_pending", EffectID: e.ID, Message: factoryNeedsPendingMessage(view, i)})
			return i, e, nil
		}
		if i.Stack != nil && i.Stack.State == factoryStackRestacking {
			// A restack is owed and a ready pull request must not be rewritten
			// under its reviewer or its checks: it returns to draft first, and
			// the restack follows (spec §4.3).
			e := factoryNext(&i, "set_draft", "", 0, now)
			i.State = "checking"
			return i, e, nil
		}
		if observed.PR != nil && observed.PR.HeadSHA != i.PRs[len(i.PRs)-1].HeadSHA {
			// The head moved without a proven forward descent (a rewrite, or one
			// git could not settle): the person's to adopt, so the draft's
			// completion raises the ownership conflict and admits an adoption
			// (design D2).
			return i, factoryDeriveOwnershipDraft(&i, now, fmt.Sprintf("delivery PR #%d stands on head %s outside factory ownership; returning it to draft before the person answers", observed.PR.Number, factorySeedShortSHA(observed.PR.HeadSHA))), nil
		}
		if len(i.Rounds) > 0 && factoryRoundReviewOfAnOlderHead(i, i.Rounds[len(i.Rounds)-1]) {
			// The head the ready pull request stands on is one an adoption moved the
			// item onto, and the round's review is of the head the adoption replaced.
			// The pull request goes back to draft, and that head's checks and a review
			// of it run before it merges, exactly as a person's adoption's do (design
			// D2): the adopted head is the round's head, so the comparison above reads
			// it as such rather than stopping the item a second time as "PR revision
			// changed after review". Nothing was revoked, so no decision is raised.
			return i, factoryDeriveAdoptedHeadDraft(&i, now), nil
		}
		if observed.PR == nil || observed.CI == nil {
			e := factoryNext(&i, "set_draft", "", 0, now)
			i.State = "checking"
			i.History = append(i.History, FactoryEvent{At: now, Kind: factoryEventReadyEvidence, EffectID: e.ID,
				Message: "the ready pull request went back to draft because the observation carried no pull request or no checks"})
			return i, e, nil
		}
		expected, acknowledged := factoryRequiredChecks(i)
		ciState, _ := EvaluateFactoryCI(*observed.CI, expected, acknowledged)
		if observed.CI.HeadSHA != i.PRs[len(i.PRs)-1].HeadSHA || ciState != "passed" {
			e := factoryNext(&i, "set_draft", "", 0, now)
			i.State = "checking"
			i.History = append(i.History, FactoryEvent{At: now, Kind: factoryEventReadyEvidence, EffectID: e.ID,
				Message: fmt.Sprintf("the ready pull request went back to draft because its checks are %s on head %s", ciState, factorySeedShortSHA(observed.CI.HeadSHA))})
			return i, e, nil
		}
		return i, nil, nil
	}
	last := factoryLastEffect(i)
	kind := ""
	role := ""
	round := 0
	// conflictRepair is the target branch commit a repair derived by this
	// pass merges, and base is the commit a round derived by this pass stands
	// on instead of the previous round's.
	conflictRepair := ""
	base := ""
	// prePushRepair is set when the pass derives the implementer's answer to a
	// failed pre-push check: that answer is the round the item already has, so
	// no round is spent and the allowance is never consulted (design C4).
	prePushRepair := false
	// rewindRepair is set when the pass derives the implementer's turn that
	// catches its checkout up after a publication was refused for a rewind: the
	// round published nothing, so that turn is the round's own work and spends
	// no round, exactly as a pre-push failure's answer does.
	rewindRepair := false
	// resumeTo names the step a resume derived for a parked worker continues
	// into when it is not the generic implementer continuation, such as the
	// describe step that rewrites a whole-change description.
	resumeTo := ""
	// directCI is the evidence a direct CI repair is routed on by this pass: the
	// effect derived below carries it, so a dedicated repair resume and the
	// implementation that consumes the shortcut both name what they answer
	// (direct CI repair D2).
	var directCI *FactoryDirectCIRepair
	// restack stays true while a restack is owed, so everything that reads the
	// stack's news (the moved base above, the draft of a ready pull request)
	// treats a deferred restack as the owed one it is. Only the derivation of
	// the effect waits: the answered question resumes the implementer, its
	// implement turn publishes the round, and the restack follows it. A restack
	// that refused on its own precondition (recovery settled it as a definite
	// refusal) waits the same way: the implementer's round commits or sets its
	// uncommitted work aside first, and the restack follows once it publishes.
	restackDeferred := restack && (factoryRoundAwaitsAnswer(i) || factoryRestackRefusedUncleanSettled(i))
	if restack && !restackDeferred {
		// The restack comes before every step of the ordinary sequence: the
		// item's own commits are replayed onto the base its needs moved to, and
		// only then does anything run on them (spec §4.3).
		kind, role = "restack", "implementer"
	} else if last == nil {
		if i.State != "queued" {
			return i, nil, nil
		}
		if len(i.Needs) > 0 && i.Stack == nil {
			// A queued item with needs starts on a base its needs decide, and
			// the scheduler fixes that base first (spec §4.2): nothing is
			// derived here until it exists.
			return i, nil, nil
		}
		kind = "spawn"
		role = "implementer"
	} else {
		switch last.Kind {
		case "verify_criteria":
			if last.Outcome == nil || !last.Outcome.Confirmed {
				i.State = "checking"
				return i, nil, nil
			}
			// The criteria were evaluated against the candidate: readiness is
			// derived again and the central gate decides whether it may go
			// ahead (design D4).
			kind = "set_ready"
			role = ""
		case "stack":
			if last.Outcome != nil && last.Outcome.Error != "" {
				// A base that could not be made is a question for the person:
				// the item starts nothing until it is answered.
				return i, nil, nil
			}
			kind = "spawn"
			role = "implementer"
			if step := factoryUnpublishedRoundStep(i); step != "" {
				// An unpublished round with a live implementer is carried by a
				// restack or a publish, never a spawn (spec D4).
				kind = step
			}
		case "spawn":
			if last.Outcome != nil && last.Outcome.Error != "" {
				// A failed spawn made no worker, so the retry spawns again:
				// moving on would hand the next step a worker that is not
				// there.
				kind = "spawn"
				role = last.WorkerRole
				if role == "implementer" {
					if step := factoryUnpublishedRoundStep(i); step != "" {
						// The item has an unpublished round and its implementer
						// still has its checkout: the retry carries the round
						// instead of spawning over it (spec D3, D4).
						kind = step
					}
				}
			} else if last.WorkerRole == "implementer" && !factoryPROnBranch(i) {
				// The new branch has no pull request of the item's own yet
				// (factoryPROnBranch), so it is seeded as a first run's is.
				kind = "seed"
				role = "implementer"
			} else if last.WorkerRole == "reviewer" {
				kind = "review"
				role = "reviewer"
			} else {
				kind = "implement"
				role = "implementer"
				if last.DirectCIRepair != nil {
					// A direct CI repair spawned a fresh implementer on a
					// new route: the evidence rides the spawn to the
					// implementation its new worker opens, so the repair is
					// still validated and still consumes the one shortcut.
					directCI = last.DirectCIRepair
				}
			}
		case "seed":
			if last.Outcome != nil && last.Outcome.Error != "" && factoryWorker(i, "implementer") == nil {
				// A seed refused for want of a worker is retried by making
				// one first; retrying the seed alone would be refused again.
				kind = "spawn"
			} else if last.Outcome != nil && last.Outcome.Error != "" {
				kind = "seed"
			} else {
				kind = "publish"
			}
			role = "implementer"
		case "implement":
			if last.Outcome != nil && last.Outcome.Report != nil && last.Outcome.Report.Outcome == "needs_input" {
				kind = "implement"
				role = "implementer"
			} else if last.Outcome != nil && last.Outcome.Report != nil && last.Outcome.Report.Outcome == "partial" {
				// A hand-back: the implementer said what is left and committed
				// what it finished, so the same session continues in a new
				// round against the unpublished checkout. Nothing is published
				// until a turn reports the plan finished.
				kind = "implement"
				role = "implementer"
			} else if last.Outcome != nil && last.Outcome.Error != "" && factoryWorker(i, "implementer") == nil {
				// A turn that failed and left no implementer behind — the worker
				// was refused, or its process is gone — is retried by making one
				// first: the same turn alone would be refused for want of it.
				kind = "spawn"
				role = "implementer"
			} else if last.Outcome != nil && last.Outcome.Error != "" {
				// A turn that failed published nothing: it was refused, its
				// worker was gone, or its process died mid-turn. The next step is
				// that same round again, never a publish of a branch the turn
				// never touched. A route the current approval moved is a fresh
				// worker's job, exactly as it is for a failed review.
				if len(i.Approvals) > 0 && last.ApprovalRevision != i.Approvals[len(i.Approvals)-1].Revision && factoryImplementerRouteChanged(i) {
					kind = "spawn"
				} else {
					kind = "implement"
				}
				role = "implementer"
			} else {
				kind = "publish"
				role = "implementer"
			}
		case "publish":
			if last.Outcome != nil && last.Outcome.StopReason == factoryPrePushFailed {
				// The check the host can run failed, so nothing was pushed: the
				// implementer answers it in the round it is already in, and no
				// round is spent (design C4). Reaching the decision case, the
				// item waits for a person instead.
				kind = "implement"
				role = "implementer"
				prePushRepair = true
				round = len(i.Rounds)
			} else if last.Outcome != nil && last.Outcome.Error != "" {
				if last.FailureCode == factoryFailurePublishRewind {
					// The publication was refused because the checkout
					// stands behind the delivery branch: the implementer
					// catches it up in the round it is already in, rather
					// than publishing the same stale head again.
					kind = "implement"
					role = "implementer"
					rewindRepair = true
				} else {
					// A publish that definitely did not land is published
					// again, exactly as a failed seed is seeded again:
					// moving on would park an item whose head never
					// reached the remote.
					kind = "publish"
					role = "implementer"
				}
			} else if !factoryPROnBranch(i) {
				// The branch has no pull request of the item's own yet, so one
				// is opened for it as a first run's is. A merged pull request a
				// new_pr delivery choice left behind on the old branch is not
				// one (factoryPROnBranch); for an item that never changed
				// branch this is the answer len(i.PRs) == 0 always gave.
				kind = "create_pr"
			} else {
				kind = "park"
				role = "implementer"
			}
		case "restack":
			if last.Outcome != nil && last.Outcome.Error != "" {
				if last.Outcome.BaseSHA == "" {
					if factoryRestackRefusedUncleanSettled(i) {
						// A restack that refused on its own precondition and
						// changed nothing (recovery settled it as a definite
						// refusal): it is not retried over the same
						// uncommitted work, and the implementer's round comes
						// first, which commits or sets its own work aside,
						// with the restack following once it has published.
						kind = "implement"
						role = "implementer"
						break
					}
					if restackDeferred {
						// A restack that refused over the unfinished round's
						// work (recovery settled it as one that never ran) is
						// owed after the round, not instead of it: the round
						// goes on with the answer it was given, and the restack
						// follows once it has published.
						kind = "implement"
						role = "implementer"
						break
					}
					if factoryRestackRepairBefore(i, len(i.Effects)-1) != nil {
						// A restack that refused before it changed anything
						// (recovery settled it) while an earlier restack's
						// conflict is still owed its repair: the repair is the
						// next work, as it was before the refused restack.
						kind = "implement"
						role = "implementer"
						break
					}
					// The base could not be made: the derivation re-plans the
					// stack before the ownership check, off the plan the
					// failed restack kept (factoryRestackRePlanOwed), so a
					// pass that reaches this one has no plan to re-plan from.
					// The decision the effect raised is the person's to
					// answer.
					return i, nil, nil
				}
				// A rebase that git could not apply is the implementer's turn,
				// on the new base and naming the paths it could not replay
				// (spec §4.3).
				kind = "implement"
				role = "implementer"
				break
			}
			// The restacked head is published, so the item waits for CI on it
			// exactly as it does after a publish.
			kind = "park"
			role = "implementer"
		case "update":
			if last.Outcome != nil && last.Outcome.StopReason == factoryPrePushFailed {
				// The check the host can run failed on the merged tree, so
				// nothing was pushed and the merge was undone: the implementer
				// answers it in the round it is already in, and no round is
				// spent (design C4). Reaching the decision case, the item waits
				// for a person instead.
				kind = "implement"
				role = "implementer"
				prePushRepair = true
				round = len(i.Rounds)
				break
			}
			if _, ok := factoryUpdateConflict(last); ok {
				// A merge of the target git could not make is the
				// implementer's conflict repair, on the target it tried to
				// merge (factory_merge_target.go).
				kind = "implement"
				role = "implementer"
				break
			}
			if last.Outcome != nil && last.Outcome.Error != "" {
				// The update refused before it changed anything; the
				// decision it raised is the person's to answer.
				return i, nil, nil
			}
			// The updated head is published, so the item waits for CI on it
			// exactly as it does after a publish or a restack.
			kind = "park"
			role = "implementer"
		case "create_pr", "resume":
			// A changed worker route must not continue the previous worker on
			// its previous route, so the rule that chooses between a fresh
			// spawn and a continuation is consulted here too. A resume that
			// already carries the current approval revision was opened under
			// the new route — the operator-attested fresh resume — so it
			// continues.
			if last.Kind == "resume" && last.ResumeTo == "describe" {
				kind = "describe"
				role = "implementer"
			} else if last.Kind == "resume" && last.WorkerRole == "implementer" && factoryUpdateAwaited(i) {
				// The implementer was reopened for the update its draft began:
				// the update runs now, merging the target's current head.
				target := strings.TrimSpace(observed.TargetHead)
				if observed.PR == nil || observed.PR.State != "open" || observed.Error != "" || target == "" {
					i.State = "checking"
					return i, nil, nil
				}
				kind, role, base = "update", "implementer", target
			} else if last.Kind == "resume" && last.WorkerRole == "reviewer" {
				if len(i.Approvals) > 0 && last.ApprovalRevision != i.Approvals[len(i.Approvals)-1].Revision && factoryReviewerRouteChanged(i, last.ApprovalRevision) {
					kind = "spawn"
					role = "reviewer"
				} else if to := factoryParkedResumeTo(i); to != "" {
					kind = to
					role = factoryStepRole(to)
				} else {
					kind = "review"
					role = "reviewer"
				}
			} else if last.Kind == "resume" && last.DirectCIRepair != nil {
				// The dedicated repair resume is bound to the source head,
				// approval and route it was opened on (direct CI repair D2).
				// It is evaluated before the route-changed rule below: a
				// route-only approval revision after the repair resume must
				// never spawn an unvalidated round two that drops the payload
				// and leaks the raw failure log. The continuation revalidates
				// that evidence, and the item returns to the park boundary for
				// a fresh routing decision when the evidence moved or the
				// implementer route changed.
				if len(i.Approvals) > 0 && !factoryImplementerRouteChanged(i) {
					conf := i.Approvals[len(i.Approvals)-1].Config
					if payload, ok := factoryDirectCIRepairContinue(i, *last, observed, conf); ok {
						kind = "implement"
						role = "implementer"
						directCI = payload
						break
					}
				}
				kind = "park"
				role = "implementer"
			} else if last.Kind == "resume" && len(i.Approvals) > 0 && last.ApprovalRevision != i.Approvals[len(i.Approvals)-1].Revision && factoryImplementerRouteChanged(i) {
				kind = "spawn"
				role = "implementer"
			} else if to := factoryParkedResumeTo(i); last.Kind == "resume" && to != "" {
				// The resume followed the park that handed this item to the
				// person, so it continues into the step the wait interrupted
				// (spec §3.3).
				kind = to
				role = factoryStepRole(to)
				if kind == "restack" && restackDeferred {
					// A park journalled before the round published recorded
					// the restack as the step it would continue into; the
					// round the answer unblocks comes first.
					kind = "implement"
				}
			} else {
				kind = "implement"
				role = "implementer"
				if factoryPublishRewindRefused(i) {
					// The resume was the implementer's: the newest
					// publication was refused for a rewind, so the turn it
					// resumes into catches the checkout up in the round the
					// item already has.
					rewindRepair = true
				}
			}
		case "park", "rerun", "freshrun":
			// A completed re-run waits on the same join the reviewer's park
			// does: the round's checks are read again, and a pass clears the
			// failure while a second failure sends the item back (design D6).
			// A fresh run waits the same way: a forge that could not ask for
			// one is recorded skipped, and the round's checks are read again
			// (design D6, fresh-ci-run).
			if last.ResumeTo != "" && last.ResumeTo != "park" && last.ResumeTo != "resume" {
				// A park that handed the item to the person: the step it was
				// waiting for is the step it continues into once the decision
				// is cleared. A park or a resume of its own worker is the
				// parked state itself, which the rules below already continue.
				kind = last.ResumeTo
				if kind == "spawn" {
					// A spawn over an unpublished round is answered by the step
					// the round is owed (spec D3, D4).
					if step := factoryUnpublishedRoundStep(i); step != "" {
						kind = step
					}
				}
				if kind == "restack" && restackDeferred {
					// The round the answer unblocks comes before the restack
					// the park recorded.
					kind = "implement"
				}
				role = factoryStepRole(kind)
				break
			}
			if last.WorkerRole == "implementer" && last.ResumeTo == "" && factoryRoundUnpublished(i) {
				// The round's head never reached the remote, so the checks a
				// park would wait on do not exist: the implementer publishes
				// its round instead of parking on an unpublished head.
				kind = "publish"
				role = "implementer"
				i.History = append(i.History, FactoryEvent{At: now, Kind: "round_unpublished", Message: "the round's head is not the pull request's; publishing it"})
				break
			}
			if last.ResumeTo == "" && last.WorkerRole == "implementer" && factoryParkedWaiting(i, *last) && !factoryRoundAwaitsReview(i) {
				// A legacy parked_waiting park whose ResumeTo was left empty
				// (for example, parked on no_progress, not_converging, or
				// exhausted before parkWaiting simulated a retry grant) is a
				// wait park, never a post-publish park waiting for CI/review.
				//
				// A park whose newest round published a head no review has
				// read is not one of those: parkWaiting records an empty
				// ResumeTo there too, because the step after a publish waits
				// on the round's checks and derives nothing from the empty
				// observation factoryResumeTo passes. That park joins the
				// ordinary post-publish rule below — read the checks, then the
				// reviewer — rather than opening a round with nothing to
				// repair.
				if len(i.Rounds) > 0 {
					r := i.Rounds[len(i.Rounds)-1]
					if r.Review != nil && r.Review.Outcome == "complete" && factoryRevisionCurrent(i, r.ApprovalRevision) && factoryRoundReviewClears(i, r) && factoryRoundCIState(i, r) == "passed" {
						kind = "set_ready"
						role = ""
						break
					}
				}
				kind = "implement"
				role = "implementer"
				break
			}
			if last.WorkerRole == "implementer" {
				if len(i.Rounds) == 0 {
					// A stacked item is seeded, published and given its draft
					// pull request on its need's branch before any round, so a
					// park the implementer made on such an item (after a
					// restack, or while waiting on a decision) is not a park
					// after a published round: there is nothing for CI or a
					// reviewer to read yet. The implementer resumes into its
					// first round, standing on the base the restack recorded
					// as the item's own (factoryRoundBase reads it).
					kind = "implement"
					role = "implementer"
					break
				}
				if i.Rounds[len(i.Rounds)-1].HeadSHA == "" {
					// A pause cancelled the turn before the round had a head,
					// and the stop parked its worker. There is nothing for a
					// check or a reviewer to read, so the wait below would
					// never end: the implementer goes on with the round.
					kind = "implement"
					role = "implementer"
					break
				}
				if factoryRoundUnpublished(i) {
					// Safety net: a round whose head the pull request does not
					// stand on resumes into publish rather than waiting on
					// checks for a head the remote never received.
					kind = "publish"
					role = "implementer"
					i.History = append(i.History, FactoryEvent{At: now, Kind: "round_unpublished", Message: "the round's head is not the pull request's; publishing it"})
					break
				}
				r := &i.Rounds[len(i.Rounds)-1]
				if observed.CI != nil && observed.CI.HeadSHA == r.HeadSHA {
					factoryRoundAdoptCI(r, observed.CI)
				}
				// A delivery PR that conflicts with its target branch gets no
				// workflow run from the forge, so what the factory is waiting
				// for would never come. That is checked before the wait, and
				// before the wait's timeout, which is a question for a person
				// the repair can answer. A conflict seen while a review or a
				// check result for the current head is in flight is recorded
				// and waits; the next round carries the merge (design D3).
				conflictTarget := factoryConflictResumeTarget(i, observed)
				evidence := r.CI != nil && r.CI.HeadSHA == r.HeadSHA
				if !evidence && conflictTarget == "" {
					i.State = "checking"
					if factoryStackedConflictPersists(i, observed) {
						factoryDecision(&i, "restack_conflict", factoryStackedConflictReason(i, observed), now)
					}
					return i, nil, nil
				}
				conf := i.Approvals[len(i.Approvals)-1].Config
				ciState := "waiting"
				if evidence {
					expected, acknowledged := factoryRequiredChecks(i)
					ciState = factoryRoundEvaluateCI(*r, conf, expected, acknowledged, now)
				}
				switch ciState {
				case "passed", "failed":
					// A carried review answers for the patches, not for checks
					// that failed on the new base: those are a reviewer's to
					// read and a repair's to answer, as on any other head.
					if ciState == "passed" && (factoryReviewCarried(i) || factoryRoundReviewed(i, *r)) {
						if conflictTarget != "" {
							// The review the restack carried is clean and describes
							// this head: with nothing in flight, the conflict is the
							// merge-only round (design D3).
							if factoryConflictCapSpent(i) {
								factoryDecision(&i, "merge_cap", factoryConflictCapReason(i), now)
								return i, nil, nil
							}
							kind = "resume"
							role = "implementer"
							conflictRepair = conflictTarget
							break
						}
						// The restack replayed the reviewed patches onto the new
						// base, so the review the item already had describes this
						// head (spec §4.3); the same holds after a describe step
						// parked the implementer again on an already reviewed
						// round.
						kind = "set_ready"
						role = ""
						break
					}
					if conflictTarget != "" {
						// The checks have answered and a review is about to run:
						// the conflict is recorded and waits for it (design D3).
						factoryRecordPendingConflict(&i, conflictTarget, now)
					}
					if conflictTarget == "" && factoryRoundRepairOwed(i, *r) {
						// The review carried onto this head sends it back: one
						// repair answers its findings and any failed check, and
						// no reviewer reads the same patches again.
						kind = "resume"
						role = "implementer"
						break
					}
					if ciState == "failed" {
						// The failed checks join the same target wait the
						// reviewer's park boundary uses: a failure the target
						// branch's head also has waits on the target, and a
						// re-run or stale run keeps the existing reviewer
						// confirmation path instead of spending the
						// one-per-approval direct repair allowance. Only
						// evidence that owes no confirmation takes the direct
						// CI repair shortcut; confirmation this pass cannot
						// perform now (an unavailable forge capability or a
						// deferred request) is not "not owed" either, and keeps
						// the existing reviewer path.
						wait, step := factoryRoundConfirmFailedCI(&i, r, observed, now)
						if wait {
							return i, nil, nil
						}
						if step == "" {
							// A clear Go test failure on this head is the approved
							// implementer's to repair before a review is commissioned
							// (direct CI repair D2): derive the ordinary implement step
							// through its usual gates, carrying the compact evidence.
							// Only one direct repair is consumed per approval revision,
							// and any uncertainty keeps the existing reviewer path.
							if payload, ok := factoryDirectCIRepairFor(i, *r, observed, conf); ok {
								kind = "implement"
								role = "implementer"
								directCI = payload
								break
							}
						}
					}
					kind = "spawn"
					role = "reviewer"
				case "waiting":
					if conflictTarget != "" && factoryCIPendingForHead(r.CI, r.HeadSHA) {
						// A check on this head is still running: hold the conflict
						// resume for its result, record it, and let the next round
						// carry it (design D3).
						factoryRecordPendingConflict(&i, conflictTarget, now)
						conflictTarget = ""
					}
					if conflictTarget != "" {
						if factoryConflictCapSpent(i) {
							factoryDecision(&i, "merge_cap", factoryConflictCapReason(i), now)
							return i, nil, nil
						}
						kind = "resume"
						role = "implementer"
						conflictRepair = conflictTarget
						break
					}
					if factoryStackedConflictPersists(i, observed) {
						factoryDecision(&i, "restack_conflict", factoryStackedConflictReason(i, observed), now)
						return i, nil, nil
					}
					// The wait is for the checks of the head the item last pushed:
					// a publish, or a restack or update that published a new head.
					// Counting from an earlier publish would spend the whole wait
					// before the checks of a head pushed a moment ago could start,
					// and the wait is the same whether or not a reviewer is already
					// reading that head beside its checks.
					factoryNoteChecksWait(&i, *r, conf, now)
					if factoryReviewCarried(i) || factoryRoundRepairOwed(i, *r) {
						// The restack replayed the reviewed patches onto the new
						// base, so the review the item already had describes this
						// head and nothing is reviewed again: readiness waits on
						// the checks alone (spec §4.3).
						i.State = "checking"
						return i, nil, nil
					}
					// The reviewer reads the round's diff and the plan, and never
					// the checks (design C3, finding 3), so it starts on the head
					// the factory just pushed: from here the review's time and the
					// checks' run beside each other rather than one after the
					// other (design C3, decision 1).
					kind = "spawn"
					role = "reviewer"
				default:
					if ciState == "blocked" {
						wait, step := factoryRoundConfirmBlockedCI(&i, r, observed, now)
						if wait {
							return i, nil, nil
						}
						if step == "rerun" {
							kind, role = "rerun", ""
							break
						}
					}
					// The reason is shared with factoryStopCause, which classifies
					// it as `checks_blocked`: a cancelled, skipped or timed-out
					// required check is not a forge that cannot be reached, and a
					// person must be told the one thing they can act on.
					factoryDecision(&i, "ci_unavailable", factoryChecksBlockedReason, now)
					return i, nil, nil
				}
			} else {
				// The reviewer parked after reading a published round, and the
				// checks that ran beside it are what this join is on: the round's
				// review has reported, and the item continues when the forge has
				// answered for the same head (design C3, decision 2). The revision
				// the round ran under is read the way every other surface reads
				// one: an approval the item has since amended supersedes both the
				// review and the evidence, while one that only moved a route still
				// describes the approved work (design C2 of the routing spec).
				if len(i.Rounds) == 0 {
					return i, nil, fmt.Errorf("factory: no round after reviewer park")
				}
				if len(i.Approvals) == 0 {
					return i, nil, fmt.Errorf("factory: no approval after reviewer park")
				}
				// The reviewer read this head while its checks were still running,
				// so the round's evidence is copied here as it is after a publish:
				// the join below is on what the forge says now, not on what it said
				// when the reviewer started (design C3, decision 2).
				r := &i.Rounds[len(i.Rounds)-1]
				if observed.CI != nil && observed.CI.HeadSHA == r.HeadSHA {
					factoryRoundAdoptCI(r, observed.CI)
				}
				conf := i.Approvals[len(i.Approvals)-1].Config
				if !factoryRevisionCurrent(i, r.ApprovalRevision) {
					// The review and the checks answer the plan this round ran
					// under, and that plan is no longer the item's: a replacement
					// or an amendment supersedes both, so the item continues under
					// the current approval instead of waiting on them. A revision
					// that only moved a route leaves the approved plan and spec
					// byte-identical (factory-recovery-routing-spec.md D6), so it
					// supersedes neither and this join goes on.
					if factoryImplementerRouteChanged(i) {
						kind = "spawn"
					} else {
						kind = "resume"
					}
					role = "implementer"
					break
				}
				evidence := r.CI != nil && r.CI.HeadSHA == r.HeadSHA
				ciState := "waiting"
				if evidence {
					expected, acknowledged := factoryRequiredChecks(i)
					ciState = factoryRoundEvaluateCI(*r, conf, expected, acknowledged, now)
				}
				if ciState != "failed" && r.TargetWait != nil {
					factoryRoundClearTargetWait(&i, r, now, "the round's checks no longer fail; the wait on the target ends")
				}
				// A delivery PR that conflicts with its target gets no workflow run
				// from the forge, so the checks this join waits for would never
				// come: the repair that merges the target is derived here, exactly
				// as it is before the reviewer runs (spec §4.3). It is the one
				// repair, and it carries the review's findings too. A conflict
				// seen while a check for the current head is still running waits
				// for its result; the journal records it so the next round
				// carries the merge (design D3).
				conflictTarget := factoryConflictResumeTarget(i, observed)
				if conflictTarget != "" && ciState == "waiting" && factoryCIPendingForHead(r.CI, r.HeadSHA) {
					factoryRecordPendingConflict(&i, conflictTarget, now)
					i.State = "checking"
					factoryNoteChecksWait(&i, *r, conf, now)
					return i, nil, nil
				}
				if conflictTarget != "" {
					if factoryConflictCapSpent(i) {
						factoryDecision(&i, "merge_cap", factoryConflictCapReason(i), now)
						return i, nil, nil
					}
					kind = "resume"
					role = "implementer"
					conflictRepair = conflictTarget
				} else {
					switch ciState {
					case "waiting":
						if factoryStackedConflictPersists(i, observed) {
							factoryDecision(&i, "restack_conflict", factoryStackedConflictReason(i, observed), now)
							return i, nil, nil
						}
						// The review has reported and the checks have not: the item
						// waits for them, and the one repair that follows carries both
						// the findings and the failures (design C3, decisions 2 and 3).
						// A repair started on the review alone would be followed by a
						// second one answering the checks.
						i.State = "checking"
						factoryNoteChecksWait(&i, *r, conf, now)
						return i, nil, nil
					case "blocked", "unavailable":
						if ciState == "blocked" {
							wait, step := factoryRoundConfirmBlockedCI(&i, r, observed, now)
							if wait {
								return i, nil, nil
							}
							if step == "rerun" {
								kind, role = "rerun", ""
								break
							}
						}
						// A required check that was cancelled, skipped or timed out is
						// not a repair the implementer can make, and it is the same
						// question it was before the reviewer ran: a person is told the
						// one thing they can act on.
						factoryDecision(&i, "ci_unavailable", factoryChecksBlockedReason, now)
						return i, nil, nil
					}
					if ciState == "failed" {
						wait, step := factoryRoundConfirmFailedCI(&i, r, observed, now)
						if wait {
							return i, nil, nil
						}
						if step != "" && step != factoryConfirmStepUnavailable {
							kind, role = step, ""
						}
					}
					if kind != "rerun" && kind != "freshrun" {
						switch {
						case ciState == "passed" && factoryRoundReviewed(i, *r):
							// Both clear on the head the round stands on: nothing is left
							// for a repair to answer.
							kind = "set_ready"
							role = ""
						case factoryRoundReviewOfAnOlderHead(i, *r):
							// The head moved while the reviewer was reading it, and no
							// restack carried that review across: it describes a head the
							// item has left, so it neither marks this one ready nor is
							// repaired. The head the round stands on is reviewed instead
							// (design C3, decision 4).
							kind = "review"
							role = "reviewer"
						case ciState == "passed" && r.Review == nil:
							// The checks pass on the head the round stands on, and no
							// review describes it yet: the reviewer reads it next.
							kind = "review"
							role = "reviewer"
						case r.ApprovalRevision != i.Approvals[len(i.Approvals)-1].Revision && factoryImplementerRouteChanged(i):
							kind = "spawn"
							role = "implementer"
						default:
							// A failed check, or findings a repair has to answer: one round
							// answering both, exactly as the plan's repair turn always did.
							kind = "resume"
							role = "implementer"
						}
					}
				}
			}
		case "review":
			if last.Outcome != nil && (last.Outcome.Error != "" || (last.Outcome.Report != nil && last.Outcome.Report.Outcome != "complete")) {
				// A review that failed, returned an invalid report, or asked
				// needs_input did not finish reviewing: keep the step at review
				// (or spawn a fresh reviewer if its route changed under a new
				// approval revision) rather than parking it as if complete.
				if len(i.Approvals) > 0 && last.ApprovalRevision != i.Approvals[len(i.Approvals)-1].Revision && factoryReviewerRouteChanged(i, last.ApprovalRevision) {
					kind = "spawn"
					role = "reviewer"
					break
				}
				kind = "review"
				role = "reviewer"
				break
			}
			if n := len(i.Rounds); n > 0 && factoryReviewOwesAnswersOnly(i, i.Rounds[n-1]) && !factoryReviewAskedAgain(i, len(i.Effects)-1) {
				// The review says nothing about an earlier finding it was asked
				// about. Silence is neither a fix nor a fault, so the reviewer is
				// asked again on the same head before a builder is sent.
				kind = "review"
				role = "reviewer"
				break
			}
			kind = "park"
			role = "reviewer"
		case "describe":
			if last.Outcome != nil && (last.Outcome.Error != "" || (last.Outcome.Report != nil && last.Outcome.Report.Outcome != "complete")) {
				// A describe turn that failed, returned an invalid report or
				// asked needs_input did not finish describing: continue
				// describe once the person answers instead of parking.
				kind = "describe"
				role = "implementer"
			} else {
				// The description is written; park the implementer the describe
				// turn used, as a publish does, so the item holds no lane while
				// the already reviewed round reaches the ready step.
				kind = "park"
				role = "implementer"
			}
		case "set_ready":
			if last.Outcome != nil && last.Outcome.Confirmed && last.Outcome.Error == "" && factoryRevisionCurrent(i, last.ApprovalRevision) {
				i.State = "ready"
				return i, nil, nil
			}
			if w := factoryWorker(i, "implementer"); w != nil && w.Parked {
				kind = "resume"
				role = "implementer"
			} else {
				kind = "implement"
				role = "implementer"
			}
		case "set_draft":
			if step, ok := factoryDraftForWork(i, last.ID); ok && last.Outcome != nil && last.Outcome.Confirmed && last.Outcome.Error == "" {
				// The draft was the first step of the step the item owes: the
				// pull request is a draft now, so that step is derived again,
				// exactly as it would have been had it been one already.
				kind = step
				role = factoryStepRole(step)
				if kind == "update" {
					target := strings.TrimSpace(observed.TargetHead)
					if observed.PR == nil || observed.PR.State != "open" || observed.Error != "" || target == "" {
						i.State = "checking"
						return i, nil, nil
					}
					base = target
				}
				break
			}
			if factoryDraftForConflict(i, last.ID) && last.Outcome != nil && last.Outcome.Confirmed && last.Outcome.Error == "" {
				// The ready pull request is a draft so that the implementer can
				// merge the target branch into it. The repair needs the target
				// head the forge's conflict was about, and an observation that
				// could not read it waits rather than guessing.
				target := strings.TrimSpace(observed.TargetHead)
				if observed.PR == nil || observed.PR.State != "open" || observed.Error != "" || target == "" {
					i.State = "checking"
					return i, nil, nil
				}
				if factoryConflictCapSpent(i) {
					factoryDecision(&i, "merge_cap", factoryConflictCapReason(i), now)
					return i, nil, nil
				}
				kind = "resume"
				role = "implementer"
				conflictRepair = target
				break
			}
			if factoryDraftForUpdate(i, last.ID) && last.Outcome != nil && last.Outcome.Confirmed && last.Outcome.Error == "" && i.Stack == nil {
				// The ready pull request is a draft so that the factory can
				// bring it up to date with the target that moved. The update
				// merges the target's head as the remote has it now, and an
				// observation that could not read it waits rather than
				// guessing. A parked implementer is reopened first (below).
				target := strings.TrimSpace(observed.TargetHead)
				if observed.PR == nil || observed.PR.State != "open" || observed.Error != "" || target == "" {
					i.State = "checking"
					return i, nil, nil
				}
				kind, role, base = "update", "implementer", target
				break
			}
			if _, ok := factoryDraftForNeeds(i, last.ID); ok {
				// The draft was the ready pull request stepping back for a need
				// (spec §4.4): it goes ready again the moment every need is met,
				// and waits in checking until then.
				if !factoryReadyNeedsMet(view, i) {
					i.State = "checking"
					return i, nil, nil
				}
				kind = "set_ready"
				break
			}
			if factoryDraftForOwnership(i, last.ID) || factoryDraftForAdoptedHead(i, last.ID) {
				// The ready pull request went back to draft for a head an adoption
				// moved the item onto: the factory adopted a head that moved forward,
				// or the person adopted the head an ownership conflict named. The
				// adopted head is the round's head, so its checks are read and a
				// review of it starts, exactly as they do after any adoption (design
				// D2): the draft is a step of the run, not a place the item waits.
				if last.Outcome == nil || !last.Outcome.Confirmed || last.Outcome.Error != "" || len(i.Rounds) == 0 {
					i.State = "checking"
					return i, nil, nil
				}
				r := &i.Rounds[len(i.Rounds)-1]
				if observed.CI != nil && observed.CI.HeadSHA == r.HeadSHA {
					c := factoryCopy(*observed.CI)
					r.CI = &c
				}
				conflictTarget := factoryConflictTarget(i, observed)
				evidence := r.CI != nil && r.CI.HeadSHA == r.HeadSHA
				if !evidence && conflictTarget == "" {
					// The adopted head's checks have not been read yet: the item waits
					// for them, as it does after a publish.
					i.State = "checking"
					if factoryStackedConflictPersists(i, observed) {
						factoryDecision(&i, "restack_conflict", factoryStackedConflictReason(i, observed), now)
					}
					return i, nil, nil
				}
				conf := i.Approvals[len(i.Approvals)-1].Config
				ciState := "waiting"
				if evidence {
					expected, acknowledged := factoryRequiredChecks(i)
					ciState, _ = EvaluateFactoryCI(*r.CI, expected, acknowledged)
				}
				switch ciState {
				case "passed", "failed":
					if ciState == "passed" && factoryReviewCarried(i) {
						kind, role = "set_ready", ""
						break
					}
					if factoryRoundRepairOwed(i, *r) {
						kind, role = "resume", "implementer"
						break
					}
					kind, role = "spawn", "reviewer"
				case "waiting":
					if conflictTarget != "" {
						kind, role, conflictRepair = "resume", "implementer", conflictTarget
						break
					}
					if factoryStackedConflictPersists(i, observed) {
						factoryDecision(&i, "restack_conflict", factoryStackedConflictReason(i, observed), now)
						return i, nil, nil
					}
					factoryNoteChecksWait(&i, *r, conf, now)
					if factoryReviewCarried(i) || factoryRoundRepairOwed(i, *r) {
						i.State = "checking"
						return i, nil, nil
					}
					kind, role = "spawn", "reviewer"
				default:
					if ciState == "blocked" {
						wait, step := factoryRoundConfirmBlockedCI(&i, r, observed, now)
						if wait {
							return i, nil, nil
						}
						if step == "rerun" {
							kind, role = "rerun", ""
							break
						}
					}
					factoryDecision(&i, "ci_unavailable", factoryChecksBlockedReason, now)
					return i, nil, nil
				}
				break
			}
			proposalID, revision := factoryRevisionTransition(i, last.ID)
			transitioned := revision && last.Outcome != nil && last.Outcome.Confirmed && last.Outcome.Error == "" && factoryRevisionTransitionConfirmed(i, proposalID)
			if transitioned && len(i.Approvals) > 0 && last.ApprovalRevision < i.Approvals[len(i.Approvals)-1].Revision && !factoryRevisionCurrent(i, last.ApprovalRevision) {
				// The ready PR returned to draft and the authorized revision
				// activated: fresh work starts under the new approval, exactly
				// as it does after a readiness that could not be confirmed.
				if w := factoryWorker(i, "implementer"); w != nil && w.Parked {
					kind = "resume"
					role = "implementer"
				} else {
					kind = "implement"
					role = "implementer"
				}
				break
			}
			if transitioned {
				// The draft transition completed but the authorized revision has
				// not been activated yet: the item is standing at the activation
				// boundary, which is not a question for a person. Changing
				// nothing leaves it schedulable, so the activation pass and then
				// this branch can run; needs_input here would be a state no
				// dispatch ever picks up again.
				return i, nil, nil
			}
			if factoryDraftForReadyEvidence(i, last.ID) && last.Outcome != nil && last.Outcome.Confirmed && last.Outcome.Error == "" {
				// The ready pull request lost its readiness evidence and was
				// returned to draft: the decision that raised is answered, so
				// re-read the round's CI and derive what the evidence now says
				// (factory-polish D1).
				if len(i.Rounds) == 0 {
					i.State = "checking"
					return i, nil, nil
				}
				r := &i.Rounds[len(i.Rounds)-1]
				if observed.CI != nil && observed.CI.HeadSHA == r.HeadSHA {
					c := factoryCopy(*observed.CI)
					r.CI = &c
				}
				if r.CI == nil || r.CI.HeadSHA != r.HeadSHA {
					// The round's checks have not been read on its head yet: the
					// item waits for them, as it does after a publish.
					i.State = "checking"
					return i, nil, nil
				}
				conf := i.Approvals[len(i.Approvals)-1].Config
				expected, acknowledged := factoryRequiredChecks(i)
				ciState, _ := EvaluateFactoryCI(*r.CI, expected, acknowledged)
				switch ciState {
				case "passed":
					if factoryRoundReviewed(i, *r) || factoryReviewCarried(i) {
						kind, role = "set_ready", ""
						break
					}
					kind, role = "spawn", "reviewer"
				case "failed":
					if payload, ok := factoryDirectCIRepairFor(i, *r, observed, conf); ok {
						kind, role, directCI = "implement", "implementer", payload
						break
					}
					kind, role = "spawn", "reviewer"
				case "waiting":
					factoryNoteChecksWait(&i, *r, conf, now)
					i.State = "checking"
					return i, nil, nil
				default:
					if ciState == "blocked" {
						wait, step := factoryRoundConfirmBlockedCI(&i, r, observed, now)
						if wait {
							return i, nil, nil
						}
						if step == "rerun" {
							kind, role = "rerun", ""
							break
						}
					}
					factoryDecision(&i, "ci_unavailable", factoryChecksBlockedReason, now)
					return i, nil, nil
				}
				break
			}
			i.State = "needs_input"
			return i, nil, nil
		case factoryRetireKind:
			// A retirement is housekeeping, not a step of the run: an item that
			// is running again after one starts fresh, because the workers it
			// retired are gone and nothing could resume them (factory_retire.go,
			// design H8). Spawn is where the derivation starts an item with no
			// usable worker, and it cuts the new checkout from the published
			// head.
			kind = "spawn"
			role = "implementer"
		default:
			return i, nil, fmt.Errorf("factory: unsupported completed effect %q", last.Kind)
		}
	}
	if kind == "implement" && !prePushRepair && factoryPrePushRepairBefore(i, len(i.Effects)) != nil {
		// A parked pre-push failure resumed into implement: this turn answers
		// the check that failed before anything was pushed, so it continues the
		// round it is already in rather than opening a new one.
		prePushRepair = true
	}
	if kind == "implement" {
		if factoryEscalationRestoreDue(i) {
			// The fallback route's rounds are spent: switch the implementer
			// back to the route the approval before the fallback recorded
			// before deriving this implement.
			if err := factoryEscalationRestore(&i, now); err != nil {
				return item, nil, err
			}
		}
		// continuesRound is set when this turn is the newest round's own work
		// continued rather than a new round opened (design D2). The rules that
		// govern a new round — readiness, progress, convergence, the allowance —
		// are about rounds and do not apply to it.
		continuesRound := false
		if prePushRepair || rewindRepair {
			// The check failed before anything was pushed, so this turn answers
			// it in the round it is already in: the round is not spent, and the
			// rules that govern a new round — readiness, progress, convergence,
			// the allowance — are about rounds and do not apply (design C4).
			// The publication refused for a rewind answers the same way: the
			// round published nothing, so the turn that catches the checkout
			// up is its own work.
			round = len(i.Rounds)
		} else if n, continues := factoryRoundContinues(i, ""); continues {
			// Work that is not a repair stays in its round (design D2): the turn
			// a question's answer unblocks, and the turn a restart, a recovery or
			// a confirmed stop interrupted, are the round's own work, so they run
			// in it and spend nothing. The free work is bounded the way a pre-push
			// failure is: a round resumed three times without publishing anything
			// is a person's question rather than another turn.
			if resumes := factoryRoundFreeResumes(i, i.Rounds[len(i.Rounds)-1]); resumes >= factoryRoundFreeResumeLimit {
				factoryFreeResumeDecision(&i, i.Rounds[len(i.Rounds)-1], resumes, now)
				return i, nil, nil
			}
			round, continuesRound = n, true
		} else {
			if factoryRestackRepairPending(i) != nil {
				// An attempt of the repair that failed before it published left a
				// round that never ran; this turn is that round again.
				factoryDropFailedRound(&i)
			}
			round = len(i.Rounds) + 1
		}
		if !prePushRepair && !rewindRepair && factoryDeliveryRoundAwaited(i) {
			// The round a new_pr delivery choice started is this implement's
			// (factoryDeliveryRoundAwaited): the choice journalled it with its
			// base and its start, and no implement has run in it, so the
			// implement takes it rather than opening a round after it.
			round = i.Rounds[len(i.Rounds)-1].Number
		}
		if len(i.Rounds) > 0 && !prePushRepair && !rewindRepair && !continuesRound {
			prev := i.Rounds[len(i.Rounds)-1]
			// A conflict repair of a ready item follows a round that was reviewed
			// and passed: that round is what conflicts now, so it is the reason
			// for a new round and never for readiness. The conflict is the
			// journal's newest unanswered one, so a grant, a park and a resume
			// between it and this turn change nothing (design D4).
			_, repairing := factoryConflictRepairTarget(i)
			if factoryRestackRepairPending(i) != nil {
				repairing = true
			}
			if !repairing && prev.Review != nil && factoryRevisionCurrent(i, prev.ApprovalRevision) && prev.Review.Outcome == "complete" && factoryRoundReviewClears(i, prev) && factoryRoundCIState(i, prev) == "passed" {
				kind = "set_ready"
				role = ""
				round = 0
			} else if factoryNoProgressRepair(i) {
				factoryDecision(&i, "no_progress", factoryNoProgressReason(i), now)
				return i, nil, nil
			} else if factoryRoundRepairsNothing(i, round) {
				// The round exists only because someone granted it: the journal
				// owes no conflict, finding, failed check, answer, interruption
				// or hand-back it would answer. The derivation and the journal
				// disagree, so the round is not opened empty: the newest
				// round's evidence is re-read and the step it supports derived
				// instead (factory nothing-to-repair D1).
				//
				// The checks observed on the round's published head are recorded
				// on the round before the evidence is read: the round otherwise
				// holds only the checks it was opened with, so a check that
				// finished or failed since then would leave the item waiting in
				// checking for good.
				if observed.CI != nil && observed.CI.HeadSHA == prev.HeadSHA {
					c := factoryCopy(*observed.CI)
					i.Rounds[len(i.Rounds)-1].CI = &c
					prev = i.Rounds[len(i.Rounds)-1]
				}
				ciState := factoryRoundCIState(i, prev)
				if next, nextRole, wait, ok := factoryRepairlessNext(i, prev); ok {
					if wait {
						// The checks on the round's published head are still
						// running: the item waits for them in checking, as it
						// does after a publish, and the next pass derives the
						// step they support.
						conf := i.Approvals[len(i.Approvals)-1].Config
						factoryNoteChecksWait(&i, prev, conf, now)
						i.State = "checking"
						return i, nil, nil
					}
					kind, role = next, nextRole
					if kind != "implement" {
						round = 0
					}
				} else if ciState == "failed" {
					// A failed check on the round's head is a cause the round
					// answers, even when the journal's causes missed it because
					// the result arrived after the round was recorded: the
					// observed checks are already recorded on the round, so the
					// prompt's causes name the check, and the round opens as an
					// ordinary CI repair (design D1).
				} else if ciState == "blocked" {
					// The checks on the round's head cannot be read: the item
					// asks the established question, as the ready-evidence
					// re-read does when its checks are blocked.
					factoryDecision(&i, "ci_unavailable", factoryChecksBlockedReason, now)
					return i, nil, nil
				} else {
					// Nothing the evidence carries places a step: the pull
					// request's head is not the round's, and nothing is
					// unpublished, so the person is told what was seen instead
					// and offered the item's checks again (design D2).
					factoryDecision(&i, "nothing_to_repair", factoryNothingToRepairDetail(i, prev, round), now)
					return i, nil, nil
				}
			}
		}
		if kind == "implement" && !prePushRepair && !rewindRepair && !continuesRound {
			// The rounds are not converging: the reviews of this approval keep
			// finding as much as they did, so another round buys the same
			// repair again. That is said as its own stop, and before the
			// allowance, which the same rounds would otherwise spend (design
			// C3). A grant made after the newest review answered it, so a
			// granted retry is not stopped again by reviews the person has
			// already seen.
			if _, f, implReason, reviewReason, ok := factoryDisputedFinding(i); ok {
				factoryDecision(&i, factoryDisputeKind, factoryDisputeReason(f, implReason, reviewReason), now)
				i.Decision.Choices = factoryDisputeLabels()
				return i, nil, nil
			}
			reviews := factoryApprovalReviews(i)
			if factoryReviewsNotConverging(reviews) && !factoryGrantIsAfter(i, reviews[len(reviews)-1].Round.FinishedAt) {
				reason := factoryNotConvergingReason(i, reviews)
				acted, tried, err := factoryEscalateFrom(&i, "not_converging", reason, now)
				if err != nil {
					return item, nil, err
				}
				if acted {
					return i, nil, nil
				}
				if len(tried) > 0 {
					reason += "; already tried: " + strings.Join(tried, ", ")
				}
				factoryDecision(&i, "not_converging", reason, now)
				return i, nil, nil
			}
		}
		if kind == "implement" && factoryRoundOpensConflict(i, round, len(i.Effects)) && factoryConflictCapSpent(i) {
			// Conflict merges are free of the repair allowance but carry a cap
			// of their own (design D3). Past it the person decides whether main
			// is moving faster than the work can follow.
			factoryDecision(&i, "merge_cap", factoryConflictCapReason(i), now)
			return i, nil, nil
		}
		if kind == "implement" && factoryRoundOpensRepair(i, round, len(i.Effects)) && factoryRepairRounds(i)+1 > factoryAllowance(i) && !factoryRestackRepair(last) && factoryRestackRepairPending(i) == nil {
			reason := "implementation round allowance exhausted"
			// A conflict the journal still owes a merge of is what the round
			// would be for, so the stop says so rather than that the count ran
			// out: the person granting one must know it buys the repair (design
			// D4).
			if _, owed := factoryConflictRepairTarget(i); owed {
				reason = factoryConflictBudgetReason(i)
			}
			if last != nil {
				// A hand-back that has no round left to continue in is the
				// person's question, and the list it handed back is what they
				// need to answer it.
				if last.Outcome != nil && last.Outcome.Report != nil && last.Outcome.Report.Outcome == "partial" {
					reason += "; still to do: " + factoryRemainingMessage(last.Outcome.Report.Remaining)
				}
			}
			acted, tried, err := factoryEscalateFrom(&i, "exhausted", reason, now)
			if err != nil {
				return item, nil, err
			}
			if acted {
				return i, nil, nil
			}
			if len(tried) > 0 {
				reason += "; already tried: " + strings.Join(tried, ", ")
			}
			factoryDecision(&i, "exhausted", reason, now)
			return i, nil, nil
		}
		if kind == "implement" && last != nil {
			// A round that answers a conflict the journal still owes stands on
			// the target head that conflict named, whatever the delivery PR says
			// now and however many parks and resumes stand between them: the
			// forge recomputes mergeability when a branch moves.
			if target, ok := factoryConflictRepairTarget(i); ok {
				base = target
			}
			if factoryRestackRepair(last) {
				base = last.Outcome.BaseSHA
			} else if repair := factoryRestackRepairPending(i); repair != nil {
				// The turn follows a park, a resume or a failed attempt of the
				// repair, not the restack itself: it still stands on the base
				// that restack moved the item to.
				base = repair.Outcome.BaseSHA
			}
		}
	}
	if (kind == "review" || (kind == "spawn" && role == "reviewer")) && i.ReviewChoice != nil && i.ReviewChoice.SkipIfClean && len(i.Rounds) > 0 {
		// The review option: a person chose to skip the review when the plan was
		// followed and the checks passed. Every condition is worked out against
		// the plan in force, on this exact head; anything else goes on to the
		// normal review with the reason recorded once per head.
		r := &i.Rounds[len(i.Rounds)-1]
		if r.HeadSHA != "" {
			reason := factoryReviewSkipBlocked(i, *r)
			target := factoryConflictTarget(i, observed)
			if target != "" && reason == "" {
				reason = "the branch conflicts with its target"
			}
			ciState := factoryRoundCIState(i, *r)
			switch {
			case target != "" || reason != "" || (ciState != "waiting" && ciState != "passed"):
				if reason == "" {
					reason = "no check passed on this head"
				}
				// A skip recorded earlier at this head no longer holds when the
				// same head goes to the review anyway: the page and the pull
				// request must not say "not reviewed" beside a review.
				if r.ReviewSkip != nil && r.ReviewSkip.HeadSHA == r.HeadSHA {
					r.ReviewSkip = nil
				}
				factoryNoteReviewNotSkipped(&i, r.HeadSHA, reason, now)
			case ciState == "waiting":
				i.State = "checking"
				return i, nil, nil
			default:
				r.ReviewSkip = &FactoryReviewSkip{HeadSHA: r.HeadSHA, At: now}
				factoryNoteReviewSkipped(&i, r.HeadSHA, now)
				kind = "set_ready"
				role = ""
			}
		}
	}
	if kind == "review" || (kind == "spawn" && role == "reviewer") || (kind == "park" && role == "reviewer") {
		// A conflict seen while the review is running is recorded and waits for
		// the review's result; the next round carries the merge (design D3).
		if target := factoryConflictTarget(i, observed); target != "" {
			factoryRecordPendingConflict(&i, target, now)
		}
	}
	// Acceptance criteria (design D4): after CI passes and before the
	// readiness decision, the approved criteria are evaluated against the
	// exact candidate. Required criteria without an exact current pass block
	// readiness; observe criteria only provide evidence and never block.
	if kind == "set_ready" {
		if approval := factoryCriteriaApproval(i); approval != nil && len(approval.AcceptanceCriteria) > 0 {
			next, stop := factoryCriteriaBeforeReady(&i, now)
			if stop {
				return i, nil, nil
			}
			kind = next
			role = factoryStepRole(kind)
			if kind == "verify_criteria" {
				role = "implementer"
			}
		}
	}
	if kind == "set_ready" {
		if !factoryReadyNeedsMet(view, i) {
			// An item can be marked ready only while every need is met
			// (spec §4.4): it keeps the work it has and waits here, deriving the
			// ready step again once its needs are.
			i.State = "checking"
			return i, nil, nil
		}
		if !factoryReadyEvidence(i, observed) {
			// A pull request whose base only advanced is not a revision changed
			// after review, and it never reaches this conflict: the observe step
			// records the advanced base (pr_base_advanced) and the ready step
			// reads it back (factoryRoundPRBase), for an item stacked on the
			// target as for an unstacked one (factoryStandsOnTarget). Recording
			// it and going on, rather than bringing the branch up to date and
			// running the checks again, is what the completion path decided in
			// #411: CI is verified on the reviewed head, and the forge enforces
			// base freshness when the merge is made, so a base that moved after
			// review is not this step's to refuse. What still conflicts here is
			// a changed head, another pull request, a retarget, and a base the
			// bridge's git did not prove descends from the recorded one.
			if observed.PR != nil && len(i.Rounds) > 0 && (!factoryPRMatches(i, *observed.PR) || observed.PR.HeadSHA != i.Rounds[len(i.Rounds)-1].HeadSHA || observed.PR.BaseSHA != factoryRoundPRBase(i, i.Rounds[len(i.Rounds)-1])) {
				factoryDecision(&i, "conflict", "PR revision changed after review", now)
			} else if factoryReadyEvidenceDraftOwed(i, observed) && factoryJournalPRNotDraft(i) {
				// The round is reviewed and green on the factory's own pull
				// request, at its head over the base the round stands on, and
				// the draft the ready step reads is the one thing missing: the
				// item is not left with nothing to do, and the ready step
				// derives again once the pull request is a draft.
				return i, factoryDraftForStep(&i, "set_ready", now), nil
			} else {
				i.State = "checking"
			}
			return i, nil, nil
		}
	}
	// An item whose description was written by a repair round under the old
	// prompt is described again as the whole change before it can become ready
	// (design D7).
	if kind == "set_ready" && factoryDescriptionOwed(i) {
		kind, role, round = "describe", "implementer", 0
	}
	// A pull request the journal records as not a draft is a ready one: the
	// factory marked it ready and the item has since gone back to work. Work —
	// a restack, an implement, a review, an update — returns it to draft first,
	// before the step runs and before any parked worker is resumed for it, so
	// the ready step can fire again when the work is done and green and a
	// person never reads a pull request as ready while its branch is rewritten.
	// One rule covers every exit from ready: a refused merge, an answered need
	// conflict, a retry.
	if factoryWorkStep(kind) && factoryPRNeedsDraft(i, observed) {
		return i, factoryDraftForStep(&i, kind, now), nil
	}
	// A step that runs in the implementer's checkout or session cannot run on a
	// parked worker: the resume that reloads its saved session comes first,
	// exactly as a set_ready whose evidence changed already derives it
	// (spec §3.3).
	// stepBeforeResume is the step the parked worker's resume stands for: a
	// restack or an update that the resume turns into is not an implement turn,
	// so the agent move below never takes it (provider lists L7).
	stepBeforeResume := kind
	if kind == "implement" || kind == "publish" || kind == "seed" || kind == "restack" || kind == "update" || kind == "describe" {
		if w := factoryWorker(i, "implementer"); w != nil && w.Parked {
			if kind == "implement" && directCI != nil && factoryImplementerRouteChanged(i) {
				// The parked implementer stands on a route the latest
				// approval no longer carries: resuming it would reopen the
				// old worker on the old route, so the direct CI repair is
				// prepared on a fresh implementer spawned on the new route
				// instead. The compact evidence rides the spawn to the
				// implementation it opens, so the repair is never unvalidated
				// and no raw check log reaches the implementer's prompt.
				kind, role, round = "spawn", "implementer", 0
			} else {
				if kind == "describe" {
					resumeTo = "describe"
				}
				kind, role, round = "resume", "implementer", 0
			}
		}
	}
	if kind == "review" {
		if w := factoryWorker(i, "reviewer"); w != nil {
			head := ""
			if n := len(i.Rounds); n > 0 {
				head = i.Rounds[n-1].HeadSHA
			}
			switch {
			case w.Parked && !factoryReviewerStandsAt(i, w, head):
				// The parked reviewer's retained checkout stands on a head the
				// round has left (a forward head adoption, or a restack that
				// carried no review): review the head the round stands on with
				// a fresh reviewer cut at it (D9), as the adopted-head draft
				// path does. A live reviewer is left alone: a spawn appends a
				// row without parking it, so replacing a worker still holding
				// its lane would leak the lane, and today's refusal stays the
				// guard for a head that moved mid-turn.
				kind, role, round = "spawn", "reviewer", 0
			case w.Parked && len(i.Approvals) > 0 && w.ApprovalRevision != i.Approvals[len(i.Approvals)-1].Revision && factoryReviewerRouteChanged(i, w.ApprovalRevision):
				// A parked reviewer resumes into review unless its route changed
				// under a newer approval revision, which spawns a fresh reviewer
				// on the new route instead.
				kind, role, round = "spawn", "reviewer", 0
			case w.Parked && len(i.Approvals) > 0 && w.Agent != factoryRouteAgentLabel(factoryReviewerRouteFor(i, i.Approvals[len(i.Approvals)-1].Revision, 0, i.Approvals[len(i.Approvals)-1].Config)):
				// V8: a review never continues on the wrong agent. A parked
				// reviewer standing on another agent than the route now names is
				// replaced rather than resumed.
				kind, role, round = "spawn", "reviewer", 0
			case w.Parked:
				kind, role, round = "resume", "reviewer", 0
			}
		}
	}
	// A parked implementer whose agent has no room, while another approved route
	// has, is not resumed: a new implementer starts on that route in the same
	// round (provider lists L7). A resume that leads to a restack, an update, a
	// describe, a conflict repair or a check repair waits for its agent instead.
	// A parked implementer whose route a person changed moves the same way: the
	// worker cannot change its model, so resuming it would run the old one.
	if kind == "resume" && role == "implementer" &&
		stepBeforeResume != "restack" && stepBeforeResume != "update" &&
		(resumeTo == "" || resumeTo == "implement") && base == "" && directCI == nil &&
		conflictRepair == "" && factoryUnpublishedRoundStep(i) == "" &&
		(factoryParkedResumeTo(i) == "" || factoryParkedResumeTo(i) == "implement") &&
		(factoryParkedOnAnOldRoute(i) || mustMove != nil && mustMove(i)) {
		kind, round = "spawn", 0
	}
	if stepGate != nil && factoryLaneEffects[kind] && !stepGate(kind, role) {
		return i, nil, nil
	}
	e := factoryNextBased(&i, kind, role, round, base, now)
	if resumeTo != "" && kind == "resume" {
		i.Effects[len(i.Effects)-1].ResumeTo = resumeTo
		e.ResumeTo = resumeTo
	}
	if directCI != nil && (kind == "implement" || kind == "resume" || kind == "spawn") {
		// The compact evidence rides the dedicated repair resume, when the
		// implementer is parked, and the implementation that consumes the
		// shortcut (direct CI repair D2). It is copied so the effect and the
		// journal hold the same value, never an alias into the round.
		payload := factoryCopy(*directCI)
		e.DirectCIRepair = &payload
		i.Effects[len(i.Effects)-1].DirectCIRepair = &payload
		if kind == "implement" {
			// One history entry at implementation preparation names the source
			// round and why the reviewer was skipped (direct CI repair D3). The
			// state transition itself is factoryNextBased's, as for every other
			// implementation.
			i.History = append(i.History, FactoryEvent{At: now, Kind: "direct_ci_repair", EffectID: e.ID, Message: factoryDirectCIRepairHistoryMessage(directCI)})
		}
	}
	// A continuation is announced with the round it opens, so the history says
	// the work was continued rather than repaired. It is written beside the
	// effect that runs it, which is what a reader follows to the round, and the
	// hand-back is read from the round before it rather than from the effect
	// just completed: a parked implementer puts a resume between the two turns,
	// and the continuation is the same continuation either way.
	if kind == "implement" {
		if _, ok := factoryPreviousHandBack(i, e.Round); ok {
			i.History = append(i.History, FactoryEvent{At: now, Kind: "continued", EffectID: e.ID, Message: fmt.Sprintf("round %d", e.Round)})
		}
	}
	if conflictRepair != "" && kind == "resume" {
		// The resume carries the commit to merge as the base it expects the
		// repair to stand on, and the event is what marks it a conflict repair.
		i.Effects[len(i.Effects)-1].ExpectedBase = conflictRepair
		e.ExpectedBase = conflictRepair
		number := 0
		if len(i.PRs) > 0 {
			number = i.PRs[len(i.PRs)-1].Number
		}
		i.History = append(i.History, FactoryEvent{At: now, Kind: "pr_conflicting", EffectID: e.ID, TargetSHA: conflictRepair, Message: fmt.Sprintf("delivery PR #%d conflicts with %s; resuming the implementer to merge %s", number, factoryTargetBranch(i), conflictRepair)})
	}
	if kind == "resume" && last != nil && last.Kind == "park" && last.ResumeTo != "" {
		// The resume that follows a park is journalled as such, so the wait's
		// end is as visible as its start (spec §3.3).
		factoryJournalsResumedAfterWaiting(&i, e, now)
	}
	return i, e, nil
}

// factoryTargetBranch is the branch the item's delivery PR merges into.
func factoryTargetBranch(i FactoryItem) string {
	if len(i.Approvals) == 0 {
		return ""
	}
	return i.Approvals[len(i.Approvals)-1].Config.TargetBranch
}

// factoryConflictTarget is the target branch commit a repair of the delivery
// PR's conflict merges: the head the observation read, when the forge says the
// open delivery PR conflicts with its base. It is empty when the PR does not
// conflict, when the forge has not said ("unknown" is not "conflicting"), and
// when the target head could not be read, since a repair with nothing to merge
// would only spend a round.
func factoryConflictTarget(i FactoryItem, o FactoryObservation) string {
	if i.Stack != nil {
		// A stacked item never merges its base: it rebases onto the head its
		// needs moved to, which the restack step derives (spec §4.3). Only an
		// item with no needs takes the merge repair.
		return ""
	}
	if o.PR == nil || o.PR.State != "open" || o.PR.Mergeable != "conflicting" || o.Error != "" {
		return ""
	}
	return strings.TrimSpace(o.TargetHead)
}

// factoryDropFailedRound removes the newest round when the implement turn that
// opened it failed before it published anything: it has no head and its effect
// ended in an error, so it never ran. The turn derived for the same work takes
// that round's number again instead of leaving an empty round behind each
// attempt, and standing the next effect on that round's base would otherwise
// carry the base of a branch that was never rebased into every later derivation.
func factoryDropFailedRound(i *FactoryItem) {
	n := len(i.Rounds)
	if n == 0 || i.Rounds[n-1].HeadSHA != "" || i.Rounds[n-1].ImplementEffectID == "" {
		return
	}
	for _, e := range i.Effects {
		if e.ID == i.Rounds[n-1].ImplementEffectID {
			if e.Kind == "implement" && e.Status == "completed" && e.Outcome != nil && e.Outcome.Error != "" {
				i.Rounds = i.Rounds[:n-1]
			}
			return
		}
	}
}

// factoryRestackRepair reports whether e is a restack whose rebase git could not
// apply. Such a restack answered the new base and the conflicting paths, and the
// implement effect that follows it stands on that base to resolve them; the turn
// it makes does not consume a round of the allowance (spec §4.3).
func factoryRestackRepair(e *FactoryEffect) bool {
	return e != nil && e.Kind == "restack" && e.Outcome != nil && e.Outcome.Error != "" && e.Outcome.BaseSHA != ""
}

// factoryRoundCalledForRepair reports whether r produced a review finding that
// sends the item back or a failed CI run that the following round was expected
// to repair. A round whose failing checks all ran against an older target did
// not call for a repair: the failure was only the old merge's, which costs no
// allowance and from which no no_progress stop follows (design D6,
// fresh-ci-run).
func factoryRoundCalledForRepair(i FactoryItem, r FactoryRound) bool {
	if r.Review != nil && factoryRoundReviewSendsBack(i, r) {
		return true
	}
	if factoryRoundCIState(i, r) != "failed" {
		return false
	}
	return !factoryRoundChecksStale(r)
}

// factoryRoundRepairsNothing reports whether the repair round the pass would
// open has no cause it can state (design D4): the journal owes it no conflict,
// finding, failed check, answered question, interruption or hand-back, so an
// implementer sent into it would change nothing and the rounds that follow spend
// the allowance on no work.
//
// Three kinds of round are never "nothing to repair". The first round of an
// approval is the work itself rather than a repair of anything. A round a person
// started in a new delivery pull request is theirs, and its prompt carries what
// they asked for. A round that follows a new approval revision is fresh work
// under it — the previous round ran under a superseded revision, which is what
// says so — and not a repair of that round.
func factoryRoundRepairsNothing(i FactoryItem, round int) bool {
	if round <= 1 || factoryDeliveryRoundAwaited(i) {
		return false
	}
	prev, ok := factoryRoundBefore(i, round)
	if !ok || !factoryRevisionCurrent(i, prev.ApprovalRevision) {
		return false
	}
	return !factoryRoundCausesOf(i, round, len(i.Effects)).any()
}

// factoryRepairlessNext re-reads the newest round's evidence for a round the
// journal owes no cause (factory nothing-to-repair D1): the round exists because
// someone granted it, and the derivation and the journal disagree, so the step the
// evidence supports is derived instead of opening the round empty.
//
// The evidence is read in the order the item acts on it: the published head
// (a pull request whose head is not the round's head survives from a head never
// published, which the unpublished-round rule answers, or one that moved), the
// checks on that head (failed is a cause the round answers as an ordinary CI
// repair, and still running or unread is a wait), the review of that head (a head
// no complete review has read gets the reviewer), and the readiness a clean review
// and passed checks support. ok is false when none of them places a step, which
// is the only case a person is asked (design D2).
func factoryRepairlessNext(i FactoryItem, prev FactoryRound) (kind, role string, wait bool, ok bool) {
	if len(i.PRs) == 0 || i.PRs[len(i.PRs)-1].HeadSHA != prev.HeadSHA {
		return "", "", false, false
	}
	switch factoryRoundCIState(i, prev) {
	case "failed":
		// A failed check on the round's head is a cause: the caller opens the
		// round as an ordinary CI repair with the check named.
		return "", "", false, false
	case "waiting", "unavailable", "":
		// The checks on the published head are still running, or have not been
		// read on it yet: the item waits for them as it does after a publish.
		return "", "", true, true
	case "blocked":
		// The checks on the published head cannot be read: the caller asks the
		// established ci_unavailable question for them.
		return "", "", false, false
	}
	if !factoryRoundReviewCovers(i, prev) {
		// No complete review describes this head yet: the reviewer is the whole
		// next step, as the post-publish rule derives it.
		return "spawn", "reviewer", false, true
	}
	if prev.Review.Outcome == "complete" && factoryRoundReviewClears(i, prev) && factoryRoundCIState(i, prev) == "passed" {
		return "set_ready", "", false, true
	}
	return "", "", false, false
}

// factoryPublishRewindRefused reports whether the item's newest publication was
// refused because the checkout's head stood behind the delivery branch: nothing
// was pushed, so the round published nothing and the implementer catches its
// checkout up in the round it is already in. An older refusal a later
// publication settled describes nothing now, nor does one the bridge has since
// fast-forwarded the checkout past: a checkout_synced event names the implement
// effect the sync ran in, and when that effect follows the refused publication
// the checkout stands on the adopted head and has nothing left to catch up.
func factoryPublishRewindRefused(i FactoryItem) bool {
	refused := -1
	for n := len(i.Effects) - 1; n >= 0; n-- {
		e := i.Effects[n]
		if e.Kind != "publish" {
			continue
		}
		if e.Status != "completed" || e.FailureCode != factoryFailurePublishRewind {
			return false
		}
		refused = n
		break
	}
	if refused < 0 {
		return false
	}
	for _, ev := range i.History {
		if ev.Kind != "checkout_synced" || ev.EffectID == "" {
			continue
		}
		for n := range i.Effects {
			if i.Effects[n].ID == ev.EffectID && n > refused {
				return false
			}
		}
	}
	return true
}

// factoryRoundAwaitsReview reports whether the item's newest round published a
// head that no review has read yet: the post-publish join (its checks, then a
// reviewer) is still owed for it.
func factoryRoundAwaitsReview(i FactoryItem) bool {
	if len(i.Rounds) == 0 {
		return false
	}
	r := i.Rounds[len(i.Rounds)-1]
	return r.HeadSHA != "" && r.Review == nil && r.FinishedAt.IsZero()
}

// factoryNothingToRepairDetail says, in words for the person, that the round has
// nothing to repair, what the re-read of its evidence saw — the pull request's
// head, the round's head, the checks' state and the review's outcome — and what
// they can do instead: check the item again, which clears the decision and
// re-derives the item, or stop it (factory nothing-to-repair D2).
func factoryNothingToRepairDetail(i FactoryItem, prev FactoryRound, round int) string {
	prHead := ""
	if len(i.PRs) > 0 {
		prHead = i.PRs[len(i.PRs)-1].HeadSHA
	}
	review := "none"
	if prev.Review != nil {
		review = prev.Review.Outcome
		if review == "" {
			review = "unread"
		}
	}
	return fmt.Sprintf("round %d has nothing to repair: the journal records no conflict, finding, failed check, answered question, interrupted turn or hand-back for it to answer, so an implementer would change nothing; the pull request's head is %q and the round's head is %q, the checks are %s and the review is %s; check the item again to re-read its pull request and checks, or stop it",
		round, prHead, prev.HeadSHA, factoryRoundCIState(i, prev), review)
}

// factoryRepairLeftTree reports whether the newest round is a repair of the round
// before it that left the tracked tree unchanged: both rounds stand under the
// current approval revision, the earlier one called for a repair, and their
// trees are equal and not empty.
func factoryRepairLeftTree(i FactoryItem) bool {
	if len(i.Rounds) < 2 || len(i.Approvals) == 0 {
		return false
	}
	prev := i.Rounds[len(i.Rounds)-1]
	prior := i.Rounds[len(i.Rounds)-2]
	return factoryRevisionCurrent(i, prev.ApprovalRevision) &&
		factoryRevisionCurrent(i, prior.ApprovalRevision) &&
		factoryRoundCalledForRepair(i, prior) &&
		prev.TreeSHA != "" &&
		prev.TreeSHA == prior.TreeSHA
}

// factoryNoProgressRepair reports whether the newest round failed to make
// progress as a repair of the immediately preceding round: it left the tracked
// tree unchanged (factoryRepairLeftTree), it still carries a review that sends
// the item back or a failed check on its head, and no round grant has arrived
// since it finished.
func factoryNoProgressRepair(i FactoryItem) bool {
	if !factoryRepairLeftTree(i) {
		return false
	}
	prev := i.Rounds[len(i.Rounds)-1]
	if !factoryNoRoundGrantSince(i, prev.FinishedAt) {
		return false
	}
	if prev.Review != nil && factoryRoundReviewSendsBack(i, prev) {
		return true
	}
	return factoryRoundCIState(i, prev) == "failed" && !factoryRoundChecksStale(prev)
}

// factoryNoProgressReason says why an unchanged repair stops the item. When the
// newest round's checks failed it names them, with the first link among them;
// otherwise it is "repair did not change the tracked tree".
func factoryNoProgressReason(i FactoryItem) string {
	if len(i.Rounds) == 0 {
		return "repair did not change the tracked tree"
	}
	prev := i.Rounds[len(i.Rounds)-1]
	if factoryRoundCIState(i, prev) != "failed" {
		return "repair did not change the tracked tree"
	}
	if factoryRoundChecksStale(prev) {
		// A failure that ran against an older target is not what stopped the
		// item: the review sent it back, so the failed check is not blamed.
		return "repair did not change the tracked tree"
	}
	failed := factoryRoundFailedChecks(prev)
	if len(failed) == 0 {
		return "repair did not change the tracked tree"
	}
	keys := make([]FactoryCheckKey, 0, len(failed))
	for _, c := range failed {
		keys = append(keys, c.Key)
	}
	reason := fmt.Sprintf("the repair changed no files and %s still failed", factoryRoundFailedCheckNames(keys))
	for _, c := range failed {
		if c.URL != "" {
			return reason + ": " + c.URL
		}
	}
	return reason
}

// factoryRoundReviewRepeat reports whether the round's review is a repeat
// review: an earlier completed review stands under the same approval revision
// (design D5). The first review of an approval reads the whole branch.
func factoryRoundReviewRepeat(i FactoryItem, r FactoryRound) bool {
	_, ok := factoryRepairEvidenceOf(i, FactoryEffect{Round: r.Number, ApprovalRevision: r.ApprovalRevision})
	return ok
}

// factoryFindingAnswerFixed reports whether the review's answers say the repair
// fixed the earlier finding with this id. A missing or false answer leaves the
// earlier finding unfixed, so the round is sent back.
func factoryFindingAnswerFixed(answers []FindingAnswer, id string) bool {
	found := false
	for _, answer := range answers {
		if answer.ID != id {
			continue
		}
		found = true
		if !answer.Fixed {
			return false
		}
	}
	return found
}

// factoryRoundReviewSendsBack reports whether the round's review sends the item
// back for repair (design D5): an unfixed earlier finding, a finding inside the
// repair's diff (a should-fix finding not marked outsideRepair, or any blocking
// finding). A should-fix finding outside the repair does not send it back, and
// a nit never does, but a defect the item's change introduced is never outside
// the repair (design D1). The first review keeps its rule: every should-fix
// finding sends the change back.
func factoryRoundReviewSendsBack(i FactoryItem, r FactoryRound) bool {
	if r.Review == nil {
		return false
	}
	repeat := factoryRoundReviewRepeat(i, r)
	for _, f := range r.Review.Findings {
		if factoryFindingSendsBack(f, repeat) {
			return true
		}
	}
	for _, earlier := range factoryRoundRequiredAnswers(i, r) {
		if !factoryFindingAnswerResolved(i, r, earlier.ID) {
			return true
		}
	}
	return false
}

// factoryUnfixedEarlierFindings is every earlier finding the round's review still
// owes an answer for and did not answer fixed: a repeat review that returned
// findings nil and answered an earlier finding with fixed false is still a review
// that sends the item back. An earlier finding the review reported again directly
// is already counted there, so it is left out of this list.
func factoryUnfixedEarlierFindings(i FactoryItem, r FactoryRound) []factoryEarlierFinding {
	if r.Review == nil {
		return nil
	}
	required := factoryRoundRequiredAnswers(i, r)
	if len(required) == 0 {
		return nil
	}
	var out []factoryEarlierFinding
	for _, earlier := range required {
		if factoryFindingAnswerResolved(i, r, earlier.ID) {
			continue
		}
		duplicated := false
		for _, f := range r.Review.Findings {
			if f.Path == earlier.Finding.Path && f.Line == earlier.Finding.Line &&
				strings.EqualFold(strings.TrimSpace(f.Title), strings.TrimSpace(earlier.Finding.Title)) {
				duplicated = true
				break
			}
		}
		if duplicated {
			continue
		}
		out = append(out, earlier)
	}
	return out
}

// factoryRoundReviewSendBackCount counts the findings of the round's review that
// send the item back (design D5): the count the not-converging rule reads, so a
// should-fix finding outside the repair does not read as an unanswered finding.
// An earlier finding the review answered fixed false counts as one too.
func factoryRoundReviewSendBackCount(i FactoryItem, r FactoryRound) int {
	if r.Review == nil {
		return 0
	}
	repeat := factoryRoundReviewRepeat(i, r)
	n := 0
	for _, f := range r.Review.Findings {
		if factoryFindingSendsBack(f, repeat) {
			n++
		}
	}
	n += len(factoryUnfixedEarlierFindings(i, r))
	return n
}

// factoryConvergenceWindow is how many reviews the not-converging rule reads.
// It is a constant and not a setting: a repair whose rounds stop falling has
// failed whatever allowance was granted for it (design C3).
const factoryConvergenceWindow = 3

// factoryConvergenceTitleLimit and factoryConvergenceOpenLimit bound the
// findings the not-converging reason names: it is read in a decision line, and
// the review itself keeps the full text.
const (
	factoryConvergenceTitleLimit = 60
	factoryConvergenceOpenLimit  = 200
)

// factoryReviewed is one complete review of the item's current approval: the
// round it was recorded on, how many findings a repair has to answer and
// whether the review is a repeat review (so an outside-repair finding does not
// count). Findings are the review's sending-back findings — the ones a repair
// has to answer, including the earlier findings it left unfixed — so the
// convergence rule compares what the newest review still asks for against the
// earlier reviews rather than reading counts alone.
type factoryReviewed struct {
	Round    FactoryRound
	Count    int
	Repeat   bool
	Findings []ReviewFinding
}

// factoryApprovalReviews collects the complete reviews of the rounds under the
// item's current approval, oldest round first (design C3).
//
// A round with no review is not a review: a round that only waited for CI, a
// conflict repair and a restack feed the window nothing. A carried review is
// the round's own review — a restack keeps it on the round it was made in, and
// the round says which head the review saw — so it is read once, and a rebase
// that bought no review does not read as a second one. Rounds of an earlier
// approval are the earlier approval's progress, and are not read here.
func factoryApprovalReviews(i FactoryItem) []factoryReviewed {
	if len(i.Approvals) == 0 {
		return nil
	}
	var out []factoryReviewed
	for _, r := range i.Rounds {
		if !factoryRevisionCurrent(i, r.ApprovalRevision) || r.Review == nil || r.Review.Outcome != "complete" {
			continue
		}
		repeat := factoryRoundReviewRepeat(i, r)
		findings := factoryRoundReviewSendingBackFindings(i, r, repeat)
		reviewed := factoryReviewed{Round: r, Count: factoryRoundReviewSendBackCount(i, r), Repeat: repeat, Findings: findings}
		if factoryReviewedDescriptionOnlyAfterConflictMerge(reviewed) {
			// A review that follows a conflict-merge round carries the stale
			// description the merge made, not a repair that failed: it does
			// not count toward the window (design C3).
			continue
		}
		out = append(out, reviewed)
	}
	return out
}

// factoryRoundReviewSendingBackFindings answers the findings of the round's
// review that send the item back for repair — the ones a repair has to answer,
// including the earlier findings the review still owes an answer for. The newest
// review's sending-back findings are what the convergence rule compares against
// the earlier reviews; a nit or an outside-repair should-fix on a repeat review
// is not one of them.
func factoryRoundReviewSendingBackFindings(i FactoryItem, r FactoryRound, repeat bool) []ReviewFinding {
	if r.Review == nil {
		return nil
	}
	var out []ReviewFinding
	for _, f := range r.Review.Findings {
		if factoryFindingSendsBack(f, repeat) {
			out = append(out, f)
		}
	}
	for _, earlier := range factoryUnfixedEarlierFindings(i, r) {
		out = append(out, earlier.Finding)
	}
	return out
}

// factoryReviewedFindings answers the sending-back findings of one reviewed
// review. A reviewed built by a test carries no Findings, so they are derived
// from its round the way factoryApprovalReviews derives them.
func factoryReviewedFindings(r factoryReviewed) []ReviewFinding {
	if len(r.Findings) > 0 {
		return r.Findings
	}
	if r.Round.Review == nil {
		return nil
	}
	var out []ReviewFinding
	for _, f := range r.Round.Review.Findings {
		if factoryFindingSendsBack(f, r.Repeat) {
			out = append(out, f)
		}
	}
	return out
}

// factoryReviewedDescriptionOnlyAfterConflictMerge reports whether the review
// is one that follows a conflict-merge round (a target merge or a restack
// repair) and whose findings concern only the pull request description. Such a
// review reports the description the merge left stale, not a repair that did
// not land, so it does not count toward the convergence window.
func factoryReviewedDescriptionOnlyAfterConflictMerge(r factoryReviewed) bool {
	if !factoryCauseNamed(r.Round.Causes, contract.FactoryRoundCauseConflict) {
		return false
	}
	findings := factoryReviewedFindings(r)
	if len(findings) == 0 {
		return false
	}
	for _, f := range findings {
		if !factoryFindingIsDescription(f) {
			return false
		}
	}
	return true
}

// factoryFindingIsDescription reports whether a finding is the reviewer's
// finding about the pull request description: the should-fix finding named
// "description" the reviewer prompt names (design D7).
func factoryFindingIsDescription(f ReviewFinding) bool {
	return strings.EqualFold(factoryReviewWords(f.Title), "description")
}

// factoryFindingStopWords are the words too common to make two findings read as
// one, left out of the overlap comparison.
var factoryFindingStopWords = map[string]bool{
	"a": true, "an": true, "and": true, "are": true, "as": true, "at": true,
	"be": true, "by": true, "for": true, "from": true, "in": true, "is": true,
	"it": true, "of": true, "on": true, "or": true, "that": true, "the": true,
	"this": true, "to": true, "with": true,
}

// factoryFindingWords is the set of significant words in a finding's text: lower
// case, split on anything that is not a letter or a digit, with the stop words
// and one-letter words left out.
func factoryFindingWords(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if len(w) < 2 || factoryFindingStopWords[w] {
			continue
		}
		out[w] = true
	}
	return out
}

// factoryFindingTextOverlaps reports whether two pieces of finding text overlap:
// the same text, or word sets that share at least half of their union.
func factoryFindingTextOverlaps(a, b string) bool {
	na := strings.ToLower(factoryReviewWords(a))
	nb := strings.ToLower(factoryReviewWords(b))
	if na == "" || nb == "" {
		return false
	}
	if na == nb {
		return true
	}
	wa, wb := factoryFindingWords(na), factoryFindingWords(nb)
	if len(wa) == 0 || len(wb) == 0 {
		return false
	}
	shared := 0
	for w := range wa {
		if wb[w] {
			shared++
		}
	}
	return shared > 0 && shared*2 >= len(wa)+len(wb)-shared
}

// factoryFindingRepeats reports whether two findings substantially repeat:
// the same file path and an overlapping title or body.
func factoryFindingRepeats(a, b ReviewFinding) bool {
	if strings.TrimSpace(a.Path) != strings.TrimSpace(b.Path) {
		return false
	}
	return factoryFindingTextOverlaps(a.Title, b.Title) ||
		factoryFindingTextOverlaps(a.Title, b.Body) ||
		factoryFindingTextOverlaps(a.Body, b.Title) ||
		factoryFindingTextOverlaps(a.Body, b.Body)
}

// factoryReviewsNotConverging reports whether the reviews have stopped falling
// (design C3): the last factoryConvergenceWindow of them each counted at least
// as many findings a repair has to answer as the one before it, and the newest
// still has one. Counts that are still rising are a repair that is not working,
// and a newest count of zero blocks nothing — that is plan 1's readiness rule to
// answer, and not this one. A count alone is not enough: the newest review's
// sending-back findings must also substantially repeat the earlier reviews'
// findings in the window, so distinct findings are a repair that is changing
// the code and not one that buys the same repair again.
func factoryReviewsNotConverging(reviews []factoryReviewed) bool {
	kept := make([]factoryReviewed, 0, len(reviews))
	for _, r := range reviews {
		if factoryReviewedDescriptionOnlyAfterConflictMerge(r) {
			continue
		}
		kept = append(kept, r)
	}
	if len(kept) < factoryConvergenceWindow {
		return false
	}
	tail := kept[len(kept)-factoryConvergenceWindow:]
	for n := 1; n < len(tail); n++ {
		if tail[n].Count < tail[n-1].Count {
			return false
		}
	}
	last := tail[len(tail)-1]
	if last.Count == 0 {
		return false
	}
	newest := factoryReviewedFindings(last)
	if len(newest) == 0 {
		return false
	}
	var earlier []ReviewFinding
	for _, r := range tail[:len(tail)-1] {
		earlier = append(earlier, factoryReviewedFindings(r)...)
	}
	if len(earlier) == 0 {
		return false
	}
	for _, f := range newest {
		repeats := false
		for _, g := range earlier {
			if factoryFindingRepeats(f, g) {
				repeats = true
				break
			}
		}
		if !repeats {
			return false
		}
	}
	return true
}

// factoryGrantIsAfter reports whether the newest grant of rounds came after
// finished, which is when that grant answered the reviews before it. The rule
// fires only on a review completed after the newest grant, read the same way
// the no_progress check reads it: a retry that buys rounds is not answered by
// the reviews the person already saw.
func factoryGrantIsAfter(i FactoryItem, finished time.Time) bool {
	return len(i.Grants) >= 2 && i.Grants[len(i.Grants)-1].At.After(finished)
}

// factoryNotConvergingReason states the stop: the count of findings a repair has
// to answer in every review the rule read, oldest first, and the findings the
// newest of them left open, shortened to one line each.
func factoryNotConvergingReason(i FactoryItem, reviews []factoryReviewed) string {
	counts := make([]string, 0, len(reviews))
	for _, r := range reviews {
		counts = append(counts, fmt.Sprint(r.Count))
	}
	reason := "should-fix and blocking per review: " + strings.Join(counts, ", ")
	var open []string
	last := reviews[len(reviews)-1]
	for _, f := range last.Round.Review.Findings {
		if !factoryFindingSendsBack(f, last.Repeat) {
			continue
		}
		title := factoryReviewWords(f.Title)
		if title == "" {
			continue
		}
		open = append(open, truncateRunes(title, factoryConvergenceTitleLimit))
	}
	for _, earlier := range factoryUnfixedEarlierFindings(i, last.Round) {
		title := factoryReviewWords(earlier.Finding.Title)
		if title == "" {
			continue
		}
		open = append(open, truncateRunes(title, factoryConvergenceTitleLimit))
	}
	if len(open) > 0 {
		reason += "; still open: " + truncateRunes(strings.Join(open, "; "), factoryConvergenceOpenLimit)
	}
	return reason
}

// factoryRoundReviewed reports whether the round's review describes the head the
// round stands on, under the approval it stands on: its own review of that head,
// or a review a restack carried onto it because the rebased commits were the
// ones that review saw (spec §4.3). A review whose findings block readiness is
// not a review of a head that can be marked ready, unless a person accepted
// exactly those findings at this head (design C1, C4).
func factoryRoundReviewed(i FactoryItem, r FactoryRound) bool {
	if factoryRoundReviewCovers(i, r) && factoryRoundReviewClears(i, r) {
		return true
	}
	// A round whose review was skipped at this exact head, under the approval it
	// still stands on, is ready without a review: the choice was the person's.
	return r.ReviewSkip != nil && r.ReviewSkip.HeadSHA != "" && r.ReviewSkip.HeadSHA == r.HeadSHA &&
		factoryRevisionCurrent(i, r.ApprovalRevision)
}

// factoryRoundReviewCovers reports whether the round's review reports on the head
// the round stands on, under the approval it stands on: its own review of that
// head, or a review a restack carried onto it, by the patch-id reasoning above.
// It says nothing about the findings, which is what lets an acceptance answer
// them (design C4).
func factoryRoundReviewCovers(i FactoryItem, r FactoryRound) bool {
	if !factoryRevisionCurrent(i, r.ApprovalRevision) {
		return false
	}
	if r.Review == nil || r.Review.Outcome != "complete" || !r.Review.InputsAccessible || r.Review.Findings == nil {
		return false
	}
	if r.Review.BaseSHA == r.BaseSHA && r.Review.HeadSHA == r.HeadSHA {
		return true
	}
	// A carried review saw the head the restack rebased from: the patch ids
	// matched, which is what makes it the review of this head too.
	return r.CarriedReviewFrom != "" && r.Review.HeadSHA == r.CarriedReviewFrom
}

// factoryRoundCarryReview carries the review and any applicable acceptance
// onto the same round after a move that left its own patches unchanged.
func factoryRoundCarryReview(i FactoryItem, r *FactoryRound, before FactoryRound) {
	rev := before.Review
	if rev == nil || rev.HeadSHA == "" || rev.HeadSHA != before.HeadSHA && rev.HeadSHA != before.CarriedReviewFrom {
		return
	}
	r.CarriedReviewFrom = rev.HeadSHA
	if factoryRoundAcceptanceApplies(i, before) {
		a := *before.Acceptance
		a.HeadSHA = rev.HeadSHA
		r.Acceptance = &a
	}
}

// factoryRoundRepairOwed reports whether the review of this head sends it back.
func factoryRoundRepairOwed(i FactoryItem, r FactoryRound) bool {
	return factoryRoundReviewCovers(i, r) && !factoryRoundReviewClears(i, r)
}

// factoryRoundReviewOfAnOlderHead reports whether the round's review is a
// complete review of a head the round has since left, which no restack carried
// across (spec §4.3). The reviewer read one head while the item moved to
// another, so the review describes work the item no longer stands on: it neither
// marks the new head ready nor is what a repair answers (design C3, decision 4).
func factoryRoundReviewOfAnOlderHead(i FactoryItem, r FactoryRound) bool {
	rev := r.Review
	if rev == nil || rev.Outcome != "complete" || rev.HeadSHA == "" || r.HeadSHA == "" {
		return false
	}
	if rev.HeadSHA == r.HeadSHA || r.CarriedReviewFrom == rev.HeadSHA {
		return false
	}
	if !factoryRevisionCurrent(i, r.ApprovalRevision) {
		// A review under an approval the item has since superseded is answered
		// by the step that continues under the new one, not by reviewing the
		// same head again. A revision that only moved a route leaves the
		// approved plan and spec byte-identical, so it still describes this
		// head and the review of an older one is re-reviewed
		// (factory-recovery-routing-spec.md D6).
		return false
	}
	return true
}

// factoryRoundReviewClears reports whether the round's review leaves readiness
// possible: it sends nothing back for repair (design D5), or a person accepted
// the findings it carries at this head (design C1, C4). An acceptance never
// clears a blocking finding, so the review's blocking ones always stand.
func factoryRoundReviewClears(i FactoryItem, r FactoryRound) bool {
	if r.Review == nil {
		return false
	}
	if !factoryRoundReviewSendsBack(i, r) {
		return true
	}
	return factoryRoundAcceptanceApplies(i, r) && !factoryRoundReviewBlocksAcceptance(i, r)
}

// factoryRoundAcceptanceApplies reports whether a person accepted this round's
// known findings at the head the round now stands on, under the approval it
// stands on (design C4). A restack that carried the review carried the
// acceptance with it: the accepted findings are the ones that review reported,
// and the round says which head it saw, so an acceptance of that head is an
// acceptance of the rebased commits too. Any other moved head leaves the
// acceptance behind, because a finding accepted at one head has not been
// accepted at another.
func factoryRoundAcceptanceApplies(i FactoryItem, r FactoryRound) bool {
	a := r.Acceptance
	if a == nil || a.HeadSHA == "" || !factoryRevisionCurrent(i, r.ApprovalRevision) {
		return false
	}
	if a.HeadSHA == r.HeadSHA {
		return true
	}
	return r.CarriedReviewFrom != "" && a.HeadSHA == r.CarriedReviewFrom
}

// factoryRoundReviewBlocksAcceptance reports whether the round's review carries
// a finding no person may accept: a blocking finding or a severity the factory
// cannot classify, or an unfixed earlier finding of that same kind, which fails
// safe exactly as factoryFindingSendsBack does. A should-fix finding is what an
// acceptance is for (design C4).
func factoryRoundReviewBlocksAcceptance(i FactoryItem, r FactoryRound) bool {
	if r.Review == nil {
		return true
	}
	for _, f := range r.Review.Findings {
		switch f.Severity {
		case "should-fix", "nit":
		default:
			return true
		}
	}
	for _, earlier := range factoryRoundRequiredAnswers(i, r) {
		if factoryFindingAnswerResolved(i, r, earlier.ID) {
			continue
		}
		switch earlier.Finding.Severity {
		case "should-fix":
		default:
			return true
		}
	}
	return false
}

// factoryRoundMovesTo records the head a round now stands on. An acceptance is a
// person's answer for one head's findings, so a head that moves for any reason
// other than a carried restack takes the acceptance with it (design C4): the
// item then behaves as it does for any other unreviewed head.
func factoryRoundMovesTo(r *FactoryRound, head string) {
	if head != "" && head != r.HeadSHA {
		r.PlanEvidence = nil
		r.ReviewSkip = nil
		r.Acceptance = nil
		// Shadow OCR evidence describes the range it was keyed to. A new head is
		// a new candidate, so old evidence is never attached to it (D4). A
		// carried review keeps its own provenance on the report itself.
		r.OCRRun = nil
		// A re-run or target wait recorded for the head the round left describes
		// that head and nothing the new one reports (design D6). A head the
		// factory did not make starts again, so its fresh runs go too (spec N5).
		r.Reruns = nil
		r.TargetWait = nil
		r.FreshRuns = nil
		r.FreshRunFrom = ""
	}
	r.HeadSHA = head
}

// factoryRoundSetPlanEvidence copies the plan evidence onto a round when it
// names the head the round now stands on, and clears it otherwise.
func factoryRoundSetPlanEvidence(r *FactoryRound, head string, ev *FactoryPlanEvidence) {
	if ev == nil || head == "" || ev.HeadSHA != head {
		r.PlanEvidence = nil
		return
	}
	c := *ev
	c.Unplanned = append([]string(nil), ev.Unplanned...)
	c.Commands = append([]FactoryPrePush(nil), ev.Commands...)
	r.PlanEvidence = &c
}

// factoryReviewCarried reports whether the newest round's review was carried
// onto its head by a restack. Such a round needs no reviewer of its own: the
// review it carries is a clean review of the same patches (spec §4.3).
func factoryReviewCarried(i FactoryItem) bool {
	if len(i.Rounds) == 0 {
		return false
	}
	r := i.Rounds[len(i.Rounds)-1]
	return r.CarriedReviewFrom != "" && factoryRoundReviewed(i, r)
}

// factoryReadyNeedsMet answers whether the item's needs allow the ready step
// (spec §4.4). A caller with no view cannot read them, so it is never the one
// that decides readiness: the scheduler, which holds the journal's view, is.
func factoryReadyNeedsMet(view factoryItemView, i FactoryItem) bool {
	if view == nil || len(i.Needs) == 0 {
		return true
	}
	met, _, _ := factoryNeedsMet(view, i)
	return met
}

// factoryNeedsPendingMessage names, for the person and for the journal, the
// needs a ready pull request stepped back to draft for.
func factoryNeedsPendingMessage(view factoryItemView, i FactoryItem) string {
	_, failed, waiting := factoryNeedsMet(view, i)
	ids := append(append([]string{}, waiting...), failed...)
	if len(ids) == 0 {
		return "its needs are no longer met"
	}
	return strings.Join(ids, ", ")
}

// factoryEventReadyEvidence marks the set_draft a ready item derives because its
// readiness evidence changed: the observation could not be read, the pull request
// or its checks are missing, or the checks are not passed on the head (F1).
// Unlike the other drafts this one is a revocation — its completion raises
// `readiness_revoked` — so the marker is what lets a retried decision re-read
// the round's CI instead of dead-ending in a decisionless `needs_input`
// (factory-polish D1).
const factoryEventReadyEvidence = "ready_evidence_changed"

// factoryDraftForReadyEvidence reports whether the draft last effect effectID
// was the ready pull request returned to draft because its readiness evidence
// changed (F1): the round's CI is re-read once the decision is answered.
func factoryDraftForReadyEvidence(i FactoryItem, effectID string) bool {
	if effectID == "" {
		return false
	}
	for _, ev := range i.History {
		if ev.Kind == factoryEventReadyEvidence && ev.EffectID == effectID {
			return true
		}
	}
	return false
}

// factoryDraftForNeeds reports whether effectID is the set_draft a ready item
// derived because one of its needs left ready (spec §4.4). Such a draft is a
// wait, never a revocation: the item goes ready again once its needs are.
func factoryDraftForNeeds(i FactoryItem, effectID string) (string, bool) {
	for _, ev := range i.History {
		if ev.Kind == "needs_pending" && ev.EffectID == effectID {
			return ev.Message, true
		}
	}
	return "", false
}

// factoryReadyEvidence reports whether everything the ready step reads holds:
// the pull request is the item's own, open and a draft, at the round's head on
// the base the round stands on; the round is reviewed and its checks passed
// there.
func factoryReadyEvidence(i FactoryItem, o FactoryObservation) bool {
	return factoryReadyEvidenceOn(i, o, true)
}

// factoryReadyEvidenceDraftOwed reports whether the ready step's evidence
// holds in every part but the draft: the pull request is the item's own, open
// and not a draft, at the round's head on the base the round stands on; the
// round is reviewed and its checks passed there. The draft is the one thing
// the ready step still lacks, and the pull request is the factory's own, so
// returning it to draft and reading it ready again is safe.
func factoryReadyEvidenceDraftOwed(i FactoryItem, o FactoryObservation) bool {
	return factoryReadyEvidenceOn(i, o, false)
}

// factoryReadyEvidenceOn is the ready step's evidence with the draft flag it
// reads: true asks for a draft pull request, and false for one that is not a
// draft.
func factoryReadyEvidenceOn(i FactoryItem, o FactoryObservation, draft bool) bool {
	if len(i.Rounds) == 0 || len(i.PRs) == 0 || o.PR == nil || o.CI == nil {
		return false
	}
	r := i.Rounds[len(i.Rounds)-1]
	p := o.PR
	if !factoryPRMatches(i, *p) || p.State != "open" || p.Draft != draft || p.HeadSHA == "" || p.BaseSHA == "" || p.HeadSHA != r.HeadSHA || !factoryPRBaseSeen(i, r, p.BaseSHA) || o.CI.HeadSHA != r.HeadSHA || !factoryRoundReviewed(i, r) {
		return false
	}
	expected, acknowledged := factoryRequiredChecks(i)
	status, _ := EvaluateFactoryCI(*o.CI, expected, acknowledged)
	return status == "passed"
}
func CompleteFactoryEffect(item FactoryItem, effectID string, outcome FactoryOutcome, now time.Time) (FactoryItem, error) {
	return completeFactoryEffectWithView(item, effectID, outcome, now, nil)
}

// completeFactoryEffectWithView is CompleteFactoryEffect reading the journal's
// view for the conflicting needs of a stack or restack: a conflict with a need
// still unmerged and owned by the factory waits instead of raising a question.
func completeFactoryEffectWithView(item FactoryItem, effectID string, outcome FactoryOutcome, now time.Time, view factoryItemView) (FactoryItem, error) {
	i := factoryCopy(item)
	if len(i.Effects) == 0 {
		return i, ErrFactoryConflict
	}
	idx := len(i.Effects) - 1
	e := &i.Effects[idx]
	if e.ID != effectID || e.Status == "completed" || e.Status == "uncertain" || e.Status == "yielded" || outcome.EffectID != effectID || !outcome.Confirmed {
		return i, ErrFactoryConflict
	}
	e.Status = "completed"
	o := factoryCopy(outcome)
	// factoryCopy round-trips through JSON, and the bridge-internal carriers are
	// never on the wire: they are kept here so a completed outcome still names
	// the iteration, stack conflict or dirty paths it was produced with.
	o.Continuation = outcome.Continuation
	o.StackConflict = outcome.StackConflict
	o.ReviewerDirtyPaths = outcome.ReviewerDirtyPaths
	o.ReportEvent = outcome.ReportEvent
	e.Outcome = &o
	if strings.TrimSpace(o.Error) == "" {
		// A turn that completed cleanly has no transport stall left to name:
		// a retry that succeeded clears a previous attempt's StallCause, so a
		// later synthesis does not report a stall for a turn that ended clean.
		e.StallCause = ""
	}
	if len(o.Verification) > 0 {
		// The criterion evidence a verification effect recorded is kept on the
		// item; older entries stay as historical evidence (design D4).
		factoryMergeCriterionEvidence(&i, o.Verification)
	}
	i.Stage = e.Kind
	now = now.UTC()
	if e.Kind == factoryRetireKind {
		// A retirement is housekeeping on an item that is already over, so it
		// is settled here rather than by any of the rules below: it never
		// raises a decision and never moves the item's state (factory_retire.go).
		return completeRetirement(i, *e, effectID, o, now)
	}
	// A pre-push check that could not run at all is a question for a person:
	// the command is not there, or it is not executable, and the implementer is
	// never asked to fix the host (design C5). It is answered before the generic
	// failure below, which would otherwise call it the worker's failure. Both of
	// the factory's pushes run the check — a round's publish and an update's
	// merge of the target — so both are answered here.
	if factoryPrePushPush(e.Kind) && outcome.StopReason == factoryPrePushUnavailable {
		// Record the bounded typed evidence before the decision, so the item's
		// timeline and settings can show what the host reported without sending
		// the implementer to fix its host.
		if outcome.PrePush != nil && len(i.Rounds) > 0 {
			rec := *outcome.PrePush
			rec.Passed = false
			if rec.Evidence != nil {
				ev := *rec.Evidence
				rec.Evidence = &ev
			}
			i.Rounds[len(i.Rounds)-1].PrePush = &rec
			i.History = append(i.History, FactoryEvent{At: now, Kind: "prepush_unavailable", EffectID: effectID,
				Message: fmt.Sprintf("the pre-push check %s could not run: %s", factoryPrePushLabel(rec), outcome.Error)})
		}
		factoryDecision(&i, factoryPrePushUnavailable, outcome.Error, now)
		return i, nil
	}
	// A pre-push check that ran and failed pushed nothing: the round keeps the
	// work it has, records what the check cost, and the implementer answers it
	// in the round it is already in. No round is spent, so the allowance is not
	// consulted; after three in a row the factory asks a person instead of
	// repairing again (design C4).
	if factoryPrePushPush(e.Kind) && outcome.StopReason == factoryPrePushFailed {
		if len(i.Rounds) == 0 {
			return item, fmt.Errorf("factory: pre-push failure without a round")
		}
		r := &i.Rounds[len(i.Rounds)-1]
		failures := 1
		if r.PrePush != nil && !r.PrePush.Passed && !factoryPrePushCountRestarts(i) {
			// Consecutive failures on this round: a passing check in between
			// starts the count again, which is what makes it "in a row", and so
			// does a person's answer to the decision the count raised.
			failures = r.PrePush.Failures + 1
		}
		rec := FactoryPrePush{}
		if outcome.PrePush != nil {
			rec = *outcome.PrePush
		}
		rec.Passed = false
		rec.Failures = failures
		r.PrePush = &rec
		command := factoryPrePushLabel(rec)
		i.History = append(i.History, FactoryEvent{At: now, Kind: "prepush_failed", EffectID: effectID, Message: fmt.Sprintf("the pre-push check %s failed; nothing was pushed (%d in a row)", command, failures)})
		if failures >= factoryPrePushMaxFailures {
			i.State = "needs_input"
			factoryDecision(&i, "prepush_failed", fmt.Sprintf("the pre-push check %s failed %d times in a row on round %d, so another repair is not the answer", command, failures, r.Number), now)
			return i, nil
		}
		i.State = "repairing"
		i.History = append(i.History, FactoryEvent{At: now, Kind: "effect_completed", EffectID: effectID, Message: e.Kind})
		return i, nil
	}
	if outcome.Error != "" {
		if e.Kind == "review" && outcome.FailureCode == factoryFailureReviewCheckoutChanged {
			// A review whose checkout head differed from the one it was
			// dispatched for, proved by the idle exact reviewer, is a definite
			// invalid review: its stale report is discarded as evidence no one
			// can use, the reviewer is parked through the normal park effect,
			// and the machine-readable failure code is recorded on the effect.
			// The next derivation starts a fresh reviewer at the round's head,
			// spending no repair round and asking nothing of a person (factory
			// stop recovery F2, R2, R3).
			return settleStaleReview(i, e, outcome, effectID, now)
		}
		// The check is evidence about the round whether or not the push that
		// followed it worked. A round whose check passed and whose push then
		// failed was still checked, and the round says so rather than reading as
		// one that was never checked at all (design C4, decision 6).
		if factoryPrePushPush(e.Kind) && outcome.PrePush != nil && outcome.PrePush.Passed {
			factoryRoundPrePushPassed(&i, now, effectID, outcome)
		}
		if e.Kind == "set_ready" && outcome.PR != nil && len(i.PRs) > 0 {
			i.PRs[len(i.PRs)-1] = *outcome.PR
		}
		kind := "worker_failed"
		conflictNeeds := []string{}
		if e.Kind == "set_ready" {
			// A ready step that refused before dispatch says what it was. The pull
			// request's identity, branch, base or head moving outside factory
			// ownership is a conflict; everything else — a round with nothing to
			// describe it, a forge that would not open, a pull request that is not
			// there — is raised under its own kind with its own message, because
			// `conflict` means ownership and nothing else (design D2).
			kind = "ready_refused"
			if outcome.StopReason == factoryStopOwnershipChanged {
				kind = "conflict"
			}
		}
		if e.Kind == "stack" {
			// A base the needs cannot share is a question naming the two needs
			// that conflict. Nothing was pushed, so the plan goes with it and
			// the item plans again once the person answers (spec §4.2).
			kind = "need_conflict"
			conflictNeeds = factoryStackConflictNeedIDs(i, outcome.StackConflict)
			if waiting := factoryConflictNeedsWaiting(view, conflictNeeds); len(waiting) > 0 {
				// A conflicting need is still unmerged and owned by the
				// factory: the item waits in the queue for its head to move
				// or merge, and the question is raised only once the needs
				// are settled (design C3).
				factoryWaitNeedConflict(&i, view, waiting, now)
				return i, nil
			}
			i.Stack = nil
		}
		if e.Kind == "restack" && outcome.BaseSHA == "" {
			// The new base itself could not be made: that is the person's
			// question, and the item plans again once it is answered
			// (factory-polish D5). The plan that failed stays on the item
			// until the derivation re-plans it (factoryRestackRePlanOwed):
			// the delivery pull request's recorded base is read from it, so
			// a need or integration stack is not conflicted for the base
			// the plan it just lost used to name.
			kind = "need_conflict"
			conflictNeeds = factoryStackConflictNeedIDs(i, outcome.StackConflict)
			if waiting := factoryConflictNeedsWaiting(view, conflictNeeds); len(waiting) > 0 {
				// A conflicting need is still unmerged and owned by the
				// factory: the item waits in the queue for its head to move
				// or merge, and the question is raised only once the needs
				// are settled (design C3).
				factoryWaitNeedConflict(&i, view, waiting, now)
				return i, nil
			}
		}
		if e.Kind == "restack" && outcome.BaseSHA != "" {
			// A rebase git could not apply is not a failure: the checkout is back
			// where it was, the base is the one the item now stands on, and the
			// paths are the implementer's next turn to resolve (spec §4.3). No
			// round is consumed, and the checks the old head carried belong to a
			// base that moved.
			i.BaseSHA = outcome.BaseSHA
			if i.Stack != nil {
				i.Stack.State = factoryStackStacked
			}
			if len(i.PRs) > 0 {
				i.PRs[len(i.PRs)-1].BaseSHA = outcome.BaseSHA
			}
			if len(i.Rounds) > 0 {
				i.Rounds[len(i.Rounds)-1].CI = nil
				i.Rounds[len(i.Rounds)-1].Reruns = nil
				i.Rounds[len(i.Rounds)-1].TargetWait = nil
			}
			i.History = append(i.History, FactoryEvent{At: now, Kind: "restack_conflict", EffectID: effectID, Message: outcome.Error})
			i.History = append(i.History, FactoryEvent{At: now, Kind: "effect_completed", EffectID: effectID, Message: e.Kind})
			return i, nil
		}
		if e.Kind == "update" && outcome.BaseSHA != "" {
			// A merge of the target git could not make is not a failure: the
			// merge was aborted, the checkout is where it was, nothing was
			// published, and the implementer's conflict repair on the target
			// is the next step (factory_merge_target.go).
			i.History = append(i.History, FactoryEvent{At: now, Kind: factoryEventUpdateConflict, EffectID: effectID, Message: outcome.Error})
			i.History = append(i.History, FactoryEvent{At: now, Kind: "effect_completed", EffectID: effectID, Message: e.Kind})
			return i, nil
		}
		factoryDecision(&i, kind, outcome.Error, now)
		if kind == "need_conflict" && i.Decision != nil && len(conflictNeeds) > 0 {
			// The needs are named structurally as well as in the reason, so a
			// client offers `drop_need` for one of them and the bridge accepts
			// it for any (factory-polish R2, D2).
			i.Decision.NeedIDs = conflictNeeds
			i.Decision.NeedID = conflictNeeds[0]
		}
		return i, nil
	}
	switch e.Kind {
	case "stack":
		if i.Stack == nil || outcome.BaseSHA == "" {
			return item, fmt.Errorf("factory: missing stack base")
		}
		// The base is fixed: what the plan named is now the commit every later
		// step reads, and the stack says so is stacked (spec §4.2).
		i.Stack.State = factoryStackStacked
		i.BaseSHA = outcome.BaseSHA
	case "spawn":
		if outcome.Worker == nil || outcome.Worker.Role != e.WorkerRole {
			return item, fmt.Errorf("factory: missing spawned worker")
		}
		i.Workers = append(i.Workers, *outcome.Worker)
	case "seed", "publish":
		if outcome.HeadSHA == "" || outcome.TreeSHA == "" {
			return item, fmt.Errorf("factory: missing Git evidence")
		}
		if e.Kind == "publish" && len(i.Rounds) > 0 {
			r := &i.Rounds[len(i.Rounds)-1]
			// The published head is the round's own: an acceptance of the head
			// it carried does not describe this one (design C4).
			factoryRoundMovesTo(r, outcome.HeadSHA)
			r.TreeSHA = outcome.TreeSHA
			factoryRoundSetPlanEvidence(r, outcome.HeadSHA, outcome.PlanEvidence)
			factoryRoundPrePushPassed(&i, now, effectID, outcome)
		}
		if e.Kind == "publish" && len(i.PRs) > 0 {
			i.PRs[len(i.PRs)-1].HeadSHA = outcome.HeadSHA
			// Pushing the merge a conflict repair made makes the forge report
			// the target commit as the pull request's base. The round stands on
			// that commit, so the pull request's base is recorded as it: the
			// base the next observation reads is the factory's own work, not a
			// change made outside its ownership.
			if len(i.Rounds) > 0 && factoryRoundMovedOffBase(i, i.Rounds[len(i.Rounds)-1]) {
				i.PRs[len(i.PRs)-1].BaseSHA = i.Rounds[len(i.Rounds)-1].BaseSHA
			}
		}
		if e.Kind == "publish" {
			i.State = "checking"
		}
	case "restack":
		if i.Stack == nil || outcome.BaseSHA == "" || outcome.HeadSHA == "" || outcome.TreeSHA == "" {
			return item, fmt.Errorf("factory: missing restack evidence")
		}
		// The base is the one the journal named and the item's own commits now
		// stand on it: the stack is stacked again, the new head is the item's
		// published head, and the item waits for CI on it (spec §4.3).
		i.Stack.State = factoryStackStacked
		i.BaseSHA = outcome.BaseSHA
		if len(i.PRs) > 0 {
			i.PRs[len(i.PRs)-1].HeadSHA = outcome.HeadSHA
			i.PRs[len(i.PRs)-1].BaseSHA = outcome.BaseSHA
		}
		if len(i.Rounds) > 0 {
			r := &i.Rounds[len(i.Rounds)-1]
			before := *r
			r.BaseSHA = outcome.BaseSHA
			r.HeadSHA = outcome.HeadSHA
			r.TreeSHA = outcome.TreeSHA
			// The checks and the draft flag the old head carried say nothing
			// about this one: the item waits for the forge to report again.
			r.CI = nil
			r.Reruns = nil
			r.TargetWait = nil
			r.CarriedReviewFrom = ""
			r.PlanEvidence = nil
			r.ReviewSkip = nil
			if outcome.Report != nil && outcome.Report.HeadSHA != "" {
				factoryRoundCarryReview(i, r, before)
			}
			factoryRoundSetPlanEvidence(r, outcome.HeadSHA, outcome.PlanEvidence)
			// A restack that replayed the reviewed patches carried the review,
			// and the acceptance of the head it saw with it. One that did not
			// leaves the round standing on a head no person accepted, so the
			// acceptance goes rather than describing a round it no longer
			// describes (design C4).
			if !factoryRoundAcceptanceApplies(i, *r) {
				r.Acceptance = nil
			}
		}
		i.State = "checking"
		// The restack pushed the rebased head itself, so the item waits on the
		// checks of a head the journal has to date: there is no publish beside
		// it to read the wait from.
		i.History = append(i.History, FactoryEvent{At: now, Kind: factoryEventChecksStarted, Message: "the restack pushed the rebased head; the item waits on its checks"})
	case "update":
		if outcome.BaseSHA == "" || outcome.HeadSHA == "" || outcome.TreeSHA == "" {
			return item, fmt.Errorf("factory: missing update evidence")
		}
		factoryRoundHeadsMoved(&i, outcome, now, effectID, "the update merged the target branch's head and pushed it; the item waits on its checks")
	case "freshrun":
		if len(i.Rounds) == 0 {
			return item, fmt.Errorf("factory: missing round")
		}
		r := &i.Rounds[len(i.Rounds)-1]
		headMoved := outcome.HeadSHA != "" && outcome.TreeSHA != "" && outcome.BaseSHA != ""
		if outcome.FreshRunPending || headMoved {
			// One fresh run tests every failed check, so the head it made
			// remembers each of them: failing again is the work's own failure
			// and never put down to an older target again (spec N1). Read the
			// old head's checks before the move clears them.
			for _, c := range factoryRoundFailedChecks(*r) {
				if factoryRoundHadFreshRun(*r, c.Key) {
					continue
				}
				r.FreshRuns = append(r.FreshRuns, c.Key)
			}
		}
		if outcome.FreshRunPending {
			// The forge accepted the request and its new head has not appeared
			// yet. Remember which head it was asked from, so the head it makes
			// keeps FreshRuns when adopted and a later push starts again (spec
			// N6, N7).
			r.FreshRunFrom = r.HeadSHA
			i.State = "checking"
			break
		}
		if !headMoved {
			// The forge could not ask for a fresh run: the check is recorded
			// as skipped and the item goes back as it always did (design D6,
			// fresh-ci-run).
			for _, rr := range outcome.Reruns {
				if _, ok := factoryRoundRerun(*r, rr.Key); ok {
					continue
				}
				r.Reruns = append(r.Reruns, rr)
			}
			i.State = "checking"
			break
		}
		message := "the fresh run merged the target branch's head and pushed it; the item waits on its checks"
		if outcome.TreeSHA == r.TreeSHA {
			message = "the factory pushed an empty commit to run the checks again; the item waits on its checks"
		}
		factoryRoundHeadsMoved(&i, outcome, now, effectID, message)
	case "create_pr":
		if outcome.PR == nil || outcome.PR.Number <= 0 || !outcome.PR.Draft {
			return item, fmt.Errorf("factory: missing draft PR")
		}
		i.PRs = append(i.PRs, *outcome.PR)
	case "implement", "review", "describe":
		if outcome.Report == nil || outcome.Report.OperationID != effectID {
			return item, fmt.Errorf("factory: missing matching report")
		}
		if outcome.ReportEvent != "" {
			// A report written by a later approved model says which model wrote
			// it and why the first choice could not, once for each report.
			i.History = append(i.History, FactoryEvent{At: now, Kind: "report_model", EffectID: effectID, Message: outcome.ReportEvent})
		}
		if outcome.Report.Outcome == "needs_input" {
			factoryQuestionDecision(&i, outcome.Report.Question, outcome.Report.Reason, now)
			i.Decision.EffectID = e.ID
			// The choices the worker offered travel with the question (design
			// C3), already cleaned by the parser; a report without them leaves
			// the decision as it has always been. The person-only flag travels
			// with them, because it is what says the factory may not answer this
			// question with a recommendation of its own.
			i.Decision.Choices = outcome.Report.Choices
			i.Decision.PersonOnly = outcome.Report.PersonOnly
			break
		}
		if e.Kind == "implement" && len(outcome.Report.LeftForPerson) > 0 {
			// The steps a round could not do are carried on the item, not only
			// on the round (design D4), so nothing is forgotten after the
			// merge. The round's report is the set still open: a step it did is
			// absent and drops out, and a round that reports none leaves the
			// list as it was, so a review or a repair cannot erase what is
			// still owed.
			i.LeftForPerson = factoryCleanLeftForPerson(outcome.Report.LeftForPerson)
		}
		if outcome.Report.Outcome == "partial" {
			// A hand-back is a finished turn of a kind the factory acts on, but
			// never as a round: the plan is not finished, so the round records
			// the work and what is left and stays open for the continuation.
			if e.Kind != "implement" {
				// A review is given or it is not. Half a verdict resumes
				// nothing, so it is the invalid result it always was.
				factoryDecision(&i, "invalid_result", "invalid worker report", now)
				break
			}
			if len(i.Rounds) == 0 {
				return item, fmt.Errorf("factory: missing round")
			}
			r := &i.Rounds[len(i.Rounds)-1]
			report := *outcome.Report
			// The range and the head are the bridge's own evidence: the base
			// the round stands on, and the commit the turn left behind. The
			// model supplies neither, and the round's head is what a
			// continuation starts from.
			if r.BaseSHA != "" {
				report.BaseSHA = r.BaseSHA
			} else if report.BaseSHA == "" {
				report.BaseSHA = e.ExpectedBase
			}
			// The end head is the commit the turn left in the checkout, which is
			// what the continuation starts from and where the commits so far end.
			if outcome.HeadSHA != "" {
				report.HeadSHA = outcome.HeadSHA
			}
			r.Implementation = &report
			if len(outcome.StepCommits) > 0 {
				r.StepCommits = outcome.StepCommits
			}
			factoryRoundMovesTo(r, outcome.HeadSHA)
			r.TreeSHA = outcome.TreeSHA
			i.History = append(i.History, FactoryEvent{At: now, Kind: "handed_back", EffectID: e.ID, Message: factoryRemainingMessage(report.Remaining)})
			// A continuation that changed nothing has nothing to continue from:
			// the same checkout and the same list would be handed back again,
			// so the item stops instead of spending another round on it. Both
			// lists go into the decision — what the round before it left and
			// what this one still leaves — because that is what the person
			// reads to decide what happens next.
			if prev, ok := factoryRoundBefore(i, r.Number); ok && factoryHandBackWithoutProgress(prev, *e, outcome) {
				reason := "the continuation made no new commit; still to do: " + factoryRemainingMessage(report.Remaining)
				if prev.Implementation != nil && prev.Implementation.Outcome == "partial" {
					reason += "; the round before it left: " + factoryRemainingMessage(prev.Implementation.Remaining)
				}
				factoryDecision(&i, "no_progress", reason, now)
				break
			}
			if prev, ok := factoryPreviousHandBack(i, r.Number); ok && factorySameRemaining(prev.Remaining, report.Remaining) {
				factoryDecision(&i, "no_progress", "the continuation handed back the same remaining work twice; previous: "+factoryRemainingMessage(prev.Remaining)+"; now: "+factoryRemainingMessage(report.Remaining), now)
				break
			}
			break
		}
		if outcome.Report.Outcome != "complete" {
			factoryDecision(&i, "invalid_result", "invalid worker report", now)
			break
		}
		if len(i.Rounds) == 0 {
			return item, fmt.Errorf("factory: missing round")
		}
		r := &i.Rounds[len(i.Rounds)-1]
		if e.Kind == "implement" {
			r.Implementation = outcome.Report
			if len(outcome.StepCommits) > 0 {
				r.StepCommits = outcome.StepCommits
			}
			factoryRoundMovesTo(r, outcome.HeadSHA)
			r.TreeSHA = outcome.TreeSHA
		} else if e.Kind == "describe" {
			// The describe step's narration replaces the newest round's
			// description, leaving its own round note and history intact.
			if r.Implementation == nil {
				r.Implementation = &FactoryReport{OperationID: e.ID, Outcome: "complete", Summary: outcome.Report.Summary}
			}
			if outcome.Report.Narration != nil {
				narration := *outcome.Report.Narration
				r.Implementation.Narration = &narration
			}
			i.State = "checking"
			i.History = append(i.History, FactoryEvent{At: now, Kind: "described", EffectID: e.ID, Message: "the pull request description was rewritten as the whole change"})
		} else {
			// The round records the review as the reviewer reported it: a
			// finding in code the repair did not touch carries the reviewer's
			// outsideRepair label (design D5), and its severity stands. A
			// defect the item's change introduced is not outside the repair
			// (design D1).
			review := *outcome.Report
			r.Review = &review
			r.FinishedAt = now
			// A review whose checks changed the checkout is recorded as the fact
			// it is (design D4): the paths the bridge found and reset, named in
			// the history beside the review they belong to. Nothing was refused,
			// so no decision is raised — the review stands, and the person and
			// the implementer can see what its checks touched.
			if len(outcome.ReviewerDirtyPaths) > 0 {
				i.History = append(i.History, FactoryEvent{At: now, Kind: "reviewer_checkout_dirty", EffectID: effectID, Message: "the review's checks changed the checkout: " + strings.Join(outcome.ReviewerDirtyPaths, ", ") + "; it was reset to the reviewed head"})
			}
		}
	case "rerun":
		if len(i.Rounds) == 0 {
			return item, fmt.Errorf("factory: missing round")
		}
		r := &i.Rounds[len(i.Rounds)-1]
		for _, rr := range outcome.Reruns {
			if _, ok := factoryRoundRerun(*r, rr.Key); ok {
				continue
			}
			if rr.RequestedAt == nil {
				at := now
				rr.RequestedAt = &at
			}
			r.Reruns = append(r.Reruns, rr)
		}
		i.State = "checking"
	case "close_pr":
		// The pull request the person's close ended is recorded as the forge
		// answered it, the way set_ready and set_draft keep theirs (factory
		// pause and close D3): the bridge's own read after the close is the
		// row's state, so a later reader of the journal — the Studio, or a
		// paused item's observation — agrees with the forge. A forge with no
		// closer left it open and said so, and the read says the same.
		if outcome.PR != nil && len(i.PRs) > 0 && outcome.PR.Number == i.PRs[len(i.PRs)-1].Number {
			i.PRs[len(i.PRs)-1] = *outcome.PR
		}
	case "park", "resume":
		for n := range i.Workers {
			if e.Worker != nil && i.Workers[n].AgentID == e.Worker.AgentID {
				i.Workers[n].Parked = e.Kind == "park"
				if e.Kind == "resume" && outcome.Worker != nil && outcome.Worker.AgentID == e.Worker.AgentID && outcome.Worker.SessionID != "" {
					i.Workers[n].SessionID = outcome.Worker.SessionID
				}
			}
		}
	case "set_ready":
		if outcome.PR == nil || !factoryPRMatches(i, *outcome.PR) || outcome.PR.Draft || outcome.PR.HeadSHA != e.ExpectedHead || !factoryReadyBaseSeen(i, outcome.PR.BaseSHA, e.ExpectedBase) {
			return item, fmt.Errorf("factory: ready confirmation mismatched")
		}
		i.PRs[len(i.PRs)-1] = *outcome.PR
		i.State = "ready"
	case "set_draft":
		if outcome.PR != nil && len(i.PRs) > 0 {
			if factoryDraftForOwnership(i, effectID) {
				// The draft was derived for a change outside factory ownership:
				// the journal keeps the identity, branch, base and head it
				// recorded, because overwriting them with the foreign values
				// would erase the difference the conflict is about and leave the
				// person's adoption nothing to adopt (design D2). Only the draft
				// flag is the factory's own change.
				kept := i.PRs[len(i.PRs)-1]
				kept.Draft = outcome.PR.Draft
				i.PRs[len(i.PRs)-1] = kept
			} else {
				i.PRs[len(i.PRs)-1] = *outcome.PR
			}
		}
		if proposalID, ok := factoryRevisionTransition(i, effectID); ok {
			// A revision transition is not the external-conflict redraft: the
			// ready PR was returned to draft so the authorized revision can
			// activate, so no conflict decision is recorded and the item waits
			// at the boundary rather than asking for input.
			i.History = append(i.History, FactoryEvent{At: now, Kind: "revision_transition_drafted", EffectID: effectID, Message: proposalID})
			factoryChecksStarted(&i, now, "the revision transition returned the ready pull request to draft; the item waits on the checks of the head the revision pushes")
			break
		}
		if i.Stack != nil && i.Stack.State == factoryStackRestacking {
			// The ready pull request returned to draft so the item's commits can
			// be replayed onto the base a need moved to: that is not an external
			// conflict, and the restack is the next step (spec §4.3).
			i.History = append(i.History, FactoryEvent{At: now, Kind: "restack_pending", EffectID: effectID, Message: i.Stack.BaseBranch})
			factoryChecksStarted(&i, now, "the pull request went back to draft for the restack onto the base a need moved to; the item waits on that head's checks")
			break
		}
		if factoryDraftForAdoptedHead(i, effectID) {
			// The ready pull request returned to draft because it stands on a head an
			// adoption moved the item onto: nothing was revoked, and that head's
			// checks and its review are the next steps (design D2).
			factoryChecksStarted(&i, now, "the adopted head went back to draft so its checks and its review run before it merges")
			break
		}
		if factoryDraftForConflict(i, effectID) {
			// The ready pull request returned to draft for the repair of a
			// conflict with its base: nothing was revoked, and the implementer's
			// turn that merges the target branch is the next step.
			factoryChecksStarted(&i, now, "the pull request went back to draft to repair a conflict with its base; the item waits on the head the repair pushes")
			break
		}
		if factoryDraftForUpdate(i, effectID) {
			// The ready pull request returned to draft to be brought up to date
			// with a target that moved after its checks ran: nothing was
			// revoked, and the update is the next step.
			factoryChecksStarted(&i, now, "the pull request went back to draft to be brought up to date with its target branch; the item waits on the head the update pushes")
			break
		}
		if _, ok := factoryDraftForNeeds(i, effectID); ok {
			// The ready pull request went back to draft because a need left
			// ready (spec §4.4): nothing was revoked, so no conflict decision is
			// recorded and the item waits here, deriving set_ready again once
			// every need is met.
			factoryChecksStarted(&i, now, "the pull request went back to draft because a need left ready; the item waits on the checks of the head it re-readies")
			break
		}
		if factoryDraftForOwnership(i, effectID) {
			// The ready pull request went back to draft because its identity,
			// branch, base or head changed outside factory ownership: that is the
			// ownership conflict, and the adoption it admits is the person's
			// answer (design D2). `conflict` means ownership only, so this is not
			// a revoked readiness.
			factoryDecision(&i, "conflict", "PR identity, branch, base, or remote head changed outside factory ownership", now)
			break
		}
		if step, ok := factoryDraftForWork(i, effectID); ok {
			// The ready pull request went back to draft so the step the item
			// owes runs on a draft: nothing was revoked, and the step the
			// journal names is the next one derived.
			factoryChecksStarted(&i, now, factoryDraftForWorkReason(step))
			break
		}
		factoryDecision(&i, "readiness_revoked", "PR readiness revoked after revision or CI evidence changed", now)
	}
	i.History = append(i.History, FactoryEvent{At: now, Kind: "effect_completed", EffectID: effectID, Message: e.Kind})
	return i, nil
}

// FactoryController owns scheduling after Task 5 explicitly opens its recovery gate.
type FactoryController struct {
	store   *FactoryStore
	effects FactoryEffects
	hosts   map[string]factoryHost
	now     func() time.Time
	// pausedObserved is when each paused item's pull request was last
	// observed, keyed by item id, under obsMu. It is memory only: after a
	// restart a stopped item is observed once, which is fine (factory pause
	// and close D2).
	pausedObserved map[string]time.Time
	mu             sync.Mutex
	ready          bool
	closing        bool
	active         sync.WaitGroup
	// pendingSlots is the lane effects admitted for dispatch but not yet
	// settled, keyed by effect id, under mu. A spawn or a resume claims a
	// slot only when the host has one free beyond these, so two dispatches
	// in one pass (or one pass and the next) cannot oversubscribe a host
	// with fewer slots than concurrent spawns.
	pendingSlots map[string]struct{}
	// tickWait makes tick wait for the effects it dispatched to settle before
	// it returns. It is a test seam: production leaves it false so a pass is
	// never held up by slow checkout or forge work, and a single-tick unit
	// test turns it on so it can read settled state after one pass.
	tickWait bool
	// collectors counts the collections a recovery pass handed to a background
	// goroutine (fast restart, R2 decision 6). Quiesce waits for them for a
	// bounded time and logs the ones still running by item and effect, so a
	// collector that ignores its context cannot hold a shutdown open forever.
	// They are counted apart from active, which holds the dispatch goroutines.
	collectors  sync.WaitGroup
	execCancels map[string]context.CancelFunc
	// collectCancels holds each collection a recovery pass handed to a
	// background goroutine, keyed by effect (fast restart, R2 decision 6). One
	// collector runs per effect: a pass that finds the effect already being
	// collected leaves it alone. Quiesce cancels it with execCancels: a collected
	// turn still running must not hold a graceful shutdown open for its length.
	// The effect stays dispatched, so the next boot collects it again.
	collectCancels map[string]*factoryCollector
	// Tests may pause after durable dispatch and before execution admission.
	beforeExecute func()
	// Tests may pause an admitted goroutine before its adapter call.
	afterAdmission func(context.Context)
	// beforeHandOverCreate is a seam between the two journal appends a
	// hand_over makes — the close of this run and the create of the draft — so
	// a test can prove what a failure between them leaves behind. It is nil
	// outside tests.
	beforeHandOverCreate func() error
	// queueContextHook is called each time a read builds the queue's derived
	// context, so a test can hold one read to one build (fast statuses spec
	// D3). It is nil outside tests.
	queueContextHook func()
	wake             chan struct{}
	readyWake        chan struct{}
	// completionProgress records that a pass moved a reviewed merge batch. A
	// batch sends one reviewed merge per pass, so the pass that follows one is
	// due at once rather than after the poll delay: Run reads and clears this
	// after each pass.
	completionProgress atomic.Bool
	after              func(time.Duration) <-chan time.Time
	// passWatchAfter is how the stuck-pass watchdog waits between looks
	// (factory_health.go). It is a seam of its own rather than the loop's
	// after: a test drives the five-minute threshold without sleeping and
	// the loop's poll delay stays what the loop waits on.
	passWatchAfter func(time.Duration) <-chan time.Time
	// retireSweptAt is the bridge time of the last retirement pass that read
	// the whole journal. Every ten minutes the retire pass reads ListAll
	// instead of the hot list, so an archived item that still holds a
	// checkout is retired eventually (spec D2).
	retireSweptAt time.Time
	// stuckDir is where a stuck pass writes its goroutine dump
	// (factory_watchdog.go). It is empty when the controller has no store.
	stuckDir string
	// selfRestart, when set, asks for a forced restart of the running build.
	// A nil seam only dumps and reports (factory_watchdog.go).
	selfRestart func(reason string)
	// obsMu guards obs and tickObs: the scheduler and the ready monitor both
	// observe items. See factory_forge_errors.go.
	obsMu sync.Mutex
	obs   factoryObserveState
	// healthMu guards health, the Run loop's own record of its passes
	// (factory_health.go). It is taken alone and before obsMu, never nested
	// under it, so a health read cannot hold a lock the tick waits on.
	healthMu sync.Mutex
	health   factorySchedulerHealth
	// signals caches the early warnings computed read-only from the journal
	// (factory_signals.go). It is recomputed at most once per
	// factorySignalsTTL.
	signals factorySignalsCache
	// tmpUse measures the system temp filesystem's used percentage for the
	// host's tmp_space signal. Nil is the platform probe.
	tmpUse func() factoryDiskUse
	// requestCeiling is the agent's request_ceiling_seconds in nanoseconds
	// when the daemon knows it, or 0 when unknown.
	requestCeiling atomic.Int64
	// noteMu guards stopCancelSeen: the stop_cancel_children_uncertain
	// records this controller has already journalled in its boot, keyed by item
	// and message. A new boot starts with none, so the record repeats once
	// after a restart but not on every pass within it.
	noteMu         sync.Mutex
	stopCancelSeen map[string]bool
	// pause is the host's pause as the last tick read it. It is a read-through
	// mirror of the durable setting, not a second source of truth: the gate
	// must not read the settings file while it holds mu, and Health reads
	// memory only. Nil means not paused.
	pause atomic.Pointer[contract.FactoryPause]
	// tickObs holds the observations the running tick has already made, by item
	// id, so one tick reads each item once. It is nil outside a tick.
	tickObs map[string]factoryObservedResult
	// projectSettings reads the settings of the project a factory item
	// belongs to, which is where the effective automatic-assessment
	// preference lives. A nil seam means no project override is known, and
	// the documented default applies.
	projectSettings func(projectRoot string) (ProjectSettings, bool)
	// planner judges a proposed plan revision when a project's assessment
	// intent asks for one. A nil seam is the unavailable default: no planner
	// is contacted, nothing is retried, and the intent waits for an explicit
	// request.
	planner revisionPlanner
	// pulls, when set, is told about a pull request the controller first
	// stored on an item, so the fleet's one index of pull requests knows it.
	// A controller built without a fleet records nothing.
	pulls func(item FactoryItem, pr FactoryPR)
	// observeItem, when set, is told about an item after each update the
	// controller stores, so the backlog entry that started the work can follow
	// it (backlog_reconcile.go). A controller built without one observes
	// nothing.
	observeItem func(item FactoryItem)
	// slotLimit is the host's agent-slot limit, the most lanes its factory can
	// run. A host setting above it is honoured as the limit and reported as
	// such, so the stored value is kept and the effective one is capped.
	slotLimit int
	// capacityMu guards capacities, the capacity report each host last
	// answered and when the home read it (multi-host factory design H5,
	// decision 1). The reports are the home's scheduler memory, never the
	// journal's.
	capacityMu sync.Mutex
	capacities map[string]factoryHostCapacityReport
	// hostOrder is the peer hosts in the order the operator listed them, as
	// the adapter that registered them recorded it (factoryHostOrder). A host
	// no order names is read by name after these, and the local host comes
	// first (multi-host factory design H5, choice order 3).
	hostOrder []string
	// capacitySource, when set, answers a host's capacity report instead of
	// calling the host seam. It is a seam for tests that state a host's
	// capacity without a daemon.
	capacitySource func(ctx context.Context, hostID string, item FactoryItem) (FactoryHostCapacity, error)
	// memoryAvailable reads the host's available memory, or false when its
	// platform cannot say (factory_memory.go). Nil is the platform probe.
	memoryAvailable func() (int64, bool)
	// hostGranted, when set, answers whether a grant covers an item's project
	// on a peer host. It is a seam for tests; nil treats every configured
	// peer host as a grant that governs the project it was registered for.
	hostGranted func(hostID, projectRoot string) bool
	// hostWaitsMu guards hostWaits, the no-eligible-host wait each item was
	// last found in (factory_placement.go). It is memory, not journal.
	hostWaitsMu sync.Mutex
	hostWaits   map[string]factoryHostWait
	// diskSpace measures the free and total bytes of the filesystem holding a
	// path (factory_disk.go). It is a seam so a test can state a host's room
	// without filling a disk, and so a platform that cannot answer reports
	// unknown rather than zero. Nil is the platform default.
	diskSpace func(path string) (free, total int64, ok bool)
	// planUsageMu guards planUsage, the seam the factory reads a provider's
	// subscription-plan usage through (factory_provider_usage.go). It is its own
	// lock because the seam is read from paths that already hold mu.
	planUsageMu sync.Mutex
	// planUsage is plan 2's holder, answering a provider's newest reading and
	// whether it is fresh, every reading this host holds, and an ask for new
	// ones. A zero value is a host with no reader, and the factory then plans
	// exactly as it did before this design (plan 4 decision 5).
	planUsage factoryPlanUsage
	// workerAsk reads the request a worker's agent is parked on, from the fleet
	// (factory_worker_ask.go). It is guarded by obsMu. Nil reports none.
	workerAsk func(agentID string) (FactoryWorkerAsk, bool)
	// workerRequest reads a worker's pending request as the factory has to see
	// it to answer the ones that are its own, and workerRefuse answers one by
	// the path a person's answer takes (factory_worker_request.go). Both are
	// guarded by obsMu. Nil answers nothing.
	workerRequest func(agentID string) (FactoryWorkerRequest, bool)
	workerRefuse  func(sessionID, requestID string) error
	// providerSlotProbe reads how many requests a capped provider profile
	// holds now from the shared slot lease state, and false when it cannot be
	// read here (factory_provider_pool_schedule.go). It is guarded by obsMu.
	// Nil serves no count rather than zero.
	providerSlotProbe func(provider string, slots int) (int, bool)
	// marshalTurn names the provider the always-on Marshal thread is running a
	// turn on now, or "" when it runs none or its provider is not known. It is
	// guarded by obsMu and called under the controller's lock, so it must
	// answer from memory (priority routing R7). Nil answers "".
	marshalTurn func() string
	// hostReachMu guards reach, each host's reachability as the home last
	// knew it (multi-host factory design H7, decision 1): a host is
	// unreachable when its tunnel is down, or its capacity call has failed
	// for two consecutive reads. It is scheduler memory, never the journal's.
	hostReachMu sync.Mutex
	reach       map[string]factoryHostReach
	// hostTunnel, when set, answers a host's tunnel state: since when it is
	// down, and false when it is live. It is wired from the daemon's tunnel
	// helper report, and nil reads every host's tunnel as live.
	hostTunnel func(hostID string) (since time.Time, down bool)
}

// factoryTickWaitsDispatched is the test seam tickWait copies at construction:
// production leaves it false, and a package test turns it on in init so every
// single-tick unit test waits for the effects its pass dispatched.
var factoryTickWaitsDispatched bool

func NewFactoryController(store *FactoryStore, effects FactoryEffects, now func() time.Time) *FactoryController {
	if now == nil {
		now = time.Now
	}
	// Every instant the controller journals — event times, effect times, a
	// round's start — is UTC, whatever zone the host's clock reads in. The
	// derivation normalizes its own now; the controller's other paths (a park
	// that waits, a retarget, a resume after waiting) take theirs from here.
	clock := now
	now = func() time.Time { return clock().UTC() }
	hosts := map[string]factoryHost{}
	if provider, ok := effects.(interface{ factoryHosts() map[string]factoryHost }); ok {
		for id, h := range provider.factoryHosts() {
			hosts[id] = h
		}
	}
	if hosts[factoryHostLocal] == nil {
		if fx, ok := effects.(*factoryEffects); ok {
			hosts[factoryHostLocal] = fx.localHost()
		} else {
			hosts[factoryHostLocal] = newFactoryLocalHost(nil, nil, nil)
		}
	}
	order := []string(nil)
	if provider, ok := effects.(interface{ factoryHostOrder() []string }); ok {
		for _, id := range provider.factoryHostOrder() {
			if id == factoryHostLocal || hosts[id] == nil {
				continue
			}
			order = factoryHostOrderAppend(order, id)
		}
	}
	c := &FactoryController{store: store, effects: effects, hosts: hosts, hostOrder: order, now: now, execCancels: map[string]context.CancelFunc{}, collectCancels: map[string]*factoryCollector{}, pendingSlots: map[string]struct{}{}, tickWait: factoryTickWaitsDispatched, wake: make(chan struct{}, 1), readyWake: make(chan struct{}, 1), after: time.After, passWatchAfter: time.After, diskSpace: defaultDiskSpace(), capacities: map[string]factoryHostCapacityReport{}, memoryAvailable: factoryMemoryAvailable, hostWaits: map[string]factoryHostWait{}, reach: map[string]factoryHostReach{}}
	// The seed reads an approved picture's bytes from the store, so the effects'
	// local host reaches the pictures this store holds (pictures P2).
	if store != nil {
		if fx, ok := effects.(*factoryEffects); ok && fx != nil {
			fx.setPictureStore(&store.pictures)
			fx.pictures = newFactoryPictureReviews(fx.fleet, filepath.Join(store.dir, "picture-reviews"), now)
			fx.setMarkChecks(c.markChecks)
		}
	}
	if store != nil {
		c.stuckDir = filepath.Join(store.dir, "..", "stuck-pass")
	}
	// Health, the queue and the admission gate all read this mirror. A pause
	// survives a restart, so the replacement must report it before its first
	// tick — and before an HTTP or MCP pause measures an idempotent repeat.
	c.refreshPause()
	if store != nil {
		store.hostKnown = func(name string) bool {
			if name == factoryHostLocal {
				return true
			}
			_, ok := c.hosts[name]
			return ok
		}
	}
	return c
}

// hostFor resolves one host by id, defaulting an item from before placement to
// the local host.
func (c *FactoryController) hostFor(hostID string) (factoryHost, error) {
	if hostID == "" {
		hostID = factoryHostLocal
	}
	if h := c.hosts[hostID]; h != nil {
		return h, nil
	}
	if hostID == factoryHostLocal {
		if fx, ok := c.effects.(*factoryEffects); ok {
			return fx.localHost(), nil
		}
		return newFactoryLocalHost(nil, nil, nil), nil
	}
	return nil, fmt.Errorf("%w: unknown factory host %q", ErrFactoryRefused, hostID)
}

// hostForWorker resolves the host a worker runs on: its own recorded host when
// it has one, else the item's host, else the local host for a journal written
// before either was recorded.
func (c *FactoryController) hostForWorker(item FactoryItem, worker *FactoryWorker) (factoryHost, error) {
	if worker != nil && worker.Host != "" {
		return c.hostFor(worker.Host)
	}
	return c.hostFor(factoryItemHost(item))
}

// SetPullRecorder installs the recorder the controller calls when it first
// stores a pull request on an item. A nil recorder records nothing.
func (c *FactoryController) SetPullRecorder(fn func(item FactoryItem, pr FactoryPR)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pulls = fn
}

// SetItemObserver installs the observer the controller calls with an item after
// each update it stores. It is called after the append, never instead of it,
// and it is reconciling rather than exact: the backlog compares the item with
// the entry that started from it (backlog_reconcile.go). A nil observer
// observes nothing.
func (c *FactoryController) SetItemObserver(fn func(item FactoryItem)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.observeItem = fn
}

// SetProjectSettings installs the lookup for a project's stored settings: the
// preferences that are project policy rather than handoff configuration —
// whether a proposed plan is assessed automatically, whether plan revisions are
// delegated to a planner client, and whether the factory answers a worker's own
// in-scope recommendation. A nil lookup leaves every one of them at its
// documented default.
//
// It is installed when the bridge is wired and before the controller runs, so
// the readers (autoAssess, revisionDelegated, answersRecommendation) take it
// without the controller's lock. A project the lookup knows nothing about may
// answer false, which is the same as the zero settings: every preference keeps
// its default.
func (c *FactoryController) SetProjectSettings(fn func(projectRoot string) (ProjectSettings, bool)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.projectSettings = fn
}

// noteItem tells the observer about an item an update just stored. Like the
// pull recorder, the observer is installed when the bridge is wired and before
// the controller runs, so it is read without the controller's lock: several
// update paths already hold it.
func (c *FactoryController) noteItem(item FactoryItem) {
	if c.observeItem != nil {
		c.observeItem(item)
	}
}

// SetSlotLimit installs the host's agent-slot limit: the most lanes its factory
// may run. It is the same limit the fleet applies to concurrent agents, so a
// lane can never ask for a slot the fleet will not give. A value below one is
// the daemon's default of four, which is what the flag's zero means.
func (c *FactoryController) SetSlotLimit(n int) {
	if n < 1 {
		n = factoryDefaultSlotLimit
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.slotLimit = n
}

// factoryDefaultSlotLimit is the daemon's agent-slot limit when its flag asks
// for none, and what a controller built without SetSlotLimit reports.
const factoryDefaultSlotLimit = 4

// factoryMaxWorkersPerItem is the most agent slots one work item can hold at
// once, and so the number a host's slots are divided by to get its lanes.
//
// The factory's own rules answer it. A worker is spawned for exactly one of two
// roles — SpawnFactoryWorker refuses any other — and an item keeps one worker
// per role: factoryWorker reads the item's last non-retired worker of a role,
// and a reviewer whose route changed under a newer approval is replaced rather
// than kept beside its successor. So an item runs one implementer and one
// reviewer, and nothing in the journal bounds them to one at a time: an
// implementer resumed to repair a candidate can hold its slot while the reviewer
// that raised the finding is still running until its own park settles.
const factoryMaxWorkersPerItem = 2

// factorySlotsPerLane is the slot count one lane may take: the workers an item
// can hold at once.
func factorySlotsPerLane() int {
	if factoryMaxWorkersPerItem < 1 {
		return 1
	}
	return factoryMaxWorkersPerItem
}

// slotLimitNow reads the slot limit under the controller's lock.
func (c *FactoryController) slotLimitNow() int {
	if c == nil {
		return factoryDefaultSlotLimit
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.slotLimit < 1 {
		return factoryDefaultSlotLimit
	}
	return c.slotLimit
}

// factoryLanesCeiling is the most lanes a host with this many slots can run: one
// lane per item, and one item per factorySlotsPerLane() slots. It is never below
// one, because a host with fewer slots than an item can hold workers still runs
// one item at a time.
func factoryLanesCeiling(slots int) int {
	ceil := slots / factorySlotsPerLane()
	if ceil < 1 {
		return 1
	}
	return ceil
}

// effectiveLanes caps a stored lane count at what the host's agent slots can
// actually run. The stored value is kept; only the count actually run is
// reduced.
//
// The cap is not the slot count: a lane is one item's step and an item can hold
// two workers at once (factoryMaxWorkersPerItem), so a lane count equal to the
// slot count promises the host more workers than it has slots. Sixteen lanes on
// sixteen slots asked for up to thirty-two agents, and the pass that asked for
// them took every slot and then blocked on one more (factory reliability
// finding 2).
func (c *FactoryController) effectiveLanes(lanes int) int {
	limit := factoryLanesCeiling(c.slotLimitNow())
	if lanes > limit {
		return limit
	}
	return lanes
}

// factoryLanesCapReason says why the effective lane count is below the stored
// one, in words a person can act on, or "" when nothing capped it. It names both
// numbers the cap comes from — the host's slots and the workers one item can
// hold — so a stored 16 on a 16-slot host is explained rather than silently
// halved.
func factoryLanesCapReason(stored, effective, slots int) string {
	if effective >= stored {
		return ""
	}
	ceiling := factoryLanesCeiling(slots)
	lanes, workers, slotCount := "lanes", "workers", "slots"
	if ceiling == 1 {
		lanes = "lane"
	}
	if factorySlotsPerLane() == 1 {
		workers = "worker"
	}
	if slots == 1 {
		slotCount = "slot"
	}
	return fmt.Sprintf("This host runs %d %s because it has %d agent %s and one work item can hold %d %s at once, so its slots run %d %s. The %d %s you stored are kept and run again when the host has more slots.",
		effective, lanes, slots, slotCount, factorySlotsPerLane(), workers, ceiling, lanes, stored, lanes)
}

// factoryHostSettingsState is the answer both host-settings routes send: the
// stored settings, the host's agent-slot limit, the lanes actually in use, and
// why they are fewer than the stored count when they are.
//
// With lanes counted per host (hostLanes set, or more than one host) the
// effective lanes are the local host's own, exactly what the scheduler counts:
// capped by its fresh capacity report and its floors as well as its slots
// (multi-host factory design H6). With one host and one lanes setting it is
// the single-pool cap, unchanged (decision 6).
func (c *FactoryController) factoryHostSettingsState(settings FactoryHostSettings, etag string) FactoryHostSettingsState {
	slots := c.slotLimitNow()
	localSetting := factoryHostLaneSetting(settings, factoryHostLocal)
	effective := c.effectiveLanes(localSetting)
	reason := factoryLanesCapReason(localSetting, effective, slots)
	if c.factoryLanesPerHost() {
		perHost := c.hostEffectiveLanes(factoryHostLocal, settings)
		if perHost != effective {
			effective = perHost
			reason = c.factoryHostLanesCapReason(settings, factoryHostLocal, localSetting, effective, slots)
		}
	}
	return FactoryHostSettingsState{
		Settings:        settings,
		SlotLimit:       slots,
		Effective:       effective,
		LaneCeiling:     factoryLanesCeiling(slots),
		EffectiveReason: reason,
		ETag:            etag,
	}
}

// Item returns one item from the journal, and whether it is there.
func (c *FactoryController) Item(id string) (FactoryItem, bool) {
	if c == nil || c.store == nil {
		return FactoryItem{}, false
	}
	i, err := c.store.Get(id)
	return i, err == nil
}

// Items returns every item in the journal, archived ones included: the
// reconciler's adoption pass, the usage owner map and the pull index all
// resolve work an item holds long after it closed.
func (c *FactoryController) Items() []FactoryItem {
	if c == nil || c.store == nil {
		return nil
	}
	return c.store.ListAll()
}

// noteNewPulls tells the recorder about each pull request the update added, so
// the fleet's index gains a record the moment the factory journals one.
func (c *FactoryController) noteNewPulls(before, after FactoryItem) {
	if c.pulls == nil || len(after.PRs) <= len(before.PRs) {
		return
	}
	for _, pr := range after.PRs[len(before.PRs):] {
		c.pulls(after, pr)
	}
}

// RequestRepair issues the item's existing repair for a person who asked for
// it: the controller's own scheduler then dispatches the round, with its usual
// guards. A decision that blocks dispatch is cleared, and when the round
// allowance is already spent the request buys exactly one more round, recorded
// as a FactoryGrant whose reason says who asked. It reports whether it granted
// that round.
func (c *FactoryController) RequestRepair(itemID, requestID, reason string) (FactoryItem, bool, error) {
	if c == nil || c.store == nil {
		return FactoryItem{}, false, ErrFactoryConflict
	}
	item, err := c.store.Get(itemID)
	if err != nil {
		return FactoryItem{}, false, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closing {
		return FactoryItem{}, false, ErrFactoryUnavailable
	}
	granted := false
	// One clock reading stamps both the grant and the event that marks it as a
	// repair request: factoryGrantIsRepairRequest pairs them by instant and
	// reason, so two readings would make a repair read as a retry.
	now := c.now()
	saved, err := c.internalUpdate(item, "requested_repair", func(dst *FactoryItem) error {
		switch dst.State {
		case "draft", "closed", "stopped", "discarded":
			return fmt.Errorf("%w: item %s is %s", ErrFactoryConflict, dst.ID, dst.State)
		}
		if factoryRepairRounds(*dst) >= factoryAllowance(*dst) {
			dst.Grants = append(dst.Grants, FactoryGrant{
				ID: requestID, Reason: reason, AdditionalRounds: 1, At: now,
			})
			granted = true
		} else if strings.TrimSpace(reason) != "" {
			// The allowance is not spent, so no round is bought: the grant
			// carries the person's instruction to the next step without adding
			// a round, and factoryRetryReasonSection delivers it.
			dst.Grants = append(dst.Grants, FactoryGrant{
				ID: requestID, Reason: reason, AdditionalRounds: 0, At: now,
			})
		}
		dst.Decision = nil
		dst.State = "repairing"
		dst.History = append(dst.History, FactoryEvent{At: now, Kind: "requested_repair", Message: reason})
		return nil
	})
	if err != nil {
		return saved, false, err
	}
	c.Wake()
	return saved, granted, nil
}

// autoAssess reports whether a proposal saved for projectRoot records an
// assessment intent. The project's setting is optional and absent means on;
// without a lookup seam there is no override to consult, so the default holds.
func (c *FactoryController) autoAssess(projectRoot string) bool {
	var ps ProjectSettings
	if c.projectSettings != nil {
		if got, ok := c.projectSettings(projectRoot); ok {
			ps = got
		}
	}
	return autoAssessPlanChanges(ps)
}

// answersRecommendation reports whether the item's project lets the factory
// answer a worker's question with the worker's own in-scope recommendation.
// Without a lookup seam there is no override to consult, so the default
// holds, which is on (factory reliability finding 9).
func (c *FactoryController) answersRecommendation(projectRoot string) bool {
	var ps ProjectSettings
	if c.projectSettings != nil {
		if got, ok := c.projectSettings(projectRoot); ok {
			ps = got
		}
	}
	return factoryAnswersRecommendation(ps.FactoryDefaults)
}

// autoSettles reports whether the item's project lets the factory run one
// automatic "Check again" before a recovery decision waits on a person. Without a
// lookup seam there is no override to consult, so the default holds, which is on
// (spec R4).
func (c *FactoryController) autoSettles(projectRoot string) bool {
	var ps ProjectSettings
	if c.projectSettings != nil {
		if got, ok := c.projectSettings(projectRoot); ok {
			ps = got
		}
	}
	return factoryAutoSettle(ps.FactoryDefaults)
}

// factoryRecommendedChoice is the way forward the worker marked as its own
// pick: the choice the factory takes when it answers the question itself. A
// list with nothing marked, or a mark on a label that says nothing, answers
// false, and the question stays the person's.
func factoryRecommendedChoice(choices []FactoryChoice) (string, bool) {
	for _, choice := range choices {
		if choice.Recommended && strings.TrimSpace(choice.Label) != "" {
			return choice.Label, true
		}
	}
	return "", false
}

// answerRecommendedQuestion settles the question the item is parked on with the
// worker's own recommendation, when the project's policy allows it and the
// worker did not say only a person can decide. It reports whether it answered.
//
// The answer is applied through the same body a person's answer runs
// (factoryAnswerQuestion), so the item moves exactly as it does when somebody
// taps the choice: the decision is cleared, the item goes back to repairing,
// and the step the answer unblocks is shown what was chosen. Only the journal
// entry's kind tells the two apart — `answer_by_policy` here, `answer` for a
// person — and the message is the choice's own label, so the history names
// what the factory took.
func (c *FactoryController) answerRecommendedQuestion(i FactoryItem) (bool, error) {
	if i.Decision == nil || i.Decision.Kind != "question" || i.Decision.PersonOnly {
		return false, nil
	}
	label, ok := factoryRecommendedChoice(i.Decision.Choices)
	if !ok || !c.answersRecommendation(i.ProjectRoot) {
		return false, nil
	}
	if _, err := c.internalUpdate(i, "answer_recommendation", func(dst *FactoryItem) error {
		// The decision must still be the one this pass read: a person who
		// answered first, or a newer question, is a conflict the caller
		// swallows and the next pass reads again.
		return factoryAnswerQuestion(dst, i.Decision.ID, label, factoryAnswerPolicyKind, nil, c.now())
	}); err != nil {
		return false, err
	}
	return true, nil
}

// answerRecommendedQuestions answers every question this pass may settle
// itself, through answerRecommendedQuestion. One item's conflict is not the
// pass's failure: the journal moved under the read, and the next pass reads it
// again. Any other error is that item's and is logged the way the scheduler
// logs its own, so a question that cannot be answered does not stop the items
// behind it.
//
// The pass stops when its context is done, before reading the next item: the
// work it does takes no context, so a guard that only ran on an error path
// would walk the whole list after the caller had gone.
func (c *FactoryController) answerRecommendedQuestions(ctx context.Context) error {
	if c == nil || c.store == nil {
		return nil
	}
	for _, item := range c.store.List() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if item.Decision == nil || !factoryOwnsState(item.State) || factoryHeld(item) {
			continue
		}
		if _, err := c.answerRecommendedQuestion(item); err != nil {
			if errors.Is(err, ErrFactoryConflict) {
				continue
			}
			c.logItemError(item.ID, err)
		}
	}
	return nil
}
func (c *FactoryController) Wake() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
	select {
	case c.readyWake <- struct{}{}:
	default:
	}
}
func (c *FactoryController) admitAfterRecovery() {
	c.mu.Lock()
	c.ready = true
	c.mu.Unlock()
	c.Wake()
}
func (c *FactoryController) isReady() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ready && !c.closing
}

// factoryCollectShutdownWait is how long Quiesce waits for the turn collectors
// it cancelled before it logs the ones still running by item and effect and lets
// the shutdown continue. It is a var so a test can shorten the bound instead of
// waiting it out.
var factoryCollectShutdownWait = 5 * time.Second

// waitCollectors waits for the collections Quiesce cancelled, up to
// factoryCollectShutdownWait. A collector still running after that is logged by
// item and effect, and the shutdown continues: the effect stays dispatched for
// the next boot to collect, and a collector that ignores its context must not
// hold the shutdown open forever.
func (c *FactoryController) waitCollectors() {
	done := make(chan struct{})
	go func() {
		c.collectors.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(factoryCollectShutdownWait):
		c.mu.Lock()
		stragglers := make(map[string]*factoryCollector, len(c.collectCancels))
		for effectID, collector := range c.collectCancels {
			stragglers[effectID] = collector
		}
		c.mu.Unlock()
		for effectID, collector := range stragglers {
			slog.Default().Warn("webbridge: factory turn collector still running after shutdown", "item", collector.itemID, "effect", effectID)
		}
	}
}

// Quiesce closes dispatch admission and journals unresolved effect outcomes
// before the owning process releases the factory store.
func (c *FactoryController) Quiesce() error {
	c.mu.Lock()
	c.closing = true
	for _, cancel := range c.execCancels {
		cancel()
	}
	// A collection waits on a turn the agent is still running. Cancelling it
	// closes the wait rather than making the shutdown wait out the turn; the
	// effect stays dispatched, so the next boot collects it again (fast
	// restart, R2 decision 6). The wait is bounded: a collector that ignores
	// its context is logged and left for the next boot to collect.
	for _, collector := range c.collectCancels {
		collector.cancel()
	}
	c.mu.Unlock()
	c.waitCollectors()
	c.active.Wait()
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, snapshot := range c.store.List() {
		for {
			item, err := c.store.Get(snapshot.ID)
			if err != nil {
				return err
			}
			if len(item.Effects) == 0 || item.Effects[len(item.Effects)-1].Status != "dispatched" {
				break
			}
			if d := item.Effects[len(item.Effects)-1].Delegated; d != nil && (d.State == factoryDelegatedWaiting || d.State == factoryDelegatedPrepared) {
				// A waiting turn has nothing in flight: its report is early, not
				// lost, so a restarted bridge resumes the same cycle instead of
				// being handed an ambiguity the operator would have to clear. A
				// prepared continuation is the same case one step earlier: the
				// journal records it, but no prompt has been sent, so a restart
				// re-dispatches it rather than trading auto-continuity for a
				// decision.
				break
			}
			if factoryShutdownCollectableTurn(item.Effects[len(item.Effects)-1]) {
				// A worker turn the next image can collect stays dispatched:
				// the agent kept the turn running across the restart, and the
				// next boot collects its outcome from the turn the journal
				// names (fast restart, R2 decision 6). Marking it uncertain
				// would ask a person to settle a step the factory can read.
				break
			}
			_, err = c.internalUpdate(item, "shutdown_uncertain", func(dst *FactoryItem) error {
				last := &dst.Effects[len(dst.Effects)-1]
				last.Status = "uncertain"
				if last.Delegated != nil {
					// A continuation in flight is exactly what a shutdown makes
					// unprovable: the journal says it was sent and the session's
					// own transcript is what a restart reads to accept it.
					next := *last.Delegated
					next.State = factoryDelegatedUncertain
					last.Delegated = &next
				}
				factoryDecision(dst, "recovery", factoryShutdownUnconfirmed, c.now())
				return nil
			})
			if errors.Is(err, ErrFactoryConflict) {
				continue
			}
			if err != nil {
				return err
			}
			break
		}
	}
	return nil
}
func (c *FactoryController) Run(ctx context.Context) error {
	runCtx, cancel := context.WithCancel(ctx)
	monitorDone := make(chan struct{})
	go func() { defer close(monitorDone); c.monitorReady(runCtx) }()
	c.healthMu.Lock()
	c.health.running = true
	c.healthMu.Unlock()
	defer func() {
		c.healthMu.Lock()
		c.health.running = false
		// Stopped is final for this controller: nothing restarts Run, so the
		// factory does not move again until the daemon does.
		c.health.stopped = true
		c.healthMu.Unlock()
		cancel()
		<-monitorDone
	}()
	failures := 0
	for {
		failed := false
		var passErr error
		readyPass := c.isReady()
		if readyPass {
			var stopped bool
			failed, passErr, stopped = c.runOnePass(runCtx)
			if stopped {
				return runCtx.Err()
			}
		}
		progress := c.completionProgress.Swap(false)
		delay := c.pollDelay()
		if failed {
			failures++
			c.recordFailedPass(failures, passErr)
			if back := factoryTickErrorBackoff(failures); back > delay {
				delay = back
			}
		} else {
			failures = 0
			if readyPass {
				c.recordGoodPass()
			}
			if progress {
				// A reviewed merge batch moved in this pass. A batch sends one
				// reviewed merge per pass, so its next entry is one pass away,
				// not one poll delay away: the loop takes it at once instead
				// of pacing a reviewed batch at one merge per poll interval.
				// A forge rate-limit pause still holds it back, because that
				// pause holds the forge and not the scheduler.
				if until := c.forgePauseDelay(); until < delay {
					delay = until
				}
			}
		}
		select {
		case <-runCtx.Done():
			return runCtx.Err()
		case <-c.wake:
		case <-c.after(delay):
		}
	}
}

// runOnePass is one pass: the assessment intents, then the scheduler tick. It
// records the pass as in progress for as long as it takes, so a pass that does
// not return is visible from outside (reliability finding 2), and clears that
// record when it ends whichever way it ended.
//
// stopped reports that the run's context ended and Run must return: an error
// from either half is logged and waited out, never the end of the scheduler,
// because nothing restarts Run and returning would halt every item until the
// daemon restarted.
func (c *FactoryController) runOnePass(ctx context.Context) (failed bool, passErr error, stopped bool) {
	endPass := c.beginPass()
	defer endPass()
	// A panic ends this pass and not the factory: it is logged with the stack
	// of the goroutine that panicked, it counts as the pass's failure in
	// health, and the next pass starts on the loop's own schedule. Nothing
	// restarts Run, so a panic taken out of the pass would leave every item
	// unfriended for as long as the daemon lived — and one taken while a
	// lock was held not with a defer would not even crash the process, it
	// would freeze the factory (reliability finding 2, 17 December). The
	// deferred clean-up of the pass runs after this one, so the pass is
	// reported as over either way.
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		passErr = fmt.Errorf("factory pass panicked: %v", r)
		failed = true
		stopped = false
		slog.Default().Error("webbridge: factory pass panicked", "panic", fmt.Sprint(r), "stack", string(debug.Stack()))
	}()
	// Assessment intents are served before scheduling: a proposal is judged
	// while the work it may amend keeps running under the revision it started
	// under.
	if err := c.assessPending(ctx); err != nil {
		if ctx.Err() != nil {
			return true, err, true
		}
		failed = true
		passErr = err
		c.logItemError("assessment pass", err)
	}
	if err := c.tick(ctx); err != nil {
		if ctx.Err() != nil {
			return true, err, true
		}
		failed = true
		passErr = err
		c.logItemError("scheduler tick", err)
	}
	return failed, passErr, false
}

// factoryTickErrorBackoff is the wait, past the poll delay, after the nth
// consecutive pass that failed: 5s, 10s, 20s, 40s, then a minute.
func factoryTickErrorBackoff(n int) time.Duration {
	d := 5 * time.Second
	for k := 1; k < n && d < factoryTickErrorBackoffMax; k++ {
		d *= 2
	}
	if d > factoryTickErrorBackoffMax {
		d = factoryTickErrorBackoffMax
	}
	return d
}
func (c *FactoryController) monitorReady(ctx context.Context) {
	for {
		if c.isReady() {
			c.monitorReadyOnce(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-c.readyWake:
		case <-c.after(c.pollDelay()):
		}
	}
}
func (c *FactoryController) monitorReadyOnce(ctx context.Context) {
	for _, i := range c.store.List() {
		if i.State != "ready" {
			continue
		}
		// The scheduler's tick observes a ready item as well. When it did so
		// within the last half poll the monitor leaves the item to it: the
		// monitor exists for when a tick is held up, not to double the calls.
		if c.observedWithin(i, c.readyPollInterval(i)/2) {
			continue
		}
		r := c.observeFor(ctx, i)
		if ctx.Err() != nil || r.skipped {
			continue
		}
		o, err := r.obs, r.err
		// A failed read of the forge is not evidence about the pull request: a
		// ready item must not be returned to draft for a 502, a timeout or a
		// rate limit. Only a failure waiting cannot cure goes on to the
		// advance below, as it always did.
		if r.class != observeOK && r.class != observePermanent {
			continue
		}
		if err != nil && o.Error == "" {
			o.Error = err.Error()
		}
		next, _, err := advanceFactory(c.factoryNeedView(), i, o, c.now())
		if err != nil || reflect.DeepEqual(next, i) {
			continue
		}
		c.mu.Lock()
		if c.closing {
			c.mu.Unlock()
			return
		}
		if _, err = c.internalUpdate(i, "ready_observe", func(dst *FactoryItem) error { *dst = next; dst.Version = i.Version; return nil }); err == nil {
			c.Wake()
		}
		c.mu.Unlock()
	}
}

// readyPollInterval is how often a ready item's pull request is read: its
// approval's ciPollSeconds, or the 15 second default.
func (c *FactoryController) readyPollInterval(i FactoryItem) time.Duration {
	d := 15 * time.Second
	if len(i.Approvals) > 0 {
		if v := time.Duration(i.Approvals[len(i.Approvals)-1].Config.CIPollSeconds) * time.Second; v > 0 {
			d = v
		}
	}
	return d
}

// pollDelay is how long the loop waits before it looks again: the smallest
// ciPollSeconds among the items waiting for CI or at ready, so the item that
// wants the closest look sets the pace (spec §3.2).
func (c *FactoryController) pollDelay() time.Duration {
	delay := 15 * time.Second
	found := false
	for _, i := range c.store.List() {
		if i.State != "checking" && i.State != "ready" || len(i.Approvals) == 0 {
			continue
		}
		d := time.Duration(i.Approvals[len(i.Approvals)-1].Config.CIPollSeconds) * time.Second
		if !found || d < delay {
			delay, found = d, true
		}
	}
	if delay <= 0 {
		delay = 15 * time.Second
	}
	now := c.now()
	pause := factoryLockedRead(&c.obsMu, func() time.Time { return c.obs.pauseUntil })
	// A rate limit pause holds off the forge, not the scheduler: the tick
	// still runs at least once a minute for what does not need the forge.
	if until := pause.Sub(now); until > delay {
		delay = until
		if delay > time.Minute {
			delay = time.Minute
		}
	}
	// A provider capacity cooldown or timed pause lifting before the delay
	// wakes the scheduler then, with a one-second floor so a lift at once
	// never tight-loops the poll.
	if next, ok := c.nextProviderWake(now); ok {
		if wake := next.Sub(now); wake < delay {
			if wake < time.Second {
				wake = time.Second
			}
			delay = wake
		}
	}
	return delay
}

// nextProviderWake is the earliest provider pause or capacity cooldown lift
// strictly after now, or false when none is upcoming.
func (c *FactoryController) nextProviderWake(now time.Time) (time.Time, bool) {
	if c == nil {
		return time.Time{}, false
	}
	c.obsMu.Lock()
	defer c.obsMu.Unlock()
	var next time.Time
	found := false
	consider := func(until time.Time) {
		if !until.After(now) {
			return
		}
		if !found || until.Before(next) {
			next, found = until, true
		}
	}
	for _, p := range c.obs.providers {
		if p != nil {
			consider(p.until)
		}
	}
	for _, until := range c.obs.routeCapacityUntil {
		consider(until)
	}
	return next, found
}

// forgePauseDelay is how long a forge rate limit still holds the loop back:
// nothing reaches the forge before the pause lifts, capped at the one minute
// the loop keeps for what does not need the forge. A pause that has lifted is
// no wait at all.
func (c *FactoryController) forgePauseDelay() time.Duration {
	c.obsMu.Lock()
	pause := c.obs.pauseUntil
	c.obsMu.Unlock()
	until := pause.Sub(c.now())
	if until <= 0 {
		return 0
	}
	if until > time.Minute {
		return time.Minute
	}
	return until
}
func (c *FactoryController) internalUpdate(i FactoryItem, tag string, mutate func(*FactoryItem) error) (FactoryItem, error) {
	raw, _ := json.Marshal(map[string]any{"internal": tag, "version": i.Version})
	saved, err := c.store.Update(i.ID, fmt.Sprintf("internal-%s-%s-%d", i.ID, tag, i.Version), i.Version, raw, mutate, c.now())
	if err == nil {
		c.noteItem(saved)
	}
	return saved, err
}

// recordWorkerTurn journals the turn a dispatched worker effect started, and the
// pre-turn facts its dispatcher read. It is one write after admission and before
// the turn's result is awaited, so a daemon that restarts while the turn runs
// finds an effect it can collect instead of one it must call uncertain (fast
// restart, R2 decision 5).
//
// A write that loses its race with a concurrent update changes nothing: the step
// then stays uncertain after a restart, exactly as it did before this existed.
// It is therefore logged by the caller, never fatal to the step.
func (c *FactoryController) recordWorkerTurn(itemID, effectID, turnID string, pre *FactoryPreTurn) error {
	if c == nil || c.store == nil || itemID == "" || effectID == "" || turnID == "" {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closing {
		return nil
	}
	item, err := c.store.Get(itemID)
	if err != nil {
		return err
	}
	if len(item.Effects) == 0 {
		return nil
	}
	last := item.Effects[len(item.Effects)-1]
	if last.ID != effectID || last.Status != "dispatched" {
		return nil
	}
	_, err = c.internalUpdate(item, "worker_turn", func(dst *FactoryItem) error {
		e := &dst.Effects[len(dst.Effects)-1]
		if e.ID != effectID || e.Status != "dispatched" {
			return ErrFactoryConflict
		}
		e.TurnID = turnID
		e.PreTurn = pre
		return nil
	})
	return err
}

// factoryEffectInFlight reports whether the item has an effect that was
// dispatched or whose outcome is uncertain. Something is reconciling that
// effect, so a tick leaves the item alone — and is not held up by it (spec
// §3.2).
func factoryEffectInFlight(i FactoryItem) bool {
	for _, e := range i.Effects {
		if e.Status == "dispatched" || e.Status == "uncertain" {
			return true
		}
	}
	return false
}

// factoryScheduleOrder is the order one tick visits the journal's items in
// (spec §3.2, priority design D3): the better effective priority first, then the
// items that have already started before the ones that have not, then the
// queue's own order — the rank a person set and, for items carrying none,
// approval time and id.
//
// It is the lane gate's comparator (factoryLaneBefore), so the order a pass
// visits items in and the order the gate reads them can never disagree. An item
// with an effect in flight is left out: it is reconciled by the passes before
// this one, and it must not stop the items behind it from advancing.
func factoryScheduleOrder(items []FactoryItem) []FactoryItem {
	eff := factoryEffectivePriorities(items)
	order := make([]FactoryItem, 0, len(items))
	for _, i := range items {
		if factoryEffectInFlight(i) {
			continue
		}
		order = append(order, i)
	}
	sort.SliceStable(order, func(a, b int) bool {
		return factoryLaneBefore(order[a], order[b], eff)
	})
	return order
}

// factoryLanesNow is how many lanes this factory may run: the host setting
// stored beside the journal, capped at the host's agent-slot limit. A setting
// that cannot be read is the documented default of one lane.
//
// With per-host lanes (or more than one host) it is the sum of each host's
// effective lanes (multi-host factory design H5, decision 2); with one local
// host and one setting it is exactly what it always was (decision 6).
func (c *FactoryController) factoryLanesNow() int {
	if c != nil && c.factoryLanesPerHost() {
		total := 0
		for _, lanes := range c.factoryHostLanesNow() {
			total += lanes
		}
		return total
	}
	lanes := factoryDefaultHostSettings.Lanes
	if c != nil && c.store != nil {
		if stored, _, err := c.store.HostSettings(); err == nil {
			lanes = stored.Lanes
		}
	}
	return c.effectiveLanes(lanes)
}

// Queue is the host's factory queue as a client reads it (spec §7.1): how many
// lanes it runs, how many an item holds now, and one entry per item the
// controller owns, in the order the queue is read in. Each entry says whether
// the item holds a lane and the first reason it waits.
//
// Nothing about the queue is journalled: it is derived from the items on every
// call, exactly as the scheduler derives it, so the answer can never drift from
// the work the controller would dispatch next.
func (c *FactoryController) Queue() FactoryQueueStatus {
	status := FactoryQueueStatus{Lanes: c.factoryLanesNow(), Paused: c.factoryPause() != nil, Items: []FactoryQueueEntry{}, Next: []FactoryQueueNext{}}
	if c == nil || c.store == nil {
		return status
	}
	// Everything each entry's reason derives is built once for the read (fast
	// statuses spec D3): one journal snapshot, one measurement of the host's
	// lanes, disk and slots, and one copy of the waits the scheduler
	// remembers. Read per item, each entry re-listed the journal.
	queue := c.newQueueContext()
	status.Lanes = queue.lanesNow()
	owned := make([]FactoryItem, 0, len(queue.items))
	for _, i := range queue.items {
		if !factoryOwnsState(i.State) {
			continue
		}
		owned = append(owned, i)
	}
	// The queue is read in effective priority order, then by rank within each
	// tier, from one derivation over the same snapshot the entries are built
	// from (priority design D3). The entry carries the tier, the effective tier
	// and the item that raised it, so a client renders what the scheduler used
	// rather than re-deriving it.
	eff := queue.priorities()
	sort.SliceStable(owned, func(a, b int) bool { return factoryQueueBefore(owned[a], owned[b], eff) })
	for _, i := range owned {
		priority := eff[i.ID]
		entry := FactoryQueueEntry{
			ItemID:            i.ID,
			Rank:              i.Rank,
			Lane:              factoryHoldsLane(i),
			Priority:          priority.Own,
			EffectivePriority: priority.Effective,
			InheritedFrom:     priority.InheritedFrom,
			HostReach:         queue.hostReach(i),
		}
		if entry.Lane {
			status.Held++
		}
		entry.Waiting, entry.On = queue.waiting(i)
		if entry.Waiting == "not_alongside" {
			entry.OnPaths = queue.notAlongsidePaths(i)
		}
		if entry.Waiting == factoryWaitHost {
			entry.Lacks = queue.hostLacks(i)
		}
		switch entry.Waiting {
		case "provider":
			if provider, until, ok := c.factoryProviderHold(i); ok {
				entry.Provider, entry.Until = provider, &until
			}
		case "person":
			// A person wait with no decision is a request the item's worker
			// agent is parked on; the queue says what it asks.
			if i.Decision == nil {
				entry.Ask = c.factoryWorkerAsking(i)
			}
		}
		status.Items = append(status.Items, entry)
	}
	// How many lanes are free now: what the host runs less what an item holds,
	// never below zero.
	status.Free = status.Lanes - status.Held
	if status.Free < 0 {
		status.Free = 0
	}
	// The claim order: the items that would take the next freed lanes, in the
	// order the lane gate hands them out, each with the step it would run
	// there. It is the gate's own candidates and comparator, so the order a
	// client shows is the order the scheduler starts (factory queue page design
	// D1).
	for _, claim := range queue.laneClaimants() {
		status.Next = append(status.Next, FactoryQueueNext{
			ItemID:            claim.item.ID,
			Step:              claim.step,
			Started:           factoryLaneStarted(claim.item),
			EffectivePriority: eff[claim.item.ID].Effective,
		})
	}
	// Idle slots: the host's free agent slots while no queued item is
	// eligible to start on them (idle-slot backfill spec D3). A host whose
	// highest-priority chain is blocked, with nothing approved and independent
	// left in the queue, has slot capacity nobody can use, and the Floor's
	// health line says so rather than leaving a person to guess why a lane
	// sits empty.
	if len(queue.backfillCandidates()) == 0 {
		status.IdleSlots = c.factoryIdleSlots()
	}
	return status
}

// factoryIdleSlots answers how many of the host's agent slots are free now, or
// 0 when the host reports no finite pool: a pool with no limit always has
// room, so it has no idle slot to name.
func (c *FactoryController) factoryIdleSlots() int {
	pool, ok := c.effects.(factorySlotPool)
	if !ok {
		return 0
	}
	free, limit := pool.slotCapacity()
	if limit <= 0 {
		return 0
	}
	return free
}

// factoryQueueWaiting names the first reason an owned item waits, and the items
// that reason names, in the order spec §7.1 reads them: a decision for the
// person, the needs it was approved against, an item it is not alongside, then
// CI, then a lane.
//
// An item that waits for none of them answers nothing: it is running, or it is
// ready for the person to merge without a decision of its own, which is not a
// wait the factory controls.
//
// It answers one item from a context of its own, for the callers that ask about
// one item; a read that asks about many builds one context and calls
// (factoryQueueContext).waiting instead (fast statuses spec D3).
func (c *FactoryController) factoryQueueWaiting(i FactoryItem) (string, []string) {
	return c.newQueueContext().waiting(i)
}

// The four below answer one item from a context of their own, for the callers
// that ask about one item. A read that asks about many builds one context and
// calls the (factoryQueueContext) methods instead (fast statuses spec D3).
func (c *FactoryController) factoryQueueNotAlongsideBlocked(i FactoryItem) []string {
	return c.newQueueContext().notAlongsideBlocked(i)
}

func (c *FactoryController) factoryQueueSlotBlocked(i FactoryItem) bool {
	return c.newQueueContext().slotBlocked(i)
}

func (c *FactoryController) factoryQueueLaneBlocked(i FactoryItem) bool {
	return c.newQueueContext().laneBlocked(i)
}

func (c *FactoryController) factoryQueueDiskBlocked(i FactoryItem) bool {
	return c.newQueueContext().diskBlocked(i)
}

// factoryWaitingOn answers who has the item's next move and since when, in the
// closed vocabulary a client switches on (floor attention spec D2): person,
// worker, checks, forge, need, lane or none.
//
// It is the queue's own rule read in the order a person reads the item: an item
// the factory no longer owns waits on nobody, a decision is the person's, an
// item the forge cannot be read for waits on the forge, a running effect is the
// worker's, a ready item is the person's, and only then do the scheduler's
// queue reasons apply, mapped onto the vocabulary. The gate reasons come before
// the worker answer: a gated step's prepared effect holds the item's lane from
// the moment it is prepared, but nothing runs until the gate opens, and the
// queue's own order picks which gate that is. The rule lives here rather than
// in the route so the list and the queue can never disagree about why an item
// waits.
//
// A ready item, whose pull request is reviewed and green and which only waits
// to be merged, has no decision and no worker, and the queue names no reason
// for it either. It is still the person's move: the finish ask (complete, merge
// and complete, or reopen) is theirs to make, so it is not reported as the
// worker's. No gate can claim a ready item: every one of them needs a queued
// item or a prepared spawn or resume, and a remembered want stops standing when
// the item's state moves (factoryLaneWantStands).
//
// The time is when that party got the next move: the decision's, the failing
// observation's, the running effect's, the moment a ready item became ready, or
// — for a scheduler reason, which has no moment of its own — the last completed
// effect's. An item that has
// completed nothing yet has been waiting since it was approved.
// It answers one item from a context of its own, for the callers that ask about
// one item; a read that asks about many builds one context and calls
// (factoryQueueContext).waitingOn instead (fast statuses spec D3).
func (c *FactoryController) factoryWaitingOn(i FactoryItem, now time.Time) (string, time.Time) {
	return c.newQueueContext().waitingOn(i, now)
}

// factoryNeedView reads the journal's items the way the need rules do: one item
// by id, as the store holds it. A need's state is derived from the item it
// names (spec §4.1), so it is read fresh rather than from the tick's snapshot.
func (c *FactoryController) factoryNeedView() factoryItemView {
	return func(id string) (FactoryItem, bool) { return c.Item(id) }
}

// factoryNotAlongsidePartner is the item two items' not-alongside edges join
// them to, read from either side: self lists other, or other lists self. The
// edge is one relationship, so it is honoured whichever side a person wrote it
// on.
func factoryNotAlongsidePartner(self, other FactoryItem) bool {
	return factoryNamesItem(self.NotAlongside, other.ID) || factoryNamesItem(other.NotAlongside, self.ID)
}

// factoryNamesItem reports whether ids names id.
func factoryNamesItem(ids []string, id string) bool {
	for _, other := range ids {
		if other == id {
			return true
		}
	}
	return false
}

// factoryNotAlongsideLaneHeld is the item joined to itemID by a not-alongside
// edge that holds its not-alongside lane now, or "" when none does. Not-alongside
// items never mutate together (spec §4.2, D1), so a partner holding one is the
// reason this item's spawn or resume cannot start yet.
func (c *FactoryController) factoryNotAlongsideLaneHeld(itemID string) string {
	if c == nil || c.store == nil {
		return ""
	}
	self, err := c.store.Get(itemID)
	if err != nil {
		return ""
	}
	for _, other := range c.store.List() {
		if other.ID == itemID || !factoryNotAlongsidePartner(self, other) {
			continue
		}
		if !factoryHoldsNotAlongsideLane(other) {
			continue
		}
		if factoryPathLeasesConflict(self, other) {
			return other.ID
		}
	}
	return ""
}

// factoryNotAlongsideLaneHolders is every item joined to itemID by a
// not-alongside edge that holds its not-alongside lane now and whose path
// leases overlap this item's, in the journal's order, or nil when none does.
func (c *FactoryController) factoryNotAlongsideLaneHolders(itemID string) []string {
	if c == nil || c.store == nil {
		return nil
	}
	self, err := c.store.Get(itemID)
	if err != nil {
		return nil
	}
	var held []string
	for _, other := range c.store.List() {
		if other.ID != itemID && factoryNotAlongsidePartner(self, other) && factoryHoldsNotAlongsideLane(other) && factoryPathLeasesConflict(self, other) {
			held = append(held, other.ID)
		}
	}
	return held
}

// dispatchIfLaneFree dispatches a prepared effect, unless it is a spawn or a
// resume and every lane is held, or an item it is joined to by not-alongside
// holds one: the effect then stays prepared, writes nothing, and the next tick
// tries again (spec §3.1, decision 2; spec §4.2).
// dispatchIfLaneFree dispatches a lane effect only when its lane is free: no
// other item holds the lane the step needs and no not-alongside partner holds
// it. The lane check is admission too, so it waits for the item's ticket
// before it is made (spec D2): the order lanes are granted in is the order
// of the sequential pass, whatever order the items reached their gate.
func (c *FactoryController) dispatchIfLaneFree(ctx context.Context, i FactoryItem, e FactoryEffect) error {
	return c.dispatchAdmitted(ctx, i, e, true)
}
func (c *FactoryController) tick(ctx context.Context) error {
	if !c.isReady() {
		return nil
	}
	// Read the host's pause once for this pass, before anything is prepared.
	// The mirror is what the admission gate and a health read consult; the
	// store is read here and nowhere on the dispatch path.
	if err := c.passStep("refreshPause", func() error { c.refreshPause(); return nil }); err != nil {
		return err
	}
	// Each host's capacity report is read on the home's scheduling cadence
	// before anything is placed on a host (multi-host factory design H5,
	// decision 1). Only a configured multi-host factory reads one; with one
	// local host nothing changes.
	now := c.now()
	if err := c.passStep("refreshHostReach", func() error { c.refreshHostReach(now); return nil }); err != nil {
		return err
	}
	if err := c.passStep("refreshCapacities", func() error {
		_ = c.refreshCapacities(ctx)
		return nil
	}); err != nil {
		return err
	}
	if err := c.passStep("releaseReturnedHosts", func() error { return c.releaseReturnedHosts(ctx, now) }); err != nil {
		return err
	}
	if err := c.passStep("advanceHostLosses", func() error { return c.advanceHostLosses(ctx, now) }); err != nil {
		return err
	}
	if err := c.passStep("reconcileHosts", func() error { return c.reconcileHosts(ctx) }); err != nil {
		return err
	}
	// A durable follow-up intent and an authorized amendment settle at the
	// same safe boundary the scheduler uses. Neither dispatches anything here:
	// a ready PR's return to draft is an ordinary journaled effect the
	// scheduler below executes.
	if err := c.passStep("reconcileRevisionFollowUps", func() error { return c.reconcileRevisionFollowUps() }); err != nil {
		return err
	}
	// Pauses first: an item whose affected work was asked to stop must not have
	// a revision steered into the turn that is being cancelled.
	if err := c.passStep("advanceRevisionPauses", func() error { return c.advanceRevisionPauses(ctx) }); err != nil {
		return err
	}
	if err := c.passStep("deliverAuthorizedRevisions", func() error { return c.deliverAuthorizedRevisions(ctx) }); err != nil {
		return err
	}
	if err := c.passStep("activateRevisionAtSafeBoundary", func() error { return c.activateRevisionAtSafeBoundary(ctx) }); err != nil {
		return err
	}
	// A question the project lets the factory answer is answered here, before
	// any other pass visits the item, so the item carries on instead of
	// stopping for a person who would have taken the same choice (factory
	// reliability finding 9). It runs before the journal is listed below, so
	// the rest of this pass reads the answered item.
	if err := c.passStep("answerRecommendedQuestions", func() error { return c.answerRecommendedQuestions(ctx) }); err != nil {
		return err
	}
	// A recovery decision the factory can settle itself is checked again here,
	// once per effect and after the delay a finishing worker needs, so the item
	// carries on instead of stopping for a person who would only have sent the
	// same Check again (spec R1, R2).
	if err := c.passStep("autoSettleRecoveries", func() error { return c.autoSettleRecoveries(ctx) }); err != nil {
		return err
	}
	// A worker's mid-turn question is answered with its own recommendation
	// when the project lets the factory take it, and otherwise surfaced as a
	// decision whose answer resolves the request (factory worker questions
	// D1–D3). It runs before the journal is listed below, so the rest of this
	// pass reads the answered item.
	if err := c.passStep("handleWorkerQuestions", func() error { return c.handleWorkerQuestions(ctx) }); err != nil {
		return err
	}
	// A request the factory itself answers — a reviewer's mode request, a child
	// on a model its approval does not allow — is refused here, before the
	// journal is listed, so this pass reads the answered item and the queue never
	// reports a wait on a person who has nothing to decide (design D5, D7).
	if err := c.passStep("refuseWorkerRequests", func() error { return c.refuseWorkerRequests(ctx) }); err != nil {
		return err
	}
	// A worker waiting on a person's permission is a person's time. The journal
	// records when the pass saw the wait start and end, after the factory has
	// answered the requests that are its own, so those never read as a wait.
	if err := c.passStep("recordWorkerPermissions", func() error { return c.recordWorkerPermissions(ctx) }); err != nil {
		return err
	}
	// A merge declined for a moved target goes ahead on the updated head once
	// it is ready again, when nothing revoked it (factory_merge_target.go).
	if err := c.passStep("carryMergeRequests", func() error { return c.carryMergeRequests(ctx) }); err != nil {
		return err
	}
	// A stack merge moves each waiting item one step: stopping it, waiting, or
	// authorizing its merge on its own head.
	if err := c.passStep("advanceStackMerges", func() error { return c.advanceStackMerges(ctx) }); err != nil {
		return err
	}
	// A confirmed merge batch reconciles whatever it dispatched before it
	// merges anything else, and sends at most one reviewed merge per pass.
	if err := c.passStep("advanceCompletionBatches", func() error { return c.advanceCompletionBatches(ctx) }); err != nil {
		return err
	}
	// A run the completion asked to stop settles from observation: only the
	// journal may call it stopped, and only once nothing is running.
	if err := c.passStep("settleCompletionStops", func() error { return c.settleCompletionStops(ctx) }); err != nil {
		return err
	}
	// A stop that cancelled a turn being collected leaves that step uncertain,
	// and the scheduler below skips it, so it is finished here.
	if err := c.passStep("settleCancelledStops", func() error { return c.settleCancelledStops(ctx) }); err != nil {
		return err
	}
	// One tick reads each item once: the closure pass below and the scheduler
	// after it share what the first read, for as long as the item has not
	// moved under it. Each read is two forge calls and a git ls-remote.
	factoryLocked(&c.obsMu, func() { c.tickObs = map[string]factoryObservedResult{} })
	defer func() {
		factoryLocked(&c.obsMu, func() { c.tickObs = nil })
	}()
	var items []FactoryItem
	if err := c.passStep("list", func() error { items = c.store.List(); return nil }); err != nil {
		return err
	}
	// Items Recover left waiting on the forge are checked again before any step
	// is derived for them, once the pause or their backoff has passed.
	if err := c.passStep("reconcileForgeWaiters", func() error { return c.reconcileForgeWaiters(ctx) }); err != nil {
		return err
	}
	items = c.store.List()
	// The forge and git reads this pass will need are made up front, a few items
	// at a time, so one busy forge round-trip does not hold the whole factory
	// behind it. The closure and scheduler passes below still run in their
	// deterministic order and read what this filled in.
	if err := c.passStep("prefetch", func() error { c.prefetchTickObservations(ctx, items); return nil }); err != nil {
		return err
	}
	// A paused item's pull request is still followed (factory pause and close
	// D2): at most once every ten minutes, after the live items, and nothing
	// else is derived for it. When the PR closed or merged, the ordinary
	// closure closes the item.
	if err := c.passStep("observePaused", func() error { return c.observePausedItems(ctx, items, now) }); err != nil {
		return err
	}
	// Observe closure even while a turn is dispatched or a stage is prepared.
	// Persist stopping before cancellation so completion cannot restart stages.
	for _, item := range items {
		c.notePassWork("closure item " + item.ID)
		if !factoryOwnsState(item.State) || item.State == "stopping" || len(item.PRs) == 0 {
			continue
		}
		o := c.observeFor(ctx, item).obs
		if o.PR == nil || (o.PR.State != "closed" && o.PR.State != "merged") {
			continue
		}
		if factoryClosureRecorded(item, *o.PR) {
			// The journal already holds this closure. A continued delivery
			// merge keeps the run and asks its own question, so re-entering the
			// closure on every pass would only append a no-op entry and bump the
			// item's version — and the item would then be rewritten faster than
			// the rest of the factory is visited.
			continue
		}
		saved, err := c.internalUpdate(item, "external_closure", func(dst *FactoryItem) error {
			// The closure observation is the last fresh look at the delivery
			// PR, so the link it confirms is journaled in the same append.
			factoryAssociateDelivery(dst, o, c.now())
			factoryBeginClosure(dst, *o.PR, c.now())
			return nil
		})
		if errors.Is(err, ErrFactoryConflict) {
			// A completion won; this item is observed again next tick, and the
			// items beside it are still looked at and scheduled below.
			continue
		}
		if err != nil {
			// This item's closure could not be journalled. It is retried next
			// tick, and the other items are still looked at and scheduled.
			if ctx.Err() != nil {
				return ctx.Err()
			}
			c.logItemError(item.ID, err)
			continue
		}
		if saved.State == "stopping" {
			if canceler, ok := c.effects.(interface {
				Cancel(context.Context, FactoryItem) error
			}); ok {
				if cancelErr := canceler.Cancel(ctx, saved); cancelErr != nil {
					// A cancellation the item's destination did not
					// acknowledge is this item's trouble: it is journalled
					// against the item, the stop settles from the next
					// observation, and the rest of the factory is still
					// visited. The cancel's error and the journal write's
					// error are kept apart: the cancel's is the one logged,
					// so a write that answered nil can never be logged as
					// the cancel that failed, and a write that failed is
					// journalled and logged as the closure path above does.
					_, jerr := c.internalUpdate(saved, "cancel_error", func(dst *FactoryItem) error {
						dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "cancel_uncertain", Message: cancelErr.Error()})
						return nil
					})
					if ctx.Err() != nil {
						return ctx.Err()
					}
					c.logItemError(saved.ID, cancelErr)
					// Losing the cancel_uncertain entry to another observer
					// of the same item is not this item's failure: the
					// winner's journal entry is the truth and the stop
					// settles from the next observation.
					if jerr != nil && !errors.Is(jerr, ErrFactoryConflict) {
						c.logItemError(saved.ID, jerr)
					}
					continue
				}
			}
		}
		// The closure is journalled. Whether the item is now stopping (its work
		// is being cancelled) or continued (it asks the person what the run does
		// next), the rest of the factory still has to be observed, retargeted,
		// advanced and scheduled, so this pass moves on instead of ending here.
		continue
	}
	// A dependent whose need merged moves onto the branch that merge leaves it
	// standing on before anything else is derived for it (spec §4.5). It runs
	// here because the closure pass above is where a merge becomes a fact of the
	// journal, and the scheduler below is where the restack that follows it is
	// derived.
	if err := c.retargetMergedNeeds(ctx); err != nil {
		return err
	}
	// The journal moved under the snapshot the closure pass read, so the
	// scheduler works from a fresh one: a retargeted item is its next step, not
	// a version conflict the tick has to swallow.
	items = c.store.List()
	// A worker turn running on a provider keeps that provider's reading fresh:
	// the hold that stops the next turn has to see the window climb, not the
	// reading from before the turn started (subscription usage design U6, plan 4
	// decision 6). The ask runs beside the tick and is rationed by the holder, so
	// a host with no subscription provider pays nothing for it.
	c.askPlanUsage(ctx, items)
	// A delegated turn whose children settled takes its one continuation. The
	// journal is written first — prepared, then dispatched — and the prompt is
	// last, so a crash between the two writes is visible to the recovery path
	// instead of leaving a prompt that ran unrecorded.
	if dispatched, err := c.advanceDelegated(ctx, items); err != nil {
		return err
	} else if dispatched {
		// A dispatched continuation spends only its own item: it is in flight,
		// which factoryScheduleOrder excludes anyway. The journal moved under the
		// snapshot this pass read, so the rest of the factory is still
		// scheduled and its finished checkouts retired from a fresh list.
		items = c.store.List()
	}
	// Every item the factory owns is visited, in the order of spec §3.2. An
	// item whose own effect is in flight, or which waits for a lane, is
	// skipped: it is not a reason to stop the items behind it.
	var itemErrs []error
	queue := c.queueContextFor(items)
	// The per-item work runs on a bounded pool (spec D1), and admission keeps
	// the order slots, lanes and routes are granted in (spec D2):
	// factory_schedule_pool.go holds both.
	if err := c.passStep("schedule", func() error {
		return c.schedulePass(ctx, queue, factoryScheduleOrder(items))
	}); err != nil {
		if ctx.Err() != nil {
			// The pass's context ended: it stops feeding new items, waits for
			// the ones in flight, and reports the context's own error without
			// the backfill and retirement passes below (spec D4).
			return ctx.Err()
		}
		itemErrs = append(itemErrs, err)
	}
	// Approved items with no unmet needs take whatever capacity the normal pass
	// left idle — when higher-priority chains are blocked on the person, on CI
	// checks or on a not-alongside lease (idle-slot backfill spec D1). The pass
	// runs after the scheduler so it reads the journal as the scheduler left it,
	// and starts nothing a draft, a pause, a provider hold or a drain refuses.
	if err := c.backfillPass(ctx); err != nil {
		itemErrs = append(itemErrs, err)
	}
	// Finished items give their checkouts back once their grace has passed.
	// The pass runs after the scheduler so an item that closed on this very tick
	// is retired from the next one: the closure is journalled here, and the
	// grace is measured from it (factory_retire.go).
	if err := c.dispatchClosePR(ctx); err != nil {
		return err
	}
	if err := c.retireFinishedCheckouts(ctx); err != nil {
		itemErrs = append(itemErrs, err)
	}
	return errors.Join(itemErrs...)
}

// backfillPass starts approved, independent queued items on the idle capacity
// the normal priority pass left, journaling backfill_started on each so a person
// reading the log sees why a lower-priority item started while a higher-priority
// chain was blocked (idle-slot backfill spec D1, D2, D3).
//
// It starts them in the queue's own priority order (then FIFO within a tier),
// through scheduleItem, so every gate the scheduler applies — the lane gate, the
// not-alongside holder, the host's disk floor and slots, a paused provider,
// the drain's admission — is applied to a backfill item exactly as it is to any
// other. Capacity is what remains after keeping reserveSlotsForPriority slots
// free for higher-priority work (spec D2).
func (c *FactoryController) backfillPass(ctx context.Context) error {
	if c == nil || c.store == nil || !c.isReady() {
		return nil
	}
	if !c.factoryAdmissionOpen() {
		// A drain holds admission: no new step starts, backfill included.
		return nil
	}
	now := c.now()
	pause := factoryLockedRead(&c.obsMu, func() time.Time { return c.obs.pauseUntil })
	if now.Before(pause) {
		// The forge is rate limited: nothing is observed or started while the
		// pause stands, exactly as the scheduler's own observation gate holds.
		return nil
	}
	queue := c.queueContextFor(c.store.List())
	candidates := queue.backfillCandidates()
	if len(candidates) == 0 {
		return nil
	}
	var itemErrs []error
	for _, candidate := range candidates {
		queue := c.queueContextFor(c.store.List())
		if c.backfillCapacity(queue) <= 0 {
			if queue.freeLanes() > 0 || (c.backfillSlotsUsable() <= 0 && queue.laneFree(candidate.ID)) {
				// The host's agent slots — or the slots its reserve keeps
				// free for higher-priority work — withhold the item: backfill
				// leaves it untouched, so no prepared step holds a lane it
				// may not run on. The queue says the item waits for a slot.
				//
				// A candidate that already holds the only lane through a
				// prepared step counts itself as a lane holder, so no lane is
				// free behind it either: the reserve alone withholds it, and
				// scheduleItem would dispatch it past the reserve, because
				// the slot gate it asks is only whether a slot is free and
				// knows nothing of the reserve. It is left as it is, holding
				// its lane, until the reserve lets it run.
				continue
			}
			// With no lane free behind the other items there is nothing to
			// start here, and scheduleItem still runs the scheduler's lane
			// gate on the candidate, which records its lane wait and
			// dispatches nothing, exactly as the normal pass does for a
			// queued item. A candidate whose own prepared step holds the only
			// lane is dispatched there when the host's slots allow, and the
			// journal below says why it started.
		}
		c.notePassWork("item " + candidate.ID)
		before := candidate.Version
		if err := c.scheduleItem(ctx, candidate); err != nil {
			if errors.Is(err, ErrFactoryConflict) {
				continue
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			c.logItemError(candidate.ID, err)
			itemErrs = append(itemErrs, fmt.Errorf("item %s: %w", candidate.ID, err))
			continue
		}
		saved, err := c.store.Get(candidate.ID)
		if err != nil {
			continue
		}
		if saved.Version == before || !factoryBackfillStarted(saved) {
			// The candidate stayed queued or its step was left prepared — a
			// gate refused it, its observation was held, or a drain refused
			// its reservation — so it started nothing and its record says
			// nothing new. The next candidate is tried on the capacity still
			// free.
			continue
		}
		if _, err := c.internalUpdate(saved, "backfill_started", func(dst *FactoryItem) error {
			dst.History = append(dst.History, FactoryEvent{
				At: c.now(), Kind: "backfill_started",
				Message: "started on idle capacity while higher-priority work was blocked",
			})
			return nil
		}); err != nil && !errors.Is(err, ErrFactoryConflict) {
			c.logItemError(candidate.ID, err)
		}
	}
	return errors.Join(itemErrs...)
}

// factoryBackfillStarted reports whether one backfill candidate really started:
// its emitted step is a lane effect that left prepared, or a worker is live. A
// spawn the derivation left prepared is no start — the scheduler's step gate
// refused it — and with no lane free the lane gate refuses before journalling
// anything at all.
func factoryBackfillStarted(saved FactoryItem) bool {
	if len(saved.Workers) > 0 {
		return true
	}
	e := factoryLastEffect(saved)
	if e == nil {
		return false
	}
	return factoryLaneEffects[e.Kind] && e.Status != "prepared"
}

// backfillCapacity answers how many more backfill items the host may start now:
// its free lanes, and its free agent slots less the slots kept for
// higher-priority work (reserveSlotsForPriority). An effects adapter with no
// slot count to offer is bounded by its lanes alone.
func (c *FactoryController) backfillCapacity(q *factoryQueueContext) int {
	free := q.freeLanes()
	if free <= 0 {
		return 0
	}
	usable := c.backfillSlotsUsable()
	if usable <= 0 {
		return 0
	}
	if usable < free {
		return usable
	}
	return free
}

// backfillUnboundedSlots is the answer of a slot pool with no finite limit:
// more slots than any host holds, so the lanes are what bounds backfill.
const backfillUnboundedSlots = math.MaxInt

// backfillSlotsUsable answers how many agent slots backfill may take now past
// the host's reserve: its free slots less reserveSlotsForPriority. An effects
// adapter with no slot count, and a pool that reports no limit — an unbounded
// pool, which always has room — answer backfillUnboundedSlots: there is no
// finite cap to keep slots free against, so the lanes bound backfill alone.
func (c *FactoryController) backfillSlotsUsable() int {
	pool, ok := c.effects.(factorySlotPool)
	if !ok {
		return backfillUnboundedSlots
	}
	slotsFree, limit := pool.slotCapacity()
	if limit <= 0 {
		return backfillUnboundedSlots
	}
	return slotsFree - c.factoryReserveSlotsForPriority()
}

// factoryReserveSlotsForPriority is the host setting that keeps N agent slots
// free for higher-priority work: backfill starts an item only while more than N
// slots are free. Absent (0) keeps every slot available to backfill.
func (c *FactoryController) factoryReserveSlotsForPriority() int {
	reserve := c.factoryHostSettingsNow().ReserveSlotsForPriority
	if reserve < 0 {
		return 0
	}
	return reserve
}

// factoryLockedRead reads what the controller keeps under mu, and releases mu
// with a defer: a panic in the read leaves no lock held, so the pass that
// panicked can end and the next one start (reliability finding 2's wedge, 17
// December).
func factoryLockedRead[T any](mu *sync.Mutex, read func() T) T {
	mu.Lock()
	defer mu.Unlock()
	return read()
}

// factoryLocked runs an update of what the controller keeps under mu, and
// releases mu with a defer, for the same reason as factoryLockedRead.
func factoryLocked(mu *sync.Mutex, write func()) {
	mu.Lock()
	defer mu.Unlock()
	write()
}

// logItemError logs a scheduling failure of one item (or of a whole pass, under
// its name), once per distinct message and again every five minutes while it
// persists, so a failure that repeats every tick does not fill the log.
//
// A nil error is nothing to log and returns at once: a caller whose error was
// consumed by something else logs nothing, and must not be the thing that panics
// with obsMu held — a panic under that lock wedged the pass's own clean-up, and
// every reader of the controller's observations behind it (reliability finding
// 2, 17 December). The message is read before the lock is taken and nothing
// that can panic runs under it, so no caller of this can leave it held.
func (c *FactoryController) logItemError(id string, err error) {
	if err == nil {
		return
	}
	now := c.now()
	message := err.Error()
	quiet := factoryLockedRead(&c.obsMu, func() bool {
		if c.obs.logged == nil {
			c.obs.logged = map[string]factoryLoggedError{}
		}
		prev, seen := c.obs.logged[id]
		quiet := seen && prev.message == message && now.Sub(prev.at) < 5*time.Minute
		if !quiet {
			c.obs.logged[id] = factoryLoggedError{message: message, at: now}
		}
		return quiet
	})
	if !quiet {
		slog.Default().Error("webbridge: factory item could not advance", "item", id, "err", err)
	}
}

// factoryObservedResult is one item's observation as the scheduler uses it.
type factoryObservedResult struct {
	version uint64
	obs     FactoryObservation
	err     error
	class   factoryObserveClass
	// skipped means nothing was read: the result carries no evidence.
	skipped bool
}

// factoryUsesForge reports whether observing the item reaches the forge or the
// remote. An item with no pull request, no branch and no base to read is
// observed from local state alone, which a rate limit or a backoff does not
// hold up.
func factoryUsesForge(i FactoryItem) bool {
	return len(i.PRs) > 0 || i.Branch != "" || (i.BaseSHA == "" && i.Stack == nil && len(i.Approvals) > 0)
}

// observedWithin reports whether the item was read from the forge in the last d.
func (c *FactoryController) observedWithin(i FactoryItem, d time.Duration) bool {
	c.obsMu.Lock()
	defer c.obsMu.Unlock()
	at, ok := c.obs.observed[i.ID]
	return ok && c.now().Sub(at) < d
}

// LastObservation is the last observation of one item that the forge answered
// without error, and when that read was taken. It is served beside the journal
// record so a client can say what the forge last said about an item's pull
// request without asking the forge again (legibility spec D1). ok is false when
// the item has never been observed successfully, so a client can tell "nothing
// is known" from an observation that happened to carry nothing.
//
// The time is the one stored with that observation, not the item's last
// attempt: a read that failed leaves the evidence where it was, and dating it
// to the failure would tell a client its old mergeability was just confirmed.
func (c *FactoryController) LastObservation(id string) (FactoryObservation, time.Time, bool) {
	c.obsMu.Lock()
	defer c.obsMu.Unlock()
	obs, ok := c.obs.last[id]
	if !ok {
		return FactoryObservation{}, time.Time{}, false
	}
	at, ok := c.obs.lastAt[id]
	if !ok {
		// A remembered observation always has its time; falling back to the
		// attempt keeps a zero out of a served status if that ever changes.
		at = c.obs.observed[id]
	}
	return obs, at, true
}

// factoryPausedObserveEvery is how often a paused item's pull request is
// observed: at most once every ten minutes, and never ahead of live items
// (factory pause and close D2).
const factoryPausedObserveEvery = 10 * time.Minute

// observePausedItems follows each paused item's pull request: a stopped item
// whose last pull request is open is observed at most every ten minutes. When
// the observation says the pull request closed or merged, the ordinary closure
// closes the item, with `pr_closed` journaled, and for a merge it is a closure
// and not a delivery-decision question, because the run is not going. Nothing
// else is derived for a stopped item.
func (c *FactoryController) observePausedItems(ctx context.Context, items []FactoryItem, now time.Time) error {
	for _, item := range items {
		if item.State != "stopped" || len(item.PRs) == 0 {
			continue
		}
		pr := item.PRs[len(item.PRs)-1]
		if pr.State != "" && pr.State != "open" {
			continue
		}
		if !c.pausedObserveDue(item.ID, now) {
			continue
		}
		obs, err := c.effects.Observe(ctx, item)
		if err != nil || obs.PR == nil || (obs.PR.State != "closed" && obs.PR.State != "merged") {
			continue
		}
		if factoryClosureRecorded(item, *obs.PR) {
			continue
		}
		if _, err := c.internalUpdate(item, "paused_pr_closed", func(dst *FactoryItem) error {
			factoryBeginClosure(dst, *obs.PR, c.now())
			return nil
		}); err != nil && !errors.Is(err, ErrFactoryConflict) {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			c.logItemError(item.ID, err)
		}
	}
	return nil
}

// pausedObserveDue reports whether a paused item's pull request is due an
// observation now: at most once every ten minutes, kept in memory and keyed by
// the item, so after a restart each stopped item is observed once.
func (c *FactoryController) pausedObserveDue(id string, now time.Time) bool {
	c.obsMu.Lock()
	defer c.obsMu.Unlock()
	if last, ok := c.pausedObserved[id]; ok && now.Sub(last) < factoryPausedObserveEvery {
		return false
	}
	if c.pausedObserved == nil {
		c.pausedObserved = map[string]time.Time{}
	}
	c.pausedObserved[id] = now
	return true
}

// dispatchClosePR dispatches the close_pr effects a person's close queued: the
// effect comments the reason on the pull request and closes it, and it is a
// non-lane effect of a closed item, so it is dispatched here the way
// retirement's own is (factory pause and close D3).
func (c *FactoryController) dispatchClosePR(ctx context.Context) error {
	if !c.isReady() {
		return nil
	}
	var errs []error
	for _, item := range c.store.List() {
		if item.State != "closed" && item.State != "stopping" && item.State != "stopped" {
			continue
		}
		last := factoryLastEffect(item)
		if last == nil || last.Kind != "close_pr" || last.Status != "prepared" {
			continue
		}
		if err := c.dispatch(ctx, item, *last); err != nil && !errors.Is(err, ErrFactoryConflict) {
			errs = append(errs, fmt.Errorf("item %s: %w", item.ID, err))
		}
	}
	return errors.Join(errs...)
}

// factoryWaitsOutUnclear reports whether a failed read this pass cannot sort is
// waited out for i: an item that has not started, which has nothing to lose,
// and a ready one, whose pull request must not go back to draft for a fault
// that says nothing about it (factory-ready-read-failure R2).
func factoryWaitsOutUnclear(i FactoryItem) bool {
	return factoryNotStarted(i) || i.State == "ready"
}

// observeFor reads an item for the scheduler: at most once per tick, and not
// at all while the forge is rate limited, the item's reads are backing off
// after a failure, or the item waits on a person and was read recently.
// Everything the result says about a failure — a pause, a backoff — is
// recorded here, once, however many passes use the result.
func (c *FactoryController) observeFor(ctx context.Context, i FactoryItem) factoryObservedResult {
	now := c.now()
	forgeName := c.forgeDisplayName(i)
	r := factoryObservedResult{version: i.Version}
	// The cached result and the hold check are one look under obsMu, as they
	// always were: whether this item is read at all is decided by the same
	// state the cached result stands in for. The lock is released with a
	// defer, so a panic in the read leaves no lock held.
	if done, result := func() (bool, factoryObservedResult) {
		c.obsMu.Lock()
		defer c.obsMu.Unlock()
		if cached, ok := c.tickObs[i.ID]; ok && cached.version == i.Version {
			return true, cached
		}
		if c.observationHeldLocked(i, now) {
			r.skipped = true
			if c.tickObs != nil {
				c.tickObs[i.ID] = r
			}
			return true, r
		}
		if ref, ok := c.obs.refused[i.RepoID]; ok && factoryUsesForge(i) {
			// One item makes the recheck read; the others stay held.
			ref.next = now.Add(factoryTokenRecheckEvery)
			c.obs.refused[i.RepoID] = ref
		}
		return false, factoryObservedResult{}
	}(); done {
		return result
	}

	r.obs, r.err = c.effects.Observe(ctx, i)
	failure := factoryObservationFailure(r.obs, r.err)
	var until time.Time
	r.class, until = classifyObservationFailure(ctx, failure, c.now())
	if r.class == observePermanent && r.err == nil && factoryWaitsOutUnclear(i) && !factoryForgeRefused(failure) {
		// An item that has not started reads its base commit first, and a ready
		// item has a ready pull request to keep: a failure this pass cannot
		// sort is retried like an outage and becomes a question only once it
		// persists (factory-ready-read-failure R2).
		r.class = observeTransient
	}

	c.obsMu.Lock()
	defer c.obsMu.Unlock()
	now = c.now()
	if factoryUsesForge(i) && r.class != observeCancelled {
		if c.obs.observed == nil {
			c.obs.observed = map[string]time.Time{}
		}
		c.obs.observed[i.ID] = now
	}
	if r.class == observeUnauthorized {
		c.noteTokenRefusalLocked(i.RepoID, forgeName, now)
	}
	if factoryUsesForge(i) && r.class == observeOK && r.err == nil {
		delete(c.obs.refused, i.RepoID)
		// Only a read the forge answered is remembered: a failure leaves the
		// last good observation in place, so a status served during an outage
		// reports what was last true rather than nothing or an error. The forge
		// condition matches the one `observed` is written under, so the two maps
		// describe the same event: an item read from local state alone has no
		// observation time to report, and reporting one at the zero time would
		// read as "never observed" for something the controller just read.
		if c.obs.last == nil {
			c.obs.last = map[string]FactoryObservation{}
		}
		if c.obs.lastAt == nil {
			c.obs.lastAt = map[string]time.Time{}
		}
		c.obs.last[i.ID] = r.obs
		// The time goes with the read, not with the attempt: `observed` above
		// moves on every try, failures included, so serving it beside this
		// observation would date an old mergeability to an outage that taught
		// the controller nothing.
		c.obs.lastAt[i.ID] = now
	}
	c.noteObserveOutcomeLocked(i.ID, failure, r.class, until, now)
	if c.tickObs != nil {
		c.tickObs[i.ID] = r
	}
	return r
}

// factoryObserveConcurrency is the most forge and git observations one tick
// makes at the same time: one item's read is slow, but a busy host must not
// send the whole factory's reads at the forge at once.
const factoryObserveConcurrency = 4

// prefetchTickObservations reads the forge and git observations this pass will
// need, at most factoryObserveConcurrency at a time, into c.tickObs. The
// closure and scheduler passes then read in their deterministic order from what
// this filled in, without another forge round-trip. Results are stored under
// obsMu inside observeFor, never by a worker directly, so the journal and the
// tick's cache are untouched from more than one goroutine. A read that runs
// into a rate limit stops the remaining reads: the pause is recorded by
// observeFor and the next worker that looks sees it.
func (c *FactoryController) prefetchTickObservations(ctx context.Context, items []FactoryItem) {
	targets := c.factoryTickObserveTargets(items)
	if len(targets) == 0 {
		return
	}
	// An item held for the forge (a recorded pause, a failure backoff, a person
	// wait read recently) would only answer skipped: it is not spent a worker.
	now := c.now()
	filtered := targets[:0]
	c.obsMu.Lock()
	for _, item := range targets {
		if c.observationHeldLocked(item, now) {
			continue
		}
		filtered = append(filtered, item)
	}
	c.obsMu.Unlock()
	targets = filtered
	if len(targets) == 0 {
		return
	}
	if ctx.Err() != nil || c.observationPaused() {
		return
	}
	if len(targets) > 1 && !factoryEffectInFlight(targets[0]) {
		// Items with no effect in flight are read one at a time: a rate limit
		// the first meets must pause the rest before another asks the forge.
		for _, item := range targets {
			if ctx.Err() != nil || c.observationPaused() {
				return
			}
			c.observeFor(ctx, item)
		}
		return
	}
	if len(targets) == 1 {
		c.observeFor(ctx, targets[0])
		return
	}
	workers := factoryObserveConcurrency
	if len(targets) < workers {
		workers = len(targets)
	}
	queue := make(chan FactoryItem, len(targets))
	for _, item := range targets {
		queue <- item
	}
	close(queue)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for item := range queue {
				// A rate limit another worker just recorded, or the tick's
				// context ending, stops the remaining reads at once instead
				// of sending them at a forge that asked for time.
				if ctx.Err() != nil || c.observationPaused() {
					return
				}
				c.observeFor(ctx, item)
			}
		}()
	}
	wg.Wait()
}

// factoryTickObserveTargets is the items the tick prefetches an observation
// for, once per item id: every owned item that reaches the forge and either
// carries a pull request, which the closure pass observes, or reaches
// observeFor in scheduleItem without returning early.
func (c *FactoryController) factoryTickObserveTargets(items []FactoryItem) []FactoryItem {
	seen := make(map[string]bool, len(items))
	targets := make([]FactoryItem, 0, len(items))
	for _, item := range items {
		if !factoryOwnsState(item.State) || item.State == "stopping" || !factoryUsesForge(item) {
			continue
		}
		if c.isForgeWaiting(item.ID) {
			// The item waits for the forge to answer again: no step is
			// derived and no read is spent on it until its wait is settled.
			continue
		}
		if seen[item.ID] {
			continue
		}
		seen[item.ID] = true
		if len(item.PRs) > 0 || c.willObserveInSchedule(item) {
			targets = append(targets, item)
		}
	}
	return targets
}

// willObserveInSchedule reports whether scheduleItem reaches observeFor for
// the item: it returns before that point for an item whose own effect is in
// flight, on an unreachable host, revision-paused, holding a prepared effect,
// waiting on an unmet need, or held for a paused or full provider. A prefetch
// on an item that returns early would spend a forge call the scheduler then
// never reads.
func (c *FactoryController) willObserveInSchedule(i FactoryItem) bool {
	if factoryEffectInFlight(i) {
		return false
	}
	if host := factoryPlacedHost(i); host != "" {
		if _, unreachable := c.hostUnreachable(host); unreachable {
			return false
		}
	}
	if !factoryOwnsState(i.State) || factoryRevisionWorkPaused(i) {
		return false
	}
	if len(i.Effects) > 0 && i.Effects[len(i.Effects)-1].Status == "prepared" && i.State != "stopping" {
		return false
	}
	if i.State == "queued" && len(i.Needs) > 0 {
		if met, _, _ := factoryNeedsMet(c.factoryNeedView(), i); !met {
			return false
		}
	}
	if i.State != "stopping" && i.Decision == nil {
		if _, _, waiting := c.providerWait(i); waiting {
			return false
		}
		if _, held := c.providerLimitWait(i); held {
			return false
		}
	}
	return true
}

// observationPaused reports whether the forge asked for time: a rate limit a
// prefetch worker recorded stops the others before their next read.
func (c *FactoryController) observationPaused() bool {
	c.obsMu.Lock()
	defer c.obsMu.Unlock()
	return c.now().Before(c.obs.pauseUntil)
}

// observationHeldLocked says an observation should not be made now. c.obsMu is
// held.
func (c *FactoryController) observationHeldLocked(i FactoryItem, now time.Time) bool {
	if f := c.obs.failing[i.ID]; f != nil && now.Before(f.next) {
		return true
	}
	if !factoryUsesForge(i) {
		return false
	}
	if ref, ok := c.obs.refused[i.RepoID]; ok && now.Before(ref.next) {
		return true
	}
	if now.Before(c.obs.pauseUntil) {
		return true
	}
	if factoryWaitsOnPerson(i) {
		if at, ok := c.obs.observed[i.ID]; ok && now.Sub(at) < factoryWaitingObserveEvery {
			return true
		}
	}
	return false
}

// transientObservation handles an observation that failed in a way waiting
// cures. Nothing is journalled until the failure has lasted
// factoryTransientWindow, and then only if the item holds no question of its
// own: a person's decision is never replaced by the forge's trouble.
func (c *FactoryController) transientObservation(i FactoryItem, r factoryObservedResult) error {
	if !c.isReady() {
		return nil
	}
	since, failing := func() (time.Time, bool) {
		c.obsMu.Lock()
		defer c.obsMu.Unlock()
		f := c.obs.failing[i.ID]
		if f == nil {
			return time.Time{}, false
		}
		return f.since, true
	}()
	now := c.now()
	if !failing || i.Decision != nil || now.Sub(since) < factoryTransientWindow {
		return nil
	}
	failure := factoryObservationFailure(r.obs, r.err)
	reason := factoryTransientReasonPrefix + failure.Error() + " (failing for " + now.Sub(since).Round(time.Minute).String() + "; the item continues by itself when the forge answers again)"
	_, err := c.internalUpdate(i, "observe_error", func(dst *FactoryItem) error {
		if dst.Decision != nil {
			return ErrFactoryConflict
		}
		factoryDecision(dst, "ci_unavailable", reason, now)
		return nil
	})
	return err
}

// startUnreadable raises the question an item that has not started asks when
// its base commit cannot be read. detail is the forge's answer or the missing
// branch. It writes nothing for an item that is held or already asks something.
func (c *FactoryController) startUnreadable(i FactoryItem, detail string) error {
	if i.Decision != nil || factoryHeld(i) {
		return nil
	}
	reason := factoryRepositoryUnreadablePrefix + detail
	_, err := c.internalUpdate(i, "observe_error", func(dst *FactoryItem) error {
		if dst.Decision != nil {
			return ErrFactoryConflict
		}
		factoryDecision(dst, "ci_unavailable", reason, c.now())
		return nil
	})
	return err
}

// parkWaiting journals and dispatches the park that hands an item stopped for
// the person back its agent slot and lane (spec §3.3). Only a worker whose turn
// and active work the observation proves idle is parked: a worker the
// observation cannot speak for is left live, and the item keeps its lane.
//
// A worker whose process a restart took (the observation lists it as absent) has
// no turn to prove idle and nothing to stop, so it is parked on that alone: left
// as it is, it stays recorded active with no runtime, and every command that
// wants a quiet worker is refused for it. The park is the same journalled effect
// the idle case writes, only for an item with nothing dispatched or uncertain
// (the scheduler returns before this for an effect in flight) whose last effect
// settled, so an outcome that is not known is never parked over.
func (c *FactoryController) parkWaiting(ctx context.Context, i FactoryItem, obs FactoryObservation) (bool, error) {
	if i.Decision == nil {
		return false, nil
	}
	var worker *FactoryWorker
	for n := len(i.Workers) - 1; n >= 0; n-- {
		if !i.Workers[n].Parked {
			w := i.Workers[n]
			worker = &w
			break
		}
	}
	if worker == nil {
		return false, nil
	}
	if !factoryWorkerAbsent(i, obs, *worker) && (!obs.RuntimeKnown || !obs.TurnIdle || !obs.ActiveWorkKnown || !obs.WorkIdle) {
		return false, nil
	}
	now := c.now()
	next := factoryCopy(i)
	e := factoryNext(&next, "park", worker.Role, 0, now)
	// The park names the exact worker it gives back, including a historical
	// worker of the same role, and the step the item resumes into.
	e.Worker = worker
	e.ResumeTo = factoryResumeTo(i, now)
	last := &next.Effects[len(next.Effects)-1]
	last.Worker = worker
	last.ResumeTo = e.ResumeTo
	next.History = append(next.History, FactoryEvent{At: now, Kind: "parked_waiting", EffectID: e.ID, Message: e.ResumeTo})
	saved, err := c.internalUpdate(i, "park_waiting", func(dst *FactoryItem) error { *dst = next; dst.Version = i.Version; return nil })
	if err != nil {
		return true, err
	}
	return true, c.dispatch(ctx, saved, *e)
}

// factoryWorkerStale reports whether the observation named worker agentID as
// one whose own process runs an older marshal build than the daemon's.
func factoryWorkerStale(obs FactoryObservation, agentID string) bool {
	for _, id := range obs.StaleWorkers {
		if id == agentID {
			return true
		}
	}
	return false
}

// parkStaleWorker journals the park that moves a worker whose agent runs an
// older marshal than the daemon's onto the current build at its item's next
// step boundary (fast restart, R4 decision 2).
//
// The park is the one the controller journals for a wait, with ResumeTo naming
// the step the derivation would send next: the derivation that follows resumes
// the worker from its saved session (on a runtime started from the current
// binary) and then sends that step. No round, grant or decision is used, and a
// worker in the middle of a delegated turn is not parked until its continuation
// settles — its effect stays dispatched until then, which is what
// factoryEffectInFlight reads.
func (c *FactoryController) parkStaleWorker(ctx context.Context, i FactoryItem, obs FactoryObservation) (bool, error) {
	if i.Decision != nil || factoryEffectInFlight(i) || len(i.Effects) == 0 || len(obs.StaleWorkers) == 0 {
		return false, nil
	}
	// Its last step has completed, and nothing of the item's is in flight:
	// this is the boundary between two steps.
	if last := i.Effects[len(i.Effects)-1]; last.Status != "completed" {
		return false, nil
	}
	// A park asks the bridge to confirm the runtime is idle (ParkFactoryWorker
	// → confirmFactoryRuntimeIdle), and a refusal settles as an uncertain
	// effect that nothing recovers. The observation is the parameter, so the
	// guard is the one parkWaiting makes: no runtime, no idle turn or a work
	// snapshot that cannot be read is not a boundary yet.
	if !obs.RuntimeKnown || !obs.TurnIdle || !obs.ActiveWorkKnown || !obs.WorkIdle {
		return false, nil
	}
	var worker *FactoryWorker
	for n := len(i.Workers) - 1; n >= 0; n-- {
		w := i.Workers[n]
		if w.Parked || !factoryWorkerStale(obs, w.AgentID) {
			continue
		}
		worker = &w
		break
	}
	if worker == nil {
		return false, nil
	}
	now := c.now()
	resumeTo := factoryResumeTo(i, now)
	if resumeTo == "" || resumeTo == "park" || resumeTo == "resume" {
		// Nothing this boundary continues into that a roll would carry: the
		// derivation either sends nothing or parks the worker itself.
		return false, nil
	}
	next := factoryCopy(i)
	e := factoryNext(&next, "park", worker.Role, 0, now)
	e.Worker = worker
	e.ResumeTo = resumeTo
	last := &next.Effects[len(next.Effects)-1]
	last.Worker = worker
	last.ResumeTo = resumeTo
	next.History = append(next.History, FactoryEvent{At: now, Kind: "worker_rolled", EffectID: e.ID, Message: resumeTo})
	saved, err := c.internalUpdate(i, "park_stale_worker", func(dst *FactoryItem) error { *dst = next; dst.Version = i.Version; return nil })
	if err != nil {
		return true, err
	}
	return true, c.dispatch(ctx, saved, *e)
}

// factoryWorkerObserver is the part of an effects adapter that reads an item's
// workers from the fleet alone, with no forge API call. An adapter that
// offers none (a test double) leaves a skipped observation as it always was.
type factoryWorkerObserver interface {
	ObserveWorkers(context.Context, FactoryItem) (FactoryObservation, error)
}

// parkWaitingWithoutForge parks the worker of an item stopped for the person
// when its forge observation was skipped this pass: the forge is rate limited
// or backing off, and without this a decision raised during that time would
// keep its live worker's lane and agent slot until the forge answers again.
// The workers' own observation is what parkWaiting reads (runtime, turn and
// work idle, a runtime a restart took), so the rule is the same one; a worker
// step a restart refused is settled first, as the full pass settles it.
func (c *FactoryController) parkWaitingWithoutForge(ctx context.Context, i FactoryItem) error {
	if i.Decision == nil || factoryEffectInFlight(i) {
		return nil
	}
	live := false
	for _, w := range i.Workers {
		if !w.Parked {
			live = true
			break
		}
	}
	if !live {
		return nil
	}
	wo, ok := c.effects.(factoryWorkerObserver)
	if !ok {
		return nil
	}
	obs, err := wo.ObserveWorkers(ctx, i)
	if err != nil {
		return nil
	}
	if _, settled, err := c.settleRestartRefusal(i, obs); err != nil || settled {
		return err
	}
	_, err = c.parkWaiting(ctx, i, obs)
	return err
}

// factoryWorkerAbsent reports whether the observation proved worker has no
// runtime because a restart took it, and nothing settles the item's last effect
// still: every effect is completed and the last is not an operator's attestation
// (whose fresh resume owns the worker's session).
func factoryWorkerAbsent(i FactoryItem, obs FactoryObservation, worker FactoryWorker) bool {
	if len(i.Effects) == 0 || factoryEffectInFlight(i) || factoryLastAttested(i) || i.Effects[len(i.Effects)-1].Status != "completed" {
		return false
	}
	for _, id := range obs.AbsentWorkers {
		if id == worker.AgentID {
			return true
		}
	}
	return false
}

// factoryStartedDependent reports whether an item that has already started must
// still be answered about a need it stands on. A ready pull request is left out:
// it is demoted to draft first (spec §4.4), and the question belongs to the item
// once it is back in checking. A stopping item is left out too: its stop owns it,
// and a question there would only hide the stop the person already asked for.
func factoryStartedDependent(i FactoryItem) bool {
	if i.State == "queued" || i.State == "ready" || i.State == "stopping" || len(i.Needs) == 0 {
		return false
	}
	return len(i.Effects) > 0
}

// clearNeedDecision clears a decision an item holds for its needs, and returns
// it to the queue, where the gate below stacks it again (factory-polish R3, D3;
// factory pause and close D5). It is the one write both a resolved conflict
// and a paused need take, so neither can drift from the other: the history
// entry names what cleared it, and a decision that moved meanwhile conflicts.
// Every caller clears on the factory's own initiative, so the entry is marked
// automatic like the factory's other settlements (factory auto-settle R3).
func (c *FactoryController) clearNeedDecision(i FactoryItem, tag, message string) error {
	if _, err := c.internalUpdate(i, tag, func(dst *FactoryItem) error {
		if dst.Decision == nil || dst.Decision.ID != i.Decision.ID || dst.State != i.State {
			return ErrFactoryConflict
		}
		dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: tag, Message: message, Auto: true})
		dst.Decision = nil
		dst.State = "queued"
		return nil
	}); err != nil && !errors.Is(err, ErrFactoryConflict) {
		return err
	}
	return nil
}

// repreparePausedWorkerCheckout prepares a paused worker's checkout again
// when the pause retired it or its checkout directory is gone (factory pause
// and close D1): a fresh checkout of the item's branch head is cut from the
// mirror, the branch is left where it stands, and the retired marker is
// cleared. A checkout that is still there is kept, so the worker's saved
// session resumes into it unchanged.
func (c *FactoryController) repreparePausedWorkerCheckout(ctx context.Context, item FactoryItem, w FactoryWorker) (FactoryItem, error) {
	fx, ok := c.effects.(*factoryEffects)
	if !ok || fx.fleet == nil || fx.fleet.git == nil || item.RepoID == "" || item.Branch == "" {
		return item, nil
	}
	f := fx.fleet
	a, ok := f.ws.Agent(w.AgentID)
	if !ok || a.FactoryItemID != item.ID {
		return item, nil
	}
	missing := a.Project == ""
	if !missing {
		if info, err := os.Stat(a.Project); err != nil || !info.IsDir() {
			missing = true
		}
	}
	if !missing && !w.Retired {
		return item, nil
	}
	repo, ok := f.ws.Repo(item.RepoID)
	if !ok {
		return item, nil
	}
	mirror := f.mirrorDirForSource(item.RepoID)
	if _, err := os.Stat(filepath.Join(mirror, "HEAD")); err != nil {
		return item, nil
	}
	out, err := newFactoryGit(f).git(ctx, mirror, "rev-parse", "--verify", "refs/heads/"+item.Branch)
	if err != nil {
		return item, nil
	}
	head := strings.TrimSpace(out)
	dir, err := f.git.PrepareTree(f.stateDir, a.ID, mirror, repo.URL, item.Branch)
	if err != nil {
		return item, nil
	}
	if err := f.git.attachFactoryBranch(ctx, dir, item.Branch, head); err != nil {
		_ = f.git.RemoveTree(f.stateDir, a.ID)
		return item, nil
	}
	a.Project = dir
	if err := f.ws.PutAgent(a); err != nil {
		return item, nil
	}
	saved, err := c.internalUpdate(item, "checkout_reprepared", func(dst *FactoryItem) error {
		for n := range dst.Workers {
			if dst.Workers[n].AgentID == w.AgentID {
				dst.Workers[n].Retired = false
				dst.Workers[n].Parked = true
			}
		}
		dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "checkout_reprepared", Message: "worker " + w.AgentID + ": the checkout was prepared again from the branch head " + factorySeedShortSHA(head) + "; the branch is unchanged"})
		return nil
	})
	if err != nil && !errors.Is(err, ErrFactoryConflict) {
		return item, err
	}
	return saved, nil
}

// waitNeedConflict leaves an item waiting on conflicting needs that are still
// unmerged and owned by the factory, rather than raising a need_conflict
// question for a person. It journals the wait and keeps the snapshot of the
// needs' heads, at the item's queued state, so stacking is tried again when a
// need's head moves or merges.
func (c *FactoryController) waitNeedConflict(i FactoryItem, view factoryItemView, ids []string) error {
	_, err := c.internalUpdate(i, "need_conflict_waiting", func(dst *FactoryItem) error {
		if dst.Decision != nil {
			return ErrFactoryConflict
		}
		factoryWaitNeedConflict(dst, view, ids, c.now())
		return nil
	})
	if errors.Is(err, ErrFactoryConflict) {
		return nil
	}
	return err
}

// retryNeedConflictStack tries stacking again after a need's head or merge
// state moved while the item waited on a need conflict. A plan that still
// cannot be made because a conflicting need is active waits again; a settled
// need raises the existing need_conflict question with its drop_need offer.
func (c *FactoryController) retryNeedConflictStack(ctx context.Context, i FactoryItem, view factoryItemView) error {
	if _, _, err := factoryStackPlan(view, i); err != nil {
		if id, ok := factoryNeedBlockID(err); ok {
			if waiting := factoryConflictNeedsWaiting(view, []string{id}); len(waiting) > 0 {
				return c.waitNeedConflict(i, view, waiting)
			}
		}
		// No conflicting need is still active: the conflict is the person's
		// question, with the existing drop_need offer.
		_, uerr := c.internalUpdate(i, "need_conflict", func(dst *FactoryItem) error {
			if dst.Decision != nil {
				return ErrFactoryConflict
			}
			factoryDecision(dst, "need_conflict", factoryNeedBlockReason(view, err), c.now())
			if id, ok := factoryNeedBlockID(err); ok {
				dst.Decision.NeedID = id
			}
			return nil
		})
		if errors.Is(uerr, ErrFactoryConflict) {
			return nil
		}
		return uerr
	}
	now := c.now()
	stack := factoryNeedConflictStackSnapshot(view, i)
	stack.State = factoryStackWaiting
	next := factoryCopy(i)
	next.Stack = &stack
	next.History = append(next.History, FactoryEvent{At: now, Kind: "need_conflict_retry", Message: "a need moved or merged; stacking is tried again", Auto: true})
	if factoryStackMade(i) {
		// The item already stood on a base of its own: the retry continues with
		// a restack, which the derivation plans from the stack left restacking
		// (spec D1).
		stack.State = factoryStackRestacking
		next.Stack = &stack
		next.State = "checking"
	} else {
		// An item that never had a base is stacked as a first run is.
		next.State = "queued"
	}
	retried, err := c.internalUpdate(i, "need_conflict_retry", func(dst *FactoryItem) error {
		*dst = next
		dst.Version = i.Version
		return nil
	})
	if err != nil {
		return err
	}
	if factoryStackMade(i) {
		return nil
	}
	return c.stackQueued(ctx, retried, view)
}

// scheduleItem advances one item as far as this tick allows it: it dispatches
// the prepared effect the item holds, settles a stop, or derives the item's
// next effect and dispatches that.
func (c *FactoryController) scheduleItem(ctx context.Context, i FactoryItem) error {
	if c.isForgeWaiting(i.ID) {
		// The item waits for the forge to answer again: no step is derived for
		// it until its wait is settled.
		return nil
	}
	if factoryEffectInFlight(i) {
		// The item's own effect is being reconciled. Nothing new is dispatched
		// for it, and it does not hold up the items behind it.
		return nil
	}
	if handled, err := c.settleHoldTaking(ctx, i); handled {
		return err
	}
	if !factoryHeld(i) {
		for _, w := range i.Workers {
			if !w.Parked || (w.Retired && i.State == "stopped") {
				continue
			}
			if updated, err := c.repreparePausedWorkerCheckout(ctx, i, w); err != nil {
				return err
			} else if updated.Version != i.Version {
				// A retired worker's checkout is prepared again from the item's
				// branch before the scheduler resumes it (factory pause and close
				// D1). The write is this pass's whole work for the item.
				return nil
			}
		}
	}
	if host := factoryPlacedHost(i); host != "" {
		if _, unreachable := c.hostUnreachable(host); unreachable {
			// The host is unreachable: its items keep their placement and
			// wait, and no effect is sent to it (multi-host factory
			// design H7, decision 1).
			return nil
		}
	}
	if factoryHeld(i) && i.State != "stopping" {
		// A stopping held item still settles its stop below: its workers are
		// parked and the item becomes stopped or closed. A hold is beside the
		// state, never a reason the stop never completes.
		return c.scheduleHeldItem(ctx, i)
	}
	if !factoryOwnsState(i.State) || factoryRevisionWorkPaused(i) {
		// A paused item is not dispatchable work: the scheduler starts nothing
		// for it until a user explicitly resumes the paused worker. An item the
		// factory does not own has nothing left to advance.
		return nil
	}
	if factoryNeedConflictWaiting(i) {
		// A need conflict with a need the factory still owns is a wait, not a
		// question: stacking is tried again once a need's head moves or
		// merges, and the question is raised only once every need is settled
		// (design C3).
		view := c.factoryNeedView()
		if !factoryNeedConflictWaitingChanged(view, i) {
			return nil
		}
		return c.retryNeedConflictStack(ctx, i, view)
	}
	if i.State == "needs_input" && i.Decision != nil && i.Decision.Kind == "need_conflict" && i.Stack == nil && factoryStackNeverMade(i) && factoryEveryNeedMerged(c.factoryNeedView(), i) {
		// Every need the conflict was about has merged since the question was
		// raised, so no heads remain that could fail to share a base: the needs
		// have answered the question themselves. It is withdrawn with a
		// journalled event and the item returns to the queue, where the gate
		// below stacks it on the target (factory-polish R3, D3). Only a
		// pending question is withdrawn, never a stop the person asked for:
		// a stopping item keeps its stop.
		return c.clearNeedDecision(i, "need_conflict_resolved", "every need the conflict was about has merged; the item is queued to be stacked again")
	}
	if i.State == "needs_input" && i.Decision != nil && (i.Decision.Kind == "need_failed" || i.Decision.Kind == "need_conflict") {
		view := c.factoryNeedView()
		if id, paused := factoryNeedDecisionPaused(view, i); paused {
			// The decision names a need that is stopped now, and a paused need
			// is a wait rather than a failure (factory pause and close D5):
			// the decision is cleared on this pass, and the item waits in the
			// queue for the need to resume.
			return c.clearNeedDecision(i, "need_paused_wait", factoryNeedPausedReason(view, id))
		}
	}
	if i.State == "repairing" && i.Stack == nil && len(i.Needs) > 0 && i.Decision == nil && factoryStackNeverMade(i) {
		// The item's needs could not share a base, the question about it has
		// been answered, and nothing else has run on the item: it returns to
		// the queue with a journalled event, and the gate below stacks it again
		// the way it stacks any queued item (factory-polish R1, D1). The write
		// is this pass's whole work, so the stack is journalled from the record
		// this pass did not change.
		if _, err := c.internalUpdate(i, "need_conflict_answered", func(dst *FactoryItem) error {
			if dst.Decision != nil || dst.State != i.State {
				return ErrFactoryConflict
			}
			dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "need_conflict_answered", Message: "the need conflict was answered; the item is queued to be stacked again", Auto: true})
			dst.State = "queued"
			return nil
		}); err != nil && !errors.Is(err, ErrFactoryConflict) {
			return err
		}
		return nil
	}
	if i.State == "queued" && len(i.Needs) > 0 {
		// A queued item starts only when every need is met (spec §4.1). A need
		// that is still waiting is simply not this item's turn; a need that
		// failed is a question for the person, raised once and answered by
		// drop_need or stop. Either way nothing is derived or written for the
		// item here.
		//
		// The gate comes before the prepared effect below, because a queued
		// item's spawn may have been left prepared while its need was met: a
		// need that has since failed or closed must still stop that spawn, so
		// the question is raised instead of the prepared effect dispatched.
		view := c.factoryNeedView()
		met, failed, _ := factoryNeedsStart(c.factoryHostSettingsNow(), view, i)
		if !met {
			if len(failed) > 0 && i.Decision == nil {
				reason := factoryNeedFailedReason(view, failed[0])
				if _, err := c.internalUpdate(i, "need_failed", func(dst *FactoryItem) error {
					if dst.Decision != nil {
						return ErrFactoryConflict
					}
					factoryDecision(dst, "need_failed", reason, c.now())
					// The need is named structurally as well as in the reason,
					// so a client offers `drop_need` for it without reading
					// the prose (contract.FactoryDecision.NeedID).
					dst.Decision.NeedID = failed[0]
					return nil
				}); err != nil && !errors.Is(err, ErrFactoryConflict) {
					return err
				}
			}
			if len(failed) > 0 || !factorySoftStarted(i) {
				return nil
			}
		}
		if i.Stack == nil && factoryStackNeverMade(i) {
			// The base is fixed once, before anything runs on the item
			// (spec §4.2): one effect records it, and makes the merge commit
			// several needs have to share. An item whose earlier stack made no
			// base is stacked the same way again (factory-polish R1).
			return c.stackQueued(ctx, i, view)
		}
	}
	if len(i.Needs) > 0 && i.Decision == nil && factoryStartedDependent(i) {
		// An item that already started can still lose the ground it stands on: a
		// need that is stopped or closed without merging takes the dependent's
		// base with it, so everything after this point would run on a branch
		// nothing produced. A ready pull request is demoted first (spec §4.4),
		// so the question is asked once the item is back in checking; every other
		// started state asks it here, and the person answers it with `drop_need`
		// or `stop` instead of the item sitting in `checking` forever.
		view := c.factoryNeedView()
		if met, failed, _ := factoryNeedsMet(view, i); !met && len(failed) > 0 {
			reason := factoryNeedFailedReason(view, failed[0])
			if _, err := c.internalUpdate(i, "need_failed", func(dst *FactoryItem) error {
				if dst.Decision != nil {
					return ErrFactoryConflict
				}
				factoryDecision(dst, "need_failed", reason, c.now())
				dst.Decision.NeedID = failed[0]
				return nil
			}); err != nil && !errors.Is(err, ErrFactoryConflict) {
				return err
			}
			return nil
		}
	}
	if len(i.Effects) > 0 {
		e := i.Effects[len(i.Effects)-1]
		if e.Status == "prepared" && i.State != "stopping" {
			if e.DirectCIRepair != nil && i.Decision == nil {
				// The direct CI repair evidence is bound to its source head and
				// approval, so it is revalidated at the dispatch boundary: a
				// prepared effect that waited (a slot, a paused lane, a restart)
				// is not dispatched on evidence a CI rerun has changed (direct CI
				// repair D2). When it no longer holds, the prepared effect is
				// withdrawn and the item derives from the park boundary again
				// with the current observation.
				updated, decision, err := c.revalidateDirectCIRepairAtDispatch(ctx, i, e)
				if err != nil {
					return err
				}
				switch decision {
				case directCIRepairDispatchWait:
					// The forge did not answer this pass: the prepared effect
					// stays prepared for a later tick and nothing is dispatched
					// on evidence the forge did not give.
					return nil
				case directCIRepairDispatchWithdrawn:
					i = updated
				default:
					if factoryProviderTurnSteps[e.Kind] && i.Decision == nil {
						if _, _, waiting := c.providerWait(i); waiting {
							return nil
						}
						if _, held := c.providerHeld(i, e.Kind, e.WorkerRole); held {
							return nil
						}
					}
					return c.dispatchIfLaneFree(ctx, i, e)
				}
			} else {
				// Every step a provider is spent on is checked, not only the two a
				// worker runs a turn for: a prepared spawn or resume is the step that
				// takes the lane and starts the worker whose first turn would then
				// wait, so dispatching it while the provider is paused or full is
				// exactly the lane the hold exists to keep free (plan 4 decision 2).
				// The kind set is factoryProviderTurnSteps, the same one the
				// derivation path and the hold reporting read.
				if factoryProviderTurnSteps[e.Kind] && i.Decision == nil {
					if _, _, waiting := c.providerWait(i); waiting {
						// The provider this item's turn runs on is paused: the turn
						// is sent when the pause lifts (factory_provider_limits.go).
						return nil
					}
					if _, held := c.providerHeld(i, e.Kind, e.WorkerRole); held {
						// The provider's plan is too full to start the turn on, so it
						// waits for the window that is full to reset rather than
						// spending the turn on a refusal (factory_provider_usage.go,
						// plan 4 decision 2). A turn already running is never stopped:
						// only the start of the next one waits.
						return nil
					}
				}
				return c.dispatchIfLaneFree(ctx, i, e)
			}
		}
	}
	if i.State != "stopping" && i.Decision == nil {
		if _, _, waiting := c.providerWait(i); waiting {
			// The item waits on a paused model provider: its worker is parked,
			// or it has not started, and nothing it would derive now — a resume
			// or a spawn, each of which takes a lane — could run before the
			// pause lifts. It holds no lane and asks for none, so the lanes go
			// to work on other providers (factory_lanes.go).
			c.clearLaneWant(i.ID)
			c.clearPartnerWait(i.ID)
			return nil
		}
		if hold, held := c.providerLimitWait(i); held {
			// The plan of the provider the item's next worker turn would run on
			// is at or above the host's threshold, so the step is not derived:
			// the item holds no lane and asks for none, and the turns already
			// running elsewhere keep theirs (plan 4 decisions 2 and 4). It is
			// reconsidered when the window resets or a newer reading drops below
			// the threshold, because the reading is asked for again every pass.
			slog.Default().Info("webbridge: factory holds an item for a provider's plan",
				"item", i.ID, "provider", hold.provider, "step", hold.step,
				"until", hold.until.UTC().Format(time.RFC3339), "reason", factoryProviderHoldReason(hold))
			c.clearLaneWant(i.ID)
			c.clearPartnerWait(i.ID)
			return nil
		}
	}
	if i.State == "stopping" {
		// The children a turn launched are part of what a stop stops. A
		// cancellation acknowledgement is not a terminal outcome, so the item
		// stays stopping until the projection reports each child finished.
		if settled, err := c.delegatedChildrenSettled(ctx, i); err != nil || !settled {
			if cerr := c.cancelDelegatedChildren(ctx, i); cerr != nil {
				effectID := ""
				if e, ok := factoryDelegatedEffect(i); ok {
					effectID = e.ID
				}
				_, _ = c.internalUpdate(i, "stop_cancel_children", func(dst *FactoryItem) error {
					c.journalStopCancelChildren(dst, effectID, cerr.Error())
					return nil
				})
			}
			return nil
		}
		for _, w := range i.Workers {
			if !w.Parked {
				workerItem := factoryCopy(i)
				workerItem.Workers = []FactoryWorker{w}
				o, err := c.effects.Observe(ctx, workerItem)
				if err != nil || (!factoryWorkerAbsent(i, o, w) && (!o.RuntimeKnown || !o.TurnIdle || !o.ActiveWorkKnown || !o.WorkIdle)) {
					return nil
				}
				next := factoryCopy(i)
				e := factoryNext(&next, "park", w.Role, 0, c.now())
				// Select this exact worker, including historical workers of the same role.
				e.Worker = &w
				next.Effects[len(next.Effects)-1].Worker = &w
				saved, err := c.internalUpdate(i, "stop_park", func(dst *FactoryItem) error { *dst = next; dst.Version = i.Version; return nil })
				if err != nil {
					return err
				}
				return c.dispatch(ctx, saved, *e)
			}
		}
		_, err := c.internalUpdate(i, "stopped", func(dst *FactoryItem) error {
			dst.State = "stopped"
			kind := "stopped"
			message := "the item is paused"
			if factoryClosedByPerson(dst) {
				// The stop a person's close started (factory pause and close
				// D3) finishes the item closed, not stopped: the person ended
				// it, so nothing resumes it. The close is read from the
				// journal, not from the pull request alone: an open pull
				// request is the normal shape of a close that leaves it open.
				dst.State = "closed"
				kind = "closed"
				message = "the person closed the item; it is closed"
			} else if len(dst.PRs) > 0 {
				p := dst.PRs[len(dst.PRs)-1]
				if p.State == "closed" || p.State == "merged" {
					dst.State = "closed"
					kind = "pr_closed"
					message = "the delivery pull request was " + p.State + "; the item is closed"
				}
			}
			if dst.State == "closed" {
				// A terminal item is not held: a hold taken while the stop was
				// settling ends with the item it held (H1 task 3).
				dst.Hold = nil
			}
			dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: kind, Message: message})
			return nil
		})
		return err
	}
	r := c.observeFor(ctx, i)
	if r.skipped {
		// Nothing was read for this item this pass: the forge is rate
		// limited, its reads are backing off after a failure, or it waits on
		// a person and was looked at recently. It is revisited next tick.
		//
		// An item stopped for the person still gives back its slot and lane
		// while the forge cannot be read: whether its worker is idle is the
		// fleet's to say, not the forge's, so it is asked of the workers alone
		// and the item is parked as the full observation would park it.
		return c.parkWaitingWithoutForge(ctx, i)
	}
	obs, err := r.obs, r.err
	if err != nil && obs.PR != nil && (obs.PR.State == "closed" || obs.PR.State == "merged") {
		next, _, advanceErr := AdvanceFactory(i, obs, c.now())
		if advanceErr != nil {
			return advanceErr
		}
		_, updateErr := c.internalUpdate(i, "closed_observe", func(dst *FactoryItem) error { *dst = next; dst.Version = i.Version; return nil })
		return updateErr
	}
	switch r.class {
	case observeCancelled, observeRateLimited, observeUnauthorized:
		// The daemon is closing, the forge asked for time, or the saved token
		// was refused: not a fact about the item, so nothing is journalled.
		// The pause or refusal is already recorded.
		return nil
	case observeTransient:
		return c.transientObservation(i, r)
	case observePermanent:
		if failure := factoryObservationFailure(obs, err); factoryNotStarted(i) && factoryForgeRefused(failure) {
			return c.startUnreadable(i, failure.Error())
		}
		if err != nil {
			if i.Decision != nil {
				// The person's question stands; it is not replaced by the
				// forge's complaint, nor rewritten on every tick.
				return nil
			}
			_, updateErr := c.internalUpdate(i, "observe_error", func(dst *FactoryItem) error {
				if dst.Decision != nil {
					return ErrFactoryConflict
				}
				factoryDecision(dst, "ci_unavailable", err.Error(), c.now())
				return nil
			})
			return updateErr
		}
	case observeOK:
		if factoryNotStarted(i) && i.Decision == nil && obs.BaseMissing {
			branch := i.Approvals[len(i.Approvals)-1].Config.TargetBranch
			return c.startUnreadable(i, fmt.Sprintf("it has no branch named %q", branch))
		}
		if factoryRepositoryUnreadable(i.Decision) && factoryNotStarted(i) && obs.BaseSHA != "" {
			cleared, updateErr := c.internalUpdate(i, "observe_recovered", func(dst *FactoryItem) error {
				if !factoryRepositoryUnreadable(dst.Decision) {
					return ErrFactoryConflict
				}
				dst.Decision = nil
				dst.State = "queued"
				dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "ci_unavailable_cleared", Message: "the repository can be read again, so the item is queued"})
				return nil
			})
			if updateErr != nil {
				return updateErr
			}
			i = cleared
		}
		if factoryTransientDecision(i.Decision) {
			// The failure the factory raised for has ended: the item goes on
			// without a Retry.
			cleared, updateErr := c.internalUpdate(i, "observe_recovered", func(dst *FactoryItem) error {
				if !factoryTransientDecision(dst.Decision) {
					return ErrFactoryConflict
				}
				dst.Decision = nil
				if factoryNotStarted(*dst) {
					dst.State = "queued"
					dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "ci_unavailable_cleared", Message: "the repository can be read again, so the item is queued"})
					return nil
				}
				dst.State = "checking"
				dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "ci_unavailable_cleared", Message: "forge evidence is available again; the unavailability was transient, so the item continues"})
				dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: factoryEventChecksStarted, Message: "the item resumed waiting on the checks of the head it pushed"})
				return nil
			})
			if updateErr != nil {
				return updateErr
			}
			i = cleared
		}
		if factoryCIBlockedDecision(i.Decision) && len(i.Rounds) > 0 && len(i.Approvals) > 0 &&
			obs.CI != nil && obs.CI.HeadSHA == i.Rounds[len(i.Rounds)-1].HeadSHA {
			// The checks the factory raised the stop for are being read for the
			// round's head: if they are now running, passed or definitely
			// failed, the block is over and the item continues without a Retry.
			expected, acknowledged := factoryRequiredChecks(i)
			switch state, _ := EvaluateFactoryCI(*obs.CI, expected, acknowledged); state {
			case "waiting", "passed", "failed":
				cleared, updateErr := c.internalUpdate(i, "observe_recovered", func(dst *FactoryItem) error {
					if !factoryCIBlockedDecision(dst.Decision) {
						return ErrFactoryConflict
					}
					dst.Decision = nil
					dst.State = "checking"
					dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "ci_unavailable_cleared", Message: "CI evidence is available again; the checks are no longer blocked, so the item continues"})
					dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: factoryEventChecksStarted, Message: "the item resumed waiting on the checks of the head it pushed"})
					return nil
				})
				if updateErr != nil {
					return updateErr
				}
				i = cleared
			}
		}
		if i.Decision != nil && i.Decision.Kind == "ci_wait" {
			// A journal written before a slow wait stopped being a question
			// holds this decision. The wait is the factory's to keep, and the
			// forge answered, so the item goes on without a Retry: if the checks
			// have finished it moves to the step they lead to, and if they have
			// not it waits as it always does.
			cleared, updateErr := c.internalUpdate(i, "ci_wait_resumed", func(dst *FactoryItem) error {
				if dst.Decision == nil || dst.Decision.Kind != "ci_wait" {
					return ErrFactoryConflict
				}
				dst.Decision = nil
				dst.State = "checking"
				dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "ci_wait_cleared", Message: "waiting for checks is the factory's to do, so it resumed without being asked"})
				dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: factoryEventChecksStarted, Message: "the item resumed waiting on the checks of the head it pushed"})
				return nil
			})
			if updateErr != nil {
				return updateErr
			}
			i = cleared
		}
	}
	if i.Decision != nil {
		// A worker step an earlier build refused because a restart took the
		// worker's runtime is not a question for the person: the worker's saved
		// session resumes into the step.
		if _, settled, err := c.settleRestartRefusal(i, obs); err != nil || settled {
			return err
		}
		// An item that stopped for the person gives back its slot and lane
		// while it waits: its worker is parked with the step the item resumes
		// into, and a worker whose idleness the observation cannot confirm is
		// left live (spec §3.3).
		if parked, err := c.parkWaiting(ctx, i, obs); err != nil || parked {
			return err
		}
	}
	// A worker whose agent runs an older marshal than the daemon's moves to the
	// current build at this step boundary (fast restart, R4 decision 2): the
	// park names the step the item resumes into, and that step's resume starts
	// the worker on the new build. No round, grant or decision is used.
	if parked, err := c.parkStaleWorker(ctx, i, obs); err != nil || parked {
		return err
	}
	// Admission (spec D2): the lane gate below and the prepared effect it
	// admits are the ordered part of the step, not only the slot check and the
	// reservation dispatch makes. A prepared spawn or resume counts as holding
	// the lane (spec §3.1), and the sequential pass never has two prepared at
	// once: the gate is asked and the effect is written in the same step that
	// dispatches it. Waited here, the ticket keeps that property on the pool:
	// an item behind this one cannot write its own prepared lane effect — nor
	// read this one's — until this item's step is dispatched or over, so no
	// two items wait for each other's phantom lane.
	if adm, ticket, ordered := admissionFrom(ctx); ordered {
		adm.wait(ctx, ticket, factoryAdmissionWait)
	}
	// The scheduler holds the journal's view, and a restack is a rule that spans
	// two items: it reads the needs the item is built on through it.
	//
	// A spawn or a resume needs a lane, and the lanes are rationed by priority
	// (factory_lanes.go); a spawn also needs room on the host's disk
	// (factory_disk.go, design H8). The gate is asked only when the derivation
	// reaches such a step, and it remembers why it refused: a full lane count,
	// a partner holding a lane, or the host's disk floor.
	var gated, countBlocked, partnerBlocked, diskBlocked, hostBlocked bool
	// gatedKind and gatedRole name the step the gate refused, so the want the
	// pass remembers says what the item would run (factory queue page design
	// D1).
	var gatedKind, gatedRole string
	// The placement at an item's first spawn (multi-host factory design H5,
	// decision 3). The chosen host is journalled with the prepared spawn
	// effect, and its own host's lanes gate the step.
	var placeHost, placeInstance string
	var placeLacks map[string][]string
	placeTried := false
	stepGate := func(kind, role string) bool {
		// The host's disk floor refuses a spawn whatever the lanes say, and
		// never a resume: the resume reloads a checkout that already exists
		// rather than making one. With more than one host the capacity
		// report's per-host floor and lanes are what placement reads.
		diskBlocked = kind == "spawn" && !c.factoryMultiHost() && !c.factoryDiskAllowsSpawn()
		// A step whose provider's plan is too full to start a turn on is refused
		// before the lane is taken, so the item holds none while it waits
		// (factory_provider_usage.go, plan 4 decision 2).
		if _, held := c.providerHeld(i, kind, role); held {
			gated = true
			gatedKind, gatedRole = kind, role
			return false
		}
		if kind == "spawn" && i.Placement == nil && c.factoryMultiHost() && !placeTried {
			placeTried = true
			host, instance, lacks, ok := c.factoryPlaceHost(i)
			if !ok {
				hostBlocked, placeLacks = true, lacks
				gated, gatedKind, gatedRole = true, kind, role
				return false
			}
			placeHost, placeInstance = host, instance
		}
		var free bool
		if kind == "spawn" && placeHost != "" {
			free = c.factoryHostLaneFree(i.ID, placeHost)
		} else {
			free = c.factoryLaneFree(i.ID)
		}
		partner := c.factoryNotAlongsideLaneHeld(i.ID) != ""
		if free && !partner && !diskBlocked {
			return true
		}
		gated, countBlocked, partnerBlocked = true, !free, partner
		gatedKind, gatedRole = kind, role
		return false
	}
	next, e, err := advanceFactoryGated(c.factoryNeedView(), i, obs, c.now(), stepGate, c.implementerMustMove)
	if err != nil {
		return err
	}
	if gated {
		if hostBlocked {
			// No eligible host admits the first spawn: the item is placed on
			// no host and waits, saying what each host lacks (design H5,
			// decision 3). Nothing is journalled, and the wait is the
			// scheduler's memory, not a journal entry.
			c.clearLaneWant(i.ID)
			c.clearPartnerWait(i.ID)
			c.noteHostWait(i, next, placeLacks)
			return nil
		}
		if placeHost != "" {
			// A host was chosen for the first spawn, but the step stayed
			// prepared for a lane (a higher-priority waiter or a partner):
			// journalling the placement now would trap an item that has not
			// started on a host another eligible host could open first. The
			// placement is recorded with the prepared spawn effect once the
			// gate admits it (design H5, decision 3).
			c.clearHostWait(i.ID)
			if countBlocked {
				c.noteLaneWant(i, next, gatedKind, gatedRole)
			} else {
				c.clearLaneWant(i.ID)
			}
			if partnerBlocked {
				c.notePartnerWait(i, next)
			} else {
				c.clearPartnerWait(i.ID)
			}
			return nil
		}
		// The step this pass derived has no lane to run on, or the host has no
		// room for another checkout. The effect is not journalled: prepared, it
		// would count as holding a lane, so two items waiting for a lane would
		// each wait for the other's phantom one (spec §3.1). The item is
		// revisited on the next tick.
		//
		// What the derivation learned is still the item's: a started item's
		// fresh CI evidence, and the state that says it is waiting. It is
		// journalled once, when it differs in substance, and never as a
		// prepared effect. A queued item starting fresh keeps nothing, so its
		// base is fixed when it actually starts and not while it waits.
		switch {
		case diskBlocked:
			c.noteStepWant(i, next, factoryWaitDisk, gatedKind, gatedRole)
		case countBlocked:
			c.noteLaneWant(i, next, gatedKind, gatedRole)
		default:
			// A step a provider's plan held back is not a lane wait: the item
			// holds no lane and asks for none, so it must not hold one back from
			// the items beside it (factory_provider_usage.go, decision 2).
			c.clearLaneWant(i.ID)
		}
		// A partner holding a lane is a reason of its own, and the queue
		// names it: a started item whose last effect completed has nothing
		// prepared to read it from (factoryQueueNotAlongsideBlocked).
		if partnerBlocked {
			c.notePartnerWait(i, next)
		} else {
			c.clearPartnerWait(i.ID)
		}
		if !factoryLaneStarted(i) || factorySameInSubstance(next, i) {
			return nil
		}
		_, err = c.internalUpdate(i, "advance_waiting_lane", func(dst *FactoryItem) error { *dst = next; dst.Version = i.Version; return nil })
		return err
	}
	c.clearLaneWant(i.ID)
	c.clearPartnerWait(i.ID)
	c.clearHostWait(i.ID)
	if e == nil && factorySameInSubstance(next, i) {
		return c.noteStall(i, obs)
	}
	if e != nil && factoryLaneEffects[e.Kind] && c.factoryNotAlongsideLaneHeld(i.ID) != "" {
		// A partner took a lane between the gate and here: the same rule.
		c.notePartnerWait(i, next)
		return nil
	}
	if placeHost != "" && e != nil && e.Kind == "spawn" {
		// The first spawn's placement is journalled with the prepared effect
		// (design H5, decision 3): the host's instance identity, the host
		// name, and a `place` record in the history.
		now := c.now()
		next.Placement = &FactoryPlacement{InstanceID: placeInstance, Name: placeHost, At: now}
		next.History = append(next.History, FactoryEvent{At: now, Kind: "place", Message: fmt.Sprintf("host %s (%s)", placeHost, placeInstance)})
	}
	next, err = c.internalUpdate(i, "advance", func(dst *FactoryItem) error { *dst = next; dst.Version = i.Version; return nil })
	if err != nil {
		return err
	}
	if e != nil {
		return c.dispatchIfLaneFree(ctx, next, *e)
	}
	return nil
}

// factoryDrain is the drain seam a Factory's effects offer the controller: the
// reservation one effect takes before the journal turns it from prepared into
// dispatched, and the hand-back that releases it once the outcome is durable.
//
// An adapter that offers none — every test double, and any future adapter with no
// bridge behind it — dispatches exactly as it did before the coordinator existed.
type factoryDrain interface {
	admitDispatch(item FactoryItem, e FactoryEffect) (*drainReservation, error)
	admitContinuation(item FactoryItem, e FactoryEffect) (*drainReservation, error)
	releaseDispatch(res *drainReservation)
}

// drain is this controller's view of that seam, nil when its effects offer none.
func (c *FactoryController) drain() factoryDrain {
	seam, _ := c.effects.(factoryDrain)
	return seam
}

// factoryDrainGate is the optional part of the effects seam that answers whether
// a drain holds admission for a new step now, without naming one. The backfill
// pass reads it before it journals a prepared effect at all, so a drain leaves no
// prepared backfill step holding a lane.
type factoryDrainGate interface {
	drainAdmissionOpen() bool
}

// factoryAdmissionOpen reports whether a new step may be admitted now: open
// unless the effects seam's drain refuses it. An adapter that offers no gate is
// open, and its dispatch's own reservation is then the refusal that acts.
func (c *FactoryController) factoryAdmissionOpen() bool {
	gate, ok := c.effects.(factoryDrainGate)
	if !ok {
		return true
	}
	return gate.drainAdmissionOpen()
}

// factorySlotPool is the optional part of the effects seam that counts the host's
// agent slots. The backfill pass reads it to leave reserveSlotsForPriority slots
// free for higher-priority work. An adapter that offers none is bounded by its
// lanes alone.
type factorySlotPool interface {
	slotCapacity() (free, limit int)
}

// factorySlots is the seam a factory's effects offer the controller when their
// spawn and resume claim an agent slot without waiting for one: the same claim
// the fleet's spawn and resume make, asked before anything is journalled.
//
// An adapter that offers none — a test double, or any future adapter with no
// fleet behind it — has no agent slots to run out of, so it dispatches exactly
// as it did before the factory knew about slots.
type factorySlots interface {
	slotFree() bool
}

// factorySlotCounter is the seam an effects adapter offers beside factorySlots
// when it can count its host's free agent slots: a spawn or a resume is
// admitted only when more slots are free than the dispatches already admitted
// and not yet settled hold. An adapter that offers only factorySlots keeps
// answering slotFree(), with no pending lane dispatch admitted while a pass
// runs.
type factorySlotCounter interface {
	slotsAvailable() int
}

// factorySlotFree reports whether a spawn or a resume would find an agent slot
// now, counting the lane effects admitted but not yet settled as holding one:
// the same check the queue and the gate read.
func (c *FactoryController) factorySlotFree() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.factorySlotFreeLocked()
}

// factorySlotFreeLocked is factorySlotFree with c.mu held. It is the pass's own
// check, made before the journal holds anything: a step that has no slot stays
// prepared and unjournalled, so the pass never waits for one and a drain's
// admission is never taken for a step that is only waiting (factory
// reliability finding 2).
func (c *FactoryController) factorySlotFreeLocked() bool {
	seam, ok := c.effects.(factorySlots)
	if !ok {
		return true
	}
	pending := len(c.pendingSlots)
	if counter, ok := c.effects.(factorySlotCounter); ok {
		return counter.slotsAvailable() > pending
	}
	return seam.slotFree() && pending == 0
}

// releasePendingSlot forgets an admitted lane effect once it settled (or could
// not start) and wakes the controller, so the next pass admits the step it made
// room for immediately.
func (c *FactoryController) releasePendingSlot(id string) {
	c.mu.Lock()
	delete(c.pendingSlots, id)
	c.mu.Unlock()
	c.Wake()
}

// reserveDispatch takes the reservation one effect holds from before the journal
// turns it from prepared into dispatched.
//
// A refusal is the drain's answer, not this tick's failure: the effect stays
// prepared, the item stays queued, and the first tick after admission reopens
// dispatches it. Nothing is written, so the journal never records a dispatch that
// did not start.
func (c *FactoryController) reserveDispatch(item FactoryItem, e FactoryEffect, what string) (func(), error) {
	// One consultation, at the only point an effect becomes dispatched. A
	// refusal leaves the effect prepared and writes nothing, so the journal
	// never records a dispatch that did not start — the same shape a drain
	// leaves behind.
	if c.factoryPause() != nil {
		return nil, errFactoryPaused
	}
	seam := c.drain()
	if seam == nil {
		return func() {}, nil
	}
	var res *drainReservation
	var err error
	switch what {
	case "continuation":
		res, err = seam.admitContinuation(item, e)
	default:
		res, err = seam.admitDispatch(item, e)
	}
	if err != nil {
		return nil, err
	}
	return func() { seam.releaseDispatch(res) }, nil
}

func (c *FactoryController) dispatch(ctx context.Context, i FactoryItem, e FactoryEffect) error {
	return c.dispatchAdmitted(ctx, i, e, false)
}

// dispatchAdmitted is dispatch with the admission order of the concurrent
// schedule around the part that must stay in the order of the sequential pass
// (spec D2): with laneCheck, the lane gate is admission too.
//
// Admission waits for the item's ticket before the slot check, spans the lane
// gate, the pool route selection, the drain reservation and the journal append
// that turns the effect from prepared into dispatched, and the ticket is
// released right after that append, before the prompt is sent: the slow parts
// before admission overlap, while the order items get slots, lanes and routes
// in is exactly the sequential order.
func (c *FactoryController) dispatchAdmitted(ctx context.Context, i FactoryItem, e FactoryEffect, laneCheck bool) error {
	adm, ticket, ordered := admissionFrom(ctx)
	if ordered {
		// A ticket a lower item held past factoryAdmissionWait is skipped
		// here, which is logged, and this item may still dispatch from a
		// later position, exactly as the sequential pass would once the
		// slow item's step was done.
		adm.wait(ctx, ticket, factoryAdmissionWait)
	}
	released := false
	releaseTicket := func() {
		// Every return path releases the ticket exactly once: an item that
		// reached admission holds the items behind it only until its
		// reservation is taken or it gives up its step.
		if ordered && !released {
			released = true
			adm.release(ticket)
		}
	}
	defer releaseTicket()
	if laneCheck && factoryLaneEffects[e.Kind] && (!c.factoryLaneFree(i.ID) || c.factoryNotAlongsideLaneHeld(i.ID) != "") {
		return nil
	}
	hostID := factoryEffectHost(i, e)
	if _, unreachable := c.hostUnreachable(hostID); unreachable {
		// No effect is sent to an unreachable host: the item keeps its
		// placement and waits (multi-host factory design H7, decision 1).
		return nil
	}
	if placed := factoryPlacedHost(i); placed != "" && hostID != placed {
		// An effect for an item placed elsewhere is refused on the home's
		// side and never sent (multi-host factory design H7, decision 5).
		return c.refuseEffectElsewhere(i, e, placed, hostID)
	}
	c.mu.Lock()
	if c.closing {
		c.mu.Unlock()
		return nil
	}
	if e.Status != "prepared" {
		c.mu.Unlock()
		return nil
	}
	if factoryLaneEffects[e.Kind] && !c.factorySlotFreeLocked() {
		// No agent slot is free, so there is nothing to dispatch. A pass must
		// never wait for one: it dispatches its effects asynchronously, and
		// the workers it started earlier in this same pass are idle until it
		// sends their prompts, so the slot it waits for is one nothing
		// releases — the deadlock that stopped the factory on strix and held
		// the daemon's own restart with it (factory reliability finding 2).
		//
		// Nothing is journalled, so the effect stays prepared, holds its lane,
		// and no drain reservation is taken for a step that will not run. The
		// wait is remembered so the item's queue entry can say why it waits,
		// and the first pass after a slot frees dispatches the step. The check
		// is made under c.mu beside the pending slot reservation below, so two
		// spawns cannot both take the last slot.
		c.mu.Unlock()
		c.noteStepWant(i, i, factoryWaitSlot, e.Kind, e.WorkerRole)
		return nil
	}
	// An implementer or reviewer turn of an approved pool takes the first
	// route whose profile has a reservation free and is not temporarily
	// unavailable (factory provider pools design). The selection and the
	// journal write are both under c.mu, and the reservations are derived
	// from the journal's unresolved effects, so two scheduler paths cannot
	// oversubscribe one profile. When no route has room the turn stays
	// prepared and the next pass after a route settles or its wait lifts
	// chooses again.
	var poolRoute *FactoryProviderPoolRoute
	var poolReason string
	if factoryPoolChoosesAt(e) && e.PoolRoute == nil {
		// A pooled turn whose pool holds routes is always selected from, even
		// when none of them is one its worker may run on: an empty candidate
		// list is no room, so the turn waits and is never dispatched unreserved
		// (provider lists L6).
		if routes := factoryDispatchPoolRoutes(i, e); len(routes) > 0 || (e.Kind == "implement" && len(factoryApprovedPoolRoutes(i, "implement")) > 0) {
			route, reason, ok := c.choosePoolRoute(i, e.Kind, routes)
			if !ok {
				// A live implementer whose agent has no room, while another
				// route has, hands its round to a new worker rather than wait
				// (provider lists L7). When the park cannot be prepared the turn
				// waits as it always did.
				if seat, onSeat := factoryWorkerSeat(i, e.Worker); e.Kind == "implement" && onSeat && c.implementerMustMove(i) {
					if c.parkForAgentMove(i, e, seat) {
						c.mu.Unlock()
						return nil
					}
				}
				c.mu.Unlock()
				c.notePoolWant(i, e.Kind, e.WorkerRole)
				return nil
			}
			poolRoute = &route
			poolReason = reason
			if e.Kind == "spawn" {
				// A spawn on a pool route replaces the worker whose provider
				// limit stopped the item, so the item no longer waits on that
				// provider (provider lists L7).
				factoryLocked(&c.obsMu, func() { delete(c.obs.providerItems, i.ID) })
			}
		}
	}
	// Reserve before prepared → dispatched. A drain that is installing or draining
	// refuses here, and the effect is left exactly as the journal has it.
	release, err := c.reserveDispatch(i, e, "dispatch")
	if err != nil {
		c.mu.Unlock()
		return nil
	}
	dispatched, err := c.internalUpdate(i, "dispatch", func(dst *FactoryItem) error {
		last := &dst.Effects[len(dst.Effects)-1]
		last.Status = "dispatched"
		// The selected route rides the same append that dispatches the turn,
		// so a restart asks the agent for the turn on the route it was
		// admitted on, and the reservation it holds is the route's.
		if poolRoute != nil && last.PoolRoute == nil {
			route := *poolRoute
			last.PoolRoute = &route
			last.PoolReason = poolReason
		}
		// The process generation that sent this effect, so a later boot can
		// prove a restart, and not the step itself, left it in flight (design
		// D1). It is recorded once, when the effect is first sent: a
		// re-dispatch of the same effect is still the same turn's dispatch.
		if last.BootID == "" {
			last.BootID = c.bootID()
		}
		// A profile pre-publish check records its intent in the same append that
		// dispatches the push effect, before the check can start, so recovery
		// always has the request that preceded it. A legacy command writes none.
		if ev := factoryPrePublishIntentEvent(*dst, e, c.now()); ev != nil {
			dst.History = append(dst.History, *ev)
		}
		// An acceptance criterion evaluation records its intent in the same
		// append that dispatches the effect, before the verifier can start, so
		// recovery always meets the request before its outcome (design D4).
		if ev := factoryCriterionIntentEvent(*dst, e, c.now()); ev != nil {
			dst.History = append(dst.History, *ev)
		}
		return nil
	})
	if err != nil {
		c.mu.Unlock()
		release()
		return err
	}
	if factoryLaneEffects[e.Kind] {
		// The slot is claimed in the same critical section that journalled the
		// dispatch, so the next spawn in this pass cannot take the slot this
		// one took. It is released once the effect settles, or when it could
		// not start at all.
		c.pendingSlots[e.ID] = struct{}{}
	}
	// The dispatch is counted as running work from the moment the journal holds
	// it dispatched, not from the moment its goroutine starts: Quiesce waits on
	// c.active before it reads the journal for its shutdown pass, so a dispatch
	// caught between the append and the prompt settles its own outcome before
	// Quiesce can look (design D2).
	c.active.Add(1)
	c.mu.Unlock()
	// The reservation is taken and the append is durable, so the item behind
	// this one may take its own: the ticket is released before the prompt is
	// sent, so a slow send (a worker that takes a moment to accept a prompt)
	// never holds the items behind it back from admission.
	releaseTicket()
	if n := len(dispatched.Effects); n > 0 && dispatched.Effects[n-1].ID == e.ID {
		// The effect as the journal holds it now: the append that dispatched
		// the turn also recorded the route it was admitted on, and the turn
		// must run on that route rather than the prepared one handed in.
		e = dispatched.Effects[n-1]
	}
	if c.beforeExecute != nil {
		c.beforeExecute()
	}
	c.mu.Lock()
	if c.closing {
		// The controller closed between the append that dispatched the step and
		// the turn that would send its prompt: nothing started, so the step goes
		// back to prepared rather than staying dispatched for Quiesce to stamp
		// uncertain (design D2).
		settleErr := c.settleBeforeStartLocked(dispatched.ID, e, fmt.Errorf("%w: the controller closed before the prompt was sent", ErrFactoryNotStarted))
		c.mu.Unlock()
		if factoryLaneEffects[e.Kind] {
			c.releasePendingSlot(e.ID)
		}
		release()
		c.active.Done()
		c.logItemError(dispatched.ID, settleErr)
		return nil
	}
	// A turn's host work and a profile pre-publish push already ran off the
	// scheduler pass before the async dispatch: a single-dispatch unit test
	// read them in flight, and it still does. Every other effect was
	// synchronous, so a test's direct dispatch waits for it to settle and
	// hands back the error, as dispatch did before. Production never enables
	// the seam, so dispatch stays non-blocking for every kind.
	wasAsync := e.Kind == "implement" || e.Kind == "describe" || e.Kind == "review" || e.Kind == "verify_criteria" ||
		(factoryPrePushPush(e.Kind) && factoryPrePublishProfileSelected(dispatched))
	var done chan error
	if c.tickWait && !wasAsync {
		done = make(chan error, 1)
	}
	execCtx, cancel := context.WithCancel(ctx)
	c.execCancels[e.ID] = cancel
	go func() {
		defer c.active.Done()
		if factoryLaneEffects[e.Kind] {
			// The pending slot is released once the effect settled, or when
			// it could not start at all.
			defer c.releasePendingSlot(e.ID)
		}
		defer func() { c.mu.Lock(); delete(c.execCancels, e.ID); c.mu.Unlock(); cancel() }()
		// The outcome is the journal's before the reservation is handed back: a
		// drain waits for the effect's durable record, not for its goroutine.
		defer release()
		if c.afterAdmission != nil {
			c.afterAdmission(execCtx)
		}
		if execCtx.Err() != nil {
			// The step was cancelled after its dispatch was journalled and before
			// its prompt was sent: no turn exists, so put it back to prepared
			// instead of leaving it for Quiesce to call uncertain (design D2).
			c.mu.Lock()
			settleErr := c.settleBeforeStartLocked(dispatched.ID, e, fmt.Errorf("%w: %v", ErrFactoryNotStarted, execCtx.Err()))
			c.mu.Unlock()
			c.logItemError(dispatched.ID, settleErr)
			if done != nil {
				done <- settleErr
			}
			return
		}
		err := c.finishDispatch(execCtx, dispatched, e)
		if done != nil {
			done <- err
		}
	}()
	c.mu.Unlock()
	if done != nil {
		return <-done
	}
	// Every effect is dispatched asynchronously and durable: the pass goes on so
	// eligible unrelated items keep progressing while slow checkout, park and
	// forge work runs. The goroutine wakes the controller when the effect
	// settles (factory async dispatch design).
	return nil
}

// advanceDelegated runs the one continuation a settled delegated turn takes.
// The journal is written first and the prompt last: prepared says a
// continuation exists, dispatched says it was sent, and only then does the
// second turn run. A crash before the second write leaves a continuation the
// recovery path may dispatch; a crash after it leaves one it refuses to send
// twice.
func (c *FactoryController) advanceDelegated(ctx context.Context, items []FactoryItem) (bool, error) {
	dispatched := false
	for _, item := range items {
		if !factoryOwnsState(item.State) {
			continue
		}
		e, ok := factoryDelegatedEffect(item)
		if !ok {
			continue
		}
		if item.State == "stopping" {
			// A delegated turn from an earlier boot whose worker's runtime is
			// gone or whose turn is idle cannot still have children running:
			// its stop settles them as abandoned by that restart.
			if e.BootID != "" && e.BootID != c.bootID() {
				if obs, oerr := c.effects.Observe(ctx, item); oerr == nil {
					worker := factoryDelegatedWorker(item, e)
					if factoryWorkerGone(obs, worker.AgentID) || (obs.RuntimeKnown && obs.TurnIdle) {
						if _, err := c.settleStoppedDelegated(item, e); err != nil {
							if errors.Is(err, ErrFactoryConflict) {
								continue
							}
							if ctx.Err() != nil {
								return dispatched, ctx.Err()
							}
							c.logItemError(item.ID, err)
						}
						continue
					}
				}
			}
			// A stop owns this turn's children: cancel them here and let the
			// stop path above confirm their terminal outcomes.
			settled, serr := c.delegatedSettled(ctx, item, e)
			if serr != nil {
				// Children whose state cannot be read are not settled work, and
				// the read is retried next pass.
				if ctx.Err() != nil {
					return dispatched, ctx.Err()
				}
				c.logItemError(item.ID, serr)
			}
			if !settled {
				if cerr := c.cancelDelegatedChildren(ctx, item); cerr != nil {
					// A cancellation the destination did not acknowledge is this
					// item's own trouble. It is journalled against the item and
					// the items beside it are still scheduled: an abort here would
					// let one stopping turn starve the whole factory.
					if _, uerr := c.internalUpdate(item, "stop_cancel_children", func(dst *FactoryItem) error {
						c.journalStopCancelChildren(dst, e.ID, cerr.Error())
						return nil
					}); uerr != nil && !errors.Is(uerr, ErrFactoryConflict) {
						if ctx.Err() != nil {
							return dispatched, ctx.Err()
						}
						c.logItemError(item.ID, uerr)
					}
					continue
				}
				continue
			}
			// Every child the turn launched is proven terminal, so the turn has
			// nothing left running to wait for. The effect is settled as a stop
			// and the scheduler's stopping path below parks the workers and
			// stops the item; while it stays in flight that path is never
			// reached.
			if _, err := c.settleStoppedDelegated(item, e); err != nil {
				if errors.Is(err, ErrFactoryConflict) {
					continue
				}
				if ctx.Err() != nil {
					return dispatched, ctx.Err()
				}
				c.logItemError(item.ID, err)
			}
			continue
		}
		switch e.Delegated.State {
		case factoryDelegatedAbandoned:
			// A continuation an attestation settled is terminal: nothing of
			// it is sent or continued.
			continue
		case factoryDelegatedWaiting:
			settled, err := c.delegatedSettled(ctx, item, e)
			if err != nil || !settled {
				continue
			}
			prepared, preparedEffect, err := c.prepareContinuation(item, e)
			if errors.Is(err, ErrFactoryConflict) {
				continue
			}
			if err != nil {
				return dispatched, err
			}
			started, err := c.startContinuation(ctx, prepared, preparedEffect)
			if err != nil {
				return dispatched, err
			}
			// Only a continuation this pass dispatched is reported: the item it
			// belongs to is spent, and every other item is still visited.
			dispatched = dispatched || started
		case factoryDelegatedPrepared:
			if _, _, waiting := c.providerWait(item); waiting {
				// The continuation's provider is paused; it is sent when the
				// pause lifts.
				continue
			}
			if _, held := c.providerHeld(item, e.Kind, e.WorkerRole); held {
				// The continuation spends a turn on a provider whose plan is too
				// full to start one; it is sent when the window resets or a
				// reading drops below the threshold (plan 4 decision 2).
				continue
			}
			started, err := c.startContinuation(ctx, item, e)
			if err != nil {
				return dispatched, err
			}
			dispatched = dispatched || started
		}
	}
	return dispatched, nil
}

// prepareContinuation journals a continuation identity as prepared, bound to
// the effect, the worker session and the parent turn it continues. A second
// continuation for one iteration is a conflict, never a second prompt.
//
// A turn that went back to waiting with its identity intact was dispatched but
// never reached the prompt: Continue re-reads the child projection before it
// sends anything and returns the turn to waiting when it cannot prove the
// children settled. That identity resumes here rather than a second one being
// minted — factoryContinuationID hashes the identity it derives from, so a
// fresh derivation is only correct when the turn carries none, and minting one
// from a turn that already has an ID would leave it waiting on an identity
// nothing re-dispatches.
func (c *FactoryController) prepareContinuation(item FactoryItem, e FactoryEffect) (FactoryItem, FactoryEffect, error) {
	resume := e.Delegated != nil && e.Delegated.ContinuationID != ""
	continuationID := ""
	if resume {
		continuationID = e.Delegated.ContinuationID
	} else {
		continuationID = factoryContinuationID(e)
	}
	if continuationID == "" {
		return item, e, ErrFactoryConflict
	}
	prepared, err := c.internalUpdate(item, "continuation_prepared", func(dst *FactoryItem) error {
		last := &dst.Effects[len(dst.Effects)-1]
		if last.ID != e.ID || last.Delegated == nil || last.Delegated.State != factoryDelegatedWaiting {
			return ErrFactoryConflict
		}
		next := *last.Delegated
		if resume {
			if next.ContinuationID != continuationID {
				return ErrFactoryConflict
			}
		} else if next.ContinuationID != "" {
			return ErrFactoryConflict
		}
		next.ContinuationID = continuationID
		next.State = factoryDelegatedPrepared
		last.Delegated = &next
		dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "continuation_prepared", EffectID: e.ID, Message: continuationID})
		return nil
	})
	if err != nil {
		return item, e, err
	}
	last := prepared.Effects[len(prepared.Effects)-1]
	return prepared, last, nil
}

// startContinuation journals the prepared continuation as dispatched and only
// then sends the prompt, on the same session the effect was dispatched to.
func (c *FactoryController) startContinuation(ctx context.Context, item FactoryItem, e FactoryEffect) (bool, error) {
	dispatched, err := c.dispatchContinuation(ctx, item, e)
	if errors.Is(err, ErrFactoryConflict) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return dispatched, nil
}

// dispatchPreparedContinuation re-dispatches a continuation the journal already
// holds as prepared: the same write order applies, and no prompt is sent before
// the dispatched record exists.
func (c *FactoryController) dispatchPreparedContinuation(ctx context.Context, item FactoryItem, e FactoryEffect) (FactoryItem, error) {
	_, err := c.dispatchContinuation(ctx, item, e)
	if errors.Is(err, ErrFactoryConflict) {
		return item, nil
	}
	if err != nil {
		return item, err
	}
	return c.store.Get(item.ID)
}

// dispatchContinuation performs the dispatch of one prepared continuation and
// reports whether it started. A continuation for this effect is one operation:
// the write refuses a turn that is no longer prepared exactly as it was.
func (c *FactoryController) dispatchContinuation(ctx context.Context, item FactoryItem, e FactoryEffect) (bool, error) {
	d := e.Delegated
	if d == nil || d.ContinuationID == "" {
		return false, ErrFactoryConflict
	}
	c.mu.Lock()
	if c.closing {
		c.mu.Unlock()
		return false, nil
	}
	dispatchID := fmt.Sprintf("%s@%s", e.ID, d.ContinuationID)
	// Reserve before the continuation is dispatched. It crosses from the live turn
	// to the worker that will run it, so the coordinator's transfer rule marks that
	// worker waiting in the same step — a child that reported itself settled a
	// moment ago is not counted as settled while the prompt is in flight.
	release, gateErr := c.reserveDispatch(item, e, "continuation")
	if gateErr != nil {
		c.mu.Unlock()
		return false, nil
	}
	dispatched, err := c.internalUpdate(item, "continuation_dispatch", func(dst *FactoryItem) error {
		last := &dst.Effects[len(dst.Effects)-1]
		if last.ID != e.ID || last.Delegated == nil || last.Delegated.ContinuationID != d.ContinuationID || last.Delegated.State != factoryDelegatedPrepared {
			return ErrFactoryConflict
		}
		next := *last.Delegated
		next.State = factoryDelegatedDispatched
		last.Delegated = &next
		// The boot that sent this continuation, recorded once: the proof that a
		// restart, not the step, left it in flight reads this (design D1).
		if last.BootID == "" {
			last.BootID = c.bootID()
		}
		dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "continuation_dispatched", EffectID: e.ID, Message: d.ContinuationID})
		return nil
	})
	if err == nil {
		// Counted as running work from the moment the journal holds the
		// continuation dispatched, so Quiesce's active.Wait orders this
		// dispatch's own settlement before its journal pass (design D2).
		c.active.Add(1)
	}
	c.mu.Unlock()
	if err != nil {
		release()
		return false, err
	}
	if c.beforeExecute != nil {
		c.beforeExecute()
	}
	c.mu.Lock()
	if c.closing {
		// Nothing was sent: the continuation goes back to a prepared
		// continuation rather than staying dispatched for Quiesce to call
		// uncertain (design D2).
		settleErr := c.settleBeforeStartLocked(dispatched.ID, e, fmt.Errorf("%w: the controller closed before the prompt was sent", ErrFactoryNotStarted))
		c.mu.Unlock()
		release()
		c.active.Done()
		c.logItemError(dispatched.ID, settleErr)
		return false, nil
	}
	execCtx, cancel := context.WithCancel(ctx)
	c.execCancels[dispatchID] = cancel
	go func() {
		defer c.active.Done()
		defer func() { c.mu.Lock(); delete(c.execCancels, dispatchID); c.mu.Unlock(); cancel() }()
		defer release()
		if c.afterAdmission != nil {
			c.afterAdmission(execCtx)
		}
		if execCtx.Err() != nil {
			// Cancelled between the continuation's dispatch and its prompt:
			// nothing started, so it goes back to a prepared continuation
			// instead of being made uncertain by Quiesce (design D2).
			c.mu.Lock()
			settleErr := c.settleBeforeStartLocked(dispatched.ID, e, fmt.Errorf("%w: %v", ErrFactoryNotStarted, execCtx.Err()))
			c.mu.Unlock()
			c.logItemError(dispatched.ID, settleErr)
			return
		}
		_ = c.finishContinuation(execCtx, dispatched, e)
	}()
	c.mu.Unlock()
	return true, nil
}

// delegatedSettled asks the worker session's own projection whether every child
// the turn waited on is terminal. An unread projection is unknown work, never a
// settled empty set.
func (c *FactoryController) delegatedSettled(ctx context.Context, item FactoryItem, e FactoryEffect) (bool, error) {
	if e.Delegated == nil {
		return true, nil
	}
	observer, ok := c.effects.(interface {
		ObserveChildren(context.Context, FactoryItem, FactoryDelegatedTurn) (FactoryChildSession, error)
	})
	if !ok {
		return false, fmt.Errorf("%w: child observation unsupported", ErrFactoryUncertain)
	}
	projection, err := observer.ObserveChildren(ctx, item, *e.Delegated)
	if err != nil {
		return false, err
	}
	return factoryDelegatedSettled(*e.Delegated, FactoryObservation{Children: []FactoryChildSession{projection}}), nil
}

// delegatedChildrenSettled reports whether the children a turn launched are
// proven terminal. An item with no delegated turn has none to settle, which is
// the ordinary item whose stop needs no child evidence.
func (c *FactoryController) delegatedChildrenSettled(ctx context.Context, item FactoryItem) (bool, error) {
	e, ok := factoryDelegatedEffect(item)
	if !ok || len(e.Delegated.ChildIDs) == 0 {
		return true, nil
	}
	return c.delegatedSettled(ctx, item, e)
}

// cancelDelegatedChildren stops the children the turn owns through the existing
// session/subagent_cancel control. It is the request, not the outcome: the stop
// is confirmed only by the observation that each child finished.
func (c *FactoryController) cancelDelegatedChildren(ctx context.Context, item FactoryItem) error {
	e, ok := factoryDelegatedEffect(item)
	if !ok || len(e.Delegated.ChildIDs) == 0 {
		return nil
	}
	canceler, ok := c.effects.(interface {
		CancelChildren(context.Context, FactoryItem) error
	})
	if !ok {
		return fmt.Errorf("%w: child cancellation unsupported", ErrFactoryUncertain)
	}
	return canceler.CancelChildren(ctx, item)
}

// settleStoppedDelegated records a stopped turn's delegated effect as settled
// once every child it launched is proven terminal. The outcome is unconfirmed —
// the turn was cancelled, so no report is owed — and the record is what takes the
// effect out of flight, which is what lets the scheduler's stopping path park the
// workers and stop the item.
//
// Without it a stopping item whose turn handed back delegated work never
// settles: the effect stays dispatched, factoryEffectInFlight keeps the item out
// of the scheduler, and the item waits for a restart forever.
func (c *FactoryController) settleStoppedDelegated(item FactoryItem, e FactoryEffect) (FactoryItem, error) {
	return c.internalUpdate(item, "stop_settled_delegated", func(dst *FactoryItem) error {
		last := &dst.Effects[len(dst.Effects)-1]
		if last.ID != e.ID || last.Delegated == nil {
			return ErrFactoryConflict
		}
		if last.Status != "dispatched" && last.Status != "uncertain" {
			return ErrFactoryConflict
		}
		last.Status = "completed"
		msg := "stopped after the turn's child work was observed terminal"
		note := "every child the turn launched is terminal; the turn's own prompt outcome is unknown"
		if e.BootID != "" && e.BootID != c.bootID() {
			// The turn belongs to an earlier boot: the stop settled children
			// that bootstrap could never report terminal, so the outcome says
			// a restart abandoned them.
			msg = "children abandoned by a restart (boot " + e.BootID + ")"
			note = "the restart abandoned every child the turn launched; the turn's own prompt outcome is unknown"
		}
		last.Outcome = &FactoryOutcome{
			EffectID:  e.ID,
			Error:     msg,
			Confirmed: false,
		}
		dst.Decision = nil
		dst.State = "stopping"
		dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "stop_observed_idle", EffectID: e.ID,
			Message: note})
		return nil
	})
}

// factoryContinuationOutcome binds a finished turn's result to the continuation
// that asked for it: the same worker and session, the same candidate, and the
// fresh continuation identity the prompt named. The earlier final message can
// never satisfy it.
func factoryContinuationOutcome(e FactoryEffect, out FactoryOutcome) bool {
	d := e.Delegated
	if d == nil || d.ContinuationID == "" || out.Continuation != d.ContinuationID {
		return false
	}
	if !out.Confirmed || out.EffectID != e.ID || out.Report == nil || out.Report.OperationID != e.ID {
		return false
	}
	if e.Worker == nil || out.Worker == nil || out.Worker.AgentID != d.WorkerID || out.Worker.SessionID != d.SessionID || out.Worker.Role != e.Worker.Role {
		return false
	}
	if r := out.Report; r != nil {
		if e.ExpectedBase != "" && r.BaseSHA != "" && r.BaseSHA != e.ExpectedBase {
			return false
		}
		if e.ExpectedHead != "" && r.HeadSHA != "" && r.HeadSHA != e.ExpectedHead {
			return false
		}
	}
	if e.Kind == "review" && e.ExpectedHead != "" && out.HeadSHA != "" && out.HeadSHA != e.ExpectedHead {
		return false
	}
	return true
}

func (c *FactoryController) finishDispatch(ctx context.Context, dispatched FactoryItem, e FactoryEffect) error {
	return c.finishEffect(ctx, dispatched, e, func(ctx context.Context, item FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
		if f, ok := c.effects.(*factoryEffects); ok && e.Kind == "publish" {
			return f.executePublish(ctx, item, e, func(p FactoryPublishPreparation) error {
				return c.recordPublishPreparation(item.ID, e.ID, p)
			})
		}
		return c.effects.Execute(ctx, item, e)
	})
}

func (c *FactoryController) recordPublishPreparation(itemID, effectID string, p FactoryPublishPreparation) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closing {
		return ErrFactoryConflict
	}
	item, err := c.store.Get(itemID)
	if err != nil {
		return err
	}
	last := factoryLastEffect(item)
	if item.State == "stopping" || last == nil || last.ID != effectID || last.Status != "dispatched" || last.PublishPreparation != nil {
		return ErrFactoryConflict
	}
	_, err = c.internalUpdate(item, "publish_prepared", func(dst *FactoryItem) error {
		dst.Effects[len(dst.Effects)-1].PublishPreparation = &p
		message := "Verified the detached implementation and prepared the delivery branch for publication"
		if p.Candidate != p.Target {
			message = "Integrated the recorded seed and the detached implementation for publication"
		}
		dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "publish_recovery_prepared", EffectID: effectID, Message: message})
		return nil
	})
	return err
}

// finishContinuation finishes the second turn a delegated effect takes. It runs
// through the continuation seam, never FactoryEffects.Execute: a continuation is
// another turn of one effect, not a new effect.
func (c *FactoryController) finishContinuation(ctx context.Context, dispatched FactoryItem, e FactoryEffect) error {
	return c.finishEffect(ctx, dispatched, e, func(ctx context.Context, item FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
		seams, ok := c.continuationSeams()
		if !ok {
			return FactoryOutcome{EffectID: e.ID}, fmt.Errorf("%w: continuation unsupported", ErrFactoryRefused)
		}
		return seams.Continue(ctx, item, e)
	})
}

// factoryWorktreeCheckpointer is the part of an effects adapter that
// checkpoints a stalled worker's uncommitted worktree changes to a WIP ref. An
// adapter that offers none checkpoints nothing.
type factoryWorktreeCheckpointer interface {
	CheckpointWorkerWorktree(context.Context, FactoryItem, FactoryWorker, FactoryEffect) (string, error)
}

// factoryWorkerTmpSweeper is the part of an effects adapter that reclaims
// worker temp space when a worker turn failed because a filesystem was full. An
// adapter that offers none sweeps nothing.
type factoryWorkerTmpSweeper interface {
	SweepWorkerTmpFor(agentID string)
}

func (c *FactoryController) finishEffect(ctx context.Context, dispatched FactoryItem, e FactoryEffect, execute func(context.Context, FactoryItem, FactoryEffect) (FactoryOutcome, error)) error {
	out, runErr := execute(ctx, dispatched, e)
	if len(out.StackConflict) > 0 && dispatched.Stack != nil {
		// The needs cannot share a base: the reason names each one by its
		// title, which only the journal holds, so it is written here.
		out.Error = factoryStackConflictReason(c.factoryNeedView(), *dispatched.Stack, out.StackConflict)
	}
	stallCause, stalled := factoryStreamStalled(runErr)
	if cause, full := factoryDiskFull(runErr); full {
		// A worker turn that failed because a filesystem was full is not a
		// failure the model can answer: the space its next attempt needs is
		// reclaimed first — the sweep, and the failed attempt's own root — and
		// the same step is re-dispatched within the stall budget
		// (factory-worker-tmp, R4). The disk-full wording wins over a
		// transport-stall marker in the same result: a synthesis refusal
		// wraps the worker's own turn error, which can name both, and the
		// space is what a person would otherwise have to reclaim by hand.
		workerAgentID := ""
		if e.Worker != nil {
			workerAgentID = e.Worker.AgentID
		}
		if sweeper, ok := c.effects.(factoryWorkerTmpSweeper); ok {
			sweeper.SweepWorkerTmpFor(workerAgentID)
		}
		stallCause, stalled = factoryDiskFullCause+cause, true
	}
	checkpoint := ""
	if stalled && e.Worker != nil && e.Kind == "implement" {
		// The stalled implementer turn's uncommitted worktree is checkpointed
		// to a WIP ref before the retry is journalled, so the work is
		// preserved if the retry stalls again or the item is discarded. A
		// review or describe turn is not checkpointed: it must not move the
		// head, so its writes are never committed to a WIP ref.
		if cp, ok := c.effects.(factoryWorktreeCheckpointer); ok {
			if head, cerr := cp.CheckpointWorkerWorktree(ctx, dispatched, *e.Worker, e); cerr == nil {
				checkpoint = head
			}
		}
	}
	if exited, ok := factoryWorkerExited(runErr); ok && exited.TurnID != "" && (e.Kind == "implement" || e.Kind == "describe" || e.Kind == "review") {
		// The request that carried the prompt was lost because the worker's
		// child process exited, and the restored session shows the turn that
		// request started: it is collected the way a restarted daemon collects
		// one, from the recovery pass that runs next. The step stays
		// dispatched and no decision is raised (factory worker exit, R2).
		c.Wake()
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.Wake()
	// A step cancelled before its prompt was sent is settled even while the
	// controller is closing: Quiesce waits for running steps before it reads
	// the journal, so this write lands first and the step is not made
	// uncertain.
	if c.closing && !errors.Is(runErr, ErrFactoryNotStarted) {
		return nil
	}
	latest, getErr := c.store.Get(dispatched.ID)
	if getErr != nil {
		return getErr
	}
	if len(latest.Effects) == 0 || latest.Effects[len(latest.Effects)-1].ID != e.ID || latest.Effects[len(latest.Effects)-1].Status != "dispatched" {
		// The effect is no longer the one in flight: another writer settled it,
		// raised its outcome or handed it back while this run was going. What
		// happens next is already the journal's — a completed effect advances,
		// an uncertain one is reconciled, a prepared one is dispatched — so
		// there is nothing to settle here. Returning cleanly is what lets the
		// scheduler carry on from the record the winner left, which is the
		// common case: a conflict means the record moved under us.
		return nil
	}
	dispatched = latest
	// The binding is against the turn the journal holds, not the one this
	// goroutine was started with: a restart may have reconciled it.
	e.Delegated = latest.Effects[len(latest.Effects)-1].Delegated
	if runErr != nil {
		if factoryParkWaits(e, runErr, c.now()) {
			return c.requeuePark(dispatched, e)
		}
		if errors.Is(runErr, ErrFactoryUnreachable) {
			hostID := factoryEffectHost(dispatched, e)
			if c.factoryHostPeer(hostID) {
				// Nothing reached the host: the host is unreachable, its items
				// wait, and the effect stays prepared (multi-host factory
				// design H7, decision 1).
				c.noteHostUnreachable(hostID, c.now())
				return c.settleUnreachableEffect(dispatched, e)
			}
		}
		if errors.Is(runErr, ErrFactoryUncertain) {
			hostID := factoryEffectHost(dispatched, e)
			if c.factoryHostPeer(hostID) {
				// The host's answer was lost: the effect stays uncertain and
				// is reconciled from the host's receipt when it answers again
				// (multi-host factory design H7, decision 2).
				_, _ = c.internalUpdate(dispatched, "host_uncertain", func(dst *FactoryItem) error {
					if len(dst.Effects) == 0 {
						return ErrFactoryConflict
					}
					last := &dst.Effects[len(dst.Effects)-1]
					if last.ID != e.ID {
						return ErrFactoryConflict
					}
					last.Status = "uncertain"
					dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "host_uncertain", EffectID: e.ID,
						Message: "host " + hostID + " did not answer; the effect is reconciled from its receipt when it answers again"})
					return nil
				})
				return nil
			}
		}
		if factoryTransientReportFailure(runErr) && (e.Kind == "implement" || e.Kind == "describe" || e.Kind == "review") {
			// The turn finished and its report could not be read for a
			// transient reason: the work is committed in the checkout, so the
			// report is the factory's to ask for again rather than a person's
			// to clear. The retry is the existing one — the worker is parked
			// and the derivation resumes it into the same step — and it is
			// bounded per step. Only once that budget is spent is the decision
			// raised, and it says how many automatic attempts were made.
			attempts, retried, err := c.retryTransientReport(dispatched, e, runErr)
			if err != nil {
				return err
			}
			if retried {
				return nil
			}
			runErr = fmt.Errorf("%w: the report was retried automatically %d time(s) before this", runErr, attempts)
		}
		if e.Kind == "publish" && errors.Is(runErr, errFactoryPublishRewind) {
			// The publication was refused because the checkout's head stands
			// behind the delivery branch: nothing was pushed, so the outcome
			// is definite rather than uncertain, and the implementer catches
			// its checkout up in the round it is already in. No person
			// decision is raised and no round is spent.
			return c.settlePublishRewind(dispatched, e, runErr)
		}
		if e.Kind == "publish" && errors.Is(runErr, errFactoryPublishRetry) {
			if factoryPublishRetryCount(dispatched, e.ID) < factoryRepeatedFailureLimit-1 && dispatched.State != "stopping" {
				if _, err := c.requeuePublish(dispatched, e, runErr.Error()); err != nil {
					return err
				}
				// Scheduler pass backoff applies while the remote remains at the verified old head.
				return runErr
			}
			runErr = fmt.Errorf("%w: %v", errFactoryPublishHeld, runErr)
		}
		if e.Kind == "publish" && errors.Is(runErr, errFactoryPublishHeld) {
			_, err := c.holdPublish(dispatched, e, runErr)
			return err
		}
		if errors.Is(runErr, ErrFactoryConflict) {
			// A conflict is the journal moving on, not an outcome nobody can
			// read: the item moved, or a concurrent writer won the write this
			// effect was about to make. Nothing about the work is unknown, so
			// it is neither an uncertain effect nor a question for a person —
			// that reading is what told people the factory had lost a worker
			// when a race had merely been lost.
			//
			// It is not enough to hand the conflict back: nothing re-advances a
			// dispatched effect (dispatch sends only a prepared one, the
			// scheduler skips an item whose effect is in flight, and
			// advanceDelegated resumes only a prepared continuation), so the
			// effect would sit dispatched with nothing running and no journal
			// entry until a restart, where recovery would raise the very
			// decision this conflict may not raise. The effect is put back in
			// the state the scheduler dispatches from and the retry is
			// journalled, so the item keeps running and a person can see why.
			return c.settleConflictRetry(dispatched, e, runErr)
		}
		if errors.Is(runErr, ErrFactoryNoSlot) {
			// Every agent slot was taken by the time the claim was made, though
			// the pass's own check saw one free. Nothing started, so the effect
			// goes back to the step the scheduler dispatches from — prepared,
			// never uncertain, no decision raised — and the next pass after a
			// slot frees sends it (factory reliability finding 2).
			return c.settleSlotWait(dispatched, e, runErr)
		}
		if errors.Is(runErr, ErrFactoryNotStarted) {
			// The worker's process refused the turn before admitting it: nothing
			// started, so there is no outcome to be unsure of and nothing for a
			// person to decide.
			return c.settleNotStarted(dispatched, e, runErr)
		}
		if errors.Is(runErr, ErrFactoryYielded) {
			// The operator asked this running turn to pause and it ended at the
			// boundary it was held at. Nothing is unknown, so nothing is
			// completed and nothing is failed: the step is recorded as yielded,
			// the worker is parked, and the same step resumes on the new build
			// in the same round (R5 decision 4).
			return c.settleYielded(dispatched, e)
		}
		if capacity := factoryProviderCapacityOf(runErr, c.factoryHostProviderBudgets()); capacity != nil && (e.Kind == "implement" || e.Kind == "describe" || e.Kind == "review") {
			// The worker's model provider profile refused the turn with a
			// capacity code the operator configured. The route is temporarily
			// unavailable, not the provider paused: the turn is sent again,
			// on overflow when it did nothing (factory_provider_pool_schedule.go).
			return c.settleProviderCapacity(dispatched, e, capacity)
		}
		if limited := factoryResolveProviderLimit(factoryProviderLimitOf(runErr), dispatched); limited != nil && (e.Kind == "implement" || e.Kind == "describe" || e.Kind == "review") {
			// The worker's model provider refused the turn with a rate, usage
			// or quota limit. The turn ended, so its outcome is not uncertain,
			// and every item on that provider would stop the same way: the
			// provider is paused, not the item (factory_provider_limits.go).
			return c.settleProviderLimited(dispatched, e, limited)
		}
		if lost, ok := factoryWorkerRestarted(runErr); ok {
			// The item's own worker lost its runtime to a daemon restart and its
			// saved session is intact: the step never started, so the worker is
			// parked and resumed rather than the step failed for a person.
			if e.Worker != nil && lost.AgentID == e.Worker.AgentID && e.Delegated == nil && (e.Kind == "implement" || e.Kind == "describe" || e.Kind == "review") {
				if err := c.settleRestartedWorker(dispatched, e); err == nil || !errors.Is(err, ErrFactoryConflict) {
					return err
				}
			}
			runErr = fmt.Errorf("%w: %v", ErrFactoryRefused, runErr)
		}
		if exited, ok := factoryWorkerExited(runErr); ok && exited.TurnID == "" && (e.Kind == "implement" || e.Kind == "describe" || e.Kind == "review") {
			// The request that carried the prompt failed because the worker's
			// child process exited, and the restored session proved the prompt
			// never ran: the same step is re-dispatched within the bounded
			// stall budget, charging no repair round and raising no decision
			// (factory worker exit, R2).
			return c.settleStreamStalled(dispatched, e, factoryWorkerExitCause, checkpoint)
		}
		if stallCause != "" {
			// The turn's model provider cut its stream off: the same step is
			// re-dispatched within a bounded, journalled retry budget rather
			// than confirmed a worker failure for a transport stall.
			return c.settleStreamStalled(dispatched, e, stallCause, checkpoint)
		}
		out.Error = runErr.Error()
		out.EffectID = e.ID
		var checkoutChanged *factoryReviewCheckoutChangedError
		var staleCheckout *factoryReviewCheckoutStaleError
		var reportUnread *factoryReportUnreadError
		switch {
		case errors.As(runErr, &checkoutChanged):
			out.FailureCode = factoryFailureReviewCheckoutChanged
		case errors.As(runErr, &staleCheckout):
			// The mismatch proved nothing about the reviewer being idle, so
			// the outcome stays unconfirmed and the recovery decision stands:
			// the copy never claims a replacement the bridge cannot promise
			// (factory stop recovery R2, R3).
			out.FailureCode = factoryFailureOutcomeUnconfirmed
		case errors.As(runErr, &reportUnread):
			// The step finished; no approved model could write its report.
			out.FailureCode = factoryFailureReportUnwritable
		}
		if errors.Is(runErr, ErrFactoryInvalidResult) || errors.Is(runErr, ErrFactoryWorkerFailed) {
			out.Confirmed = true
		} else if !errors.Is(runErr, ErrFactoryRefused) {
			_, _ = c.internalUpdate(dispatched, "uncertain", func(dst *FactoryItem) error {
				last := &dst.Effects[len(dst.Effects)-1]
				last.Status = "uncertain"
				last.FailureCode = out.FailureCode
				if last.FailureCode == "" && (last.Kind == "implement" || last.Kind == "describe" || last.Kind == "review") {
					// The step's outcome could not be confirmed: the cause
					// names the step rather than falling back to a catch-all
					// recovery (factory stop recovery R3, R4).
					last.FailureCode = factoryFailureOutcomeUnconfirmed
				}
				factoryDecision(dst, "recovery", runErr.Error(), c.now())
				return nil
			})
			return nil
		}
		out.Confirmed = true
	}
	if out.EffectID == "" {
		out.EffectID = e.ID
	}
	// A turn that launched children it did not prove settled is not finished: the
	// report it wrote is early, so it is never passed to CompleteFactoryEffect.
	// The effect keeps its dispatch and the candidate identity it was dispatched
	// with, and the delegated turn beside it is what a continuation resolves.
	if out.Delegated != nil {
		delegated := *out.Delegated
		previous := ""
		if e.Delegated != nil {
			previous = e.Delegated.ContinuationID
		}
		_, err := c.internalUpdate(dispatched, "delegated", func(dst *FactoryItem) error {
			last := &dst.Effects[len(dst.Effects)-1]
			last.Delegated = &delegated
			message := fmt.Sprintf("waiting on %d child(ren) the turn launched", len(delegated.ChildIDs))
			if previous != "" && delegated.ContinuationID != previous {
				// The continuation that launched them is spent: the new cycle
				// carries a new identity, and this report is not its result. A
				// turn that kept its identity was never sent, so it reports
				// nothing spent.
				message += "; continuation " + previous + " launched new child work"
			}
			dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "delegated_waiting", EffectID: e.ID, Message: message})
			return nil
		})
		return err
	}
	// A continuation's result is accepted only when it names the iteration that
	// asked for it, the same worker and session, and the same candidate. The
	// earlier final message can never stand in for it.
	if d := e.Delegated; d != nil && d.ContinuationID != "" && !factoryContinuationOutcome(e, out) {
		next := *d
		next.State = factoryDelegatedUncertain
		_, err := c.internalUpdate(dispatched, "continuation_rejected", func(dst *FactoryItem) error {
			last := &dst.Effects[len(dst.Effects)-1]
			last.Delegated = &next
			last.Status = "uncertain"
			reason := "continuation report does not name continuation " + d.ContinuationID + " for this worker and candidate"
			dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "continuation_rejected", EffectID: e.ID, Message: reason})
			factoryDecision(dst, "recovery", reason, c.now())
			return nil
		})
		return err
	}
	next, err := completeFactoryEffectWithView(dispatched, e.ID, out, c.now(), c.factoryNeedView())
	if dispatched.State == "stopping" {
		next.State = "stopping"
		next.Decision = nil
	}
	if err != nil {
		_, _ = c.internalUpdate(dispatched, "uncertain", func(dst *FactoryItem) error {
			dst.Effects[len(dst.Effects)-1].Status = "uncertain"
			factoryDecision(dst, "recovery", err.Error(), c.now())
			return nil
		})
		return nil
	}
	factoryClearSettledRecovery(&next, e.ID)
	_, err = c.internalUpdate(dispatched, "complete", func(dst *FactoryItem) error { *dst = next; dst.Version = dispatched.Version; return nil })
	if err == nil {
		c.noteNewPulls(dispatched, next)
		c.Wake()
	}
	return err
}

// settleStreamStalled records a worker turn its model provider's stalled stream
// cut off. Nothing started and nothing about the work is unknown: the same step
// is re-dispatched at the same round and head within a bounded, journalled
// retry budget (factoryStallRetryLimit), charging no repair round and raising
// no decision. When the budget is spent the turn is confirmed a worker failure
// whose reason names the transport cause.
//
// The caller holds c.mu.
func (c *FactoryController) settleStreamStalled(item FactoryItem, e FactoryEffect, cause, checkpoint string) error {
	if factoryHeld(item) {
		return nil
	}
	_, err := c.internalUpdate(item, "stall_retry", func(dst *FactoryItem) error {
		last := &dst.Effects[len(dst.Effects)-1]
		if last.ID != e.ID || last.Status != "dispatched" {
			return ErrFactoryConflict
		}
		// A stall that found nothing to preserve clears an earlier retry's
		// checkpoint: the worktree was clean, so the retry's own commits are
		// already where a later retry continues from, and a stale checkpoint
		// would reset the branch back off them.
		last.Checkpoint = checkpoint
		if last.StallRetries < factoryStallRetryLimit {
			last.StallRetries++
			last.StallCause = cause
			if d := last.Delegated; d != nil && d.State == factoryDelegatedDispatched {
				// A delegated continuation resumes only from prepared: the same
				// transition the other settle paths apply, so the scheduler
				// advances the stalled continuation and it is not stuck in
				// flight.
				next := *d
				next.State = factoryDelegatedPrepared
				last.Delegated = &next
			} else {
				last.Status = "prepared"
			}
			dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "stall_retry", EffectID: e.ID, Message: cause, Auto: true})
			return nil
		}
		// Past the budget the turn is confirmed a worker failure through the
		// normal completion path, so the criterion evidence, the history event
		// and the prefixed reason the status projection reads are the same as
		// any other completed worker effect's.
		reason := cause
		if strings.HasPrefix(cause, factoryDiskFullCause) {
			// The reason a person reads names the full filesystem and how
			// much space is free on it (factory-worker-tmp, R4).
			reason += workerTmpFreeText()
		}
		now := c.now()
		// A step whose stall retries are spent takes the escalation ladder
		// before it becomes a worker failure (factory stop escalation R4a): a
		// guided round, then a fallback route, then the person.
		approvalsBefore := len(dst.Approvals)
		acted, tried, roundErr := factoryEscalateFrom(dst, "exhausted", reason, now)
		if roundErr != nil {
			return roundErr
		}
		if acted {
			if len(dst.Approvals) > approvalsBefore {
				// The fallback rung moved the implementer route: the stalled
				// turn is not re-dispatched on the worker that started under
				// the previous route — that turn would never be governed by
				// the fallback route, and its review would spend the fallback
				// round. The turn is settled as a failed one without a
				// decision, so the next derive sees the moved route and
				// spawns a fresh implementer on the fallback route, which
				// opens the fallback round there.
				last.Status = "completed"
				last.Outcome = &FactoryOutcome{EffectID: last.ID, Error: reason, Confirmed: true}
				dst.Stage = last.Kind
				dst.History = append(dst.History, FactoryEvent{At: now, Kind: "effect_completed", EffectID: last.ID, Message: last.Kind})
				return nil
			}
			// The guided rung granted a round on the route in force: the
			// granted round re-dispatches the step, and the effect is prepared
			// the same way the in-budget stall retry prepares it.
			if d := last.Delegated; d != nil && d.State == factoryDelegatedDispatched {
				next := *d
				next.State = factoryDelegatedPrepared
				last.Delegated = &next
			} else {
				last.Status = "prepared"
			}
			return nil
		}
		if len(tried) > 0 {
			reason += "; already tried: " + strings.Join(tried, ", ")
		}
		next, err := CompleteFactoryEffect(*dst, e.ID, FactoryOutcome{EffectID: e.ID, Error: reason, Confirmed: true}, now)
		if err != nil {
			return err
		}
		*dst = next
		return nil
	})
	if err == nil {
		c.Wake()
	}
	return err
}

// factoryTransientReportRetries bounds how many times one finished worker
// turn's report is retried automatically after the synthesis failed in a way
// another attempt can answer: a cut or interrupted stream, one attempt's
// timeout, a provider rate limit, a control call that never answered. The work
// is finished and committed, so the read of its report is the factory's to
// retry; a person is asked only once the budget is spent.
const factoryTransientReportRetries = 3

// factoryReportRetryEvent is the history event one automatic report retry
// journals. It is counted the way the publish retry is counted, from the
// journal itself, so no new field is added and an older journal keeps its
// bytes.
const factoryReportRetryEvent = "report_retry"

// errFactoryReportRetryUnapplied aborts the journal write of an automatic
// report retry that no longer applies: nothing is written, so the decision the
// caller raises next writes over the version this turn read.
var errFactoryReportRetryUnapplied = errors.New("factory: the automatic report retry no longer applies")

// factoryReportSynthesisErrorText reports whether an effect's outcome error is
// a finished worker turn's report the synthesis could not read for a transient
// reason. A report the controller itself rejected is never one: another call
// would only transcribe the same turn differently, not honestly.
func factoryReportSynthesisErrorText(text string) bool {
	if text == "" || strings.Contains(text, ErrFactoryInvalidResult.Error()) {
		return false
	}
	if !strings.Contains(text, ErrFactoryUncertain.Error()) {
		return false
	}
	return strings.Contains(text, "report synthesis:")
}

// factoryTransientReportFailure reports whether err is a finished worker turn's
// report that could not be read for a transient reason, so asking again — and,
// when the item's own route keeps failing, asking another route — may answer.
func factoryTransientReportFailure(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrFactoryInvalidResult) || errors.Is(err, ErrFactoryRefused) {
		return false
	}
	if !errors.Is(err, ErrFactoryUncertain) {
		return false
	}
	var reportUnread *factoryReportUnreadError
	if errors.As(err, &reportUnread) {
		return true
	}
	return factoryReportSynthesisErrorText(err.Error())
}

// factoryReportRetryCount is how many automatic report retries the journal
// already records for this round's step: each retry leaves the step it retried
// completed with the transient report error, so the item's own effects are the
// count and no field of its own is needed.
func factoryReportRetryCount(item FactoryItem, kind string, round int) int {
	count := 0
	for _, e := range item.Effects {
		if e.Kind != kind || e.Round != round || e.Outcome == nil {
			continue
		}
		if e.FailureCode == factoryFailureReportUnwritable || factoryReportSynthesisErrorText(e.Outcome.Error) {
			count++
		}
	}
	return count
}

// factoryRetryTransientReport journals the automatic report retry of step.
//
// The step is completed as one whose report could not be read, and the worker
// is parked with the step the item resumes into: the derivation that follows
// derives the resume that reloads the worker's saved session and then the same
// step again, which is the retry a person's own retry command already
// derives. No round, grant or decision is spent, and a step whose budget is
// spent, or whose worker is already parked, is left to the caller's decision.
func factoryRetryTransientReport(dst *FactoryItem, step FactoryEffect, w FactoryWorker, cause error, now time.Time) (attempts int, retried bool, err error) {
	if len(dst.Effects) == 0 {
		return 0, false, ErrFactoryConflict
	}
	last := &dst.Effects[len(dst.Effects)-1]
	if last.ID != step.ID || last.Kind != step.Kind || last.Status != "dispatched" {
		return 0, false, ErrFactoryConflict
	}
	attempts = factoryReportRetryCount(*dst, step.Kind, step.Round)
	if attempts >= factoryTransientReportRetries {
		// The budget is spent: the caller raises the decision, which names
		// how many automatic attempts were made.
		return attempts, false, nil
	}
	for n := range dst.Workers {
		if dst.Workers[n].AgentID == w.AgentID && dst.Workers[n].Parked {
			// The worker is already parked: there is no park to journal and
			// no saved session to reload, so nothing here retries the report.
			return attempts, false, nil
		}
	}
	last.Status = "completed"
	last.Outcome = &FactoryOutcome{EffectID: last.ID, Error: cause.Error()}
	var reportUnread *factoryReportUnreadError
	if errors.As(cause, &reportUnread) {
		last.FailureCode = factoryFailureReportUnwritable
	}
	parked := w
	e := factoryNext(dst, "park", w.Role, 0, now)
	park := &dst.Effects[len(dst.Effects)-1]
	park.Worker = &parked
	park.ResumeTo = step.Kind
	if dst.Decision != nil && dst.Decision.Kind == "recovery" {
		dst.Decision = nil
	}
	dst.State = factoryStateAfterRecovery(step)
	dst.History = append(dst.History, FactoryEvent{At: now, Kind: factoryReportRetryEvent, EffectID: e.ID,
		Message: fmt.Sprintf("the %s turn's report could not be read: %s; the parked worker resumes into it (attempt %d of %d)", step.Kind, cause.Error(), attempts+1, factoryTransientReportRetries)})
	return attempts, true, nil
}

// retryTransientReport applies the automatic report retry to the journal. It
// answers with the automatic attempts the journal already recorded for the step
// and whether the retry was journalled; a conflict leaves the item to the
// caller's decision, as an item that moved on has nothing for this turn to
// retry.
func (c *FactoryController) retryTransientReport(item FactoryItem, e FactoryEffect, cause error) (int, bool, error) {
	attempts := factoryReportRetryCount(item, e.Kind, e.Round)
	if factoryHeld(item) {
		return attempts, false, nil
	}
	if e.Worker == nil || attempts >= factoryTransientReportRetries {
		// Nothing is written when there is no retry to journal: the decision
		// the caller raises after this reads the journal exactly as it stands.
		return attempts, false, nil
	}
	for _, w := range item.Workers {
		if w.AgentID == e.Worker.AgentID && w.Parked {
			return attempts, false, nil
		}
	}
	_, err := c.internalUpdate(item, factoryReportRetryEvent, func(dst *FactoryItem) error {
		got, applied, uerr := factoryRetryTransientReport(dst, e, *e.Worker, cause, c.now())
		attempts = got
		if uerr != nil {
			return uerr
		}
		if !applied {
			// The retry no longer applies to the journal as it stands: the
			// write is refused rather than made with no change, so the
			// caller's decision writes over the version this turn read.
			return errFactoryReportRetryUnapplied
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrFactoryConflict) || errors.Is(err, errFactoryReportRetryUnapplied) {
			return attempts, false, nil
		}
		return attempts, false, err
	}
	c.Wake()
	return attempts, true, nil
}

// settleNotStarted returns a dispatched effect to the step the scheduler
// dispatches from, because the worker's process refused its turn before it
// admitted anything (a restart drain closed the process's gate after the bridge
// had admitted the effect).
//
// The effect goes back to prepared and the round it belongs to is untouched, so
// the same effect, the same round and the same identity are sent again: no round
// is consumed and no decision is raised. A continuation goes back to a prepared
// continuation instead, which advanceDelegated sends. Either way nothing is
// dispatched here — the bridge's own gate holds the next dispatch while the
// drain lasts, and the first tick after it ends sends the step.
//
// The caller holds c.mu.
func (c *FactoryController) settleNotStarted(item FactoryItem, e FactoryEffect, cause error) error {
	return c.settleUnstarted(item, e, cause, "dispatch_refused", "continuation_refused")
}

// settleBeforeStartLocked settles an effect whose dispatch was admitted but
// whose turn never started, because a cancellation or the controller's closing
// landed between the journal append and the prompt. Quiesce waits for running
// steps before it reads the journal, so this write lands first and the step is
// put back to prepared rather than made uncertain with a recovery question
// (design D2).
//
// The caller holds c.mu.
func (c *FactoryController) settleBeforeStartLocked(itemID string, e FactoryEffect, cause error) error {
	item, err := c.store.Get(itemID)
	if err != nil {
		return err
	}
	return c.settleNotStarted(item, e, cause)
}

// settleSlotWait returns a dispatched effect that found every agent slot taken
// to the step the scheduler dispatches from. Nothing started, so nothing is
// uncertain and nobody is asked anything: the same prepared effect is sent again
// by the first pass after a slot frees (factory reliability finding 2).
//
// It is settleNotStarted's twin, journalled under its own name so an item's
// history says a slot was missing rather than that a process refused the turn.
//
// The caller holds c.mu.
func (c *FactoryController) settleSlotWait(item FactoryItem, e FactoryEffect, cause error) error {
	return c.settleUnstarted(item, e, cause, "slot_wait", "continuation_slot_wait")
}

// settleUnstarted puts an effect that started nothing back where the scheduler
// dispatched it from: prepared, or — for a delegated turn — a prepared
// continuation. No round is consumed and no decision is raised, because nothing
// about the work is unknown.
//
// The caller holds c.mu.
func (c *FactoryController) settleUnstarted(item FactoryItem, e FactoryEffect, cause error, kind, continuationKind string) error {
	_, err := c.internalUpdate(item, kind, func(dst *FactoryItem) error {
		last := &dst.Effects[len(dst.Effects)-1]
		if last.ID != e.ID || last.Status != "dispatched" {
			return ErrFactoryConflict
		}
		if d := last.Delegated; d != nil && d.State == factoryDelegatedDispatched {
			next := *d
			next.State = factoryDelegatedPrepared
			last.Delegated = &next
			kind = continuationKind
		} else {
			last.Status = "prepared"
		}
		dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: kind, EffectID: e.ID, Message: cause.Error()})
		return nil
	})
	return err
}

// settleConflictRetry hands a dispatched effect that lost a write back to the
// scheduler, because nothing else re-advances a dispatched effect: dispatch
// sends only a prepared one, the scheduler skips an item whose effect is in
// flight, and advanceDelegated resumes only a prepared continuation. Left as it
// stands the effect would sit dispatched with nothing running and no journal
// entry until a restart, and recovery would then raise the recovery decision a
// transient conflict must never raise.
//
// Nothing is settled and nothing is re-run here. A conflict means the record
// moved under the run: the re-read finishEffect already made says whether
// another writer settled, superseded or rewound the effect, and only an effect
// that is still dispatched reaches this. Such an effect goes back to the state
// the scheduler dispatches from — a delegated turn to the continuation identity
// it already carries, which advanceDelegated sends exactly once, and any other
// effect to prepared. The retry is journalled as its own event, so the item's
// history shows what happened, and never as a recovery or a decision.
//
// The conflict is still what the caller is answered with: the pass that called
// this tolerates it, and the effect is now one a later pass sends.
//
// The caller holds c.mu.
func (c *FactoryController) settleConflictRetry(item FactoryItem, e FactoryEffect, cause error) error {
	_, err := c.internalUpdate(item, "conflict_retry", func(dst *FactoryItem) error {
		last := &dst.Effects[len(dst.Effects)-1]
		if last.ID != e.ID || last.Status != "dispatched" {
			// It moved again between the read and this write: whoever moved it
			// owns the next step, so there is nothing to hand back.
			return ErrFactoryConflict
		}
		kind := "dispatch_conflict_retry"
		switch d := last.Delegated; {
		case d != nil && d.State == factoryDelegatedDispatched:
			next := *d
			next.State = factoryDelegatedPrepared
			last.Delegated = &next
			kind = "continuation_conflict_retry"
		case d != nil:
			// The delegated turn already waits in a state the delegated pass
			// advances from (on its children), so its own machinery is the
			// retry and the effect keeps the dispatch it was given.
		default:
			last.Status = "prepared"
		}
		dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: kind, EffectID: e.ID, Message: cause.Error()})
		return nil
	})
	if err != nil && !errors.Is(err, ErrFactoryConflict) {
		return err
	}
	return cause
}

// settlePublishRewind settles a publication the bridge refused because the
// checkout's head is an ancestor of the delivery branch's head: publishing it
// would discard the commits the branch carries past the checkout, so nothing
// was pushed. That is a definite failure — nothing about the work is unknown
// and there is nothing for a person to decide — and the implementer catches
// its checkout up in the round the item is already in:
//
//   - the publication effect completes with the refusal, the publish_rewind
//     failure code and the two heads the implementer's prompt names, and the
//     refusal is journalled;
//   - the implementer's worker is parked the way a wait park parks it, so the
//     derivation resumes its saved session, and the step the resume continues
//     into is the round's own implement turn — the round published nothing,
//     so that turn spends no round;
//   - no person's decision is raised and no review joins the item, so the
//     convergence rule that counts reviews never counts this one.
func (c *FactoryController) settlePublishRewind(item FactoryItem, e FactoryEffect, cause error) error {
	if e.Worker == nil {
		return ErrFactoryConflict
	}
	_, err := c.internalUpdate(item, "publish_rewind_refused", func(dst *FactoryItem) error {
		now := c.now()
		if len(dst.Effects) == 0 {
			return ErrFactoryConflict
		}
		last := &dst.Effects[len(dst.Effects)-1]
		if last.ID != e.ID || last.Status != "dispatched" {
			return ErrFactoryConflict
		}
		last.Status = "completed"
		out := &FactoryOutcome{EffectID: e.ID, Error: cause.Error(), Confirmed: true, FailureCode: factoryFailurePublishRewind}
		var rewind *factoryPublishRewindError
		if errors.As(cause, &rewind) {
			out.PublishRewind = &FactoryPublishRewind{Remote: rewind.Remote, Head: rewind.Head}
		}
		last.Outcome = out
		last.FailureCode = factoryFailurePublishRewind
		dst.History = append(dst.History, FactoryEvent{At: now, Kind: "publish_rewind_refused", EffectID: e.ID, Message: cause.Error()})
		// The implementer is the worker that publishes: it is parked so the
		// derivation resumes its saved session and the same session catches
		// the checkout up, and the round it stands in is the one it
		// already has.
		for n := range dst.Workers {
			if dst.Workers[n].AgentID == e.Worker.AgentID {
				dst.Workers[n].Parked = true
			}
		}
		dst.State = "repairing"
		return nil
	})
	if err == nil {
		c.Wake()
	}
	return err
}

func (c *FactoryController) Command(ctx context.Context, itemID string, cmd FactoryCommand) (FactoryItem, error) {
	return c.command(ctx, itemID, cmd, nil)
}

// CommandAuthorized is Command for a mutation an authenticated principal
// proposed. The caller holds the policy lock and has authorized the capability;
// the journal records the principal's provenance in the same append that
// applies the command, and the request identity is namespaced so two principals
// naming one ID remain two operations.
//
// A principal is either an MCP client or a verified built-in session: a client
// names its registered client id, and a built-in session names its instance,
// project and session instead. Both are authenticated by the transport before
// this runs — neither identity is ever taken from a command or a tool argument
// — so requiring a client id here would refuse every built-in session while
// saying nothing about whether the caller was authenticated.
//
// Nothing external runs here: the caller has already preflighted the candidate
// (including an approval's draft configuration) outside the policy lock.
func (c *FactoryController) CommandAuthorized(ctx context.Context, itemID string, cmd FactoryCommand, p factoryPrincipal) (FactoryItem, error) {
	if strings.TrimSpace(p.Action) == "" ||
		(strings.TrimSpace(p.ClientID) == "" && strings.TrimSpace(p.SessionID) == "") {
		return FactoryItem{}, fmt.Errorf("%w: authenticated principal and action required", errFactoryInput)
	}
	if c.store == nil {
		return FactoryItem{}, ErrFactoryUnavailable
	}
	if cmd.Kind == "approve" {
		// The acknowledgement is a local check on the stored draft: the part of
		// the approval that needs the network was preflighted by the caller.
		item, err := c.store.Get(itemID)
		if err != nil {
			return FactoryItem{}, err
		}
		if !factoryChecksSettled(item.Draft.Config) {
			return FactoryItem{}, factoryChecksRefusal()
		}
	}
	// Provenance keeps the identity the client sent; the journal, and every
	// store key, get the namespaced one.
	p.RequestID = cmd.RequestID
	cmd.RequestID = p.scoped(cmd.RequestID)
	return c.command(ctx, itemID, cmd, &p)
}

func (c *FactoryController) command(ctx context.Context, itemID string, cmd FactoryCommand, p *factoryPrincipal) (FactoryItem, error) {
	if before, err := c.store.Get(itemID); err == nil {
		if err := factoryHoldAdmits(before, cmd, p, c.now()); err != nil {
			return FactoryItem{}, err
		}
	}
	if cmd.Kind == "stop_worker" {
		return c.stopWorker(ctx, itemID, cmd, p)
	}
	if cmd.Kind == "move" {
		return c.moveItem(ctx, itemID, cmd, p)
	}
	if cmd.Kind == "answer" {
		// A decision raised for a worker's mid-turn question resolves the
		// pending request instead of preparing a new turn.
		if item, handled, err := c.answerWorkerQuestion(ctx, itemID, cmd, p); handled {
			return item, err
		}
	}
	if cmd.Kind == "reconcile" || cmd.Kind == "recover" {
		before, err := c.store.Get(itemID)
		if err != nil {
			return FactoryItem{}, err
		}
		if cmd.ConfirmPreviousWorkerStopped {
			if factoryDecisionIsPublish(before) {
				return FactoryItem{}, fmt.Errorf("%w: check the publication again to verify its outcome", ErrFactoryConflict)
			}
			if len(before.Workers) == 0 {
				return FactoryItem{}, fmt.Errorf("%w: the item has no worker whose stop could be confirmed", ErrFactoryConflict)
			}
			if worker := factoryAttestationWorker(before).AgentID; !strings.Contains(cmd.Reason, worker) {
				return FactoryItem{}, fmt.Errorf("%w: the reason must name the worker %s that is confirmed stopped", ErrFactoryConflict, worker)
			}
		}
		raw, err := factoryCommandJournal(cmd, p)
		if err != nil {
			return FactoryItem{}, err
		}
		// A retried request is answered by the item the first one produced,
		// even though its reconciliation moved the item past the version the
		// request named: the replay is checked before the version.
		if replayed, ok, rerr := c.store.ReplayCommand(itemID, cmd.RequestID, cmd.ExpectedVersion, raw); ok {
			if rerr != nil {
				return FactoryItem{}, rerr
			}
			c.noteItem(replayed)
			return replayed, nil
		}
		if before.Version != cmd.ExpectedVersion {
			return FactoryItem{}, &factoryStaleError{current: before.Version, expected: cmd.ExpectedVersion}
		}
		result, rerr := c.reconcile(ctx, before, cmd.ConfirmPreviousWorkerStopped, cmd.Reason)
		var wait *factoryForgeWait
		if errors.As(rerr, &wait) {
			// A person's check met a forge failure that waiting cures: it says
			// when, and changes nothing.
			return FactoryItem{}, fmt.Errorf("%w: %s", ErrFactoryConflict, c.forgeWaitMessage(before, wait))
		}
		if rerr != nil {
			return result, rerr
		}
		saved, uerr := c.store.UpdateCommand(itemID, cmd.RequestID, result.Version, cmd.ExpectedVersion, raw, func(dst *FactoryItem) error { return nil }, c.now())
		if uerr != nil {
			return result, uerr
		}
		c.noteItem(saved)
		c.clearForgeWaiting(itemID)
		c.Wake()
		return saved, nil
	}
	// A retry and an acceptance both restart nothing in flight: each settles the
	// item at a quiet boundary, so a turn that is dispatched, uncertain or
	// unproven idle refuses them (design C4 — an acceptance is an answer to
	// known findings, never a way past CI, a need or a blocking finding).
	if cmd.Kind == "retry" || cmd.Kind == "accept" {
		current, err := c.store.Get(itemID)
		if err != nil {
			return FactoryItem{}, err
		}
		if current.State == "recovering" {
			return FactoryItem{}, fmt.Errorf("%w: the item is recovering; wait for the recovery to settle, then %s it", ErrFactoryConflict, cmd.Kind)
		}
		for _, effect := range current.Effects {
			if effect.Status == "dispatched" || effect.Status == "uncertain" {
				return FactoryItem{}, fmt.Errorf("%w: the %s step %s is %s, so its outcome is not settled; check the item again before you %s it", ErrFactoryConflict, effect.Kind, effect.ID, effect.Status, cmd.Kind)
			}
		}
		active := false
		attested := factoryLastAttested(current)
		for _, w := range current.Workers {
			if !w.Parked {
				active = true
				break
			}
		}
		if active && !attested {
			obs, err := c.effects.Observe(ctx, current)
			if err != nil {
				return FactoryItem{}, fmt.Errorf("%w: a worker is still recorded active and its runtime could not be observed: %v", ErrFactoryConflict, err)
			}
			if len(obs.AbsentWorkers) > 0 {
				return FactoryItem{}, fmt.Errorf("%w: a worker is still recorded active but its runtime is gone (the daemon restarted); the factory parks it on its next pass, then %s again", ErrFactoryConflict, cmd.Kind)
			}
			if !obs.RuntimeKnown || !obs.ActiveWorkKnown {
				return FactoryItem{}, fmt.Errorf("%w: a worker is still recorded active and its runtime cannot be observed; check the item again so the factory settles it", ErrFactoryConflict)
			}
			if !obs.TurnIdle || !obs.WorkIdle {
				return FactoryItem{}, fmt.Errorf("%w: a worker is still recorded active and is not idle; wait for its turn to end", ErrFactoryConflict)
			}
		}
	}
	before, _ := c.store.Get(itemID)
	// The evidence commands resolve their pull requests through the item's
	// forge before the atomic update: the store stays the journal's boundary,
	// and the observation is carried into the apply rather than into the bytes
	// a replay hashes.
	var evidence *factoryCompletionEvidence
	switch cmd.Kind {
	case "link_pr":
		ev, resolveErr := c.completionLinkEvidence(ctx, before, cmd)
		if resolveErr != nil {
			return FactoryItem{}, resolveErr
		}
		evidence = ev
	case "refresh_pr_evidence":
		evidence = c.completionRefreshEvidence(ctx, before)
	case "adopt_head":
		ev, resolveErr := c.adoptHeadEvidence(ctx, before)
		if resolveErr != nil {
			return FactoryItem{}, resolveErr
		}
		evidence = ev
	case "release_hold":
		ev, resolveErr := c.holdReleaseEvidenceRead(ctx, before)
		if resolveErr != nil {
			return FactoryItem{}, resolveErr
		}
		evidence = ev
	case "delivery_choice":
		// The new round a new_pr choice starts stands on the target branch's
		// head, which only the forge can report. It is read here, before the
		// journal's mutation and outside its lock, exactly as an adoption reads
		// its head; the other two choices ask the forge for nothing.
		ev, resolveErr := c.deliveryChoiceEvidence(ctx, before, cmd)
		if resolveErr != nil {
			return FactoryItem{}, resolveErr
		}
		evidence = ev
	}
	raw, err := factoryCommandJournal(cmd, p)
	if err != nil {
		return FactoryItem{}, err
	}
	// The effective automatic-assessment preference is read before the
	// journal append and recorded on the proposal in that same mutation. A host
	// with no planner installed records no intent, because no pass could honour
	// it: the proposal then reaches the person in the same request.
	autoAssess := c.autoAssess(before.ProjectRoot) && c.plannerInstalled()
	// Every command is applied with the journal's other items in view: an
	// approval reads where the queue ends, and the queue commands read the
	// neighbour they name. Both are read under the store's lock, so neither can
	// be checked against a journal that moved under it.
	i, err := c.store.UpdateWithView(itemID, cmd.RequestID, cmd.ExpectedVersion, raw, func(i *FactoryItem, view factoryItemView, items factoryItems) error {
		return factoryApplyCommandFrom(i, cmd, p, autoAssess, evidence, view, items, c.now())
	}, c.now())
	if err == nil {
		c.noteItem(i)
		if cmd.Kind == "revision_follow_up_confirm" {
			// The intent is durable before anything is created, and both the
			// create and its association replay from the deterministic request
			// identity, so a lost response cannot produce a second draft.
			confirmed, confirmErr := c.confirmRevisionFollowUp(i, cmd.Revision)
			if confirmErr != nil {
				return confirmed, confirmErr
			}
			i = confirmed
		}
		if cmd.Kind == "delivery_choice" && i.Delivery != nil && i.Delivery.Choice == "hand_over" {
			// The draft a hand_over starts is created in a second journal
			// append after the close, under the id the close's event named and
			// a request identity of its own. It is attempted after a fresh
			// close and after a replay of one alike, so a repeat of the command
			// after a failure between the two appends lands that draft and no
			// other (createHandOverDraft).
			if _, createErr := c.createHandOverDraft(i, cmd, p, c.now()); createErr != nil {
				return i, createErr
			}
		}
		if (cmd.Kind == "merge_pr" || cmd.Kind == "merge_and_complete") && cmd.Completion != nil && cmd.Completion.RunChoice == "request_stop" && before.Version == cmd.ExpectedVersion {
			if stopErr := c.requestCompletionStop(ctx, i); stopErr != nil {
				return i, stopErr
			}
		}
		if (cmd.Kind == "stop" || (cmd.Kind == "hold" && cmd.Hold != nil && cmd.Hold.StopStep)) && before.Version == cmd.ExpectedVersion {
			if canceler, ok := c.effects.(interface {
				Cancel(context.Context, FactoryItem) error
			}); ok {
				if cancelErr := canceler.Cancel(ctx, i); cancelErr != nil {
					latest, _ := c.store.Get(i.ID)
					_, _ = c.internalUpdate(latest, "cancel_error", func(dst *FactoryItem) error {
						dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "cancel_uncertain", Message: cancelErr.Error()})
						return nil
					})
				}
			}
		}
		c.Wake()
	}
	return i, err
}

// factoryCommandJournal renders the payload the journal's replay identity is
// hashed over. A Studio command is hashed exactly as it always was; an MCP
// command also binds the authority it was admitted under, so the same client
// approving one draft under two different authorities is two operations.
func factoryCommandJournal(cmd FactoryCommand, p *factoryPrincipal) (json.RawMessage, error) {
	// A Studio command has no client and no session — its principal carries
	// only who acted — so its replay identity is the command it always was.
	if !p.authorized() {
		return json.Marshal(cmd)
	}
	return json.Marshal(struct {
		Command         FactoryCommand `json:"command"`
		ClientID        string         `json:"clientId"`
		ProjectID       string         `json:"projectId"`
		Action          string         `json:"action"`
		Authority       string         `json:"authority,omitempty"`
		AuthorityOrigin string         `json:"authorityOrigin,omitempty"`
	}{
		Command:         cmd,
		ClientID:        p.ClientID,
		ProjectID:       p.ProjectID,
		Action:          p.Action,
		Authority:       p.Authority,
		AuthorityOrigin: p.AuthorityOrigin,
	})
}

// factoryApplyAcceptance records a person's acceptance of the newest round's
// known findings (design C4): it answers an exhausted, not_converging or
// no_progress stop with a reason of their own, and only where the findings it
// accepts are findings a person may accept.
//
// Everything a ready head has to prove is read here, so an acceptance is an
// answer to known findings and never a way past CI, a need or a blocking
// finding: the newest round's review is complete on that round's head under the
// current approval, checks passed on it, nothing is in flight (the caller's
// guards, beside retry's), and no authorized amendment waits to replace the
// head the acceptance would mark ready. Anything else is refused with a reason
// the Studio shows.
func factoryApplyAcceptance(i *FactoryItem, c FactoryCommand, p *factoryPrincipal, now time.Time) error {
	if i.Decision == nil || i.Decision.ID != c.DecisionID {
		return fmt.Errorf("%w: the acceptance answers a decision this item is no longer stopped on", ErrFactoryConflict)
	}
	switch i.Decision.Kind {
	case "exhausted", "not_converging", "no_progress":
	default:
		return fmt.Errorf("%w: an acceptance answers exhausted, not_converging or no_progress, not %q", ErrFactoryConflict, i.Decision.Kind)
	}
	reason := strings.TrimSpace(c.Reason)
	if reason == "" {
		return fmt.Errorf("%w: an acceptance needs the person's reason", ErrFactoryConflict)
	}
	if n, pending := factoryRevisionActivationPending(*i); pending {
		// Accepting would mark a head ready that the authorized amendment is
		// about to replace, exactly as a retry that moved the approved base
		// would (design C4).
		return fmt.Errorf("%w: proposal %s is authorized and waits for a safe boundary; accept after it activates or supersede it first", ErrFactoryConflict, i.Proposals[n].ID)
	}
	if len(i.Rounds) == 0 {
		return fmt.Errorf("%w: the item has no reviewed round to accept", ErrFactoryConflict)
	}
	r := &i.Rounds[len(i.Rounds)-1]
	if !factoryRoundReviewCovers(*i, *r) {
		return fmt.Errorf("%w: the newest round has no complete review of its head under the current approval", ErrFactoryConflict)
	}
	if factoryRoundReviewBlocksAcceptance(*i, *r) {
		return fmt.Errorf("%w: the review carries a blocking finding a repair has to answer", ErrFactoryConflict)
	}
	if factoryRoundCIState(*i, *r) != "passed" {
		return fmt.Errorf("%w: checks have not passed on the head the acceptance names", ErrFactoryConflict)
	}
	acceptance := contract.FactoryAcceptance{
		DecisionID: i.Decision.ID,
		HeadSHA:    r.HeadSHA,
		Reason:     reason,
		Findings:   append([]ReviewFinding(nil), r.Review.Findings...),
		AcceptedAt: now,
	}
	if p != nil {
		acceptance.Provenance = p.provenance(i.Decision.ID)
	}
	r.Acceptance = &acceptance
	// The acceptance's own event carries the attribution and names the decision
	// it resolved, and the decision goes with it: the round now counts as
	// reviewed, so the next advance derives the ready step from it.
	i.History = append(i.History, p.event("accept", "accepted with known findings: "+reason, i.Decision.ID, now))
	i.Decision = nil
	// The item is no longer waiting for the person. It stands where the ready
	// step's evidence is read, which is the state that step derives itself.
	i.State = "checking"
	// Nothing of the item's own is running and no publish began this wait: the
	// checks it now waits on read the head whose findings were just accepted.
	i.History = append(i.History, FactoryEvent{At: now, Kind: factoryEventChecksStarted, Message: "the accepted head waits on its checks"})
	return nil
}

// factoryApplyCommand applies one command the Studio surfaces sent: it writes
// no provenance, so its journal bytes are the ones those surfaces have always
// produced. It has no project to consult, so a proposal it saves records the
// documented default for automatic assessment, and it is handed no view of the
// journal's other items: a caller that needs the queue's order goes through the
// controller's command path, which reads it under the store's lock.
func factoryApplyCommand(i *FactoryItem, c FactoryCommand, now time.Time) error {
	return factoryApplyCommandFrom(i, c, nil, true, nil, nil, nil, now)
}

// factoryApplyCommandFrom applies one command, attributing the entries it
// journals to p in the same mutation. autoAssess is the effective
// automatic-assessment preference of the item's project, and evidence is the
// forge observation a completion command resolved before this mutation. view
// and items are the journal's other items as the store sees them under its own
// lock: an approval reads where the queue ends from them, and the queue
// commands read the neighbour they name.
func factoryApplyCommandFrom(i *FactoryItem, c FactoryCommand, p *factoryPrincipal, autoAssess bool, evidence *factoryCompletionEvidence, view factoryItemView, items factoryItems, now time.Time) error {
	// Every command a held item takes passes the one hold gate before any path
	// applies it.
	if err := factoryHoldAdmits(*i, c, p, now); err != nil {
		return err
	}
	if err := factoryThreadCommandAdmits(*i, c, p); err != nil {
		return err
	}
	// A person's decision about the item revokes a merge the batch carries
	// forward on its own (factory_merge_target.go).
	factoryCancelCarriedMerge(i, c.Kind, now)
	// A person's command ends a stack merge the item is waiting in.
	factoryStopStackMerge(i, c.Kind, now)
	// An item that is stopping, stopped, closed or discarded takes no decision
	// answer (factory-polish D2): a stop clears the decision in the same apply,
	// and this guard covers journals written before it did, so a `stopping` item
	// cannot answer a decision it no longer asks and undo its own stop.
	switch c.Kind {
	case "retry", "answer", "accept", "drop_need", "adopt_head":
		switch i.State {
		case "stopping", "stopped", "closed", "discarded":
			return fmt.Errorf("%w: the item is %s and takes no decision answer", ErrFactoryConflict, i.State)
		}
	}
	switch c.Kind {
	case "hold":
		return factoryApplyHold(i, c, p, now)
	case "take_over":
		return factoryApplyTakeOver(i, c, p, now)
	case "extend_hold":
		return factoryApplyExtendHold(i, c, p, now)
	case "release_hold":
		return factoryApplyReleaseHold(i, c, p, evidence, now)
	case "approve":
		if i.State != "draft" {
			return fmt.Errorf("%w: the item is %s, and only a draft can be approved", ErrFactoryConflict, i.State)
		}
		if pending := factoryBriefPending(i.Draft.Brief); len(pending) > 0 {
			return fmt.Errorf("%w: the plan does not follow your answer to \"%s\" yet", ErrFactoryConflict, pending[0].Question)
		}
		if len(i.Draft.AcceptanceCriteria) > 0 && len(c.AcceptanceCriteriaFreeze) == 0 {
			return fmt.Errorf("%w: acceptance criteria must be resolved against the profile catalog before approval", ErrFactoryConflict)
		}
		criteria := factoryCloneResolvedCriteria(c.AcceptanceCriteriaFreeze)
		criteriaDigest := factoryAcceptanceCriteriaDigest(criteria)
		approvalConfig := i.Draft.Config
		if c.ConfigFreeze != nil {
			approvalConfig = *c.ConfigFreeze
		}
		a := FactoryApproval{Revision: uint64(len(i.Approvals) + 1), Plan: i.Draft.Plan, Spec: i.Draft.Spec, PlanFrom: factoryCloneSource(i.Draft.PlanFrom), SpecFrom: factoryCloneSource(i.Draft.SpecFrom), PlanHash: factoryApprovalHashFor(i.Draft.Plan, i.Draft.Spec, i.Draft.EditSnapshot, criteriaDigest, i.Draft.Pictures), Config: factoryCloneConfig(approvalConfig), EditSnapshot: factoryCloneSnapshot(i.Draft.EditSnapshot), AcceptanceCriteria: criteria, AcceptanceCriteriaDigest: criteriaDigest, Pictures: factoryClonePictures(i.Draft.Pictures), ApprovedAt: now}
		if c.ImplementerFreeze != nil && c.ReviewerFreeze != nil {
			// The resolved pair this revision freezes rides the same append as
			// the approval, so a later default change cannot reach it.
			a.ImplementerSubagents, a.ReviewerSubagents = *c.ImplementerFreeze, *c.ReviewerFreeze
		}
		a.PrePublish = factoryClonePrePublish(c.PrePublishFreeze)
		a.ImplementerPoolRoutes = factoryClonePoolRoutes(c.ImplementerPoolFreeze)
		a.ReviewerPoolRoutes = factoryClonePoolRoutes(c.ReviewerPoolFreeze)
		i.Approvals = append(i.Approvals, a)
		i.Grants = append(i.Grants, FactoryGrant{ID: c.RequestID, Reason: "initial approval", AdditionalRounds: a.Config.MaxRounds, At: now})
		i.State = "queued"
		i.ApprovedAt = now
		if i.Rank == "" {
			// A newly approved item joins the bottom of its own priority tier:
			// after the rank that tier already ends at, and above nothing. An
			// urgent item approved now must not land below a low item's rank,
			// where its tier would still show it first but its neighbours would
			// be read from the wrong tier. An item that carries a rank was
			// already put there by a person, and keeps it.
			all := factoryItemsOf(items)
			eff := factoryEffectivePriorities(all)
			i.Rank = factoryRankBetweenUnique(factoryLastRankInTier(all, eff, factoryPriorityTier(i.Priority)), "", all)
		}
		if p != nil {
			// An approval's attribution is journalled beside the approval it
			// describes, never instead of it.
			message := "draft approved and queued"
			if c.ConfigFreeze != nil {
				message = "draft approved and queued, on the approver's own account"
			}
			i.History = append(i.History, p.event("approve", message, "", now))
		}
	case "discard":
		// A discard ends an unapproved draft in a new terminal state (spec 1
		// D1). Its checks are answered here rather than at the transport, so
		// every surface — the Studio's command route, the MCP tool and a
		// multi-item request's own per-item check — applies one rule.
		reason, err := factoryDiscardReason(c.Reason)
		if err != nil {
			return err
		}
		if err := factoryDiscardRefusal(*i, items); err != nil {
			return err
		}
		factoryApplyDiscardState(i, reason, p, now)
	case "answer":
		return factoryApplyAnswer(i, c, p, now)
	case "stop":
		// A discarded draft is terminal in the same sense a closed item is: it
		// never ran, so it has nothing to stop. Refusing it here keeps it out of
		// `stopping`, which the stop pass would settle to `stopped` and every
		// reader would then list again (spec 1 D1, D4). That refusal is
		// factoryApplyStopCommand's own, below, so it is not repeated here.
		reason := strings.TrimSpace(c.Reason)
		if p.authorized() && reason == "" {
			// Every stop says who asked for it and why (design D4). An MCP
			// client, or a verified built-in session, records its reason, the
			// way the other MCP commands require one; the Studio's own stop
			// never required one and stays admissible without it.
			return fmt.Errorf("%w: a stop needs the person's reason", ErrFactoryConflict)
		}
		// The stop's own body is shared with a finding_dispute answer that
		// chooses Stop, so the state and the refusal live in one place.
		if err := factoryApplyStopCommand(i, now); err != nil {
			return err
		}
		message := "the person paused the item"
		if p.authorized() {
			// The journal words name who asked: the principal records the
			// MCP client or built-in session it was, and the message says so
			// rather than calling every caller a person (design D4).
			message = "the client paused the item"
		}
		if reason != "" {
			message += ": " + reason
		}
		i.History = append(i.History, p.event("stop_requested", message, "", now))
	case "resume":
		// Only a paused item resumes (factory pause and close D1): a running
		// item, one waiting on a decision, or a ready one has nothing the
		// person paused.
		if i.State != "stopped" {
			return fmt.Errorf("%w: only a paused item can be resumed; the item is %s", ErrFactoryConflict, i.State)
		}
		// The item continues in the state its newest effect implies, or queued
		// when it has none: the ordinary derivation works the next step out
		// from the PR, checks and review, and the rounds and approvals it
		// already holds are unchanged.
		state := "queued"
		if n := len(i.Effects); n > 0 {
			state = factoryStateAfterRecovery(i.Effects[n-1])
		}
		i.State = state
		i.Decision = nil
		reason := strings.TrimSpace(c.Reason)
		message := "the person resumed the item"
		if reason != "" {
			message += ": " + reason
		}
		i.History = append(i.History, p.event("resumed", message, "", now))
	case "close":
		// A close is the one manual end (factory pause and close D3): it is
		// admitted on a paused item, or one waiting on the person or ready.
		switch i.State {
		case "stopped", "needs_input", "ready":
		default:
			return fmt.Errorf("%w: only a stopped, waiting or ready item can be closed; the item is %s", ErrFactoryConflict, i.State)
		}
		reason := strings.TrimSpace(c.Reason)
		if reason == "" {
			return fmt.Errorf("%w: a close needs the person's reason", ErrFactoryConflict)
		}
		closePR := c.Close != nil && c.Close.ClosePR
		message := "the person closed the item: " + reason
		if closePR {
			message += "; the pull request is closed too"
		} else {
			message += "; the pull request is left open"
		}
		// closed_by_person starts the retirement grace (factory pause and
		// close D3), and factorySettleClosedRun ends the run, through
		// stopping first while an effect is in flight or a worker is live.
		i.History = append(i.History, p.event("closed_by_person", message, "", now))
		factorySettleClosedRun(i, "closed by person", now)
		if closePR && len(i.PRs) > 0 {
			last := i.PRs[len(i.PRs)-1]
			if last.State == "" || last.State == "open" {
				// The close_pr effect comments the reason and closes the pull
				// request, and it is admitted for a closed item the way the
				// retire effect is: a non-lane effect.
				factoryNextBased(i, "close_pr", "", 0, "", now)
				e := &i.Effects[len(i.Effects)-1]
				e.Comment = reason
				e.ExpectedHead = last.HeadSHA
				e.ExpectedBase = last.BaseRef
			}
		}
	case "rank":
		return factoryApplyRank(i, c, items, p, now)
	case "set_priority":
		return factoryApplySetPriority(i, c, p, items, now)
	case "set_review":
		return factoryApplySetReview(i, c, p, now)
	case "change_decision":
		return factoryApplyDecisionChange(i, c, p, now)
	case "set_crew":
		return factoryApplySetCrew(i, c, p, now)
	case "set_edges":
		return factoryApplySetEdges(i, c, view, now)
	case "drop_need":
		return factoryApplyDropNeed(i, c, now)
	case "soft_start":
		return factoryApplySoftStart(i, p, view, items, now)
	case "accept":
		return factoryApplyAcceptance(i, c, p, now)
	case "retry":
		// A retry that grants no rounds is the one-click form (legibility spec
		// D4): it is admitted whenever the allowance is not spent, because the
		// step it continues into is already allowed. Rounds are only demanded
		// when there is nothing left to run, which is what retryNeedsRounds
		// says. The grant is journalled either way, so a zero-round retry is
		// still recorded as what the person did.
		if i.Decision == nil {
			return fmt.Errorf("%w: the decision was already answered; the item is %s and has nothing to retry", ErrFactoryConflict, i.State)
		}
		if i.Decision.ID != c.DecisionID {
			return fmt.Errorf("%w: the decision you answered was already answered; the item now asks a %s decision", ErrFactoryConflict, i.Decision.Kind)
		}
		if c.AdditionalRounds < 0 {
			return fmt.Errorf("%w: additional rounds cannot be negative", ErrFactoryConflict)
		}
		if c.AdditionalMerges < 0 {
			return fmt.Errorf("%w: additional merges cannot be negative", ErrFactoryConflict)
		}
		if strings.TrimSpace(c.Reason) == "" {
			return fmt.Errorf("%w: a retry needs the person's reason", ErrFactoryConflict)
		}
		// A bare placeholder reason tells the worker nothing about why the
		// item stopped, so the brief the bridge computed is appended after
		// the person's own words.
		reason := c.Reason
		briefAdded := false
		if factoryRetryPlaceholder(reason) {
			if brief := factoryRetryBrief(*i); brief != "" {
				reason = strings.TrimSpace(reason) + "\n\n" + brief
				briefAdded = true
			}
		}
		if c.AdditionalRounds == 0 && factoryRetryNeedsRounds(*i, factoryResumeTo(*i, now)) {
			return fmt.Errorf("%w: the round allowance is spent; grant rounds to retry", ErrFactoryConflict)
		}
		if c.AdditionalMerges == 0 && factoryRetryNeedsMerges(*i, factoryResumeTo(*i, now)) {
			return fmt.Errorf("%w: the merge cap is spent; grant merges to retry", ErrFactoryConflict)
		}
		if n, pending := factoryRevisionActivationPending(*i); pending {
			// An authorized amendment is waiting for its safe boundary. A
			// retry that replaced the plan or moved a route would append an
			// approval and make the authorized base stale behind the user's
			// back, so it is refused with a reason; a plain retry that only
			// grants rounds is not a conflicting change and is admitted.
			sel, err := factoryRouteSelectionOf(c)
			if err != nil {
				return err
			}
			if c.Replacement != nil || sel.hasImplementer || sel.hasReviewer || sel.hasFollowUpReviewer {
				return fmt.Errorf("%w: proposal %s is authorized and waits for a safe boundary; retry it after it activates or supersede it first", ErrFactoryConflict, i.Proposals[n].ID)
			}
		}
		// The merge-cap decision's grant extends the merge cap, never the repair
		// allowance (design D3): a retry of merge_cap records only merges.
		rounds := c.AdditionalRounds
		if i.Decision.Kind == "merge_cap" {
			rounds = 0
		}
		i.Grants = append(i.Grants, FactoryGrant{ID: c.RequestID, Reason: reason, AdditionalRounds: rounds, AdditionalMerges: c.AdditionalMerges, At: now})
		if briefAdded {
			i.History = append(i.History, FactoryEvent{At: now, Kind: "retry_brief_added", Message: "the retry's reason was a placeholder; the suggested instruction was added"})
		}
		if c.Replacement != nil {
			r := *c.Replacement
			if err := factoryNormalize(&r); err != nil {
				return err
			}
			// A replacement is taken exactly as submitted: a replacement that
			// omits the snapshot drops the selection, because the caller said
			// what this draft is now made of. The record of where the text came
			// from is taken the same way, for the same reason.
			if len(r.AcceptanceCriteria) > 0 && len(c.AcceptanceCriteriaFreeze) == 0 {
				return fmt.Errorf("%w: acceptance criteria must be resolved against the profile catalog before approval", ErrFactoryConflict)
			}
			criteria := factoryCloneResolvedCriteria(c.AcceptanceCriteriaFreeze)
			criteriaDigest := factoryAcceptanceCriteriaDigest(criteria)
			a := FactoryApproval{Revision: uint64(len(i.Approvals) + 1), Plan: r.Plan, Spec: r.Spec, PlanFrom: factoryCloneSource(r.PlanFrom), SpecFrom: factoryCloneSource(r.SpecFrom), PlanHash: factoryApprovalHashFor(r.Plan, r.Spec, r.EditSnapshot, criteriaDigest, r.Pictures), Config: factoryCloneConfig(r.Config), EditSnapshot: factoryCloneSnapshot(r.EditSnapshot), AcceptanceCriteria: criteria, AcceptanceCriteriaDigest: criteriaDigest, Pictures: factoryClonePictures(r.Pictures), ApprovedAt: now}
			if c.ImplementerFreeze != nil && c.ReviewerFreeze != nil {
				a.ImplementerSubagents, a.ReviewerSubagents = *c.ImplementerFreeze, *c.ReviewerFreeze
			}
			a.PrePublish = factoryClonePrePublish(c.PrePublishFreeze)
			a.ImplementerPoolRoutes = factoryClonePoolRoutes(c.ImplementerPoolFreeze)
			a.ReviewerPoolRoutes = factoryClonePoolRoutes(c.ReviewerPoolFreeze)
			i.Approvals = append(i.Approvals, a)
		} else {
			// A route-only retry: the plan and the specification are carried
			// over verbatim and only the named route(s) change. The approval
			// is appended only when a route actually differs, so a retry
			// that re-states the routes in force behaves as a plain retry.
			if _, err := factoryAppendRouteOnlyApproval(i, c, false, now); err != nil {
				return err
			}
		}
		attested := factoryLastAttested(*i)
		// A retry of a step that failed the same way three times sends that step
		// again, and the count starts from the step it sends (journal-size design
		// J3): without the floor the same three failures would stop the item on
		// the very next derivation and the person's retry would do nothing.
		repeatedFailureRetry := i.Decision.Kind == factoryDecisionRepeatedFailure
		retryVerification := i.Decision.Kind == "verification_failed"
		i.Decision = nil
		i.State = "repairing"
		if factoryNotStarted(*i) {
			// Nothing has started yet: the retry returns the item to the queue,
			// so it still reads its base commit before a worker is spawned.
			i.State = "queued"
		}
		if retryVerification {
			// The person asked for the acceptance verification again: evidence
			// observed before this moment is no longer the gate's current
			// evidence, so the criteria are evaluated afresh (design D4).
			i.History = append(i.History, FactoryEvent{At: now, Kind: "verification_retry", Message: "the person asked to run the acceptance verification again"})
		}
		if repeatedFailureRetry {
			factoryJournalsRepeatedFailureRetry(i, now)
		}
		if attested {
			// The retry resumes the worker the attestation released, which is
			// the wait a park handed to the person ending: the event the tick
			// derives for a resume is journalled here too (spec §3.3).
			role := "implementer"
			if last := factoryLastEffect(*i); last != nil {
				// An attestation recorded as the worker's park (or on an
				// interrupted effect) names the worker it released, which is
				// not always the implementer.
				if last.Worker != nil && last.Worker.Role != "" {
					role = last.Worker.Role
				} else if last.WorkerRole != "" {
					role = last.WorkerRole
				}
			}
			e := factoryNext(i, "resume", role, 0, now)
			factoryJournalsResumedAfterWaiting(i, e, now)
		}
	case "set_route":
		return factoryApplySetRoute(i, c, p, now)
	case "complete", "reopen":
		return factoryApplyCompletion(i, c, p, now)
	case "merge_pr", "merge_and_complete":
		return factoryApplyMergeCommand(i, c, p, now)
	case "link_pr", "refresh_pr_evidence":
		return factoryApplyCompletionLinks(i, c, p, evidence, now)
	case "adopt_head":
		return factoryApplyAdoptHead(i, c, p, evidence, now)
	case "delivery_choice":
		return factoryApplyDeliveryChoice(i, c, p, evidence, now)
	case "reconcile", "recover", "stop_worker", "move":
		return fmt.Errorf("%w: %s is handled before the journal's apply and is not applied to an item", ErrFactoryConflict, c.Kind)
	case "revision_propose":
		return factoryApplyRevisionPropose(i, c, p, autoAssess, now)
	case "revision_supersede":
		return factoryApplyRevisionState(i, c, p, "superseded", "revision_superseded", now)
	case "revision_reject":
		return factoryApplyRevisionState(i, c, p, "rejected", "revision_rejected", now)
	case "revision_assess_request":
		return factoryApplyRevisionAssessRequest(i, c, p, now)
	case "revision_assess_claim":
		return factoryApplyRevisionAssessClaim(i, c, p, now)
	case "revision_assess_result":
		return factoryApplyRevisionAssessResult(i, c, p, now)
	case "revision_assess_retry":
		return factoryApplyRevisionAssessRetry(i, c, p, now)
	case "revision_authorize":
		return factoryApplyRevisionAuthorize(i, c, p, now)
	case "revision_delivery_choice":
		return factoryApplyRevisionDelivery(i, c, p, now)
	case "revision_follow_up_confirm":
		return factoryApplyRevisionFollowUpConfirm(i, c, p, now)
	default:
		return fmt.Errorf("%w: %q is not a command the factory takes", ErrFactoryConflict, c.Kind)
	}
	return nil
}

// factoryApplyCompletion journals the user's own business decision about an
// item. Completing snapshots what the user is calling done — the goal, the
// criteria the latest approval bound it to, and the assessment and PR links
// the item already carries — into a new append-only record. It changes neither
// State nor any effect, worker or grant: "the work is done" and "the run has
// stopped" are different statements, and open PRs or absent evidence do not
// make the first one untrue.
//
// Reopening retires that decision without rewriting it. The records, the
// assessment and the links stay exactly as they were journalled, and nothing
// is spawned or stopped by either command.
//
// Both run under the merge capability: declaring the business outcome is the
// person's decision, and a principal admitted for anything else is refused here
// while the admission itself is checked by the authorizer under the policy lock
// (factory-manager design D6).
func factoryApplyCompletion(i *FactoryItem, c FactoryCommand, p *factoryPrincipal, now time.Time) error {
	if p.authorized() && p.Action != factoryCapabilityMerge {
		return fmt.Errorf("%w: %s is not an action an MCP client may take", ErrFactoryConflict, c.Kind)
	}
	completion := factoryCompletionOf(*i)
	switch c.Kind {
	case "complete":
		if factoryCompletionStatus(*i) == "complete" {
			return fmt.Errorf("%w: item %s is already complete", ErrFactoryConflict, i.ID)
		}
		criteria := ""
		if n := len(i.Approvals); n > 0 {
			criteria = i.Approvals[n-1].Spec
		}
		completion.Records = append(completion.Records, FactoryCompletionRecord{
			ID:    fmt.Sprintf("completion-%s-%d", i.ID, len(completion.Records)+1),
			At:    now,
			Actor: factoryStudioRevisionActor,
			Goal:  i.Title,
			// The record names the specification it was completed against,
			// copied rather than referenced: a later approval does not change
			// what this one called done.
			Criteria:   criteria,
			Assessment: factoryCloneAssessment(completion.Assessment),
			Links:      factoryCopy(completion.Links),
		})
		completion.Status = "complete"
		i.Completion = &completion
		i.History = append(i.History, factoryBusinessOutcomeEvent(p, "completion_completed", "work item completed", now))
	case "reopen":
		if factoryCompletionStatus(*i) != "complete" {
			return fmt.Errorf("%w: item %s is not complete", ErrFactoryConflict, i.ID)
		}
		completion.Status = "open"
		i.Completion = &completion
		i.History = append(i.History, factoryBusinessOutcomeEvent(p, "completion_reopened", "work item reopened", now))
	default:
		return fmt.Errorf("%w: %q is not a completion command", ErrFactoryConflict, c.Kind)
	}
	return nil
}

// factoryCompletionStatus is the item's business completion status, read the
// way every surface reads it: a missing record and an empty status both mean
// open, so an item journalled before completion existed is open without its
// record being rewritten.
func factoryCompletionStatus(i FactoryItem) string {
	if i.Completion == nil || strings.TrimSpace(i.Completion.Status) == "" {
		return "open"
	}
	return i.Completion.Status
}

// factoryCompletionOf returns the item's completion record with storage of its
// own, so a mutation never rewrites the value it was handed.
func factoryCompletionOf(i FactoryItem) FactoryCompletion {
	if i.Completion == nil {
		return FactoryCompletion{}
	}
	return factoryCopy(*i.Completion)
}

// factoryCloneAssessment copies one piece of completion evidence, so a record
// that snapshots it shares no field with the item's live assessment.
func factoryCloneAssessment(a *FactoryAssessment) *FactoryAssessment {
	if a == nil {
		return nil
	}
	b := *a
	return &b
}

// factoryRevisionSavable refuses a proposal mutation the item's state cannot
// carry: a draft is edited through the draft flow, and work that is over has
// no revision to propose against. A proposal that was saved before the state
// moved is retained; only new ones are refused.
func factoryRevisionSavable(i FactoryItem) error {
	if len(i.Approvals) == 0 {
		return fmt.Errorf("%w: the item has no approved revision to propose against", ErrFactoryConflict)
	}
	switch i.State {
	case "queued", "preparing", "implementing", "reviewing", "checking", "repairing", "needs_input", "ready":
		return nil
	}
	return fmt.Errorf("%w: a plan revision cannot be saved while the item is %s", ErrFactoryConflict, i.State)
}

// factoryRevisionReason keeps a proposal's reason: trimmed and at most 500
// characters. It is shown to the person and never part of the candidate hash.
func factoryRevisionReason(raw string) string {
	reason := strings.TrimSpace(raw)
	if runes := []rune(reason); len(runes) > 500 {
		reason = string(runes[:500])
	}
	return reason
}

// factoryThreadPrincipal reports whether p is a Marshal thread's own principal.
func factoryThreadPrincipal(p *factoryPrincipal) bool {
	if p == nil || strings.TrimSpace(p.ThreadID) == "" {
		return false
	}
	return p.ClientID == "thread:"+p.ThreadID
}

// factoryThreadCommandAdmits keeps a thread's principal to the commands it may
// run on the factory command path: answering a question and proposing or
// superseding a plan change of its own item. Authorizing, rejecting and the
// rest of the revision lifecycle stay the person's, by this path and not only
// because no tool offers them.
func factoryThreadCommandAdmits(i FactoryItem, c FactoryCommand, p *factoryPrincipal) error {
	if !factoryThreadPrincipal(p) {
		return nil
	}
	switch c.Kind {
	case "answer":
		return nil
	case "revision_propose", "revision_supersede":
		if !threadItemOwnedBy(i, p.ThreadID) {
			return fmt.Errorf("%w: a thread may only change its own work item", errFactoryDenied)
		}
		return nil
	}
	return fmt.Errorf("%w: a thread cannot %s", errFactoryDenied, c.Kind)
}

// factoryRevisionProposalAt finds the named proposal and refuses a command
// written against a different version, so a caller whose view is stale
// conflicts instead of moving someone else's decision.
func factoryRevisionProposalAt(i *FactoryItem, r *FactoryRevisionCommand) (int, error) {
	if r == nil || strings.TrimSpace(r.ProposalID) == "" {
		return -1, fmt.Errorf("%w: proposalId required", errFactoryInput)
	}
	for n := range i.Proposals {
		if i.Proposals[n].ID != r.ProposalID {
			continue
		}
		if r.ProposalVersion == 0 || i.Proposals[n].Version != r.ProposalVersion {
			return -1, fmt.Errorf("%w: proposal %s is at version %d", ErrFactoryConflict, r.ProposalID, i.Proposals[n].Version)
		}
		return n, nil
	}
	return -1, fmt.Errorf("%w: proposal %s is not on this item", ErrFactoryConflict, r.ProposalID)
}

// factoryApplyRevisionPropose journals one immutable candidate against the
// revision that is active now, together with the assessment intent the
// project's effective setting asks for. It changes no approval, effect, round
// or readiness: pending work continues under the revision it started under.
func factoryApplyRevisionPropose(i *FactoryItem, c FactoryCommand, p *factoryPrincipal, autoAssess bool, now time.Time) error {
	if err := factoryRevisionSavable(*i); err != nil {
		return err
	}
	r := c.Revision
	if r == nil {
		return fmt.Errorf("%w: revision payload required", errFactoryInput)
	}
	if strings.TrimSpace(r.Plan) == "" || len(r.Plan)+len(r.Spec) > factoryImportLimit {
		return fmt.Errorf("%w: a plan is required and plan/spec must fit 1 MiB", errFactoryInput)
	}
	if r.CandidateHash != FactoryPlanHash(r.Plan, r.Spec) {
		return fmt.Errorf("%w: candidateHash does not bind the proposed plan/spec", errFactoryInput)
	}
	active := i.Approvals[len(i.Approvals)-1]
	if r.BaseRevision == 0 || !factoryRevisionsAlike(*i, r.BaseRevision, active.Revision) || r.BaseHash != active.PlanHash {
		return fmt.Errorf("%w: the proposal is not written against the active approved revision %d", ErrFactoryConflict, active.Revision)
	}
	for _, existing := range i.Proposals {
		if factoryRevisionUnresolved(existing.Status) {
			return fmt.Errorf("%w: proposal %s still awaits a decision; supersede it explicitly", ErrFactoryConflict, existing.ID)
		}
	}
	createdBy := "studio"
	if p != nil && p.ClientID != "" {
		createdBy = p.ClientID
	}
	// The criteria this proposal would freeze: an explicit list is resolved
	// and frozen by the caller outside the journal's lock, while an omitted
	// list inherits the active approval's criteria unchanged. A proposal can
	// therefore never lower or change approved criteria without naming them,
	// and a criteria-only change still needs explicit authorization.
	var criteria []FactoryResolvedAcceptanceCriterion
	if r.AcceptanceCriteria != nil {
		if err := factoryNormalizeAcceptanceCriteria(r.AcceptanceCriteria); err != nil {
			return err
		}
		if len(c.AcceptanceCriteriaFreeze) == 0 {
			return fmt.Errorf("%w: acceptance criteria must be resolved against the profile catalog before proposing", ErrFactoryConflict)
		}
		criteria = factoryCloneResolvedCriteria(c.AcceptanceCriteriaFreeze)
	} else {
		criteria = factoryCloneResolvedCriteria(active.AcceptanceCriteria)
	}
	criteriaDigest := factoryAcceptanceCriteriaDigest(criteria)
	if r.AcceptanceCriteriaDigest != "" && r.AcceptanceCriteriaDigest != criteriaDigest {
		return fmt.Errorf("%w: acceptanceCriteriaDigest does not bind the proposed criteria", ErrFactoryConflict)
	}
	proposal := FactoryRevisionProposal{
		ID:                       factoryRevisionProposalID(i.ID, c.RequestID),
		Version:                  1,
		BaseRevision:             active.Revision,
		BaseHash:                 active.PlanHash,
		Plan:                     r.Plan,
		Spec:                     r.Spec,
		CandidateHash:            r.CandidateHash,
		AcceptanceCriteria:       criteria,
		AcceptanceCriteriaDigest: criteriaDigest,
		CreatedBy:                createdBy,
		AutoAssess:               autoAssess,
		Status:                   "proposed",
		AssessmentState:          "not_requested",
		CreatedAt:                now,
		UpdatedAt:                now,
		Reason:                   factoryRevisionReason(r.Reason),
	}
	if autoAssess {
		// The intent is journalled with the proposal, in the same append: a
		// saved proposal never exists without the intent its setting asked
		// for, and an intent is not proof that anything was dispatched.
		proposal.AssessmentState = "pending"
		proposal.AssessmentAttemptID = factoryRevisionAssessmentAttemptID(proposal.ID)
	}
	i.Proposals = append(i.Proposals, proposal)
	i.History = append(i.History, p.event("revision_proposed", "plan revision proposed", "", now))
	return nil
}

// factoryApplyRevisionState retires one unresolved proposal without deleting
// it: superseding frees the item for a replacement, and rejecting closes the
// question. Neither restarts or approves anything.
func factoryApplyRevisionState(i *FactoryItem, c FactoryCommand, p *factoryPrincipal, status, kind string, now time.Time) error {
	if err := factoryRevisionSavable(*i); err != nil {
		return err
	}
	n, err := factoryRevisionProposalAt(i, c.Revision)
	if err != nil {
		return err
	}
	proposal := &i.Proposals[n]
	// Authorization is not activation: an authorized amendment still has to be
	// delivered and activated, and the situation may change under it. It has to
	// be retirable, or an amendment somebody decided against blocks every later
	// proposal on the item for ever.
	retirable := proposal.Status == "proposed" || proposal.Status == "awaiting_authorization"
	switch status {
	case "superseded":
		// A follow-up intent nobody confirmed is retirable for the same reason:
		// it counts as unresolved, so no other proposal may replace it.
		retirable = retirable || proposal.Status == "authorized" || proposal.Status == "follow_up_pending"
	case "rejected":
		retirable = retirable || proposal.Status == "authorized"
	}
	if !retirable {
		return fmt.Errorf("%w: proposal %s is %s and cannot be %s", ErrFactoryConflict, proposal.ID, proposal.Status, status)
	}
	proposal.Status = status
	proposal.Version++
	proposal.UpdatedAt = now
	i.History = append(i.History, p.event(kind, "plan revision "+status, "", now))
	return nil
}

// factoryApplyRevisionAssessRequest journals the durable assessment intent for
// a proposal whose project setting asked for none. It records the intent and
// nothing more: no planner is contacted here, and "pending" is not proof that
// a request was dispatched.
func factoryApplyRevisionAssessRequest(i *FactoryItem, c FactoryCommand, p *factoryPrincipal, now time.Time) error {
	if err := factoryRevisionSavable(*i); err != nil {
		return err
	}
	n, err := factoryRevisionProposalAt(i, c.Revision)
	if err != nil {
		return err
	}
	proposal := &i.Proposals[n]
	if proposal.Status != "proposed" && proposal.Status != "awaiting_authorization" {
		return fmt.Errorf("%w: proposal %s is %s", ErrFactoryConflict, proposal.ID, proposal.Status)
	}
	switch proposal.AssessmentState {
	case "not_requested", "unavailable":
	default:
		return fmt.Errorf("%w: assessment of proposal %s is %s", ErrFactoryConflict, proposal.ID, proposal.AssessmentState)
	}
	attempt := factoryRevisionAssessmentAttemptID(proposal.ID)
	if r := c.Revision; r != nil && r.AttemptID != "" && r.AttemptID != attempt {
		return fmt.Errorf("%w: attempt %s is not this proposal's assessment intent", ErrFactoryConflict, r.AttemptID)
	}
	proposal.AssessmentState = "pending"
	proposal.AssessmentAttemptID = attempt
	proposal.Version++
	proposal.UpdatedAt = now
	i.History = append(i.History, p.event("revision_assessment_requested", "plan revision assessment requested", "", now))
	return nil
}

// requestCompletionStop journals the user's stop intent for one item's run and
// then asks that run to stop through the existing cancellation path.
//
// The intent is durable before anything is cancelled, so a restart while
// stopping settles from the journal rather than from a call that may or may not
// have been sent. It names one item and reaches no other: an item whose run was
// continued is never cancelled by a neighbour's choice.
//
// A journal that refuses the intent (another writer moved the item) does
// nothing further: nothing is cancelled on an intent that was not recorded. A
// cancellation that fails is journaled as failed and the completion the user
// asked for is retained — declaring the work done is not undone by a run that
// could not be stopped.
func (c *FactoryController) requestCompletionStop(ctx context.Context, item FactoryItem) error {
	now := c.now()
	// The intent is idempotent, so a concurrent writer that moved the item
	// between the merge journal and this append is re-read and re-applied
	// rather than dropped: the run choice the user recorded must reach the run
	// it names, or the record says stopped and nothing was ever asked to stop.
	current := item
	var saved FactoryItem
	for attempt := 0; ; attempt++ {
		refused := false
		written, err := c.internalUpdate(current, "completion_stop_requested", func(dst *FactoryItem) error {
			completion := factoryCompletionOf(*dst)
			// A stop already in flight, or one that already took, is the
			// user's own earlier decision and this intent must not overwrite
			// it. A failed or unconfirmed stop is not settled work: asking
			// again is a new attempt, and refusing it would leave the run
			// choice recorded on the batch with nothing delivering it.
			if completion.StopState == "requested" || completion.StopState == "stopped" {
				refused = true
				return ErrFactoryConflict
			}
			completion.StopState = "requested"
			dst.Completion = &completion
			dst.History = append(dst.History, FactoryEvent{At: now, Kind: "completion_stop_requested", Message: "the run choice asked for the work item's run to stop"})
			return nil
		})
		if err == nil {
			saved = written
			break
		}
		if !errors.Is(err, ErrFactoryConflict) {
			return err
		}
		if refused {
			// The journal already carries this stop; there is nothing to
			// deliver and nothing to retry.
			return nil
		}
		if attempt >= 2 {
			return nil
		}
		latest, getErr := c.store.Get(item.ID)
		if getErr != nil {
			return nil
		}
		current = latest
	}
	canceler, ok := c.effects.(interface {
		Cancel(context.Context, FactoryItem) error
	})
	if !ok {
		return nil
	}
	cancelErr := canceler.Cancel(ctx, saved)
	if cancelErr == nil {
		return nil
	}
	latest, getErr := c.store.Get(saved.ID)
	if getErr != nil {
		return nil
	}
	_, _ = c.internalUpdate(latest, "completion_stop_failed", func(dst *FactoryItem) error {
		completion := factoryCompletionOf(*dst)
		// Guarded like every other StopState write: an observation that
		// already proved the stop must not be rewritten as a failure because a
		// late cancellation error arrived after it.
		if completion.StopState != "requested" {
			return ErrFactoryConflict
		}
		completion.StopState = "failed"
		dst.Completion = &completion
		dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "completion_stop_failed", Message: cancelErr.Error()})
		return nil
	})
	return nil
}

// settleCompletionStops moves requested stops forward, so a stop that could not
// be observed yet is retried on the next tick rather than blocking anything
// else. A stop that settled in this pass spends it; one that is still waiting
// does not, because nothing about it moved.
func (c *FactoryController) settleCompletionStops(ctx context.Context) error {
	if c == nil || c.store == nil || c.effects == nil {
		return nil
	}
	for _, item := range c.store.List() {
		if item.Completion == nil || item.Completion.StopState != "requested" {
			continue
		}
		if err := c.settleCompletionStop(ctx, item); err != nil {
			return err
		}
		if after, err := c.store.Get(item.ID); err == nil && after.Version != item.Version {
			return nil
		}
	}
	return nil
}

// settleCompletionStop journals what the observation proves about a requested
// stop: stopped once nothing of the run is running, unknown when the journal
// still records running workers and the runtime cannot be established, and left
// requested while the run is demonstrably still working or the observation
// could not be made at all. A stop that already settled — failed, unknown or
// stopped — is never rewritten.
func (c *FactoryController) settleCompletionStop(ctx context.Context, item FactoryItem) error {
	obs, err := c.effects.Observe(ctx, item)
	state := ""
	switch {
	case factoryCompletionStopSettled(item, obs, err):
		state = "stopped"
	case factoryCompletionStopUnknown(item, obs, err):
		state = "unknown"
	}
	if state == "" {
		return nil
	}
	now := c.now()
	message := "the work item's run stopped"
	if state == "unknown" {
		message = "the work item's run cannot be observed; its stop is unconfirmed"
	}
	_, err = c.internalUpdate(item, "completion_stop_"+state, func(dst *FactoryItem) error {
		completion := factoryCompletionOf(*dst)
		if completion.StopState != "requested" {
			return ErrFactoryConflict
		}
		completion.StopState = state
		dst.Completion = &completion
		dst.History = append(dst.History, FactoryEvent{At: now, Kind: "completion_stop_" + state, Message: message})
		return nil
	})
	if errors.Is(err, ErrFactoryConflict) {
		return nil
	}
	return err
}

// factoryCompletionStopSettled reports whether the observation proves the
// requested stop took. The journal decides first: a run with no unparked worker
// and no effect in flight is stopped whatever the runtime would say, because
// there is nothing left for an observation to prove and waiting for one that
// will never come would leave the stop requested for ever. A run the journal
// still shows live needs that observation: the row alone does not prove the
// turn ended.
func factoryCompletionStopSettled(item FactoryItem, obs FactoryObservation, err error) bool {
	if !factoryCompletionRunLive(item) {
		return true
	}
	if err != nil {
		return false
	}
	return obs.RuntimeKnown && obs.TurnIdle && obs.ActiveWorkKnown && obs.WorkIdle
}

// factoryCompletionRunLive reports whether the journal still records the item's
// run doing anything: a worker that is not parked, or an effect that was
// prepared or dispatched and has not settled.
func factoryCompletionRunLive(item FactoryItem) bool {
	for _, w := range item.Workers {
		if !w.Parked {
			return true
		}
	}
	for _, e := range item.Effects {
		if e.Status == "prepared" || e.Status == "dispatched" {
			return true
		}
	}
	return false
}

// factoryCompletionStopUnknown reports whether the requested stop cannot be
// settled at all: the journal still records a running worker, and the runtime
// that would say otherwise cannot be established.
func factoryCompletionStopUnknown(item FactoryItem, obs FactoryObservation, err error) bool {
	if err != nil || obs.RuntimeKnown {
		return false
	}
	return factoryCompletionRunLive(item)
}
