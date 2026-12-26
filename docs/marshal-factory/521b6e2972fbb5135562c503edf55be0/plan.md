# Transcripts load light and scroll under a finger — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key** `transcript-light-touch`
**Base commit:** `main` at `b0e13da9c41a21d1447c27f3862156a452a254ad`. Every anchor was checked there.
**Skill:** `marshal-writing-plans`

## Goal

A transcript no longer carries whole tool answers as summaries, and a finger scrolls it without being fought (L1–L5).

## Non-goals

Reading a transcript in parts, the second read when one opens (`transcript-opens-fast`), any wire field added or removed,
the look of a row, and scrolling anywhere but a transcript.

## Assumptions (verified at the base)

- `wireTools` in `internal/viewmodel/wire.go` builds `acpwire.WireCall`: `Args` and `Output` go through `capText`
  (`WireTextCap`, 4096); `Summary` and `SummaryLine` do not. `SummaryLine` in `rows.go` is `firstLine` of the summary.
- `acpwire.CallDetail` is a call's full detail, read on demand. It is not built from the capped values and stays whole.
- The app uses `WireCall.summary` only when `target` and `summaryLine` are absent, and for find.
- `SelectionLayer` (`app/lib/src/ui/thread/selection_layer.dart`) uses a raw `Listener`, which hears a finger's moves
  even after the list has won the gesture. `_move` starts a 16 ms timer, and `_tick` calls `jumpTo` within `Sizes.touch`
  of an edge. `jumpTo` also ends the person's drag.
- `Transcript` (`app/lib/src/ui/thread/transcript.dart`) moves its list with `jumpTo` in `_followSoon`, `_keepAnchor`,
  `_bringNear`, `_restoreAnchorSoon`, `_restSoon`, `_restoreSoon` and `_jumpToLive`. `_onScroll` sets `view.following`
  from `_atEnd` alone, whose slop is `Sizes.touch`.
- The measured faults reproduce in a widget test: `fixtureStore(steps: 60)` and `pumpThread` from
  `app/test/ui/thread/support.dart`, a touch gesture moved 15 px a frame, and `ScrollPosition.pixels` read each frame.

## Contracts

`internal/acpwire/stack.go`:

```go
// WireSummaryCap is the most bytes of a call's summary, and of its summary
// line, that a transcript carries. A row shows one line of either; the whole
// answer is the call's detail.
const WireSummaryCap = 400
```

`internal/viewmodel/wire.go`:

```go
// capSummary cuts s to acpwire.WireSummaryCap bytes at a character's start.
// A cut one ends in "…", within the cap.
func capSummary(s string) string
```

`app/lib/src/ui/thread/transcript.dart`:

```dart
/// Whether a person is moving the list now: a finger is on it, or it is still
/// gliding from one. Nothing else moves the list until it ends.
bool get _held;
```

## Task 1: A transcript carries short summaries

**Goal:** the size of a transcript no longer depends on how long a tool's one-line answer is (L1).

**Files:** `internal/acpwire/stack.go`, `internal/viewmodel/wire.go`, `internal/viewmodel/wire_test.go`.

**Steps**
1. Add the constant and `capSummary`. Use it on `Summary` and `SummaryLine` in `wireTools`, after scrubbing.
2. Do not set `Truncated` for it: that flag says the arguments or output were cut.
3. Leave `SummaryLine` in `rows.go` and `CallDetail` as they are: the terminal cuts to its own width.

**Tests**
- `TestWireCallSummaryIsCapped`: a 50 KB single-line summary gives both fields at 400 bytes or fewer, ending in "…".
- `TestWireCallSummaryCutsBetweenCharacters`: a summary of multi-byte characters stays valid UTF-8.
- `TestWireCallShortSummaryIsWhole`: a summary at the cap is unchanged.
- `TestCallDetailKeepsTheWholeSummary`: the detail of the same call is not cut.

**Verify:** `go vet ./... && go test ./internal/viewmodel/... ./internal/acpwire/... ./internal/acp/... ./internal/app/tui/...`

**Commit:** `Transcripts light 1: a call's summary is capped like its output` · `Plan-step: 1`

## Task 2: A finger scrolls and does not select

**Goal:** a drag by touch is only a scroll, and a hold selects (L2, L3).

