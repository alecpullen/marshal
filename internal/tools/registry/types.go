package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"marshal/internal/llm/schema"
	"marshal/internal/progress"
)

type RiskLevel string

const (
	RiskReadOnly       RiskLevel = "read_only"
	RiskWorkspaceWrite RiskLevel = "workspace_write"
	RiskCommand        RiskLevel = "command"
	RiskNetwork        RiskLevel = "network"
	RiskDestructive    RiskLevel = "destructive"
	// RiskEnvironment marks commands that mutate state OUTSIDE the
	// working directory (build/package caches, global config, system
	// package managers). It always requires explicit approval, even in
	// auto-approve modes: those modes own the workspace, not the machine.
	RiskEnvironment RiskLevel = "environment"
)

func (r RiskLevel) Valid() bool {
	switch r {
	case RiskReadOnly, RiskWorkspaceWrite, RiskCommand, RiskNetwork, RiskDestructive, RiskEnvironment:
		return true
	default:
		return false
	}
}

// WorkspaceEffect is independent of approval risk. The zero value and unknown
// values retain the conservative workspace preflight for non-read-only tools.
type WorkspaceEffect uint8

const (
	WorkspaceEffectUnknown WorkspaceEffect = iota
	WorkspaceEffectSessionOnly
	// WorkspaceEffectManaged marks a tool whose handler owns the whole
	// workspace mutation it performs: it takes exact-root serialization
	// itself, admits the exact effect at its own mutation boundary, and
	// captures the snapshot of the root it will touch. The default root
	// preflight is skipped for it because that preflight is bound to the
	// parent's CURRENT root and would serialize on a lock the handler is
	// about to take — not because the tool is exempt from policy or from the
	// conversation end gate.
	WorkspaceEffectManaged
)

// ToolSourceMarshalStudio is the Source of a tool registered by the built-in
// Marshal Studio MCP client. It is provenance recorded at registration, never
// inferred from a tool's name: a configured MCP server could be called
// marshal-studio too.
const ToolSourceMarshalStudio = "marshal-studio"

type Tool struct {
	Name            string
	Description     string
	Schema          json.RawMessage
	Risk            RiskLevel
	WorkspaceEffect WorkspaceEffect
	Cacheable       bool
	Deferred        bool
	// Source is the provenance of a tool registered by a client rather than
	// by this build: what registered it, for a view that keeps or drops a
	// client's tools. Empty for a native tool.
	Source string
	// Internal tools are dispatchable by the runtime (envelope-mode patch
	// actions, role views that re-expose them) but are never offered to the
	// model: no tool definition, no prompt listing, no deferred announcement.
	Internal bool
	Handler  ToolHandler

	// ResolvePath resolves one path argument with this toolset's own rules —
	// its roots, its aliases and symlink resolution — for the operation write
	// selects. Policy target preparation, patch previews and retry hints use
	// it so they judge the file the tool would really touch rather than
	// whichever spelling the caller happened to use. Nil for a tool that takes
	// no path.
	ResolvePath func(context.Context, string, bool) (string, error)

	// PrepareCommand prepares the actual native command a call would run: the
	// normalized bytes, the exact directory and workspace, and the captured
	// launch environment. Policy evaluation and launch consume this one
	// preparation so they agree on what is about to execute. Nil for an
	// optional tool that runs no shell command.
	PrepareCommand CommandPreparer

	// OwnsAdmission leaves the opaque policy proof unconsumed for this tool:
	// dispatch attaches it to the handler's context and does not commit it, so
	// the handler can admit the exact effect at its own mutation boundary. Only
	// a tool whose workspace effect it serializes itself may set it; every
	// other tool keeps dispatch's ordinary admit-then-run path. It is a
	// statement about WHERE a proof is spent, never permission to skip policy,
	// approval or the conversation end gate.
	OwnsAdmission bool

	// PrepareEffect returns the deterministic key of the exact workspace effect
	// a call would apply. Dispatch computes it before policy evaluation and
	// fingerprints it with the rest of the call; the handler recomputes it under
	// the workspace lease and admits that one. A record, source or target that
	// changed in between therefore produces a different key, and the earlier
	// proof no longer describes the mutation. Nil for a tool with no such
	// effect.
	PrepareEffect func(context.Context, ToolCall) (string, error)

	// validator is the compiled form of Schema, built once by Register.
	// Shared by pointer through cloneTool: jsonschema.Schema is immutable
	// after compilation and safe for concurrent use.
	validator *Validator
}

