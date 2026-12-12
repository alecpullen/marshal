# Factory questions with choices

Status: design, 2026-12-11. Plan:
[`plans/2026-12-11-factory-question-choices-plan.md`](plans/2026-12-11-factory-question-choices-plan.md).

Authored against `main` at `212454a0`.

## Why

When a factory worker stops with `needs_input`, the person gets a free-text
box and nothing else. The worker's report can only carry a `question` and a
`reason` string (`web/bridge/factory_prompts.go`, `ParseFactoryReport` and
`factoryReportFieldsPrompt`), so a worker that has already weighed two or three
ways forward cannot offer them. The person, often on a phone, has to type an
answer the worker could have offered as a tap.

The fleet's own agent questions already work this way: an ACP question offers
its options as buttons, then a free reply (`app/lib/src/model/inbox_model.dart`,
`_questionActions`). A factory question should read the same.

## Depends on

The pull request from branch `fix/factory-question-decisions`, which:
- stores a question decision's question in `FactoryDecision.Question` and the
  worker's reason in `Reason` (before it, the question landed in `Reason` and
  the worker's reason was dropped);
- gives the worker that asked the person's answer in its next prompt (before
  it, the answer was only journalled).

This design builds on both, and its plan runs after that pull request merges.

## Decisions

### C1. A report may offer choices

A `needs_input` report may carry `choices`: an array of objects, each with:
- `label`: what the person taps, a short imperative or noun phrase;
- `detail`: optional, one sentence on what the choice means for the work;
- `recommended`: optional boolean. At most one choice is recommended, and it
  is the worker's own pick.

`choices` is optional. A report without it reads exactly as today.

The worker writes its report as plain markdown, so the choices it offers are a
short list under its question; the bridge's report synthesizer transcribes that
list into the report's `choices` (`host/synthesize_report`'s result carries
them), and the legacy JSON-report fallback reads them from the report itself.

### C2. Choices are cleaned, never a reason to reject

A malformed choice list must not turn a good question into a `worker_failed`
stop, which costs a person more than a question without choices. So the
bridge cleans the list when it builds the report — from the synthesizer's
answer on the path production takes, or from a parsed report on the legacy
fallback:
- labels are trimmed; a choice with an empty label is dropped;
- a label repeating an earlier one (ignoring case) is dropped;
- a label longer than 80 characters, or a detail longer than 280, is cut at a
  word boundary and ends with "…";
- only the first four choices are kept;
- if more than one is recommended, only the first keeps the mark;
- if fewer than two choices remain, the list is dropped: one choice is not a
  choice.

The cleaned list is what the report and the decision carry. Choices on a
`complete` report are ignored.

### C3. The decision carries the choices

`FactoryDecision` gains `choices`, copied from the report when the bridge
raises the question decision. It is `omitempty`, so every decision already in
a journal replays unchanged and every older reader ignores it.

### C4. Answering is unchanged on the wire

A choice is answered with the existing `answer` command, whose `answer` text
is the choice's label. There is no new command, route or MCP tool argument.
Free text stays available beside the choices, for an answer the worker did not
foresee.

### C5. The worker's next prompt says which choice was taken

The answered-question section (added by the dependency) lists the choices the
worker offered and says "The person chose: {label}" when the answer equals a
label, ignoring case and surrounding space. Otherwise it says
"The person answered: {text}", as the dependency does.

### C6. The Studio draws them as the fleet's questions are drawn

On the work item's question ask (`WorkItemView`, `app/lib/src/model/work_item_model.dart`):
- one option action per choice, in order, then the existing free reply;
- the recommended choice's label ends with " (recommended)", so the
  recommendation is in words, never colour alone. Options stay equals: none is
  drawn primary (design-system.md §5's `AskCard` row);
- the ask's body keeps the worker's reason, and gains one line per choice that
  has a detail: "{label}: {detail}".

Tapping an option sends its label at once, with no typing. No kit change:
`AskCard` already draws option actions and a reply (the fleet's questions use
both).

### C7. MCP readers see them for free

`factory_get` reports the open decision through a bounded view of the contract
type, and that view now carries `choices` beside the question, so a client sees
the same labels the Studio taps. `factory_answer_question`'s description says
that an answer may be a choice's label.

## Not in this design

- Choices on any decision kind other than `question`. Retry, stop, accept and
  the need decisions already offer their own commands.
- A structured answer, such as a choice index. The label is the answer, which
  keeps the journal, the command and the MCP tool as they are.
- A notification that carries the choices.
- Asking the planner to offer choices on a draft.
