# The hands-on run

Date: 2026-12-01. Plan 2's hands-on run, task 13 of
[the plan](plans/2026-12-01-ea-2-studio-plan.md), and plan 3's, task 10 of
[the registry plan](plans/2026-12-01-ea-3-registry-plan.md). The executors wrote
this page and did not run it: no external agent was installed on their machines.
You run it, and you write down what it saw.

It is the Studio's counterpart of plan 1's [live-check.md](live-check.md), and
the two are read together. That page drives the engine from a Go test against
one real agent; this one drives the Studio a person uses — Settings, the
composer, the thread, Needs you, the TUI and a browser on another machine — so
what a test cannot show (a header, a question, a refusal where the work starts)
is checked where it happens.

## Before you start

- **Claude, installed as [live-check.md](live-check.md#claude) says.** The
  adapter without its own copy of the Claude CLI, and `claude` signed in by
  running it yourself:

  ```
  npm install -g --omit=optional @agentclientprotocol/claude-agent-acp
  claude
  ```

  Rows 1 to 10 and 12 to 13 use it.
- **A daemon running this build**, with the Studio built and served
  (`scripts/dev-daemon.sh`; the build itself is in `AGENTS.md`). Rows 1 to 10 and
  12 to 13 run there.
- **For row 11**: Gemini CLI, macOS, and `scripts/dev-sign.sh` (`docs/dev-loop.md`).
  The row is the macOS run plan 2's task 14 could not make.
- **For rows 14 to 25**, the registry itself: a network reaching
  `https://cdn.agentclientprotocol.com/`, `shasum -a 256` (or `sha256sum`), an
  OpenCode already on `PATH` (plan 2's evidence ran 1.18.18), a second host in
  `fleet.toml` behind the daemon's tunnels, and either a proxy you can watch or
  `lsof`/`ss`, for the requests. Rows 15 and 25 want macOS and Linux both, and
  row 20 a filesystem small enough to fill — a `tmpfs` or a loop device, not the
  disk you work on.

## Before the table: what is not yet known

The live check has not been run either, so no agent has been shown to ask before
it acts. A catalog row belongs there only when rows 3 and 5 of
[live-check.md](live-check.md) pass for it, and all four — Claude Agent, Codex,
Gemini CLI and OpenCode — are offered pending that check. Rows 1 to 10 below are
written for Claude. If a live-check row fails for an agent, that is a result: it
is recorded there, and the catalog is corrected. This page is not adjusted to
match.

## The table

Every cell starts at `not run`. Fill one per row: `pass`, `fail`, or `not run`
with the reason, and in the last column the words the Studio or the daemon
printed, verbatim.

| # | what the row checks | result | what it saw (verbatim) |
|---|---|---|---|
| 1 | Settings › Agents finds Claude under *On this machine*, and adds it in two presses — its row, then **Add** | not run | not run |
| 2 | Signed out of `claude`, **Test** says it needs signing in, and names `claude` and the host. Signed in, the same Test says it is signed in | not run | not run |
| 3 | With `claude` renamed away, the row says **Needs attention**, a start is refused, and **no other copy runs**: `ps` shows no `claude` process | not run | not run |
| 4 | The first start in a project asks; **Not now** keeps the draft; **Allow and start** starts one agent, not two | not run | not run |
| 5 | The thread's header names Claude Agent. An edit shows a diff; a command shows its output; an ask is answered in the thread and in Needs you | not run | not run |
| 6 | Ask mode refuses a write. A denied command is refused in Act | not run | not run |
| 7 | Stop stops it. Restarting the daemon resumes it | not run | not run |
| 8 | The TUI, opened on it from the fleet, names it | not run | not run |
| 9 | A recipe in a project whose default is Claude runs on Marshal's own | not run | not run |
| 10 | The same from a browser on another machine, through the proxy, with the header naming the host | not run | not run |
| 11 | Gemini with a key set in Settings runs from an **installed** daemon, with nothing exported, and the keychain does not ask. Rebuild unsigned and restart: it asks, once. Set up `scripts/dev-sign.sh` and rebuild twice: it does not ask the second time. With `agent_keys = "file"` it never asks. The key is in no log, no config file and no `ps` | not run | not run |
| 12 | At 390 pixels, Settings › Agents and the question fit | not run | not run |
| 13 | Removing the agent: its thread still reads, and a new turn is refused by name | not run | not run |
| 14 | Opening Settings › Agents, then the `Browse agents` sheet, makes no request — watched with a proxy or `lsof`. **Show the registry** makes one | not run | not run |
| 15 | goose installs from the registry on macOS and on Linux, **Test** answers it, and a turn runs in Act. `shasum -a 256` of a fresh download agrees with the checksum the sheet showed | not run | not run |
| 16 | OpenCode installs beside the one already on `PATH`, and the two are told apart | not run | not run |
| 17 | Claude cannot be installed, and says why | not run | not run |
| 18 | Pulling the network during a download leaves nothing under `<data dir>/agents/<id>` | not run | not run |
| 19 | Quitting the daemon during a download, then installing again | not run | not run |
| 20 | A nearly full disk is refused before downloading | not run | not run |
| 21 | An update, a turn on it, going back, and a turn on that | not run | not run |
| 22 | Editing the installed program is noticed | not run | not run |
| 23 | From a browser, installing on another host puts it there and not here | not run | not run |
| 24 | A second press while one is installing | not run | not run |
| 25 | At 390 pixels the sheet and its confirmation fit | not run | not run |

## Notes on the rows

Rows 3, 4, 5 and 13 are the ones that decide what happens next: row 3 is D8's
promise that Marshal never runs a copy of `claude` it was not given, row 4 is
D5's permission where a person starts work, row 5 is the thread's own reading of
an external agent, and row 13 is D3's rule that no other agent takes over. A
failure there is a result, not a broken check: it is recorded with the line the
Studio printed, and the code is fixed before plan 3 is read as standing on it.

Rows 6 to 10 are findings rather than pass or fail — how a refusal reads, whether
a resume comes back, and what the TUI and a second machine say — and rows 11 and
12 are the two the plan could not check from Linux and from a desk.

Row 9 asks for a recipe because automations do not resolve a project's agent:
they run on Marshal's own whatever the project's default is
(`TestAutomationsIgnoreTheProjectsAgent`).

Rows 14 to 25 are plan 3's. Rows 18, 19, 22 and 23 are the ones that decide: the
first two are its promise that a download which does not finish leaves nothing,
row 22 is that a program changed under Marshal is said rather than hidden, and
row 23 is that an install lands on the host whose Settings are open and nowhere
else. Rows 14 and 25 are findings rather than pass or fail — what a screen that
is only drawn asks for, and what fits at 390 pixels — and row 20 needs a disk
made nearly full on purpose.

Two things are read while you are in the sheet rather than checked by a row of
their own: the words about the checksum never say "verified" or "safe" (row 15's
detail is where they are), and an install in flight can be cancelled, which is
the press beside the meter row 24 finds disabled.

## What it costs

A handful of short turns on the Claude you signed in to, one on Gemini, and one
daemon restart. Nothing is left behind outside the project you started the
agents in, except what Settings › Agents wrote: the entries in the user config,
`agent-projects.json`, and the key store. Row 13's undo is **Remove** in
Settings › Agents.

Plan 3's rows download more: goose's archive is about 49 MB on `darwin-aarch64`
(its evidence), installed on two platforms and updated once, plus OpenCode's and
whatever row 18 abandons. What they leave behind is under
`<data dir>/agents/` — versions the rows do not go back from, and the registry
cache — and rows 14 to 25 end with **Remove** on each agent they installed, or
`rm -rf "<data dir>/agents/<id>"`.

## After the run

Write the results into this table. A row that fails is fixed, or recorded in
[live-check.md](live-check.md) when it is about the agent rather than about
Marshal. A row in 14 to 25 that fails is fixed, or recorded in the plan's own
verification when it is about what the plan promised. Do not edit a row to match
what happened.
