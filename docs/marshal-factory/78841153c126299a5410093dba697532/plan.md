# A factory builder works unattended in its own folder: plan

**Goal.** Every factory implementer runs in Act without Auto, so it has no System access, and installing Python packages into its
own checkout's environment no longer stops it.

**Spec.** `docs/factory-builder-own-folder/feature-spec.md` (rules B1 to B6).

**Factory key.** `factory-builder-own-folder`

**Needs.** None.

**Base commit.** `6687925b750cd4e31337179a40caf4353f2ff272` (`main`).

**Non-goals.**

- No change to what Auto means for a person's own session, and none to a reviewer's access.
- No change to `web/bridge/contract`: `implementerAuto` stays in the wire types, the MCP schema and stored items.
- No containment of a builder's shell, and no new check on ordinary shell writes outside the workspace.
- No change to `yarn add`, `go install`, `uv` or `poetry`. `pip install --target` keeps today's answer.
- `source .venv/bin/activate && pip install x` still asks: Marshal does not follow an activated environment.

**Assumptions verified at the base commit.**

- `applyExecutionMode` (`internal/tools/policy/evaluation.go`) allows a confirm in Act without Auto unless it needs System or
  comes from an explicit confirm rule.
- `classifyPip` (`internal/tools/policy/shell_classify.go`) gives every `install` without `--target` the effect
  `ShellEnvironment`, and `evaluateShellInput` asks for System on that effect.
- `AnalyzeShell` (`internal/tools/policy/shell_parse.go`) calls `resolveShellScopes`, then `classifyShellOperations`, then
  `markOperandWrites`.
- An operation's `Directories[0]`, when present, is the folder an earlier `cd` in the command left behind.
- Implementer Auto is set in two places: `SpawnFactoryWorker` (`web/bridge/factory_workers.go`), and `factorySessionPolicy`
  through `factoryOnSeatPolicy` (`web/bridge/factory_ownership.go`).
- A trial of Task 1's rule on 897 real builder commands went from 7 questions to 0, and the existing tests of
  `internal/tools/policy` and `internal/extagent` passed.

## Contracts

New, in `internal/tools/policy/shell_classify.go`:

```go
// pythonRunsPip reports whether op runs pip as a Python module: an executable
// whose last path segment starts with "python", followed directly by "-m" and
// "pip". Any other form, including one with interpreter flags first, is false.
func pythonRunsPip(op *ShellOperation) bool

// pipSubcommand is the subcommand of a pip operation, run directly or through
// Python: the first operand, or for `python -m pip` the first word after "pip"
// that does not start with "-". It is "" when there is none.
func pipSubcommand(op *ShellOperation) string
```

New, in `internal/tools/policy/shell_scope.go`:

```go
// settleLocalInstalls turns the environment effect of every operation
// installsIntoOwnEnvironment accepts into a workspace write, and records
// ReasonLocalInstall. It runs after classification, whose effect it corrects,
// because only the analyzer knows where the environment is.
func (a *shellAnalyzer) settleLocalInstalls()

// installsIntoOwnEnvironment reports whether op is a `pip install` run by the
// program of an environment whose folder is inside the workspace or a scratch
// root. It is false for anything it cannot place.
func (a *shellAnalyzer) installsIntoOwnEnvironment(op *ShellOperation) bool
```

Changed, in `web/bridge`:

```go
// factorySessionPolicy is the starting policy of a factory worker's session, as
// session/new, session/load and session/resume take it. A reviewer runs in Ask
// with the build-and-test grant. An implementer runs in Act without Auto, on
// any route, and carries no verify key: Act already allows its work in the
// checkout, and Auto would add System access to the whole computer.
func factorySessionPolicy(role string) *sessionPolicy // factory_ownership.go

func factoryRouteOnlyApproval(i FactoryItem, c FactoryCommand, now time.Time) (FactoryApproval, bool, error)        // factory_routing.go
func factoryAppendRouteOnlyApproval(i *FactoryItem, c FactoryCommand, routeOnly bool, now time.Time) (bool, error) // factory_routing.go
func (a *factoryAPI) changeFactoryRoutes(ctx context.Context, req contract.FactoryRouteChangeRequest) (contract.FactoryRouteChangeResult, error) // factory_routes.go
```

