# Queue page 4: priority on backlog entries

**Goal**: a backlog entry can carry the same priority a work item does. It is shown and set in the Backlog tab and through the MCP backlog tools, and it flows through the planning draft an entry starts into the hand-off, so the work item is created at that priority unless the person changes it.

**Base**: `aa0bb312c`, after Factory queue priority 2 (`5a59e95a`) and 4 (`03ddd0bc`). **Design**: [The Floor's queue page](../design.md), D4.

**Scope and assumptions**:

- **Code:**
  - backlog: `web/bridge/contract/backlog.go`, `web/bridge/backlog_store.go`, `web/bridge/backlog_http.go`, and the MCP backlog tools in `web/bridge/mcp_factory_tools.go`;
  - planning draft: the planning draft record an entry starts (`web/bridge/contract/drafts.go`, and `backlog_http.go` where it creates one);
  - Studio: `app/lib/src/model/backlog_model.dart`, `app/lib/src/ui/project/backlog_tab.dart`, and the hand-off's model and sheet as priority 4 left them;
  - tests and goldens.
- **What to reuse:** priority's vocabulary, its normalisation, its refusal wording, `PriorityPill` and `PriorityPickerMenu`. Read them on `main` first and reuse them, never copy them.

## Task 1: the backlog record

- [ ] Write the failing tests first:
  - an entry created or updated with a priority stores it, with normal stored as empty, so existing backlog files replay byte for byte;
  - an unknown value is refused naming the field;
  - the backlog's order is still the entry's rank, whatever the priority.
- [ ] Add the optional priority to the entry, its create and update requests, and the HTTP routes. Regenerate the Dart contract.
- [ ] Let the MCP backlog tools accept and return it. Keep the tools' descriptions short and check the tool-list budget test priority 2 maintains.

## Task 2: through the draft to the hand-off

- [ ] Starting an entry records the entry's priority on the planning draft it creates, or on the existing draft it re-attaches.
- [ ] The hand-off's priority picker defaults to the draft's priority, and the created item carries it in `FactoryCreate.priority`. A person can change it before handing off.
- [ ] Test the whole path: an entry at high, started, handed off, creates a high item.

## Task 3: the Backlog tab

- [ ] Read `docs/studio-flutter/design-system.md` first.
- [ ] Each non-normal entry shows priority's `PriorityPill`. Each row's menu gains priority's picker. Normal stays silent, as on the Floor.
- [ ] Register fixtures for a backlog with mixed priorities and the picker open.

## Verify

- Run `go test ./web/bridge/...`, `go vet`, and the contract currency test.
- Run `flutter analyze` and `flutter test` in `app/`. Regenerate the Linux goldens in CI's environment.
- Commit each task separately.
