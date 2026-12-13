# Fast restart 8: a restart takes the installed service's arguments

Factory: `key: fast-restart-8`, `needs: []`, `notAlongside: [fast-restart-3]`.

A daemon restart, by activation or by re-exec, starts the new process with the
arguments in the installed service definition (the systemd unit or the launchd
plist), not the arguments the retiring process was started with. A flag
changed in the unit, such as `--max-concurrent`, then applies at the next
deploy, with no separate service-manager restart that would end every agent.
`marshal daemon status` says when the unit differs from what is running.

- **Design:** [fast-restart.md](../fast-restart.md), R9.
- **Authored against:** `main` at `f26ea6d2c`.
- **Executed as:** one commit per task, `fast-restart-8: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.

## Findings

1. **What happened.** On 12 December, strix's unit was edited from
   `--max-concurrent 8` to `16` and systemd reloaded. Neither restart path
   reads the unit, so the change could only apply through a
   `systemctl --user restart`. That ends every agent, including running
   turns.
2. **Activation.** `activationEntry` (`cmd/webbridge/main.go:827`) builds the
   launch entry's arguments from the retiring process's own executable and
   `args`. `daemon.ActivationEntry`
   (`internal/daemon/generation_launcher.go`, around line 128) only pins
   `--studio-dir`. The launcher rewrites `--marshal-bin` to the pair's own
   `marshal` (`candidateArgs`, line 436).
3. **Re-exec.** A plain restart returns `errReexec{path}`
   (`cmd/webbridge/main.go:1548`), and `main` executes it with `os.Args`
   (lines 920–930).
4. **The unit is already parsed.** `unitProgramArgs`
   (`internal/daemon/conflicts.go`, around line 226) reads a systemd unit's
   `ExecStart` words or a plist's `ProgramArguments`, with the escaping this
   package writes. `Manager.UnitPath` (`internal/daemon/manager.go:84`) names
   an instance's unit file. `LaunchEntry.Argv` (`generation_launcher.go`,
   around line 105) shows the unit's shape: the launcher, `daemon
   launch-generation`, its own flags, `--`, then the webbridge path and its
   service arguments.
5. **Status.** `runDaemonStatus` (`cmd/marshal/daemon.go:1278`) prints the
   service, launcher, generation and drain.

## Decisions

1. **Where arguments come from.**
   - On activation and on re-exec, the daemon reads its instance's installed
     unit. If it is a managed generation unit (its program is this
     instance's launcher and its subcommand is `launch-generation`), the
     service arguments after `--` become the new process's arguments.
   - `--studio-dir` is pinned as today, and `--marshal-bin` is rewritten by
     the launcher as today.
   - On re-exec, which does not go through the launcher, the webbridge path
     is the one being executed, and `--marshal-bin` keeps the running pair's
     `marshal`.
2. **When it falls back.** The daemon keeps the retiring process's arguments,
   and logs one warning that names the reason, when:
   - the unit cannot be read or parsed;
   - it is not a managed generation unit;
   - it is for another instance;
   - its arguments fail the launcher's own check.

   A restart never fails because the unit is unreadable.
3. **Validation.** The new arguments must parse with webbridge's own flag
   set before the restart commits. If they do not, the restart uses the old
   arguments and says why. A typo in the unit then cannot take the daemon
   down at the next deploy.
4. **Status.** `marshal daemon status` reads the unit and compares its service
   arguments with the running process's. When they differ, it prints one
   line naming the flags that differ ("the next restart applies:
   `--max-concurrent 16`"). `--json` carries the same, as `pendingArgs`.
5. **Documentation.** `docs/dev-loop.md` and the operator workflow in
   `docs/daemon/durable-restart-drain.md` say:
   - a hand-edited unit flag applies at the next deploy;
   - `systemctl --user restart` is not needed for it, and ends running
     agents.

## Non-goals

- Editing the unit from Marshal. An operator still edits it, or reinstalls
  with `marshal daemon install`.
- Environment changes in the unit. Only the argument list is taken. The
  process keeps its environment, as today.

## Contracts

- `internal/daemon`: a function that returns an instance's installed service
  arguments, if its unit is a managed generation unit, built on
  `unitProgramArgs` and `Manager.UnitPath`.
- `contract` or `daemon.Status` JSON: `pendingArgs`, a list of
  `{flag, running, installed}`.

## Tasks

1. **Reading the installed arguments.** Implement the reader and Decision 2's
   fallbacks.
   - Tests: `TestInstalledArgsFromASystemdUnit`,
     `TestInstalledArgsFromALaunchdPlist`,
     `TestUnmanagedUnitFallsBack`, `TestUnreadableUnitFallsBack`,
     `TestOtherInstanceUnitIsNotUsed`.
2. **Activation and re-exec use them.** Implement Decisions 1 and 3.
   - Tests:
     - `TestActivationTakesTheUnitsMaxConcurrent`;
     - `TestReexecTakesTheUnitsArguments`;
     - `TestStudioDirStaysPinned`;
     - `TestReexecKeepsTheRunningMarshalBin`;
     - `TestBadUnitArgumentsKeepTheOldArguments`;
     - extend the launcher fixture that `docs/dev-loop.md` describes
       (`scripts/test.sh full ./internal/daemon -run
       'DrainLauncher|Generation|Unit|Plist'`) with a unit edited between two
       activations.
3. **Status.** Implement Decision 4.
   - Tests: `TestStatusNamesArgumentsTheNextRestartApplies`,
     `TestStatusIsQuietWhenTheUnitMatches`.
4. **Documentation.** Implement Decision 5 and mark R9 done in
   `fast-restart.md`.

## Verification

`CGO_ENABLED=1 go test ./cmd/... ./internal/daemon/...`, the launcher fixture
above, `go vet ./...` and `gofmt -l .`.
