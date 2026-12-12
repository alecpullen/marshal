# Factory manager 2: Act — served actions, `factory_act`, `operate`, and worded confirmations

Factory: `key: factory-manager-2`, `needs: [factory-manager-1, factory-authoring-1]`, `notAlongside: []`.
The factory authoring 1 item on strix is `0c7f2846552a73172e6a3ae77bead025`.

Serve on each item's status the command kinds it admits now. Run the run
controls among them through one MCP tool, `factory_act`, under a new
capability, `operate`. Let `factory_act` and `factory_approve_and_queue` take
several items in one call. Make the confirmation a person sees say what it
does.

- **Design:** [factory-manager.md](../factory-manager.md), D4 and D5.
- **Authored against:** `main` at `60ed74a3`, plus manager plan 1 and factory
  authoring plan 1 (the `discard` command, and `factory_discard`, which takes a
  list).
- **Executed as:** one commit per task, `factory-manager-2: task N — <title>`.

## Findings

1. **The Studio decides a stop card's actions itself.**
   - `asksOf` (`app/lib/src/model/work_item_model.dart:636`) chooses them by
     decision kind (lines 766–800):
     - `recovery`: check again, and *The worker has stopped*;
     - `ci_wait`: keep waiting;
     - `conflict`: retry, and adopt head when a pull request exists;
     - everything else: retry, and change rounds.
   - A `needs_input` item with no decision offers *Continue*.
   - Each label sends one command (`app/lib/src/ui/factory/item_asks.dart:593–621`):

     | Label | Command |
     |---|---|
     | retry and keep waiting | `retry`, with 0 rounds and the retry note |
     | change rounds | `retry` with a form |
     | check again and continue | `reconcile` |
     | drop need | `drop_need`, with the decision's need |
     | stop | `stop` |
     | the worker has stopped | the attestation form |
2. **The controller's refusals are the truth.** `factoryApplyCommandFrom`
   (`web/bridge/factory_controller.go:3910`) refuses a command the item's state
   does not admit, with ErrFactoryConflict. It is a pure function of the item,
   the command and the journal view.
3. **Capabilities.**
   - External clients hold `MCPFactoryProjectGrant` (`web/bridge/client.go:47`),
     with one `ApprovalAuthority`.
   - Built-in sessions hold `MarshalFactoryAccess` (`client.go:92`).
   - `marshalAccessAllows` (`mcp_factory_auth.go:558`) checks a capability by
     name, and the capability constants are at `mcp_factory_auth.go:20–35`.
   - Their editing surfaces are:
     - the Marshal access routes (`http.go:2394–2397`) and the TUI's access
       frame (`internal/app/tui/settings/frames_access.go`);
     - for external clients, the Studio's MCP tab
       (`app/lib/src/ui/library/mcp_tab.dart`), which is plan 3.
4. **User direction.**
   - `WithAuthorizedMarshalUserDirection` (`mcp_factory_auth.go:677`) admits a
     built-in operation:
     - under standing authority at once;
     - under `user_directed` only with a receipt for the exact (action, target,
       request).

     Otherwise it answers a challenge, which `factoryFailureOf` (lines 122–132)
     turns into `receipt` and `receiptExpiresAt`.
   - The session's side:
     - reads it in `userDirectionChallengeOf`
       (`internal/tools/mcp/http_client.go:409`) into `UserDirectionChallenge`
       (line 135);
     - asks through `requestMarshalUserDirectionApproval`
       (`internal/app/runtime.go:2672`), which shows `mcp.<server>.<tool>` and
       the arguments as `key=value;` text (`marshalUserDirectionTarget`,
       line 2595).
5. **Approval takes one item.** `factory_approve_and_queue`
   (`mcp_factory_tools.go:918`) takes one `itemId`.

## Decisions

