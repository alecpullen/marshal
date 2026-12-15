# Deploy from a worktree publishes the Studio and the right version

**Goal**: `scripts/dev-daemon.sh --studio` run from any checkout or worktree publishes the Studio where the running daemon serves it, and the binaries it stages report the commit they were built from.

**Base**: `c4fa8588fdca142db96d179eaec03b2481490ad2`. **Design**: [Factory reliability](../README.md), finding 5.

**Scope and assumptions**: `scripts/dev-daemon.sh`, its fixture test `scripts/dev-daemon-drain_test.sh`, and `docs/dev-loop.md`. No change to how the daemon reads its Studio directory or to the release build.

## Background

On strix the daemon's unit names `--studio-dir ~/projects/marshal/share/marshal/studio`, the main checkout. Deploys are built from `~/projects/marshal/.marshal/worktrees/deploy-main` so they do not disturb the sessions working in the main checkout. `--studio` builds into the worktree's own `share/marshal/studio` (the `flutter build web` line near the script's `studio` block), so the served Studio is not updated, and the operator has to copy it across by hand.

The staged binaries also reported `dev+0d070978429a+dirty`: the main checkout's commit and modified state, not the worktree's. Go's version-control stamping found the enclosing repository instead of the nested worktree. Release builds already stamp `main.version` through ldflags (`.goreleaser.yaml`), and `buildinfo.Version` prefers a stamped value.

## Task 1: publish the Studio where it is served

**Files**: `scripts/dev-daemon.sh`, `scripts/dev-daemon-drain_test.sh`.

- [ ] Write the failing fixture case first: a fake daemon whose status names a Studio directory outside the checkout. Running the helper with `--studio` must leave the built files in that directory.
- [ ] Read the served Studio directory from the running daemon's status (the JSON status already carries the unit's arguments, including `--studio-dir`). Build into the checkout's own `share/marshal/studio` as today. If the served directory is a different path, replace its contents with the new build: keep the previous copy beside it under a dated name, and print both paths.
- [ ] If no daemon answers, or it names no Studio directory, keep today's behaviour and say where the build went.

## Task 2: stamp the version from the checkout being built

**Files**: `scripts/dev-daemon.sh`, `scripts/dev-daemon-drain_test.sh`.

- [ ] Compute the version the same way `buildinfo` does for an unstamped build (`dev+` followed by 12 hex characters of the commit, plus `+dirty` when the tree is modified), using git run in the checkout being built, so a worktree reports its own commit.
- [ ] Pass it through the same ldflags variable the release build uses, for both `marshal` and `webbridge`, in the scratch-directory build and the in-place build.
- [ ] Add a fixture case for a worktree nested inside another checkout: the version printed after the build must be the worktree's commit.

## Task 3: document it

**Files**: `docs/dev-loop.md`.

- [ ] Describe deploying from a worktree as a supported path: where the Studio is published, where the previous copy is kept, and which commit the version names.

## Verify

Run `sh scripts/dev-daemon-drain_test.sh` (every case). Commit each task separately.
