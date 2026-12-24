# The factory's reviewer on an external agent: implementation plan

**Goal.** A work item can be reviewed by an external agent, such as Claude Code, on its first review,
its later ones, or both, with the same guarantees as any factory review.

**Spec.** `docs/external-agent-reviewer/feature-spec.md` (V1 to V8).

**Base.** The branch of "The factory's implementer can run on an external agent" (item
`84331b545a134d4873c8a9cc6eb7917a`), which this item needs. Names marked † come from it, in
`web/bridge/factory_agent_route.go`, `web/bridge/externalagents.go` or `web/bridge/fleet.go`. Everything else was read at
`8a62e1bfa` on `main`.

**Non-goals.** No Studio picker. No project default. No change to a review that runs on a model.

**Assumptions.**

- An external agent's requests are judged through `policy.Authorizer`, which reads the session's
  verify grant, so `verifyShellAdmits` already applies to them. No test holds that yet; Task 1 adds it.
- After a repair the parked reviewer stands on an older head, so the next review already starts a new
  worker (`factoryReviewerStandsAt`). V8 covers a reviewer reused on the same head.
- `session/ocr_review` is a call to the session's host, not to its agent.
- `resolveSynthesizeRoute` (`internal/acp/synthesize.go`) already falls back to the host's
  implementer slot and then its default model when a request names no routing.

## Contracts

### The reviewer's route (`web/bridge/factory_agent_route.go`)

`factoryValidateAgentRoute`† loses its refusal of a role other than implementer. It gains, for the
roles `reviewer` and `follow-up reviewer`, a refusal of an entry whose `AskMode` is empty:
`<title> has no mode for asking first, so it cannot review`.

```go
// factoryReportRoute is the routing a worker's report is structured on (V7):
// the first of the implementer's, the reviewer's and the follow-up reviewer's
// routes that names a Marshal model, with that worker's role named. It is nil
// when none does, which leaves the host's own slots to answer.
func factoryReportRoute(conf FactoryConfig) json.RawMessage
```

### The worker's record (`web/bridge/contract/factory.go`)

`FactoryWorker` gains, last:

```go
	// Agent is the external agent this worker's session runs on, with the
	// choices it started with, as its route is labelled: "claude (opus)". It
	// is "" for Marshal's own agent, and omitted then, so an older record
	// keeps its bytes.
	Agent string `json:"agent,omitempty"`
```

### The prompt (`web/bridge/factory_prompts.go`)

```go
// factoryExternalReviewerChecksPrompt takes factoryReviewerVerifyPrompt's
// place for a reviewer on an external agent, which has none of Marshal's tools.
const factoryExternalReviewerChecksPrompt = "You may run commands to check a claim, but you cannot change the code. " +
	"Tests, builds and scripts that write only outside the checkout run without asking anyone. Edits, and commands that write into the checkout, are refused: do not retry one, and do not ask to change your mode. " +
	"The required checks run the full suites on this head separately, so run targeted checks — one test, a small reproduction, one package's build — rather than the whole suite. " +
	"For a visible change, scripts/ui-shots.sh renders the affected screens; open the pictures it prints with your own file reader. " +
	"Editing the code under review would make your report describe something that is not the pull request.\n"

// factoryReviewerVisualPromptFor is factoryReviewerVisualPrompt, naming the
// reader's own picture tool: image.view on Marshal's agent, and the agent's
// own file reader on an external one, which is told nothing of children.
func factoryReviewerVisualPromptFor(external bool) string
```

## Task 1 — The grant holds for an external agent

**Goal.** Tests prove that an external reviewer can run checks and cannot edit.

**Files.** `internal/extagent/permit_test.go`, `internal/extagent/engine_test.go`,
`internal/extagent/permit.go` (only if a test fails).

**Steps.** Write the tests first, on a session in Ask with `Verify` granted, in the style of
`TestAskRefusesACommandThatIsNotARead`. If one fails, make `permits` pass what the authorizer needs to
judge the call. Never widen the policy itself.

**Tests.**

