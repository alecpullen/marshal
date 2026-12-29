package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"marshal/internal/redact"
	"marshal/internal/tools/registry"
)

// Observation describes one settled invocation. Nil pointers mean unknown.
type Observation struct {
	Step         int
	Tool         string
	Dir          string
	Workspace    string
	Args         json.RawMessage
	Env          map[string]string
	Paths        []string
	Started      bool
	Completed    bool
	Success      bool
	ContextKnown bool
	HookWrite    bool
	Exit         *int
	Duration     *time.Duration
}

// Check retains the observed outcome, even after a later pass.
type Check struct {
	Step        int
	Tool        string
	Command     string
	Dir         string
	Outcome     string
	Duration    *time.Duration
	Exit        *int
	Outstanding bool
	Superseded  bool
}

// Change records a mutation, including those with unknown paths.
type Change struct {
	Step  int
	Paths []string
	Hook  bool
}

// Evidence is an immutable redacted view. Nil freshness means uncertain.
type Evidence struct {
	Changes       []Change
	Checks        []Check
	Status        string
	AfterLastEdit *bool
}

// Check outcomes recorded in the view. An incomplete invocation is kept as
// its own row and can neither satisfy verification nor clear a failure.
const (
	outcomePassed     = "passed"
	outcomeFailed     = "failed"
	outcomeIncomplete = "incomplete"
)

// Turn evidence status values, in priority order.
const (
	statusFailed        = "failed"
	statusUnverified    = "unverified"
	statusPassed        = "passed"
	statusNotApplicable = "not_applicable"
)

// turnEvidence owns one ordered ledger under a mutex. Zero value starts empty.
type turnEvidence struct {
	mu   sync.Mutex
	view Evidence
	keys []string // checkIdentity per Checks row; private, never displayed

	seq             int // monotonic observation sequence under mu
	lastChangeSeq   int
	lastChangeStep  int
	lastAttemptSeq  int
	lastAttemptStep int
	// uncertain records that workspace comparison failed, so freshness can
	// never be claimed as a definite value for the remainder of the turn.
	uncertain bool
}

// observe appends one fact, or ignores an irrelevant invocation.
func (e *turnEvidence) observe(o Observation) {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()

	e.seq++
	seq := e.seq

	spec, isCheck := checkSpecFor(o)
	key := ""
	if isCheck {
		key = checkIdentity(o)
	}
	isChange, paths := observationChange(o)

	// An inseparable check+mutation cannot certify the write it made: it is
	// recorded as stale for this attempt (its own change shares the step and
	// sequence, so it never advances freshness) and it cannot clear an earlier
	// failure. A later clean pass is unaffected.
	inseparable := isCheck && isChange
	if isChange {
		e.view.Changes = append(e.view.Changes, Change{
			Step:  o.Step,
			Paths: redactPaths(paths),
			Hook:  o.HookWrite,
		})
		e.lastChangeSeq = seq
		e.lastChangeStep = o.Step
	}
	if isCheck {
		outcome := observationOutcome(o)
		chk := Check{
			Step:     o.Step,
			Tool:     o.Tool,
			Command:  redact.Secrets(spec.display),
			Dir:      redact.Secrets(o.Dir),
			Outcome:  outcome,
			Duration: copyDuration(o.Duration),
			Exit:     copyInt(o.Exit),
		}
		if outcome == outcomePassed && key != "" && !inseparable {
			for i := range e.view.Checks {
				if i < len(e.keys) && e.keys[i] == key && e.view.Checks[i].Outstanding {
					e.view.Checks[i].Outstanding = false
					e.view.Checks[i].Superseded = true
				}
			}
		}
		if outcome == outcomeFailed {
			chk.Outstanding = true
		}
		e.view.Checks = append(e.view.Checks, chk)
		e.keys = append(e.keys, key)
		if outcome == outcomePassed || outcome == outcomeFailed {
			e.lastAttemptSeq = seq
			e.lastAttemptStep = o.Step
		}
	}
	e.recomputeLocked()
}

// setUncertain marks freshness unknown for the remainder of the turn.
func (e *turnEvidence) setUncertain() {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.uncertain = true
	e.recomputeLocked()
}

