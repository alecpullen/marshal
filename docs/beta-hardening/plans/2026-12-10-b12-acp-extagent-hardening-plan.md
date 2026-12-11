# B12 — ACP server & external agents hardening

- **Goal:** Close the P0 external-agent relative `..` workspace traversal bypass in `extagent/permit.go`, eliminate `session.State.Config` data races and `Permissions.Rules` slice aliasing across `internal/acp` and `internal/acp/service`, enforce project trust and `MARSHAL_CONFIG_DIR` in `SkillsManager` and `service.Session.alwaysRule`, fix `sharedSkillsDir()` missing home fallback, close the `extagent` `stderrR` goroutine/FD leak, and harden post-`SafeResolve` `.git` checks, `Engine.ensure` cancellation, `agentregistry` `"."` validation & idle transports, staging tokens, `perCwdLister` TTL closing, and `viewmodel.StepDiffs` nil guards.
- **Non-goals:**
  - Do **not** change ACP JSON-RPC wire schemas or `contract.ContainerViewerMethods`.
  - Do **not** touch `internal/app/tui/` (owned by B6–B7) or `web/bridge/` (owned by B8–B11).
- **Assumptions:** C toolchain available (`CGO_ENABLED=1`). Every new test uses `internal/testenv.Run(m)` or `t.TempDir()`.
- **Base commit:** `6f933be06`
- **Spec:** [`../spec.md`](../spec.md) §2 Domain B12

## Contracts

### `internal/acp`

```go
// internal/acp/skills.go
// SkillsRuntime carries Trusted so SkillsInstallConfirm and SkillsRemove
// refuse scope == "project" mutations on untrusted sessions, matching
// PluginsManager and service.Session.InstallSkill.
type SkillsRuntime struct {
	// ... existing fields ...
	Trusted bool
}
```

---

## Task 1: Close external-agent relative `..` path traversal bypass and `stderrR` / `Dial` lifecycle leaks

- **Goal:** Make `extagent/permit.go:locationTarget` resolve relative paths against `root` with symlink-aware containment (preventing `../../...` from bypassing the outside-workspace `System` gate), close `stderrR` on grace timeout in `process.Close()`, and propagate `e.closedCtx` to `Engine.ensure`'s `Dial`.
- **Files:**
  - `internal/extagent/permit.go`
  - `internal/extagent/permit_test.go`
  - `internal/extagent/process.go`
  - `internal/extagent/process_test.go`
  - `internal/extagent/engine.go`
  - `internal/extagent/engine_test.go`
