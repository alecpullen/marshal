# Bind executable hooks to reviewed code and session policy

Goal: supply a dormant engine builder, approval store and guarded executor.
Spec: docs/hooks/feature-spec.md §§3–10
Key: consent
Needs: engine
Base: 59eee7ddc

## Non-goals

No agent loop, ACP, client, management endpoint or live dispatch changes. Not alongside edits to internal/app/app.go or internal/app/session/session.go.

## Assumptions

Engine supplies hooks.Resolve, Catalog, Key, Entry, Execution, ErrInactive and Executor. trust/trust.go has Canonicalize and Evaluate; status.go has Store.DataDir, StatusFor and Accept for revision-bound project trust. app/session/session.go owns State.Trusted/SetTrusted. app/app.go builds commandRunner via sandbox.New (can downgrade), rootAuthorizer via policy.NewAuthorizer, and childAuthorizer in buildSubagentFactoryWithLock. runtime.go and app.go install hooks.NewRunnerFromConfig. tools/policy/admission.go binds Call to live authority. tools/native/native.go CommandRequest has Stdin and stream observers; sandbox/execute.go executeCommand owns groups and bounded waits; container.go Container.Run builds a separate runtime invocation without attaching stdin.

## Contracts

New in internal/trust:

```go
type HookKey struct { Root, Source, ID string }
type HookReview struct { Fingerprint, Definition, Script, Digest string; Approved bool }
type HookRecord struct { Key HookKey; Review *HookReview; Enabled *bool }
func (s *Store) Hooks(root string) ([]HookRecord,error)
func (s *Store) SaveHooks(root string, changes []HookRecord) error
type HookSession struct { mu sync.RWMutex; reviews map[HookKey]HookReview; closed bool }
func (s *HookSession) Lookup(k HookKey) (HookReview,bool)
func (s *HookSession) Decide(batch map[HookKey]HookReview) error
func (s *HookSession) Close()
```

In internal/app/session add `func (s *State) HookSession() *trust.HookSession` and `func (s *State) ShareHookSession(parent *State)` (pointer under State lock). In internal/sandbox add:

```go
type HookRequest struct { Command, Dir, RequiredBackend, Script string; ScriptBytes, Input []byte; Environment []string; Stdout, Stderr io.Writer }
func RunHook(ctx context.Context, backend Sandbox, req HookRequest) (native.CommandResult,error)
```

In internal/app add Runtime.HookGate *HookGate and:

```go
type HookGate struct { Root, RequiredBackend string; Store *trust.Store; State *session.State; Backend sandbox.Sandbox; Authorizer *policy.Authorizer; Current func([]hooks.Native) (hooks.Catalog,error) }
type HookReviewItem struct { Entry hooks.Entry; Previous, Proposed trust.HookReview; Status string }
func (g *HookGate) Engine(native []hooks.Native, targets func(string,json.RawMessage)([]string,error)) (*hooks.Engine,error)
func (g *HookGate) Review() ([]HookReviewItem,error)
func (g *HookGate) Decide(items []HookReviewItem, permanent bool) error
func (g *HookGate) Run(ctx context.Context, entry hooks.Entry, input []byte) (hooks.Execution,error)
func inspectHook(root string, entry hooks.Entry) (trust.HookReview,[]byte,error)
```

All named tests take `t *testing.T`.

Create `internal/trust/hooks.go`, new `internal/trust/hooks_test.go`, new `internal/app/session/hook_test.go`, new `internal/sandbox/hook.go`, new `internal/sandbox/hook_test.go`, new `internal/app/hookgate.go` and new `internal/app/hookgate_test.go` in their owning tasks.

## Task 1: Store private decisions

Goal: Keep host decisions and personal overrides independent of folder trust.

Files: `internal/trust/hooks.go`, `internal/trust/hooks_test.go`.

Steps: Canonicalize root like project trust; reject mismatched keys. Store version 1 hooks.json under DataDir, private directory/file 0700/0600, lock across processes around read/modify/atomic rename, refuse malformed or newer data. Batch replaces supplied complete records only; nil fields clear. Never write scripts or session grants. Close clears session decisions permanently.

Tests: TestHookRecords covers symlink roots, separate sources, declines, concurrent writers and permissions; TestHookCorrupt refuses overwrite; TestHookSessionExpiry rejects decisions after close.

Verify: `go test -race ./internal/trust`

## Task 2: Share decisions within a session

Goal: Keep grants through reload but not revocation.

Files: `internal/app/session/session.go`, `internal/app/session/hook_test.go`.