// snapshot returns a deep copy, never aliasing mutable slices or pointers.
func (e *turnEvidence) snapshot() Evidence {
	if e == nil {
		return Evidence{Status: statusNotApplicable}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	out := Evidence{Status: e.view.Status}
	if out.Status == "" {
		out.Status = statusNotApplicable
	}
	if e.view.AfterLastEdit != nil {
		b := *e.view.AfterLastEdit
		out.AfterLastEdit = &b
	}
	if len(e.view.Changes) > 0 {
		out.Changes = make([]Change, len(e.view.Changes))
		for i, c := range e.view.Changes {
			out.Changes[i] = Change{Step: c.Step, Hook: c.Hook, Paths: append([]string(nil), c.Paths...)}
		}
	}
	if len(e.view.Checks) > 0 {
		out.Checks = make([]Check, len(e.view.Checks))
		for i, c := range e.view.Checks {
			out.Checks[i] = Check{
				Step:        c.Step,
				Tool:        c.Tool,
				Command:     c.Command,
				Dir:         c.Dir,
				Outcome:     c.Outcome,
				Duration:    copyDuration(c.Duration),
				Exit:        copyInt(c.Exit),
				Outstanding: c.Outstanding,
				Superseded:  c.Superseded,
			}
		}
	}
	return out
}

// recomputeLocked derives the summary status and freshness from the ledger.
// Callers hold e.mu.
func (e *turnEvidence) recomputeLocked() {
	outstanding := false
	for _, c := range e.view.Checks {
		if c.Outstanding {
			outstanding = true
			break
		}
	}
	// An attempt must follow the latest known change. A check in the same
	// step as a change may have begun before the write, so it does not count
	// as fresh either. An uncertain comparison makes freshness unknown: the
	// view reports a nil pointer and never claims the tree passed.
	fresh := !e.uncertain && e.lastAttemptSeq > e.lastChangeSeq && e.lastAttemptStep > e.lastChangeStep
	hasChanges := len(e.view.Changes) > 0
	hasCompleted := e.lastAttemptSeq > 0

	switch {
	case outstanding:
		e.view.Status = statusFailed
	case e.uncertain:
		// Unknown freshness is never a clean classification: an unverifiable
		// workspace reports unverified ahead of passed and not_applicable.
		e.view.Status = statusUnverified
	case hasChanges && !fresh:
		e.view.Status = statusUnverified
	case hasCompleted && fresh:
		e.view.Status = statusPassed
	default:
		e.view.Status = statusNotApplicable
	}

	if e.uncertain {
		e.view.AfterLastEdit = nil
	} else {
		b := fresh
		e.view.AfterLastEdit = &b
	}
}

// observationOutcome classifies one settled invocation. Nonzero exit fails
// even when the handler returned no error; a missing exit never turns a
// handler failure into a success.
func observationOutcome(o Observation) string {
	if !o.Started || !o.Completed {
		return outcomeIncomplete
	}
	if o.Exit != nil && *o.Exit != 0 {
		return outcomeFailed
	}
	if !o.Success {
		return outcomeFailed
	}
	return outcomePassed
}

type checkSpec struct {
	subject string // exact shell command bytes or canonical structured JSON
	display string // safe human-facing label, redacted only for the view
}

// checkSpecFor reports whether o is a verification invocation and returns
// its identity subject plus display label. Dry runs, folded edit diagnostics
// and unrelated shell calls are not checks.
func checkSpecFor(o Observation) (checkSpec, bool) {
	switch o.Tool {
	case "shell.run":
		args := string(o.Args)
		if !looksLikeVerificationCommand(args) {
			return checkSpec{}, false
		}
		cmd, ok := shellCommandField(args)
		if !ok {
			return checkSpec{}, false
		}
		return checkSpec{subject: cmd, display: cmd}, true
	case "test.run":
		canonical, m, ok := canonicalArgsObject(o.Args)
		if !ok {
			return checkSpec{}, false
		}
		cmd, _ := m["command"].(string)
		if cmd != "" && isDryRun.MatchString(quotedSpanStrip.ReplaceAllString(cmd, "")) {
			return checkSpec{}, false
		}
		display := cmd
		if display == "" {
			display = "test.run"
		}
		return checkSpec{subject: canonical, display: display}, true
	default:
		return checkSpec{}, false
	}
}

// canonicalArgsObject decodes one JSON object with number precision intact
// and returns a canonical encoding with stable object key order. Empty or
// null arguments normalise to {}. Anything that is not a JSON object is
// invalid and yields no match.
func canonicalArgsObject(args json.RawMessage) (string, map[string]any, bool) {
	trimmed := bytes.TrimSpace(args)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "{}", map[string]any{}, true
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return "", nil, false
	}
	m, ok := v.(map[string]any)
	if !ok {
		return "", nil, false
	}
	canonical, err := json.Marshal(m)
	if err != nil {
		return "", nil, false
	}
	return string(canonical), m, true
}

