# Marshal supervisor · Factory intake

[Design and source audit](design.md) · [Approved prototype](https://marshal-supervisor-studio-578.smartazure128.chatgpt.site)

Create one Factory item per file. Use the direct predecessor column for the Factory
needs edges. Run Task 1 before Task 2 inside each item. Keep the design available
to every worker. The samples are synthetic, and no private site access is required.

| Plan | Direct predecessors | Task 1 | Task 2 |
| --- | --- | --- | --- |
| [01 · Scope and freshness for the supervisor](plans/01-scope.md) | none | Resolve the effective scope | Project one coherent operational snapshot |
| [02 · Conversation-first shell and scoped entry](plans/02-conversation.md) | none | Keep entry, history and scope together | Move the operational bands out of the transcript |
| [03 · Managed work, dependency and activity projections](plans/03-work-model.md) | 01 | Build the submission graph | Build a scoped event history |
| [04 · Attach work to Marshal conversations](plans/04-references.md) | 02 | Model references and preserve the outgoing draft | Wire contextual entry and the picker |
| [05 · Integrate Overview, Work and Activity](plans/05-panel.md) | 03, 04 | Wire the overview and attention decisions | Add work drill-in and activity |
| [06 · Review and approve a dependency-aware proposal](plans/06-proposals.md) | 05 | Resolve real draft sets and render the review | Confirm a stable set and handle partial results |
| [07 · Inspect blockers and worker transcripts](plans/07-blocker.md) | 05 | Explain the exact blocker and available actions | Render a read-only worker beside Marshal |
| [08 · Connect work cards to the shared transcript](plans/08-conversation-cards.md) | 06, 07 | Resolve references from evidence rather than model prose | Open the right detail without leaving the conversation |
| [09 · Integrate the coordinator’s own work plan and agents](plans/09-session-parity.md) | 08 + shared UI¹ | Separate coordinator activity from managed production | Keep progress, recipient and stop scope explicit |
| [10 · Verify the four supervisor workflows](plans/10-acceptance.md) | 09 | Exercise all four journeys in one fixture | Inspect the rendered screens and verify integration |

## Dispatch order

- Start **01 and 02** together. 01 owns the scoped data model and 02 owns layout and routes.
- Dispatch **03 after 01** and **04 after 02**. Neither lane has to wait for the other.
- Start **05** only when **03 and 04** are integrated. This is the first combined screen.
- Start **06 and 07** together after 05. Keep 07's work isolated to detail components. 06 owns approval-sheet wiring.
- Start **08** after **06 and 07**. It owns the common shell wiring for both flows.
- Run **09** after **08** and the shared UI prerequisite. Then run **10** on the integrated branch.
- With one worker, run **01 → 02 → 03 → 04 → 05 → 06 → 07 → 08 → 09 → 10** with the same external gate.

¹ [PR #578](https://github.com/alecpullen/marshal/pull/578) describes the shared session
programme. Use the actual implementation of its plan 07 and its transitive predecessors
through 06, or tested equivalents, as an additional predecessor of 09. The PR itself
contains documents only. If that work is still in progress, hold 09 and 10. For earlier
plans, serialize edits to shared shell, composer and transcript files against concurrent
changes in that programme, then rebase and rerun the affected tests. Do not run the two
final gallery updates concurrently.

## Review gates

- Verify the approval flow against the actual submission, including partial refusal.
- Keep assignment retry, item retry, CI rerun and reconciliation distinct. A check link
  and investigation are the fallback where no supported rerun exists.
- Require rendered review of all four journeys and scope/authority tests before completion.
- The nine Studio drafts in the proposal fixture belong to the separate transcript
  programme. This supervisor programme has ten items.