Steps: Lazily allocate once; share only for same canonical project and session lineage. Parent revocation closes shared grants and detaches pointer; child disposal never closes parent's grants.

Tests: TestHookSessionSharing checks sibling visibility, independent sessions, child disposal and parent revocation.

Verify: `go test -race ./internal/app/session -run TestHookSessionSharing`

## Task 3: Contain hook transport

Goal: Carry stdin and pinned bytes through the required sandbox without fallback.

Files: `internal/sandbox/hook.go`, `internal/sandbox/execute.go`, `internal/sandbox/container.go`, `internal/sandbox/restricted.go`, `internal/sandbox/passthrough.go`, `internal/sandbox/hook_test.go`.

Steps: Reuse backend preparation and executeCommand, never default runner. Require exact backend and requested isolation before start. Attach bytes as stdin for hook launches only (container interactive stdin, no TTY); explicit sanitized environment, 65536-byte captures with full-stream observer counts for independent overflow flags. Preserve container cancellation removal. Execute reviewed direct scripts from immutable private snapshots of ScriptBytes inside the same boundary (read-only mount for containers), replacing only parsed script operand, preserving interpreter, arguments and cwd. Refuse unsupported isolation, substitution or pinning; clean snapshots on every exit.

Tests: TestHookTransport checks exact stdin and separate overflow with fake runtime; TestHookPinnedScript swaps source before launch and cannot execute replacement; TestHookNoDowngrade checks missing container and restricted boundary start nothing.

Verify: `go test ./internal/sandbox`

## Task 4: Bind review and admission to the dormant builder

Goal: Build only from fresh approvals, then revalidate at launch.

Files: `internal/app/hookgate.go`, `internal/app/hookgate_test.go`, `internal/app/app.go`, `internal/app/runtime.go`, `internal/app/studio_attach_test.go`, `internal/app/vision_wiring_test.go`.

Steps: Pass nil for the new parameter at existing direct test calls. Insert `gate *HookGate` immediately before variadic auth in buildAgentRunnerWithLock; startup and reload pass fresh gates populated beside rootAuthorizer, publish on Runtime only after successful build; wrapper without runtime passes nil. Share session grants when building children but use their own authority. Keep old runner assignments limited to engine's legacy projection. Never call Engine from live tools. Current reloads source layers, personal overrides and trust, then calls hooks.Resolve with supplied native registrations. Engine overlays Review by source/ID for external entries, preserving native settings, returns hooks.Engine with Catalog, Native, Targets and Executor g. Return errors on unreadable state, never synthesize approval.

Parse shell using mvdan.cc/sh/v3/syntax. Identify direct executable and interpreter script operands including global references into project; reject ambiguous project resolution rather than infer trust. SHA256 versioned canonical JSON of §7 execution fields, resolved path and digest; retain reviewable definition, not bytes. Review uses Current(nil) for external entries, includes prior comparisons, session before permanent, pending/changed/declined inactive; never activate invalid, disabled or untrusted project code. Native needs no consent; independent global commands still require policy. Decide rechecks whole batch against fresh fingerprints before recording Approved values; never grants folder trust. Missing previously approved script with otherwise identical execution fields remains unavailable and required per policy.

Run repeats review, checks current trust revision and exact entry before launch, rejects stale consent with hooks.ErrInactive. For approved failures return execution error. Evaluate exact shell.run policy.Call with command, cwd, workspace and script fingerprint as EffectKey; no approval fabrication, sudo or prompt. BeginTool, defer Release, reject unsupported Contained, Commit once before sandbox.RunHook. Allowlist safe environment with trusted PATH; redact diagnostics, never log stdin.

Tests: TestHookReview covers declines, display changes, scripts, retargeting, changed command and global project references; TestHookAdmission checks revoked trust, mandatory denial, missing approved script, secret scrubbing and unavailable backend; TestHookWiring checks reload and child isolation with zero launches; TestHookGateEngine preserves native registration and excludes unapproved project commands.

Verify: `go test -race ./internal/app -run TestHook`

## Final verification

`gofmt -w internal/trust internal/sandbox internal/app/hookgate.go internal/app/hookgate_test.go internal/app/app.go internal/app/runtime.go internal/app/studio_attach_test.go internal/app/vision_wiring_test.go internal/app/session && go vet ./internal/trust ./internal/sandbox ./internal/app/session ./internal/app && CGO_ENABLED=1 go build ./cmd/marshal && scripts/test.sh quick ./internal/trust ./internal/sandbox ./internal/app/session ./internal/app ./internal/hooks`
