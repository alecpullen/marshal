package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"marshal/internal/app/config"
	"marshal/internal/hooks"
	"marshal/internal/redact"
	"marshal/internal/tools/registry"
)

// HookEngine builds a fresh authority-bound engine for one evaluation. It
// never falls back to a legacy runner after a failure.
type HookEngine func(context.Context) (*hooks.Engine, error)

// builtinHookMetadata returns the metadata for the two compiled native
// reliability checks. The handlers read only the event's recorded facts.
func builtinHookMetadata() []hooks.Metadata {
	return []hooks.Metadata{
		{
			ID:                "verification-reminder",
			Name:              "Verification reminder",
			Description:       "Ask for a relevant check or an explanation when known changes have no later completed check.",
			Category:          "verification",
			Event:             hooks.EventTurnEnd,
			Behaviour:         "corrective",
			OnError:           "warn",
			Activation:        "known changes without a subsequent completed check",
			Silence:           "no known changes, or a completed check after the last change",
			Default:           true,
			Commands:          false,
			Writes:            false,
			Settings:          []string{"enabled"},
			InterventionLimit: 1,
		},
		{
			ID:                "unresolved-verification-failures",
			Name:              "Unresolved verification failures",
			Description:       "Identify outstanding failed checks and ask the agent to address or report them.",
			Category:          "verification",
			Event:             hooks.EventTurnEnd,
			Behaviour:         "corrective",
			OnError:           "warn",
			Activation:        "at least one outstanding failed check",
			Silence:           "no outstanding failed check",
			Default:           true,
			Commands:          false,
			Writes:            false,
			Settings:          []string{"enabled"},
			InterventionLimit: 1,
		},
	}
}

// resolveHookEngine is the single construction seam for hook evaluation. A
// disabled runner evaluates nothing; a production runner uses its installed
// builder; a direct runner falls back to the compiled native handlers with no
// external commands. Legacy injected HookRunner fakes are adapted into the
// same engine rather than dispatched on a second path.
func (r *Runner) resolveHookEngine(ctx context.Context) (*hooks.Engine, error) {
	if r.HooksDisabled {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.HookEngine != nil {
		engine, err := r.HookEngine(ctx)
		if err != nil {
			return nil, err
		}
		if engine == nil {
			return nil, errors.New("hook engine unavailable")
		}
		return engine, nil
	}
	if r.HookRunner != nil {
		return legacyAdapterEngine(r), nil
	}
	return r.nativeHookEngine(ctx)
}

// hookRouteGateCell is a reload-surviving holder for the resolved route
// preset's explicit legacy verification_gate preference. The runner's hook
// engine closure reads it; copyReloadable carries the pointer from the
// rebuilt runner to the live one, so SetLegacyRouteGate on the live runner is
// what both see after a config reload.
type hookRouteGateCell struct {
	mu   sync.Mutex
	gate *bool
}

func (c *hookRouteGateCell) set(gate *bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if gate == nil {
		c.gate = nil
		return
	}
	v := *gate
	c.gate = &v
}

func (c *hookRouteGateCell) get() *bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gate == nil {
		return nil
	}
	v := *c.gate
	return &v
}

// routeGateCell returns this runner's shared route-gate holder, creating it
// on first use.
func (r *Runner) routeGateCell() *hookRouteGateCell {
	r.hookMu.Lock()
	defer r.hookMu.Unlock()
	if r.legacyRouteGate == nil {
		r.legacyRouteGate = &hookRouteGateCell{}
	}
	return r.legacyRouteGate
}

// SetLegacyRouteGate records the resolved route preset's explicit legacy
// verification_gate preference for this turn.
func (r *Runner) SetLegacyRouteGate(gate *bool) {
	r.routeGateCell().set(gate)
}

// RouteVerificationGate returns a copy of the resolved route preset's explicit
// legacy verification_gate preference for the current turn, or nil.
func (r *Runner) RouteVerificationGate() *bool {
	return r.routeGateCell().get()
}

