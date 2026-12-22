# Factory worker questions — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md)
**Factory key** `factory-worker-questions`
**Needs** None.
**Not alongside** `factory-decision-cards` (5b5417c0): both add decision
fields.
**Authored against** `main` at `f58a6a932`. Re-find the anchors on your base.
**Skill:** `marshal-writing-plans`

## Goal

A factory worker's mid-turn `session/request_question` is answered with its
recommended option, or shown on the item as a decision whose answer resolves
the request. It is never left parked unseen.

## Assumptions

- In `web/bridge/registry.go`:
  - `Registry.Pending(sessionID) string` returns `"approval"`/`"question"`/"";
  - `Registry.PendingRequest(sessionID) (contract.PendingRequest, bool)`
    returns `{kind, id, sessionId, params, at}`. For a question, `params`
    holds `{sessionId, questionId, questions: [{question, options: [{label,
    description}]}]}`;
  - `Registry.ResolveQuestion(sessionID, questionID, Answers)`.
- `Fleet.ResolveQuestion(sessionID, id, a)` is in `fleet.go` (around line
  1727). `Fleet.runtimeForAgent(id)` gives the agent's runtime, whose `reg`
  is its registry.
- `contract.Answers{Answers []Answer{Question, Answer}, Declined bool}` is in
  `contract/answers.go`.
- In `factory_controller.go`:
  - `answerRecommendedQuestions(ctx)` runs each pass and calls
    `answerRecommendedQuestion(item)`;
  - `factoryRecommendedChoice(choices)` (around line 4857) picks the
    recommended label;
  - `answersRecommendation(projectRoot)` is the switch.
- The local host is `factoryLocalHost` (`factory_host.go`), and the peer host
  is `factoryPeerHost` (`factory_host_peer.go`). Both implement the effects
  seam; optional capabilities are type-asserted, like `CancelChildren`.
- `stopWorker` is in `factory_controller.go`. Its refusal text "turn is not
  confirmed idle" comes from the worker runtime check; find it with
  `grep -rn "not confirmed idle" web/bridge/*.go`.
- The prompt constants are in `factory_prompts.go`; see
  `factoryChoicesOfferPrompt`.
- `FactoryDecision` is in `factory_types.go`, mirrored in
  `contract/factory.go`.

## Contracts

```go
// optional seam on the effects host
type factoryWorkerQuestions interface {
	PendingQuestion(ctx context.Context, item FactoryItem, worker FactoryWorker) (factoryWorkerQuestion, bool, error)
	AnswerQuestion(ctx context.Context, item FactoryItem, worker FactoryWorker, questionID string, a Answers) error
}
type factoryWorkerQuestion struct {
	ID        string
	SessionID string
	Questions []struct {
		Question string
		Options  []FactoryChoice
	}
}

// contract.FactoryDecision gains:
WorkerRequest *FactoryWorkerRequest `json:"workerRequest,omitempty"`
type FactoryWorkerRequest struct {
	SessionID  string `json:"sessionId"`
	QuestionID string `json:"questionId"`
}
```

## Task 1: read and answer a worker's pending question

**Files:**
- `web/bridge/factory_host.go`
- `web/bridge/factory_host_peer.go`, plus the peer route that serves it (find
  `"cancel-children"` and mirror it)
- `web/bridge/factory_worker_questions.go` (new)
- `web/bridge/factory_worker_questions_test.go` (new)

**Steps:**
1. Local host:
   - `PendingQuestion` resolves the worker's runtime, the same way
     `workerRuntime` does (`factory_workers.go`, around line 1646), and calls
     `rt.reg.PendingRequest(worker.SessionID)`. When the kind is `question`,
     decode `params` into `factoryWorkerQuestion`;
   - `AnswerQuestion` calls `fleet.ResolveQuestion(worker.SessionID,
     questionID, a)`.
2. Peer host: two calls, `pending-question` and `answer-question`, served by
   the peer route next to `cancel-children`.
