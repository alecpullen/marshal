# A project's process follows the daemon's build

## The problem

After a daemon update, each project's shared `marshal acp` process keeps running the build
it started on. The restart sweep asks the process whether it is stale. The process answers
by looking at its own executable, and it now runs from a private copy of its build under
the daemon's state directory (`gen/<pair>/marshal`), which an update never changes. It says
"a new marshal build" only once that copy is deleted, usually an update or more later.

So a new feature that needs the project's process does not work after an update. Seen live:
project Recall answered `project_recall_unsupported` (HTTP 501) on a daemon that had it,
because the project's process was one build behind, idle, with no reason to restart.

## Decisions

- **P1.** The daemon decides whether a project's process is on an older build. It compares
  the digest in the process's own record with the digest of the binary a restart would run.
  Fleet agents with a process of their own already work this way.
- **P2.** A difference adds the reason "a new marshal build" to what the process answered,
  once, and before any other reason. The process's own answer still counts.
- **P3.** Everything after that is unchanged: a busy process waits, a watched one waits for
  a quiet moment, a new build that cannot start is refused, sessions are told and resumed.
- **P4.** When either digest is unknown, the process's own answer decides alone. Versions are
  not compared: a restart must never repeat because two names differ.

## Acceptance

1. An idle project process whose record names another build is restarted by the next sweep,
   although it says it is current.
2. After that restart, the next sweep does nothing.
3. A busy one is kept, and the daemon's status names the reason and what it waits for.