- **Steps:**
  1. In `internal/extagent/permit.go` (`locationTarget`, `L323-349`):
     - Remove the blind `case !filepath.IsAbs(path): target.Scope = policy.ShellScopeWorkspace` shortcut (`L328-329`).
     - Handle `case path == "" || root == "": target.Scope = policy.ShellScopeUnknown`.
     - For any non-empty `path` with non-empty `root`: if `!filepath.IsAbs(path)`, join `candidate = filepath.Join(root, path)`, else `candidate = path`. Resolve `candidate` and `root` via `pathutil.ResolveAbsolute` (falling back to `filepath.Clean`), then run `filepath.Rel(resolvedRoot, resolved)` and assign `ShellScopeWorkspace` only when `relErr == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)`; otherwise assign `ShellScopeExternal`.
  2. In `internal/extagent/process.go` (`StartProcess` `L229-233`, `Close` `L278-295`):
     - Keep a reference to `stderrR` on `Process` (guarded appropriately / closed once via `sync.Once` or before `io.Copy` exits). In `Close()`, if `<-time.After(grace)` fires before `<-p.stderrEnd`, close `stderrR` and wait briefly for `<-p.stderrEnd` so an orphaned grandchild inheriting stderr cannot leak the reader goroutine or FD.
  3. In `internal/extagent/engine.go` (`ensure`, `L357`):
     - Wrap `ctx` with `e.closedCtx` (the same way `initialize`/`newSession`/`loadSession` do at `L375-378`) before calling `e.deps.Dial(dialCtx, spec, root)` so `Engine.Close()` cancels an in-flight `Dial`.
  4. Add tests:
     - `internal/extagent/permit_test.go`: `TestLocationTargetRelativeTraversalAndSymlinkAreExternal` (asserts `../outside.txt`, `../../.ssh/authorized_keys`, and a workspace symlink pointing outside `root` all classify as `ShellScopeExternal`, while `sub/file.go` stays `ShellScopeWorkspace`).
     - `internal/extagent/process_test.go`: `TestProcessCloseUnblocksStderrReaderOnOrphanedGrandchild`.
     - `internal/extagent/engine_test.go`: `TestEngineCloseCancelsInFlightDial`.
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/extagent/...` — all pass.
- **Commit:** `bh-12: task 1 — fix extagent relative path traversal, stderrR leak, and Dial cancellation`

---

## Task 2: Eliminate `State.Config` data races and fix `service.Session` config/skills path resolution

- **Goal:** Replace unlocked `session.State.Config` reads with `ConfigSnapshot()`, clone `Permissions.Rules` before appending in `answers.go`, respect `Deps.UserConfigPath`/`MARSHAL_CONFIG_DIR` in `alwaysRule`, and add the home fallback in `sharedSkillsDir()`.
- **Files:**
  - `internal/acp/service/sheet.go`
  - `internal/acp/service/answers.go`
  - `internal/acp/service/answers_test.go`
  - `internal/acp/service/skills.go`
  - `internal/acp/service/skills_test.go`
  - `internal/acp/mcpauth.go`
  - `internal/acp/memory.go`
  - `internal/acp/watch_detached.go`
  - `internal/acp/host.go`
  - `internal/acp/session.go`
  - `internal/acp/service/sheet_test.go`
- **Steps:**
  1. Replace every unlocked `State.Config` read with `State.ConfigSnapshot()`:
     - `internal/acp/service/sheet.go:246` (`st.ConfigSnapshot().Tools.Shell.AllowNetwork`)
     - `internal/acp/mcpauth.go:151, 166`
     - `internal/acp/memory.go:393`
     - `internal/acp/watch_detached.go:85`
     - `internal/acp/host.go:303`
     - `internal/acp/session.go:555`
  2. In `internal/acp/service/answers.go`:
     - At `L99-108`: clone `newCfg.Permissions.Rules = append(slices.Clone(newCfg.Permissions.Rules), rule)` before calling `RebaseInteractionConfig` so the shared backing array is never mutated in place.
     - At `L90-98, 398-425` (`alwaysRule` / `userConfigDir`): resolve the user config file via `userConfigPath(s.deps)` / `config.UserConfigPath(s.pluginHome())` (respecting `Deps.UserConfigPath`, `Deps.HomeDir`, `MARSHAL_CONFIG_DIR`, and `XDG_CONFIG_HOME`) instead of hardcoding `<os.UserHomeDir()>/.config/marshal/config.toml`, keeping symlink-escape containment checks relative to that resolved config directory.
  3. In `internal/acp/service/skills.go` (`sharedSkillsDir`, `L63-65`):
     - Change `filepath.Join(s.homeDir, ".agents", "skills")` to `filepath.Join(s.pluginHome(), ".agents", "skills")` so an empty `Deps.HomeDir` never falls back to relative `.agents/skills` in CWD.
  4. Add tests under `-race`:
     - `internal/acp/service/sheet_test.go`: `TestSheetConfigSnapshotNoRaceWithRebaseInteractionConfig`.
     - `internal/acp/service/answers_test.go`: `TestAlwaysRuleRespectsUserConfigPathAndClonesRulesSlice`.
     - `internal/acp/service/skills_test.go`: `TestSharedSkillsDirUsesHomeFallbackWhenHomeDirEmpty`.
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/acp/service/... ./internal/acp -run 'TestMCPAuth|TestMemory|TestWatch|TestSession'` — all pass.
- **Commit:** `bh-12: task 2 — fix State.Config races, alwaysRule config path, and sharedSkillsDir fallback`

---

## Task 3: Harden `SkillsManager`, `FilesManager` `.git` symlink check, `perCwdLister`, `agentregistry`, and `viewmodel`

- **Goal:** Enforce `Trusted` and `MARSHAL_CONFIG_DIR` in `SkillsManager`, generate collision-free staging tokens with `ValidName` checks, check `.git` after `SafeResolve` in `FilesManager`, protect `perCwdLister` cached DB handles during in-flight queries, reject `"."` commands and close idle transports in `agentregistry`, and guard nil nodes in `viewmodel.StepDiffs`.
- **Files:**
  - `internal/acp/skills.go`
  - `internal/acp/host.go`
  - `internal/acp/skills_test.go`
  - `internal/acp/plugins.go`
  - `internal/acp/files.go`
  - `internal/acp/files_test.go`
  - `internal/acp/lister.go`
  - `internal/acp/lister_test.go`
  - `internal/agentregistry/registry.go`
  - `internal/agentregistry/download.go`
  - `internal/agentregistry/registry_test.go`
  - `internal/viewmodel/detail.go`
  - `internal/viewmodel/detail_test.go`
