# One hook management service for sessions and headless callers

Goal: manage real definitions, answer trust once, and recover a blocked turn through the same agent that owns it.
Spec: docs/hooks/feature-spec.md §§2–10
Key: management
Needs: recovery
Checked against: 59eee7ddc

## Non-goals

No command parser, screens, web code, new execution policy, second retry loop or release switch. Keep intermediate execution gates. Do not enable new viewer privileges.

## Assumptions and contracts

Recovery supplies durable per-turn data and `(*agent.Runner).RetryCompletion(ctx context.Context, turnID string) error`; engine and consent supply layered config/save, fingerprint decisions, restricted execution and `hooks.Engine.Evaluate(ctx context.Context, in Input, state State) Report`. Use these directly. Base anchors and their current roles are in each task. New files are named below; add sibling `_test.go` files. All named tests take `t *testing.T`.

In new `internal/acpwire/hooks.go` add `const MethodHooks = "session/hooks"`. Struct notation below gives exported Go fields; JSON lower camel (`ID` → `id`, `TurnID` → `turnId`, `EventJSON` → `eventJson`, `MS` → `Ms` suffix). Omit absent optional fields, never collapse known false/zero into unknown. Strings unless typed:

- `HooksParams{SessionID; Request HooksRequest}`. `HooksRequest{Action, Source, ID, Scope, Revision, TurnID, EventJSON; Definition *HookDefinition; Enabled *bool; Visibility; MaxContinuations *int; HookSelections []HookSelection}`. EventJSON is a v1 JSON document as text, never a filename. Source `builtin|global|project`; scope `global|project|personal`.
- `HookSelection{Source, ID, Fingerprint, Decision}` (`approve|decline`). `HookDefinition{ID, Name, Description, Event, Matcher, Command, DataAccess, OnError; Paths, Exclude []string; TimeoutMS *int; Enabled *bool}`.
- `HooksReply{Revision, Visibility, ErrorCode, Reason; Enabled bool; MaxContinuations int; Items []HookInfo; Diagnostics []string; Result *HookResult; Activity []HookActivity; Totals *HookTotals; BlockedCompletion *BlockedCompletion}`. ErrorCode empty on success, else `invalid|denied|unavailable|changed|execution|busy`; return structured failures with nil Go error. Reserve Go errors for cancellation, transport and service failures.
- `HookInfo{Source, ID, State, Reason, PreferenceSource, Approval, Fingerprint, SourceFile, ScriptPath, ScriptDigest, ScriptDiff, ScriptText, Category, Behaviour, Trigger, Silence, SideEffects, WorkingDirectory, Compatibility; Configured, Effective, Default, CanRun, CanWrite bool; Limit int; Settings []string; Definition HookDefinition; Previous *HookDefinition; LastResult *HookResult}`. State `enabled|disabled|needs_approval|changed|unavailable|invalid`.
- `HookResult{Matched bool; Filters []string; DurationMS, ExitCode *int; Parsing, Decision, Feedback, Category, Reason}`. `HookActivity{TurnID, ID, Source, Event, Time, Category, Reason; Intervention bool; Step, DurationMS, Used, Limit int}` (UTC RFC3339Nano). `HookTotals{Count, Failures, Timeouts, SubsequentlyVerified int}`.
- `HookEvidence{Summary, Freshness; Checks []HookCheck; ChangesSince []string; ChangesKnown bool}`; `HookCheck{Tool, Identity, DisplayCommand, Directory, Outcome; Step int; DurationMS, ExitCode *int; Superseded bool; Paths []string; PathsKnown bool}` (opaque public identity only). `BlockedCompletion{TurnID, Cause, Draft, Freshness; Failed []HookSelection; PreservedChanges []string; ChangesKnown, CanRetry bool}` (failed references omit decision).
- Add optional `HookEvidence *HookEvidence`, `HookActivity []HookActivity`, `BlockedCompletion *BlockedCompletion` to `stack.go` WireNode. Add `Hooks []HookInfo` to TrustPromptResult and TrustStatus, `HookSelections []HookSelection` to TrustDecideParams, TrustAcceptParams and ProjectTrustAcceptParams (`settings.go`, `trust.go`); omit empty extensions.

## Task 1: Pin the additive wire

Goal: Preserve older clients.
Files: `internal/acpwire`, files above.
Steps: Apply the contracts. WireNode currently has no turn payload; leave its existing child payloads alone.
Tests: `TestHooksJSON` round-trips a disabled edit, zero exit and absent duration, nested request and selected fingerprint; `TestHookLegacyJSON` checks unchanged empty extensions on old trust and turn fixtures.
Verify: `go test ./internal/acpwire`.

