package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"unicode/utf8"

	"marshal/internal/redact"
)

// Input is one lifecycle event. Paths and Step are internal context used for
// matching and activity; they are never serialized into the hook payload.
type Input struct {
	Version          int             `json:"version"`
	Event            string          `json:"event"`
	SessionID        string          `json:"session_id,omitempty"`
	WorkDir          string          `json:"work_dir,omitempty"`
	ToolName         string          `json:"tool_name,omitempty"`
	ProposedResponse string          `json:"proposed_response,omitempty"`
	TurnIndex        *int            `json:"turn_index,omitempty"`
	Args             json.RawMessage `json:"args,omitempty"`
	Result           *Result         `json:"result,omitempty"`
	Changes          *Changes        `json:"changes,omitempty"`
	Verification     *Verification   `json:"verification,omitempty"`
	Continuation     *Continuation   `json:"continuation,omitempty"`
	Paths            []string        `json:"-"`
	Step             int             `json:"-"`
}

// Result describes one executed tool call.
type Result struct {
	Success       bool     `json:"success"`
	DurationMS    *int64   `json:"duration_ms,omitempty"`
	ExitCode      *int     `json:"exit_code,omitempty"`
	Error         string   `json:"error,omitempty"`
	Output        string   `json:"output,omitempty"`
	ModifiedFiles []string `json:"modified_files,omitempty"`
}

// Changes is the turn's known change set at proposed completion.
type Changes struct {
	ModifiedFiles []string `json:"modified_files"`
	LastStep      *int     `json:"last_step,omitempty"`
}

// Verification is the projected verification evidence at proposed completion.
type Verification struct {
	Status        string  `json:"status"`
	AfterLastEdit *bool   `json:"after_last_edit,omitempty"`
	Checks        []Check `json:"checks,omitempty"`
}

// Check is one verification-shaped attempt.
type Check struct {
	Tool        string `json:"tool,omitempty"`
	Command     string `json:"command,omitempty"`
	Directory   string `json:"directory,omitempty"`
	Outcome     string `json:"outcome,omitempty"`
	Step        int    `json:"step,omitempty"`
	DurationMS  *int64 `json:"duration_ms,omitempty"`
	ExitCode    *int   `json:"exit_code,omitempty"`
	Outstanding bool   `json:"outstanding"`
	Superseded  bool   `json:"superseded"`
}

// Continuation is the shared completion-continuation budget state.
type Continuation struct {
	Used  int `json:"used"`
	Limit int `json:"limit"`
}

// Execution is the captured result of one external hook invocation.
type Execution struct {
	Stdout         []byte
	Stderr         []byte
	StdoutOverflow bool
	StderrOverflow bool
	ExitCode       *int
}

// Executor runs one external hook entry with the v1 process limits.
type Executor interface {
	Run(context.Context, Entry, []byte) (Execution, error)
}

// ErrInactive reports that an entry stopped being active between matching and
// execution. Evaluate skips it without applying its failure policy.
var ErrInactive = errors.New("hook no longer active")

func payload(e Entry, in Input) ([]byte, error) {
	access := effectiveAccess(e)
	version := in.Version
	if version == 0 {
		version = 1
	}
	m := map[string]any{
		"version": version,
		"event":   in.Event,
	}
	if in.SessionID != "" {
		m["session_id"] = in.SessionID
	}
	if in.TurnIndex != nil {
		m["turn_index"] = *in.TurnIndex
	}
	if in.WorkDir != "" {
		m["work_dir"] = in.WorkDir
	}

	// Legacy completion entries receive only the old context fields plus
	// version — never the draft.
	if e.Legacy && in.Event == EventTurnEnd {
		return json.Marshal(m)
	}

	switch in.Event {
	case EventPreToolUse, EventPostToolUse, EventPostToolUseFailure:
		if in.ToolName != "" {
			m["tool_name"] = in.ToolName
		}
		if len(in.Args) > 0 {
			args, err := buildArgs(in.Args, access)
			if err != nil {
				return nil, err
			}
			if args != nil {
				m["args"] = args
			}
		}
		if in.Event != EventPreToolUse && in.Result != nil {
			m["result"] = buildResult(in.Result, access)
		}
	case EventTurnEnd:
		if in.Changes != nil {
			m["changes"] = buildChanges(in.Changes)
		}
		if in.Verification != nil {
			m["verification"] = buildVerification(in.Verification)
		}
		if in.Continuation != nil {
			m["continuation"] = map[string]any{
				"used":  in.Continuation.Used,
				"limit": in.Continuation.Limit,
			}
		}
		if access == "full" && in.ProposedResponse != "" {
			m["proposed_response"] = in.ProposedResponse
		}
	default:
		return nil, fmt.Errorf("unsupported hook event %q", in.Event)
	}
	return json.Marshal(m)
}

