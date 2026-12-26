# Provider lists: Claude joins, builds and reviews each have their own

Status: rules L1 to L11 are the routing half, planned in `plans/2026-12-26-provider-lists-routing-plan.md`. Rules S1 to S8
are the screen, in the pictures in `mockups/` (approved 2026-12-26), planned in
`plans/2026-12-26-provider-lists-screen-plan.md`. It builds on
`docs/priority-routing/feature-spec.md`, whose "Left for later: outside agents in a pool" this is.

## What is wrong today

- A priority's list holds models only. Work goes to Claude only when a person pins it to one item, and a pinned item has
  nowhere to go when Claude's 5-hour or weekly limit is reached: it waits.
- The Order page can reorder what is there. It cannot add a provider, and it says nothing of how full each one is.
- Builds and reviews show one order, although the daemon already keeps a pool for each.

## Routing

- **L1 An outside agent is a route.** A pool route's `model` may read `agent:<name>/<model>`, for example
  `agent:claude/haiku`. `<name>` is an entry of the external agents table and `<model>` a value of the agent's own `model`
  option. The route's `thinking` is the agent's `effort` option. `agent:<name>` is the route's provider everywhere a provider
  is named: budgets, orders, pauses and plan readings. No configured provider's name holds a colon. The wire shape is
  unchanged. A pool still names each provider once.
- **L2 Builds only.** An agent route is used for implementers. A reviewer's pool leaves it out, as it leaves out a model on
  this machine; a pool left with nothing is refused. A pinned reviewer route may still name an agent.
- **L3 Checked at approval.** An agent route is checked by the rules a pinned agent route is: the project is trusted or
  allowed, the item runs natively on this machine, the agent offers the model and effort. One that fails is left out of the
  approval, and the pool's other routes stand. A pool left with nothing is refused with the last reason.
- **L4 Whose account.** A provider's `people` list applies to `agent:<name>`. In a project whose work uses the approver's
  account, the route moves to the approver's own account, and is left out when they have none.
- **L5 The choice is made when a worker starts.** A worker is either Marshal's or the agent's for its whole life. When a pool
  holds an agent route, the implementer's spawn chooses the route, by the same order, limits and "kept for high priority" rule
  a turn uses, and records it on the spawn. With no route free the spawn waits as a turn does.
- **L6 A worker keeps to its side.** Each later turn of an agent's worker runs on that agent's route. Each later turn of a
  Marshal worker chooses among the pool's models, as today, and never an agent. An item that started on a model does not move
  to Claude because Claude has room again.
- **L7 When the agent runs out, another worker takes over.** If an agent's worker is due a turn and its route has no room (its
  account or model is paused, or its plan is at the host's threshold) while another approved route has, the worker is parked
  and a new implementer starts on that route in the same round. With no other route free, the item waits for whichever is
  free first.
- **L8 The unfinished work goes along.** Commits and uncommitted changes in the first worker's checkout are put into the new
  worker's checkout before its first turn, and its prompt says so. If they cannot be moved the new worker starts from the last
  published commit, and the log says why.
- **L9 Reports** are still structured on a Marshal model: a pool's agent routes are passed over when one is chosen.
- **L10 Nothing else changes.** An approval keeps the routes it froze, so a provider added to a list is used by work approved
  afterwards. A pool with no agent route behaves exactly as today.
- **L11 It runs without asking.** An implementer a pool puts on an agent runs with Auto on, whatever the item says, because an
  agent without it stops at its first command until a person answers. Putting an agent in a list is the choice to allow that,
  and the Order page says so where it is made. A pinned agent route keeps the item's own Auto setting.

## The Order page

- **S1** A *Builds* / *Reviews* switch above the lists. Each side shows and saves its own pool. The one-line "Builds and
  reviews both use this order" goes. When both name the same pool there is no switch, and that line stays.
- **S2** A row says the provider, then the model (and effort) by the name a person reads, then its state now: "65% of the week
  used", "Both full-speed lanes busy", "82% used, kept for high priority", "Full until 3:20 am", "Signed out".
- **S3** The row the next piece of work would take says *Next*. A row that would be taken beyond its full-speed lanes says
  "runs slower".
- **S4** *Add to this list* opens one sheet: the providers and agents of this host, with how full each is, then model and
  effort. One already in the list says so and cannot be chosen. Agents are not offered under *Reviews*. Choosing an
  agent shows "Runs commands without asking you." A provider has one model for a whole side, and the sheet says so when it is
  in another list already.
- **S5** The row's menu changes its model and effort, moves it and removes it. The last row cannot be removed.
- **S6** Under the lists: "Work you approve from now on can use a provider you add. An item already on Claude stays there unless
  Claude runs out."
- **S7** An item's priority menu says each priority's order in words and ends with *Change the order*.
- **S8** The rules for a busy provider stay, "Keep some for high priority" now covers every provider with a weekly plan.

## Left for later

- Agents in the reviews lists.
- Two models of one agent in one pool.
- Moving an item back to the agent it started on.
