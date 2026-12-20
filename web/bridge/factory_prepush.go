package bridge

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// A project's own quick check, run in the item's checkout before the factory
// pushes a round (design C4). The point is that a failure the host can find
// costs minutes rather than a fifteen-minute CI round: the output goes straight
// back to the implementer in the same round and nothing is pushed.
//
// The check is deliberately not CI: CI still runs on every push and still
// decides readiness. This only keeps a push that cannot pass from being made.
const (
	// factoryPrePushDefaultTimeout bounds a check a project names without its
	// own bound.
	factoryPrePushDefaultTimeout = 900
	// factoryPrePushMaxTimeout is the longest a project may ask for. A longer
	// bound is refused rather than clamped: a silently shortened timeout is not
	// the setting the project stated.
	factoryPrePushMaxTimeout = 3600
	// factoryPrePushOutputLimit is how much of the command's output an outcome
	// carries, cut the way a check log is.
	factoryPrePushOutputLimit = 64 << 10
	// factoryPrePushBaseEnv is the variable the command reads the commit to
	// diff against from: the base the round stands on.
	factoryPrePushBaseEnv = "MARSHAL_CHECK_BASE"
	// factoryPrePushTypedEnv is the marker the isolated verification runner
	// sets so a check script may emit typed exit statuses. A legacy configured
	// command must never see it, even when the daemon's own environment carries
	// it, or the compatibility guarantee would rest on an ambient variable.
	factoryPrePushTypedEnv = "MARSHAL_VERIFY_TYPED"
	// factoryPrePushMaxFailures is how many times one round may fail the check
	// in a row before the factory asks a person instead of repairing again.
	factoryPrePushMaxFailures = 3
	// factoryPrePushKillWaitDelay bounds how long the wait after the kill
	// blocks. The check's own children are killed with it, so this only covers
	// I/O that outlives the group — a descendant that escaped it keeps the
	// output pipe open — and a surviving descendant can never hold the publish
	// open past the deadline (design C4).
	factoryPrePushKillWaitDelay = 2 * time.Second
	// factoryPrePushTimeoutNote is what a timed-out check's output ends with, so
	// a repair round is never left guessing whether the command hung or failed.
	factoryPrePushTimeoutNote = "\nthe pre-push check did not finish within its timeout"
)

// The stops a pre-push check can end a publish with. They are wire values the
// controller reads back from the outcome, and `prepush_failed` is the one the
// plan names: nothing was pushed and the implementer answers it in the round it
// is already in. `prepush_unavailable` is the check that could not run at all,
// which is a person's question rather than the implementer's (design C4, C5).
const (
	factoryPrePushFailed      = "prepush_failed"
	factoryPrePushUnavailable = "prepush_unavailable"
)

// factoryPrePushCheckConfig answers the check the item's current approval
// names, or nil when the project names none. A configured check is read from the
// approval revision in force, never from the draft, so a revision that removed
// the check stops running it from the round it applies to.
func factoryPrePushCheckConfig(i FactoryItem) *FactoryPrePushCheck {
	if len(i.Approvals) == 0 {
		return nil
	}
	return i.Approvals[len(i.Approvals)-1].Config.PrePushCheck
}

// factoryPrePushPush reports whether an effect kind is one of the factory's
// pushes, which are the two places the project's check runs before anything
// reaches the remote: a round's publish, and an update's merge of the target.
func factoryPrePushPush(kind string) bool {
	return kind == "publish" || kind == "update"
}

// factoryPrePushRepairBefore is the publish or update effect whose pre-push
// check failed and that the implement turn at position at answers, or nil when
// there is none. A park and a resume between the failure and the retry name no
// step of their own, so both are skipped: a retry after the item was parked for
// the person still answers the check that stopped the push.
func factoryPrePushRepairBefore(i FactoryItem, at int) *FactoryEffect {
	for n := at - 1; n >= 0; n-- {
		e := i.Effects[n]
		if e.Kind == "resume" || e.Kind == "park" {
			continue
		}
		if !factoryPrePushPush(e.Kind) || e.Outcome == nil || e.Outcome.StopReason != factoryPrePushFailed {
			return nil
		}
		return &i.Effects[n]
	}
	return nil
}