// checkIdentity returns an opaque comparison key, empty if ambiguous (unknown
// context, invalid arguments or an unresolved directory). Two ambiguous
// checks never match.
func checkIdentity(o Observation) string {
	if !o.ContextKnown {
		return ""
	}
	spec, ok := checkSpecFor(o)
	if !ok {
		return ""
	}
	dir := o.Dir
	if dir == "" || !filepath.IsAbs(dir) {
		return ""
	}
	workspace := o.Workspace
	if workspace == "" || !filepath.IsAbs(workspace) {
		return ""
	}
	dir = filepath.Clean(dir)
	workspace = filepath.Clean(workspace)

	h := sha256.New()
	writeTupleLen(h, o.Tool)
	writeTupleLen(h, spec.subject)
	writeTupleLen(h, dir)
	writeTupleLen(h, workspace)
	envKeys := make([]string, 0, len(o.Env))
	for k := range o.Env {
		envKeys = append(envKeys, k)
	}
	sort.Strings(envKeys)
	writeTupleLen(h, fmt.Sprintf("%d", len(envKeys)))
	for _, k := range envKeys {
		writeTupleLen(h, k)
		writeTupleLen(h, o.Env[k])
	}
	return hex.EncodeToString(h.Sum(nil))
}

func writeTupleLen(h interface{ Write([]byte) (int, error) }, s string) {
	fmt.Fprintf(h, "%d:", len(s))
	h.Write([]byte(s))
}

// observationChange reports whether o is a recorded mutation and which
// paths it touched (possibly none when unknown). A read never arms; a failed
// edit with no observed changes never arms either.
func observationChange(o Observation) (bool, []string) {
	if o.HookWrite {
		if o.Completed && o.Success {
			return true, append([]string(nil), o.Paths...)
		}
		return false, nil
	}
	if o.Completed && len(o.Paths) > 0 {
		// An actual observed write, even when the handler later reported an
		// error: the files really changed.
		return true, append([]string(nil), o.Paths...)
	}
	if !o.Completed || !o.Success {
		return false, nil
	}
	if mutationOf(categorize(o.Tool), string(o.Args)) != mutKnown {
		return false, nil
	}
	return true, deriveChangedPaths(o)
}

