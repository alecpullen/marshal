# Threads can see branches and pull requests

## Why

On 25 December 2026 a thread was asked to plan the rest of some pricing work. It could not tell whether a branch was merged, and asked the
person. The branch had been merged for four weeks, and the project's own git said so.

A thread reads code and history but runs no commands and has no network. That stays. But its tools see only the checked-out branch, and here
that branch was 49 commits behind `main`. So it also read old code without knowing. Nothing it has can look up a pull request. Four trial drafts
were refused with "repository is not registered", and it never told the person to connect the project.

## Decisions

- **G1. History, files and search work on any branch or commit** the project's repository already has, not only the one checked out.
- **G2. It can ask about branches:** which one is checked out, how far it is ahead of and behind the default branch, whether a branch is
  merged into it, and when the repository last fetched. Nothing is fetched and nothing is changed.
- **G3. It can look up a branch's or a number's pull requests** in its own projects, with their state, branches, head and link. The daemon
  asks the forge with the project's own connection. The thread never sees a credential and cannot name another repository.
- **G4. It knows whether a project is connected,** and as which repository id. When it is not, the thread says so before it writes plans,
  and names the place: Settings › Connections.
- **G5. It checks the branch first.** When the checkout is behind the default branch, the thread reads the default branch and says so.
- **G6. The same for every runner.** An external agent in a thread gets the same tools, and T17's limits hold for them.

This adds one line to T16's table in `docs/marshal-threads/feature-spec.md`: a thread may read its projects' branches and pull requests.

## Not now

Fetching, reading a pull request's comments, diff or checks, and these tools outside threads.

## Acceptance

In a project checked out on a merged branch, a thread asked "is this branch merged?" answers yes and names the pull request, without asking the
person.