// NeedsWorkspacePreflight reports whether snapshot and workspace serialization
// are needed. Session-only tools must provide their own state synchronization,
// and a managed tool owns exact-root serialization, admission and snapshotting
// itself — including the choice of WHICH root to protect, which the default
// preflight cannot know.
func (t Tool) NeedsWorkspacePreflight() bool {
	if t.Risk == RiskReadOnly {
		return false
	}
	switch t.WorkspaceEffect {
	case WorkspaceEffectSessionOnly, WorkspaceEffectManaged:
		return false
	}
	return true
}

type ToolCall struct {
	ID   string
	Name string
	Args json.RawMessage
}

type ToolHandler func(ctx context.Context, call ToolCall) (ToolResult, error)

// SymbolRef identifies one symbol a tool call touched.
//
// Line and Col are the position of the symbol's *name*, in LSP's 0-based
// convention, so a references query can be issued without re-deriving it.
// Resolved is false when the position could not be determined; consumers
// must then use the name for display only and must NOT issue a query — a
// query at a guessed position returns confidently wrong results.
type SymbolRef struct {
	File     string
	Name     string
	Kind     string // "function", "method", "type"
	Receiver string // e.g. "*Scanner"; empty for non-methods
	Line     int    // 0-based (LSP)
	Col      int    // 0-based
	Resolved bool
}

// ToolNotice is a structured, machine-readable companion to a tool result's
// human-readable footer. Kind is a stable string so consumers can switch on
// it without parsing Text.
type ToolNotice struct {
	Kind string         `json:"kind"`
	Text string         `json:"text"`
	Data map[string]any `json:"data,omitempty"`
}

const (
	NoticeOversizeFallback = "oversize_fallback"
	NoticeSliceTruncated   = "slice_truncated"
	NoticeZeroMatchCoach   = "zero_match_coach"
	NoticeCappedResults    = "capped_results"
	// NoticeContextClamped marks a parameter-validation clamp: the caller
	// asked for a context window outside the supported range and the tool
	// silently coerced it into range. Distinct from NoticeCappedResults,
	// which marks result-set truncation, so consumers can switch cleanly.
	NoticeContextClamped = "context_clamped"
	// NoticeRangeSwapped marks a parameter-validation swap: the caller passed
	// start_line > end_line and the tool exchanged them instead of erroring.
	// Same rationale as NoticeContextClamped — the intent is unambiguous, and a
	// hard error costs a round trip the model tends to repeat verbatim.
	NoticeRangeSwapped = "range_swapped"
	// NoticeCommandExecution marks a structured command-execution record: a
	// managed launch or wait continuation carries its execution identity,
	// origin call, attachment and (once settled) outcome in Data rather than
	// in prose. Its Text is deliberately empty — this is metadata, not
	// coaching — so no footer is appended to the model's tool result.
	NoticeCommandExecution = "command_execution"
)

// CommandExecutionKey is the ToolNotice.Data key holding the structured
// command-execution payload. One key keeps the data map forward-compatible:
// a consumer that does not know the key ignores the payload rather than
// misreading it.
const CommandExecutionKey = "execution"

// CommandExecutionVersion is the schema version written into every
// CommandExecution payload, so a later shape can be recognized rather than
// guessed at.
const CommandExecutionVersion = 1

