# Activate the guarded lifecycle and validate the complete release

Key: release
Needs: cli, tui, studio
Base: 59eee7ddc plus all three client tips. [Spec](../feature-spec.md) §§1–10.

**Goal:** Replace the old production path only after users can inspect and approve hooks, then prove the documented behaviour against the integrated binary. Non-goals: no publishing a binary, live models, factory submission, automatic formatting built-in or additional events.

## Assumptions and contracts

Runtime added an internal hooksReleased switch in internal/app/hook_runtime.go. Management shares it for sample execution. Both clients now carry trust decisions. The base has legacy nudge branches and separate turnEndContinued handling in `internal/agent/runner.go`. Use the merged Engine and HookGate, never a second external execution path.

```go
// internal/app/hook_runtime.go: the default now selects only the consent-aware path.
const hooksReleased = true
// internal/agent/runner.go: use built-ins if no live builder is installed, without external capabilities.
func (r *Runner) nativeHookEngine(ctx context.Context) (*hooks.Engine,error)
```

All new Go tests take `t *testing.T`. Example commands read one v1 event on stdin, write one response object on stdout and use nonzero exit only for execution errors. Python 3 standard library and gofmt for the formatting example. Examples are opt-in project commands, never auto-discovered.

## Task 1: Switch production construction

**Goal:** Turn on the reviewed path for agent and sample execution, with no opportunity for the old runner to bypass consent.

**Files:** `internal/app/app.go`, `internal/app/runtime.go`, upstream internal/app/hook_runtime.go, internal/app/hook_runtime_test.go, internal/app/hook_management.go and new `internal/app/hooks_release_test.go`.

**Steps:** First add `TestHooksReleased` using isolated configuration and test-owned marker executables. Flip hooksReleased, remove both production hooks.NewRunnerFromConfig assignments and any reload carryover. Use the same HookGate.Engine at startup, reload, in child construction and headless test execution. Keep closed-gate tests using injected false and no public override. Preserve script checks, exact boundary, policy and private decisions on every launch. Transition previously trusted folders to one grouped review; leave other trust rules intact. Never execute on the strength of old folder trust. Configure built-ins for fresh, untrusted and config-free sessions, not just sessions with custom entries.

**Tests:** TestHooksReleased asserts fresh default native handlers, master off with evidence, explicit legacy opt-out, old anonymous rewrite only after approval, session child expiry, changed script paused after reload, global command referencing repository code and no host fallback. Count actual launches and grouped notices, not just effective labels.

**Verify:** `go test -race ./internal/app -run 'TestHook|TestRunHooks'` passes, including the production default.

## Task 2: Retire the second completion mechanism

**Goal:** Leave exactly one enforcement and continuation path even for direct Runner construction.

**Files:** `internal/agent/runner.go`, `internal/agent/execute.go`, `internal/agent/progress.go`, upstream internal/agent/hook_runtime.go and hook_completion.go, `internal/agent/runner_hooks_test.go`, `internal/agent/runner_verification_test.go`, `internal/agent/runner_parallel_test.go`, `internal/agent/progress_test.go`.

**Steps:** Remove old nudge and turnEndContinued branches and legacy pre-tool loop re-dispatch. For direct runners with no live builder use nativeHookEngine with no commands. Keep legacy explicit route preferences below explicit new settings. Route legacy injected test doubles through the single engine as adapters or replace those fixtures with equivalent injected native handlers; never retain an independent decision path. Preserve grounding, hard budgets, cancellation, structured failure and original approval checks. Leave unrelated progress heuristics intact. Update scripted fixtures that intentionally opt out to use explicit settings rather than absent false defaults.

**Tests:** Add `TestSingleHookPath` exercising envelope and native defaults with both findings plus a custom continuation and one remaining unit; assert one feedback message and one charge. Retain block/permission reentry and native vs JSON verification tests; never discard assertions merely because the default changed.

