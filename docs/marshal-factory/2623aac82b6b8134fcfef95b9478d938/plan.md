# The work item's Overview, on the daemon: implementation plan

**Goal.** The daemon can say what a work item is for, what is happening now, how far its plan
steps have got, and how long each round and worker took.

**Spec.** `docs/work-item-overview/feature-spec.md` (O1 to O6, O10 to O17).

**Base commit.** `147b02ec4` on `main`.

**Non-goals.** No screen changes. No model call beyond the report structuring that already
runs. No change to when a round is granted or an item stops. The timeline, status and stories
routes keep their answers.

**Assumptions.**

- An `implement` effect carries its round; a `review`, `publish`, `park` or `spawn` effect
  carries round 0, so those are placed in a round by time.
- A round's `finishedAt` is set only by a completed review. A round sent back by checks or a
  conflict never gets one.
- `web/` is standard library only. The wire shapes of the report structuring call exist twice:
  `internal/acpwire/synthesize.go` and `web/bridge/factory_synthesize.go`.

## Contracts

### Wire types

In `web/bridge/contract/factory.go`, each new field appended last in its struct and omitted
when empty, so older journal records keep their bytes:

```go
// FactoryStepReport is what an implementer's report says of one plan step.
type FactoryStepReport struct {
	// Number is the N of the plan's `## Task N` heading.
	Number int `json:"number"`
	// State is "done" or "left".
	State string `json:"state"`
}

// FactoryStepCommit is the first commit that named a plan step, and when it was made.
type FactoryStepCommit struct {
	Number int       `json:"number"`
	At     time.Time `json:"at"`
}

// FactoryReport gains:
	// PlainSummary is what changed and what is left, in two plain sentences.
	PlainSummary string `json:"plainSummary,omitempty"`
	// Steps is what the report says of each plan step, by number, each once.
	Steps []FactoryStepReport `json:"steps,omitempty"`

// FactoryOutcome and FactoryRound each gain:
	// StepCommits is the plan steps the branch's commits name at the end of the turn.
	StepCommits []FactoryStepCommit `json:"stepCommits,omitempty"`
```

New file `web/bridge/contract/factory_overview.go`:

```go
// FactoryItemOverview is GET /api/factory/items/{id}/overview: what a work item is for, what is
// happening now and how far it has got, in the daemon's words. It is worked out on each read.
type FactoryItemOverview struct {
	ItemID string `json:"itemId"`
	// Goal is the plan's own goal as Markdown, at most 400 characters, or empty.
	Goal    string                  `json:"goal,omitempty"`
	Now     FactoryOverviewNow      `json:"now"`
	Changed *FactoryOverviewChanged `json:"changed,omitempty"`
	// Steps is in plan order, Rounds and Workers newest first.
	Steps   []FactoryOverviewStep   `json:"steps"`
	Rounds  []FactoryOverviewRound  `json:"rounds"`
	Workers []FactoryOverviewWorker `json:"workers"`
}

// FactoryOverviewNow is the one thing happening now.
type FactoryOverviewNow struct {
	// Kind is person, ready, working, waiting or over.
	Kind   string `json:"kind"`
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
	// Since is when it began, or zero when the records do not say.
	Since time.Time `json:"since"`
}

// FactoryOverviewChanged is the newest report's account of the change, and its round.
type FactoryOverviewChanged struct {
	Text  string `json:"text"`
	Round int    `json:"round"`
}

// FactoryOverviewStep is one plan step.
type FactoryOverviewStep struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	// State is done, doing, pending, left or unconfirmed.
	State string `json:"state"`
	// Seconds is how long the step took, or 0 when that is not known.
	Seconds int64 `json:"seconds,omitempty"`
}

// FactoryOverviewRound is one round's time and what came of it.
type FactoryOverviewRound struct {
	Number    int       `json:"number"`
	StartedAt time.Time `json:"startedAt"`
	// EndedAt is zero while the round runs.
	EndedAt time.Time `json:"endedAt"`
	// Phase is build, checks, review or person while the round runs, else empty.
	Phase         string `json:"phase,omitempty"`
	BuildSeconds  int64  `json:"buildSeconds"`
	ChecksSeconds int64  `json:"checksSeconds"`
	ReviewSeconds int64  `json:"reviewSeconds"`
	PersonSeconds int64  `json:"personSeconds"`
	Line          string `json:"line,omitempty"`
}