// factoryRunPrePushForPush runs the item's configured check in dir, records what
// it cost on out, and answers whether the push must stop.
//
// It is the one place the factory's two pushes — a round's publish and an
// update's merge of the target — run the check, so a project's check stops both
// the same way and the round records both the same way (design C4). A project
// that names no check, or a path with no checkout to run it in, stops nothing.
func factoryRunPrePushForPush(ctx context.Context, item FactoryItem, dir, base string, out *FactoryOutcome) bool {
	check := factoryPrePushCheckConfig(item)
	if check == nil || dir == "" {
		return false
	}
	res := factoryRunPrePushCheck(ctx, dir, check, base)
	out.PrePush = &FactoryPrePush{Command: append([]string(nil), check.Command...), DurationMillis: res.Duration.Milliseconds(), Passed: res.Passed}
	if res.Unrunnable {
		// A check that cannot run is a question for a person: the implementer is
		// not asked to fix the host (design C5).
		out.StopReason = factoryPrePushUnavailable
		out.Error = res.Reason
		out.Confirmed = true
		return true
	}
	if !res.Passed {
		// Nothing is pushed, and the output goes back to the implementer in the
		// round it is already in.
		out.StopReason = factoryPrePushFailed
		out.Output = res.Output
		out.Confirmed = true
		return true
	}
	return false
}

// factoryPrePushApproval answers the approval revision in force, where the
// chosen check — a legacy command or a frozen verification profile — lives.
func factoryPrePushApproval(i FactoryItem) *FactoryApproval {
	if len(i.Approvals) == 0 {
		return nil
	}
	return &i.Approvals[len(i.Approvals)-1]
}

// factoryPrePushLabel names one pre-push check in activity messages: the
// profile's name when it ran an approved profile, otherwise the command string
// exactly as a legacy check always read.
func factoryPrePushLabel(rec FactoryPrePush) string {
	if rec.Evidence != nil && strings.TrimSpace(rec.Evidence.Profile) != "" {
		return "profile " + rec.Evidence.Profile
	}
	return strings.Join(rec.Command, " ")
}

// factoryPrePublishProfileSelected reports whether the item's approval in force
// selects an approved verification profile rather than a legacy command.
func factoryPrePublishProfileSelected(i FactoryItem) bool {
	approval := factoryPrePushApproval(i)
	return approval != nil && strings.TrimSpace(approval.Config.PrePublishProfile) != ""
}

// factoryPrePublishIntentEvent is the journal entry that records a profile check
// being requested before the push that will depend on it can proceed. It is
// written in the same append that turns the effect from prepared to dispatched,
// so a crash during the check leaves an intent recovery can read; a legacy
// command configuration writes none, exactly as before.
func factoryPrePublishIntentEvent(i FactoryItem, e FactoryEffect, now time.Time) *FactoryEvent {
	if !factoryPrePushPush(e.Kind) {
		return nil
	}
	approval := factoryPrePushApproval(i)
	if approval == nil || strings.TrimSpace(approval.Config.PrePublishProfile) == "" {
		return nil
	}
	digest := ""
	if approval.PrePublish != nil {
		digest = approval.PrePublish.Digest
	}
	msg := fmt.Sprintf("pre-publish profile %s requested before pushing over %s", approval.Config.PrePublishProfile, factorySeedShortSHA(e.ExpectedBase))
	if digest != "" {
		msg += " (" + digest + ")"
	}
	return &FactoryEvent{At: now, Kind: "prepush_started", EffectID: e.ID, Message: msg}
}

// factoryRunPrePushForPush runs whichever pre-push check the approval in force
// selected — an approved verification profile when one is named, otherwise the
// project's legacy configured command — in the checkout the push is about to
// send. It records what the check produced on out and answers whether the push
// must stop.
func (f *factoryEffects) factoryRunPrePushForPush(ctx context.Context, item FactoryItem, e FactoryEffect, worker FactoryWorker, dir, base, head, tree string, out *FactoryOutcome) bool {
	approval := factoryPrePushApproval(item)
	if approval == nil || dir == "" {
		return false
	}
	if approval.Config.PrePublishProfile != "" {
		return f.factoryRunPrePublishProfile(ctx, item, e, worker, dir, base, head, tree, approval, out)
	}
	return factoryRunPrePushForPush(ctx, item, dir, base, out)
}

