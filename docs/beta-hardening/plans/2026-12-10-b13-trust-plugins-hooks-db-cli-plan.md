# B13 — Trust, plugins, hooks, redaction, SQLite DB & CLI hardening

- **Goal:** Close all five P0 security/integrity bugs in trust/plugins/hooks/redaction/skills (hash `.marshal/plugins-lock.json` & `.marshal/plugins/` in `trust.ConfigHashFor`, reject plugin symlinks & invalid lockfile `entry.Name`/local clone sources, preserve `HookRunner` across `reloadAgentRuntime` & reload plugins in `enterTrustedConfig`, fix `redact.Secrets` same-line bypass + $O(K^2)$ recursion, validate `ValidName` in `installBundleDir`), plus make `trust.Store` and `Lockfile.Write` atomic, fix SQLite `Migrate`/`SaveMemoryWith`/`PruneSnapshotsOlderThan`/`DeleteSession` bugs, fix `marshal studio` & `marshal daemon --instance spawn` & `calibrate-tokens` CLI bugs, and harden `export`, `hooks`, and `skills/fetch`.
- **Non-goals:**
  - Do **not** alter `internal/agent/` loop logic (owned by B1/B3) or `web/bridge/` (owned by B8–B11).
  - Do **not** break existing `trust.json` backward compatibility for repos that have no `.marshal/plugins*` files (a repo with only `.marshal/config.toml` must keep its existing `ConfigHashFor` value!).
- **Assumptions:** C toolchain available (`CGO_ENABLED=1`). Every new test uses `internal/testenv.Run(m)` or `t.TempDir()`.
- **Base commit:** `6f933be06`
- **Spec:** [`../spec.md`](../spec.md) §2 Domain B13

## Contracts

### `internal/trust`

```go
// internal/trust/trust.go
// ConfigHashFor covers .marshal/config.toml, .marshal/workspaces/*.toml,
// .marshal/plugins-lock.json, and regular files under .marshal/plugins/.
// Backward compatibility: when only .marshal/config.toml exists (no workspace
// files and no plugin files), the returned hash remains sha256(config.toml) so
// existing trusted repos without plugins do not spuriously re-prompt.
func ConfigHashFor(workingDir string) (string, error)
```

---

## Task 1: Close trust bypass via repo plugins, harden plugin verification/loader/CLI, and fix `HookRunner` wipe on reload

- **Goal:** Cover repo plugins in `trust.ConfigHashFor`/`HasProjectConfig`, enforce `plugins.ValidName` and reject symlinks in plugin hashing/scanning/CLI, preserve `HookRunner` across `reloadAgentRuntime` and load plugins in `enterTrustedConfig`, and make `trust.Store.Save` & `plugins.Lockfile.Write` atomic.
- **Files:**
  - `internal/trust/trust.go`
  - `internal/trust/agents.go`
  - `internal/trust/trust_test.go`
  - `internal/plugins/verify.go`
  - `internal/plugins/loader.go`
  - `internal/plugins/hooks.go`
  - `internal/plugins/mcp.go`
  - `internal/plugins/manifest.go`
  - `internal/plugins/commands.go`
  - `internal/plugins/source.go`
  - `internal/plugins/lockfile.go`
  - `internal/plugins/verify_test.go`
  - `internal/plugins/loader_test.go`
  - `internal/plugins/lockfile_test.go`
  - `internal/plugins/source_test.go`
  - `internal/app/app.go`
  - `internal/app/clienttrust.go`
  - `internal/hooks/runner.go`
  - `internal/hooks/runner_test.go`
  - `cmd/marshal/plugin.go`
  - `cmd/marshal/plugin_test.go`
