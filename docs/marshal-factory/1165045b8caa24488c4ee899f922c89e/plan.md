# B6 — TUI core, modals & panels hardening

- **Goal:** Eliminate the P0 `sessionsheet` Rules-detail slice panic, fix active-work exit deadlocks and steering-composer dock corruption, guard empty `QuestionRequest` forms, fix stale async browse/verify-proposal/MCP/skills result races, cancel in-flight `/connect` OAuth logins on Esc/close, fix `settings.BrowserPanel` cross-target save loss and user-config write races, and harden `/agents` custom-agent creation, `FieldList` navigation/reorder commits, and input/clipboard edge cases.
- **Non-goals:**
  - Do **not** touch `internal/app/tui/presetflow/` or `agents.Panel` `ActivePreset` / `AgentProfiles` handling (superseded by Direct Models M4, which lands first).
  - Do **not** touch `internal/app/tui/fleet/`, `internal/launch/`, or `internal/acpclient/rpc/` (owned by B7).
  - Do **not** import agent-runtime packages into `internal/app/tui/` (`TestTUIStaysOnTheClientSeam` must stay green).
- **Assumptions:** C toolchain available (`CGO_ENABLED=1`). Every new test uses `internal/testenv.Run(m)` or `t.TempDir()`.
- **Base commit:** `6f933be06`
- **Spec:** [`../spec.md`](../spec.md) §2 Domain B6

## Contracts

### `internal/app/tui/settings`

```go
// internal/app/tui/settings/state.go
// SetStateCustomAgent writes agent into s.cfg.CustomAgents[name], allocating
// the map on the heap-owned working state when it is nil.
func SetStateCustomAgent(s *State, name string, agent routing.CustomAgent)
```

### `internal/app/tui/agents`

```go
// internal/app/tui/agents/panel.go
// SetSaveBlocked records why project config writes are currently blocked
// (empty string clears the block), matching settings.BrowserPanel.SetSaveBlocked.
func (p *Panel) SetSaveBlocked(reason string)
```

### `internal/app/tui/connect`

```go
// internal/app/tui/connect/connect.go
// Panel implements dock.CloseAware so closing the dock aborts any in-flight
// OAuth loopback login immediately rather than holding ports 1455/1457 for 5m.
var _ dock.CloseAware = Panel{}
func (p Panel) OnClose()
```

### `internal/app/tui/mcpauth`

```go
// internal/app/tui/mcpauth/panel.go
// Panel implements dock.CloseAware and AuthDoneMsg carries the originating Panel
// pointer so a late completion never closes an unrelated docked panel.
var _ dock.CloseAware = (*Panel)(nil)
func (p *Panel) OnClose()

type AuthDoneMsg struct {
	Panel *Panel
	Err   error
}
```

---

## Task 1: Fix P0 slice out-of-bounds panic in `sessionsheet` Rules detail view

- **Goal:** Clamp the Rules detail viewport slice and position indicator in `(*Panel).viewRulesDetail` so sessions with fewer wrapped rules than viewport height render cleanly without panicking.
- **Files:**
  - `internal/app/tui/sessionsheet/panel.go`
  - `internal/app/tui/sessionsheet/section_rules_test.go`