- `TestVerifyAllowsATest`: `go test ./internal/db/` is answered `allow_once` with no approval shown.
- `TestVerifyRefusesAnEdit`: an `edit` request inside the workspace is rejected.
- `TestVerifyRefusesACommandThatWritesTheCheckout`: `rm internal/db/db.go` is rejected.
- `TestVerifyRefusesAModeSwitch`
- `TestAskWithoutVerifyStillRefusesATest`
- `TestAReviewTurnKeepsItsAskMode`: the engine sets the agent's ask mode before the prompt when the
  session holds the grant.

**Verify.** `go test ./internal/extagent/ -run 'Verify|Ask|ReviewTurn'`

**Commit.** `External agent reviewer: Task 1 — the grant holds for an external agent`

## Task 2 — A reviewer route can name an agent

**Goal.** Either reviewer route accepts an external agent that can review, and reports are structured
whichever routes name one.

**Files.** `web/bridge/factory_agent_route.go`, `web/bridge/factory_agent_route_test.go`,
`web/bridge/factory_routing.go`, `web/bridge/factory_synthesize.go`,
`web/bridge/factory_signals.go`, `web/bridge/mcp_factory_tools.go`.

**Steps.**

1. Change `factoryValidateAgentRoute`† as the contract says. Replace the implementer item's test that
   a reviewer route may not name an agent with the tests below.
2. In `factoryValidateRoutes`, send a reviewer or follow-up reviewer route that names an agent there
   too. After the loop, when no pool is selected and `factoryReportRoute(c)` is nil, refuse a host
   whose `Models.Default` is empty, under `config.reviewerRouting`:
   `a Marshal model is needed to structure the reports; set a default model`.
3. Write `factoryReportRoute`. `factorySynthRequest` uses it for `req.Routing`, in place of the
   implementer item's choice between two routes. An implementer route that names a model is still
   first, so an item with models only sends what it sent before.
4. `factoryEffectModel` answers a reviewer route's label when it names an agent, as it does for the
   implementer.
5. In `mcp_factory_tools.go`, give the draft configuration's two reviewer routes the implementer
   route's schema, and say in the `set_route` action's two reviewer descriptions that an external
   agent may be named. `set_routes` stays on models.

**Tests.**

- `TestAReviewerRouteMayNameAnAgent` and `TestAFollowUpRouteMayNameAnAgent`, each with a model on the
  other.
- `TestAnAgentThatCannotAskFirstMayNotReview`, and the same agent accepted as the implementer.
- `TestReportRouteOrder`: each route alone, all three, and none.
- `TestAllAgentRoutesNeedADefaultModel`: refused without one and accepted with one.
- `TestSetRouteMovesAReviewerToAnAgent`: the event names both routes.

**Verify.** `go test ./web/bridge/ -run 'Agent|Route|Routing|Synth|Signal'`

**Commit.** `External agent reviewer: Task 2 — a reviewer route can name an agent`

## Task 3 — The review runs on it

**Goal.** A review starts, resumes and recovers on the agent its route names, and never on another.

**Files.** `web/bridge/contract/factory.go`, `app/lib/src/client/contract.g.dart` (generated),
`web/bridge/factory_agent_route.go`, `web/bridge/factory_workers.go`, `web/bridge/factory_ownership.go`,
`web/bridge/factory_controller.go`, `web/bridge/factory_prompts.go`,
`web/bridge/factory_agent_worker_test.go`.

**Steps.**

1. Add `FactoryWorker.Agent`. The type has its own marshalling, which keeps older records' bytes: carry
   the field through it the same way. Regenerate the Dart contract with
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
2. In `spawnFactoryWorkerFrom` and `ResumeFactoryWorkerFresh`, let the helper that prepares an external
   implementer† serve either role. For a reviewer it reads the route `factoryReviewerRouteFor` chose.
   Mode `ask`, Auto off, the verify grant and the OCR binding are sent as for any reviewer. No
   subagent snapshot and no `routing` are.
3. Set `FactoryWorker.Agent` from the route's label in both functions, for both roles. In
   `ResumeFactoryWorkerFresh`, set the agent record's `ExternalAgent` and title for a reviewer too.
4. V8, in the controller's `if kind == "review"` block: after the case for a changed route and before
   the plain `case w.Parked`, add a case for a parked reviewer whose `Agent` differs from the label of
   the route `factoryReviewerRouteFor(i, <latest revision>, 0, <latest config>)` names ("" for a
   model). It answers `"spawn", "reviewer", 0`.