var summaryPathKeys = []string{
	"path", "paths", "file", "files", "file_path", "file_paths",
	"directory", "workdir", "cwd", "target", "targets",
}

func buildArgs(raw json.RawMessage, access string) (any, error) {
	var parsed any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("invalid args: %w", err)
	}
	obj, ok := parsed.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("args must be a JSON object")
	}
	if access == "full" {
		return obj, nil
	}
	out := map[string]any{}
	for _, key := range summaryPathKeys {
		v, ok := obj[key]
		if !ok {
			continue
		}
		switch val := v.(type) {
		case string:
			out[key] = redact.Secrets(val)
		case []any:
			list := make([]string, 0, len(val))
			for _, item := range val {
				if s, ok := item.(string); ok {
					list = append(list, redact.Secrets(s))
				}
			}
			out[key] = list
		}
	}
	if v, ok := obj["command"]; ok {
		if s, ok := v.(string); ok {
			out["command"] = redact.Secrets(s)
		}
	}
	return out, nil
}

func buildResult(r *Result, access string) map[string]any {
	out := map[string]any{"success": r.Success}
	if r.DurationMS != nil {
		out["duration_ms"] = *r.DurationMS
	}
	if r.ExitCode != nil {
		out["exit_code"] = *r.ExitCode
	}
	if r.Error != "" {
		out["error"] = redact.Secrets(r.Error)
	}
	if len(r.ModifiedFiles) > 0 {
		out["modified_files"] = append([]string{}, r.ModifiedFiles...)
	}
	if access == "full" && r.Output != "" {
		out["output"] = r.Output
	}
	return out
}

func buildChanges(c *Changes) map[string]any {
	out := map[string]any{
		"modified_files": append([]string{}, c.ModifiedFiles...),
	}
	if c.LastStep != nil {
		out["last_step"] = *c.LastStep
	}
	return out
}

func buildVerification(v *Verification) map[string]any {
	out := map[string]any{"status": v.Status}
	if v.AfterLastEdit != nil {
		out["after_last_edit"] = *v.AfterLastEdit
	}
	if len(v.Checks) > 0 {
		checks := make([]map[string]any, 0, len(v.Checks))
		for _, c := range v.Checks {
			cm := map[string]any{
				"outstanding": c.Outstanding,
				"superseded":  c.Superseded,
			}
			if c.Tool != "" {
				cm["tool"] = c.Tool
			}
			if c.Command != "" {
				cm["command"] = redact.Secrets(c.Command)
			}
			if c.Directory != "" {
				cm["directory"] = c.Directory
			}
			if c.Outcome != "" {
				cm["outcome"] = c.Outcome
			}
			if c.Step != 0 {
				cm["step"] = c.Step
			}
			if c.DurationMS != nil {
				cm["duration_ms"] = *c.DurationMS
			}
			if c.ExitCode != nil {
				cm["exit_code"] = *c.ExitCode
			}
			checks = append(checks, cm)
		}
		out["checks"] = checks
	}
	return out
}