- **Steps:**
  1. In `internal/app/tui/sessionsheet/panel.go` (`(*Panel).viewRulesDetail`, `L262-L301`):
     - If `len(lines) == 0`, render an empty-state muted line (e.g. `"  no rules"`) and return `chrome.PanelWithHints(...)` without slicing `lines`.
     - After computing `shown` and clamping `p.rulesOffset`, clamp `shown = min(shown, len(lines)-p.rulesOffset)` before slicing `lines[p.rulesOffset:p.rulesOffset+shown]` (`L292`) and before computing `end := p.rulesOffset + shown` (`L296`).
     - Recompute `bottom = p.rulesOffset+shown < len(lines)` using the clamped `shown`.
  2. In `internal/app/tui/sessionsheet/section_rules_test.go`, add:
     - `TestViewRulesDetailFitsViewportNoPanic`: builds a `sessionsheet.Panel` with 1 rule and 3 short rules at a normal height (`maxHeight = 20`), opens Rules detail, calls `View(80, 20)`, and asserts no panic, all rules appear, and the position indicator reads `1–1/1` / `1–3/3`.
     - `TestViewRulesDetailEmptyRulesNoPanic`: verifies `len(d.Rules) == 0` in detail view renders cleanly without panicking.
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/app/tui/sessionsheet/...` — all pass.
- **Commit:** `bh-6: task 1 — fix sessionsheet rules detail slice out-of-bounds panic`

---

## Task 2: Fix `/connect` OAuth cancellation, `dock.CloseAware`, async prepare, and `Ctrl+R` refresh

- **Goal:** Ensure pressing Esc or closing `/connect` immediately cancels an in-flight OAuth login and releases the loopback port, move `PrepareProviderLogin` off the `Update` goroutine, and include failed providers in `Ctrl+R` refresh.
- **Files:**
  - `internal/app/tui/connect/connect.go`
  - `internal/app/tui/connect/connect_test.go`
- **Steps:**
  1. In `internal/app/tui/connect/connect.go`:
     - Add `oauthCancel context.CancelFunc` and `oauthGen uint64` fields to `Model` (plus `prepareGen uint64` or reuse `oauthGen`).
     - Add helper `(m *Model) stopOAuth()` that invokes and clears `m.oauthCancel` if non-nil and bumps `m.oauthGen++`. Call `m.stopOAuth()` from `(*Model).cancel()` (`L455-461`), `(*Model).back()`, and a new `(p Panel) OnClose()` implementing `dock.CloseAware` (compile-time check `var _ dock.CloseAware = Panel{}`).
     - In `enterOAuthLogin` (`L915-939`): do **not** call `m.host.PrepareProviderLogin(context.Background(), m.providerName)` synchronously on the UI thread. Create `ctx, cancel := context.WithTimeout(context.Background(), oauthLoginTimeout)`, store `m.oauthCancel = cancel`, capture `gen := m.oauthGen`, and run `PrepareProviderLogin(ctx, name)` followed by `LoginProvider(ctx, name, ...)` inside `oauthLogin(...)` off the `Update` goroutine. Stamp `Gen uint64` onto `OAuthDoneMsg` and drop stale `Gen != m.oauthGen` completions in `handleOAuthDone` (`L952-955`).
     - In `refreshCmd()` (`L1311-1331`): when `m.allProviders` is true, also include keys from `m.probeErrs` (and every configured provider in `m.cfg.Providers` that was attempted or has no discovered models) so `Ctrl+R` retries failed non-first providers without catalog models.
  2. In `internal/app/tui/connect/connect_test.go`, add:
     - `TestOAuthCancelAndOnCloseCancelsLoginContext`: starts an OAuth login whose fake `Host.LoginProvider` blocks on `<-ctx.Done()`, tests both `Esc` (`cancel()`) and `Panel.OnClose()`, and asserts `ctx.Err() == context.Canceled` promptly and a stale `OAuthDoneMsg` is ignored.
     - `TestRefreshCmdIncludesFailedProviders`: sets `allProviders = true` with a second provider present only in `probeErrs` and asserts `RefreshMsg.Providers` contains it.
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/app/tui/connect/...` — all pass.
- **Commit:** `bh-6: task 2 — cancel connect oauth on esc/close and refresh failed providers`

---

## Task 3: Fix `settings.BrowserPanel` cross-target save loss, error baseline rollback, and user-config write lock

