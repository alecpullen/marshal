# Factory worker questions: a worker's mid-turn question is answered or surfaced

## Problem

On 2026-12-21 at 18:42Z, the store hot-set implementer (029fee61, agent
`53db7f407c83b01a`) asked a question in the middle of its turn: a
`session/request_question` with four options, the first labelled
"(recommended)": "Finish Task 4 and run all verification".

The bridge parked the question in its registry. The agent row showed
`awaiting-question`, and the inbox listed the agent under `needsYou`. Nothing
reached the factory:

- the item stayed `implementing` for 35 minutes, with its implement effect
  `dispatched`;
- `reconcile` turned it into `recovering` ("implement outcome or worker
  ownership unconfirmed");
- `stop_worker` was refused: "turn is not confirmed idle".

The item page never showed the question. The factory's recommended-answer
path (`answerRecommendedQuestions`, `factory_controller.go`) only reads an
item's `Decision`, which a worker's *final report* produces, so it never saw
this question. The work resumed only after I answered it by hand through
`POST /api/questions/{id}`.

## Design

- **D1 — the factory sees worker questions.** Each pass, for each live item
  with a dispatched implement, review or describe effect, the controller asks
  the fleet whether the effect's worker session has a pending request
  (`Registry.PendingRequest(sessionID)` with kind `question`). It does this
  through a new seam method on the effects host, so peer hosts can answer too.
- **D2 — recommended options are taken.** The question is answered with the
  recommended option when all of the following hold:
  - it has exactly one question;
  - exactly one option's label ends with "(recommended)", matched
    case-insensitively, and that suffix is ignored when the option is sent back;
  - `answersRecommendation(projectRoot)` is on, the same switch
    `answerRecommendedQuestion` uses.

  The factory answers it through `Fleet.ResolveQuestion(sessionID, id, …)` and
  journals `worker_question_answered`, with the question, the chosen label
  and `Auto: true` if `FactoryEvent.Auto` exists. The turn just carries on.
- **D3 — anything else is surfaced.** Otherwise the item gets a `question`
  decision (`needs_input`) whose choices are the request's options. The
  decision also records the pending request (`Decision.WorkerRequest
  {sessionId, questionId}`) and leaves the effect dispatched. Answering the
  decision (the existing `answer` command) resolves the pending request
  instead of starting a new turn, and clears the decision. If the request has
  already gone, because the turn ended, the decision is cleared at the next
  pass.
- **D4 — honest refusals.** When a worker's session has a pending question,
  `stop_worker` and the recovery message name it: "the worker is waiting on
  a question: <first 120 chars>". They don't say "turn is not confirmed idle".
- **D5 — the prompt.** The implementer and reviewer prompts add one line: "Do
  not ask the person questions mid-turn. When you need a decision, commit what
  is done and end the turn with your question and options in the report."

## Non-goals

- Permission (approval) requests. Factory workers run with factory access
  rules, and a pending approval is a separate path.
- Changing how final-report questions are answered.

## Acceptance

- A fake host session with a pending question that has one "(recommended)"
  option is answered within one pass. Its turn resumes, and a
  `worker_question_answered` event is recorded.
- A question with no recommendation becomes a `question` decision with its
  options. Answering it resolves the pending request, and the effect stays
  dispatched.
- With a pending question, `stop_worker` is refused with a message that
  names the question.