// factoryRunPrePublishProfile runs the frozen verification profile against the
// exact committed candidate and maps its typed evidence onto the pre-push
// outcome: a passed run lets the push proceed, a failed test returns
// prepush_failed with the bounded diagnostic for the same round, and timeout,
// setup failure, interruption or changed/unavailable evidence returns
// prepush_unavailable with the host-side reason.
func (f *factoryEffects) factoryRunPrePublishProfile(ctx context.Context, item FactoryItem, e FactoryEffect, worker FactoryWorker, dir, base, head, tree string, approval *FactoryApproval, out *FactoryOutcome) bool {
	profile := approval.PrePublish
	name := approval.Config.PrePublishProfile
	profileArgv := func() []string {
		if profile != nil && len(profile.Argv) > 0 {
			return append([]string(nil), profile.Argv...)
		}
		return []string{name}
	}
	evFor := func(verdict, exitReason, diagnostic string) FactoryVerificationEvidence {
		now := time.Now().UTC()
		return FactoryVerificationEvidence{
			ItemID: item.ID, EffectID: e.ID, ApprovalRevision: approval.Revision,
			Phase: "prepublish", Profile: name, ProfileDigest: profileDigestOf(profile),
			BaseSHA: base, HeadSHA: head, TreeSHA: tree,
			Verdict: verdict, ExitReason: exitReason,
			Diagnostic: tailString(diagnostic, factoryPrePushOutputLimit),
			StartedAt:  now, FinishedAt: now,
		}
	}
	stopUnavailable := func(ev FactoryVerificationEvidence, reason string) bool {
		out.PrePush = &FactoryPrePush{Command: profileArgv(), DurationMillis: ev.DurationMillis, Passed: false, Evidence: &ev}
		out.StopReason = factoryPrePushUnavailable
		out.Error = reason
		out.Confirmed = true
		return true
	}
	if profile == nil || profile.Name != name || strings.TrimSpace(profile.Digest) == "" || !profile.Available {
		return stopUnavailable(evFor("unavailable", "unavailable", "the approval has no frozen verification profile descriptor"), "the approval has no frozen verification profile descriptor")
	}
	// The exact committed candidate is read from the owned checkout when the
	// caller did not already have it, so the check and the push bind to one
	// head and tree.
	if (head == "" || tree == "") && f.git != nil && dir != "" {
		if curHead, curTree, _, _, err := f.git.state(ctx, dir); err == nil {
			if head == "" {
				head = curHead
			}
			if tree == "" {
				tree = curTree
			}
		}
	}
	if base == "" || head == "" || tree == "" {
		return stopUnavailable(evFor("unavailable", "setup_failed", "the checked candidate is unknown"), "the checked candidate is unknown; nothing was pushed")
	}
	ev, err := f.verifyPrePublish(ctx, item, e, worker, profile, base, head, tree)
	if err != nil {
		reason := "pre-publish check unavailable: " + err.Error()
		return stopUnavailable(evFor("unavailable", "unavailable", reason), tailsanitize(reason, factoryPrePushOutputLimit))
	}
	ev.Diagnostic = tailString(ev.Diagnostic, factoryPrePushOutputLimit)
	if !factoryPrePublishEvidenceMatches(ev, item, e, approval, base, head, tree) {
		stale := evFor("unavailable", factoryVerificationStaleEvidence,
			"the verification evidence does not match the checked candidate; nothing was pushed")
		return stopUnavailable(stale, stale.Diagnostic)
	}
	rec := &FactoryPrePush{
		Command:        profileArgv(),
		DurationMillis: ev.DurationMillis,
		Passed:         ev.Verdict == verificationVerdictPassed,
		Evidence:       &ev,
	}
	out.PrePush = rec
	switch ev.Verdict {
	case verificationVerdictPassed:
		// Bind the push to the candidate the check proved: the checkout must
		// still be at exactly that head and tree, or nothing is pushed.
		if f.git != nil && dir != "" {
			curHead, curTree, _, _, stateErr := f.git.state(ctx, dir)
			if stateErr != nil || curHead != head || curTree != tree {
				stale := evFor("unavailable", factoryVerificationStaleEvidence,
					"the checkout changed after the pre-publish check; nothing was pushed")
				return stopUnavailable(stale, stale.Diagnostic)
			}
		}
		return false
	case verificationVerdictFailed:
		out.StopReason = factoryPrePushFailed
		out.Output = tailString(ev.Diagnostic, factoryPrePushOutputLimit)
		out.Confirmed = true
		return true
	case verificationVerdictTimedOut:
		reason := ev.Diagnostic
		if strings.TrimSpace(reason) == "" {
			reason = "the pre-publish check timed out before it finished"
		}
		out.StopReason = factoryPrePushUnavailable
		out.Error = reason
		out.Confirmed = true
		return true
	case verificationVerdictInterrupted:
		out.StopReason = factoryPrePushUnavailable
		out.Error = "the pre-publish check was interrupted; nothing was pushed"
		out.Confirmed = true
		return true
	default:
		reason := ev.Diagnostic
		if strings.TrimSpace(reason) == "" {
			reason = "the pre-publish check could not run on this host"
		}
		out.StopReason = factoryPrePushUnavailable
		out.Error = reason
		out.Confirmed = true
		return true
	}
}

