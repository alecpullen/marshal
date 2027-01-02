# Hooks in the terminal

Goal: review executable hooks with folder trust, manage them from `/hooks` and recover a blocked turn without leaving its session.
Spec: docs/hooks/feature-spec.md §§2, 6–10
Key: tui
Needs: management
Checked against: 59eee7ddc

## Non-goals and assumptions

Only internal/commands registration and internal/app/tui rendering, input and tests. No CLI, configuration writes, policy, execution, ACP or Studio changes. Start from management: use its extended project trust prompt/answer and `acpclient.Session.Hooks(ctx context.Context, req acpwire.HooksRequest) (acpwire.HooksReply, error)` (`session/hooks`). Use its exact identifiers and reviewed fingerprints, never row indices or locally computed consent. The anchors below are base behavior; hook fields come from the dependency.

## Contracts and layout

- In trustpanel add `NewWithHooks(prompt acpwire.TrustPromptResult, decide func(acpwire.TrustDecideParams)) *Panel`. Keep New/NewInPlace as no-hook wrappers. Nil callback means in-place; carry the same answer in `DecidedMsg` (add `Answer acpwire.TrustDecideParams`, preserve Dir and Decision).
- In package tui add `type hooksPanel struct` holding page stack, filter, focus, scroll, form, review selection, last reply, busy/error and request serial; `func (p *hooksPanel) Update(msg tea.Msg) tea.Cmd`, `View(width, maxHeight int) string`, `Sizing() dock.Sizing` (Docked). `type hooksRequestMsg struct { panel *hooksPanel; req acpwire.HooksRequest }` asks the model to dispatch. `func (m *Model) openHooks(req acpwire.HooksRequest) tea.Cmd` opens a fresh panel; `func (m *Model) requestHooks(msg hooksRequestMsg) tea.Cmd` queues the call, returning nil after enqueue. `func renderHookTurn(turn *acpwire.WireNode, expanded bool, width int) string` returns empty for absent projection.
- Preserve existing signatures including `RegisterAll(cmdReg *Registry, toolReg *registry.Registry) error`, `func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd)` and `func (m *Model) refreshViewport()`.

```text
Trust /work?    2 commands: lint (completion), guard (before tool)
[ ] Enable this project's executable hooks    ▸ Details
1 permanent     2 session     3 don't trust

/hooks  Search…   New   Activity   Visibility
Review (1)      | project:lint · changed · off pending approval
Built-in        | Command / script diff / access / overrides
Global          | Approve   Decline   Preview   Test…
Project         | Esc back

Answer …   ▸ Checks passed · 2 checks · 1 intervention
Blocked: lint timed out · changes kept   ▸ Draft
Retry check     View hook     Manage hooks
```

## Task 1: Register discovery

Goal: make `/hooks` discoverable only as a TUI command.

Files: internal/commands/commands.go and hooks_test.go (new).

Steps: In RegisterAll beside `settings` add `hooks`, groupSettings, TUIOnly, description “Manage hooks and review activity”, no handler.

Tests: Use mcp_test.go's New/RegisterAll/Lookup fixture: `TestHooksCommand` finds hooks and rejects headless dispatch metadata. All new Go tests take `t *testing.T`.

Verify: `go test ./internal/commands -run Hooks`.

## Task 2: Collect consent

Goal: one trust answer for both lifetimes.

Files: internal/app/tui/trustpanel/{trustpanel,trustpanel_test}.go.

Steps: Read prompt.Hooks; populate Answer.HookSelections with Source, ID, Fingerprint and Decision `approve` for selected entries and `decline` for unselected reviewed entries when trusting the folder. Include every displayed fingerprint so a permanent decline survives restart. Extend Panel.Update and View before the existing numeric choices. Hide the section without commands. Initially unchecked; Tab traverses details and choices, Space toggles master/individuals, arrows scroll inline commands, scripts, scope and access. State the transitive dependency limit. Preserve numeric and Esc outcomes; clear selections on decline. Send one immutable answer by callback before reload or DecidedMsg, never a review request.

Tests: In trustpanel_test.go add `TestHookTrustSubset` (select all then clear one; both paths carry one approval and one fingerprint-bound decline), `TestHookTrustDefault` (trust alone and Esc after selection authorize none), `TestHookTrustAbsent` (old view unchanged).

Verify: `go test ./internal/app/tui/trustpanel`.

## Task 3: Wire and manage

Goal: run all management actions off Update.

Files: internal/app/tui/{model,commands_dispatch}.go and new hooks.go, hooks_panel.go, hooks_test.go.