// FactoryOverviewWorker is one worker's part. A worker that did several rounds is one row.
type FactoryOverviewWorker struct {
	AgentID   string `json:"agentId"`
	SessionID string `json:"sessionId,omitempty"`
	Role      string `json:"role"`
	// Round is the newest round it took part in, or 0 before its first turn.
	Round int `json:"round,omitempty"`
	// State is working, waiting or finished.
	State   string `json:"state"`
	Line    string `json:"line"`
	Seconds int64  `json:"seconds"`
}
```

The kinds, states and phases above are string constants in that file, named
`FactoryOverviewNowPerson`, `FactoryOverviewStepDone`, `FactoryOverviewPhaseBuild`,
`FactoryOverviewWorkerWorking` and so on.

### The report structuring call

`acpwire.SynthesizeReportParams` and `factorySynthRequest` gain:

```go
	// PlanSteps is the plan's steps, for an implementer's report. The plan text beside it is
	// cut short, so this is the only full list.
	PlanSteps []SynthesizePlanStep `json:"planSteps,omitempty"`
```

with `SynthesizePlanStep{Number int "number"; Title string "title"}` in `acpwire` and
`factorySynthPlanStep` with the same fields in the bridge. `acpwire.SynthesizeReportResult` and
`factorySynthResponse` gain `PlainSummary string "plainSummary"` and
`Steps []SynthesizeStepReport "steps"` (bridge: `[]FactoryStepReport`), where
`SynthesizeStepReport` has `Number int "number"` and `State string "state"`.

### Functions in `web/bridge/factory_steps.go` (new)

```go
// factoryPlanStep is one `## Task N` section of a plan: its number, its title and the
// repository paths its Files paragraph names.
type factoryPlanStep struct {
	Number int
	Title  string
	Files  []string
}

// factoryPlanSteps reads the plan's steps in order, each number once. Headings inside a code
// fence are not steps. It answers nil for a plan with none.
func factoryPlanSteps(plan string) []factoryPlanStep

// factoryStepNumbers is the step numbers one commit message names: every `Plan-step:` line, and
// a subject in the older "...: task N — title" form. It answers nil when it names none.
func factoryStepNumbers(message string) []int

// factoryStepWork is what a checkout says of the steps: the first commit that named each, and
// the paths changed since the newest of them, committed or not.
type factoryStepWork struct {
	Commits []FactoryStepCommit
	Touched []string
}

// readFactoryStepWork reads dir's commits from base to HEAD, and, when touched is set, the paths
// changed since the newest numbered commit. It runs local git only. An error means the
// commits could not be read; paths that cannot be read leave Touched nil.
func (g *gitRunner) readFactoryStepWork(ctx context.Context, dir, base string, touched bool) (factoryStepWork, error)

// factoryStepStates is where each step stands, from the journal and, when live is not nil, the
// running implementer's checkout. It answers one entry for every step, in plan order.
func factoryStepStates(item FactoryItem, steps []factoryPlanStep, live *factoryStepWork) []contract.FactoryOverviewStep

// factoryStepsReviewSection asks a reviewer to check the steps that are left or unconfirmed. It
// is empty when there are none.
func factoryStepsReviewSection(item FactoryItem) string
```

The item's plan is read with the existing `factoryItemPlan` (`factory_plan_check.go`), which
answers the plan and its config.

### Functions in `web/bridge/factory_overview.go` (new)

```go
// factoryOverview works out the item's overview at now. live is the running implementer's
// checkout, or nil. waiting and since are the queue's own answer to who has the next move.
func factoryOverview(item FactoryItem, live *factoryStepWork, waiting string, since, now time.Time) contract.FactoryItemOverview

// factoryPlanGoal is the plan's stated goal as one paragraph, cut at a sentence end to 400
// characters. It answers "" when the plan states none.
func factoryPlanGoal(plan string) string