- **Steps:**
  1. **`SkillsManager` trust, config dir & staging tokens (`internal/acp/skills.go`, `host.go`, `plugins.go`):**
     - Add `Trusted bool` to `SkillsRuntime` and populate it in `internal/acp/host.go:896-902` (`rt.State != nil && rt.State.Trusted()`).
     - Reject `p.Scope == "project" && !rt.Trusted` in `SkillsInstallConfirm` and `SkillsRemove`.
     - Resolve the global skills directory via `filepath.Join(config.UserDir(rt.HomeDir), "skills")` (respecting `MARSHAL_CONFIG_DIR` / `XDG_CONFIG_HOME`) instead of hardcoding `filepath.Join(home, ".config", "marshal", "skills")`.
     - Replace `fmt.Sprintf("stg_%d", time.Now().UnixNano())` in `internal/acp/skills.go:249` and `internal/acp/plugins.go:233` with `crypto/rand`-backed (or monotonic-counter + random) staging tokens, and validate `skills.ValidName(filepath.Base(staged.stagedPath))` in `SkillsInstallConfirm`.
  2. **`FilesManager.resolve` post-symlink `.git` guard (`internal/acp/files.go:56-64`):**
     - After `native.SafeResolve(root, p.Path)` returns the resolved target path, compute `rel, err := filepath.Rel(resolvedRoot, target)` and reject if any segment of `rel` equals `".git"` so a workspace symlink pointing into `.git/config` cannot bypass the `.git` filter.
  3. **`perCwdLister` TTL handle safety (`internal/acp/lister.go:47-100`):**
     - Protect in-flight queries on cached `*db.DB` handles (e.g., reference-count each cached entry via `acquire()`/`release()` so an expired entry is closed only after all in-flight callers release it, never while `ListSessions`/`DeleteSession` is running).
  4. **`agentregistry` & `viewmodel` polish:**
     - In `internal/agentregistry/registry.go:295-304` (`commandInside`), reject `"."` (matching `unpack.go:625`).
     - In `internal/agentregistry/download.go:248-256` and `registry.go:494-516`, `defer transport.CloseIdleConnections()` when constructing per-call `*http.Transport`s.
     - In `internal/viewmodel/detail.go:40` (`StepDiffs`), guard `if n == nil { continue }` (matching `wireFromNode`).
  5. Add tests:
     - `internal/acp/skills_test.go`: `TestSkillsManagerRejectsUntrustedProjectInstallAndRemove`, `TestSkillsManagerRespectsMarshalConfigDir`.
     - `internal/acp/files_test.go`: `TestFilesManagerRejectsSymlinkIntoGitDir`.
     - `internal/acp/lister_test.go`: `TestPerCwdListerTTLExpiryDoesNotCloseInFlightQuery`.
     - `internal/agentregistry/registry_test.go`: `TestCommandInsideRejectsDot`.
     - `internal/viewmodel/detail_test.go`: `TestStepDiffsSkipsNilNodes`.
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/acp -run 'TestSkills|TestFiles|TestPerCwdLister|TestPlugins' && CGO_ENABLED=1 go test -race -count=1 ./internal/agentregistry/... ./internal/viewmodel/...` — all pass.
- **Commit:** `bh-12: task 3 — enforce SkillsManager trust/config dir, FilesManager .git symlink guard, and lister/registry/viewmodel fixes`

---

## Final verification

```bash
CGO_ENABLED=1 go build ./cmd/marshal
CGO_ENABLED=1 go test -race -count=1 ./internal/extagent/... ./internal/agentregistry/... ./internal/viewmodel/... ./internal/acp/service/... ./internal/acp/...
go vet ./internal/acp/... ./internal/extagent/... ./internal/agentregistry/... ./internal/viewmodel/...
gofmt -l internal/acp internal/extagent internal/agentregistry internal/viewmodel
```

Expected: build succeeds, zero race reports, `go vet` and `gofmt -l` produce no output.
