# Inspect and test hooks from the terminal without a model

Key: cli
Needs: management
Base: 59eee7ddc plus management. [Spec](../feature-spec.md) §§4, 7–9.

**Goal:** Provide scriptable list, inspect, validate and sample execution. No live session, provider construction, trust edits, UI, direct process launcher or backend changes.

## Assumptions

`cmd/marshal/main.go` parses flags in run before dispatching transcript and maps returned errors via exitCode. Management supplies app.RunHooks and the acpwire HooksRequest and HooksReply DTOs. The headless service limits actions and enforces the rollout switch, authority and sandbox.

## Contracts

New `cmd/marshal/hooks.go`:

```go
// hookArgs validates the grammar and reads the sample only for test. Invalid usage returns an error.
func hookArgs(args []string) (acpwire.HooksRequest,error)
// runHooks prints the structured reply, returning failure for service errors or rejected requests.
func runHooks(ctx context.Context, args []string, stdout, stderr io.Writer, call func(context.Context, acpwire.HooksRequest) (acpwire.HooksReply,error)) error
```

## Task 1: Parse exactly four commands

**Goal:** Reject invalid or ambiguous input before it can run anything.

**Files:** New `cmd/marshal/hooks.go`, new `cmd/marshal/hooks_test.go`.

**Steps:** Accept list, inspect ID, validate, test ID --event-file FILE [--preview]. Accept source:ID (builtin, global, project) or leave bare names for server disambiguation. Reject empty, repeated or extra arguments and invalid qualifiers. Require one UTF-8 JSON object with version 1 and a known event; pass as EventJSON, never as an executable path. Treat preview as action preview. No shell expansion or server context from sample. Return actionable usage errors without echoing sample data.

**Tests:** Add `TestHooksArgs` table for qualified/bare names, missing file, malformed or trailing JSON, wrong version, preview and extra flags using temp files. Assert no invocation on invalid input.

**Verify:** `go test ./cmd/marshal -run TestHooksArgs` passes.

## Task 2: Route through the headless service

**Goal:** CI can distinguish findings from execution failures.

**Files:** `cmd/marshal/main.go`, `cmd/marshal/hooks.go`, `cmd/marshal/hooks_test.go`.

**Steps:** Dispatch hooks beside transcript before session initialization, passing app.RunHooks. For test print a real-side-effects warning to stderr before dispatch, never for preview. Encode the safe reply as one JSON object on stdout; report safe errors on stderr. A valid negative finding is success; return non-nil for invalid input/config validation failure, ambiguity, denied, unavailable, execution failure, cancellation or output failure. No test retries. Do not bypass a closed release gate. Document grammar in subcommand help.

**Tests:** Add `TestHooksCLIStatus` with injected service recording context, one invocation, nonzero execution errors even with nil Go error, successful block finding, ambiguous ID and cancelled context. `TestRunHooksDispatch` calls run in isolated config without credentials for list/validate/preview, checking no marker file, model or daemon needed.

**Verify:** `go test -count=1 ./cmd/marshal -run 'Test(Hooks|RunHooks)'` passes.

## Final verification

Commit each green task. `gofmt -l cmd/marshal`, `go vet ./cmd/marshal`, `go test ./cmd/marshal`, `CGO_ENABLED=1 go build ./cmd/marshal` must succeed with no formatting output. Release checks real execution after activation. Do not edit internal/commands or app wiring in this plan.
