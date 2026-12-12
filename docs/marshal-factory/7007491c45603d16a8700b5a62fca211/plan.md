# B14 — Repo intelligence, LSP, diagnostics, retrieval & SDD plans hardening

- **Goal:** Fix all four P0 crash/hang/leak bugs in LSP, diagnostics, and SDD plans (`readMessage` negative/unbounded `Content-Length` panic, empty diagnostics command panic, `sddplans.DraftPath` infinite loop on long goals, and `SymbolQuery` out-of-root file read / `hover` leak), fix LSP JSON-RPC error swallowing, `handleServerRequest` pipe deadlock, `pending` map leaks, and `Workspace.DidWrite` vs `DocumentSymbols` races, fix `SemanticSource` TOCTOU and `cosine` `NaN`/`Inf` sorting, fix `Scanner.walk` symlinked root bug, and clean up `commands`, `sddplans`, `contextpack`, `repo`, `capture`, and `history` edge cases.
- **Non-goals:**
  - Do **not** alter `internal/agent/runner.go` mid-turn `PinFiles` wiring (already owned by B3).
  - Do **not** change `web/bridge/` or `app/`.
- **Assumptions:** C toolchain available (`CGO_ENABLED=1`, required for tree-sitter in `internal/repo`). Every new test uses `internal/testenv.Run(m)` or `t.TempDir()`.
- **Base commit:** `6f933be06`
- **Spec:** [`../spec.md`](../spec.md) §2 Domain B14

## Contracts

No new cross-package exported interfaces are required. `internal/lsp/client.go` adds an unexported `maxLSPMessageBytes = 64 << 20` frame bound and carries JSON-RPC `error` payloads through its internal pending-response struct.

---

## Task 1: Harden `internal/lsp` (`readMessage` bounds, JSON-RPC errors, async server requests, `SymbolQuery` containment & `Workspace` serialization)

- **Goal:** Prevent panics/OOM on bad `Content-Length`, enforce workspace containment in `SymbolQuery`, propagate JSON-RPC errors, prevent `readLoop` pipe deadlocks and `pending` leaks, serialize document open/change/close notifications, and clean up `manager.go` init/shutdown/wait edges.
- **Files:**
  - `internal/lsp/client.go`
  - `internal/lsp/client_test.go`
  - `internal/lsp/symbols_query.go`
  - `internal/lsp/symbols_query_test.go`
  - `internal/lsp/workspace.go`
  - `internal/lsp/workspace_test.go`
  - `internal/lsp/adapters.go`
  - `internal/lsp/adapters_test.go`
  - `internal/lsp/manager.go`
  - `internal/lsp/manager_test.go`