// RouteGateReader returns a stable reader for this runner's legacy route
// verification_gate preference. It is safe to retain inside a hook engine
// closure across a config reload: copyReloadable carries the shared cell to
// the live runner, so a preference the live runner records is what the reader
// sees.
func (r *Runner) RouteGateReader() func() *bool {
	return r.routeGateCell().get
}

// nativeHookEngine builds the direct-runner engine: compiled built-ins with
// no external commands and no live configuration builder.
func (r *Runner) nativeHookEngine(ctx context.Context) (*hooks.Engine, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	native := BuiltinHooks()
	root := "."
	if r.State != nil && r.State.WorkingDir != "" {
		root = r.State.WorkingDir
	}
	routeGate := r.RouteVerificationGate()
	var layers []config.HookLayer
	if routeGate != nil {
		v := *routeGate
		layers = []config.HookLayer{{Source: "global", VerificationGate: &v}}
	}
	cat := hooks.Resolve(layers, native, nil, true, root, root)
	return &hooks.Engine{Catalog: cat, Native: native}, nil
}

// legacyAdapterEngine presents a legacy injected HookRunner as native
// handlers inside the single registry engine.
func legacyAdapterEngine(r *Runner) *hooks.Engine {
	preMeta := hooks.Metadata{
		ID: "legacy-pre", Name: "legacy pre_tool_use", Event: hooks.EventPreToolUse,
		Behaviour: "automation", Default: true, OnError: "warn", Commands: true, InterventionLimit: 1,
	}
	turnMeta := hooks.Metadata{
		ID: "legacy-turn-end", Name: "legacy turn_end", Event: hooks.EventTurnEnd,
		Behaviour: "corrective", Default: true, OnError: "warn", Commands: true, InterventionLimit: 1,
	}
	pre := hooks.Native{Metadata: preMeta, Handle: func(ctx context.Context, in hooks.Input) (hooks.Output, error) {
		turnIndex := 0
		if in.TurnIndex != nil {
			turnIndex = *in.TurnIndex
		}
		out, err := r.HookRunner.RunPreToolUse(ctx, hooks.PreToolUseInput{
			Event:     hooks.EventPreToolUse,
			ToolName:  in.ToolName,
			Args:      append(json.RawMessage(nil), in.Args...),
			SessionID: in.SessionID,
			TurnIndex: turnIndex,
			WorkDir:   in.WorkDir,
		})
		if out.Decision == hooks.DecisionBlock || out.Decision == hooks.DecisionHalt {
			if out.Reason == "" {
				if err != nil {
					out.Reason = err.Error()
				} else if out.Decision == hooks.DecisionBlock {
					out.Reason = "blocked by legacy hook"
				} else {
					out.Reason = "halted by legacy hook"
				}
			}
			return out, nil
		}
		if err != nil {
			return out, err
		}
		return out, nil
	}}
	turn := hooks.Native{Metadata: turnMeta, Handle: func(ctx context.Context, in hooks.Input) (hooks.Output, error) {
		turnIndex := 0
		if in.TurnIndex != nil {
			turnIndex = *in.TurnIndex
		}
		return r.HookRunner.RunTurnEnd(ctx, hooks.TurnEndInput{
			Event:     hooks.EventTurnEnd,
			SessionID: in.SessionID,
			TurnIndex: turnIndex,
			WorkDir:   in.WorkDir,
		})
	}}
	entries := []hooks.Entry{
		{
			Key:        hooks.Key{Source: "builtin", ID: preMeta.ID},
			Meta:       preMeta,
			Definition: config.HookDefinition{Event: hooks.EventPreToolUse, DataAccess: "full", OnError: "block"},
			Enabled:    true,
			Active:     true,
			Legacy:     true,
		},
		{
			Key:        hooks.Key{Source: "builtin", ID: turnMeta.ID},
			Meta:       turnMeta,
			Definition: config.HookDefinition{Event: hooks.EventTurnEnd, OnError: "block"},
			Enabled:    true,
			Active:     true,
		},
	}
	return &hooks.Engine{
		Catalog: hooks.Catalog{Entries: entries, Enabled: true, Limit: 1, Visibility: "normal"},
		Native:  []hooks.Native{pre, turn},
	}
}