1. **`actions` on the status.**
   - `FactoryItemStatus` gains `Actions []string`: the command kinds the item
     admits now, in a fixed order.
   - It is computed by `factoryAdmittedActions(item, view, items)`. That
     function probes each candidate kind by applying it to a deep copy of the
     item through `factoryApplyCommandFrom`, with the arguments the item itself
     supplies, and keeps the kinds that are not refused.
   - **The candidates, and what each probe sends:**

     | Kind | Probe arguments |
     |---|---|
     | `retry` | 0 rounds |
     | `stop` | none |
     | `reconcile` | none |
     | `drop_need` | the decision's need, offered only when the decision names one |
     | `adopt_head` | the newest pull request's head, offered only for a `conflict` decision with a pull request |
     | `discard` | none |
     | `approve` | for reading only |
     | `answer` | the current decision id, and a placeholder answer |
     | `accept` | the current decision id |
     | `recover` | the attestation the form sends |

     A probe never touches the store.
   - Statuses are derived on request already (legibility D1), so the probe runs
     there, for each item.
2. **The run controls.** `factory_act` runs `retry`, `stop`, `reconcile`,
   `drop_need`, `adopt_head`, `recover` and `discard`. `approve`, `answer` and
   `accept` keep their own tools (design D4, as the user settled). A kind
   outside the run controls is refused with "use factory_<tool> for <kind>".
3. **`factory_act`.**
   - It takes `projectId`, `requestId`, `action`, an optional `reason`, and
     `items`. Each item has an `itemId`, an `expectedVersion`, and the action's
     arguments: `rounds` for a retry, `needId` for a drop, `head` for an adopt.
   - It refuses an action not in that item's current `Actions`, with the
     status's cause as the reason.
   - For several items it is all or nothing at the check, then applied in
     order. Each item's command uses a request id derived from the call's.
     A repeat replays.
   - Discard goes through authoring plan 1's `FactoryStore.Discard` for the
     whole list.
4. **`operate`.**
   - A new capability, `operate`, with its own authority:
     - `OperateAuthority` on `MCPFactoryProjectGrant`;
     - `Operate` and `OperateAuthority` on `MarshalFactoryAccess`.

     It is not shared with approval, so a standing approval grant gives no
     standing run control.
   - Zero values grant nothing, and stored grants round-trip unchanged.
   - `factory_act` checks `operate`, and then its authority through the same
     admission path as approval: a standing authority runs at once, and a
     `user_directed` one needs a receipt.
   - Discard keeps authoring plan 1's `editDraft` when called as
     `factory_discard`. Through `factory_act` it needs `operate` as well, so
     one tool has one rule.
5. **Several items, one receipt.** `factory_act`, and
   `factory_approve_and_queue` (which gains an optional `items` list beside
   `itemId`), compute one user-direction target over the whole list, so one
   confirmation covers exactly that call. Nothing in the receipt ledger
   changes.
6. **The summary.**
   - Every challenge carries `summary`: one sentence the bridge words from the
     action and the items' titles. For example, "Retry *Floor attention 3*
     with 2 more rounds", or "Approve and queue 2 drafts: *A*, *B*".
   - `factoryToolFailure` gains `Summary`.
   - `UserDirectionChallenge` gains `Summary`, read in
     `userDirectionChallengeOf`.
   - `requestMarshalUserDirectionApproval` shows the summary as the pending
     call's `Reason`, and keeps the arguments as `Args`. With no summary from
     an older bridge, today's text stays.
7. **The Marshal access surfaces.**
   - `MarshalFactoryAccess`'s new fields are served by the access routes as
     they stand.
   - The TUI's access frame gains *Run controls* and its authority, beside
     *Approve and queue*, using the frame's existing toggle and choice rows.
   - The Studio's MCP tab is plan 3.

## Non-goals

- The Studio (plan 3).
- Merge and complete (plan 6).
- `tools/list` filtering (plan 4).

## Contracts

