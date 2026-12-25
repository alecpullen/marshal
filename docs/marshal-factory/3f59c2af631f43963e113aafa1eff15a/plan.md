# A thread can make its plans card in a project with no factory settings — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md)
**Base commit:** `12a0b3c0f`. Find each anchor by name.

## Goal

`thread_ready` makes the card when only settings with one possible answer are missing, and
otherwise names everything missing, with what to do about it, in one refusal.

## Non-goals

No app change, no `web/bridge/contract` change, no new defaults for models or checks.

## Assumptions

- `threadReadyMake` (`web/bridge/thread_ready.go`) checks the documents and keys, then
  the shape (`factoryCheckSubmissionShape`), then the capability, then resolves each plan:
  `factoryToolProposal`, `factoryToolCheckEdges`, `s.factory.PrepareDraft` and
  `factoryChecksSettled`. Each step's problems are answered before the next step runs, and
  `PrepareDraft` stops at its first refusal.
- `factoryToolCheckEdges` (`mcp_factory_tools.go`) replaces every edge error with
  `errFactoryToolInput`, on purpose: an outside client must not learn which items exist.
  A plan's edge that names a bare key reaches it as an unknown item id.
- `factorySubmissionKeyTarget` answers the key of a `key:` edge, and
  `factorySubmissionKeyPrefix` is the prefix.
- `factoryDefaultsRequired` (`factory_defaults_view.go`) appends
  `; name one in config.<name>` to every reason, `workspace` included, although native can
  only be set with `config.native`.
- The preflight in `factory_http.go` (~1290) refuses a missing workspace, and one that
  `ParseWSRef` or `ResolveWorkspace` refuses, with `factoryConfigRefusal`.
- `internal/tools/mcp/manager.go` declares
  `ErrMarshalStudioUnknown = errors.New("marshal studio: unknown tool")` and wraps an
  answer whose code is `unsupported` with it.
- `web/` is standard library only.

## Contracts

In `web/bridge/thread_ready.go`:

```go
// threadReadyEdges answers a plan's edges with each bare name that is the key of a plan
// on the card written as a "key:" edge. An edge that already has the prefix, and a name
// that is no key of the card, are returned as they are. keys holds the card's keys.
func threadReadyEdges(edges []string, keys map[string]int) []string

// threadReadyEdgeProblems answers one sentence for each edge that is neither a key of
// the card nor an item of the plan's own project: `needs "x", which is not a plan on this
// card or a work item of this project`. An item of another project gets the same words, so
// the answer does not say whether it exists.
func (s *Server) threadReadyEdgeProblems(kind string, edges []string, keys map[string]int, projectID string) []string

// threadReadyFillConfig fills the settings of c that have one answer: the repository when
// repoIDs holds exactly one, the branch from that repository's default, and native when
// neither native nor a workspace is stated. It changes nothing that is stated.
func (s *Server) threadReadyFillConfig(c FactoryConfig, repoIDs []string) FactoryConfig
```

In `web/bridge/factory_http.go`:

```go
// factoryNativeWorkspaceReason answers a workspace named "native", which is the word for
// running without one and never a workspace.
const factoryNativeWorkspaceReason = "native is not a workspace: set config.native to true and leave config.workspace out"
```

In `internal/tools/mcp/manager.go`:

```go
	// ErrMarshalStudioRefused marks a call the Studio understood and refused: a setting or
	// an operation it does not support. The tool exists.
	ErrMarshalStudioRefused = errors.New("marshal studio: refused")
```

## Task 1: Say what is wrong

**Goal:** R3 and R5.

**Files:** `web/bridge/factory_http.go`, `web/bridge/factory_defaults_view.go`,
`web/bridge/factory_defaults_http_test.go`, `web/bridge/mcp_factory_tools_test.go`,
`internal/tools/mcp/manager.go` and its test

**Steps**

1. In the preflight, before `ParseWSRef`, refuse `Workspace == "native"` (any case,
   trimmed) with `factoryNativeWorkspaceReason` on `config.workspace`.
2. Change the reason for neither being stated, in `factory_http.go` and
   `factoryDefaultsRequired`, to `set config.native to true, or name a published
   workspace in config.workspace`. In `factoryDefaultsRequired` add this one without the
   `; name one in config.workspace` ending. Update the assertion in
   `factory_defaults_http_test.go` that reads the old words.
3. In `manager.go`, wrap an `unsupported` answer with `ErrMarshalStudioRefused` instead of
   `ErrMarshalStudioUnknown`. Keep `ErrMarshalStudioUnknown` for a tool the server does
   not have. Check each use of the old value with `git grep`; a caller that treats it as
   "refresh the tool list" must not do so for a refusal.

**Tests**

- `TestFactoryNativeIsNotAWorkspace`: a dry run with `workspace: "native"` answers
  `unsupported`, the field `config.workspace` and the new reason.
- `TestFactoryDefaultsRequiredNamesNative`: with no settings, the workspace entry names
  `config.native` and does not say `name one in config.workspace`.
- In `internal/tools/mcp`: `TestStudioRefusalIsNotAnUnknownTool`, where an `unsupported`
  answer keeps its message, matches `ErrMarshalStudioRefused`, does not match
  `ErrMarshalStudioUnknown` and does not contain `unknown tool`.

**Verify:** `go test ./web/bridge -run 'Native|DefaultsRequired|FactoryDefaults' && go test ./internal/tools/mcp`

**Commit:** `factory: say how to run without a workspace`, with `Plan-step: 1`

## Task 2: Accept a plan's key as it is written

**Goal:** R2, and R3 for edges.

**Files:** `web/bridge/thread_ready.go`, `web/bridge/thread_ready_test.go`

**Steps**

1. After the documents and keys are checked, rewrite each plan's `Needs` and
   `NotAlongside` with `threadReadyEdges`. Do this before the check that a needed plan is
   of the same project, and use the rewritten edges everywhere after it, the stored
   arguments included, so a press reads the same edges the check did. A bare name that is
   both a key and an item id is the key.
2. Collect `threadReadyEdgeProblems` for each plan before `factoryToolCheckEdges`, as
   `Plan "<key>" <sentence>.` Leave `factoryToolCheckEdges` as it is.
3. In `threadReadyToolDefinitions`, describe the fields. `key`: `A short name for this
   plan: a-z, 0-9 and -`. `needs`: `Keys of plans on this card, listed earlier, or work
   item ids, that must finish first`. `notAlongside`: `Keys of plans on this card, or work
   item ids, that must not run at the same time`.

**Tests**

- `TestThreadReadyTakesABareKey`: two plans, where the second needs `one` and names it in
  `notAlongside`; the card is made and holds `key:one` in both.
- `TestThreadReadyNamesAnUnknownEdge`: a need on `nothing` is refused, and the failure
  holds the plan's key and `"nothing"`.
- `TestThreadReadyHidesAnotherProjectsItem`: a need on an item of a project the thread
  does not have gets the same sentence as an unknown one.
- `TestThreadReadyRefusals`, "forward key need", also with a bare key.

**Verify:** `go test ./web/bridge -run ThreadReady`

**Commit:** `threads: take a plan's key with or without the prefix`, with `Plan-step: 2`

