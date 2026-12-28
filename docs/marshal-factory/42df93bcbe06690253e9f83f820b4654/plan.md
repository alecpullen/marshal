# Build the dormant v1 hook engine

Key: engine
Needs: none
Base: 59eee7ddc
Spec: docs/hooks/feature-spec.md §§1–6, 8–10

Goal: one deterministic registry and decision path for native and external checks, usable without a live agent. Non-goals: trust, live activation, native implementations, evidence collection, retry storage, clients. Change only internal/app/config and internal/hooks. Do not route new definitions through the old runner.

## Assumptions

In config, layers.go calls merge with userNorm then projectNorm; merge.go replaces Hooks.Entries and merges FailClosed. file_types.go has fileHooks/fileHookEntry; types.go has HooksConfig/HookConfig and AgentConfig.VerificationGate (VerificationGateEnabled loses absence). defaults.go supplies defaults. save.go rebuilds fileHooks from flattened entries; project_layer.go drops equal Hooks. In hooks, hooks.go defines Decision, Output and two event constants. runner.go imports config, NewRunnerFromConfig sees only flattened entries, runEvent selects matchingEntries before dispatch; runHook uses limitedBuffer, scrubHookEnv and procgroup_{unix,windows}.go. Keep that API for current callers.

## Contracts (new Go declarations; fields grouped by type)

In config, add HooksConfig.Layers []HookLayer (not serialized directly). Extend fileHooks/fileHookEntry with §3 TOML names using pointers for optional scalars, preserving unknown settings for diagnostics. Keep legacy HookConfig unchanged.

```go
type HookLayer struct { Source, File string; Enabled, FailClosed, VerificationGate *bool; MaxContinuations *int; Visibility *string; Builtin map[string]bool; Entries []HookDefinition; Diagnostics []string }
type HookDefinition struct { ID, Name, Description, Event, Matcher, Command, DataAccess, OnError string; Paths, Exclude []string; Enabled *bool; TimeoutMS *int; Invalid string }
func SaveHooks(path string, layer HookLayer) error
func ValidateHooks(layer HookLayer) []string
```

In hooks (lower snake case JSON per §4; omit absent context; Paths, Step on Input are internal):

```go
const EventPostToolUse = "post_tool_use"
const EventPostToolUseFailure = "post_tool_use_failure"
type Input struct { Version int; Event, SessionID, WorkDir, ToolName, ProposedResponse string; TurnIndex *int; Args json.RawMessage; Result *Result; Changes *Changes; Verification *Verification; Continuation *Continuation; Paths []string; Step int }
type Result struct { Success bool; DurationMS *int64; ExitCode *int; Error, Output string; ModifiedFiles []string }
type Changes struct { ModifiedFiles []string; LastStep *int }
type Verification struct { Status string; AfterLastEdit *bool; Checks []Check }
type Check struct { Tool, Command, Directory, Outcome string; Step int; DurationMS *int64; ExitCode *int; Outstanding, Superseded bool }
type Continuation struct { Used, Limit int }
type State struct { Used int; Spent map[string]bool }
type Key struct { Source, ID string }
type Metadata struct { ID, Name, Description, Category, Event, Behaviour, OnError, Activation, Silence string; Default, Commands, Writes bool; Settings []string; InterventionLimit int }
type Handler func(context.Context, Input) (Output,error)
type Native struct { Metadata; Handle Handler }
type Entry struct { Key; Meta Metadata; Definition config.HookDefinition; File, Dir, Preference, Reason, Fingerprint string; Enabled, Active, Legacy bool }
type Catalog struct { Entries []Entry; Enabled bool; Limit int; Visibility string; Diagnostics []string }
func Resolve(layers []config.HookLayer, native []Native, personal map[Key]bool, trusted bool, root, legacyDir string) Catalog
func Match(e Entry, in Input) (bool,string)
type Execution struct { Stdout, Stderr []byte; StdoutOverflow, StderrOverflow bool; ExitCode *int }
type Executor interface { Run(context.Context, Entry, []byte) (Execution,error) }
type Finding struct { Key; Output Output; Failure string; Required bool }
type Activity struct { Key; Event, Category, Reason string; Step, Used, Limit int; Time time.Time; Duration time.Duration; ExitCode *int; Intervention bool }
type Report struct { Findings []Finding; Feedback string; Decision Decision; Rewrite json.RawMessage; Continue, Blocked, Cancelled bool; Participants []string; Failed []Key; Activity []Activity }
type Engine struct { Catalog Catalog; Native []Native; Executor Executor; Targets func(string,json.RawMessage)([]string,error); Reuse map[Key]Finding }
func (e *Engine) Evaluate(ctx context.Context, in Input, state State) Report
func payload(e Entry, in Input) ([]byte,error)
func decode(e Entry, stdout []byte) (Output,error)
func aggregate(in Input, state State, limit int, findings []Finding) Report
```

Add `var ErrInactive = errors.New("hook no longer active")` in hooks; Evaluate skips this executor error without enforcement. Named tests take `t *testing.T`; fuzz target takes `f *testing.F`.