// BuiltinHooks returns fresh descriptors and deterministic handlers with no
// side effects.
func BuiltinHooks() []hooks.Native {
	meta := builtinHookMetadata()
	return []hooks.Native{
		{
			Metadata: meta[0],
			Handle:   builtinVerificationReminder,
		},
		{
			Metadata: meta[1],
			Handle:   builtinUnresolvedFailures,
		},
	}
}

// builtinVerificationReminder fires when the turn recorded a known change and
// no completed check followed the latest change. It reads only the event's
// change and verification facts.
func builtinVerificationReminder(ctx context.Context, in hooks.Input) (hooks.Output, error) {
	if err := ctx.Err(); err != nil {
		return hooks.Output{}, err
	}
	if in.Changes == nil {
		return hooks.Output{}, nil
	}
	hasChange := len(in.Changes.ModifiedFiles) > 0 || in.Changes.LastStep != nil
	if !hasChange {
		return hooks.Output{}, nil
	}
	fresh := false
	if in.Verification != nil && in.Verification.AfterLastEdit != nil {
		// Freshness is decided by the evidence ledger. A nil AfterLastEdit
		// means freshness is unknown (for example after a failed workspace
		// comparison), which is not fresh: never re-derive freshness from
		// check rows here.
		fresh = *in.Verification.AfterLastEdit
	}
	if fresh {
		return hooks.Output{}, nil
	}
	what := "the changed files"
	if len(in.Changes.ModifiedFiles) > 0 {
		what = strings.Join(in.Changes.ModifiedFiles, ", ")
	}
	msg := fmt.Sprintf("You changed %s this turn but have not completed a relevant check after the last change. Run a relevant check (for example test.run or a test/build command) or explain in your final answer why it cannot run.", what)
	return hooks.Output{Continue: true, Message: msg}, nil
}

