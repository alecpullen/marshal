# Background lanes: useful work for an unlimited, lane-limited provider

**Status:** approved 2026-12-23. Plans are in `plans/`.
**Authored against:** `main` at `174645ca1`.

## 1. Problem

The factory uses two kinds of provider and treats them alike.

- A **metered** provider (Ollama Cloud) is fast and spends a weekly quota.
- An **unlimited** provider (openscale) has no token or request limit. It allows a fixed number of agents at
  full speed, and requests beyond that join a public queue.

Measured in December 2026 on DeepSeek V4.1 Flash, a request took about 48 to 60 seconds on openscale and 10
to 12 on Ollama. Two to seven builds at once did not slow openscale down.

Provider pools (`docs/factory-provider-pool-design.md`) choose the first route with room, in one fixed order.
With openscale first, the work others wait for runs slowly. With Ollama first, whatever starts first spends
the quota. Lanes nobody is using do nothing, although they cost nothing to use.

## 2. Goals

- Work that something waits for runs on the fast provider. The rest runs on the unlimited one.
- Spare unlimited lanes do useful work without delaying a build.
- No background job ever spends metered quota.
- Every job shows what it did and whether it helped.

## 3. Provider choice

- **D1. A budget says what kind of provider it is.** `FactoryProviderBudget` gains `kind`, `metered` (the
  default) or `unlimited`. Nothing is inferred from a provider's name.
- **D2. Urgent turns take the pool's order as approved. Others take its unlimited routes first**, keeping the
  approved order within each kind. A turn is urgent when any of these holds:
  - the item's effective priority is high or urgent;
  - another item that has not started needs it;
  - it repairs a round, rather than building the first one.
- **D3. An ordinary turn may spill onto a metered route** when no unlimited lane is free, but only while that
  provider's fullest window is under `providerSpillPercent` (default 50). Otherwise it waits for its pool, as a
  full pool does today. A metered provider with no fresh reading is treated as over the limit here. A pool
  with no unlimited route keeps today's behaviour exactly.
- **D4. The choice is made once per turn**, at admission, as now. The reason is recorded with the route and
  shown on the item: "On Ollama: 3 items wait for this".
- **D5. An unlimited provider's turn cap is its lane count.** The setup keeps one or two lanes free for the
  person's own sessions, which the factory does not count. For openscale the profile also sets
  `X-Wait-For-Slot: false`, so an over-full plan refuses instead of queueing in public.

## 4. Background work: rules every job shares

- **D6. A `background` model slot**, beside `default`, `fast` and `reviewer`. Empty is off, and it has no
  fallback to another slot. A model on a provider whose budget is not `unlimited` is refused, with the reason.
- **D7. Background work uses spare lanes only.** A job counts against the same turn cap as builds. It starts
  only when a lane is free and no build waits for that provider, and at most `backgroundLanes` run at once
  (default 1).
- **D8. It gives way.** When a build needs the lane, the job is stopped at its next step boundary and queued
  again. A job stopped three times waits for the next day. A daemon drain never waits for one.
- **D9. Jobs read and report.** They run in a read-only session, on a checkout of their own. A job never
  merges, approves, answers a question, changes a plan, writes a memory or pushes to an item's branch.
- **D10. Each job has a switch and a daily limit.** Every switch starts off. Limits are counted in runs.
- **D11. Results are typed findings**: the job, its subject, one sentence, the evidence (file and line, or a
  record), and the commit it read. A finding whose evidence cannot be checked by code is marked "unconfirmed".
- **D12. A job earns its place.** The person marks a finding useful or not. When fewer than one in four of a
  job's last 20 marked findings were useful, the job turns itself off and says so in Now.
- **D13. The person can see it all**: Settings › Factory holds the switches and limits, and a Background page
  lists runs, findings and marks. Nothing is announced unless a finding needs a decision.

## 5. The jobs

### 5.1 Plan check

- **Runs** when a draft is created or revised, and when main moves under a draft or a queued item and touches
  a file its plan names.
- **Code first.** Every path, symbol, test name and script in the plan is looked up on the target branch. A
  name the plan says it will create is expected to be missing. This part needs no model and always runs.