5. In `buildFactoryPromptWithCheckout`'s review branch, choose by that same route: an external
   reviewer gets `factoryExternalReviewerChecksPrompt`, `factoryReviewerVisualPromptFor(true)` and no
   delegation section. A model's prompt stays byte for byte what it was.

**Tests.**

- `TestAFactoryReviewerStartsOnItsAgent`: `session/new` carries the agent, its options, the project, Ask
  and the verify grant; it carries no routing and no subagent settings.
- `TestAnExternalReviewerKeepsItsAutomatedReviewBinding`: `ocrWorker` is sent at the start and on a
  fresh resume.
- `TestAFollowUpReviewStartsOnItsOwnRoute`: first review on an agent and the next on a model, and the
  reverse.
- `TestAParkedReviewerOnAnotherAgentIsReplaced`, and
  `TestAParkedReviewerOnTheSameAgentIsResumed`.
- `TestAWorkerRecordWithoutAnAgentKeepsItsBytes`
- `TestAnExternalReviewersPrompt`: holds the new checks text, and does not hold `image.view`,
  `agent.run` or "verify grant".
- `TestAModelReviewersPromptIsUnchanged`: compared with a stored copy of the text.
- `TestAnExternalReviewThatChangedFilesIsReset`: the changed path is named in the summary.

**Verify.** `go test ./web/bridge/ -run 'Review|AgentWorker|WorkerRecord'` and
`go test ./web/bridge/contract/...`

**Commit.** `External agent reviewer: Task 3 — the review runs on it`

## Task 4 — The Studio names it, and the documents say so

**Goal.** The Studio names the agent that reviewed, and a person can find out how to choose one.

**Files.** `app/lib/src/model/work_item_model.dart`, `app/test/model/work_item_model_test.dart`,
`docs/external-agents/README.md`, `docs/external-agents/design.md`,
`docs/external-agent-reviewer/feature-spec.md` and this plan (commit both).

**Steps.**

1. `workerModelOf` answers the reviewer route's label when it names an agent, as it does for the
   implementer. Where the caller holds the worker's own record and its `agent` is not empty, show that
   instead: a later review may have run on another route.
2. In the README's "Building with one in the factory", add the reviewer: its two routes, what it may
   and may not do, and that the person's own allow rules for an agent act without asking, which is why
   the checkout is checked afterwards.
3. In the design's "Plan 4 — Factory workers", say the reviewer is built.

**Tests.**

- `a reviewer on an agent is named by it`
- `each review names the agent it ran on`: two reviewer workers, one with an agent and one without.

**Verify.** `cd app && flutter analyze`, the tests in `test/model`, and `git diff --check`

**Commit.** `External agent reviewer: Task 4 — the Studio names it, and the documents say so`

## Final verification

Independent, so they can run at the same time:

- `go vet ./...` and `gofmt -l .` (prints nothing)
- `scripts/test.sh`
- `go test ./web/...`
- `cd app && flutter analyze`, then the app's whole test suite

A real review on Claude Code needs a signed-in person. Leave it for a person: approve a small item
with `reviewerRouting` `{"agent": "claude", "options": {"model": "opus"}}`, and check that it ran a test,
that its edits were refused, and that its findings reached the pull request.

**Integration note.** This item is built on the implementer item and must merge after it. The Overview
item also edits `factory_prompts.go`, `factory_synthesize.go`, `factory_workers.go` and
`contract/factory.go`; regenerate `contract.g.dart` after a merge rather than merging it by hand.

## Notes from the build

**The manager tool list grew by 229 tokens.** Task 2's `set_route` descriptions for
`reviewerRouting` and `followUpReviewerRouting` now say an external agent may be named there, as
`implementerRouting`'s already did, which grows `factory_act`'s entry and its two arguments in the
manager tool list. The list measured 12423 tokens (49691 bytes), 229 past the 12194-token budget,
so `managerToolListTokens` in `web/bridge/factory_surfaces_test.go` is raised to 13666 (ten percent
over 12423, rounded up), with that growth recorded at the budget itself.