// ExecutionAttachment is how the launching caller related to a command
// execution when its record was written. It mirrors native.Attachment — this
// package cannot import native, which imports it — and the values are the
// stable strings the payload and its consumers switch on.
type ExecutionAttachment string

const (
	// ExecutionAttachmentForeground means the launching caller was still
	// waiting for the command's outcome.
	ExecutionAttachmentForeground ExecutionAttachment = "foreground"
	// ExecutionAttachmentBackground means the caller stopped waiting and the
	// command continues as a detached job owned by the conversation service.
	ExecutionAttachmentBackground ExecutionAttachment = "background"
)

// CommandExecution is the structured, machine-readable record of one managed
// command execution: what was launched, who launched it and how it ended. It
// rides in ToolNotice.Data under CommandExecutionKey, which is what lets a
// continuation, its eventual completion, and a persisted audit row be paired
// by identity rather than by timestamp order — display job IDs alone repeat
// across resumes.
//
// Every field is optional except the identity ones. An empty StartedAt or
// ExitCode means "not known", never a zero-valued fact: a start-up failure has
// no exit code, and a running command has no end.
type CommandExecution struct {
	// Version is the payload schema version (CommandExecutionVersion).
	Version int `json:"version"`
	// ExecutionID is the manager's execution identity, stable across a
	// foreground wait that hands off to the background.
	ExecutionID string `json:"execution_id,omitempty"`
	// DisplayID is the user-facing job ID ("job-4"). It is not an identity:
	// it repeats in every process, so it is display and legacy-fallback only.
	DisplayID string `json:"display_id,omitempty"`
	// ConversationID is the owning conversation, which outlives the turn.
	ConversationID string `json:"conversation_id,omitempty"`
	// Actor is the parent agent, a named subagent, or a pipeline worker.
	Actor string `json:"actor,omitempty"`
	// TurnID, StepID and ToolCallID identify the originating call.
	TurnID     string `json:"turn_id,omitempty"`
	StepID     string `json:"step_id,omitempty"`
	ToolCallID string `json:"tool_call_id,omitempty"`
	// Cwd and Generation are the captured working directory and runtime
	// config generation at admission.
	Cwd        string `json:"cwd,omitempty"`
	Generation int    `json:"generation,omitempty"`
	// PID is the process identity, published when the process starts.
	PID int `json:"pid,omitempty"`
	// StartedAt is the admission time; EndedAt is the settlement time.
	StartedAt time.Time `json:"started_at,omitempty"`
	EndedAt   time.Time `json:"ended_at,omitempty"`
	// State is the lifecycle status ("running", "stopping", "completed",
	// "failed", "killed", "timed_out"); Outcome is the finer cause
	// ("nonzero_exit", "startup_failure", "stopped", "resource_limit", …).
	State   string `json:"state,omitempty"`
	Outcome string `json:"outcome,omitempty"`
	Wait    string `json:"wait,omitempty"`
	// Attachment is "foreground" while the caller waits, "background" once
	// it detached.
	Attachment ExecutionAttachment `json:"attachment,omitempty"`
	// DetachReason and DetachedAt record why and when a wait handed off.
	DetachReason string    `json:"detach_reason,omitempty"`
	DetachedAt   time.Time `json:"detached_at,omitempty"`
	// StopCause and StopRequestedAt record an accepted explicit stop
	// request, separately from the outcome it produced.
	StopCause       string    `json:"stop_cause,omitempty"`
	StopRequestedAt time.Time `json:"stop_requested_at,omitempty"`
	// ExitCode is the actual exit code when one is meaningful. Nil means the
	// command never produced one (a start-up failure) or has not settled.
	ExitCode *int `json:"exit_code,omitempty"`
	// Truncated reports whether retained output hit its cap.
	Truncated bool `json:"truncated,omitempty"`
	// ProgressConfig and Progress carry the immutable launch progress
	// configuration and the newest observed display snapshot. Both are
	// optional and additive: an execution record without them is unchanged,
	// and the outer Version stays 1 because nothing existing moved.
	ProgressConfig *progress.Config   `json:"progress_config,omitempty"`
	Progress       *progress.Snapshot `json:"progress,omitempty"`
	// ResultRevision identifies the settled result revision, SourceEpoch the
	// runtime epoch it was produced under, so a work view can pair a result
	// with the work it belongs to.
	ResultRevision string `json:"result_revision,omitempty"`
	SourceEpoch    string `json:"source_epoch,omitempty"`
}