- **Steps:**
  1. **`internal/lsp/client.go`:**
     - `readMessage` (`L100-126`): match `"content-length:"` case-insensitively in `trimHeader`; validate `length >= 0 && length <= maxLSPMessageBytes` (`64 << 20`) and reject missing/negative/oversized `Content-Length` with an error before `make([]byte, length)`.
     - `readLoop` (`L136-160`): include `Error json.RawMessage` in the decoded response struct and send a `{result, err}` value on `ch` so JSON-RPC error responses make `Client.Request` return a non-nil error instead of `(nil, nil)`.
     - `readLoop` (`L149`, `L179-208`): dispatch `c.handleServerRequest` asynchronously (with a bounded worker/semaphore or goroutine cancelled on `Client.Close`) so writing a response to a full stdin pipe never blocks `readLoop` from draining stdout.
     - `Client.Request` (`L211-225`): marshal the request before inserting `c.pending[id] = ch`, and delete `c.pending[id]` if `c.writeMessage` returns an error.
     - `Client.Diagnostics` (`L283`): return a defensive copy (`slices.Clone`) instead of aliasing the internal slice.
  2. **`internal/lsp/symbols_query.go` (`resolve` `L344-354`, `hover` `L520-535`):**
     - Validate `req.Path` at the start of `resolve` using symlink-aware workspace containment (`repo.Canonical` / `filepath.EvalSymlinks` + `filepath.Rel(resolvedRoot, resolvedTarget)` rejecting `".."` / `"../..."`). Return `"not found"` / refusal for any path outside `r.root` before calling `readSourceLine` or sending `textDocument/hover`.
  3. **`internal/lsp/workspace.go` (`L63-93, 152`) & `adapters.go` (`L14-36`):**
     - Serialize per-URI `didOpen`/`didChange`/`didSave`/`didClose` notifications (e.g., per-URI mutex or ordered send queue) so concurrent `DidWrite` calls cannot deliver out-of-order versions or `didChange` ahead of `didOpen`.
     - Coordinate `SymbolAdapter.DocumentSymbols` with `Workspace` (do not send `didClose` for a URI that `Workspace` currently holds open).
     - In `Workspace.settle` (`L152`) and `Manager.WaitReady` (`manager.go:242`), replace `time.Sleep` with `select { case <-ctx.Done(): ... case <-timer.C: }`.
     - In `Manager.startProcess` (`manager.go:290-298`), call `client.Close()` if `Initialize` returns an error.
  4. Add tests:
     - `client_test.go`: `TestReadMessageRejectsNegativeAndOversizedContentLength`, `TestClientRequestPropagatesJSONRPCError`, `TestClientRequestCleansPendingOnWriteError`, `TestReadLoopServerRequestDoesNotDeadlockPipe`.
     - `symbols_query_test.go`: `TestSymbolQueryRejectsOutOfRootPathAndHover`.
     - `workspace_test.go` / `adapters_test.go`: `TestWorkspaceDidWriteSerializesVersions`, `TestDocumentSymbolsDoesNotCloseWorkspaceOpenDoc`.
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/lsp/...` — all pass.
- **Commit:** `bh-14: task 1 — harden LSP framing, error propagation, async responses, SymbolQuery containment, and Workspace sync`

---

## Task 2: Fix diagnostics panic, `sddplans.DraftPath` infinite loop, `retrieval` races/`NaN`, and `repo` scanner/symbols/gitinfo bugs

- **Goal:** Eliminate the `diagnostics` empty-command panic and `sddplans.DraftPath` infinite loop, fix `SemanticSource` cache-generation TOCTOU and `cosine` `NaN`/`Inf` ordering, and fix `Scanner.walk` symlinked root, `headerSignature` bounds, `sddplans.Scaffold`/`Discover`, and `gitinfo` relative `gitdir:` paths.
- **Files:**
  - `internal/diagnostics/checkers.go`
  - `internal/diagnostics/checkers_test.go`
  - `internal/sddplans/sddplans.go`
  - `internal/sddplans/scaffold.go`
  - `internal/sddplans/sddplans_test.go`
  - `internal/sddplans/scaffold_test.go`
  - `internal/retrieval/semantic.go`
  - `internal/retrieval/retrieval.go`
  - `internal/retrieval/semantic_test.go`
  - `internal/retrieval/retrieval_test.go`
  - `internal/repo/scanner.go`
  - `internal/repo/scanner_test.go`
  - `internal/repo/symbols.go`
  - `internal/repo/symbols_test.go`
  - `internal/repo/gitinfo/gitinfo.go`
  - `internal/repo/gitinfo/gitinfo_test.go`
- **Steps:**
  1. **`internal/diagnostics/checkers.go` (`Check`, `L55-76`):**
     - If `len(parts) == 0`, return `"", nil` (treating an empty/whitespace configured command as disabled instead of panicking on `parts[0]`).
     - Support quoted tokens (or avoid splitting `{package}` paths containing spaces by substituting `{package}` into already-split template args rather than running `strings.Fields` after substitution).
  2. **`internal/sddplans/sddplans.go` (`L69-80, 148, 188-205`) & `scaffold.go` (`L63-75`):**
     - In `DraftPath`: cap `slug` to 80 ASCII characters (trimming any trailing `"-"`), and in the collision loop (`L199-204`), return `path, nil` on `os.IsNotExist(err)`, return `"", err` immediately on any other `os.Stat` error (`ENAMETOOLONG`, `EACCES`, `ENOTDIR`), and bound `n` (e.g., `n <= 10000`).
     - In `Scaffold` (`scaffold.go:63-75`): call `assertPlansInsideRepo(repoRoot, dir)` before creating/writing files.
     - In `Discover` (`sddplans.go:69-80`): skip symlinked `.md` entries (`d.Type()&os.ModeSymlink != 0`).
     - In `completedCount` (`sddplans.go:148`): propagate `CompletedTasks()` error into `LedgerErr` instead of discarding it.
  3. **`internal/retrieval` (`semantic.go:53-131`, `retrieval.go:28-42`):**
     - In `SemanticSource.vectors`: move `s.db.ChunkGeneration(s.projectID)` inside `s.mu.Lock()` so concurrent `Retrieve` calls cannot stamp stale `cacheGen`/`cacheN` over newer loaded rows.
     - In `cosine`: guard `res := dot / (math.Sqrt(na) * math.Sqrt(nb))` with `if math.IsNaN(res) || math.IsInf(res, 0) { return 0 }`.
  4. **`internal/repo` (`scanner.go:94, 128-134`, `symbols.go:146`, `gitinfo.go:95-106`):**
     - In `Scanner.walk`: reset `s.skipped = 0` at entry (`L94`), and check `if rel == "." { return nil }` **before** `if entry.Type()&os.ModeSymlink != 0` (`L128`) (or resolve symlinked `config.Root` via `filepath.EvalSymlinks` before `WalkDir`) so a symlinked repo root walks normally instead of returning 0 files.
     - In `headerSignature` (`symbols.go:146`): guard `start := node.StartByte(); if end < start || int(end) > len(source) { ... }` before slicing `source[start:end]`.
     - In `gitinfo.go:95-106`: resolve relative `gitdir:` values against `filepath.Dir(gitPath)` (not process CWD).
  5. Add tests:
     - `checkers_test.go`: `TestCheckerEmptyCommandDoesNotPanic`, `TestCheckerPreservesSpacesInPackagePath`.
     - `sddplans_test.go` / `scaffold_test.go`: `TestDraftPathLongGoalDoesNotLoop`, `TestScaffoldRejectsEscapingPlansDir`, `TestDiscoverSkipsSymlinkedPlan`.
     - `semantic_test.go` / `retrieval_test.go`: `TestCosineNaNAndInfReturnZero`, `TestSemanticSourceVectorsConcurrentNoGenerationRegression`.
     - `scanner_test.go` / `gitinfo_test.go`: `TestScannerWalksSymlinkedRoot`, `TestGitInfoResolvesRelativeGitdirAgainstRepo`.
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/diagnostics/... ./internal/sddplans/... ./internal/retrieval/... ./internal/repo/...` — all pass.
- **Commit:** `bh-14: task 2 — fix diagnostics panic, DraftPath hang, retrieval races/NaN, and repo scanner/gitinfo bugs`

