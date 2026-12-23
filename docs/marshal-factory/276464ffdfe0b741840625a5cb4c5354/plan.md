# External agent in an isolated worktree: implementation plan

**Goal.** Start works for an external agent with the composer's default choices.

**Spec.** `docs/external-agent-worktree-start/feature-spec.md`, decisions D1 and D2.

**Base.** `main` at `5021bd24c`.

**Non-goals.** No bridge or contract change, no change to the chip's names or values.

## Contracts

`NewWorkModel.agentWorkspaceNote` and the private getter `_inWorkspace` are removed.
Nothing is added.

## Task 1: The composer stops refusing a worktree

**Goal.** The *Workspace* chip has no effect on whether an external agent can start (D1),
and the bridge's refusal is shown (D2).

**Files.** `app/lib/src/model/new_work_model.dart`,
`app/test/model/new_work_model_test.dart`.

**Steps.**

1. Delete `agentWorkspaceNote`, `_inWorkspace` and their three uses: in
   `_startsOnExternalAgent` (it then answers whether the entry has no problem), in
   `_chipNote` (the Agent chip then falls through to its other cases), and in
   `_agentRefusal` (the refusal of a default this host cannot run stays). Correct the
   comments that explain the removed rule.
2. In the test file, replace the test that expects `agentWorkspaceNote` with
   "an external agent starts in an isolated worktree": in a project whose isolation is
   `available`, choose the external agent, leave the *Workspace* chip alone, and start.
   One request is sent, with `agent` set to the entry's name and `isolated` true, the
   Agent chip has no note, and there is no failure.
3. Add "a container workspace is refused in the bridge's words": the spawn route
   answers the `agent_workspace` refusal, as the existing tests make it answer
   `agent_not_allowed`. `failure` is the bridge's message, the prompt is kept, and
   `needsPermission` is null.
4. Add "an external agent starts in the project's own checkout": choose `Project` on
   the chip. The request has `isolated` false.

**Verify.** `cd app && flutter test test/model/new_work_model_test.dart test/model/handoff_model_test.dart test/ui/new_work`

## Final verification

- `git grep -n agentWorkspaceNote app` prints nothing.
- `cd app && flutter analyze && flutter test`

**Integration.** The bridge already accepts such a start, so no daemon change is needed.