// factoryFirstSentences is the first n sentences of text on one line. A dot inside a word, a
// path or a code span does not end a sentence.
func factoryFirstSentences(text string, n int) string

// factoryItemOverviewRoute serves GET /api/factory/items/{id}/overview.
func (s *Server) factoryItemOverviewRoute(api FactoryAPI)
```

## Task 1: steps are asked for, and recorded

**Goal.** An implementer is asked to name each step, and the journal keeps the steps its commits
named.

**Files.** `web/bridge/contract/factory.go`, `web/bridge/factory_steps.go`,
`web/bridge/factory_prompts.go`, `web/bridge/factory_workers.go`,
`web/bridge/factory_controller.go`, `web/bridge/factory_steps_test.go`,
`web/bridge/factory_prompts_test.go`, `app/lib/src/client/contract.g.dart`.

**Steps.**

1. Add the contract types and fields. Regenerate the Dart contract with the command in
   AGENTS.md. The new fields are optional, so no Dart switch or fixture changes.
2. Write `factoryPlanSteps`, `factoryStepNumbers` and
   `readFactoryStepWork`. Reuse `factoryPlanTaskHeading`'s form for the heading and
   `factoryTaskCommit` for the older subject form. Two exact forms:
   - the trailer: `(?im)^plan-step:\s*(\d+)\s*$`;
   - a step's Files paragraph starts at a line beginning `**Files.**`, `**Files:**` or
     `- **Files`, and ends at the next blank line. Its paths are the backquoted words in it
     that contain a `/` or a `.` and no space.
   A title is the text after the number with a leading `:`, `-`, `–` or `—` dropped, else
   `Task N`. Read commits oldest first with one `git log --reverse` that prints the commit time
   and the full message with separators a message cannot contain; keep each step's first
   commit. Leave merge commits out (`--no-merges`). `Touched` is `git diff --name-only` from the
   newest numbered commit (or base) to HEAD, joined with `git status --porcelain`. Bound the
   whole read with `factoryProgressTimeout`.
3. In `factory_prompts.go`, add this constant and write it directly after
   `factoryImplementerFactoryStepsPrompt` in the implementer branch of the prompt builder:

   ```go
   const factoryImplementerPlanStepsPrompt = "The plan's steps: commit once for each `## Task N` section you finish, and end that commit's message with a line `Plan-step: N`. In your report, say for every task number whether it is done or left. Also write two plain sentences under the heading \"In plain words\": what changed, for someone who has not read the code, and what is left, if anything.\n"
   ```

   It is fixed text, so the prompt's prefix stays the same between steps. Update
   `factoryImplementerPromptGolden` with it. Do not change the plan or review prompts here.
4. In the worker adapter's shared completion, after `factoryDelegatedIntegration` succeeds, for
   an effect of kind `implement` only: read the worker's checkout (`Root`, else `Project`, as
   `factoryWorkerProgress` does) with `touched` false, and set `result.StepCommits`. A failed
   read is logged once and leaves it nil. It never fails the step.
5. In the controller, where an `implement` outcome sets `r.Implementation` (both the `partial`
   and the `complete` branch), set `r.StepCommits = outcome.StepCommits`.

**Tests.**

- `TestFactoryPlanStepsReadsNumbersTitlesAndFiles`: three headings, one inside a code fence,
  and a Files paragraph over two lines.
- `TestFactoryStepNumbersReadsTheTrailerAndTheOldSubject`: a trailer, two trailers, the older
  subject, and a sentence that only mentions a step.
- `TestReadFactoryStepWorkKeepsEachStepsFirstCommit`: a real repository with two commits for
  step 1, one for step 2 and one unnumbered with a changed file; `Touched` is that file and an
  uncommitted one.
- `TestImplementOutcomeKeepsStepCommitsOnTheRound`: for a complete and for a partial report.
- `TestImplementerPromptAsksForPlanSteps`, and that a reviewer's prompt does not.

**Verify.** `go test ./web/bridge/... -run 'Step|Prompt|DartContract'` passes.

## Task 2: the report accounts for the steps

**Goal.** A structured implementer report carries the plain summary and each step's state.

**Files.** `internal/acpwire/synthesize.go`, `internal/agent/report_synth.go`,
`internal/agent/report_synth_test.go`, `web/bridge/factory_synthesize.go`,
`web/bridge/factory_synthesize_test.go`.

**Steps.**

1. Add the fields in Contracts on both sides of the call.
2. In `synthesizeImplementerSchema`, add `plainSummary` (string) and `steps` (array of objects
   with required `number` integer and `state` enum `done`, `left`; no additional properties) to
   `properties` and to `required`. The schema is strict, so a missing name there fails.
3. In the implementer's rules, after the `roundNote` rule, add exactly:

   ```
   - If the turn wrote two plain sentences under "In plain words", copy them into plainSummary; otherwise leave it empty.
   - For each step in the list of plan steps, add {"number", "state"} to steps: "done" when the turn says it finished that step, "left" when it says it did not. Leave a step out when the turn does not say. Never decide it from the plan alone.
   ```
4. In `synthesizeUserPrompt`, write the plan steps as a numbered list under `Plan steps:`
   directly before the plan, and nothing when there are none.
5. Where the result is normalized: keep both fields only for an implementer whose outcome is
   complete or partial, trim `plainSummary` to 500 runes, and drop a step that is not in the
   request's list, has another state or repeats a number. A bad entry is never a reason to
   refuse a report.
6. In the bridge, fill `PlanSteps` for an `implement` effect from
   `factoryPlanSteps` of the item's plan, and copy both result fields to the report under
   the same rules. An older host that sends neither leaves them empty. Do not add them to
   `parseFactoryReport`.

**Tests.**

- `TestSynthesizeImplementerKeepsStepsAndPlainSummary`, for complete and partial.
- `TestSynthesizeDropsStepsThatAreNotInTheList`: an unknown number, a repeat, a wrong state.
- `TestSynthesizeReviewerCarriesNoSteps`.
- `TestSynthesizeUserPromptListsStepsBeyondThePlanCut`: a plan longer than the cut still lists
  its last step.
- `TestFactorySynthRequestCarriesPlanSteps` and `TestFactoryReportFromAnOlderHostHasNoSteps`.

**Verify.** `go test ./internal/agent ./internal/acpwire ./web/bridge -run 'Synth|Report'`
passes.

## Task 3: where each step stands

**Goal.** One function decides every step's state, and the progress route and the reviewer both
use it.

**Files.** `web/bridge/factory_steps.go`, `web/bridge/factory_worker_progress.go`,
`web/bridge/factory_prompts.go`, `web/bridge/factory_steps_test.go`,
`web/bridge/factory_worker_progress_test.go`.

**Steps.**

1. Write `factoryStepStates`. Commits are `live.Commits` when live is given, else the
   newest round that has `StepCommits`. The report is the newest round's `Implementation` that
   has `Steps`, or whose outcome is `complete`. Decide each step by the first rule that holds:
   1. the newest round's review is complete and none of its findings sends the item back, or
      the item is ready or merged: `done`;
   2. the report says `left`, and no commit names the step after the report's round ended:
      `left`. That end is the next round's `StartedAt`, or no time when there is none;
   3. a commit names it, or the report says `done`: `done`;
   4. live is given and this is the step being done: `doing`. That step is the one, among those
      not done, whose `Files` hold a path of `Touched` that no other step's `Files` hold, the
      lowest when several do, else the lowest not done;
   5. live is nil and the report's outcome is `complete`: `unconfirmed`;
   6. otherwise `pending`.

   A finding sends back as `factoryFindingSendsBack` decides, with `repeat` true from the second
   completed review on.
2. A step's `Seconds` is the time from the commit before it, in commit order, or from its
   round's `StartedAt` for the first, to its own commit. It is 0 when either time is missing, or
   when a round boundary lies between the two.
3. `factoryWorkerProgress`: after reading the checkout when it can, answer `TasksDone` as the
   steps `factoryStepStates` calls `done`. When there is no readable checkout, the answer is
   still `Known` if any round has `StepCommits` or a report with `Steps`, or rule 1 holds. Its
   existing reasons stay for the rest. Pass live only while an `implement` effect is in flight.
4. Write `factoryStepsReviewSection` and add it to the review branch of the prompt builder,
   directly after `factoryRepairReviewSection`. Its text, with one line for each step that is
   `left` or `unconfirmed` before this review:

   ```
   The implementer did not confirm these plan steps:
   - Task 3: Answering (it says this is left)
   - Task 4: One owner each (its report does not say)
   Look for each in the change. One that is missing or unfinished is a blocking finding that names the task; one that is there needs no mention.
   ```

**Tests**, all in `factory_steps_test.go` unless named:

- `TestStepStatesFromCommitsAndReport`: a table with one case per rule, 1 to 6.
- `TestStepLeftThenCommittedInTheNextRoundIsDone`.
- `TestStepBeingDoneFollowsTouchedFiles`, and that a file two steps name does not decide it.
- `TestStepSecondsStopAtARoundBoundary`.
- `TestProgressOutlivesTheCheckout` in `factory_worker_progress_test.go`: a retired
  implementer, with `StepCommits` in the journal.
- `TestReviewerIsAskedAboutUnconfirmedSteps`, and that a fully confirmed plan adds nothing to
  the prompt.

**Verify.** `go test ./web/bridge -run 'Step|Progress|Prompt'` passes.

## Task 4: the overview route

**Goal.** `GET /api/factory/items/{id}/overview` answers `FactoryItemOverview`.

**Files.** `web/bridge/contract/factory_overview.go`, `web/bridge/factory_overview.go`,
`web/bridge/factory_overview_test.go`, `web/bridge/http.go`, `web/bridge/factory_surfaces.go`,
`app/lib/src/client/contract.g.dart`.

**Steps.**

1. Add the wire types and regenerate the Dart contract. The app's client method comes with the
   page, not here.
2. `factoryPlanGoal`: the paragraph that starts with `**Goal.**`, `**Goal:**` or `Goal:`
   before the first `## Task`, without that label; else the first paragraph under a `Goal`
   heading; else `""`. Join its lines with spaces.
