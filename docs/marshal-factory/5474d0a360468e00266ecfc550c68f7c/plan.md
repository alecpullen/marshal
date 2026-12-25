# Reviewers run commands in a throwaway sandbox

**Goal.** A verify session's command that Marshal cannot admit runs where its changes are discarded, instead of being refused.

**Spec.** [docs/reviewer-sandbox/feature-spec.md](../feature-spec.md) (B1 to B9).

**Base commit.** `173367e09` on `main`.

**Non-goals.** No change to Act, to Ask without verify, to the container backend, to `internal/extagent`, to the wire types, or to a command
that is admitted today.

**Assumptions.**
- `evaluateShellInput` (`internal/tools/policy/evaluation.go`) refuses a verify session through `verifyShellAdmits`, before the deny and
  confirm rules are read.
- `ShellInput` is captured once by `toolSet.commandAttempt` (`internal/tools/native/command.go`), is part of the fingerprint, and is what
  `Authorizer.Evaluate` and `BeginTool` analyse. `internal/extagent/permit.go`, watch samples (`internal/app/app.go`) and `shell.sudo` build
  their own.
- `JobManager.runJob` builds the `CommandRequest` of every managed command. `sandbox.Restricted` runs it.
- `factoryWorkers.Execute` calls `verifyReviewerCheckoutHead` before a review's prompt. A parked implementer keeps its checkout.
- CI's Linux machines may have no usable bubblewrap. Tests that start it skip there and say why; the rest do not need it.

## Contracts

```go
// internal/tools/policy

// ShellInput gains, last:
	// Contain says the caller can run this command in the throwaway sandbox,
	// and will when the evaluation says Contained. Only Marshal's own shell
	// tools set it: anyone else would run the command for real.
	Contain bool

// Evaluation gains, last:
	// Contained allows the command only inside the throwaway sandbox.
	Contained bool

// Contained reports whether the admitted command must run in the sandbox. It
// is the answer of BeginTool's own evaluation, not of the earlier one.
func (adm *Admission) Contained() bool

// verifyContains reports whether a command verify refuses may run contained:
// in.Shell.Input.Contain is set and no operation publishes or changes the
// environment (reviewer sandbox B1, B2).
func verifyContains(in Input) bool

// internal/tools/native

// CommandRequest gains:
	// Contain runs the command in the throwaway sandbox. A runner that cannot
	// answers ErrCannotContain and starts nothing.
	Contain *Containment

// Containment is what a contained command needs besides its directory.
type Containment struct {
	Workspace string   // the checkout, whose changes are discarded
	Keep      []string // folders whose changes are kept
	Hide      []string // Marshal's own data and config folders
}

var ErrCannotContain = errors.New("this command needs the throwaway sandbox, which is not available here")

// ContainingRunner is a CommandRunner with the throwaway sandbox.
type ContainingRunner interface {
	// CanContain tries the sandbox once on workspace and remembers the answer.
	CanContain(workspace string) bool
}

// internal/sandbox/throwaway.go

// throwawayArgs is the bubblewrap command line before the command itself. It
// reads no state but its arguments, so its order can be tested.
func throwawayArgs(p throwawayPlan) []string

type throwawayPlan struct {
	Dir, Workspace, Home string
	Keep, Hide, Sockets  []string
	Packages             []packageMount
}

type packageMount struct{ From, To string }

// packageMounts pairs each node_modules the implementer's checkout has with
// its place in workspace (B8).
func packageMounts(workspace string) []packageMount
```

The implementer's checkout is named in the reviewer checkout's git directory, in the file `marshal-packages`: one absolute path. No pull request
can commit a file there.

## Task 1 — The sandbox

**Goal.** The restricted runner can run one command contained.

**Files.** `internal/tools/native/runner.go`, the file that declares `CommandRequest`, `internal/sandbox/throwaway.go`,
`internal/sandbox/throwaway_linux.go`, `internal/sandbox/throwaway_other.go`, `internal/sandbox/restricted.go`,
`internal/sandbox/container.go`, `internal/sandbox/passthrough.go`, `internal/sandbox/throwaway_test.go`.

