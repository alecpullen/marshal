# Factory subagents 1: delegation, and the integration check

Factory workers are told they may delegate, and the factory refuses to accept
an implementer's work while delegated work is left unintegrated. The
[design](../factory-subagents-design.md), D1 to D3, is the contract.

- **Authored against**: `main` at `ef270028`.
- **Executed as**: one commit per task, `factory-subagents-1: task N — <title>`.
- **Depends on**: nothing to build. To run usefully on a live host, the
  routing fix (branch `fix/factory-worker-routing`) should be merged first, so
  that children inherit the approved model.

## Findings

All read from `main`. The only live evidence is the strix session databases
on 2026-12-10.

1. **The snapshot reaches the worker.**
   - `factoryOwnership` puts the approved role's `FactorySubagentSettings` in
     `session/new` as `subagentSettings` (`web/bridge/factory_ownership.go:285–314`).
   - It does so only after `factorySubagentSettingsSupported` confirms the
     runtime binds them.
   - The agent enforces the snapshot in `agent.run`
     (`internal/agent/subagent.go:338`, the settings block in the handler).
2. **The prompt never mentions delegation.**
   - `BuildFactoryPrompt` (`web/bridge/factory_prompts.go:309`) writes:
     - the operation id, task, plan and spec;
     - for a review, the base, the head and the ask-mode instruction (line 320);
     - for an implementation, the instruction at line 323, the narration
       paragraph, the repair evidence for a round after the first, and
       `factoryReportFieldsPrompt` (line 369).
   - Nothing in it mentions `agent.run`.
3. **Settlement is enforced; integration is not.**
   - `factoryWorkers.delegatedTurn` (`factory_workers.go:477`) holds a report
     back until every child launched in the turn has finished.
   - `Execute` (line 195, the check at ~263) and `Continue` (line 680, ~744)
     both run it before parsing the report.
   - After that, nothing checks that a finished child's commits reached the
     parent's branch.
4. **The child projection drops what the check needs.**
   - `factoryChildProjection` (`factory_workers.go:406`) decodes
     `status.Subagents` into `FactoryChild` (`factory_types.go:113`), which
     keeps only session, id, label, status and terminal.
   - The agent sends each child's workspace evidence as
     `acpwire.SubagentWorkspace` (`internal/acpwire/runs.go:47`): task key,
     mode, branch, base, candidate commit, target branch, integration and
     reason.
5. **Integration states are named agent-side** (`internal/subagentwork/types.go:61–67`):
   `intent`, `integrated`, `no_changes`, `conflict`, `refused`, `unknown`,
   `discarded`.
6. **No worker has delegated yet.** Five factory workers on strix: zero
   `agent.run` calls, zero rows in `session_subagent_workspaces`.

## Task 1: Delegation in the prompt

**Goal:** a worker whose role has subagents enabled is told it may delegate,
how, and within which limits. A worker without them gets exactly today's
prompt.

**Steps:**
1. **Find the snapshot.** `BuildFactoryPrompt` needs the role's frozen
   snapshot.
   - It is on the approval (`ImplementerSubagents`, `ReviewerSubagents`) and
     on the worker record.
   - Use the approval the effect runs under: the latest approval, which the
     function already reads.
2. **Implementer section.** When the snapshot is enabled, append a delegation
   paragraph after the implementer instruction and before the repair
   evidence. It says:
   - Tasks the plan marks "Parallel-safe with" may be given to subagents with
     `agent.run`, one task per child, up to the snapshot's concurrency (state
     the number).
   - Use the default isolated workspace, after committing whatever the
     children need.
   - Each child commits its own task with the plan's commit title.
   - The parent inspects each child's candidate, then either integrates it
     with `agent.integrate`, or abandons it with `agent.discard` and does the
     task itself, naming the discarded child in the narration's
     `limitations`.
   - The parent runs the relevant tests on the integrated result before
     reporting.
   - Tasks not marked parallel-safe stay with the parent, in plan order.
   - Every isolated child must be integrated, have no changes, or be
     discarded before the report, or the report is rejected.
3. **Reviewer section.** When the reviewer's snapshot is enabled, append a
   paragraph after the review instruction. It says:
   - A large review may be split by area, with each child taking a disjoint
     set of paths in the shared workspace (`"workspace": "shared"`).
   - The children are told to read only and edit nothing.
   - The parent merges and deduplicates their findings into its one report.
4. **Wording.** Keep each paragraph to what a fast model can follow. Name the
   tools exactly. Do not restate the tool descriptions the agent already
   carries.

**Tests** (in `web/bridge`, beside the existing prompt tests;
`factory_prompts_test.go` or the nearest file that tests `BuildFactoryPrompt`):
- an implementer with enabled settings gets a paragraph naming `agent.run`,
  `agent.integrate`, `agent.discard` and the concurrency;
- disabled settings give byte-for-byte today's prompt, compared with a golden
  string built before the change;
- a reviewer with enabled settings gets the read-only split paragraph, and
  none of the implementer's;
- a repair round still carries its CI failures and findings after the new
  paragraph.

**Verify:** `go test ./web/bridge -run 'FactoryPrompt' -count=1`.

## Task 2: The child projection keeps workspace evidence

**Goal:** the bridge's view of a worker session's children carries what the
integration check reads.

