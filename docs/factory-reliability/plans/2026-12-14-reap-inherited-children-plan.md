# Reap the children a re-exec inherits

**Goal**: after webbridge re-executes itself in place, no child of the previous image stays a zombie.

**Base**: `c4fa8588fdca142db96d179eaec03b2481490ad2`. **Design**: [Factory reliability](../README.md), finding 4.

**Scope and assumptions**: Linux and macOS. The re-exec keeps the process ID (`execSelf`, `syscall.Exec`, in `cmd/webbridge/main.go`; the generation launcher's exec in `internal/daemon/generation_launcher.go`). Children the previous image started are still this process's children after the exec. The new image's `os/exec` handles only know about processes it started itself, so the old ones are never waited for. On strix, 43 `<defunct> marshal` processes were left this way.

## Task 1: reproduce it in a test

**Files**: a new test in `cmd/webbridge` next to the existing re-exec tests (search for `execSelf`).

- [ ] Write a test helper process that starts a short-lived child, then re-executes itself with an argument telling the new image to report its own zombie children (read from `/proc/self/task/*/children` on Linux, or by trying a non-blocking wait for any child on both platforms). Assert that, without the fix, the exited child is still reported. Skip on platforms where the helper cannot run, and say why in the skip message.

## Task 2: reap what is inherited

**Files**: `cmd/webbridge/main.go`, possibly a small new file for the reaper beside it.

- [ ] Before the re-exec, record the process IDs of the children this image started and has not waited for, so the new image knows they are not its own `os/exec` children. Pass them in a way the existing re-exec already uses for state (environment or a file in the state directory). Do not add a new command-line flag to the unit.
- [ ] In the new image, start a reaper early in startup that waits for exactly those process IDs, without blocking, and keeps waiting for any that are still running until they exit. Do not use a wait-for-any-child loop, because that would steal exits from the new image's own `os/exec` children.
- [ ] Log at debug level how many inherited children were reaped.
- [ ] Make the test from task 1 pass, and add a test that a child the new image starts itself is still waited for normally by its own handle.

## Verify

Run the new tests and the existing re-exec and drain tests in `./cmd/webbridge` and `./internal/daemon`. On a development box, re-exec a daemon that has run agents and check `ps --ppid <pid>` shows no defunct entries. Commit each task separately.
