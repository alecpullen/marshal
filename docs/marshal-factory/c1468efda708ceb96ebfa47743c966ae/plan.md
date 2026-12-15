# Trusted roots for a path that does not exist yet, and the other Mac-only test failures

**Goal**: a new project's root that does not exist yet is accepted when it would sit under a trusted root, even when that trusted root is reached through a symlink.

**Base**: `c4fa8588fdca142db96d179eaec03b2481490ad2`. **Design**: [Factory reliability](../README.md), finding 6.

**Scope and assumptions**: `ValidateProjectRoot` in `web/bridge/http.go` and its callers. No change to which roots are trusted.

## Background

`ValidateProjectRoot` resolves the candidate root with `filepath.EvalSymlinks` and falls back to the unresolved path when that fails. It always fails for a path that does not exist yet, such as a folder a new blank project or clone is about to create. The trusted bases themselves are resolved. On macOS `/tmp` is a symlink to `/private/tmp`, and `TMPDIR` usually sits under `/var`, which is a symlink to `/private/var`. So a new project under the temporary directory is compared unresolved against a resolved base and refused as "outside the trusted-roots allow-list". A symlinked home directory has the same problem on any platform.

This is why six tests in `web/bridge/newproject_test.go` fail on a Mac (for example `TestAnExistingFolderIsRegisteredAsItIs` and `TestACloneRunsInTheBackgroundAndRegistersWhenDone`), and why `TestConflictCancelSharedAndRestartJourney` in `internal/app` fails with `TMPDIR=/tmp/...` but passes with `TMPDIR=/private/tmp/...`. Check whether that last test goes through this function. If it fails for a different reason, note it and leave it alone.

## Task 1: resolve the nearest existing ancestor

**Files**: `web/bridge/http.go`, a new focused test file in `web/bridge`.

- [ ] Write failing tests first, using a temporary directory with a symlink created by the test (do not rely on the host's `/tmp` layout):
  - A path that does not exist yet, under a symlinked trusted base, is accepted.
  - A path that does not exist yet and escapes the base through `..` is refused.
  - A path that does not exist yet under a symlink pointing outside every base is refused.
- [ ] When the candidate does not exist, walk up to its nearest existing ancestor, resolve that, and rejoin the remaining components after cleaning them. Refuse a remainder that contains `..` after cleaning.
- [ ] Keep the error message naming the trusted roots.

## Task 2: the Mac-only failures pass

- [ ] Run `go test ./web/bridge -run 'TestABlankProject|TestAClone|TestAFailedClone|TestANewProject|TestAnExistingFolder|TestARootBeingMade'` on macOS with the default `TMPDIR` and confirm they pass. If any still fails, find out why and fix it in this plan only if the cause is the same trusted-root check.

## Task 3: a socket test that fits macOS's path limit

**Files**: `cmd/marshal/main_test.go`, near the test's listen call.

`TestTheCommandResolvesOverARealSocket` fails on main on macOS before it tests anything. It binds a unix socket under the test's temporary home, and that path is longer than macOS's 104-byte limit for socket paths, so the bind fails with "invalid argument".

- [ ] Bind the test's socket in a short directory the test creates and removes, in the same way other socket tests in the repository already keep their paths short. Search for an existing helper before writing one. Point the code under test at that socket through whatever override it already accepts.
- [ ] Confirm the test passes on macOS with the default `TMPDIR` and on Linux.

## Verify

Run `./web/bridge` with a short `TMPDIR` and with the default `TMPDIR`, then `go vet ./web/...`. Commit each task separately.
