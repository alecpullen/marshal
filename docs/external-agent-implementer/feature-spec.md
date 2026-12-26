# The factory's implementer can run on an external agent

## Why

A person can start a conversation on Claude Code or another external agent, but the factory
builds only on Marshal's own agent. This makes an external agent a choice for the implementer of
a work item, for example Claude Code on Haiku 5.5. The reviewer stays on a Marshal model.

## Decisions

- **D1. The agent is a route.** An implementer route names either a model
  (`{"model": "<provider>/<model>", "thinking": "<level>"}`) or an external agent with its first
  options: `{"agent": "claude", "options": {"model": "haiku", "effort": "low"}}`. Everything that
  already carries, compares, journals or changes an implementer route carries an agent the same
  way, so no second setting has to be kept in step. A route names one or the other, never both.
- **D2. Only the implementer.** A reviewer route or a follow-up reviewer route that names an agent
  is refused.
- **D3. Chosen per work item.** It is set in a draft's configuration, on a retry, or with
  `set_route`. A project's factory defaults, an escalation fallback route and the change that
  re-points every item in flight refuse an agent.
- **D4. Refused before approval when it cannot run.** The agent must be configured without a
  problem, the project must be trusted or allowed for external agents, the item must run natively
  on this machine, and an option the agent is known not to offer is refused by name. The same check
  runs again when the worker starts, since a permission can be withdrawn in between.
- **D5. Permission is the project's.** A worker works in a checkout under the daemon's state
  directory, which nobody trusts or allows by name. Its session is told which project it works for,
  and external agents may run in it when they may run in that project. Nobody is asked to allow a
  checkout, and withdrawing the project's permission stops the next turn.
- **D6. Its worker is an ordinary worker.** It runs in Act, with Auto as the item says. Its requests
  are judged by Marshal's rules as in any conversation. The factory's prompts, the report read from
  its last message, commits, checks, parking and resuming are unchanged.
- **D7. Marshal's subagent settings do not reach it.** They bind Marshal's own children. An external
  agent's worker is sent none, and its prompt has no delegation section.
- **D8. Reports are structured on the reviewer's route.** When the implementer's approved routes name
  no Marshal model — for example an external agent and no pool of models — the reviewer's approved
  routes are asked, then the follow-up reviewer's; the host's own slots answer only when none names
  one.
- **D9. Changing the route starts a new worker.** A session cannot change its agent, so a change
  from a model to an agent, between agents, or of an agent's options uses the rule that already
  replaces a worker whose route changed.
- **D10. The Studio says which agent it is.** Wherever it shows an implementer's route it shows
  the agent and its choices, for example `claude (haiku, low)`, and it never drops an agent it
  read.

D1 and D7 replace two parts of "Plan 4 — Factory workers" in `docs/external-agents/design.md`: there
is no separate `ImplementerAgent` field and no frozen command. The item names an entry of the user's own config,
as a conversation does.

## Not included

- A reviewer on an external agent.
- Choosing the agent in the Studio's handoff sheet or project settings.
- Pausing the factory for an external agent's usage limit. A turn that ends on it is a failed turn,
  with the agent's own words.
- External agents in containers, or on another machine's daemon.
