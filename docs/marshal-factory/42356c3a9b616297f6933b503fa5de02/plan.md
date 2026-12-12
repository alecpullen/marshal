# Work item 3 — a mid-turn title update reaches the client

Factory: `key: async-title-3`, `needs: [key:async-title-1]`, `notAlongside: []`.

Design: [`../async-title-design.md`](../async-title-design.md) §2 and §7.

## Goal

Once the title is produced while the turn is still running, a client that is
watching the session must show it without waiting for the next turn boundary.

Today the title travels by being **pulled**: `session.State.Title()` is read on
status/session-info paths (`internal/acp/host.go` for the listing). A title
written mid-turn is therefore visible on the *next* read — often after the turn
ends, which is exactly when the off-path title tends to land. This item pushes a
notification on the write so the client updates immediately.

Scope note: this is a transport/notification change. It must not add a second
title store or a parallel status channel.

## Depends on

Item 1 (the title is produced off-path; without it a mid-turn write cannot
happen). Independent of items 2 and 4.

## Files

- `internal/app/session/session.go` (`Event`, `publishEvent`,
  `SetTitleIfNotManual`, the event-type constants)
- `internal/acp/stack.go` (the session event pump, `rt.Events.Subscribe`)
- `internal/acpwire` (only if the title is not already in the frame the pump
  emits)
- `internal/app/tui/` (only if the TUI drops the event rather than re-reading)
- tests: `internal/app/session/session_test.go` (or a focused new test file),
  `internal/acp/stack_test.go`, `internal/app/tui/model_test.go` if touched
- `app/test/` fixture only if the Studio's projection turns out not to carry the
  field

## Task 1 — publish on a successful title write

`internal/app/session/session.go`, in the event-type constant block, add:

```go
// EventTitleChanged carries a session's new title (Event.Title) so a client
// that is already showing the session updates without waiting for the next turn
// boundary. It is published only when the write succeeded.
const EventTitleChanged = "title_changed"
```

`Event` gains:

```go
// Title carries the session's title after a successful automatic or manual
// change (EventTitleChanged). It is a copy, never a pointer into State.
Title *string
```

`SetTitleIfNotManual` currently holds `s.mu` for its whole body. Restructure so
the publish happens **after** the unlock (`publishEvent` takes `s.mu` itself):

```go
func (s *State) SetTitleIfNotManual(title string) bool {
	s.mu.Lock()
	if s.titleSet {
		s.mu.Unlock()
		return false
	}
	s.title = title
	s.mu.Unlock()
	t := title
	s.publishEvent(EventTitleChanged, Event{Title: &t})
	return true
}
```

Do the same for the manual path (`SetTitleManual` / the `/rename` write) so a
manual rename is pushed too; a client showing the old title should update
either way. Keep the manual flag semantics unchanged.

Do not publish when the write was refused: a failed `SetTitleIfNotManual` must
not emit an event (it is the `/rename` race loser).

## Task 2 — consume it in the ACP event pump

`internal/acp/stack.go` subscribes to the session's events (`rt.Events.Subscribe`).
Find the pump's existing handling of a comparable state event — `EventEffortChanged`
is the closest (`Event.Effort`) — and mirror it with a title case:

- re-read the current title from the runtime's state at handling time (do not
  trust the payload as the only source; a later rename may have won), and
- re-emit it on the **existing** status/session-info path the client already
  consumes at attach time.

If that frame has no title field, add one in `internal/acpwire` (the wire types)
rather than inventing a notification type: the field is additive, and a client
that ignores it is unaffected.

Guard against redundant traffic: emit only when the title differs from the last
one this pump sent.

## Task 3 — the TUI

The TUI reaches the agent side only through `internal/acpclient` (the boundary
test enforces this), so the ACP push should be enough. Verify with a model test
that a `title_changed` frame updates the rendered session title mid-turn. If the
TUI's status reducer applies only whole status snapshots, apply the title field
from the frame in the same reducer — do not add a new direct call.

## Task 4 — the Studio

The Studio renders whatever the ACP frame carries. If Task 2 added the field to
an existing frame, no Flutter change is needed: add or extend a fixture in
`app/test/support/screens.dart` only if a screen's state fixture omits the
title. If the field is absent from the modelled client state, add it to
`app/lib/src/model/` and assert it in an existing state test — never a new
screen-level one-off.

## Task 5 — tests

- `internal/app/session`: an automatic write publishes exactly one
  `EventTitleChanged` with the new title; a refused write publishes none; a
  manual rename publishes one; the payload is a copy (mutating it does not
  change state).
- `internal/acp/stack_test.go`: a title applied while the turn is streaming
  produces a client-visible update before the turn ends. Drive it by publishing
  the session event directly if the pump is otherwise hard to reach; assert the
  emitted frame carries the new title.
- `internal/app/tui`: the model's title changes on the frame without a turn
  boundary.

## Verification

```bash
gofmt -l internal/app/session internal/acp internal/acpwire
CGO_ENABLED=1 go test ./internal/app/session ./internal/acp -run 'Title' -race -count=1
CGO_ENABLED=1 go test ./internal/acp/... ./internal/app/tui/... -count=1
CGO_ENABLED=1 go vet ./internal/acp/... ./internal/app/session/...
```

If `internal/acpwire` or the Flutter model changes:

```bash
CGO_ENABLED=1 go test ./internal/acpwire/... ./web/bridge/contract/... -count=1
cd app && flutter test test/boundary_test.dart test/states_test.dart
```

## Done when

- A client attached before the title lands shows the new title without a new
  turn.
- No event is published for a refused write.
- The TUI boundary test still passes (no new direct use).

## Risks

- `publishEvent` must be called with no conversation lock held; the restructuring
  in Task 1 is what makes that true.
- Do not make the title event carry the whole session status: it would duplicate
  the status path and grow every frame.
- A redundant title event is harmless but noisy; emit only on a change.

## Non-goals

- Push notifications for anything but the title.
- Persisting the notification.
- A new client API or a new status channel.