const (
	verificationVerdictPassed        = "passed"
	verificationVerdictFailed        = "failed"
	verificationVerdictTimedOut      = "timed_out"
	verificationVerdictInterrupted   = "interrupted"
	factoryVerificationStaleEvidence = "stale_evidence"
)

func profileDigestOf(p *FactoryPrePublishProfile) string {
	if p == nil {
		return ""
	}
	return p.Digest
}

func tailsanitize(s string, limit int) string {
	s = strings.ToValidUTF8(s, "?")
	s = strings.ReplaceAll(s, "\x00", "")
	return tailString(strings.TrimSpace(s), limit)
}

// factoryPrePublishEvidenceMatches reports whether a result is bound to the
// exact input identity the bridge asked for: the same item, effect, approval
// revision, frozen profile digest and committed base/head/tree. Evidence from a
// mutable or wrong checkout is never accepted as this candidate's result.
func factoryPrePublishEvidenceMatches(ev FactoryVerificationEvidence, item FactoryItem, e FactoryEffect, approval *FactoryApproval, base, head, tree string) bool {
	if approval == nil || approval.PrePublish == nil {
		return false
	}
	return ev.ItemID == item.ID &&
		ev.EffectID == e.ID &&
		ev.ApprovalRevision == approval.Revision &&
		ev.Profile == approval.PrePublish.Name &&
		ev.ProfileDigest == approval.PrePublish.Digest &&
		ev.BaseSHA == base &&
		ev.HeadSHA == head &&
		ev.TreeSHA == tree
}

// factoryRoundPrePushPassed records a check that ran and passed on the round and
// in the item's timeline (design C4, decision 6): a round that was checked and
// pushed is a different round from one that was never checked, and both of the
// factory's pushes say the same thing about it.
func factoryRoundPrePushPassed(i *FactoryItem, now time.Time, effectID string, outcome FactoryOutcome) {
	if outcome.PrePush == nil || len(i.Rounds) == 0 {
		return
	}
	rec := *outcome.PrePush
	rec.Passed = true
	// The count starts again at nothing: it is failures in a row.
	rec.Failures = 0
	i.Rounds[len(i.Rounds)-1].PrePush = &rec
	i.History = append(i.History, FactoryEvent{At: now, Kind: "prepush_passed", EffectID: effectID,
		Message: fmt.Sprintf("the pre-push check %s passed in %s", factoryPrePushLabel(rec), factoryPrePushDurationText(rec.DurationMillis))})
}

// factoryPrePushCountRestarts reports whether a person answered this round's
// pre-push failures since the last one.
//
// A retry is where "in a row" starts again (journal-size design J3): the
// decision a person has just answered must not be raised again by the next
// single failure, and the repair the person asked for gets the chance it was
// granted. Without this the count that stopped the item at three carries on
// into the retry, so the first failure afterwards is reported as a fourth in a
// row and stops the item before the implementer has done any work (design C4).
func factoryPrePushCountRestarts(i FactoryItem) bool {
	for n := len(i.History) - 1; n >= 0; n-- {
		switch i.History[n].Kind {
		case "prepush_failed":
			// The failure the count is behind, with no answer after it.
			return false
		case "requested_repair":
			// The person's answer: everything before it is behind the count.
			return true
		}
	}
	return false
}