- **Steps:**
  1. **`internal/trust` (`trust.go:179-216, 260-271, 310-318`, `agents.go:59-72`):**
     - Add helper `pluginFiles(workingDir string) ([]string, error)` collecting `.marshal/plugins-lock.json` (if present) and regular files under `.marshal/plugins/`, sorted deterministically by slash-normalized relative path (hashing only relative path + file bytes — never mtimes/inodes — so a trusted repo re-prompts at most once on upgrade and never re-prompts spuriously; reject symlinks under `.marshal/plugins/` with an error).
     - Include `pluginFiles` in `ConfigHashFor`, `HasProjectConfig`, and `filesFor`. Keep the single-file fast path (`len(files) == 0 && len(plugFiles) == 0`) returning raw `sha256(config.toml)` so existing trusted repos without plugins keep identical hashes.
     - Make `Store.Save` (`trust.go:102-117`) and `AgentProjects.save` (`agents.go:59-72`) atomic (`os.CreateTemp` in same dir, `Chmod(0600)`, `Write`, `Sync`, `Close`, `os.Rename`).
     - In `SetTrust` (`trust.go:260-271`): only treat `os.IsNotExist(err)` as empty records; if `trust.json` exists and fails JSON parsing, return an error instead of silently wiping all trusted projects.
  2. **`internal/plugins` & `cmd/marshal/plugin.go`:**
     - In `HashDir` (`verify.go:24`): reject symlinks (`d.Type()&os.ModeSymlink != 0`) with an error instead of silently skipping them!
     - In `ScanPlugin` (`loader.go:29`, `hooks.go:31`, `mcp.go:31`, `manifest.go:27`, `commands.go:45`): verify each read file is a non-symlink regular file confined inside the plugin directory (using `os.OpenRoot` or `Lstat` component check).
     - Validate `plugins.ValidName(entry.Name)` in `LoadStore` (`loader.go:72`), `runPluginRemove` (`cmd/marshal/plugin.go:177`), and `updateOne` (`cmd/marshal/plugin.go:393`).
     - In `ValidateCloneSource` (`source.go:69-76`) / `updateOne` (`cmd/marshal/plugin.go:354`): enforce workspace-containment (or reject plain local paths lacking a remote scheme) on plain local `entry.Source` paths, not only `file://` URLs.
     - In `runPluginUpdate` (`cmd/marshal/plugin.go:320, 336-340`): iterate over `slices.Clone(lf.Plugins)` so `lf.Write`'s in-place `sort.Slice` cannot skip or revisit plugins. Make `Lockfile.Write` (`lockfile.go:77`) atomic (`os.CreateTemp` + `os.Rename`).
  3. **`reloadAgentRuntime` `HookRunner` & `enterTrustedConfig` (`internal/app/app.go:3072-3079`, `clienttrust.go:167-179`, `internal/hooks/runner.go:108-117`):**
     - In `reloadAgentRuntime` (`app.go:3072-3079`), move `if rt.State.Trusted() && len(cfg.Hooks.Entries) > 0 { newRunner.HookRunner = hooks.NewRunnerFromConfig(cfg.Hooks) }` **above** `if rt.Runner == nil` so both the adoption branch and `rt.Runner.CopyFrom(newRunner)` wire `HookRunner` (and leave it `nil` when untrusted/empty).
     - In `enterTrustedConfig` (`clienttrust.go:167-179`): re-run `loadPluginContents` + `applyPluginContents` after trust is granted so project plugin hooks/MCP/commands activate immediately in-place.
     - In `internal/hooks/runner.go:108-117` (`runEvent`): when a `pre_tool_use` hook emits `rewrite`, continue running remaining `pre_tool_use` hooks against the rewritten args (rather than returning immediately and bypassing later blocking/policy hooks).
  4. Add tests:
     - `trust_test.go`: `TestConfigHashForCoversRepoPluginsLockAndFiles`, `TestSetTrustDoesNotWipeCorruptedTrustFile`.
     - `verify_test.go` / `loader_test.go` / `source_test.go`: `TestHashDirRejectsSymlink`, `TestLoadStoreRejectsTraversalName`, `TestValidateCloneSourceRejectsLocalPath`.
     - `cmd/marshal/plugin_test.go`: `TestPluginRemoveAndUpdateRejectInvalidEntryName`, `TestPluginUpdateUnsortedLockfileVisitsEveryEntry`.
     - `internal/hooks/runner_test.go`: `TestPreToolUseRewriteStillRunsLaterBlockingHook`.
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/trust/... ./internal/plugins/... ./internal/hooks/... ./cmd/marshal -run 'TestPlugin'` — all pass.
- **Commit:** `bh-13: task 1 — close repo-plugin trust bypass, harden plugins/locks, and preserve HookRunner across reload`

---

## Task 2: Fix `redact.Secrets` same-line bypass & $O(K^2)$ recursion, `export` hygiene, and `skills` install/fetch

- **Goal:** Fix the P0 `redact.Secrets` same-line redaction bypass and quadratic recursion DoS, mask JSON-quoted secret keys & opaque Bearer tokens, redact `export` session titles with `0600`/CSP hardening, validate `ValidName` in `installBundleDir`, and make `skills/fetch` scheme checks case-insensitive.
- **Files:**
  - `internal/redact/redact.go`
  - `internal/redact/redact_test.go`
  - `internal/export/export.go`
  - `internal/export/template.html`
  - `internal/export/export_test.go`
  - `internal/skills/install.go`
  - `internal/skills/install_test.go`
  - `internal/skills/fetch.go`
  - `internal/skills/fetch_test.go`
- **Steps:**
  1. **`internal/redact/redact.go` (`Secrets`, `L25, L125, L203-231`):**
     - Refactor `Secrets` so `secretAssignment` scanning iterates across assignments on each line in a single $O(N)$ loop (eliminating recursive calls to `Secrets(val[len(bounded):])` that caused $O(K^2)$ CPU and stack depth) AND **never discards** redacted trailing assignments when an earlier non-secret key (e.g. `host=db DB_PASSWORD=hunter2` or `log: failed API_KEY=my-secret`) matches first.
     - Match optional surrounding quotes around keys (`"api_key":"secret"`) in JSON tool args and redact opaque `Authorization: Bearer <token>` tokens (even without 3 JWT segments).
     - Run `highEntropyToken`, `bearerJWT`, `privateKeyBlock`, and `maskRegisteredSecrets` once at the top level after the assignment pass.
  2. **`internal/export/export.go` (`L54-57, L137`) & `template.html` (`L3-5`):**
     - When `redactOn == true`, redact `title` via `redact.Secrets(title)`.
     - In `Write`, use `0o600` file permissions when `!redactOn` (unredacted exports may contain credentials).
     - Add `<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src data:;">` (or appropriate strict non-script CSP blocking JS/SVG execution) to `template.html`, and reject `data:image/svg+xml` links if rendered.
  3. **`internal/skills/install.go` (`L250-257`) & `fetch.go` (`L104`):**
     - In `installBundleDir`: validate `if !ValidName(name) { return "", fmt.Errorf("invalid skill name %q", name) }` after defaulting `name = filepath.Base(source)` so `source = ".."` / `"."` cannot escape `targetDir`.
     - In `fetch.go:104`: compare `strings.ToLower(parsed.Scheme)` against `"http"`/`"https"` (matching `isRawSkillURL`).
  4. Add tests:
     - `redact_test.go`: `TestSecretsRedactsTrailingSecretAfterNonSecretAssignment`, `TestSecretsRedactsJSONKeyAndOpaqueBearer`, `TestSecretsLinearTimeOnManyAssignments`.
     - `export_test.go`: `TestRenderRedactsTitleAndIncludesCSP`, `TestWriteUnredactedUses0600`.
     - `install_test.go` / `fetch_test.go`: `TestInstallBundleDirRejectsDotDotSource`, `TestFetchAcceptsUppercaseHTTPSScheme`.
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/redact/... ./internal/export/... ./internal/skills/...` — all pass.
- **Commit:** `bh-13: task 2 — fix redact same-line bypass and O(K^2) recursion, export redaction/CSP, and skill bundle traversal`

---

## Task 3: Fix SQLite cross-process races, `PruneSnapshotsOlderThan` batching, `DeleteSession` cleanup, and CLI bugs

- **Goal:** Make `db.Migrate()`/`runMigrations()` and `db.SaveMemoryWith` cross-process safe, batch `db.PruneSnapshotsOlderThan` deletions, clean up `scratchpad_entries` in `db.DeleteSession`, and fix `marshal studio`, `marshal daemon --instance spawn`, `daemon install` collision order, and read-only `history`/`calibrate-tokens` CLI bugs.
- **Files:**
  - `internal/db/db.go`
  - `internal/db/migrations_test.go`
  - `internal/db/snapshots.go`
  - `internal/db/snapshots_test.go`
  - `internal/db/memories.go`
  - `internal/db/memories_test.go`
  - `internal/db/sessions.go`
  - `internal/db/scratchpad_test.go`
  - `cmd/marshal/studio.go`
  - `cmd/marshal/studio_test.go`
  - `cmd/marshal/daemon.go`
  - `cmd/marshal/daemonspawn.go`
  - `cmd/marshal/daemonspawn_test.go`
  - `cmd/marshal/daemon_test.go`
  - `cmd/marshal/calibrate.go`
  - `cmd/marshal/calibrate_test.go`
  - `cmd/marshal/history.go`
  - `cmd/marshal/history_test.go`
- **Steps:**
  1. **`internal/db` concurrency & cleanup:**
     - In `internal/db/db.go` (`Migrate` `L107-216`, `runMigrations` `L184`): acquire a `BEGIN IMMEDIATE` transaction before inspecting `tableColumns` / `MAX(version)` and applying `ALTER TABLE` / migration statements so concurrent processes opening `.marshal/marshal.db` serialize cleanly instead of racing with `duplicate column name` or `UNIQUE constraint failed`.
     - In `internal/db/snapshots.go` (`PruneSnapshotsOlderThan` `L129-138`): delete expired snapshot IDs in batches of 200 inside one transaction (matching `SaveFileIndex`/`SaveSymbols`) so large prunes never hit `SQLITE_MAX_VARIABLE_NUMBER`.
     - In `internal/db/memories.go` (`SaveMemoryWith` `L83-115`): wrap the update-or-insert in a `BEGIN IMMEDIATE` transaction (or use `INSERT ... ON CONFLICT(project_id, content_hash) WHERE content_hash IS NOT NULL DO UPDATE ...`).
     - In `internal/db/sessions.go` (`DeleteSession` `L494-534`): add `DELETE FROM scratchpad_entries WHERE session_id = ?` inside the delete transaction.
  2. **`cmd/marshal` CLI fixes:**
     - `cmd/marshal/studio.go:115, 133-136`: change `studioListenerWarning(ctx context.Context, socket string)` so it passes `socket` directly to `daemonClientFor(socket).Info(infoCtx)` instead of treating the socket path as `home` and calling `daemon.PathsFor(home).Socket`.
     - `cmd/marshal/daemon.go:183, 210-211` & `daemonspawn.go:49, 115`: pass `inst` into `runDaemonSpawn` and resolve `daemon.PathsForInstance(home, inst).Socket`.
     - `cmd/marshal/daemon.go:341-362`: run `m.CheckCollisions(spec)` *before* `daemonWriteStudio` writes `config.toml`.
     - `cmd/marshal/calibrate.go:42-54` & `history.go:41-48`: `os.Stat(db.Path(...))` before opening so read-only commands do not create/migrate an empty DB in directories without one, and resolve `repo.Root(dir)` + `GetProjectByRoot` in `runCalibrateTokens` so running from a subdirectory finds the repo's calibration rows.
  3. Add tests:
     - `migrations_test.go`: `TestMigrateConcurrentOpenNoRace`.
     - `snapshots_test.go`: `TestPruneSnapshotsOlderThanBatchesOver1000Rows`.
     - `memories_test.go`: `TestSaveMemoryWithConcurrentUpsert`.
     - `scratchpad_test.go`: `TestDeleteSessionRemovesScratchpadEntries`.
     - `cmd/marshal/studio_test.go`: `TestStudioListenerWarningUsesExactInstanceSocket`.
     - `cmd/marshal/daemonspawn_test.go`: `TestDaemonSpawnRespectsInstanceFlag`.
     - `cmd/marshal/calibrate_test.go` & `history_test.go`: `TestReadOnlyCommandsDoNotCreateDB`, `TestCalibrateFromSubdirUsesRepoRoot`.
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/db/... ./cmd/marshal/...` — all pass.
- **Commit:** `bh-13: task 3 — fix SQLite migration/memory/prune/delete bugs and marshal CLI instance/studio/read-only bugs`

---

## Final verification

```bash
CGO_ENABLED=1 go build ./cmd/marshal
CGO_ENABLED=1 go test -race -count=1 ./internal/trust/... ./internal/plugins/... ./internal/hooks/... ./internal/redact/... ./internal/export/... ./internal/skills/... ./internal/db/... ./cmd/marshal/... ./internal/app -run 'Reload|Trust|Hook'
go vet ./internal/trust/... ./internal/plugins/... ./internal/hooks/... ./internal/redact/... ./internal/export/... ./internal/skills/... ./internal/db/... ./cmd/marshal/...
gofmt -l internal/trust internal/plugins internal/hooks internal/redact internal/export internal/skills internal/db cmd/marshal internal/app/app.go internal/app/clienttrust.go
```

Expected: build succeeds, zero race reports, `go vet` and `gofmt -l` produce no output.
