## Findings

**Subagents**

1. **A subagent's transcript cannot be opened.** *(read)* A row that started a
   subagent carries `subagentId` (`contract/stack.go`, `WireRow.SubagentID`).
   The client reads a child's stack (`stack(sessionId, subagentId:)`), and
   `StackStore` filters patches by it. No screen passes a non-zero id:
   `ThreadScreen` says it draws "no child status, no breadcrumb value and no
   back or steer control".
2. **A running subagent cannot be steered or cancelled.** *(read)* `POST
   /api/sessions/{id}/subagents/{subagentId}/steer` takes `{requestId,
   message}` and answers `SubagentSteerResult`. `…/cancel` answers
   `SubagentCancelResult`. The client has neither call, and the steer body is an
   anonymous struct in `http.go`, not a contract type.
3. **"Cancelled" is an acknowledgement, not an end.** *(read)* The handler says
   the child's terminal state arrives as its own completion
   (`WireCompletion.SubagentID`). A screen that showed "stopped" on the answer
   would claim more than the bridge knows.

**Budgets**

4. **An agent paused at its budget cannot be let through.** *(read)* The budget
   report lists each agent's spend with `paused` and `overridden`
   (`contract/budgets.go`). `POST /api/agents/{id}/budget/override` clears the
   pause. The Studio reads the report (`FleetStore.budgets`), sums the day for
   the Overview, and shows no agent as paused. Its next prompt is then refused
   with no explanation in the thread.

**Conversations**

5. **A conversation cannot be deleted.** *(read)* `DELETE /api/sessions/{id}`
   calls the agent's `session/delete`, which cancels a running turn, closes the
   runtime and removes the session from the project's database
   (`internal/acp/session.go`, `Delete`). It is permanent. The parity table
   lists it as "ending a session is not built".
6. **Hold exists in the agent, but only a terminal uses it.** *(read)*
   `session/hold` pauses a session's agent before its next tool or model call,
   and resumes it when sent `on: false` (`internal/acp/hold.go`). The bridge
   sends it only while a person types in the agent's terminal
   (`terminal.go`, `syncHold`), and reports each change as a fleet delta of kind
   `hold`, with `held` and `by: "terminal"`. The bridge has no route for it.
   `ThreadHeader.onHold` is null everywhere (f9-parity decision 2).
7. **A second holder would be released by the first.** *(read)* `syncHold`
   drives the agent toward the terminal's own wanted state. A person's hold made
   while they type would be released when the typing stops.