Steps: Send Source/ID, Revision for writes, EventJSON sample text for preview/test. Global save handles Enabled, Visibility and MaxContinuations. Treat nonempty ErrorCode as failure despite nil error; show Reason and Diagnostics, retain Result for execution errors and require refresh after changed. In model.go openTrustPanel and decideTrustInPlace pass that complete answer once through `host.DecideTrustWithHooks(ctx, answer.Dir, answer.Decision, answer.HookSelections)`, preserving embedded quit and queued daemon reload. In commands_dispatch.go init beside openSettingsBrowser open `list`. Add hooks.go and hooks_panel.go; handle hooksRequestMsg in Model.Update via enqueueCall as in decideTrustInPlace. Capture immutable session/request; apply only to same session, dock panel and serial. Disable duplicate submissions. Show loading, empty, stale with refresh, unavailable/restricted and safe errors without losing edits or replaying writes. Reload authoritative list after mutations.

   - Search names/IDs; review first then built-in/global/project. `inspect` shows configured/effective state and reason, enabled/disabled/pending/changed/unavailable/invalid, preference source, approval, last result, behavior, activation/silence, limits, capabilities, settings, side effects, filters, source, cwd, command/script, access including legacy mode, timeout and policy. `toggle` independent hooks and personal overrides; offer global visibility. Show one nonmodal pending-group link per changed set from session state, not per redraw. `review` individual/all approve or decline, including revisions, definition/script diff or digest fallback.
   - New/edit: scope, explicit ID, event, tools, paths, command, timeout, failure policy, access (summary default), settings, `validate`, review, explicit `save`; never imply approval. Sample event `preview` shows each filter, trust and effective state without execution. Separate `test` behind real side-effect confirmation; show duration, exit, parse status, finding vs execution error, decision and feedback. No live submission. Tab/Shift-Tab, arrows, Enter, Space and Esc; narrow docks replace list with detail then restore focus. Wrap sanitized text, scroll within height, label status without color.

Tests: In hooks_test.go reuse trustInPlaceModel and stack_render_test.go's embedded Session recorder pattern. `TestHooksTrustForward` checks session-only selection survives dispatch; `TestHooksBrowse` checks slash, group order, restricted actions and narrow back navigation; `TestHooksEdit` checks invalid input stops save and toggle never approves; `TestHooksReview` checks bulk decline sends displayed revisions; `TestHooksSample` checks preview and cancelled test execute nothing; `TestHooksLateReply` closes dock before response.

Verify: `go test ./internal/app/tui -run 'Hooks|Trust'`.

## Task 4: Turn recovery

Goal: preserve evidence and enable deliberate retry.

Files: internal/app/tui/{viewport_render,model,hooks,hooks_panel,hooks_test}.go.

Steps: Gate retry on CanRetry and bind TurnID to the blocked projection. In viewport_render.go refreshViewport add a stable turn-ID block after turn contents beside the answer, independent of final-node presence. In hooks.go render hookEvidence, hookActivity and blockedCompletion; route focus/Enter through Model.Update, invalidateTranscript on expansion or projection change. Show supplied failed/unverified/Checks passed/not applicable, incomplete and unknown values, ordered safe check details, supersession, outstanding failures despite stale checks, changes since check and interventions. Minimal shows warnings/enforcement/interventions with management links; normal adds expandable successful automation, detailed adds execution detail; suppress silent native passes ordinarily. Panel `activity` shows §8 retained fields, budgets, counts, failures, timeouts and subsequent verification, never raw streams/args/drafts. Keep blocked cause, hook and preserved changes visible; draft expandable only, never final. View hook targets inspect; Manage hooks lists. Explicit Retry check sends `retry` once for that turn; disable pending, refresh stack, display changed/unknown freshness or renewed approval, never accept locally or loop on reconnect.

Tests: In hooks_test.go `TestHooksEvidence` checks stale failure with later unrelated pass and visibility modes; `TestHooksBlocked` restores draft collapsed after reconnect, double Enter sends once, still blocked on error.

Verify: `go test ./internal/app/tui -run 'Hooks|Stack'`.

## Final verification

Run gofmt -w on touched Go files, `go vet ./internal/commands ./internal/app/tui/...`, `scripts/test.sh quick ./internal/commands ./internal/app/tui/...`, `CGO_ENABLED=1 go build ./cmd/marshal`. Visually compare fixture-rendered trust, list/detail, evidence and blocked/retry frames at 100×32 and 40×14 with mock-ups; fix clipping, hidden focus, misleading success and unreachable actions before handoff.
