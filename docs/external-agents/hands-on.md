# The hands-on run

Date: 2026-12-01. Plan 2's hands-on run, task 13 of
[the plan](plans/2026-12-01-ea-2-studio-plan.md). The executor wrote this page
and did not run it: no external agent was installed on its machine. You run it,
and you write down what it saw.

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

## What it costs

A handful of short turns on the Claude you signed in to, one on Gemini, and one
daemon restart. Nothing is left behind outside the project you started the
agents in, except what Settings › Agents wrote: the entries in the user config,
`agent-projects.json`, and the key store. Row 13's undo is **Remove** in
Settings › Agents.

## After the run

Write the results into this table. A row that fails is fixed, or recorded in
[live-check.md](live-check.md) when it is about the agent rather than about
Marshal. Do not edit a row to match what happened.
