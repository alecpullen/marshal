# Factory pass watchdog — spec

## Context

On 2026-12-21 the factory's scheduler pass started at 15:24:53Z and never
returned. The bridge used about 1.2 CPU cores with 2 GB resident, and no child
process was running. While the pass was stuck:

- no step was dispatched;
- no recovery ran;
- plan revisions stayed unassessed;
- a drain restart could not finish, because six factory operations were waiting
  for the stuck pass to record their outcomes.

A forced restart (`marshal daemon restart --now`) cleared it.

The existing watchdog (`watchPass`/`noteStuckPass` in
`web/bridge/factory_health.go`) logged "factory pass is still running after a
pass should have returned" every 5 minutes. It named no work, because
`notePassWork` is called only in the per-item scheduler loop, and this pass was
stuck before that loop. There was no stack to read: the only way to get one is
SIGQUIT, which kills the daemon.

The log also shows passes regularly holding one item for 5+ minutes (four
items on 2026-12-21), and a 5h40m hang on 2026-12-17.

## Design

- **D1 — every step is named.** `tick` records the name of each step before it
  runs it (`notePassWork("step <name>")`). The closure loop and the scheduler
  loop record `"<loop> item <id>"`. The stuck-pass warning and health then name
  the step.
- **D2 — slow steps are logged.** Each named step and each per-item visit is
  timed. Anything over `factoryPassSlowStep` (30s) is logged at Info:
  `"webbridge: factory pass step was slow" step=<name> for=<duration>`.
- **D3 — a stack dump when a pass is stuck.** The first time a pass's stuck
  warning fires, at 5 minutes, the bridge writes `pprof.Lookup("goroutine")`
  with debug=2 to `<factory state>/stuck-pass/<start RFC3339 basic>.txt`. It
  keeps the newest 10 dumps and deletes older ones. Health serves the latest
  path as `stuckDump`. A failed write is logged and doesn't stop the
  watchdog.
- **D4 — the bridge restarts itself.** When a pass has run for
  `factoryPassRestartAfter` (15 minutes), the controller asks the fleet for a
  forced restart of the running build. This is the path `marshal daemon restart
  --now` takes, `fireSelfRestart(…, forced=true)`, with the reason "the factory
  pass was stuck for 15m". It is forced and not a drain, because a drain waits
  for the stuck pass (see Context). Workers reattach after it, as after any
  restart.
- **D5 — at most 2 self-restarts per rolling hour.** Each restart's time is
  appended to `<factory state>/stuck-pass/restarts.json` before it is
  requested, so the cap holds across processes.
  - Past the cap, the bridge doesn't restart. Health reports
    `scheduler: "stuck"` with `lastError` "the factory pass has been stuck for
    <d>; it restarted itself <n> times this hour, so a person must look: see
    <dump>".
  - `"stuck"` joins the closed scheduler vocabulary. The Studio shows it as it
    shows `stopped`: a blocking health error.
- **D6 — the restart is a seam.** `FactoryController.SetSelfRestart(func(reason string))`
  is installed by `Fleet.SetFactoryController`. A controller without it only
  dumps and reports, which is what tests and embedded uses get.

## Decisions and trade-offs

- A per-step context deadline was rejected: it can't stop a CPU-bound loop,
  and that is what today's hang looked like.
- A systemd `WatchdogSec` was rejected: it's Linux-only, and launchd has no
  equivalent.
- Running items concurrently, so that one slow item doesn't block the rest, is
  its own plan (`factory-concurrent-pass`).

## Assumptions

- 15 minutes is long enough that a legitimately slow pass is never restarted.
  The longest pass that returned in the 2026-12-21 log took 5–10 minutes.
- Two restarts an hour cost at most two sets of interrupted agent turns, and
  their workers recover the same way they do after a deliberate restart.

## Non-goals

- Fixing the cause of the 2026-12-21 hang. The dump will show it next time, and
  the state-size plans (`factory-hot-set`, `factory-list-summaries`,
  `factory-journal-deltas`, `factory-round-records-trim`) shrink the work a pass
  does.
- An on-demand stack-dump endpoint.
- Changes to the drain coordinator.

## Acceptance

- A stuck pass names its step in the log and in health.
- It writes one dump at 5 minutes, and requests one forced restart at 15
  minutes.
- A third stuck pass in the same hour restarts nothing, and reports `stuck`.
- Unit tests drive all of this with the controller's injected clock and
  `passWatchAfter` seam, without sleeping.
