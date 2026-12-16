# Direct CI repair in Marshal Factory

Factory: `key: factory-direct-ci-repair`, `needs: []`, `notAlongside: []`.

**Goal:** Route supported CI failures straight to the approved implementer and avoid reviewing candidates that will immediately go back for repair.

**Architecture:** Classify existing check evidence in the bridge. Reuse the existing review, repair, worker, CI and readiness state machines. Persist only enough diagnostic evidence to replay and explain the decision.

**Tech stack:** Go, Factory journal, current GitHub forge adapter and generated Dart contract.

**Spec:** [Direct repair of clear Factory CI failures](spec.md). The same text travels in the Factory spec field. Authored against `0d0709784`. Read AGENTS.md and docs/ARCHITECTURE.md. Recheck file anchors on the execution branch. There is no dependency on OCR.

## Global constraints

Keep the bridge standard-library-only. Append optional journal fields with omitempty and regenerate the Flutter contract. Preserve the existing CI evaluator and readiness rules. Use isolated fixtures and injected effects for tests. Do not modify live workflows, start a daemon or call a real provider from tests. Land one commit per task.

## Review focus

- A red check alone cannot prove a repairable failure.
- A failed check on another head or from an earlier attempt cannot start a repair.
- Resuming a worker and restarting the daemon cannot spend another shortcut.
- A skipped review cannot clear readiness or count toward convergence.
- A large log or log with instructions cannot inflate or direct the repair prompt.

## Task 1: Classify clear failed CI checks

**Files:** Add `web/bridge/factory_ci_repair.go`, `web/bridge/factory_ci_repair_test.go` and representative fixtures in `web/bridge/testdata/`. Read `web/bridge/factory_forge.go`, `web/bridge/forge_github_factory.go`, `web/bridge/forge_github.go` and `.github/workflows/go-checks.yml`.

**Interface:** `factoryDirectCIFailures(ci FactoryCI, expected []FactoryCheckKey, head string) ([]factoryCIFailure, bool)`. Each private result names the check key and run ID and bounded package/test pairs for that check. Controller checks approval, PR and round state separately.

- [ ] Add `TestFactoryDirectCIFailures`. Use a timestamped named test failure followed by its package footer as the positive case. Cover plain output, subtests, multiple supported failed checks, nil inputs, empty logs, generic FAIL, previous-head checks, duplicate or missing expected rows, optional failures, queued retry, AppID mismatch, truncated logs, build/setup failure, timeout, network failure and mixed failure classes. Require fallback if any failed check is unsupported or the package association is ambiguous.
- [ ] Run `scripts/test.sh quick ./web/bridge -run '^TestFactoryDirectCIFailures$'` and confirm the classifier is missing.
- [ ] Implement D1. Use the current evaluator for overall state and separately verify terminal required rows because its failed state can outrank waiting. Parse only the currently retained log, with bounded scans and stable output ordering. Include sanitization tests for timestamps, invalid UTF-8, control characters, overlong identifiers and untrusted log prose. Keep diagnostics to parsed identifiers. No new forge calls.
- [ ] Rerun the focused test and commit the classifier and fixtures.

## Task 2: Route eligible rounds through the normal implementer

**Files:** Modify `web/bridge/factory_controller.go`, `web/bridge/factory_ci_repair.go`, `web/bridge/factory_workers.go` as needed for pre-prompt worker checks and `web/bridge/contract/factory.go`. Test in `web/bridge/factory_ci_repair_controller_test.go` and existing journal tests. Regenerate `app/lib/src/client/contract.g.dart`.

**Interface:** Append optional `FactoryEffect.DirectCIRepair` with JSON field `directCiRepair`. Its typed payload holds source round number, approval revision, source head and the bounded checks and test identifiers from D1. Use it on a dedicated repair resume only when needed and on the implementation effect that consumes the shortcut. Keep the existing effect kinds and outcomes.

- [ ] Add `TestFactoryDirectCIRepairRoute`. Starting from an implementer parked after publish, prove eligible evidence derives implementer resume and a round-two implement, without a reviewer spawn or review. Exercise exhaustion before launch, changed approval or PR head/base, carried review, missing or older observations, CI rerun after resume, paused lane, worker replacement and restart after prepare. Prove only one direct implement is consumed per approval and subsequent failures follow the existing path. Add replay coverage for omitted legacy fields and the new payload.
- [ ] Run `scripts/test.sh quick ./web/bridge -run 'TestFactoryDirectCIRepairRoute|TestFactory.*Replay'` and confirm new behaviour fails.
- [ ] Implement D2 at the implementer-park switch in the controller. Derive implement through the common gates so a parked worker resumes using established lifecycle rules. Bind and revalidate evidence at dispatch. Test worker checkout head and cleanliness before the direct repair prompt using the existing Git observation seam. Reuse recovery for drift or ambiguous completion. Persist the compact payload with the effect, and append a single history entry on implementation preparation using the same state transition. Validate new payload bounds wherever stored effects are validated. Keep fallback to the existing observation and review path when any predicate is uncertain. Do not fabricate a reviewer verdict or reset a grant.
- [ ] Run `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`, repeat focused tests, and commit the lifecycle and contract changes.

## Task 3: Send concise evidence and prove review calls are avoided

**Files:** Modify `web/bridge/factory_prompts.go` and `web/bridge/factory_prompts_test.go`. Add the end-to-end scripted case to `web/bridge/factory_ci_repair_controller_test.go`. Update the CI and review transition in `docs/studio-fleet-factory/factory-queue-spec.md`.

- [ ] Add `TestFactoryDirectCIRepairPrompt` asserting the D3 summary, its budget, approved plan, previous findings when applicable, and existing needs_input semantics. Put a canary instruction in the raw CI log and prove it never reaches this prompt. Prove legacy repairs still use their existing evidence. Add `TestFactoryDirectCIRepairThenReview` that drives publish, clear failed CI, direct repair, republish, passed CI and a completed review. Assert zero reviewer invocations on the broken head, one on the passing head, and readiness only after the review. Run an unsupported failure fixture through the existing failed-CI review branch as a comparison.
- [ ] Run `scripts/test.sh quick ./web/bridge -run 'TestFactoryDirectCIRepair|TestFactoryLoopFailedCICleanReviewRepairs'` and confirm the prompt or end-to-end assertions fail.
- [ ] Render D3 from immutable effect evidence. Keep ordinary prompt behavior and safely truncate or omit forged or invalid check links. Document supported evidence, the one-attempt rule, fallback, and how to see the routing decision in the journal.
- [ ] Repeat the focused tests. Run `scripts/test.sh quick ./web/bridge/...` for integration, replay and wire regressions. Commit the prompt, tests and documentation.

## Acceptance

A scripted run proves one skipped reviewer invocation on a qualifying broken head, one implementer repair and readiness only after required CI and a valid review on the successor. Unsupported, unsettled and stale CI retain existing behavior. Report the fixture counts, verification commands and unsupported cases. Provide one example of a supported Go diagnostic and one fallback in the implementation report. No OCR integration is required.
