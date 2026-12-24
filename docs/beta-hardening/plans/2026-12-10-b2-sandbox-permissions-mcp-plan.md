# B2 — Security, sandbox, MCP, file & snapshot safety

- **Goal:** Fix restricted-sandbox `ulimit` clamping against `RLIMIT_NOFILE`, enforce `shell.run`/`test.run` permission rules and `<dir>/**` scoping for `file.write` approvals, eliminate MCP stdio zombie processes and `write`/`Close` deadlocks, prevent orphaned containers and hung `cmd.Wait()` pipes, fix `file.write`/`applyFilePatches`/symlink/mtime file-safety bugs, and pre-validate snapshot restores.
- **Non-goals:**
  - Do **not** alter the user-facing TOML config schema for `[sandbox]` or `[permissions]`.
  - Do **not** touch `internal/agent/`, `internal/llm/`, or `internal/pipeline/` (owned by B1, B3, B4, B5).
- **Assumptions:** C toolchain available (`CGO_ENABLED=1`). Parallel-safe with B1, B3, B4, and B5.
- **Base commit:** `6f933be06`
- **Spec:** [`../spec.md`](../spec.md) §2 Domain B2

## Contracts

### `internal/permissions`

```go
// internal/permissions/rules.go
// permissionMatches("shell.run", "shell") == true
// permissionMatches("test.run", "shell")  == true
// permissionMatches("shell.*", "shell")   == true
// matchGlob(pattern, subject): single '*' never falls back to strings.HasPrefix across '/'.

// internal/permissions/pattern.go
// PatternForApproval(tc) for tc.Name == "file.write" returns "<dir>/**" (or "**" at repo root),
// matching "file.edit" scoping.
```

### `internal/tools/native`

```go
// internal/tools/native/atomic_write.go
// writeFileAtomicContained(path string, data []byte, perm os.FileMode, allowedRoots []string) error
// Resolves symlinks via resolveWriteTarget(path) and verifies the resolved target
// remains inside allowedRoots before creating/renaming the temp file.
```

---

## Task 1: Fix `clampUlimit`, orphaned Docker/Podman containers, and `cmd.WaitDelay` in `internal/sandbox` and `internal/tools/native/runner.go`

- **Goal:** Clamp each restricted-sandbox `ulimit` against its own `RLIMIT_*` resource, clean up cancelled/timed-out containers via `--cidfile` + `rm -f`, use `--mount` instead of `-v` (handling `:` in paths), and set `cmd.WaitDelay` so escaped grandchildren cannot hang `cmd.Wait()`.
- **Files:**
  - `internal/sandbox/restricted_unix.go`
  - `internal/sandbox/restricted_test.go`
  - `internal/sandbox/container.go`
  - `internal/sandbox/container_test.go`
  - `internal/sandbox/execute.go`
  - `internal/sandbox/execute_test.go`
  - `internal/tools/native/runner.go`
  - `internal/tools/native/runner_test.go`