Removed from `web/bridge`: `factoryOnSeatPolicy`; the type `factoryRouteAuto` with its constants `factoryRouteAutoKept`,
`factoryRouteAutoRestored`, `factoryRouteAutoMoved` and `factoryRouteAutoStated`; `factoryRouteAutoOf`;
`factoryRouteImplementerAuto`; and the field `auto` of `factoryRouteSelection`.

## Task 1: Installing into the workspace's own environment is a workspace write

**Goal.** `pip install` into an environment in the workspace runs in Act without a question, and `python -m pip` is judged as
`pip` (B3, B4, B5).

**Files.** `internal/tools/policy/shell_classify.go`, `internal/tools/policy/shell_scope.go`,
`internal/tools/policy/shell_parse.go`, `internal/tools/policy/shell_classify_test.go`,
`internal/tools/policy/execution_mode_test.go`.

**Steps.**

1. Add `pythonRunsPip` and `pipSubcommand` as declared.
2. In `classifyShellOperation`, directly after `base` is set and before the switch, set `base = "pip"` when `pythonRunsPip(op)` is
   true and the subcommand is one `classifyPip` gives an effect: `install` or `cache`. For any other subcommand leave `base` alone,
   so `python3 -m pip --version` stays as it is.
3. In `classifyPip`, switch on `pipSubcommand(op)` instead of `firstOperand(op)`.
4. Add `installsIntoOwnEnvironment`. The checks run in this order, and each failure answers false:
   - The operation is not a redirect, its executable is known, it has `ShellEnvironment`, and `pipSubcommand` is `install`.
   - The executable's last path segment is `pip` or `pip3`, or `pythonRunsPip` is true.
   - It has none of the flags `--user`, `--prefix`, `--root`, `--python`, `--target` and `-t`. `ShellFlag.Name` holds the name without
     its value.
   - The executable's value contains `/` and does not start with `~`. The analyzer does not expand `~` in an executable, so joining
     it to the folder would wrongly place `~/envs/a/bin/pip` inside the workspace.
   - A relative path is joined to `op.Directories[0]` when there is one, else to `a.cwd`.
   - The program's folder is named `bin`. The environment is that folder's parent. Do not resolve the program itself:
     an environment's `python` is a link to the computer's Python, and following it would always leave the workspace.
   - `classifyShellPath(environment, a.in)` answers `ShellScopeWorkspace` or `ShellScopeScratch`. It follows links, so an
     environment that is a link to somewhere else is refused, and it places one that does not exist yet by its path.
5. Add `settleLocalInstalls`: for each accepted operation clear `ShellEnvironment`, set `ShellWrite`, and append a reason with
   `ReasonLocalInstall`, the operation's ID and the message `installs into an environment in the workspace`.
6. In `AnalyzeShell`, call `a.settleLocalInstalls()` between `classifyShellOperations(a.ops)` and `markOperandWrites(a.ops)`. Before
   classification there is no effect to correct.

**Tests.** In `shell_classify_test.go`, with a workspace from `t.TempDir()`, a home folder outside it and no scratch roots:

- `TestAnInstallIntoTheWorkspacesEnvironmentIsAWrite`: `.venv/bin/pip install x`, `.venv/bin/pip -q install x`,
  `.venv/bin/pip3 install -r r.txt`, `.venv/bin/python -m pip install x`, `cd sub && .venv/bin/pip install x`, the absolute path of the
  same environment, and `python3 -m venv .venv && .venv/bin/pip install x`. No operation has `ShellEnvironment`, and `.venv` does
  not exist.
- `TestAnInstallAnywhereElseIsAnEnvironmentChange`: `pip install x`, `/usr/bin/pip install x`, `~/envs/a/bin/pip install x`,
  `../other/.venv/bin/pip install x`, `cd .. && .venv/bin/pip install x`, `.venv/bin/pip install --user x`,
  `.venv/bin/pip install --prefix=/usr x`, `python3 -m pip install x` and `.venv/bin/pip install x && pip install y`. At least one
  operation of each has `ShellEnvironment`.
