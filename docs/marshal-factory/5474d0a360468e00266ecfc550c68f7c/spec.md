# Reviewers run commands in a throwaway sandbox

## Why

A factory reviewer works in Ask mode with the verify grant: it may run a check as long as nothing in the checkout changes. Marshal
decides that by reading the command. What it cannot read, it refuses. On 25 December 2026, across the 17 reviewer checkouts on disk,
53 of 645 commands were refused. 29 of those had `node` in them, down to `node --version`. All 5 runs of
`scripts/ui-shots.sh` were refused, because a clean-up line in it removes a path held in a variable. The review prompt tells
reviewers to run that script.

Teaching the reader more programs does not end this: `node x.mjs` can do anything. So a command it cannot admit runs where whatever it
does is thrown away.

## Decisions

- **B1. What runs there.** A shell command from a session in Ask mode with the verify grant that today's rules refuse because they
  cannot analyse it, or because it writes, deletes or restores files. A command they admit runs as it does today.
- **B2. What stays refused:** publishing, changing the machine's environment, `sudo`, the catastrophic list, and anything a deny or
  confirm rule names.
- **B3. What the sandbox is.** The disk is read-only. The checkout and the home folder look writable, and every change to them is gone
  when the command ends. There is no network and no view of other processes.
- **B4. What it hides.** Marshal's own data and config folders, SSH, GnuPG and GitHub credentials, keyrings, and every local socket. With
  only a read-only disk, a command could still call the Marshal daemon through its socket.
- **B5. What is kept:** files written to the session's own temp and scratch folders, and `.marshal/ui-shots` when the repository ignores
  it, so the pictures can be opened afterwards.
- **B6. The reviewer is told.** The result says the command ran in a throwaway sandbox with no network.
- **B7. It is never faked.** The sandbox needs Linux with bubblewrap 0.11 or newer, tried once when it is first needed. Without it, today's
  refusals stand. A command meant for the sandbox never runs outside it.
- **B8. Installed packages.** A reviewer's checkout has no `node_modules`. The sandbox shows it the ones in the implementer's checkout, when
  the lockfiles are the same. They are mounted, never copied.
- **B9. External agents are unchanged.** They run their own commands, so Marshal cannot put those in the sandbox.

## Not now

A decision model that approves commands, a macOS sandbox, running admitted commands in the sandbox too, and Act mode.

## Tried first

On Fedora with bubblewrap 0.12, on real reviewer checkouts: the refused Argos test passed 7 of 7 in 1 second, `ui-shots.sh --review` made
its pictures in 7 seconds, `vitest` started from the implementer's packages, a command that deleted `app` and `web` left the checkout as it
was, and the daemon's socket could not be reached.

## Acceptance

- A reviewer runs `node --test`, `awk` and `scripts/ui-shots.sh --review` without a refusal, and the checkout is still clean.
- On a machine without bubblewrap, every decision is the one made today.