- **Goal:** Prevent global-target edits from silently dropping unsaved project edits, stop failed saves from advancing `b.baseline`, serialize all user-config file writes under one mutex, and defer provider-rename state mutation until `RenameModels` succeeds.
- **Files:**
  - `internal/app/config/layers.go`
  - `internal/app/config/save.go`
  - `internal/app/config/save_test.go`
  - `internal/app/tui/settings/browser.go`
  - `internal/app/tui/settings/frames_collections.go`
  - `internal/app/tui/settings/browser_async_test.go`
- **Steps:**
  1. In `internal/app/config/layers.go` (`L519`) and `internal/app/config/save.go` (`L902`, `L936`, plus any other `SaveUserConfig*` writers):
     - Acquire `saveUserConfigValueMu` (renamed internally to `userConfigWriteMu` if clearer, keeping all exported signatures unchanged) at the top of `SaveUserConfigProviders` and any other `SaveUserConfig*` read-modify-write helper (`SaveUserConfigPresets` if still present) so concurrent single-key and section writes to `~/.config/marshal/config.toml` cannot clobber each other.
  2. In `internal/app/tui/settings/browser.go` (`L735-916`):
     - Track `projectSavePending bool` (or keep `b.savePending` strictly for pending project/section saves) so committing a `GlobalTarget` field does **not** clear an unsaved project diff.
     - Pass `GlobalPath string` (the `row.TomlPath` written) on `SaveDoneMsg` (or keep it on an unexported field of `SaveDoneMsg`).
     - In `handleSaveDone` (`L893-916`):
       - When `msg.Err != nil`: set `b.savePending = true`, keep `b.baseline` **unchanged** (do NOT execute `b.baseline = cloneConfig(msg.Cfg)`), and keep `b.reg.st.renamed` intact so retry still sees the true diff for `mergeMap` deletes/renames.
       - When `msg.Err == nil && msg.GlobalTarget`: apply only the saved `GlobalPath` value onto `b.baseline` (leaving any unsaved project-field diffs intact against `b.baseline`), and do not clear `b.savePending` if `len(configDiff(b.baseline, b.reg.Config())) > 0`.
       - When `msg.Err == nil && !msg.GlobalTarget`: advance `b.baseline = cloneConfig(msg.Cfg)` and clear `b.savePending = false` and `b.reg.st.renamed`.
  3. In `internal/app/tui/settings/frames_collections.go` (`L78-99`):
     - Call `RenameModels` with a bounded timeout context (`context.WithTimeout(context.Background(), settingsSaveTimeout)`) *before* mutating `s.cfg.Providers` and `s.renamed`; if `RenameModels` fails, return the error without mutating the map or leaving the drill frame key stale.
  4. Add tests:
     - In `internal/app/config/save_test.go`: `TestSaveUserConfigValueAndProvidersConcurrent` runs concurrent `SaveUserConfigValue` and `SaveUserConfigProviders` goroutines under `-race` and asserts both updates survive in the resulting TOML.
     - In `internal/app/tui/settings/browser_async_test.go`:
       - `TestBrowserGlobalSavePreservesPendingProjectDiff`: edits a project field (with failing/pending save), then edits a `writeGlobal` field, and asserts `b.baseline` retains the project diff so the next project commit persists it.
       - `TestBrowserFailedSavePreservesBaselineForRetry`: fails a provider deletion save, then retries, and asserts `base.Providers` still contains the deleted key so `SaveUserProviders` deletes it cleanly.
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/app/config/... ./internal/app/tui/settings/...` — all pass.
- **Commit:** `bh-6: task 3 — preserve settings save baselines and serialize user-config writes`

---

## Task 4: Harden `agents.Panel`, `listpanel.FieldList`, `skills.Panel`, and `mcpauth.Panel`

- **Goal:** Fix nil-map custom-agent creation and write-block enforcement in `/agents`, fix `FieldList` header-only `g` cursor and `shift+up/down` commit flag, and prevent late async messages in `skills` and `mcpauth` from closing or popping unrelated docked frames.
- **Files:**
  - `internal/app/tui/settings/state.go`
  - `internal/app/tui/agents/panel.go`
  - `internal/app/tui/agents/panel_test.go`
  - `internal/app/tui/listpanel/fieldlist.go`
  - `internal/app/tui/listpanel/fieldlist_test.go`
  - `internal/app/tui/skills/panel.go`
  - `internal/app/tui/skills/panel_test.go`
  - `internal/app/tui/mcpauth/panel.go`
  - `internal/app/tui/mcpauth/panel_test.go`
  - `internal/app/tui/mcp.go`
  - `internal/app/tui/mcp_test.go`
  - `internal/app/tui/model.go`
- **Steps:**
  1. In `internal/app/tui/settings/state.go`:
     - Add `func SetStateCustomAgent(s *State, name string, agent routing.CustomAgent)` which initializes `s.cfg.CustomAgents` when `nil` and stores `s.cfg.CustomAgents[name] = agent`.
  2. In `internal/app/tui/agents/panel.go`:
     - In `createCustomAgent` (`L556-571`): call `settings.SetStateCustomAgent(p.state, name, routing.CustomAgent{Name: name})` instead of mutating the value copy returned by `settings.StateCfg(p.state)`.
     - Add `saveBlocked string` field and `func (p *Panel) SetSaveBlocked(reason string)` on `Panel`. In `persistNow()` and `maybePersist()` (`L687-719`), if `p.saveBlocked != ""`, set `p.activeList().ErrMsg = p.saveBlocked` and emit `settings.ChangedMsg{Cfg: cfg, BlockedReason: p.saveBlocked}` without calling `sess.SaveProjectConfig`. On picker commit (`case picker.PickedMsg:`), do not invoke both `persistNow()` and `maybePersist()` for the same gesture.
     - In `matchedFields()` (`L242-256`): drop section headers that have zero matching non-header rows after filtering.
     - In `internal/app/tui/model.go`: wire `roster.SetSaveBlocked(m.settingsBlockReason())` when opening `/agents` (around `L1086`) and when updating `settingsBlockReason` on active docked panels (alongside `browser.SetSaveBlocked` at `L2273`).
  3. In `internal/app/tui/listpanel/fieldlist.go`:
     - In `case "g":` (`L357-362`): if `fl.cursor >= len(fl.rows)`, reset `fl.cursor = 0` (matching `case "G":` clamping).
     - In `case "shift+up":` and `case "shift+down":` (`L419-430`): set `fl.committed = true` after `row.MoveUp()` / `row.MoveDown()` so callers detect the reorder commit even during in-flight saves.
  4. In `internal/app/tui/skills/panel.go` (`L671-686`):
     - Record the frame pointer (or depth/install tag) when starting an install; in `case installResultMsg:`, only pop `p.stack` if the top frame is still the install frame that initiated the install.
  5. In `internal/app/tui/mcpauth/panel.go` (`L68, L87-105`) and `internal/app/tui/mcp.go` (`L95-126`):
     - Implement `(p *Panel) OnClose()` (`dock.CloseAware`) calling `p.cancel()` when non-nil.
     - Add `Panel *Panel` to `mcpauth.AuthDoneMsg` and populate it in `authorizeMCPCmd` (`internal/app/tui/mcp.go`).
     - In `(*Model).handleMCPAuthDone` (`mcp.go:111-126`), check whether `msg.Panel != nil && m.dock.Panel() == msg.Panel` before calling `m.dock.CloseNow()` (still reporting the note/outcome cleanly, or ignoring cancelled stale completions if `m.mcpAuthServer == ""`).
  6. Add unit tests:
     - `agents/panel_test.go`: `TestCreateCustomAgentNilMapPersistsToState`, `TestAgentsPanelSaveBlockedSkipsWrite`, `TestAgentsPanelFilterDropsEmptyHeaders`.
     - `listpanel/fieldlist_test.go`: `TestFieldListGKeyHeaderOnlyInBounds`, `TestFieldListShiftReorderSetsCommitted`.
     - `skills/panel_test.go`: `TestInstallResultDoesNotPopUnrelatedFrame`.
     - `mcpauth/panel_test.go` + `tui/mcp_test.go`: `TestMCPAuthPanelOnCloseCancelsContext`, `TestLateMCPAuthDoneDoesNotCloseDifferentDockPanel`.
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/app/tui/agents/... ./internal/app/tui/listpanel/... ./internal/app/tui/skills/... ./internal/app/tui/mcpauth/... ./internal/app/tui -run 'MCP|Agents|SettingsBlock'` — all pass.
- **Commit:** `bh-6: task 4 — harden agents panel, fieldlist, skills install pop, and mcpauth lifecycle`