- `TestALinkedEnvironmentOutsideIsAnEnvironmentChange`: `.venv` is a link to a second temporary folder.
- `TestPipThroughPythonKeepsOtherSubcommands`: `python3 -m pip --version` has the same effects as before, `ShellUnknown`.

In `execution_mode_test.go`, evaluated through `EvaluateInput`:

- `TestActInstallsIntoItsOwnEnvironmentWithoutAsking`: Act without Auto or System allows
  `.venv/bin/pip install -q numpy 2>&1 | tail -2; .venv/bin/python -m pytest -q`.
- `TestActAsksBeforeAnInstallOutside`: the same state answers confirm with `Required.System` for `pip install x`.
- `TestAskStillRefusesALocalInstall`: Ask without the verify grant denies `.venv/bin/pip install x`.

**Verify.** `go test ./internal/tools/policy ./internal/extagent` passes.

**Commit.** `factory-builder-own-folder: task 1 — an install into the workspace's environment is a write`, with the trailer
`Plan-step: 1`.

## Task 2: Every implementer starts in Act without Auto

**Goal.** No start, resume or restore of an implementer sends Auto (B1).

**Files.** `web/bridge/factory_workers.go`, `web/bridge/factory_ownership.go`, `web/bridge/factory_pool_agent_test.go`,
`web/bridge/factory_worker_routing_test.go`.

**Steps.**

1. In `SpawnFactoryWorker`, set `auto := false` where it reads `conf.ImplementerAuto`, and remove `auto = true` from the branch for a
   pool that chose an agent. That branch still sets `routing`. Rewrite the branch's comment so that it no longer says that the
   agent runs with Auto. Remove the reviewer's `auto = false`, which now repeats the value.
2. Change `factorySessionPolicy` to the declared signature. The implementer's policy is mode `act` with Auto false.
3. Delete `factoryOnSeatPolicy`. `factoryRestorePolicy` returns `factorySessionPolicy(a.FactoryRole)` and no longer looks up the seat.
   It keeps its checks that the item can be read and has an approval.
4. In `ResumeFactoryWorkerFresh`, build the policy with `factorySessionPolicy(previous.Role)`. Keep `seat, onSeat`: the route still
   needs them. Correct the comment there that says that the implementer runs with Auto on.

**Tests.**

- In `factory_pool_agent_test.go`, the test that starts a pool's agent and `TestAFreshResumeKeepsThePoolsAgent` now expect
  `policy["auto"]` to be false.
- Replace `TestAPinnedAgentKeepsTheItemsAuto` with `TestAnImplementerNeverStartsWithAuto`: with `ImplementerAuto` true, a pinned
  agent and a Marshal model both start with mode `act` and Auto false.
- In `factory_worker_routing_test.go`, the test around `factoryRestorePolicy` expects Auto off for the seated worker as well, and
  also when the item's `ImplementerAuto` is true.

**Verify.** `go test ./web/bridge -run 'Factory|Agent|Pool|Restore'` passes.

**Commit.** `factory-builder-own-folder: task 2 — implementers start without Auto`, with the trailer `Plan-step: 2`.

## Task 3: A route change no longer decides Auto

**Goal.** The code #890 added to turn Auto on is gone, and items it already changed keep their reviews (B1, B2).

**Files.** `web/bridge/factory_routing.go`, `web/bridge/factory_routes.go`, `web/bridge/factory_http.go`,
`web/bridge/mcp_factory_tools.go`, `web/bridge/factory_controller.go`, `web/bridge/factory_escalation.go`, and the tests
`web/bridge/factory_agent_route_test.go`, `web/bridge/factory_routes_test.go`, `web/bridge/factory_people_test.go`,
`web/bridge/factory_ci_repair_controller_test.go`.

**Steps.**