3. `Changed` is the newest round whose `Implementation` has text: `PlainSummary`, else
   `factoryFirstSentences(Summary, 2)`. It is nil when neither has text.
4. `Now`, by the first rule that holds:

   | When | Kind | Title | Detail |
   |---|---|---|---|
   | closed, merged | over | Merged | |
   | closed otherwise | over | Closed without merging | |
   | `draft` | person | Waiting for your approval | |
   | a hold | person | On hold | |
   | an open decision | person | It needs you | |
   | `stopped` | person | Paused | |
   | `ready` | ready | Ready to merge | "Reviewed once." or "Reviewed N times.", then "All N checks passed." when they did, then "N small notes were left open." when there are nits |
   | implement in flight, round caused by `review` | working | Fixing what the review found | see below |
   | … by `ci` | working | Fixing the failed checks | |
   | … by `conflict` | working | Resolving a conflict with the target branch | |
   | implement otherwise, a step is `doing` | working | Building step K of N: TITLE | |
   | implement otherwise | working | Building the change | |
   | review in flight, its round's `ocrRun` is `running` | working | Reviewing round N: the automated review is running | The reviewer starts when it is done. |
   | review otherwise | working | Reviewing round N | |
   | spawn or resume in flight | working | Starting the ROLE | |
   | publish or create_pr | working | Sending the change to its pull request | |
   | stack, restack, update or freshrun | working | Bringing the branch up to date | |
   | any other step in flight | working | Finishing the round | |
   | waits on checks or target | waiting | Waiting for its checks | |
   | … need or not_alongside | waiting | Waiting for another work item | |
   | … lane or slot | waiting | Waiting for a free worker | |
   | … disk | waiting | Waiting for disk space | |
   | … provider | waiting | Waiting for the model provider | |
   | … forge | waiting | Waiting for the code host | |
   | … host or unreachable | waiting | Waiting for its machine | |
   | anything else | waiting | Between steps | |

   For the implement rows, Detail is `Last finished step: TITLE.` for the newest step commit,
   else empty. `Since` is the decision's, the hold's or the effect's own start, and otherwise
   the queue's `since`. Merged is told as `marshalStoryEventLine` tells it. In flight is
   `factoryTimelineInFlight` of the newest effect.