**Verify:** `go test -count=1 ./internal/agent` passes; `go test ./internal/agent -run '^$' -bench BenchmarkBuiltinHookSilence -benchmem` reports no external call on silence.

## Task 3: Publish runnable examples and the user reference

**Goal:** A developer can reproduce all six examples from the release documentation.

**Files:** New docs/hooks/README.md, docs/hooks/protocol-v1.md, docs/hooks/examples/config.toml and docs/hooks/examples/{format,generated,protected,diagnostics,contract,notify}.py. Add new `test/usability/hooks_examples_test.go` as the executable contract for this documentation.

**Steps:** Write the config and examples as actual files. Format a validated in-workspace Go target after successful edit; deny generated-file and protected-config writes before dispatch; return concise diagnostic feedback on a failed tool; request a continuation on stale fixture bindings; record a local notification marker at completion without network. Use minimal access, no interpolation of untrusted commands, bound paths and refuse symlink escape. In temporary repositories install those exact files, provision explicit isolated approvals and run the built CLI with v1 events. Never edit the developer's config or rely on a running daemon.

Document defaults, silence and failure conditions, scopes, matching, ordering, visibility, data access, v1 fields/actions with valid and invalid examples, status versus claims, limits, consent duration, script pinning limitations, CLI syntax and exit semantics. Include migration of anonymous hooks, opt-outs, 1 MiB to 64 KiB capture, no implicit approval, changed scripts, the draft retry workflow and troubleshooting. Link to the approved spec; do not rewrite it as current CLI documentation.

**Tests:** Add `TestHookExamples` invoking all six through the real admitted runner, asserting actual file bytes, marker counts, decisions, feedback, no effects on preview and nonzero on rejected execution. Compare catalogue defaults to CLI inspection. Use requireBinary and isolatedHomeEnv as in `test/usability/skills_journey_test.go`.

**Verify:** `CGO_ENABLED=1 go build ./cmd/marshal && go test -count=1 ./test/usability -run '^TestHookExamples$' -v` exercises all six without skips on supported Unix CI.

## Task 4: Prove the cross-client release boundary

**Goal:** A single trust choice and a restored blocked turn behave consistently through real client seams.

**Files:** New `test/usability/hooks_journey_test.go`, `test/usability/provider_fixture_test.go` for scripted replies.

**Steps:** Use the real binary with a test-owned provider, temporary repo, home and private listener. Drive folder trust and /hooks at 80×24. Read the same session through its ACP viewer, checking wire evidence rather than parsing assistant prose. Persist approval for one hook and decline a sibling. Reattach, then change the approved script and verify one grouped review and no execution. Reapprove; make a required check fail via a fixture outside the workspace, reconnect and retry after fixing only that external condition. Check request counters and accepted messages. Keep all endpoints test-owned.

**Tests:** Add `TestScriptedHooksConsent` for unchecked initial choice, permanent subset, unchanged restart and changed script. Add `TestScriptedHooksRecovery` for draft-only state, no inferred success, one failed-check retry, zero extra model calls and one final answer. Compare bridge and Studio fixture results from the client plans against the same fields.

**Verify:** `go test -count=1 ./test/usability -run '^TestScriptedHooks' -v -timeout 5m` passes both without skips.

## Final verification

Commit each verified task. Run `gofmt -l internal cmd web test`, `go vet ./...`, `CGO_ENABLED=1 go build ./...`, `CGO_ENABLED=1 go build ./cmd/marshal`, `scripts/test.sh full`, `go test ./test/usability/... -run TestScripted -v -timeout 5m` and `go test -race ./internal/hooks ./internal/trust ./internal/agent ./internal/app`. Run `(cd app && dart format --output=none --set-exit-if-changed lib test && flutter analyze && flutter test && flutter build web --wasm --web-content-hash --base-href / --no-web-resources-cdn --output ../share/marshal/studio)`. Require clean formatting, successful tests/builds and Linux gallery coverage. Report any skipped platform or blocked gate; do not ship a partially gated release. No live-provider benchmark required.
