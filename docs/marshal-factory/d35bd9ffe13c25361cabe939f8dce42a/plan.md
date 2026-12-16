# Rounds that count 2: round causes and the allowance

**Goal**: each round records why it was started. The allowance counts only repairs: `first`, `ci`, `review` and `continuation`. An answered question and an interrupted implement resume in the same round. Free work is bounded by the repeated-failure decision.

**Base**: current `origin/main`, after [plan 1](2026-12-15-01-round-reason-plan.md). **Design**: [Rounds that count](../design.md), D1 and D2.

**Scope and assumptions**:

- **Code:**
  - `web/bridge/contract/factory.go` (`FactoryRound`: a `causes` list), and its Dart regeneration;
  - `web/bridge/factory_controller.go`: where a round is appended (the `implement` case near the round append), the allowance check (`factoryAllowance` and the `exhausted` decision), and the resume after a question (`resumed_after_waiting`);
  - `web/bridge/factory_recovery.go`: the `worker_failed` decision after a confirmed-stopped worker, which today says a retry "requires additional allowance";
  - `web/bridge/factory_status.go` (`factoryNextRound`, `factoryRetryNeedsRounds`);
  - tests.
- **Old journals:** a round journalled before this change has no causes and counts as today. Replaying an old journal must give the same allowance arithmetic.
- **Unchanged:** *CI speed 4*'s pre-push rule (same round, no charge), and restack repairs (already free).

## Task 1: a round's causes

- [ ] Write the failing tests first. A round records its causes from plan 1's derivation, and a round can carry several:
  - `first`;
  - `ci` (a failed check);
  - `review` (findings);
  - `continuation`;
  - `conflict`;
  - `question`;
  - `resume`.
- [ ] Add the field to the contract, regenerate `contract.g.dart`, and pin the JSON tag in the contract's tag test.

## Task 2: only repairs count

- [ ] Write the failing tests first:
  - an item with five repair rounds and any number of `conflict`, `question` or `resume` rounds stops `exhausted` at the sixth repair, not earlier;
  - a journal with rounds that have no causes counts every one of them, as today;
  - `factoryNextRound` and `factoryRetryNeedsRounds` agree with the new count.
- [ ] Count repair rounds in the allowance check and in the status helpers. Keep round numbers as they are: they still number every round, for history.

## Task 3: work that stays in its round

- [ ] Write the failing tests first:
  - an implement that asked a question and was answered resumes in the same round, and no new round is appended;
  - an implement that ended with no outcome because of a daemon restart, a recovery or a confirmed-stopped worker resumes in the same round;
  - the `worker_failed` decision after a confirmed stop no longer says the retry needs allowance, and the retry spends none;
  - after three free resumes in a row on one round, the factory raises the repeated-failure decision instead of resuming. Use *Factory journal size* plan 3's `repeated_failure` if it has landed; otherwise add the count here, as *CI speed 4* does.
- [ ] Make those resumes continue the current round.

## Verify

- Run `go test ./web/bridge/...`, `go vet ./web/bridge/` and `TestWebIsStdlibOnly`.
- Run `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent`, and `flutter analyze` in `app/`.
- Replay a copy of strix's journal, or a fixture built from its shapes, and say in the pull request how many items' allowance changed.
- Commit each task separately.