// NewCommandExecutionNotice builds the notice that carries a structured
// execution record. Its Text is empty by construction: an execution record is
// metadata, and the summariser only appends a coaching footer for a non-empty
// Text.
func NewCommandExecutionNotice(ex CommandExecution) *ToolNotice {
	ex = cloneExecution(ex)
	ex.Version = CommandExecutionVersion
	return &ToolNotice{
		Kind: NoticeCommandExecution,
		Data: map[string]any{CommandExecutionKey: ex},
	}
}

// cloneExecution deep-copies an execution record's nested optional values so a
// notice owns its own payload. A caller that later mutates its exit code,
// progress config or snapshot can neither reach into a stored notice nor have
// a stored notice reach back into it.
func cloneExecution(ex CommandExecution) CommandExecution {
	out := ex
	if ex.ExitCode != nil {
		code := *ex.ExitCode
		out.ExitCode = &code
	}
	if ex.ProgressConfig != nil {
		cfg := *ex.ProgressConfig
		out.ProgressConfig = &cfg
	}
	out.Progress = progress.Clone(ex.Progress)
	return out
}

// WithExecution attaches (or replaces) the structured execution record on a
// notice, preserving the notice's own Kind and Text.
func (n *ToolNotice) WithExecution(ex CommandExecution) *ToolNotice {
	if n == nil {
		return NewCommandExecutionNotice(ex)
	}
	ex = cloneExecution(ex)
	ex.Version = CommandExecutionVersion
	if n.Data == nil {
		n.Data = make(map[string]any, 1)
	}
	n.Data[CommandExecutionKey] = ex
	return n
}

// Execution decodes the structured execution record a notice carries, if any.
// It is the read side of WithExecution and tolerates every form the payload
// takes: the in-memory struct, a pointer to it, and the map (with JSON
// numbers as float64) a persisted notice decodes to.
func (n *ToolNotice) Execution() (CommandExecution, bool) {
	return DecodeCommandExecution(n)
}

// DecodeCommandExecution reads the structured execution record from a notice.
// A nil notice, a missing key, an unrecognised shape or a payload claiming a
// version this build does not know returns ok=false so callers fall back to
// their legacy path instead of misreading the data.
func DecodeCommandExecution(n *ToolNotice) (CommandExecution, bool) {
	if n == nil || len(n.Data) == 0 {
		return CommandExecution{}, false
	}
	return commandExecutionFromValue(n.Data[CommandExecutionKey])
}