- **Steps:**
  1. In `internal/sandbox/restricted_unix.go`:
     - Replace `clampUlimit(val int, name string)` (`L51-67`) with `clampUlimit(resource int, val int, name string)` querying `syscall.Getrlimit(resource, &rlimit)` (converting `rlimit.Max` to the matching ulimit unit: bytes → KiB for `RLIMIT_AS`, bytes → `ulimitBlockSize()` blocks for `RLIMIT_FSIZE`, raw count for `RLIMIT_CPU` / `RLIMIT_NPROC`; treating `RLIM_INFINITY` as unclamped).
     - Update `restrictedWrapCommand` (`L88-118`) to pass `syscall.RLIMIT_CPU` for `cpu_seconds`, `syscall.RLIMIT_FSIZE` for `file_size_limit`, `rlimitNproc()` (platform helper) for `max_processes`, and `syscall.RLIMIT_AS` for `memory_limit_mb`.
     - Add `TestClampUlimitUsesMatchingResourceNotNofile` in `restricted_test.go` asserting `MemoryLimitMB = 512` (`524288` KiB) is NOT clamped down to a small `RLIMIT_NOFILE`.
  2. In `internal/sandbox/container.go`:
     - In `(*Container).Run` (`L73-117`) and `buildArgsWithEnv` (`L204-240`):
       - Pass `--init` and `--cidfile <temp-cidfile>` (or unique `--name marshal-sbx-<hex>`) to `<runtime> run --rm ...`.
       - When `ctx.Err() != nil` after `executeCommand` returns, read the CID/name and run `<runtime> rm -f <cid>` with a fresh 5-second timeout context so `dockerd`/`podman` stops and deletes the container instead of leaving it mutating `:rw` workspace files.
       - Replace `-v <workdir>:<workdir>:rw` (`L229`) with `--mount type=bind,src=<resolvedWorkdir>,dst=<resolvedWorkdir>` (resolving symlinks cleanly).
     - Add `TestContainerRunCleansUpContainerOnCancel` and `TestContainerBuildArgsHandlesColonInWorkdir` in `container_test.go`.
  3. In `internal/sandbox/execute.go` (`L37-70`) and `internal/tools/native/runner.go` (`L100-128`):
     - Set `cmd.WaitDelay = 2 * time.Second` before `cmd.Start()`, and treat `exec.ErrWaitDelay` as an expected cancellation cleanup outcome when `ctx.Err() != nil`.
     - Add `TestRunCmdDoesNotHangWhenGrandchildKeepsStdoutOpen` in `internal/tools/native/runner_test.go` and `TestExecuteCommandWaitDelayWithEscapedGrandchild` in `internal/sandbox/execute_test.go`.
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/sandbox/... ./internal/tools/native -run 'TestClampUlimit|TestContainer|TestExecuteCommand|TestRunCmd'` — all pass.
- **Commit:** `bh-2: task 1 — fix restricted ulimits, container cancel cleanup, and cmd.WaitDelay`

---

## Task 2: Fix `shell.run` permission rule matching, `file.write` approval scoping, and `matchGlob` separator safety

- **Goal:** Make `shell.run`/`test.run`/`shell.*` permission rules govern normalized `"shell"` evaluations, scope `file.write` "always allow" patterns to `<dir>/**`, and stop single `*` from matching across `/`.
- **Files:**
  - `internal/permissions/rules.go`
  - `internal/permissions/pattern.go`
  - `internal/permissions/rules_test.go`
  - `internal/permissions/permissions_test.go`
  - `internal/tools/policy/policy_test.go`
- **Steps:**
  1. In `internal/permissions/rules.go`:
     - In `permissionMatches(rulePermission, toolPermission)` (`L126-143`): add symmetry so `(rulePermission == "shell.run" || rulePermission == "test.run" || rulePermission == "shell.*") && toolPermission == "shell"` returns `true` (and `"file.edit"` ↔ `"file.write_patch"` remains consistent).
     - In `matchGlob(pattern, subject)` (`L43-60`): remove the `strings.HasSuffix(norm, "*")` → `strings.HasPrefix` fallback that allowed single `*` to match across `/` (only `**` via `matchDoublestar` matches across `/`; preserve exact shell-command prefix globs like `git *` by matching space-separated command patterns without crossing path separators on file paths, or check existing shell glob tests in `rules_test.go` and `policy_test.go` to keep intentional shell prefix patterns working while preventing path-separator traversal on file subjects).
  2. In `internal/permissions/pattern.go` (`L18-56`):
     - Add a `tc.Name == "file.write"` branch alongside `"file.edit"` / `"file.write_patch"`: parse `"path"` from `tc.Args`, extract `filepath.Dir`, return `dir + "/**"` (or `"**"` when at root), never `"*"`.
  3. Add unit tests in `internal/permissions/rules_test.go` and `permissions_test.go`:
     - `TestEvaluateShellRunDenyRuleMatchesNormalizedShell`: verifies `{Permission: "shell.run", Pattern: "rm *", Action: ActionDeny}` and `{Permission: "shell.*", ...}` block `PermissionForTool("shell.run")` (`"shell"`).
     - `TestPatternForApprovalFileWriteScopesToDir`: verifies `file.write` on `pkg/foo/bar.go` yields `pkg/foo/**`, not `*`.
     - `TestMatchGlobSingleStarDoesNotCrossSlash`: verifies `*.go` does not match `a/b.go` and `*` does not match `a/b`.
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/permissions/... ./internal/tools/policy/...` — all pass.
- **Commit:** `bh-2: task 2 — enforce shell.run rules, scope file.write approvals, and tighten matchGlob`

---

## Task 3: Fix MCP stdio zombie processes, `write`/`Close` mutex deadlock, and `readLoop` duplicate-ID hang

- **Goal:** Reap every MCP stdio child with `cmd.Wait()`, eliminate the `c.mu` deadlock between `write()` and `Close()`, close pipes on startup errors, and prevent duplicate response IDs from hanging `readLoop`.
- **Files:**
  - `internal/tools/mcp/client.go`
  - `internal/tools/mcp/client_test.go`
- **Steps:**
  1. In `internal/tools/mcp/client.go`:
     - Add `writeMu sync.Mutex` separate from `c.mu`, and track a `waitDone chan struct{}` closed by a single goroutine running `c.cmd.Wait()` after `c.cmd.Start()` succeeds.
     - In `Start` (`L98-145`): close `stdin` if `StdoutPipe()` fails, and close both `stdin` and `stdout` if `c.cmd.Start()` fails.
     - In `write` (`L224-236`): check `c.err` and snapshot `stdin := c.stdin` under `c.mu`, release `c.mu`, then serialize `fmt.Fprintf(stdin, "%s\n", data)` under `c.writeMu` so `Close()` never blocks on a wedged `write`.
     - In `Close` (`L147-175`): read `stdin`, `stdout`, `cmd`, `waitDone` under `c.mu` while setting `c.err = ErrClientClosed`; outside `c.mu`, close `stdin` and `stdout`, kill `cmd.Process`, wait for both `c.wg.Wait()` and `<-waitDone` up to `mcpShutdownTimeout`.
     - In `readLoop` (`L255-261`): look up and `delete(c.pending, res.ID)` under `c.mu`, then send with `select { case ch <- res: default: }` so duplicate response IDs never block `readLoop`.
  2. In `internal/tools/mcp/client_test.go`, add tests:
     - `TestClientCloseReapsChildProcess`: starts a real subprocess (e.g. `cat` or test helper), closes client, verifies `waitDone` completes (`cmd.ProcessState != nil`, no zombie).
     - `TestClientCloseDoesNotDeadlockOnBlockedWrite`: fills stdin pipe against a non-reading child, initiates `write` concurrently, calls `Close()`, and asserts `Close()` returns well before timeout.
     - `TestClientReadLoopIgnoresDuplicateResponseID`: sends two responses with the same ID and verifies `readLoop` continues processing subsequent requests and shuts down cleanly.
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/tools/mcp -run 'TestClient'` — all pass.
- **Commit:** `bh-2: task 3 — reap MCP child processes, decouple write lock from Close, and guard readLoop sends`

---

## Task 4: Fix `file.write` backup wipe, partial `applyFilePatches` cleanup, CRLF corruption, symlink TOCTOU, mtime check, and snapshot pre-validation

- **Goal:** Protect user files from backup loss, partial multi-file patch leaks, mixed-CRLF corruption, symlink write escapes, older-mtime overwrites, and half-applied snapshot restores.
- **Files:**
  - `internal/tools/native/file.go`
  - `internal/tools/native/atomic_write.go`
  - `internal/tools/native/file_test.go`
  - `internal/snapshot/service.go`
  - `internal/snapshot/service_test.go`
- **Steps:**
  1. In `internal/tools/native/file.go`:
     - In `fileWriteTool` (`L1275-1297`): after `writeFileAtomic` succeeds, merge/update the target entry in a fresh copy of `ws.Backup()` instead of overwriting `ws.StoreBackup` with a 1-element slice.
     - In `fileWriteTool` (`L1203-1208`): remove blanket `\n` → `\r\n` rewriting so `file.write` writes exact requested bytes.
     - In `applyFilePatches` (`L894-932, 978-982, 1037-1071`):
       - Record newly created files (`!fileExists`) in `backups` (`Exists: false`) so `/undo` removes them on rollback.
       - Always finish `finishDiag` (`defer`) and return committed file evidence via `finalize` alongside the write error when file `k > 1` fails.
       - Only normalize line endings within replaced hunks when the replaced original hunk itself used `\r\n`, preserving mixed-line-ending files.
     - In `checkFileRead` (`L574-579`): change `info.ModTime().After(write.At)` to `!info.ModTime().Equal(write.At)` so older-mtime external reverts (`git checkout`, `tar -xf`) are caught.
  2. In `internal/tools/native/atomic_write.go` (`L36-40, 118-142`):
     - Add containment check (`writeFileAtomicContained` or root parameter on `writeFileAtomic`) verifying that the resolved path returned by `resolveWriteTarget(path)` stays inside allowed workspace root(s) before creating/renaming the temp file.
  3. In `internal/snapshot/service.go` (`restoreSnapshotToWorkTree`, `L1007-1121`):
     - Add an upfront validation pass over all `entries` checking supported file modes (rejecting `160000` gitlinks before touching disk), contained paths, `Lstat` symlink checks, and blob readability; capture a safety snapshot before applying in-place writes when the worktree is dirty so mid-restore failures leave a recoverable point.
  4. Add regression tests:
     - `TestFileWritePreservesExistingBackups` and `TestFileWritePreservesExactMixedLineEndings` in `file_test.go`.
     - `TestApplyFilePatchesPartialFailureFinalizesEvidenceAndBackups` and `TestCheckFileReadDetectsOlderMtimeRevert` in `file_test.go`.
     - `TestWriteFileAtomicRejectsEscapingSymlinkTarget` in `file_test.go`.
     - `TestRestoreSnapshotPreValidatesBeforeMutatingWorktree` in `internal/snapshot/service_test.go`.
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/tools/native -run 'TestFileWrite|TestApplyFilePatches|TestCheckFileRead|TestWriteFileAtomic'` and `CGO_ENABLED=1 go test -race -count=1 ./internal/snapshot -run 'TestRestore'` — all pass.
- **Commit:** `bh-2: task 4 — harden file.write, applyFilePatches, atomic write containment, and snapshot restore`

---

## Final Verification

```bash
go vet ./internal/sandbox/... ./internal/permissions/... ./internal/tools/... ./internal/snapshot/...
CGO_ENABLED=1 go test -race -short -count=1 ./internal/sandbox/... ./internal/permissions/... ./internal/tools/policy/... ./internal/tools/patch/... ./internal/tools/registry/... ./internal/snapshot/...
```

Expected outcome: zero vet warnings, zero data races, and all new regression tests pass.