// builtinUnresolvedFailures fires while any check row is outstanding. It names
// the failing checks without asserting what caused them.
func builtinUnresolvedFailures(ctx context.Context, in hooks.Input) (hooks.Output, error) {
	if err := ctx.Err(); err != nil {
		return hooks.Output{}, err
	}
	if in.Verification == nil {
		return hooks.Output{}, nil
	}
	var names []string
	for _, c := range in.Verification.Checks {
		if !c.Outstanding || c.Superseded {
			continue
		}
		name := strings.TrimSpace(c.Command)
		if name == "" {
			name = strings.TrimSpace(c.Tool)
		}
		if name == "" {
			name = "check"
		}
		if c.ExitCode != nil {
			name = fmt.Sprintf("%s (exit %d)", name, *c.ExitCode)
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		return hooks.Output{}, nil
	}
	msg := fmt.Sprintf("These checks are recorded as failing and have not been resolved: %s. Address the failures or report them in your final answer.", strings.Join(names, "; "))
	return hooks.Output{Continue: true, Message: msg}, nil
}

// trackedExecutor wraps only real command invocations so partial writes are
// observed even when the command fails. It never dispatches hooks recursively.
type trackedExecutor struct {
	runner *Runner
	next   hooks.Executor
}

func (x trackedExecutor) Run(ctx context.Context, e hooks.Entry, input []byte) (hooks.Execution, error) {
	if x.next == nil {
		return hooks.Execution{}, errors.New("hook executor unavailable")
	}
	r := x.runner
	if r == nil || r.State == nil {
		return x.next.Run(ctx, e, input)
	}
	// Overlapping hook commands would attribute one command's workspace
	// writes to the other, so a runner serializes its external launches.
	r.hookExecMu.Lock()
	defer r.hookExecMu.Unlock()
	root := r.workspaceRoot()
	before, beforeErr := scanWorkspaceFiles(root)
	baseline, baselineErr := r.hookBaselineHash(ctx)

	ex, runErr := x.next.Run(ctx, e, input)

	after, afterErr := scanWorkspaceFiles(root)
	comparisonErr := beforeErr
	if comparisonErr == nil {
		comparisonErr = afterErr
	}
	if comparisonErr == nil {
		comparisonErr = baselineErr
	}
	var changed []string
	if beforeErr == nil && afterErr == nil {
		changed = diffWorkspaceFiles(before, after)
	}
	diffText := ""
	if r.Snapshotter != nil && baseline != "" {
		diff, diffErr := r.Snapshotter.Diff(ctx, baseline)
		if diffErr != nil {
			if comparisonErr == nil {
				comparisonErr = diffErr
			}
		} else {
			diffText = diff
		}
	}
	if comparisonErr != nil {
		if r.State != nil {
			r.State.ClearToolCache()
		}
		if r.CacheInvalidator != nil {
			r.CacheInvalidator()
		}
		r.markEvidenceUncertain()
		r.addHookNote(fmt.Sprintf("warning: hook %s workspace comparison failed; file state is uncertain: %v", e.ID, comparisonErr))
	}
	if len(changed) > 0 {
		// A hook action's write is observed as a hook write even when the
		// command itself failed: the files really changed.
		r.observeEvidence(Observation{
			Step:         int(r.curStep),
			Tool:         "hook",
			Dir:          root,
			Workspace:    root,
			Started:      true,
			Completed:    true,
			Success:      true,
			ContextKnown: true,
			HookWrite:    true,
			Paths:        changed,
		})
		if r.State != nil {
			r.State.ClearToolCache()
		}
		if r.CacheInvalidator != nil {
			r.CacheInvalidator()
		}
		if r.RecordHookWrite != nil {
			r.RecordHookWrite(root, changed)
		}
		r.hookMu.Lock()
		r.hookWriteSeq++
		r.hookMu.Unlock()
		r.addHookNote(fmt.Sprintf("harness note: hook %s changed workspace files: %s", e.ID, strings.Join(changed, ", ")))
		if diffText != "" {
			r.addHookNote("workspace diff since the turn baseline:\n" + diffText)
		}
	}
	return ex, runErr
}

func (r *Runner) addHookNote(note string) {
	note = strings.TrimSpace(note)
	if note == "" {
		return
	}
	r.hookNotesMu.Lock()
	r.hookNotes = append(r.hookNotes, note)
	r.hookNotesMu.Unlock()
}

func (r *Runner) drainHookNotes() []string {
	r.hookNotesMu.Lock()
	defer r.hookNotesMu.Unlock()
	if len(r.hookNotes) == 0 {
		return nil
	}
	out := append([]string(nil), r.hookNotes...)
	r.hookNotes = nil
	return out
}

// hookBaselineHash captures the turn's rollback baseline once, lazily. A
// previous baseline is reused so an earlier backup is never overwritten.
func (r *Runner) hookBaselineHash(ctx context.Context) (string, error) {
	if r.Snapshotter == nil {
		return "", nil
	}
	r.hookBaselineMu.Lock()
	defer r.hookBaselineMu.Unlock()
	if r.hookBaseline != "" {
		return r.hookBaseline, nil
	}
	hash, err := r.Snapshotter.Track(ctx)
	if err != nil {
		return "", err
	}
	if hash != "" {
		r.hookBaseline = hash
	}
	return hash, nil
}

func scanWorkspaceFiles(root string) (map[string]string, error) {
	if root == "" {
		return nil, errors.New("no workspace root")
	}
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			// A single unreadable entry (a permission-denied path, a vanished
			// build output) must not make the whole comparison fail and mark
			// every hook run's turn uncertain.
			return nil
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		sum := sha256.Sum256(data)
		out[filepath.ToSlash(rel)] = hex.EncodeToString(sum[:])
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func diffWorkspaceFiles(before, after map[string]string) []string {
	var changed []string
	for p, h := range before {
		if after[p] != h {
			changed = append(changed, p)
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			changed = append(changed, p)
		}
	}
	sort.Strings(changed)
	return changed
}

// resetHookTurn clears the per-turn hook continuation state and activity. It
// runs once at the start of each user turn; compaction and retries never reset
// it.
func (r *Runner) resetHookTurn() {
	r.hookMu.Lock()
	r.hookState = hooks.State{}
	r.hookActivity = nil
	r.hookLimit = 1
	r.hookWriteSeq = 0
	r.pendingProposal = nil
	r.hookTurnID = ""
	r.hookTurnUserMsgID = 0
	r.hookTurnRevision = 0
	r.hookMu.Unlock()
	r.hookNotesMu.Lock()
	r.hookNotes = nil
	r.hookNotesMu.Unlock()
	r.hookBaselineMu.Lock()
	r.hookBaseline = ""
	r.hookBaselineMu.Unlock()
}

// hookBatchNeedsSerial reports whether this runner's hook engine can launch
// external commands for tool events. A native-only engine never runs commands
// and never scans the workspace, so tool batches keep their parallelism; an
// engine with an active external entry must serialize command-capable
// batches so hook side-effect accounting cannot race.
func (r *Runner) hookBatchNeedsSerial(ctx context.Context) bool {
	if r.HooksDisabled {
		return false
	}
	eng, err := r.resolveHookEngine(ctx)
	if err != nil || eng == nil {
		// Conservative: if the engine cannot be inspected, keep batches
		// serial rather than risk racing an external hook.
		return true
	}
	for _, entry := range eng.Catalog.Entries {
		if entry.Active && entry.Source != "builtin" {
			return true
		}
	}
	return false
}

// hookInput converts the turn's ledger into an immutable v1 input. Draft prose
// is never read.
func (r *Runner) hookInput(event string) hooks.Input {
	in := hooks.Input{Version: 1, Event: event, Step: int(r.curStep)}
	if r.State != nil {
		in.SessionID = r.State.SessionID()
		turnIndex := r.State.TurnIndex()
		in.TurnIndex = &turnIndex
		in.WorkDir = r.workspaceRoot()
	}
	if event != hooks.EventTurnEnd {
		return in
	}
	ev := r.evidenceSnapshot()
	changes := hooks.Changes{ModifiedFiles: []string{}}
	seen := map[string]bool{}
	var lastStep *int
	for _, c := range ev.Changes {
		for _, p := range c.Paths {
			if !seen[p] {
				seen[p] = true
				changes.ModifiedFiles = append(changes.ModifiedFiles, p)
			}
		}
		step := c.Step
		if lastStep == nil || step > *lastStep {
			lastStep = &step
		}
	}
	if len(ev.Changes) > 0 && lastStep != nil {
		changes.LastStep = lastStep
	}
	verification := hooks.Verification{Status: ev.Status}
	if ev.AfterLastEdit != nil {
		v := *ev.AfterLastEdit
		verification.AfterLastEdit = &v
	}
	for _, c := range ev.Checks {
		verification.Checks = append(verification.Checks, hooks.Check{
			Tool:        c.Tool,
			Command:     c.Command,
			Directory:   c.Dir,
			Outcome:     c.Outcome,
			Step:        c.Step,
			DurationMS:  durationMillis(c.Duration),
			ExitCode:    copyInt(c.Exit),
			Outstanding: c.Outstanding,
			Superseded:  c.Superseded,
		})
	}
	r.hookMu.Lock()
	used := r.hookState.Used
	limit := r.hookLimit
	r.hookMu.Unlock()
	if limit <= 0 {
		limit = 1
	}
	in.Changes = &changes
	in.Verification = &verification
	in.Continuation = &hooks.Continuation{Used: used, Limit: limit}
	return in
}

func durationMillis(d *time.Duration) *int64 {
	if d == nil {
		return nil
	}
	v := d.Milliseconds()
	return &v
}

// evaluateHooks builds a fresh engine and returns one decision. A setup or
// cancellation error is returned before any dispatch applies it.
func (r *Runner) evaluateHooks(ctx context.Context, in hooks.Input) (hooks.Report, error) {
	if err := ctx.Err(); err != nil {
		return hooks.Report{}, err
	}
	engine, err := r.resolveHookEngine(ctx)
	if err != nil {
		return hooks.Report{}, err
	}
	if engine == nil {
		return hooks.Report{}, nil
	}
	if engine.Executor != nil {
		if _, ok := engine.Executor.(trackedExecutor); !ok {
			engine.Executor = trackedExecutor{runner: r, next: engine.Executor}
		}
	}
	limit := engine.Catalog.Limit
	if limit <= 0 {
		limit = 1
	}
	r.hookMu.Lock()
	used := r.hookState.Used
	r.hookLimit = limit
	r.hookMu.Unlock()
	in.Version = 1
	if in.Continuation == nil {
		in.Continuation = &hooks.Continuation{Used: used, Limit: limit}
	} else {
		in.Continuation.Used = used
		in.Continuation.Limit = limit
	}
	report := engine.Evaluate(ctx, in, r.hookStateSnapshot())
	r.hookMu.Lock()
	r.hookActivity = append(r.hookActivity, report.Activity...)
	r.hookMu.Unlock()
	if err := ctx.Err(); err != nil {
		return report, err
	}
	if report.Cancelled {
		return report, context.Canceled
	}
	return report, nil
}

// toolTargetPaths resolves the tool arguments' candidate paths to
// workspace-relative slash-separated names using the tool's own target logic.
func (r *Runner) toolTargetPaths(toolName string, args json.RawMessage) []string {
	if len(args) == 0 {
		return nil
	}
	var m map[string]interface{}
	if err := json.Unmarshal(args, &m); err != nil {
		return nil
	}
	raw := referencedPathsForTool(toolName, m)
	if len(raw) == 0 {
		return nil
	}
	root := r.workspaceRoot()
	if root == "" && r.State != nil {
		root = r.State.WorkingDir
	}
	var out []string
	seen := map[string]bool{}
	for _, p := range raw {
		if p == "" {
			continue
		}
		abs := p
		if !filepath.IsAbs(abs) && root != "" {
			abs = filepath.Join(root, p)
		}
		if root == "" {
			abs = filepath.Clean(abs)
		}
		rel := filepath.ToSlash(abs)
		if root != "" {
			if rp, err := filepath.Rel(root, abs); err == nil {
				if rp == ".." || strings.HasPrefix(rp, ".."+string(filepath.Separator)) {
					continue
				}
				rel = filepath.ToSlash(rp)
			}
		}
		if rel == "." || seen[rel] {
			continue
		}
		seen[rel] = true
		out = append(out, rel)
	}
	return out
}

// ResolveHookTargetPaths resolves tool arguments into workspace-relative
// slash-separated candidate paths for hook matching, including after a
// rewrite. It uses the same validated target logic as tool events.
func (r *Runner) ResolveHookTargetPaths(toolName string, args json.RawMessage) []string {
	return r.toolTargetPaths(toolName, args)
}

// enginePreToolUse evaluates the pre_tool_use event once for a call.
func (r *Runner) enginePreToolUse(ctx context.Context, toolName string, args json.RawMessage) (hooks.Report, error) {
	in := r.hookInput(hooks.EventPreToolUse)
	in.ToolName = toolName
	in.Args = append(json.RawMessage(nil), args...)
	in.Paths = r.toolTargetPaths(toolName, args)
	return r.evaluateHooks(ctx, in)
}

// firstFindingReason returns the first finding's redacted reason.
func firstFindingReason(report hooks.Report) string {
	for _, f := range report.Findings {
		if f.Failure != "" {
			return redact.Secrets(f.Failure)
		}
		if f.Output.Reason != "" {
			return redact.Secrets(f.Output.Reason)
		}
	}
	return ""
}

// emitPostToolUse sends exactly one post event after an actual handler
// return. Cancellation, cache hits and refusals never reach it.
func (r *Runner) emitPostToolUse(ctx context.Context, toolName string, args json.RawMessage, result registry.ToolResult, execErr error, started time.Time) (string, bool) {
	if !observationCompleted(ctx, execErr) {
		if r.HooksDisabled {
			return strings.Join(r.drainHookNotes(), "\n"), false
		}
		return "", false
	}
	if r.HooksDisabled {
		return strings.Join(r.drainHookNotes(), "\n"), false
	}
	beforeSeq := r.hookWriteCount()
	event := hooks.EventPostToolUse
	success := execErr == nil && result.Error == "" && (result.CommandExitCode == nil || *result.CommandExitCode == 0)
	if !success {
		event = hooks.EventPostToolUseFailure
	}
	in := r.hookInput(event)
	in.ToolName = toolName
	in.Args = append(json.RawMessage(nil), args...)
	in.Paths = r.toolTargetPaths(toolName, args)
	durationMS := time.Since(started).Milliseconds()
	errStr := result.Error
	if execErr != nil {
		errStr = execErr.Error()
	}
	output := result.Content
	if output == "" {
		output = result.Summary
	}
	in.Result = &hooks.Result{
		Success:       success,
		DurationMS:    &durationMS,
		ExitCode:      copyInt(result.CommandExitCode),
		Error:         errStr,
		Output:        output,
		ModifiedFiles: append([]string(nil), result.FilesChanged...),
	}
	report, err := r.evaluateHooks(ctx, in)
	if err != nil {
		notes := r.drainHookNotes()
		if ctx.Err() != nil {
			return strings.Join(notes, "\n"), r.hookWriteCount() > beforeSeq
		}
		warn := fmt.Sprintf("warning: hook %s failed: %s", event, redact.Secrets(err.Error()))
		if len(notes) > 0 {
			warn = strings.Join(append([]string{warn}, notes...), "\n")
		}
		return warn, r.hookWriteCount() > beforeSeq
	}
	parts := []string{}
	if report.Feedback != "" {
		parts = append(parts, report.Feedback)
	}
	parts = append(parts, r.drainHookNotes()...)
	return strings.Join(parts, "\n"), r.hookWriteCount() > beforeSeq
}

func (r *Runner) hookWriteCount() uint64 {
	r.hookMu.Lock()
	defer r.hookMu.Unlock()
	return r.hookWriteSeq
}

// attachHookFeedback labels and caps harness feedback on a tool result. It
// never enters the session transcript or history.
func attachHookFeedback(content, feedback string) string {
	feedback = strings.TrimSpace(feedback)
	if feedback == "" {
		return content
	}
	const maxFeedback = 4096
	label := "harness hook feedback (not a user request):\n"
	if len(label)+len(feedback) > maxFeedback {
		limit := maxFeedback - len(label)
		if limit < 0 {
			limit = 0
		}
		cut := limit
		for cut > 0 && !utf8.RuneStart(feedback[cut]) {
			cut--
		}
		feedback = feedback[:cut] + "\n… (truncated)"
	}
	if content == "" {
		return label + feedback
	}
	return content + "\n\n" + label + feedback
}

// engineHookAudit renders redacted activity and findings for the audit log.
func engineHookAudit(reports ...hooks.Report) []registry.HookMetadata {
	var out []registry.HookMetadata
	for _, rep := range reports {
		for _, a := range rep.Activity {
			out = append(out, registry.HookMetadata{
				Event:    a.Event,
				Decision: a.Category,
				Reason:   redact.Secrets(a.Reason),
			})
		}
		for _, f := range rep.Findings {
			m := registry.HookMetadata{Rewrote: len(f.Output.Rewrite) > 0}
			switch {
			case f.Failure != "":
				m.Decision = "error"
				m.Reason = redact.Secrets(f.Failure)
			case f.Output.Decision != "":
				m.Decision = string(f.Output.Decision)
				m.Reason = redact.Secrets(f.Output.Reason)
			case f.Output.Continue:
				m.Decision = "continue"
				m.Reason = redact.Secrets(f.Output.Message)
			default:
				m.Decision = "message"
				m.Reason = redact.Secrets(f.Output.Message)
			}
			out = append(out, m)
		}
	}
	return out
}

// hookActivitySnapshot returns a copy of the turn's recorded hook activity.
func (r *Runner) hookActivitySnapshot() []hooks.Activity {
	r.hookMu.Lock()
	defer r.hookMu.Unlock()
	return append([]hooks.Activity(nil), r.hookActivity...)
}