---

## Task 3: Fix `commands`, `contextpack`, `capture`, and `history` edge cases

- **Goal:** Fix UTF-8 byte slicing in `/rename`, `/` root handling in `/export`, structural `IsVolatile` ordering and `MergeMemories` ordering in `contextpack`, `capture/darwin.go` temp-file TOCTOU, and `history.ListGenerations` ignored error.
- **Files:**
  - `internal/commands/commands.go`
  - `internal/commands/commands_test.go`
  - `internal/contextpack/builder.go`
  - `internal/contextpack/builder_test.go`
  - `internal/capture/darwin.go`
  - `internal/capture/darwin_test.go`
  - `internal/history/render.go`
  - `internal/history/render_test.go`
- **Steps:**
  1. In `internal/commands/commands.go`:
     - At `L626-628` (`/rename`): truncate `title` on a rune boundary (`strutil.Truncate(title, 200, false)` or `[]rune` slice) instead of `title[:200]`.
     - At `L866` (`/export`): check root containment using `filepath.Rel(wdResolved, targetResolved)` (instead of `wdResolved + string(filepath.Separator)` which produces `"//"` at `/`), and walk upward to the nearest existing ancestor when calling `EvalSymlinks` so exports into new nested subdirectories succeed while staying confined to `WorkingDir`.
  2. In `internal/contextpack/builder.go` (`L160-176, L317`):
     - In `buildPackFromSections`, sort `!IsVolatile(s.Kind)` sections strictly ahead of `IsVolatile(s.Kind)` sections (then by `Priority`) so a volatile section can never affect `RenderStable` budget regardless of its numeric `Priority`.
     - In `MergeMemories` (`L317`), include `SectionSessionSummaries` in `beforeKinds` so re-merging memories preserves `Memory` (15) ahead of `SessionSummaries` (16).
  3. In `internal/capture/darwin.go` (`shoot`, `L47-58`): replace `os.CreateTemp` + `os.Remove` with `os.MkdirTemp("", "marshal-capture-*")` (`0700`) + `defer os.RemoveAll(dir)` + `filepath.Join(dir, "capture.png")`.
  4. In `internal/history/render.go` (`ListGenerations`, `L37`): handle or propagate error from `database.GenerationTurnCount(g.ID)` rather than discarding it silently.
  5. Add tests:
     - `commands_test.go`: `TestRenameTruncatesMultibyteUTF8Cleanly`, `TestExportRootAndNestedDir`.
     - `builder_test.go`: `TestVolatileSectionAlwaysSortsAfterStable`, `TestMergeMemoriesPreservesSessionSummaryOrder`.
     - `darwin_test.go`: `TestShootUsesPrivateTempDir`.
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/commands/... ./internal/contextpack/... ./internal/capture/... ./internal/history/... ./internal/agent -run TestPromptPrefixStableAcrossSteps` — all pass.
- **Commit:** `bh-14: task 3 — fix commands UTF-8/export, contextpack volatile ordering, capture temp dir, and history error handling`

---

## Final verification

```bash
CGO_ENABLED=1 go build ./cmd/marshal
CGO_ENABLED=1 go test -race -count=1 ./internal/lsp/... ./internal/diagnostics/... ./internal/sddplans/... ./internal/retrieval/... ./internal/repo/... ./internal/commands/... ./internal/contextpack/... ./internal/capture/... ./internal/history/...
go vet ./internal/lsp/... ./internal/diagnostics/... ./internal/sddplans/... ./internal/retrieval/... ./internal/repo/... ./internal/commands/... ./internal/contextpack/... ./internal/capture/... ./internal/history/...
gofmt -l internal/lsp internal/diagnostics internal/sddplans internal/retrieval internal/repo internal/commands internal/contextpack internal/capture internal/history
```

Expected: build succeeds, zero race reports, `go vet` and `gofmt -l` produce no output.