// deriveChangedPaths recovers the paths a file mutation targeted from its
// arguments when the tool result did not report them.
func deriveChangedPaths(o Observation) []string {
	if len(o.Args) == 0 {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(o.Args, &m); err != nil {
		return nil
	}
	return changedFilesForTool(o.Tool, m)
}

func redactPaths(paths []string) []string {
	if len(paths) == 0 {
		return nil
	}
	out := make([]string, len(paths))
	for i, p := range paths {
		out[i] = redact.Secrets(p)
	}
	return out
}

func copyInt(p *int) *int {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func copyDuration(p *time.Duration) *time.Duration {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// resetTurnEvidence starts an empty ledger for a new user turn.
func (r *Runner) resetTurnEvidence() {
	r.evidenceMu.Lock()
	r.evidence = &turnEvidence{view: Evidence{Status: statusNotApplicable}}
	r.evidenceMu.Unlock()
}

// observeEvidence records one settled invocation in the current turn's ledger.
func (r *Runner) observeEvidence(o Observation) {
	r.evidenceMu.Lock()
	e := r.evidence
	r.evidenceMu.Unlock()
	if e != nil {
		e.observe(o)
	}
}

// markEvidenceUncertain records that workspace comparison failed, so the turn
// never claims a clean or verified tree.
func (r *Runner) markEvidenceUncertain() {
	r.evidenceMu.Lock()
	e := r.evidence
	r.evidenceMu.Unlock()
	e.setUncertain()
}

// evidenceSnapshot returns an isolated copy of the current turn's evidence.
func (r *Runner) evidenceSnapshot() Evidence {
	r.evidenceMu.Lock()
	e := r.evidence
	r.evidenceMu.Unlock()
	return e.snapshot()
}

// observationFor builds the settled observation for one executed tool call.
func (r *Runner) observationFor(ctx context.Context, toolName string, args json.RawMessage, argsMap map[string]interface{}, result registry.ToolResult, execErr error, started time.Time) Observation {
	dir, workspace := "", ""
	if r.State != nil {
		dir = r.State.WorkingDir
		workspace = r.State.EnsureWorkspaceRoot().ActiveRoot
		if workspace == "" {
			workspace = dir
		}
	}
	contextKnown := dir != "" && filepath.IsAbs(dir) && workspace != "" && filepath.IsAbs(workspace)
	didStart, completed, exit := observationSettlement(toolName, result, execErr, ctx)
	var duration *time.Duration
	if completed {
		d := time.Since(started)
		duration = &d
	}
	return Observation{
		Step:         int(r.curStep),
		Tool:         toolName,
		Dir:          dir,
		Workspace:    workspace,
		Args:         append(json.RawMessage(nil), args...),
		Env:          observationEnv(argsMap),
		Paths:        append([]string(nil), result.FilesChanged...),
		Started:      didStart,
		Completed:    completed,
		Success:      execErr == nil && result.Error == "",
		ContextKnown: contextKnown,
		Exit:         exit,
		Duration:     duration,
	}
}

// observationSettlement decides whether one invocation started and ran to a
// settled outcome. A managed command's ToolResult carries its execution
// record: a command still running in the background (an explicit background
// launch or an expired foreground wait) is incomplete, a startup failure
// never started, and a stopped or cancelled command did not settle. A
// shell-capable handler that failed without producing any result never got as
// far as launching its command.
func observationSettlement(toolName string, result registry.ToolResult, execErr error, ctx context.Context) (started, completed bool, exit *int) {
	started = true
	completed = observationCompleted(ctx, execErr)
	exit = copyInt(result.CommandExitCode)

	if ex, ok := commandExecutionOf(result); ok {
		switch {
		case ex.Outcome == "startup_failure":
			started, completed = false, false
		case ex.Outcome == "stopped" || ex.Outcome == "shutdown":
			// A stopped or cancelled command never reached its own outcome.
			completed = false
		case !terminalCommandState(ex.State):
			// Still running (or stopping) when the call returned.
			completed = false
		}
		if exit == nil {
			exit = copyInt(ex.ExitCode)
		}
		return started, completed, exit
	}

	if isShellTool(toolName) && execErr != nil && emptyToolResult(result) {
		// Argument validation, a rejected wait and a launch that failed before
		// the process started all return an empty result with an error.
		started, completed = false, false
	}
	return started, completed, exit
}

// commandExecutionOf reads the structured command-execution record a managed
// command tool attaches to its result. Absent or undecodable notices are not a
// managed command record.
func commandExecutionOf(result registry.ToolResult) (registry.CommandExecution, bool) {
	if result.Notice == nil {
		return registry.CommandExecution{}, false
	}
	return registry.DecodeCommandExecution(result.Notice)
}

// terminalCommandState reports whether a managed command's recorded state is a
// settled lifecycle state ("completed", "failed", "timed_out", "killed").
func terminalCommandState(state string) bool {
	switch state {
	case "completed", "failed", "timed_out", "killed":
		return true
	}
	return false
}

// emptyToolResult reports whether a handler returned nothing at all: no
// output, no exit, no changed paths and no notice. The managed command tools
// return this shape only when nothing was launched.
func emptyToolResult(result registry.ToolResult) bool {
	return result.Summary == "" &&
		result.Content == "" &&
		result.Error == "" &&
		len(result.FilesChanged) == 0 &&
		result.CommandExitCode == nil &&
		result.Notice == nil &&
		len(result.Symbols) == 0 &&
		len(result.Images) == 0
}

// observationCompleted reports whether a handler invocation ran to settlement.
// Cancellation (including steering) leaves a check incomplete rather than a
// failed attempt; an ordinary command failure still completed.
func observationCompleted(ctx context.Context, execErr error) bool {
	if execErr == nil {
		return true
	}
	if steeringStopped(ctx, execErr) ||
		errors.Is(execErr, context.Canceled) ||
		errors.Is(execErr, context.DeadlineExceeded) ||
		ctx.Err() != nil {
		return false
	}
	return true
}

// observationEnv extracts explicit environment overrides from tool arguments.
func observationEnv(argsMap map[string]interface{}) map[string]string {
	raw, ok := argsMap["env"]
	if !ok {
		return nil
	}
	m, ok := raw.(map[string]interface{})
	if !ok || len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		if s, ok := v.(string); ok {
			out[k] = s
			continue
		}
		if encoded, err := json.Marshal(v); err == nil {
			out[k] = string(encoded)
		} else {
			out[k] = fmt.Sprint(v)
		}
	}
	return out
}