**Steps.**
1. Add the types. `execRunner`, `Container` and `Passthrough` answer `ErrCannotContain` for a non-nil `Contain`, before anything starts.
2. Write `throwawayArgs` in exactly this order. Later mounts sit on top of earlier ones, so the order is the design:

   ```
   --ro-bind / /   --dev /dev   --proc /proc
   --overlay-src HOME --tmp-overlay HOME
   --tmpfs /run   --tmpfs /tmp   --tmpfs /var/tmp
   --tmpfs H              for each Hide, and for ~/.ssh ~/.gnupg ~/.config/gh ~/.local/share/keyrings
   --ro-bind /dev/null S  for each socket not already under a hidden folder
   --overlay-src WORKSPACE --tmp-overlay WORKSPACE
   --overlay-src FROM --tmp-overlay TO    for each package mount
   --bind K K             for each Keep
   --unshare-net --unshare-pid --unshare-ipc --new-session --die-with-parent --chdir DIR
   ```

   Then comes the shell line `shellCommand(restrictedWrapCommand(…))` builds. Leave out a folder that is missing or is a symbolic link.
   Leave out the home overlay when the home folder is `/`.
3. `Sockets` are the absolute paths in `/proc/net/unix` that exist. Drop `SSH_AUTH_SOCK`, `DBUS_SESSION_BUS_ADDRESS` and `XDG_RUNTIME_DIR` from
   the environment.
4. A `Keep` folder must be a real directory, after resolving links equal to itself, and neither hold nor be the workspace, the home folder,
   `/` or `/tmp`. One inside the workspace must also not be reached through a link. Any other is left out.
5. `packageMounts` reads `marshal-packages`. For each folder with a tracked `package.json`, at most 50, mount the other checkout's
   `node_modules` when it is a real directory, this checkout has none, and every tracked `pnpm-lock.yaml`, `package-lock.json`, `yarn.lock` and
   `bun.lock` has the same bytes in both. Any doubt means no mount.
6. `CanContain` is false off Linux and without `bwrap` on the path. Else it runs `true` through the full argument list, with 5 seconds, and
   keeps the answer for the life of the runner.
7. A contained run reports `Backend: "throwaway"`, `NetworkIsolated` and `FilesystemIsolated` in its `SandboxMeta`. Timeout, cancel, output
   and `OnStart` go through `executeCommand` as they do now.

**Tests.** Pure: `TestThrowawayArgsOrder`, `TestThrowawayLeavesOutLinks`, `TestKeepRefusesWideFolders`, `TestPackageMounts` (same lockfile,
changed lockfile, already installed, linked `node_modules`, no file), `TestOtherRunnersRefuseContain`.
With bubblewrap: `TestThrowawayDiscardsWrites` (a new file, an edit and `rm -rf` of a tracked folder), `TestThrowawayKeepsKeep`,
`TestThrowawayHidesSockets` (a listener in the home folder and one in a hidden folder cannot be reached), `TestThrowawayHasNoNetwork`,
`TestThrowawayCancelStopsEverything` (a child that called `setsid` is gone too).

**Verify.** `go test ./internal/sandbox ./internal/tools/native` passes.

**Commit.** `reviewer-sandbox: task 1 — the sandbox` with `Plan-step: 1`.

## Task 2 — The decision

**Goal.** A verify session's refused command is allowed contained, and is run that way.

**Files.** `internal/tools/policy/shell_types.go`, `internal/tools/policy/evaluation.go`, `internal/tools/policy/verify.go`,
`internal/tools/policy/admission.go`, `internal/tools/policy/verify_grant_test.go`, `internal/tools/native/command.go`,
`internal/tools/native/jobs_manager.go`, `internal/tools/native/command_test.go`, `internal/agent/prompts.go`, `internal/agent/execute.go`.

**Steps.**
1. In `evaluateShellInput`, when `verifyShellAdmits` refuses and `verifyContains` is true, remember it and go on. Also take this way for the
   earlier "no analysed operations" refusal of a verify session. After the explicit deny rules and `matchShellConfirm`: when a deny matched,
   deny as today; when a confirm rule matched, answer the verify refusal; else return `DecisionAllow` with `Contained`, keeping the reasons.
   Nothing after that point is read for a contained command.
