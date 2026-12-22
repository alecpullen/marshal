# Factory worker temp space — spec

## Problem

On 2026-12-21 ML-04 (`7ec559e8…`) parked at 11:20Z with `worker_failed`:
"synthesizer reported an incomplete turn: … re-running package verification
after disk exhaustion broke the link step". `/tmp` on this host is a 63G tmpfs
and was 80% full. The space was 168 stale `/tmp/go-build*` work directories,
21G in total, plus other leftovers. Go removes its work directory when a build
exits normally, but a `go build`/`go test` killed mid-run (a worker stopped, a
turn cancelled or stalled, a daemon restart) leaves it behind. Factory workers
are host processes that inherit the daemon's environment
(`web/bridge/fleet.go` `newRuntime`, `Child{MarshalBin}` with nil `Env`, so
`os.Environ()`), so every worker's builds write to the shared `/tmp` and nothing
ever reclaims what the killed ones leave.

Freeing the stale directories and sending `retry` got the item moving again. A
person could only do that by working out what had happened.

## Requirements

- R1 Every factory worker host process gets its own temp root,
  `<stateDir>/tmp/<agentId>/`, outside the checkout so a restack never sees it
  (see `factory-restack-merged-branch`). It is created at spawn, mode 0700, and
  `TMPDIR` and `GOTMPDIR` point at it in the child's environment. Other agents
  and project children are unchanged. Container agents keep their own `/tmp`.
- R2 The temp root is removed when the worker's runtime ends for good: on park,
  on stop or stop_worker, and on item close or discard. A re-executed daemon
  that reattaches to a live worker keeps its root.
- R3 At daemon start, and hourly, remove any `<stateDir>/tmp/<id>` whose agent
  is unknown or has no live runtime. Also remove `go-build*` directories directly
  under the system temp dir that are older than 6h and not referenced by any
  process's cwd or open files; skip this on platforms where that can't be
  checked. Log what was removed and how many bytes.
- R4 A worker turn that ended incomplete, or a run error, whose text names disk
  exhaustion (`no space left on device`, `ENOSPC`, "disk exhaustion"/"disk full"
  in a synthesizer reason) first runs the R3 sweep and that worker's own temp
  cleanup, then is re-dispatched within the existing `factoryStallRetryLimit`
  budget, journalled as `stall_retry` with cause "disk full". After the budget it
  is `worker_failed` with a reason that names the full filesystem and how much
  space is free.
- R5 No wire or stored-field change; journals replay unchanged.

## Acceptance

- A spawned factory worker's environment has `TMPDIR` and `GOTMPDIR` under
  `<stateDir>/tmp/<agentId>`; a non-factory agent's doesn't.
- After park, stop or close, the directory is gone; a reattached worker keeps it.
- The sweep removes orphan roots and old unreferenced `go-build*` directories,
  and leaves fresh or in-use ones.
- A fake turn reporting "no space left on device" is retried once after a
  sweep, and after the budget is `worker_failed` naming the filesystem.