## Task 3: Fill what has one answer, and list the rest together

**Goal:** R1 and R4.

**Files:** `web/bridge/thread_ready.go`, `web/bridge/thread_ready_test.go`

**Steps**

1. Decode each plan's config, fill it with `threadReadyFillConfig`, and store the filled
   config in the arguments the card keeps, so the press uses it. The repositories are the
   ones registered for the plan's project; match by the project's own repository as
   `factory_defaults` and `factory_projects` do, never by taking the only repository on
   the host. Keep refusing `projectRoot` and unknown fields as `decodeFactoryToolConfig`
   does.
2. Before `PrepareDraft`, lay the project's defaults under the filled config as the
   factory does, and list every setting still missing: implementer (route or pool),
   reviewer route, target branch and expected checks. Reuse `factoryDefaultsRequired`'s
   rules through one shared helper, so the two lists cannot differ.
3. Answer them in one problem for each plan: `Plan "<key>" still needs: an implementer
   model (config.implementerRouting), a reviewer model (config.reviewerRouting), the
   expected checks (config.expectedChecks).` When any plan lacks a model or checks, add
   one last line: `Ask the person which to use. They can also set them for the project
   in Settings › Projects.` Check the settings page's real name in `app/lib/src/ui` and
   use it.
4. Run `PrepareDraft` only for a plan with nothing missing, so its refusal is about
   something else.

**Tests**

- `TestThreadReadyFillsTheOnlyRepository`: a config with only routes and
  `noRequiredCIAcknowledged` makes a card whose config has the project's repository, its
  default branch and `native: true`.
- `TestThreadReadyKeepsAStatedWorkspace`: a stated workspace is not replaced by native.
- `TestThreadReadyDoesNotGuessBetweenRepositories`: with two repositories for the project
  and none stated, the refusal names `config.repoId`.
- `TestThreadReadyListsEverythingMissing`: with no config and no project defaults, one
  refusal names the implementer model, the reviewer model and the checks for both plans,
  and the settings line once.
- `TestThreadReadyUsesProjectDefaults`: with an implementer pool, a reviewer route and
  checks in the project's defaults and no config on the plan, the card is made.
- `TestThreadReadyPressUsesTheFilledConfig`, beside the press tests: pressing that card
  creates the draft with the same settings.

**Verify:** `go test ./web/bridge -run 'ThreadReady|FactoryDefaults'`

**Commit:** `threads: fill the settings that have one answer and list the rest`, with `Plan-step: 3`

## Task 4: Tell the thread what to do

**Goal:** R6.

**Files:** `internal/app/planning.go` and its test, `internal/agentskill/` (the guide
that covers plan settings) and its test

**Steps**

1. In `planningRoleText`, in the paragraph about `thread_ready`, add: `Leave config out
   unless the person chose something: the card uses the project's settings. When it is
   refused because models or checks are missing, ask the person that one question with
   question.ask, then call it again. Never end with a refused card and no question.`
2. In the same paragraph, say that a dry run needs the settings the card would fill in:
   `config.repoId` from `factory_defaults`, and `config.native` true.
3. Where the marshal-factory guides describe `config`, say that native is
   `config.native: true` and never a workspace name. Follow the package's rule for keeping
   installed copies current.

**Tests**

- The planning prompt test asserts the three sentences of step 1.
- The guide's existing content test covers the changed file.

**Verify:** `go test ./internal/app/... ./internal/agentskill/...`

**Commit:** `threads: ask for missing settings instead of stopping`, with `Plan-step: 4`

## Final verification

```bash
gofmt -l web internal
go vet ./...
go test ./web/... ./internal/app/... ./internal/tools/mcp/... ./internal/agentskill/... ./internal/launch/...
```

## Integration note

A thread that already failed this way can call `thread_ready` again once this is live;
its documents are kept.