2. `BeginTool` keeps `ev.Contained` on the `Admission`. Refuse with `ErrStaleAdmission` when the proof's own evaluation differed, so
   `Authorization` keeps it too.
3. `commandAttempt` sets `ShellInput.Contain` for `shell.run` and `test.run` when the runner is a `ContainingRunner` and answers true for the
   workspace. Ask it only in a verify session. `cloneShellInput` carries the field.
4. The launch passes `Admission.Contained()` to `runJob`, which fills `CommandRequest.Contain`. `Keep` is the session's scratch roots, `TMPDIR`,
   and `<workspace>/.marshal/ui-shots` when `pathIgnoredByRepo` says it is ignored; create that last one first. `Hide` is Marshal's data and
   config folders as `internal/app` resolves them.
5. Append to a contained command's result, on its own line: `note: ran in a throwaway sandbox with no network; changes to the checkout and the home folder were discarded.`
   In the settled result of a background job too.
6. In `interactionDirective`, the verify text replaces "as long as what they write stays out of the tracked files: caches, the temporary
   directory and ignored paths are fine" with "and one that writes elsewhere runs in a throwaway sandbox where the machine has one: it has no
   network and its changes are discarded". The rest of the sentence stays true.

**Tests.** `TestVerifyContainsWhatItRefused` (a table: `node --version`, `node --test x`, `awk`, a repository script with `rm -rf "$d"`,
`sed -i`, `cp a b`), `TestVerifyNeverContains` (`git push`, `npm i -g x`, `sudo x`, a denied and a confirmed command),
`TestAdmittedStaysUncontained` (`go test ./x`), `TestNoContainFlagKeepsTheRefusal` (every row of the first table, with today's message),
`TestActIsNeverContained`, `TestAdmissionCarriesContained`, `TestContainedCommandNeverRunsOutside` (a runner that says it can and then
answers `ErrCannotContain`), `TestContainedResultSaysSo`. In `internal/extagent`: `TestExternalAgentIsNeverContained`.

**Verify.** `go test ./internal/tools/... ./internal/agent/... ./internal/extagent/... ./internal/app/...` passes.

**Commit.** `reviewer-sandbox: task 2 — the decision` with `Plan-step: 2`.

## Task 3 — The factory

**Goal.** Reviewers have the packages and know about the sandbox.

**Files.** `web/bridge/factory_workers.go`, `web/bridge/factory_prompts.go`, `web/bridge/factory_review_packages.go`,
`web/bridge/factory_review_packages_test.go`, the prompt tests, `AGENTS.md`, `docs/ARCHITECTURE.md`.

**Steps.**
1. In `Execute`, after `verifyReviewerCheckoutHead`, write `marshal-packages` in the reviewer checkout's git directory, by a temporary file and
   a rename. It names the checkout of the item's newest implementer of the same approval, when that agent is on this host and the folder
   exists; else remove the file. An error is logged and never fails the review. Skip it for a workspace agent and for an external one.
2. In `factoryReviewerVerifyPrompt`, after "run directly in Ask mode.", add: "A command Marshal cannot check first runs in a throwaway sandbox:
   no network, and its changes are discarded, so do in one command what must happen together." Leave the external reviewer's text alone.
3. Say in both documents what the sandbox is, that it needs bubblewrap 0.11, and what happens without it.

**Tests.** `TestReviewNamesTheImplementersPackages`, `TestReviewPackagesFileIsRemovedWhenGone`, `TestReviewPackagesFailureIsNotAFailure`,
`TestReviewerPromptNamesTheSandbox`, `TestExternalReviewerPromptUnchanged`.

**Verify.** `go test ./web/...` passes.

**Commit.** `reviewer-sandbox: task 3 — the factory` with `Plan-step: 3`.

## Final verification

1. `gofmt -l cmd internal web` prints nothing, `go vet ./...` is clean, `GOOS=darwin go vet ./internal/sandbox` compiles or fails only for cgo,
   and `go test ./internal/... ./cmd/... ./web/...` passes.
2. On a machine with bubblewrap 0.11, run the tests that need it and say in the report that they ran and were not skipped.
