# Factory verification 4 — Execute criteria and pilot the workflow

**Factory key** `verification-4`

**Needs** Plan 3, which already depends on Plan 1. Plan 2 supplies pilot cost reporting when available and is not needed for correctness.

**Goal** Produce candidate-bound acceptance evidence, gate readiness for required criteria and demonstrate a real acceptance scenario (D4–D5).

**Architecture** Use the bounded runner from Plan 1 and the approval snapshot from Plan 3. Treat verification as a Factory effect, separate from worker verdicts.

**Tech stack** Go, ACP, Flutter and scripted E2E fixtures.

**Spec** [Factory verification](spec.md) and [in-flight work](references.md), included as text in the Factory spec field. Read AGENTS.md and docs/ARCHITECTURE.md.

## Global constraints

Use the current execution base and the existing Factory lifecycle. Keep web/ standard-library-only. Append optional wire fields with omitempty, regenerate the Dart contract and keep old journals byte-stable. Use isolated fixtures and injected dependencies in ordinary tests. Commit each task separately.

## Review focus

- A candidate can masquerade as its own verifier, or a result can arrive after a restack.
- A carried review, known-findings acceptance or retry can bypass an outstanding required criterion.
- A passing case may never observe the actual dependency transition or restart.

## Task 1: Evaluate and recover acceptance evidence

**Files** Extend internal/verification/runner.go, internal/acp/verification.go, web/bridge/{contract/factory.go,factory_controller.go,factory_effects.go,factory_recovery.go}. Add factory_criteria_execution_test.go.

- [ ] Add failing coverage. TestFactoryCriteriaExecution covers an independent verifier, case mismatch, revision and head change, profile revocation, request replay, reused pass, verifier timeout, cancellation and an unrelated item progressing.
- [ ] Run `scripts/test.sh quick ./internal/verification ./internal/acp ./web/bridge -run TestFactoryCriteriaExecution` and confirm the test reaches the missing behaviour.
- [ ] Run the approved case via a verifier outside the candidate’s write boundary against a disposable candidate target. Separate candidate process output from the verifier verdict. Wire an explicit effect before readiness when CI has passed. Bind artifact and result to criterion, candidate, environment and revision. Journal intent and outcome, cap elapsed time and clean up on every exit. Record interrupted and unavailable explicitly. Regenerate Dart.
- [ ] Repeat the focused test and commit the completed task.

## Task 2: Require passing evidence and show next actions

**Files** Extend web/bridge/{factory_controller.go,factory_ready_conflict.go,factory_completion_batch.go,factory_surfaces.go} as needed. Extend app/lib/src/{model/factory_change.dart,ui/factory/checks_tab.dart} and reuse existing decision controls. Add factory_criteria_gate_test.go and a focused Studio test.

- [ ] Add failing coverage. TestFactoryCriteriaGate covers passing CI plus required failure, stale pass after restack, an observe failure, an explicit approved revision or retry, manual merge observed separately and all normal readiness entry points.
- [ ] Run `scripts/test.sh quick ./web/bridge -run TestFactoryCriteriaGate` and confirm the test reaches the missing behaviour.
- [ ] Centralize the gate and use it at readiness derivation, dispatch and relevant authorized merge routes. Reuse existing decision and retry seams. Recheck evidence at the actual effect boundary and scope completion handling to actions relying on the item’s verified candidate. In Studio show stale and current results, mode, reason and safe artifact links. Keep CI verdicts and code reviews distinct.
- [ ] Repeat the focused test and commit the completed task.

## Task 3: Prove a real acceptance case

**Files** Extend scripts/e2e/{checks_ops.py,harness.py,README.md} or add a narrow fixture beside them. Document docs/factory-verification/acceptance-pilot.md.

- [ ] Add failing coverage. TestFactoryCriteriaRestartPilot exercises a queued dependent before restart, after restart and after predecessor readiness. Run the same assertions against a fixture that incorrectly starts the dependent early and require failure.
- [ ] Run `scripts/test.sh quick ./web/bridge -run TestFactoryCriteriaRestartPilot` and confirm the test reaches the missing behaviour.
- [ ] Reuse existing fake forge and local scripted E2E drivers. Supply a repeatable opt-in isolated smoke run with an immutable verifier and no live credentials. Start the pilot in observe mode. Show the recorded evidence in Checks and compare times/requests with Plan 2 where available.
- [ ] Repeat the focused test and commit the completed task.

## Acceptance

Run `scripts/test.sh quick ./internal/verification ./internal/acp ./web/bridge/...` and `cd app && flutter test`. Demonstrate the scripted negative control and a passing isolated run. Record which workspace capabilities were verified.