// validateJSONValue checks that data is exactly one valid UTF-8 JSON value
// with no duplicate object keys anywhere and no trailing content.
func validateJSONValue(data []byte) error {
	if !utf8.Valid(data) {
		return errors.New("response is not valid UTF-8")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := walkJSONValue(dec, 0); err != nil {
		return err
	}
	if tok, err := dec.Token(); err != io.EOF {
		if err == nil {
			return fmt.Errorf("trailing JSON value %v after response object", tok)
		}
		return fmt.Errorf("trailing data after response object: %w", err)
	}
	return nil
}

func walkJSONValue(dec *json.Decoder, depth int) error {
	if depth > 100 {
		return errors.New("JSON nesting too deep")
	}
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	d, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	switch d {
	case '{':
		seen := map[string]bool{}
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return err
			}
			key, ok := kt.(string)
			if !ok {
				return errors.New("invalid object key")
			}
			if seen[key] {
				return fmt.Errorf("duplicate field %q", key)
			}
			seen[key] = true
			if err := walkJSONValue(dec, depth+1); err != nil {
				return err
			}
		}
		end, err := dec.Token()
		if err != nil {
			return err
		}
		if end != json.Delim('}') {
			return errors.New("invalid JSON object")
		}
	case '[':
		for dec.More() {
			if err := walkJSONValue(dec, depth+1); err != nil {
				return err
			}
		}
		end, err := dec.Token()
		if err != nil {
			return err
		}
		if end != json.Delim(']') {
			return errors.New("invalid JSON array")
		}
	default:
		return fmt.Errorf("unexpected JSON delimiter %q", d)
	}
	return nil
}

func decode(e Entry, stdout []byte) (Output, error) {
	if !utf8.Valid(stdout) {
		return Output{}, errors.New("response is not valid UTF-8")
	}
	trimmed := bytes.TrimSpace(stdout)
	if len(trimmed) == 0 {
		return Output{Decision: DecisionAllow}, nil
	}
	if trimmed[0] != '{' {
		return Output{}, errors.New("response must be a single JSON object")
	}
	if err := validateJSONValue(trimmed); err != nil {
		return Output{}, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &fields); err != nil {
		return Output{}, err
	}
	if len(fields) == 0 {
		return Output{Decision: DecisionAllow}, nil
	}
	out := Output{Decision: DecisionAllow}
	if raw, ok := fields["decision"]; ok {
		s, err := rawJSONString(raw, "decision")
		if err != nil {
			return Output{}, err
		}
		switch Decision(s) {
		case DecisionAllow, DecisionBlock, DecisionHalt:
			out.Decision = Decision(s)
		default:
			return Output{}, fmt.Errorf("unknown decision %q", s)
		}
	}
	if raw, ok := fields["reason"]; ok {
		s, err := rawJSONString(raw, "reason")
		if err != nil {
			return Output{}, err
		}
		out.Reason = s
	}
	if raw, ok := fields["message"]; ok {
		s, err := rawJSONString(raw, "message")
		if err != nil {
			return Output{}, err
		}
		out.Message = s
	}
	if raw, ok := fields["continue"]; ok {
		b, err := rawJSONBool(raw, "continue")
		if err != nil {
			return Output{}, err
		}
		out.Continue = b
	}
	if raw, ok := fields["rewrite"]; ok {
		r, err := rawJSONObject(raw, "rewrite")
		if err != nil {
			return Output{}, err
		}
		out.Rewrite = r
	}
	if err := validateOutput(e, entryEvent(e), out); err != nil {
		return Output{}, err
	}
	return out, nil
}

func rawJSONString(raw json.RawMessage, field string) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '"' {
		return "", fmt.Errorf("field %q must be a string", field)
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return "", fmt.Errorf("field %q must be a string: %v", field, err)
	}
	return s, nil
}

func rawJSONBool(raw json.RawMessage, field string) (bool, error) {
	trimmed := bytes.TrimSpace(raw)
	switch string(trimmed) {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, fmt.Errorf("field %q must be a boolean", field)
	}
}

func rawJSONObject(raw json.RawMessage, field string) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, fmt.Errorf("field %q must be a JSON object", field)
	}
	if err := validateJSONValue(trimmed); err != nil {
		return nil, fmt.Errorf("field %q: %v", field, err)
	}
	return append(json.RawMessage(nil), trimmed...), nil
}

// validateReplacementObject validates a rewrite/args replacement object.
func validateReplacementObject(raw json.RawMessage) error {
	_, err := rawJSONObject(raw, "rewrite")
	return err
}