5. `Rounds`: take the spans of `factoryTimeline(item, item.CreatedAt, now)`. A span belongs to
   the round its effect names when that is above 0, else to the last round that started at or
   before the span's start; one before round 1 belongs to none. Count `working` as build,
   `checks` and `prepublish` as checks, `reviewing` as review, `person` as person, and leave
   `queued` and `lost` out. An open span counts to now and gives `Phase`. `EndedAt` is the
   round's `FinishedAt`, else the next round's `StartedAt`, else the time the item closed.
   A span that runs past `EndedAt` keeps its whole length.
   `Line`, by the first rule that holds:
   - the next round's first cause is `review`: `Sent back: N faults. The first: TITLE`, with
     `1 fault: TITLE` for one, counting the findings that send back;
   - `ci`: `Its checks failed.`; `conflict`: `It conflicted with the target branch.`; any other
     cause: `Continued in round N.`;
   - its review is complete: `Passed review.`, or `Passed review with N small notes.`;
   - it is running and was caused by `review`: `Fixes what round N found.` with the round before.
6. `Workers`: each of the item's workers once, newest first. Its effects are the `implement`,
   `review` and `describe` ones whose worker has its agent ID, and `Seconds` sums their spans.
   `State` is `working` when its newest is in flight, `finished` when it has one that is not, and
   `waiting` when it has none. `Line`: `Working on step K`, `Building`, `Reviewing the change` or
   `Waiting for the automated review` while working; `Finished, sent it back`,
   `Finished, passed it` or `Finished round N` when finished; `Not started yet` when waiting.
