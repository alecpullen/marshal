# Reviewer verify words — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Key** `reviewer-verify-words`
**Needs** None.
**Authored against** `main` at `f5dd05e20`. Re-find each anchor on your base.
**Executed as** one commit per task, `reviewer-verify-words: task N — <title>`.
**Skill:** `marshal-writing-plans`

## Goal

A session that holds the verify grant is told, everywhere, that it may run checks.

## Non-goals

Any change to policy, to `image.view`'s roots, or to a session without the grant.

## Assumptions (verified at the base)

- `interactionDirective(access interaction.State) string` and
  `BuildInteractionStateMessage(access interaction.State)` are in `internal/agent/prompts.go`. Both
  receive the full state. `interaction.State.Verify` exists (`internal/interaction/state.go`).
- `normalizePromptAccess` keeps the fields it does not name, so `Verify` survives it.
- `verifyShellAdmits` (`internal/tools/policy/verify.go`) admits a build, a test or a readable
  repository script when no write lands in the tracked checkout.
- The `mode.request` tool is in `internal/tools/native/mode_request.go`. Its result's `Summary` is built
  at line 48 with `"%s — mode %s, system access %t"`.
- `factoryReviewerVisualPrompt` and `factoryReviewerVerifyPrompt` are fixed text in
  `web/bridge/factory_prompts.go`, and must stay fixed: they are part of a cached prefix.

## Task 1: the directive and the state line

**Files:** `internal/agent/prompts.go`, `internal/agent/prompts_test.go`.

**Steps:**
1. In the `ModeAsk` case, when `access.Verify` is set, write this text instead of today's:

   "You are in Ask mode with the verify grant. You can investigate, explain, review and compare, and
   you can run tests, builds and repository scripts directly with shell.run, as long as what they
   write stays out of the tracked files: caches, the temporary directory and ignored paths are fine.
   You do not need Act for any of that, so do not ask for it. You cannot edit, create or delete
   tracked files, install dependencies, use the network, or publish. If a command is refused, read
   the reason and run a narrower one."

2. Leave the other text exactly as it is when the grant is not held.
3. In `BuildInteractionStateMessage`, add `, verify=on` after `System=…` only when `access.Verify` is
   set.

**Tests:** `TestAskDirectiveWithVerify` (it names tests, builds and scripts, and contains neither
"require Act" nor "mode.request"), `TestAskDirectiveWithoutVerifyUnchanged` (compared with the full
current string), `TestInteractionStateSaysVerify`,
`TestInteractionStateWithoutVerifyUnchanged`.

**Verify:** `go test ./internal/agent -run 'AskDirective|InteractionState' -count=1`

## Task 2: a refusal that helps

**Files:** `internal/tools/native/mode_request.go`, and its test file beside it.

**Steps:** when the request is denied and the session's current state is Ask with `Verify`, return
D3's sentence as the result. Every other result is unchanged.

**Tests:** `TestModeRequestDeniedNamesVerify`, `TestModeRequestDeniedPlainAskUnchanged`.

**Verify:** `go test ./internal/... -run ModeRequestDenied -count=1`

## Task 3: the review prompt

**Files:** `web/bridge/factory_prompts.go`, `web/bridge/factory_reviewer_prompt_test.go`.

**Steps:**
1. In `factoryReviewerVerifyPrompt`, after the first sentence, add: "Your session holds the verify
   grant, so tests, builds and scripts run directly in Ask mode. Do not request Act: it is always
   refused."
2. In `factoryReviewerVisualPrompt`, at the end of the first bullet, add: "Render them in this
   checkout: pictures in another worker's folder cannot be opened."
3. Update the pinned strings in the prompt tests.

**Verify:** `go test ./web/bridge -run 'ReviewerPrompt|ReviewerVerify' -count=1`

## Final verification

```bash
gofmt -l internal web | (! grep .)
go vet ./...
go test ./internal/agent/... ./web/bridge/... -count=1
```