**Files:** `app/lib/src/ui/thread/selection_layer.dart`, `app/lib/src/model/selection.dart`,
`app/test/ui/thread/selection_test.dart`, `app/test/ui/thread/touch_scroll_test.dart` (new).

**Steps**
1. `_down`, `_move` and `_tick` act for `PointerDeviceKind.mouse` alone. A finger, a stylus and a trackpad's pan leave
   `_last` null, so the timer never starts. Correct the comment in `_down`.
2. A long press by touch or stylus, from a recogniser with `supportedDevices` set to those, selects the word under it and
   opens the menu there. A link, a button or a row that has a long press of its own keeps it: the inner one wins.
3. `_showMenu` takes its choices: *Copy*, and after a long press also *Copy the message*, which copies the whole text of
   that row's node from the store. Keep the menu inside the window.
4. A tap by touch that nothing else takes clears the selection. The mouse's own rules do not change.

**Tests**
- `a finger dragged to the top edge keeps scrolling the same way`: 34 moves of −15 from near the bottom; every frame after
  the drag begins moves the list by 15, none backwards.
- `a finger dragged to the bottom edge keeps scrolling the same way`
- `a finger's drag selects nothing`
- `a mouse dragged to the edge still scrolls and selects`
- `holding a finger on a word selects it and offers copy`
- `copy the message copies all of it`
- `a tap clears what a hold selected`
- `holding a link does what the link does`

**Verify:** `cd app && flutter test test/ui/thread/selection_test.dart test/ui/thread/touch_scroll_test.dart`

**Commit:** `Transcripts light 2: a finger scrolls, a hold selects` · `Plan-step: 2`

## Task 3: Nothing moves the list under a person

**Goal:** the live end lets go, and corrections wait for the hand to leave (L4, L5).

**Files:** `app/lib/src/ui/thread/transcript.dart`, `app/test/ui/thread/touch_scroll_test.dart`,
`app/test/ui/thread/transcript_test.dart`.

**Steps**
1. Listen to the list's own `ScrollNotification`s, at depth 0. `_held` begins with a `ScrollStartNotification` that has
   `dragDetails` and ends with the `ScrollEndNotification` after it, so it covers the glide. It also ends if the list is
   disposed or replaced.
2. A `UserScrollNotification` whose direction is towards earlier rows sets `view.following` to false at once. A pointer
   wheel gives the same notification. Moves made by `jumpTo` give none, so our own never count.
3. `_onScroll` sets `following` to true only when the list is at the end and is not being moved towards earlier rows.
   While `_held` it leaves `following` alone; the end of the hold decides it from `_atEnd`.
4. While `_held`, `_followSoon` and `_keepAnchor` do not move the list. When the hold ends: at the end, follow; elsewhere,
   take the reading place anew with `_captureAnchor`, so an old one does not pull the list back.
5. *Jump to live*, find and a revealed row are the person's own acts and still move it.
6. Do not call `setState` for each scrolled pixel: `following` tells its listeners only when it changes, as now.

**Tests**
- `dragging up from the live end is not undone by new lines`: a step arrives every third frame while a finger moves 4 px a
  frame. Once the drag begins the list never moves towards the end.
- `a finger resting on the list is not moved by a new line`
- `a glide is not cut short by a new line`
- `one notch of the wheel away from the end stops following`
- `coming to rest at the end follows again`
- `jump to live still jumps during a stream`
- `a row that grows above keeps the reading place when nobody holds the list`

**Verify:** `cd app && flutter test test/ui/thread && flutter analyze`

**Commit:** `Transcripts light 3: nothing moves a transcript under a person's hand` · `Plan-step: 3`

## Final verification

```bash
go vet ./... && scripts/test.sh
cd app && dart format --output=none --set-exit-if-changed lib test && flutter analyze && flutter test test/ui/thread test/ui/shell test/design_rules_test.dart
```

Update the selection and following rules in `docs/studio-flutter/design-system.md` ("scrolling follows only while the
reader is at the live end") with L2–L5.

## Integration note

No wire field changes, so an old Studio reads a new daemon and the reverse. Existing conversations shrink when their
agent next starts on the new build, because the cut is made when the transcript is read, not when it is stored.
`transcript-opens-fast` also changes how a transcript is read; the two touch different functions, and either may merge
first.
