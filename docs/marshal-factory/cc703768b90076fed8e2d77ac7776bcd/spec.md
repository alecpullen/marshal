# External agents in the factory: four gaps from the first trial

## Why

The first work item built by an external agent (Claude Haiku, on Claude Code) finished well, and showed four things
the factory gets wrong about such a worker:

- While a command runs, its row shows `{"title":"Terminal"}` instead of the command.
- Time a worker spent waiting for a person's permission was counted as work.
- The item's usage shows no tokens at all for it.
- Its Go builds did not use the settings the host gives every factory worker, so it could not share the build cache.

## Decisions

- **G1. A running call is named as a finished one is.** Its command when it has one, else its path, else the title the
  agent gave it. Raw arguments are never shown as the name. A shell call whose command has not arrived yet shows only
  that a command is running.
- **G2. A permission a worker waits for is a person's time.** The item's journal records when the wait was seen to start
  and end, so the timeline, the Overview and the totals count it as waiting on a person. A request the factory answers
  itself is not a wait. Questions already work this way.
- **G3. Each turn on an external agent records its tokens.** One row per turn, in the same table and the same ledger as
  Marshal's own turns, charged to the same item, step and phase. The model is the one the agent says it used. The cost is
  left unpriced: the person's subscription pays for it, and a made-up price would be worse than none.
- **G4. A turn whose tokens the agent did not report says so.** It is counted as a turn with a gap, never as free.
- **G5. An external agent gets the environment its worker was given.** The host's worker settings and the worker's own
  temporary folder reach it. The bridge names exactly which variables those are. Nothing else is added to what an
  external agent receives, so no Marshal variable and no provider key reaches it.

## Not included

- Prices or plan usage for external agents.
- Pausing when an account reaches its limit: `docs/external-agent-limits/`.