Create `internal/app/config/hooks.go`, new `internal/app/config/hooks_test.go`, new `internal/hooks/catalog.go`, new `internal/hooks/catalog_test.go`, new `internal/hooks/protocol.go`, new `internal/hooks/protocol_test.go`, new `internal/hooks/engine.go` and new `internal/hooks/engine_test.go` in their owning tasks.

## Task 1: Preserve layers

Goal: Retain source and presence without enabling new paths.

Files: `internal/app/config/types.go`, `internal/app/config/file_types.go`, `internal/app/config/layers.go`, `internal/app/config/merge.go`, `internal/app/config/save.go`, `internal/app/config/project_layer.go`, `internal/app/config/hooks.go`, `internal/app/config/hooks_test.go`.

Steps: Capture source snapshots at both merge sites, including explicit old gate, before flattening. Clear the legacy projection for any source replacement before filtering, even if the resulting list is empty. Only old anonymous pre_tool_use and turn_end entries using exclusively old fields may populate Hooks.Entries. Never project identified, extended, disabled, invalid or new-event definitions there, including on reload or after save. Validate per §3 including presence vs explicit zero, unknown keys, path segments, alternatives and duplicate groups; retain invalid rows with reasons. SaveHooks validates before atomic replacement of only the requested source's hooks table; require IDs on additions, preserve anonymous originals, unrelated settings and absence. Round-trip through SaveProjectConfig and SaveUserConfigSection without copying layers across scopes.

Tests: TestHookLegacyProjection proves an identified project entry cannot reach the flattened runner before or after save; TestHookLayers isolates opposite fail_closed values and explicit false; TestHookSaveRoundTrip preserves unrelated providers and anonymous rows across both saves; TestHookInvalidSave leaves bytes unchanged for bad patterns, post block, invalid enums, duplicate IDs and limits 0/6.

Verify: `go test ./internal/app/config`

## Task 2: Resolve and preview

Goal: Explain effective preferences and matching without executing commands.

Files: `internal/hooks/catalog.go`, `internal/hooks/catalog_test.go`.

Steps: Resolve immutable copies, §3 defaults/order and §9 legacy exceptions. Use builtin/global/project source strings; derive anonymous IDs as legacy- plus SHA256 hex of JSON string array [source,event,matcher,command] plus one-based equal-tuple suffix. Map explicit old false only to reminder below new preferences. Ignore untrusted shared preferences; retain project entries for inspection, inactive until consent. Reject duplicate native IDs and unsupported settings; never bind external entries by native ID. Match returns first failed stage or success; extend runner.go match alias semantics per alternative, use segment DP for ** and per-path exclusions.

Tests: TestResolveHooks covers reordered duplicates, cross-source collisions, personal overrides vs master, legacy opt-out, ignored project limit and source-local errors; TestMatchHooks covers aliases, zero-depth **, mixed exclusions, unknown paths and completion.

Verify: `go test ./internal/hooks`

## Task 3: Bound commands and protocol

Goal: Enforce v1 data minimization and process limits.

Files: `internal/hooks/protocol.go`, `internal/hooks/runner.go`, `internal/hooks/protocol_test.go`, `internal/hooks/cancellation_unix_test.go`.

Steps: Encode §4 by allowlist including legacy completion exception; redact via redact.Secrets before summary export. Require valid UTF-8, one object, no duplicate fields, strict known field types and event action combinations even for native outputs. Cap limitedBuffer at 65536 per stream, continue draining, flag overflow separately; never parse oversized stdout. Preserve group cancellation and bounded wait. New execution only through injected Executor with the same limits; nil is unavailable, never runHook fallback.

Tests: TestPayloadAccess checks body, secrets and draft absence vs full; TestHookStreams uses writeHookScript flooding both pipes and descendantHookScript for timeout; FuzzHookResponse seeds null, conflicting decisions, trailing objects, invalid rewrites and valid oversized prefixes.

Verify: `go test ./internal/hooks -fuzz '^FuzzHookResponse$' -fuzztime=5s`

## Task 4: Evaluate once

Goal: Return one ordered decision without consuming turn state.

Files: `internal/hooks/engine.go`, `internal/hooks/engine_test.go`.

Steps: Iterate active catalog order, rematch current paths, validate replacement object and refresh via Targets before continuing; stop on denial. Set deadlines per entry; contain native panics as warnings. Parent cancellation wins before/after each call. Apply §§5–6 including enforcement after exhaustion, successful completion Reuse only when supplied by validated retry caller, ordered attributed distinct findings, redacted activity, coalesced warnings and blocking-first UTF-8 feedback within 4096 bytes including omission marker. Never mutate State: Participants lists eligible native IDs only on recommended continuation; caller charges at dispatch.

Tests: TestEngineOrder records native/global/project order and rewritten target denial; TestEnginePost rejects actions on both post events; TestEngineBudget combines two requests, retains spent findings, retries only required failures and suppresses continuation on cancellation/block; TestEngineFeedback checks multibyte cap and retained denial; TestEngineInactive skips ErrInactive even with block policy.

Verify: `go test -race ./internal/hooks`

## Final verification

`gofmt -w internal/hooks internal/app/config && go vet ./internal/hooks ./internal/app/config && CGO_ENABLED=1 go build ./cmd/marshal && scripts/test.sh quick ./internal/hooks ./internal/app/config`