// validateOutput enforces the v1 response shape: known decisions, required
// reasons/messages, strict action/event combinations and the full-access
// requirement for rewrites. It runs for native outputs too.
func validateOutput(e Entry, event string, out Output) error {
	switch out.Decision {
	case "", DecisionAllow:
	case DecisionBlock, DecisionHalt:
		if out.Reason == "" {
			return fmt.Errorf("decision %q requires a reason", out.Decision)
		}
		if event != "" && event != EventPreToolUse {
			return fmt.Errorf("decision %q is not allowed for event %s", out.Decision, event)
		}
		if out.Continue {
			return fmt.Errorf("decision %q cannot be combined with continue", out.Decision)
		}
	default:
		return fmt.Errorf("unknown decision %q", out.Decision)
	}
	if out.Continue {
		if out.Message == "" {
			return errors.New("continue requires a message")
		}
		if event != "" && event != EventTurnEnd {
			return fmt.Errorf("continue is not allowed for event %s", event)
		}
		if out.Decision == DecisionBlock || out.Decision == DecisionHalt {
			return errors.New("continue cannot be combined with a denial")
		}
	}
	if len(out.Rewrite) > 0 {
		if err := validateReplacementObject(out.Rewrite); err != nil {
			return err
		}
		if event != "" && event != EventPreToolUse {
			return fmt.Errorf("rewrite is not allowed for event %s", event)
		}
		if out.Decision == DecisionBlock || out.Decision == DecisionHalt {
			return errors.New("rewrite cannot be combined with a denial")
		}
		if out.Continue {
			return errors.New("rewrite cannot be combined with continue")
		}
		if effectiveAccess(e) != "full" {
			return errors.New("rewrite requires data_access = full")
		}
	}
	return nil
}

// processExecutor runs external hooks via sh -c with the same bounds as the
// legacy runner: scrubbed environment, own process group, bounded capture and
// bounded wait after the group is killed.
type processExecutor struct{}

func (processExecutor) Run(ctx context.Context, e Entry, payload []byte) (Execution, error) {
	return runProcess(ctx, e.Dir, e.Definition.Command, payload)
}

// ProcessExecutor is the standard external hook executor.
type ProcessExecutor = processExecutor

func runProcess(ctx context.Context, dir, command string, payload []byte) (Execution, error) {
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = scrubHookEnv(os.Environ())
	setHookProcessGroup(cmd)
	cmd.Cancel = func() error { return killHookProcessGroup(cmd) }
	cmd.WaitDelay = hookWaitDelay

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return Execution{}, err
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return Execution{}, err
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return Execution{}, err
	}
	if err := cmd.Start(); err != nil {
		return Execution{}, err
	}

	stdinErrCh := make(chan error, 1)
	go func() {
		defer func() { _ = stdin.Close() }()
		if payload != nil {
			if _, err := stdin.Write(payload); err != nil && !isBrokenPipe(err) {
				stdinErrCh <- err
				return
			}
		}
		stdinErrCh <- nil
	}()

	stdout := &limitedBuffer{max: maxHookOutputBytes}
	stderr := &limitedBuffer{max: maxHookOutputBytes}
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _ = io.Copy(stderr, stderrPipe)
		}()
		_, _ = io.Copy(stdout, stdoutPipe)
		<-done
	}()

	select {
	case <-drained:
	case <-ctx.Done():
		_ = killHookProcessGroup(cmd)
		_ = stdoutPipe.Close()
		_ = stderrPipe.Close()
		<-drained
	}

	waitErr := cmd.Wait()
	encodeErr := <-stdinErrCh

	res := Execution{
		Stdout:         append([]byte(nil), stdout.bytes()...),
		Stderr:         append([]byte(nil), stderr.bytes()...),
		StdoutOverflow: stdout.truncated,
		StderrOverflow: stderr.truncated,
	}
	if cmd.ProcessState != nil {
		if code := cmd.ProcessState.ExitCode(); code >= 0 {
			c := code
			res.ExitCode = &c
		}
	}

	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return res, fmt.Errorf("hook timed out: %w", ctx.Err())
		}
		return res, ctx.Err()
	}
	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			return res, fmt.Errorf("hook exited with status %d", exitErr.ExitCode())
		}
		return res, waitErr
	}
	if encodeErr != nil {
		return res, encodeErr
	}
	return res, nil
}

func truncateUTF8(s string, max int, marker string) string {
	if len(s) <= max {
		return s
	}
	marker = redact.Secrets(marker)
	limit := max - len(marker)
	if limit <= 0 {
		// Degenerate: the marker alone must fit; take a valid prefix.
		cut := max
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		return s[:cut]
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + marker
}

// formatHookReason keeps reasons single-line and redacted for diagnostics.
func formatHookReason(s string) string {
	s = redact.Secrets(s)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.TrimSpace(s)
}

var _ Executor = processExecutor{}