1. Remove the names Contracts lists as removed, and give the three functions their declared signatures. Update every caller: the
   retry in `factory_controller.go`, both calls in `factory_escalation.go`, `factoryApplySetRoute`, the HTTP handler, the MCP tool
   and the tests.
2. In `factoryRouteApproval`, remove the assignment of `candidate.ImplementerAuto` and the comparison of `ImplementerAuto`. A route
   change then carries the last approval's value unchanged.
3. In `factoryApprovalRouteOnlyStep`, replace the condition on agent routes with an unconditional
   `a.ImplementerAuto, b.ImplementerAuto = false, false`. Say why in the comment: the field decides nothing, and items approved
   between #890 and this change hold route-only revisions that differ in it. Without this line those items lose their reviews.
4. In `factoryRouteChangeMessage`, remove the two sentences about running unattended.

**Tests.** In `factory_agent_route_test.go`:

- Remove the tests #890 added: `TestAPersonsSwitchToAnAgentRunsUnattended`, `TestStatingTheAgentAgainRunsUnattended`,
  `TestAClientsSwitchToAnAgentKeepsAuto`, `TestLeavingAnAgentRestoresTheItemsAuto`,
  `TestARetryThatRestatesTheAgentKeepsAuto`, `TestTheFactorysOwnMovesKeepAuto` and `TestAutoAloneIsNotARouteChange`. Keep the
  helpers the new tests use.
- `TestASwitchToAnAgentLeavesTheItemsAutoAlone`: a person's `set_route` to an agent appends one approval with the same
  `ImplementerAuto`, for false and for true.
- `TestARevisionThatOnlyMovedAutoKeepsItsReviews`: two approvals that name the same agent, the second marked route-only and with
  `ImplementerAuto` true, are alike to `factoryRevisionsAlike`.

**Verify.** `go test ./web/bridge -run 'Route|Agent|Revision|Escalat|DirectCI|People'` passes, and
`git grep -n 'factoryRouteAuto\|factoryOnSeatPolicy' -- web/bridge` finds nothing.

**Commit.** `factory-builder-own-folder: task 3 — a route change no longer decides Auto`, with the trailer `Plan-step: 3`.

## Task 4: Say it as it is

**Goal.** The Order page and the documents describe the new rule.

**Files.** `app/lib/src/ui/settings/order_add_sheet.dart`, `app/test/ui/settings/order_add_sheet_test.dart`,
`docs/provider-lists/feature-spec.md`, `docs/external-agents/README.md`.

**Steps.**

1. In `order_add_sheet.dart`, replace `Runs commands without asking you.` with
   `Works in its own copy of the project, and asks before it works outside.` Update the test that finds the old text.
2. In `docs/provider-lists/feature-spec.md`, replace rule L11 with: **L11 It works in its own copy.** An implementer on an agent runs
   in Act without Auto, as every implementer does. Work in its checkout needs no answer, and work outside it asks a person. In S4,
   quote the new sentence.
3. In `docs/external-agents/README.md`, in the section on factory workers: replace the sentence about waiting unless the item has
   Auto on, and the sentences about a person's change turning Auto on, with the rule from step 2. In the paragraph about a host's
   pool, remove the sentence that says that an agent route runs with Auto on. Say once that this is a check of commands and not a
   sandbox.

**Tests.** The changed expectation in `order_add_sheet_test.dart`.

**Verify.** From `app/`: `flutter test test/ui/settings/order_add_sheet_test.dart test/design_rules_test.dart` passes and
`flutter analyze` is clean.

**Commit.** `factory-builder-own-folder: task 4 — say what a builder may do`, with the trailer `Plan-step: 4`.

## Final verification

- `gofmt -l internal web` prints nothing, and `go vet ./...` is clean.
- `go test ./internal/tools/policy ./internal/extagent ./internal/agent/... ./web/...` passes.
- From `app/`: `flutter analyze` is clean, and `flutter test test/ui/settings test/overflow_test.dart` passes.

## Integration note

Builders already running keep the access they have until their session is started or loaded again. The five open
mirage-standalone items hold a revision that turned Auto on. After this ships their next builder starts without it, and their reviews
still stand.
