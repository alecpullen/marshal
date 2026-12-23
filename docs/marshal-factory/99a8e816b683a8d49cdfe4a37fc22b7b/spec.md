# The durable-restart tests leave their agents running

Status: draft for review, 2026-12-24.

## Problem

The four `TestDurableDrain*` tests in `cmd/webbridge` start a real daemon, which starts real agent processes. An agent
is started in a process group of its own so that it survives a daemon restart (fast restart, R1). The fixture's
cleanup kills only the daemon, so the agents stay. One run of the four tests on main at `9e0074a05` left five.

Most of them exit after the ten idle minutes `--orphan-after` allows: 66 left by repeated runs all did. A rarer kind
does not. On 2026-12-24 a development machine had 44, up to two days old, holding 1.9 GB of memory. All of them were
separate agents (`a-<hash>.sock`) on the instance's original binary. Repeated runs did not produce that kind, so why
those stayed is not known. An agent with work in progress is kept on purpose, and that is the likely reason.

The runs also leave a folder in `/tmp`, holding only `xdg-data/containers`. A command the daemon started is still
writing there when the fixture removes the folder.

## Decisions

- **D1.** The fixture's cleanup kills the daemon's whole process group, then every agent the daemon recorded, and
  waits until each is gone. The folder is removed after that.
- **D2.** The cleanup is registered before the daemon starts, so a daemon that never answers is stopped too.
- **D3.** An agent that is still running five seconds after it was killed fails the test.
- **D4.** Nothing outside the test fixture changes. The orphan rule is right for every case that could be reproduced.

## Non-goals

Changing `--orphan-after` or what counts as an agent's work; removing folders and processes left by earlier runs.

## Acceptance

After any of the four tests ends, passing or failing, no process and no `/tmp/marshal-e2e-*` folder of that run is left.
