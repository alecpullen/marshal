# Multi-host factory 3: repositories travel as bundles

Factory: `key: multi-host-factory-3`, `needs: [multi-host-factory-2]`, `notAlongside: []`.

A host's mirror of a repository is fed by git bundles from the home's mirror,
and a worker's result comes back to the home as a bundle that the home
verifies and pushes from its own mirror. No forge credential leaves the home,
and a host needs no route to the forge.

- **Design:** [design.md](../design.md), H3.
- **Authored against:** `main` at `144ce73e5`.
- **Executed as:** one commit per task,
  `multi-host-factory-3: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move. Plan
2 has merged: read `factoryHost` and the publish split.

## Findings

1. **Mirrors.** Each repository has a mirror under `state/repos`
   (`mirrorDirForSource`, `disk.go:104`). It is fetched with the forge
   credential (`factoryFetchBase`, `factory_workers.go`) and guarded by
   `mirrorMutex`. Checkouts are cut from it.
2. **Publishing.** `factoryGit.publish` (`factory_git.go:527`) checks that
   the branch is clean and owned, compares the remote head with the expected
   head, refuses a head that does not descend from the published one, and
   pushes. After plan 2 this is "produce the result, then the home pushes".
3. **Git bundles** (`git bundle create` and `verify`, `git fetch` from a
   bundle file) carry exactly the objects needed between named bases and
   heads, and verify that the prerequisites exist on the receiving side.
4. **Repository size.** Marshal's `.git` is about 330 MB, so a full first
   bundle is a one-off cost per host and repository.

## Decisions

1. **To a host.** Before a host is asked to spawn or resume against a
   commit, the home makes sure the host's mirror has it.
   - The host reports the tips it has for the repository.
   - The home sends a bundle of what is missing between those tips and the
     commits the operation needs, or a full bundle if the host has nothing.
   - The host verifies the bundle and fetches it into its mirror.
   - Bundles are streamed, bounded by a size limit (`bundleLimit`, 2 GiB by
     default), and checksummed.
2. **From a host.** "Produce the result" returns:
   - the head;
   - the tree;
   - a bundle of the commits from the base the home named up to that head.

   The home verifies that the bundle's prerequisites are commits it has, and
   that the head is in the bundle and descends from the base. It then fetches
   it into its mirror and pushes from there, with the same expected-remote
   checks as today.
3. **Locally, nothing travels.** The local host's mirror is the home's
   mirror, and its result is read in place. The bundle path runs only for a
   peer host, but every rule in Decision 2 is checked for both.
4. **Agents' own remote.** A host's checkout has its mirror as `origin`, as
   now. An agent's own `git fetch` reaches only what the mirror holds.
5. **Refusal.** A bundle that fails verification, or that names a head the
   item did not produce, is refused. The effect's outcome says why, and
   nothing is pushed.

## Non-goals

- Running anything on a peer. Plan 4 calls these operations over the
  network. This plan builds and tests them between two directories on one
  machine.
- Sharing objects between repositories.

## Contracts

- The tips report, bundle offer and bundle result types used by
  `factoryHost`.
- `bundleLimit` as a host setting.

## Tasks

1. **Tips and bundles to a host.** Implement Decision 1, between a "home"
   mirror and a "host" mirror in two temporary directories.
   - Tests: `TestHostMirrorGetsOnlyWhatItLacks`,
     `TestFirstBundleIsFull`, `TestOversizeBundleIsRefused`.
2. **Results from a host.** Implement Decisions 2 and 5.
   - Tests: `TestResultBundleIsVerifiedAndPushedFromTheHome`,
     `TestResultNotDescendingFromTheBaseIsRefused`,
     `TestResultWithAForeignHeadIsRefused`.
3. **Locally.** Implement Decision 3, and show the local publish unchanged.
4. **Documentation.** Mark H3 done in `docs/multi-host-factory/design.md`.

## Verification

`CGO_ENABLED=1 go test ./web/...`, `go vet ./web/...` and `gofmt -l web`.
