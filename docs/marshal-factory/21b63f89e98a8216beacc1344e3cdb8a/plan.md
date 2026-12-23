# Check the preference editor's visible wording in a styled terminal

**Goal** — Make the TUI preference editor test recognise the rendered prefill with ANSI styling enabled.
**Spec** — [Marshal Learning acceptance fixes, R2](../feature-spec.md#r2-ansi-styling-breaks-the-tui-preference-editor-test).
**Factory key** — `ml-preference-editor-ansi-test`
**Needs** — None
**Authored against** — `main` at `6ba82eeaa`

## Non-goals

- Changes to renderer styling, preference mutations or production code.
- Changes to global terminal settings or to the coverage of the existing test.

## Assumptions verified at the base

- `TestPreferencesEditTypesTheNewWording` in `internal/app/tui/memory/tab_test.go` reads `p.View(80, 20)` and searches it for `"/ > Prefer terse answers"`. ANSI codes can appear between the slash, prompt glyph and prefilled value.
- `internal/app/tui/accesspanel/accesspanel_test.go` imports `github.com/charmbracelet/x/ansi` and uses `ansi.Strip` to assert on visible wording.
- The original assertion failed in the walkthrough. A temporary Go test overlay using the exact assertion below passed the full test, including the checks after Enter.

## Task 1: Compare visible wording and retain the edit assertions

**Goal** — The test recognises the same prefilled wording in styled output and continues to cover the full edit.

**Files** — `internal/app/tui/memory/tab_test.go`.

**Steps**

1. Replace the Bubble Tea import line with these two lines within the same import group.

   ```go
   tea "charm.land/bubbletea/v2"
   "github.com/charmbracelet/x/ansi"
   ```

2. In `TestPreferencesEditTypesTheNewWording`, replace:

   ```go
   if !strings.Contains(v, "/ > Prefer terse answers") {
   ```

   with:

   ```go
   if !strings.Contains(ansi.Strip(v), "/ > Prefer terse answers") {
   ```

   Keep the raw `v` in the failure message. Preserve the subsequent assertions about writing only on Enter, passing the expected ID and revision, submitting the edited wording and restoring the previous memory filter.

**Verify**

```sh
gofmt -w internal/app/tui/memory/tab_test.go
scripts/test.sh quick ./internal/app/tui/memory -count=1 -run '^TestPreferencesEditTypesTheNewWording$' -v
scripts/test.sh quick ./internal/app/tui/memory -count=1
```

Both the individual test and the package pass. Commit as `ml-preference-editor-ansi-test: task 1 — check visible prefill`.

## Final verification

```sh
git diff --check
CGO_ENABLED=1 go build ./cmd/marshal
go vet ./...
scripts/test.sh full
```

Confirm that the only implementation diff is the import and assertion. This plan can land independently of the Recall fix.