```go
// web/bridge/contract/factory_status.go
// FactoryItemStatus gains:
//	Actions []string `json:"actions,omitempty"`

// web/bridge/client.go
// MCPFactoryProjectGrant gains:
//	Operate          bool   `json:"operate,omitempty"`
//	OperateAuthority string `json:"operateAuthority,omitempty"` // none, user_directed, standing
// MarshalFactoryAccess gains:
//	Operate          *bool   `json:"operate,omitempty"`
//	OperateAuthority *string `json:"operateAuthority,omitempty"`

// web/bridge
const factoryCapabilityOperate = "operate"
const factoryToolAct = "factory_act"
var factoryRunControls = []string{"retry", "stop", "reconcile", "drop_need", "adopt_head", "recover", "discard"}
func factoryAdmittedActions(i FactoryItem, view factoryItemView, items factoryItems) []string
func factoryActSummary(action string, items []FactoryItem, args factoryActArgs) string
// factoryToolFailure gains: Summary string `json:"summary,omitempty"`

// internal/tools/mcp/http_client.go
// UserDirectionChallenge gains: Summary string
```

## Task 1: Admitted actions on the status

**Files:**
- `web/bridge/contract/factory_status.go`
- `web/bridge/factory_status.go`
- a new `web/bridge/factory_actions.go`
- tests

**Steps:** apply decision 1.

**Tests:**
- `TestActionsForARecoveryDecision`.
- `TestActionsForAConflictWithAPullRequest`.
- `TestActionsForAQuestion`.
- `TestActionsForADraft`: discard and approve.
- `TestActionsForARunningItem`: stop only.
- `TestActionsProbeDoesNotTouchTheStore`: the journal's bytes are unchanged.
- `TestEveryOfferedActionIsAccepted`: for each fixture item, apply each
  offered action for real on a store copy, and none is refused for its state.

**Verify:** `go test ./web/bridge -run Actions` passes.

## Task 2: `operate`

**Files:**
- `web/bridge/client.go`
- `web/bridge/mcp_factory_auth.go`
- the access routes in `web/bridge/http.go`
- `internal/acpwire/settings.go`
- `internal/app/marshalaccess.go`
- `internal/app/tui/settings/frames_access.go`
- their tests

**Steps:** apply decisions 4 and 7.

**Tests:**
- `TestOperateIsItsOwnCapability`: a standing approval grant does not admit a
  standing retry.
- `TestOldGrantsRoundTrip`.
- `TestMarshalAccessServesOperate`.
- The TUI frame test: `TestAccessFrameShowsRunControls`, in the style of
  `frames_access_test.go`.

**Verify:** `go test ./web/bridge ./internal/app/... -run 'Operate|Access'`
passes.

## Task 3: `factory_act` and lists

**Files:**
- `web/bridge/mcp_factory_tools.go`
- tests

**Steps:** apply decisions 2, 3 and 5. Also add `items` to
`factory_approve_and_queue`.

**Tests:**
- `TestFactoryActRetries`.
- `TestFactoryActRefusesAnActionNotAdmitted`.
- `TestFactoryActRefusesApprove`: points at the approve tool.
- `TestFactoryActManyIsAllOrNothing`.
- `TestFactoryActReplays`.
- `TestFactoryActNeedsOperate`.
- `TestFactoryActUserDirectedNeedsOneReceiptForTheList`.
- `TestApproveManyItemsUnderOneReceipt`.

**Verify:** `go test ./web/bridge -run 'FactoryAct|ApproveMany'` passes.

## Task 4: The worded confirmation

**Files:**
- `web/bridge/mcp_factory_tools.go`
- `web/bridge/mcp_factory_auth.go`
- `internal/tools/mcp/http_client.go`
- `internal/app/runtime.go`
- tests

**Steps:** apply decision 6.

**Tests:**
- `TestChallengeCarriesASummary`.
- `TestSummaryNamesEveryItemOfAList`.
- `TestUserDirectionAskShowsTheSummary`: in `internal/app`, the pending
  approval's reason is the summary.
- `TestUserDirectionAskWithoutSummaryIsUnchanged`.

**Verify:** `go test ./web/bridge ./internal/tools/mcp ./internal/app -run 'Summary|UserDirection'`
passes.

## Final verification

- `gofmt -l .` prints nothing for the touched packages.
- `go vet ./...` is clean.
- `scripts/test.sh` passes for the packages the diff touches.
- `TestWebIsStdlibOnly` passes.
- The Dart contract is regenerated, and its currency test passes.

**Needs a Mac:** nothing.
