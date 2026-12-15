# CI speed 4: check before pushing

Factory: `key: ci-speed-4`, `needs: []`, `notAlongside: [ci-speed-3]`.

A project can name a quick check command in its factory configuration. The
factory runs it in the item's checkout before it pushes a round. A failure
goes straight back to the implementer in the same round, so a failure the host
can find costs minutes, not a 15–20 minute CI round.

- **Design:** [design.md](../design.md), C4.
- **Authored against:** `main` at `3b01a687c`.
- **Executed as:** one commit per task, `ci-speed-4: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.

## Findings

1. **Publishing.** The `publish` effect (`web/bridge/factory_effects.go`,
   `case "publish"`, around line 398):
   - takes the worker's checkout (`f.git.checkout`);
   - commits the session's changes (`commitSession`);
   - pushes with `f.git.Publish`, recording the head and tree.
2. **Configuration.** `contract.FactoryConfig`
   (`web/bridge/contract/factory.go:99`) is the approved configuration an item
   carries. Project defaults for it come from factory authoring plan 4's
   `factory_defaults`, if that has landed. Otherwise they come from the draft's
   own config.
3. **Where repairs come from.** `BuildFactoryRepairPrompt`
   (`web/bridge/factory_prompts.go:687`) writes "CI failure" lines from failed
   checks' log tails. A pre-push failure can use the same shape.
4. **Where commands run.** The bridge already runs git in the item's checkout
   on the host. A containerized worker's checkout is on the host too, mounted
   into its container. Check `f.git.checkout` to confirm, and run the check on
   the host either way.
5. **Marshal's own checks.** `scripts/test.sh changed --base REF` tests the
   Go packages a diff can affect. The app's checks are `flutter analyze` and
   `flutter test` in `app/`.

## Decisions

1. **The setting.** `FactoryConfig.PrePushCheck` holds:
   - `command`: a list of arguments, never a shell string;
   - `timeoutSeconds`: default 900, at most 3600;
   - `env`: names only, read from the host's own environment.

   It is optional, and empty means no check, as today.
   - The command runs in the checkout with the target branch's head in
     `MARSHAL_CHECK_BASE`.
   - A project can point the command at a script of its own.
2. **Marshal's script.** `scripts/ci/prepush.sh`:
   - runs `scripts/test.sh changed --base "$MARSHAL_CHECK_BASE"`;
   - adds `flutter analyze` and `flutter test` when the diff touches `app/`
     and `flutter` is on the path;
   - says which ran.

   Strix's Marshal drafts set `command: ["scripts/ci/prepush.sh"]`.
3. **When it runs.** In `publish`, after the commit and before the push.
   - **On success:** push as today.
   - **On failure or timeout:** nothing is pushed. The effect completes with
     a `prepush_failed` outcome that carries the command's last 64 KiB of
     output, cut with the check log rule `tailString` uses.
4. **What follows a failure.**
   - The implementer resumes in the same round with a prompt naming the
     command and its output, in the same shape as a CI failure.
   - No round is spent, and the round allowance applies as it does to a
     repair.
   - After three pre-push failures in a row on one round, the factory raises a
     decision instead of resuming again. Factory journal size plan 3's
     repeated-failure rule covers this if it has landed; otherwise add the
     count here.
5. **A check that cannot run.** A missing command, or a non-executable script,
   is a decision for a person. The implementer is not asked to fix the host.
6. **Visibility.** The round records that a pre-push check ran, how long it
   took, and whether it passed. The item's timeline shows it.

## Non-goals

- Replacing CI. CI still runs on every push and still decides readiness.
- Running the check in a container. It runs where `publish` runs.

## Contracts

- `contract.FactoryConfig.PrePushCheck {Command []string; TimeoutSeconds int;
  Env []string}`. Regenerate the Dart contract, and show the setting
  read-only on the item's configuration in the Studio.
- Effect outcome `prepush_failed` with `Output` (string).
- `scripts/ci/prepush.sh`.

## Tasks

1. **The setting.** Implement Decision 1 with validation: an empty command
   list, an over-limit timeout and a relative path that leaves the checkout
   are all refused.
   - Tests: `TestPrePushCheckConfigValidates`,
     `TestNoPrePushCheckPublishesAsToday`.
2. **Running it in `publish`.** Implement Decision 3.
   - Tests: `TestPassingPrePushCheckPushes`,
     `TestFailingPrePushCheckPushesNothing`,
     `TestPrePushCheckTimeoutIsAFailure`,
     `TestPrePushCheckSeesTheBase`.
3. **The repair.** Implement Decisions 4 and 5.
   - Tests: `TestPrePushFailureResumesTheImplementerInTheSameRound`,
     `TestThirdPrePushFailureRaisesADecision`,
     `TestMissingPrePushCommandIsADecision`.
4. **Marshal's script.** Implement Decision 2, with a shell test against a
   fixture checkout: a Go-only change, an app change, and a missing
   `flutter`.
5. **Visibility.** Implement Decision 6, plus the Studio's read-only display
   with a widget test.
6. **Documentation.** Describe the setting in the factory spec and
   `docs/studio-fleet-factory/README.md`, and mark C4 done in
   `docs/ci-speed/design.md`.

## Verification

`CGO_ENABLED=1 go test ./web/bridge/...`, `go vet ./web/...`, `gofmt -l web`,
`shellcheck scripts/ci/prepush.sh`, the Dart contract currency test, and
`cd app && flutter test`.
