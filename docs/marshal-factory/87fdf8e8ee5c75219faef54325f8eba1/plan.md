# A way out of a thread's card: implementation plan

**Goal.** A person can put away a thread's card that was partly finished, and a changed one,
so the plans left over can go on a new card.

**Spec.** `docs/thread-card-way-out/feature-spec.md` (W1 to W5).

**Base commit.** `35977f01d` on `main`.

**Non-goals.** No new route, wire field or card state. The rule for when a card is out of date
does not change.

**Assumptions.** `thread_ready` already refuses a document that has an item
(`TestThreadReadyRefusesADocumentWithAnItem`), so a new card can hold only the plans that were
not submitted.

## Contracts

No new function in Go. One signature stays and its rule changes, in
`web/bridge/thread_ready.go`:

```go
// threadReadyClose puts a card away: one that was not pressed ("keep talking"), or one whose
// press left something undone. What a press already submitted or started is kept as it is. A
// card whose press is finished answers errThreadReadyPressed.
func (s *Server) threadReadyClose(rec threadRecord, card string) error
```

In `app/lib/src/ui/marshal/talk_plans.dart`, no new declaration.

## Task 1: the daemon closes a partly finished card

**Goal.** `POST /api/threads/{id}/ready/{card}/close` closes a partly finished card, and a new
card can hold what was left.

**Files.** `web/bridge/thread_ready.go`, `web/bridge/thread_ready_press_test.go`.

**Steps.**

1. In `threadReadyClose`, move the `if stored.Closed { return nil }` check above the check of
   `stored.Card.Press`. A repeated close of a pressed card then answers success.
2. Replace the check of `stored.Card.Press` with: when `Press` is not empty, work out the
   card with `s.threadReadyCardView(rec, stored)` and answer `errThreadReadyPressed` unless its
   `State` is `contract.ThreadReadyPartial`. The route already holds the thread's lock, so a
   press cannot be running.
3. Write the function's new doc comment as Contracts has it.
4. In `threadReadyMake`, the refusal for a partial card becomes exactly:
   `The person's last press is not finished. They can finish it, or put the rest away, on the card.`

**Tests**, in `thread_ready_press_test.go`, with `newThreadReadyFixture`, `makeTwoPlanCard`,
`pressCard` and `flakyFactory`:

- `TestThreadCloseAPartialCard`: a start press leaves the second plan without an item; closing
  answers 200, the thread has no `ready`, the first plan's item keeps its state, and
  `itemIds` still names it.
- `TestThreadCloseAPartialCardUnderMovedSettings`: the same after the settings version moved,
  when a repeated press answers 409 `changed`.
- `TestThreadNewCardAfterPuttingTheRestAway`: after that close, `thread_ready` with only the
  second plan's document makes a card, and pressing it creates that one item.
- `TestThreadCloseAFinishedCardIsRefused`: a card whose press finished answers the same error
  as today, and stays.
- `TestThreadCloseTwice`: closing a partial card twice answers 200 both times.
- `TestThreadReadyRefusalNamesTheWayOut`: `thread_ready` during a partial card is refused with
  the text in step 4.

If an existing test asserts that a partial card cannot be closed, or asserts the old refusal
text, change that assertion to the new rule.

**Verify.** `go test ./web/bridge -run 'TestThread' -count=1` passes.

## Task 2: the Studio's buttons

**Goal.** A partly finished card offers *Put the rest away*, and a changed card *Keep talking*.

**Files.** `app/lib/src/ui/marshal/talk_plans.dart`,
`app/test/ui/talk/plans_card_press_test.dart`, `docs/studio-flutter/design-system.md`.

**Steps.**

1. In `_TalkPlansState.build`, case `threadReadyChanged`: set `quiet` to the same *Keep
   talking* action the open card has, with the same check that `press.sends == drawn`.
2. Case `threadReadyPartial`: set `quiet` to an action labelled `Put the rest away` that
   calls `_keepTalking()` under the same check, in both branches (settings moved or not).
3. In the branch where the settings moved, the line becomes exactly: `The project's settings
   changed, so the rest cannot be started from here. Approve the drafts on the Work page, or
   put the rest away and ask Marshal to show them again.`
4. In the `PlansCard` row of `docs/studio-flutter/design-system.md`, add that the quiet action
   is the way out in every state that still waits on the person.

The actions go through `ThreadPress.keepTalking`, which sends one request at a time and reads
the thread again on a refusal. Do not change `thread_press.dart`.

**Tests**, in `plans_card_press_test.dart`:

- Change `a changed card says what moved and offers nothing`: it now finds *Keep talking* and
  neither of the other two. Rename it `a changed card says what moved and offers only a way
  out`.
- `a changed card can be put away`: pressing *Keep talking* sends one close and no press.
- `a partial card can be put away`: pressing *Put the rest away* sends one close and no press.
- Extend `a partial card under moved settings cannot start the rest`: *Put the rest away* is
  there.

**Verify.** In `app/`: `flutter analyze` reports nothing, infos included, and `flutter test
test/ui/talk/plans_card_press_test.dart` passes.

## Final verification

- `gofmt -l web` prints nothing and `go vet ./...` passes.
- `scripts/test.sh` passes.
- In `app/`: `flutter analyze` reports nothing and `flutter test` passes.

## Integration note

The two tasks can ship together. An older Studio on the new daemon works as before. The new
Studio on an older daemon shows the refusal the daemon answers and reads the card again.