// factoryValidatePrePushCheck refuses a check that could not run as stated.
//
// The three refusals are the ones a project can only find out too late: a check
// with no command to run, a bound past the ceiling, and a relative program that
// leaves the checkout it is supposed to run in. Everything else about the check
// is the host's business, and a command that is not there is a question for a
// person at publish time rather than a configuration error (design C5).
func factoryValidatePrePushCheck(c *FactoryPrePushCheck) error {
	if c == nil {
		return nil
	}
	if len(c.Command) == 0 {
		return factoryInputRefusal("config.prePushCheck.command", "the check names no command")
	}
	if strings.TrimSpace(c.Command[0]) == "" {
		return factoryInputRefusal("config.prePushCheck.command", "the check names an empty program")
	}
	if c.TimeoutSeconds < 0 || c.TimeoutSeconds > factoryPrePushMaxTimeout {
		return factoryInputRefusal("config.prePushCheck.timeoutSeconds", fmt.Sprintf("the timeout must be between 0 and %d seconds", factoryPrePushMaxTimeout))
	}
	for n, arg := range c.Command {
		if n > 0 && strings.ContainsRune(arg, '\x00') {
			return factoryInputRefusal("config.prePushCheck.command", "an argument contains a NUL byte")
		}
	}
	if prog := c.Command[0]; !filepath.IsAbs(prog) {
		// A relative program runs inside the checkout, so it must stay there:
		// "../deploy.sh" would run something the item's own diff never showed.
		cleaned := filepath.Clean(prog)
		if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
			return factoryInputRefusal("config.prePushCheck.command", "a relative program must stay inside the checkout")
		}
	}
	for _, name := range c.Env {
		if strings.TrimSpace(name) == "" {
			return factoryInputRefusal("config.prePushCheck.env", "an environment name is empty")
		}
		if strings.ContainsRune(name, '=') {
			// Names only: a value here would be a secret in the journal.
			return factoryInputRefusal("config.prePushCheck.env", "an environment entry carries a value; name the variable only")
		}
	}
	return nil
}

// factoryPrePushTimeout is the bound the check runs under: what the project
// asked for, or the default.
func factoryPrePushTimeout(c *FactoryPrePushCheck) time.Duration {
	n := c.TimeoutSeconds
	if n <= 0 {
		n = factoryPrePushDefaultTimeout
	}
	if n > factoryPrePushMaxTimeout {
		// Ingest refuses a bound past the ceiling, so this only catches a journal
		// that did not come through validation: the bound still holds, rather than
		// a hand-edited setting running for a day.
		n = factoryPrePushMaxTimeout
	}
	return time.Duration(n) * time.Second
}

// factoryPrePushResult is what one run of a check produced. Unrunnable is set
// only for a command that could not be started at all — it is not there, or it
// is not executable — which is a question for a person rather than a failure
// the implementer should be asked to repair (design C5).
type factoryPrePushResult struct {
	Ran        bool
	Passed     bool
	Unrunnable bool
	Reason     string
	Output     string
	Duration   time.Duration
}

// prepushOutput keeps the last limit bytes written to it, so a check that floods
// its output cannot grow the bridge's memory: the child's pipe is drained and
// only a bounded window of it is held, which is the same text tailString cuts
// out of the whole stream (design C4).
//
// exec writes a command's stdout and stderr through one pipe and one goroutine
// when both are this same writer, but the lock makes the bound hold whatever a
// caller wires up.
type prepushOutput struct {
	mu    sync.Mutex
	buf   []byte
	limit int
}

func newPrePushOutput(limit int) *prepushOutput {
	if limit < 0 {
		limit = 0
	}
	return &prepushOutput{limit: limit}
}

func (o *prepushOutput) Write(p []byte) (int, error) {
	n := len(p)
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.limit == 0 {
		return n, nil
	}
	if n >= o.limit {
		// This write alone fills the window: what came before cannot matter.
		o.buf = append(o.buf[:0], p[n-o.limit:]...)
		return n, nil
	}
	if drop := len(o.buf) + n - o.limit; drop > 0 {
		o.buf = append(o.buf[:0], o.buf[drop:]...)
	}
	o.buf = append(o.buf, p...)
	return n, nil
}

// text is what the check produced, as far as the window holds it.
func (o *prepushOutput) text() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return string(o.buf)
}