- **Then the model** answers four questions: does each named thing do what the plan says; does a task leave a
  design decision open; does the plan contradict its spec; does another live item change the same code.
- **Reading it is enough.** The code half keeps no record: each read checks the item's current plan against
  the target branch's current head, so a moved main is seen on the next read.
- **Shows** on the draft beside *Approve*: "Checked against `abc1234`: 2 names not found". Approval stays
  possible. On a queued item it asks nothing, and the finding appears on the item.

### 5.2 Branch upkeep

- **Runs** when an open factory pull request conflicts with main and its worker is not running.
- Merges main in a separate checkout and resolves what it can, then runs the narrowest tests for the files
  in conflict.
- **Hands over** a patch and a short note to the item's next repair turn. The worker applies it or does its
  own. A handover for a head that has moved is dropped.

### 5.3 First review pass

- **Runs** once the checks pass, before the reviewer starts, and never delays it: when no lane is free the
  review goes ahead without it.
- Looks for unmet acceptance points, missing tests, dead controls and changes outside the plan.
- **Goes to** the reviewer as unconfirmed hints. The reviewer says which it confirmed, which is also this
  job's score for D12. The implementer never sees a hint the reviewer did not confirm.

### 5.4 Learning

This changes a deliberate rule. ML-02 and ML-04 allow a model call only when a person asks for one, partly
because of cost.

- **D14. ML-01's reflection and ML-04's skill drafting may run in the background**, for lessons and skills
  only. ML-03's preferences keep their explicit `/reflect`: the request is built with preferences off.
- **D15. Sources** are finished sessions and finished factory items, each read once. Factory transcripts are a
  new source: the evidence is the worker's and reviewer's messages and findings, with secrets masked by
  `internal/redact`.
- **D16. Results join the existing queues.** Lessons become pending ML-02 suggestions, and skills become ML-04
  drafts. The person approves each, as now. Exact repeats add a citation instead of a second suggestion.
- **D17. No flood.** With 20 pending background suggestions, the job waits until some are decided.

### 5.5 Factory postmortems

- **Runs** when an item stops, passes its round limit, or takes four times as long as similar items.
- Reads its history, requests and turns, and names one cause from a fixed list, or "unknown".
- When three items in 14 days share a cause, it writes a draft fix with the evidence. The draft waits for
  approval like any other, and goes through the plan check.

### 5.6 Idle hunts

- **Runs** at most once a day, when nothing else in this section has work.
- One hunt a run, in turn: tests that both failed and passed on one commit; error paths no test reaches;
  documents that name things the code no longer has.
- Writes one report of at most five findings. It opens no drafts.

## 6. Failure

- The provider refuses or times out: the run ends as "not run", is retried once the provider is back, and is
  never sent elsewhere.
- The daemon restarts: a run in progress is dropped and queued again. Its checkout is removed.
- The subject changed while the job read it: the result is dropped, unless its evidence still holds.
- A job that fails five times in a row pauses for a day and says why on the Background page.

## 7. Out of scope

- Several attempts at one plan. It multiplies review, which is the metered part.
- Marshal's own conversation. Someone waits for it, so it needs a fast model.
- Learning preferences in the background, and other wider uses. To be revisited once the first jobs have
  proven useful; D6 to D13 are written so that a new job needs only its own section.

## 8. Order

1. **Provider choice** (section 3).
2. **Shared rules and the plan check** (section 4 and 5.1). The code-only half of the check ships first and is
   useful with no background model at all.
3. **The rest**, one plan each, in the order above. They wait until the plan check has 20 marked findings and
   is still on.

The Studio parts (the switches and the Background page) are built outside the factory, in their own pull
request.

## 9. Acceptance

- With both providers free, an item that three others need runs on the metered route, and a leaf item runs on
  the unlimited one. Each item says why.
- With the metered provider at 60% and no unlimited lane free, an ordinary turn waits and an urgent one runs.
- A background run in progress stops within one step when a build needs its lane.
- With no `background` model set, no background model call is made. Naming a metered model is refused.
- A plan naming a function that is not on main shows that on its draft before approval.
- Background learning never creates a preference proposal, and never an approved memory or skill.
- A daemon restart request is never held by a background run.