// commandExecutionFromValue decodes one stored payload value in any of its
// forms: the in-memory struct (what EncodeExecution writes), a pointer to it,
// or the map form a JSON round trip produces.
func commandExecutionFromValue(v any) (CommandExecution, bool) {
	switch t := v.(type) {
	case nil:
		return CommandExecution{}, false
	case CommandExecution:
		return cloneExecution(t), t.Version == CommandExecutionVersion || t.Version == 0
	case *CommandExecution:
		if t == nil {
			return CommandExecution{}, false
		}
		return cloneExecution(*t), t.Version == CommandExecutionVersion || t.Version == 0
	case map[string]any:
		ex := CommandExecution{
			Version:         noticeInt(t, "version"),
			ExecutionID:     noticeString(t, "execution_id"),
			DisplayID:       noticeString(t, "display_id"),
			ConversationID:  noticeString(t, "conversation_id"),
			Actor:           noticeString(t, "actor"),
			TurnID:          noticeString(t, "turn_id"),
			StepID:          noticeString(t, "step_id"),
			ToolCallID:      noticeString(t, "tool_call_id"),
			Cwd:             noticeString(t, "cwd"),
			Generation:      noticeInt(t, "generation"),
			PID:             noticeInt(t, "pid"),
			StartedAt:       noticeTime(t, "started_at"),
			EndedAt:         noticeTime(t, "ended_at"),
			State:           noticeString(t, "state"),
			Outcome:         noticeString(t, "outcome"),
			Wait:            noticeString(t, "wait"),
			Attachment:      ExecutionAttachment(noticeString(t, "attachment")),
			DetachReason:    noticeString(t, "detach_reason"),
			DetachedAt:      noticeTime(t, "detached_at"),
			StopCause:       noticeString(t, "stop_cause"),
			StopRequestedAt: noticeTime(t, "stop_requested_at"),
			Truncated:       noticeBool(t, "truncated"),
		}
		if code, ok := noticeOptionalInt(t, "exit_code"); ok {
			ex.ExitCode = &code
		}
		ex.ProgressConfig = progressConfigFromValue(t["progress_config"])
		ex.Progress = progressSnapshotFromValue(t["progress"])
		ex.ResultRevision = noticeString(t, "result_revision")
		ex.SourceEpoch = noticeString(t, "source_epoch")
		if ex.Version != CommandExecutionVersion && ex.Version != 0 {
			return CommandExecution{}, false
		}
		return cloneExecution(ex), true
	default:
		return CommandExecution{}, false
	}
}

// progressVersionDiagnostic is the bounded diagnostic retained when a stored
// progress payload claims a version this build does not recognise. The payload
// is omitted rather than guessed at, but the execution record it rode on stays
// valid — an unknown inner version never invalidates an otherwise readable
// outer record.
const progressVersionDiagnostic = "invalid progress record"

// progressConfigFromValue decodes the optional launch progress configuration in
// any of its stored forms: the in-memory struct, a pointer, or the JSON map a
// round trip produces. A missing or unrecognised value is absent, not zeroed.
func progressConfigFromValue(v any) *progress.Config {
	switch t := v.(type) {
	case progress.Config:
		cfg := t
		return &cfg
	case *progress.Config:
		if t == nil {
			return nil
		}
		cfg := *t
		return &cfg
	case map[string]any:
		return &progress.Config{
			Profile: noticeString(t, "profile"),
			Source:  noticeString(t, "source"),
			Title:   noticeString(t, "title"),
		}
	default:
		return nil
	}
}

// progressSnapshotFromValue decodes the optional display snapshot in any of its
// stored forms. A snapshot claiming a future progress version is not decoded or
// rejected wholesale: its measurements are omitted and only a bounded partial
// diagnostic survives, so a real execution record is never discarded because of
// it.
func progressSnapshotFromValue(v any) *progress.Snapshot {
	switch t := v.(type) {
	case progress.Snapshot:
		s := t
		return progress.Clone(&s)
	case *progress.Snapshot:
		return progress.Clone(t)
	case map[string]any:
		return progressSnapshotFromMap(t)
	default:
		return nil
	}
}