// factoryRunPrePushCheck runs the check in dir with base in MARSHAL_CHECK_BASE.
//
// The environment is the host's own, so the command finds the toolchains the
// host has, plus every variable the project named — read from the host, never
// from the configuration — and the base the round stands on.
func factoryRunPrePushCheck(ctx context.Context, dir string, c *FactoryPrePushCheck, base string) factoryPrePushResult {
	if c == nil {
		return factoryPrePushResult{}
	}
	if len(c.Command) == 0 || strings.TrimSpace(c.Command[0]) == "" {
		// Every ingest path refuses this, so reaching it means a journal that did
		// not come through validation. A check with nothing to run cannot run,
		// which is a person's question rather than the implementer's (design C5).
		return factoryPrePushResult{Unrunnable: true, Reason: "the pre-push check names no command"}
	}
	program := c.Command[0]
	if !filepath.IsAbs(program) {
		program = filepath.Join(dir, program)
	}
	// A command that is not there, or is not executable, cannot run at all: that
	// is a decision for a person, not another repair round (design C5).
	if err := factoryPrePushProgramUsable(program); err != nil {
		return factoryPrePushResult{Unrunnable: true, Reason: err.Error()}
	}
	runCtx, cancel := context.WithTimeout(ctx, factoryPrePushTimeout(c))
	defer cancel()
	cmd := exec.CommandContext(runCtx, program, c.Command[1:]...)
	cmd.Dir = dir
	cmd.Env = factoryPrePushEnv(c.Env, base)
	// The command never reads the person's terminal, and a check that waits for
	// input is a hang, not a question.
	cmd.Stdin = nil
	// The deadline has to reach what the script started, not just the script:
	// see configurePrePushCheck.
	configurePrePushCheck(cmd)
	// The output is captured through a bounded tail rather than by
	// CombinedOutput: a check a project may run for an hour, from a project that
	// logs heavily, must not grow the bridge's memory for the whole run. Only the
	// last factoryPrePushOutputLimit bytes are ever held, and the pipe stays
	// drained so a flooding child is never blocked either.
	out := newPrePushOutput(factoryPrePushOutputLimit)
	cmd.Stdout = out
	cmd.Stderr = out
	start := time.Now()
	err := cmd.Run()
	elapsed := time.Since(start)
	res := factoryPrePushResult{Ran: true, Duration: elapsed}
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		// A timeout is a failure, never a pass: nothing was proven.
		res.Output = tailString(out.text()+factoryPrePushTimeoutNote, factoryPrePushOutputLimit)
		return res
	}
	if err != nil {
		res.Output = tailString(out.text(), factoryPrePushOutputLimit)
		return res
	}
	res.Passed = true
	return res
}

// factoryPrePushDurationText is how long a check took, as the item's activity
// states it.
func factoryPrePushDurationText(ms int64) string {
	if ms <= 0 {
		return "under a millisecond"
	}
	return (time.Duration(ms) * time.Millisecond).String()
}

// factoryPrePushProgramUsable reports why a program cannot be started, or nil
// when it can. It is the difference between "the check failed" and "the check
// could not run", which the factory answers differently.
func factoryPrePushProgramUsable(program string) error {
	info, err := os.Stat(program)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("the pre-push check %q is not there", program)
		}
		return fmt.Errorf("the pre-push check %q cannot be read: %v", program, err)
	}
	if info.IsDir() {
		return fmt.Errorf("the pre-push check %q is a directory", program)
	}
	if info.Mode().Perm()&0o111 == 0 {
		return fmt.Errorf("the pre-push check %q is not executable", program)
	}
	return nil
}

// factoryPrePushEnv is the host's environment plus the variables the project
// named, read from the host, plus the base the round stands on.
//
// A named variable the host does not have is set empty rather than refused: the
// project said the check reads it, and a check that treats an empty value as
// missing is the project's own rule to make.
func factoryPrePushEnv(names []string, base string) []string {
	host := os.Environ()
	env := make([]string, 0, len(host)+len(names)+1)
	for _, entry := range host {
		name, _, ok := strings.Cut(entry, "=")
		if ok && name == factoryPrePushTypedEnv {
			// The isolated verification runner's typed-result marker is never
			// inherited by a legacy configured command: its exit statuses keep
			// their original meaning regardless of the daemon's environment.
			continue
		}
		env = append(env, entry)
	}
	for _, name := range names {
		if name == factoryPrePushTypedEnv {
			// A project naming the marker does not get it either: it belongs
			// to the isolated runner alone.
			continue
		}
		if _, ok := os.LookupEnv(name); ok {
			// The host already supplies it, and it is already in env.
			continue
		}
		env = append(env, name+"=")
	}
	return append(env, factoryPrePushBaseEnv+"="+base)
}