7. The route: 404 as the item route answers. Read the live checkout, with `touched` true, only
   while an `implement` effect is in flight, and carry on without it when it cannot be read. Take
   `waiting` and `since` from the controller's `factoryWaitingOn`. Register it in `http.go`
   directly after `factoryWorkerProgressRoute`, and add it to `factoryReadSurfaces` as
   `StudioOnly` with the reason: `the Studio's Overview of one item in the daemon's words; a
   client reads the same facts from factory_get, factory_status and factory_timeline`.
   `steps`, `rounds` and `workers` are `[]` when empty, never null.

**Tests**, in `factory_overview_test.go`, with the clock pinned as `timelineRoute` does:

- `TestOverviewNow`: a table with one case per row of the table above.
- `TestOverviewGoal`: each label form, a goal over three lines, none, and one cut at a
  sentence end.
- `TestFactoryFirstSentencesKeepsPathsWhole`: `web/bridge/http.go` does not end a sentence.
- `TestOverviewRoundTimes`: two rounds with a publish, checks, a review with effect round 0 and
  a person's wait; the four sums and both ends.
- `TestOverviewRoundSentBackByChecksEndsAtTheNext`.
- `TestOverviewRoundLines`: one case per rule.
- `TestOverviewWorkers`: an implementer with two rounds is one row, a finished reviewer that
  sent back, one waiting for the automated review.
- `TestOverviewRoute`: 200 with empty lists for a draft without steps, and 404 for an unknown
  item.
- `TestOverviewRouteReadsNoCheckoutWhenNothingIsBuilding`.

**Verify.** `go test ./web/bridge -run 'Overview|EveryFactoryReadHasASurface'` and
`go test ./web/bridge/contract/...` pass.

## Final verification

- `gofmt -l internal web cmd` prints nothing and `go vet ./...` passes.
- `go test ./web/... ./internal/agent/... ./internal/acp/... ./internal/acpwire/...` passes.
- `go test -race ./web/bridge -run 'Step|Overview|Progress'` passes.
- `cd app && flutter analyze` reports nothing.

## Integration note

The Overview page is built separately on this route. An older Studio is unaffected, except that
its plan steps become right. Items finished before this change show their steps from their
review alone, without times.