// progressSnapshotFromMap rebuilds a display snapshot from the map form a JSON
// round trip produces.
func progressSnapshotFromMap(m map[string]any) *progress.Snapshot {
	version := noticeInt(m, "version")
	if version != progress.Version && version != 0 {
		return &progress.Snapshot{
			Frame:   progress.Frame{Version: progress.Version},
			Partial: true,
			Warning: progressVersionDiagnostic,
		}
	}
	s := &progress.Snapshot{
		Frame: progress.Frame{
			Version:         version,
			Sequence:        noticeUint64(m, "sequence"),
			PrimaryMetricID: noticeString(m, "primaryMetricId"),
			Detail:          noticeString(m, "detail"),
		},
		ObservedAt:    noticeTime(m, "observedAt"),
		MeasuredAt:    noticeTime(m, "measuredAt"),
		Partial:       noticeBool(m, "partial"),
		Warning:       noticeString(m, "warning"),
		ReportedError: noticeBool(m, "reportedError"),
	}
	if p, ok := m["phase"].(map[string]any); ok {
		s.Phase = &progress.Phase{
			ID:    noticeString(p, "id"),
			Label: noticeString(p, "label"),
			Index: noticeInt(p, "index"),
			Total: noticeInt(p, "total"),
		}
	}
	if raw, ok := m["metrics"].([]any); ok {
		for _, item := range raw {
			mi, ok := item.(map[string]any)
			if !ok {
				continue
			}
			metric := progress.Metric{
				ID:      noticeString(mi, "id"),
				Label:   noticeString(mi, "label"),
				Unit:    noticeString(mi, "unit"),
				Current: noticeFloat(mi, "current"),
			}
			if total, ok := noticeOptionalFloat(mi, "total"); ok {
				metric.Total = &total
			}
			if rate, ok := noticeOptionalFloat(mi, "rate"); ok {
				metric.Rate = &rate
			}
			s.Metrics = append(s.Metrics, metric)
		}
	}
	if raw, ok := m["rows"].([]any); ok {
		for _, item := range raw {
			ri, ok := item.(map[string]any)
			if !ok {
				continue
			}
			s.Rows = append(s.Rows, progress.Row{
				ID:    noticeString(ri, "id"),
				Label: noticeString(ri, "label"),
				State: noticeString(ri, "state"),
			})
		}
	}
	return s
}

// SubagentWorkReference identifies the work a subagent's command execution
// belongs to, so a settled execution can be paired with the work view entry
// that acknowledged it. TaskKey and RuntimeEpoch name the work; AgentID is the
// live subagent the reference was written for.
type SubagentWorkReference struct {
	TaskKey        string `json:"taskKey"`
	RuntimeEpoch   string `json:"runtimeEpoch"`
	AgentID        int64  `json:"agentId"`
	ChildSessionID string `json:"childSessionId,omitempty"`
}

// NoticeSubagentWork is the ToolNotice.Data key holding a subagent work
// reference. One stable key keeps the map forward-compatible: a consumer that
// does not know it ignores the value rather than misreading it.
const NoticeSubagentWork = "subagent_work"

// SubagentWork decodes the subagent work reference a notice carries, if any. It
// tolerates every stored form — the in-memory struct, a pointer, and the JSON
// map a persisted notice decodes to — and returns false for a nil notice, a
// missing key, an unrecognised shape, or a reference missing its required
// identity (nonempty TaskKey and RuntimeEpoch, a positive AgentID).
func (n *ToolNotice) SubagentWork() (SubagentWorkReference, bool) {
	if n == nil || len(n.Data) == 0 {
		return SubagentWorkReference{}, false
	}
	return subagentWorkFromValue(n.Data[NoticeSubagentWork])
}

func subagentWorkFromValue(v any) (SubagentWorkReference, bool) {
	switch t := v.(type) {
	case nil:
		return SubagentWorkReference{}, false
	case SubagentWorkReference:
		return t, validSubagentWork(t)
	case *SubagentWorkReference:
		if t == nil {
			return SubagentWorkReference{}, false
		}
		return *t, validSubagentWork(*t)
	case map[string]any:
		ref := SubagentWorkReference{
			TaskKey:        noticeString(t, "taskKey"),
			RuntimeEpoch:   noticeString(t, "runtimeEpoch"),
			AgentID:        int64(noticeInt(t, "agentId")),
			ChildSessionID: noticeString(t, "childSessionId"),
		}
		return ref, validSubagentWork(ref)
	default:
		return SubagentWorkReference{}, false
	}
}