3. Map options to `FactoryChoice{Label, Note: description}`. Keep the label
   exactly as sent, including any "(recommended)" suffix, so that answering
   matches what the agent offered.

**Tests:**
- `TestLocalPendingQuestionDecodes`, using a registry with a parked question
  (see the existing registry tests for parking one).
- `TestLocalAnswerQuestionResolves`.

**Verify:** `go test ./web/bridge -run 'PendingQuestion|AnswerQuestion' -count=1`
passes.

## Task 2: the pass answers or surfaces it

**Files:**
- `web/bridge/factory_worker_questions.go`
- `web/bridge/factory_controller.go`, called from the pass next to
  `answerRecommendedQuestions`
- `web/bridge/factory_types.go`
- `web/bridge/contract/factory.go`
- `app/lib/src/client/contract.g.dart` (regenerated)
- `web/bridge/factory_worker_questions_test.go`

**Steps:**
1. Add `c.handleWorkerQuestions(ctx)`. For each `c.store.List()` item whose
   last effect is `dispatched` and has kind `implement`, `review` or
   `describe`, with a worker:
   - if the host lacks the seam, skip it;
   - call `PendingQuestion`. If there is none and the item's decision has
     `WorkerRequest`, clear that decision (`internalUpdate`,
     `worker_question_gone`) and restore the state the effect runs in;
   - if there is one, there's exactly one question, `factoryRecommendedChoice`
     finds a single recommended option, and `c.answersRecommendation(item.ProjectRoot)`
     is on: call `AnswerQuestion` with that label, then journal a
     `worker_question_answered` event: "<question> → <label>"; set `Auto` if
     the field exists;
   - otherwise, if the item has no decision yet: journal a `question`
     decision with `Question` = the first question, `Choices` = its options,
     `WorkerRequest` set, and the state `needs_input`. Leave the effect
     dispatched.
2. In the `answer` command path, when `Decision.WorkerRequest != nil`: don't
   prepare a new turn. Call `AnswerQuestion` with the answer text (a choice
   label or free text), clear the decision, and return the item to its
   effect's running state. Do the host call before the journal write. If the
   call fails because the request is gone, clear the decision anyway, with an
   event saying so.
3. Regenerate Dart:
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.

**Tests:**
- `TestWorkerQuestionRecommendedAnsweredAutomatically`
- `TestWorkerQuestionWithoutRecommendationBecomesDecision`
- `TestAnswerWorkerQuestionResolvesRequest`: the effect stays dispatched and
  no new effect is added.
- `TestWorkerQuestionGoneClearsDecision`
- `TestWorkerQuestionRecommendationSwitchOff`: the switch is off, so the
  question becomes a decision.

**Verify:** `go test ./web/bridge -run 'WorkerQuestion' -count=1` passes, and
so does `go test ./web/bridge/contract/dartgen -count=1`.

## Task 3: honest refusals and the prompt line

**Files:**
- `web/bridge/factory_controller.go` and `factory_recovery.go` (the messages)
- `web/bridge/factory_prompts.go`
- tests

**Steps:**
1. Where `stop_worker` reports "turn is not confirmed idle", and in
   reconcile's `recovering` message: if `PendingQuestion` finds one, say "the
   worker is waiting on a question: <first 120 chars>; answer it on the item".
2. Add the D5 sentence to the implementer and reviewer prompt constants, next
   to `factoryChoicesOfferPrompt`. Update any prompt golden tests;
   `grep -rn factoryChoicesOfferPrompt web/bridge/*_test.go` finds them.

**Tests:** `TestStopWorkerNamesPendingQuestion`, plus updated prompt goldens.

**Verify:** `go test ./web/bridge -run 'StopWorker|Prompt' -count=1` passes.

## Final verification

```bash
gofmt -l web/ | (! grep .)
go vet ./web/...
go test ./web/bridge/... -count=1
```