## Task 2: Project retained turns

Goal: Give both clients identical retained history.
Files: `internal/viewmodel/{stack,wire,memo,project}.go`.
Steps: Decode recovery's `State.HookTurns() map[string]session.HookTurnView` by stable turn ID, reading Evidence, Activity and Blocked json.RawMessage into the corresponding wire types. Carry the three wire additions through Node into wireNode only on turn roots. Both ProjectState and WireMemo.ProjectState must read the same immutable turn snapshot from the selected state before hashing; include hook changes in reuse/version checks. This serves service.Session.Stack and archived projections. Use §2 priority and ordered history, expose only safe displays and §8 activity, never raw identities, streams or arguments. Draft only under blockedCompletion, never a message.
Tests: `TestHookTurnMemo` changes only blocked state then clears it and checks versions and old snapshots; `TestHookTurnRestore` compares restored failed/superseded history and pending draft against fresh projection, with a second session empty.
Verify: `go test ./internal/viewmodel`.

## Task 3: Bind session and trust

Goal: Answer folder and hook trust together.
Files: `internal/acp/service/{service,trust,hooks}.go`, hooks new.
Steps: Add `Deps.ManageHooks func(context.Context, acpwire.HooksRequest) (acpwire.HooksReply,error)` and `(*Session).Hooks(ctx context.Context, req acpwire.HooksRequest) (acpwire.HooksReply,error)`; reject closed sessions and missing dependency. Add `(*Host).DecideTrustWithHooks(ctx context.Context, dir string, decision acpwire.TrustDecision, selections []acpwire.HookSelection) error`; old DecideTrust delegates with nil. Add `(*Host).AcceptProjectTrustWithHooks(ctx context.Context, reviewed string, decision acpwire.TrustDecision, selections []acpwire.HookSelection) (acpwire.TrustAcceptResult,error)` and keep old host methods as nil-selection wrappers. Leave service.ProjectTrustAt and service.AcceptProjectTrustAt folder-only. Do not import app into service. Add optional Deps fields `TrustHooks func() ([]acpwire.HookInfo,error)`, `ApplyTrustWithHooks func(context.Context,trust.Decision,[]acpwire.HookSelection) error` and `AcceptWithHooks func(context.Context,string,trust.Decision,[]acpwire.HookSelection) (acpwire.TrustAcceptResult,error)`; call outside host locks, retain existing callbacks only for legacy requests with no selections. Populate TrustPrompt from TrustHooks even before folder trust, not trusted merged config. On discovery failure report unavailable without granting hooks. For explicit displayed decisions persist declines as well as approvals; never infer a grant or overwrite unseen decisions. Validate the entire selection against current fingerprints before recording anything; preserve folder revision rechecks and Changed response. No implicit grant on omitted selections, decline or stale input. Bind lifetime to folder decision; session-only stays in the owning session and its scoped children across client reconnects, never siblings or disk. Reject session decisions on project-wide calls without a session.
Tests: `TestHookTrustSelection` exercises stale script, permanent subset, session expiry and omitted choices; `TestHooksClosed` proves no callback after close.
Verify: `go test ./internal/acp/service`.

## Task 4: Implement shared dispatch