// validSubagentWork reports whether a reference carries the identity a consumer
// needs to pair it with work: it must name the task and epoch and point at a
// live subagent.
func validSubagentWork(ref SubagentWorkReference) bool {
	return strings.TrimSpace(ref.TaskKey) != "" &&
		strings.TrimSpace(ref.RuntimeEpoch) != "" &&
		ref.AgentID > 0
}

// noticeString reads a string field from a decoded payload map.
func noticeString(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

// noticeInt reads an integer field from a decoded payload map. JSON numbers
// arrive as float64, and an in-memory writer may have stored any int width, so
// all numeric forms are accepted.
func noticeInt(m map[string]any, key string) int {
	n, _ := noticeOptionalInt(m, key)
	return n
}

func noticeOptionalInt(m map[string]any, key string) (int, bool) {
	switch v := m[key].(type) {
	case nil:
		return 0, false
	case float64:
		return int(v), true
	case float32:
		return int(v), true
	case int:
		return v, true
	case int32:
		return int(v), true
	case int64:
		return int(v), true
	case json.Number:
		n, err := v.Int64()
		if err != nil {
			return 0, false
		}
		return int(n), true
	case string:
		// A persisted payload may carry a numeric string (a JSON writer
		// configured for strings); it is still a number, not a fact we
		// should guess at.
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return 0, false
		}
		return n, true
	default:
		return 0, false
	}
}

// noticeUint64 reads an unsigned field from a decoded payload map. A negative
// or absent value is zero, which is the progress package's "no sequence yet".
func noticeUint64(m map[string]any, key string) uint64 {
	n, ok := noticeOptionalInt(m, key)
	if !ok || n < 0 {
		return 0
	}
	return uint64(n)
}

// noticeFloat reads a real-number field from a decoded payload map.
func noticeFloat(m map[string]any, key string) float64 {
	f, _ := noticeOptionalFloat(m, key)
	return f
}

// noticeOptionalFloat reads a real-number field, reporting whether it was
// present. JSON numbers arrive as float64, but any numeric form is accepted.
func noticeOptionalFloat(m map[string]any, key string) (float64, bool) {
	switch v := m[key].(type) {
	case nil:
		return 0, false
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int32:
		return float64(v), true
	case int64:
		return float64(v), true
	case json.Number:
		f, err := v.Float64()
		if err != nil {
			return 0, false
		}
		return f, true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return 0, false
		}
		return f, true
	default:
		return 0, false
	}
}

// noticeBool reads a boolean field from a decoded payload map.
func noticeBool(m map[string]any, key string) bool {
	switch v := m[key].(type) {
	case bool:
		return v
	case string:
		return strings.EqualFold(strings.TrimSpace(v), "true")
	case float64:
		return v != 0
	default:
		return false
	}
}

// noticeTime reads a timestamp field, accepting the timestamp itself, its
// RFC3339 text form (what this package's JSON tags write), and unix seconds or
// milliseconds as numbers.
func noticeTime(m map[string]any, key string) time.Time {
	switch v := m[key].(type) {
	case nil:
		return time.Time{}
	case time.Time:
		return v
	case *time.Time:
		if v == nil {
			return time.Time{}
		}
		return *v
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return time.Time{}
		}
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t
		}
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t
		}
		return time.Time{}
	default:
		n, ok := noticeOptionalInt(m, key)
		if !ok || n == 0 {
			return time.Time{}
		}
		return unixTime(n)
	}
}

// unixTime converts a numeric timestamp to a time, guessing the unit the way a
// reader must: a value that fits in 1e11 is seconds (year 5138 is still
// seconds), anything larger is milliseconds.
func unixTime(n int) time.Time {
	if n < 1e11 {
		return time.Unix(int64(n), 0).UTC()
	}
	return time.UnixMilli(int64(n)).UTC()
}