---

## Task 5: Fix TUI core modal deadlocks, `questionModel` nil panic, async races, and input/clipboard bugs

- **Goal:** Eliminate active-work exit deadlocks, steering-composer dock corruption, empty-question nil panics, stale browse/`verifyProposeMsg` overwrites, and input/sudo/clipboard edge-case bugs in `internal/app/tui`.
- **Files:**
  - `internal/app/tui/model.go`
  - `internal/app/tui/question.go`
  - `internal/app/tui/browse.go`
  - `internal/app/tui/keypress.go`
  - `internal/app/tui/selection_text.go`
  - `internal/app/tui/ending_seam_test.go`
  - `internal/app/tui/browse_async_test.go`
  - `internal/app/tui/verifygate_test.go`
  - `internal/app/tui/model_test.go`
- **Steps:**
  1. **Active-work exit deadlock (`model.go:4868-4888`, `L5053-5067`):**
     - In `acceptEnd`: on `m.sess.AcceptEnd(...)` returning `err != nil`, restore `m.endStage = endAwaitingDecision` when `m.endWarning != nil` (or `endIdle` when `snapEmpty` took the no-warning path) so `Esc`/`n`/"Keep Marshal open" still works and `Ctrl+C` cannot jump to `settleEnd()` without an accepted end.
  2. **Steering-composer + `beginEnd` dock corruption (`model.go:1821-1907`, `L4844-4859`, `L4942-4958`):**
     - When `beginEnd` displaces the active dock panel while `m.steeringComposer != nil`, save `m.endDisplacedComposer = m.steeringComposer` (or record a boolean `m.endDisplacedWasSteering`), clear `m.steeringComposer = nil` before mounting `activeworkpanel`, and restore `m.steeringComposer` in `declineEnd` when restoring `displaced`. Also guard `routeWithSuspendedSurface` so it only runs when `m.steeringComposer != nil && m.dock.Panel() == m.steeringComposer`.
  3. **Empty `QuestionRequest` nil panic (`question.go:104-207`, `model.go:1374, 1710, 3174`):**
     - In `newQuestionModel` / `buildForm`: if `len(groups) == 0`, skip `huh.NewForm(groups...)` / `Init()`, mark the model completed/declined cleanly (`done = true`) or guard callers (`ensurePromptModels` / `handleQuestion`) when `len(q.Questions) == 0` so no nil `*huh.Group` dereference can occur.
  4. **Stale async browse & `verifyProposeMsg` races (`browse.go:346-372`, `model.go:2503-2525, 4673-4691`):**
     - In `queueBrowse` (`browse.go:366-368`), on the `len(missing) == 0` fast path, advance `m.browseSeq++`, set `m.browseApplied = m.browseSeq`, and clear `m.browsePending = ""` before calling `apply(m)` so any in-flight `StackNode` from an earlier browse action is dropped.
     - Add `verifyGen uint64` on `Model` (incremented whenever a new `pendingRun` starts or is cancelled) and `gen uint64` on `verifyProposeMsg`; drop `verifyProposeMsg` in `model.go:2503` when `pm.gen != m.verifyGen || m.pendingRun == nil`.
  5. **Input, sudo hygiene, SDD picker & clipboard edge cases:**
     - `keypress.go:482-496` (`cursorAtEndOfInput`): compare the cursor's logical column/line position cleanly against the last line's length (handling multi-byte CJK/emoji and soft-wrapped lines without comparing visual cell width `li.CharOffset` to `len([]rune(...))`, e.g., checking `m.input.Line() == m.input.LineCount()-1 && li.RowOffset == li.Height-1 && li.ColumnOffset == li.Width` or testing cursor position via `m.input.Line()` and `li.CharOffset + li.StartColumn` / `utf8.RuneCountInString` — verify against the exact Bubble Tea `textarea.LineInfo` fields in `go.mod` when editing).
     - `model.go:1679-1717, 3233-3259`: clear `m.sudoAuthModel` (calling `m.sudoAuthModel.input.Reset()` before nil-ing) whenever `pending.Sudo == nil` in `ensurePromptModels()` and before nil-ing on completion/cancel in `handleSudoAuth()`.
     - `selection_text.go:243-267` (`dedentPieces`): only slice `p.text[n:]` when `p.text` actually begins with `n` ASCII spaces (`strings.HasPrefix(p.text, strings.Repeat(" ", n))`), preventing mid-rune slicing on whitespace-only lines containing multi-byte Unicode spaces such as `\u3000`.
     - `model.go:2390-2403`: for `cmdName == "sdd-plan"`, dispatch directly to the SDD plan runner helper with `pm.Value` verbatim instead of concatenating `"/sdd " + pm.Value` through `shlex.Split` (so paths containing apostrophes, backslashes, or named `"new"` work).
     - `model.go:4394-4408` (`attachImage`): prepend the leading `" "` to `chip` *before* checking `m.input.Length()+len([]rune(chip)) > m.input.CharLimit`.
  6. Add targeted tests across `ending_seam_test.go`, `browse_async_test.go`, `verifygate_test.go`, and `model_test.go`:
     - `TestAcceptEndErrorDoesNotDeadlockActiveWorkModal`
     - `TestBeginEndOverSteeringComposerRestoresCleanlyOnDecline`
     - `TestEmptyQuestionRequestDoesNotPanic`
     - `TestCachedBrowseInvalidatesInFlightStackNode`
     - `TestStaleVerifyProposeMsgIgnoredForNewRun`
     - `TestDedentPiecesUnicodeWhitespacePreservesUTF8`
     - `TestSudoAuthModelClearedAndResetWhenPendingEnds`
     - `TestAttachImageCharLimitIncludesLeadingSpace`
     - `TestSDDPlanPickerPathWithApostropheAndNewName`
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/app/tui -run 'TestAcceptEndError|TestBeginEndOverSteering|TestEmptyQuestion|TestCachedBrowse|TestStaleVerifyPropose|TestDedentPieces|TestSudoAuthModel|TestAttachImage|TestSDDPlanPicker|TestTUIStaysOnTheClientSeam'` — all pass.
- **Commit:** `bh-6: task 5 — fix TUI exit deadlock, composer dock corruption, empty question panic, and input edge cases`

---

## Final verification

```bash
CGO_ENABLED=1 go build ./cmd/marshal
CGO_ENABLED=1 go test -race -count=1 \
  ./internal/app/config/... \
  ./internal/app/tui/sessionsheet/... \
  ./internal/app/tui/connect/... \
  ./internal/app/tui/settings/... \
  ./internal/app/tui/agents/... \
  ./internal/app/tui/listpanel/... \
  ./internal/app/tui/skills/... \
  ./internal/app/tui/mcpauth/... \
  ./internal/app/tui
go vet ./internal/app/tui/... ./internal/app/config/...
gofmt -l internal/app/tui internal/app/config
```

Expected: build succeeds, zero race reports, `TestTUIStaysOnTheClientSeam` passes, `go vet` prints nothing, `gofmt -l` prints nothing.