**Steps:**
1. **Widen `FactoryChild`.** Add the child's workspace fields:
   - task key;
   - mode;
   - branch;
   - candidate commit;
   - target branch;
   - integration;
   - reason.

   `FactoryChild` lives in the bridge package (`factory_types.go:113`) and is
   journalled inside `FactoryChildSession` on observations. Check whether its
   JSON reaches the journal or the contract:
   - If it does, the new fields are `omitempty` and journal replay must stay
     byte-stable for existing records.
   - Run the contract pin tests (`TestFactoryContractJSONTagsArePinned`) and
     the journal replay tests.
2. **Fill them.** `factoryChildProjection` decodes `status.Subagents`. Decode
   the `workspace` object too, with its own local struct. `web/` must not
   import `internal/acpwire`, so mirror the JSON field names.
3. **Keep the status rules.** A child without a workspace object has empty
   fields. Its status and terminal flag are decided exactly as today.

**Tests:**
- a projection of a session whose children carry workspace evidence keeps it;
- a projection without the object leaves the fields empty;
- a malformed workspace object makes the projection unknown, the same as any
  undecodable status today.

**Verify:**
- `go test ./web/bridge -run 'FactoryChild|Delegated|Projection' -count=1`;
- `go test ./web/bridge -run TestWebIsStdlibOnly -count=1`.

## Task 3: The integration check

**Goal:** a completed implementer report is not accepted while an isolated
child in the worker's session is unintegrated, or is discarded without
explanation.

**Steps:**
1. **Add the check.** Write one function that takes the session's child
   projection, the worker's checkout, the head the factory just observed, and
   the parsed report. It returns nil, or an error naming each failing child.
   - **Children checked:** every child whose mode is isolated. Shared
     children and children without workspace evidence are skipped. A child
     without evidence and with the isolated default cannot be told apart from
     an old agent, so it is skipped and logged once; say so in the comment.
   - **Accepted states:**
     - `integrated`, and its candidate commit is an ancestor of the observed
       head. Use `git merge-base --is-ancestor` in the worker's checkout
       through the fleet's git runner: read-only, no fetch.
     - `no_changes`.
     - `discarded`, and the narration's `limitations` mentions the child by
       label, task key, or "subagent <id>".
   - **Everything else fails.**
   - **Unknown projection:** if the projection itself is unknown (Known
     false), the check fails closed with "subagent evidence unavailable".
     This applies only when the snapshot for the role is enabled. With
     subagents disabled, an unknown projection is not an error, because no
     child can exist.
2. **Call it.** In `Execute` and `Continue`, call it for implementer reports
   with outcome `complete`, after the head is observed and before
   `Confirmed`. A failure returns `ErrFactoryInvalidResult` with the reason,
   so the existing path raises the `invalid_result` decision and keeps the
   worker and its children's branches.
3. **Recovery path.** The recovery path that re-parses a report
   (`factory_recovery.go:262`) must apply the same check before accepting a
   recovered completion.
4. **Disabled subagents.** Per the design's open question 2, also run the
   check when the role's subagents are disabled. Any isolated child present
   is then an error: "a subagent ran although delegation is disabled".

**Tests:** drive these through the existing fakes for worker sessions:
`delegatedTurn` tests already script `session/status` and stack answers.
Find them with `rg -n "delegatedTurn|sessionChildren" web/bridge/*_test.go`.
- an integrated child whose candidate is an ancestor of the head is accepted;
- an integrated child whose candidate is not an ancestor is rejected, with
  the reason naming it. Build a real temporary repository with two branches;
- `conflict`, `intent`, `refused` and `unknown` are each rejected;
- a `discarded` child named in limitations is accepted, and one that is not
  named is rejected;
- a shared child is ignored;
- an unknown projection with subagents enabled is rejected, and with them
  disabled it is accepted;
- an isolated child with subagents disabled is rejected;
- a reviewer report is never subject to the check.

**Mutation check:** disable the ancestor test, then the state test, and watch
the matching tests fail.

**Verify:**
- `go test ./web/bridge -run 'Factory' -count=1`;
- `go vet ./web/bridge`.

## Task 4: The repair prompt names unintegrated children

**Goal:** a Retry after a rejected report tells the implementer what to
integrate.

**Steps:**
1. **Record the reason.** The rejection's reason is already journalled on the
   decision. When a later `implement` or `resume` turn follows that decision,
   `BuildFactoryPrompt` adds one line per failing child to the repair
   evidence. It reads the children from the item's last observation, not from
   the decision text.
2. **Format.** Each line follows the existing "CI failure" and "Review
   finding" lines: `Unintegrated subagent <id> (<label>): <state>`.

**Tests:** a repair prompt after an integration rejection lists the failing
children, and one after any other decision does not.

**Verify:** `go test ./web/bridge -run 'FactoryPrompt' -count=1`.

## Final verification

- `gofmt -l web/bridge` prints nothing.
- `go vet ./web/bridge` is clean.
- `go test ./web/bridge/... -count=1` passes in full. The known
  `Registry.Pending` flake may be rerun once; report it.
- `go test ./web/bridge -run TestWebIsStdlibOnly -count=1` passes.

**Live check on a factory host** with the routing fix deployed. Approve a
small two-task plan whose tasks are marked parallel-safe with each other, and
confirm:
- the implementer's transcript shows `agent.run` and then `agent.integrate`;
- the worker's session database has rows in `session_subagent_workspaces`;
- the pull request carries both task commits;
- a deliberately unintegrated child, steered from the TUI to skip
  integration, raises `invalid_result` naming it.