// encodeExecutionPayload validates and copies a payload for storage. It exists
// so an execution record is only ever written through one path, which stamps
// the current version and reports rather than stores an unusable identity.
func encodeExecutionPayload(ex CommandExecution) (CommandExecution, error) {
	if strings.TrimSpace(ex.ExecutionID) == "" && strings.TrimSpace(ex.DisplayID) == "" {
		return CommandExecution{}, fmt.Errorf("command execution payload needs an execution or display id")
	}
	ex.Version = CommandExecutionVersion
	if ex.ExitCode != nil {
		code := *ex.ExitCode
		ex.ExitCode = &code
	}
	return ex, nil
}

// EncodeCommandExecution validates a structured execution record and returns
// the ToolNotice.Data map that carries it. It is the one write path for the
// payload: the version is stamped here, and a payload with no identity at all
// is rejected rather than stored as an unpairable record.
func EncodeCommandExecution(ex CommandExecution) (map[string]any, error) {
	encoded, err := encodeExecutionPayload(ex)
	if err != nil {
		return nil, err
	}
	return map[string]any{CommandExecutionKey: encoded}, nil
}

// CommandExecutionNotice encodes ex and wraps it in a notice in one step.
func CommandExecutionNotice(ex CommandExecution) (*ToolNotice, error) {
	data, err := EncodeCommandExecution(ex)
	if err != nil {
		return nil, err
	}
	return &ToolNotice{Kind: NoticeCommandExecution, Data: data}, nil
}

type ToolResult struct {
	Summary         string
	Content         string
	Error           string
	FilesChanged    []string
	CommandExitCode *int
	Sandbox         SandboxMeta
	// Notice carries optional machine-readable guidance about a soft-failure
	// or fallback the tool applied (e.g. oversized-file head fallback,
	// zero-match coaching, capped results). Nil on the happy path. The Text
	// mirrors whatever human-readable footer was appended to Content; Data
	// holds kind-specific structured facts so consumers do not parse prose.
	Notice *ToolNotice
	// Symbols are the symbols this call touched, when the tool and the
	// file's language support attribution. Always safe to be empty.
	Symbols []SymbolRef
	// Images are the images this call produced. Content stays the
	// human-readable text: spill, the audit trail and text-only consumers
	// read only that.
	Images []schema.ImageRef
}

// SandboxMeta records how a command was executed under the Milestone Q
// sandbox. It is populated by sandbox backends (restricted, container,
// passthrough) and persisted into the audit trail so users can see, per
// command, which backend ran it and whether network/filesystem were
// actually isolated. Honest capability reporting matters more than
// claiming isolation that isn't enforced (e.g. restricted mode cannot
// block network cross-platform).
type SandboxMeta struct {
	Enabled            bool
	Backend            string
	NetworkIsolated    bool
	FilesystemIsolated bool
	ResourceLimits     bool
	MemoryLimitBytes   int64
	CPUSeconds         int
	MaxProcesses       int
	KilledReason       string
	DurationMS         int64
	OutputTruncated    bool
}

func (m SandboxMeta) LimitsJSON() (string, error) {
	limits := map[string]any{"backend": m.Backend}
	if m.MemoryLimitBytes > 0 {
		limits["memory_limit_bytes"] = m.MemoryLimitBytes
	}
	if m.CPUSeconds > 0 {
		limits["cpu_seconds"] = m.CPUSeconds
	}
	if m.MaxProcesses > 0 {
		limits["max_processes"] = m.MaxProcesses
	}
	if m.NetworkIsolated {
		limits["network_isolated"] = true
	}
	if m.FilesystemIsolated {
		limits["filesystem_isolated"] = true
	}
	if m.KilledReason != "" {
		limits["killed_reason"] = m.KilledReason
	}
	if m.OutputTruncated {
		limits["output_truncated"] = true
	}
	b, err := json.Marshal(limits)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
