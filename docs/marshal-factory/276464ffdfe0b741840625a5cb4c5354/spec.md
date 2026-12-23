# An external agent can start in an isolated worktree

## What happened

Starting Claude Agent from the Studio in an ordinary git project is refused with "Runs
on this machine only; this project's agents run in a workspace", although the project
has no workspace.

Two different things are called a workspace:

- The composer's *Workspace* chip chooses between the project's own checkout
  (`Project`) and a git worktree on this machine (`Isolated worktree`). It opens on
  `Isolated worktree` in every project that can have one.
- A container workspace is set in a project's settings. An external agent cannot run in
  one (external agents D4).

`NewWorkModel._inWorkspace` reads the chip and takes a worktree for a container. The
bridge does not: `checkSpawnAgent` refuses only a container workspace, and an external
agent is meant to have a worktree when the project can have one
(`docs/external-agents/README.md`).

## Decisions

- **D1.** The composer does not refuse an external agent because of the *Workspace*
  chip. A start in an isolated worktree is sent as it is for Marshal's own agent.
- **D2.** A project whose settings name a container workspace is still refused, by the
  bridge, with its own sentence (`agent_workspace`). The composer shows that sentence
  as the start's failure and keeps the draft.

## Not in scope

Renaming the chip, and running external agents in containers.