Goal: Share all management rules with headless callers.
Files: new `internal/app/hook_management.go`, `servicedeps.go`, `clienttrust.go`; reuse consent's `hookgate.go`.
Steps: Bind all three task 3 callbacks in Runtime.ServiceDeps. In hook_management.go add `ProjectHookTrustAt(root, dataDir string) (acpwire.TrustStatus,error)` and `AcceptProjectHookTrustAt(root, dataDir, reviewed string, decision trust.Decision, selections []acpwire.HookSelection) (acpwire.TrustAcceptResult,error)`. Wrap the service folder-only calls with app-owned HookGate.Review and Decide; read project definitions without applying untrusted settings, validate selection fingerprints before acceptance, require permanent trust and recheck before persisting. On changed review return a refreshed status with no new grants. Runtime.ServiceDeps binds ManageHooks to `(*Runtime).manageHooks(ctx context.Context, req acpwire.HooksRequest) (acpwire.HooksReply,error)`; use consent decisions in acceptProjectTrust and in-place apply before activating commands. Add `RunHooks(ctx context.Context, req acpwire.HooksRequest) (acpwire.HooksReply,error)` for headless callers. Both call `dispatchHooks(ctx context.Context, rt *Runtime, req acpwire.HooksRequest) (acpwire.HooksReply,error)`; nil runtime resolves current repository, config.LoadWithLayers, host trust and normal policy/sandbox without NewEmbedded (which initializes auth), providers or session creation. Allow only list/inspect/validate/preview/test headlessly. No fallback if required execution context unavailable.

   - Reject unknown actions, ambiguous bare IDs and inconsistent source qualifiers; normalize `source:ID`. `list` returns all including invalid, effective reasons, §2 metadata, settings, pending reviews grouped first and last safe result. `inspect` includes bounded direct script review and prior differences or digest fallback, not transitive guarantees. `validate` checks both sources and optional candidate without launching or writing.
   - `save` validates then persists ordinary TOML through upstream writer; global only for master, visibility and ceiling. `toggle` writes only requested preference layer. `review` applies individual/bulk fingerprint decisions via consent. Require current revision (digest over source layers and personal state) for writes, recheck under writer lock, reject stale writes and refresh effective state on success; save never approves.
   - `preview` and `test` require explicit sample, one resolved hook and server-owned context. Preview returns per-filter and trust explanations and side effects without execution. Test uses only selected authorized definition with Evaluate on isolated state, normal execution restrictions and cancellation, no model, real continuation or live turn writes. Report findings separately from denial or execution errors.
   - `activity` reads retained records for session or TurnID and optional hook; aggregate §8 totals counting interventions followed by a completed fresh verification in that turn. `retry` requires owned blocked TurnID and idle session; use recovery admission and RetryCompletion exactly once, refresh stack and return remaining block if any. No invented success.

Keep command tests behind the upstream release gate for both entry points. Return unavailable while closed, never launch. Exercise open behavior only via isolated test injection.
Tests: `TestHooksTestGate` proves an approved marker never runs while closed; `TestHooksRoundTrip` saves and toggles across scopes preserving unrelated TOML and rejecting stale/invalid edits; `TestRunHooksSample` uses isolated duplicate IDs and marker command to prove ambiguity rejection, no launch on validate/preview/denial and findings versus failed test; `TestHooksActivityRetry` restores a blocked turn, refuses foreign and concurrent retries, checks unchanged pass without inference, changed workspace invalidation and redacted counts.
Verify: `go test ./internal/app -run 'Hooks|Trust'`.

## Task 5: Serve ACP

Goal: Dispatch only within the bound session.
Files: `internal/acp/{hooks,host,settings}.go`, hooks new.
Steps: Add `registerHooks(srv *Server, lookup func(string) (*service.Session,bool))` beside registerRecall in host.go; decode HooksParams, use recallSession lookup and forward context, retaining viewer refusals. Route MethodTrustDecide and TrustAccept through new host methods; agentHost.projectTrust and projectTrustAccept call app.ProjectHookTrustAt and app.AcceptProjectHookTrustAt before existing live reload. Keep the project root and data directory server-owned.
Tests: `TestHooksSessionRPC` uses startTestAgent for unknown session, valid request and cancellation; `TestHooksProjectTrustRPC` checks stale selection records nothing.
Verify: `go test ./internal/acp`.

## Task 6: Expose clients

Goal: Give terminal clients typed requests.
Files: `internal/acpclient/acpclient.go`, `internal/acpclient/methods.go`, `rpc/{hooks,settings}.go`, hooks new. Add one Methods row and matching ACP: doc line each for Session.Hooks (session/hooks) and Host.DecideTrustWithHooks (trust/decide), Exists true. Run TestMethodTableCoversTheInterfaces, TestMethodDocsNameTheirACPMethod and TestACPClientMethodTableMatchesTheServer.
Steps: Add `Hooks(ctx context.Context, req acpwire.HooksRequest) (acpwire.HooksReply,error)` to Session and rpc.Session, sending bound session like RecallQuote. Add DecideTrustWithHooks with task 3 signature to Host and rpc.Host using existing MethodTrustDecide; preserve old callers.
Tests: `TestHooksClient` uses nextMethod to check bound ID, reply errors and trust selections.
Verify: `go test ./internal/acpclient/...`.

## Final verification

Run gofmt -w on touched Go files, `go vet ./internal/acp/... ./internal/app ./internal/acpclient/... ./internal/viewmodel`, `scripts/test.sh`, and `CGO_ENABLED=1 go build ./cmd/marshal`. Use isolated fixtures throughout.
