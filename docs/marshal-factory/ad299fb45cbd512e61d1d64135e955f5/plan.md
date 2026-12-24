# Threads on the daemon, small faults: implementation plan

**Goal.** Four faults found while threads were built are fixed.

**Spec.** `docs/threads-daemon-polish/feature-spec.md` (D1 to D4).

**Base commit.** `b17ef1fc4` on `main`.

**Non-goals.** No change to the wire, to the Studio, or to when a thread is woken.

**Assumptions.**

- `factorySettingsVersion` covers a project's whole settings file, which is why any write moves it. An
  approval must still echo the current one, so the press reads it afresh.
- The Studio reads the update by the shape of its item lines (`app/lib/src/model/thread_wake.dart`), so
  the opening sentence may change and those lines may not.

## Contracts

In `web/bridge/thread_ready.go`, `threadReadyRecord` gains:

```go
	// Resolved is, for each project, a digest of the configuration its plans
	// would be approved with when the card was made. A record from before it
	// existed has none, and is compared by Settings as it always was.
	Resolved map[string]string `json:"resolved,omitempty"`
```

```go
// threadResolvedDigest is a digest of what approving this project's plans
// would freeze: each plan's configuration after the project's defaults, the
// resolved subagent settings, and the verification catalog. Two settings files
// that resolve alike have one digest.
func (s *Server) threadResolvedDigest(ctx context.Context, projectID string, plans []threadReadySubmission) (string, error)
```

In `internal/acpwire`:

```go
// ThreadUpdatePrefix opens a prompt the daemon sent a thread's agent. It is
// contract.ThreadUpdatePrefix, repeated because internal/ does not import web/.
const ThreadUpdatePrefix = "[marshal-thread-update "

// ThreadUpdateWords is the one line such a prompt is drawn as, and false for
// any other prompt. It counts the item lines and quotes nothing.
func ThreadUpdateWords(prompt string) (string, bool)
```

## Task 1 — A card changes for a reason

**Goal.** D1.

**Files.** `web/bridge/thread_ready.go`, `web/bridge/thread_ready_test.go`,
`web/bridge/thread_ready_press_test.go`, `web/bridge/factory_http.go`.

**Steps.**

1. Resolve through the function an approval uses, so the digest can never disagree with what is
   approved. If that function needs a stored item, split the resolving out of it and have both call it.
2. Store the digest when the card is made. `threadReadySettingsMoved` compares it when it is there, and
   compares versions when it is not. A digest that cannot be read counts as moved, as today.
3. The press rechecks the digest under the thread's press lock, then approves with the version it reads
   at that moment instead of the stored one. The factory's own check of that version stays, so a write
   between the two is still refused.

**Tests.**

- `TestAnUnrelatedSettingLeavesTheCardOpen`: change a budget the plans do not use.
- `TestAChangedReviewerChangesTheCard`, `TestAChangedCheckProfileChangesTheCard`
- `TestAPressAfterAnUnrelatedSettingApproves`
- `TestAnOlderCardIsStillComparedByVersion`

**Verify.** `go test ./web/bridge/ -run 'ThreadReady|Card|Press'`

**Commit.** `Threads on the daemon: Task 1 — a card changes for a reason`

## Task 2 — The update's words

**Goal.** D2 and D3.

**Files.** `web/bridge/thread_follow.go`, `web/bridge/thread_follow_test.go`, `internal/acpwire/thread_update.go`
(new) and its test, `internal/app/tui/transcript.go` and its test,
`web/bridge/boundary_test.go` only if a shared check already lives there.

**Steps.**

1. Open with "1 of this thread's work items waits on a question." or "3 of this thread's work items wait
   on questions." Count the items actually listed. Leave the item lines as they are.
2. Write `ThreadUpdateWords` for the shape `threadUpdatePrompt` writes. A restart notice may stand
   between the prefix and the items.
3. In the terminal's transcript, where a user message is drawn, draw such a prompt as one muted line. It
   is also left out of the message box's history and of the prompts offered for a rewind, as the person
   did not write it.

**Tests.**

- `TestTheUpdateCountsItsItems`
- `TestThreadUpdateWords`: one, three, a restart notice between, an ordinary prompt, and one that only
  quotes the prefix.
- `TestThePrefixesAreTheSame`: read the constant from the contract's source file, as another test that
  crosses that boundary does.
- `TestTheTranscriptDrawsAnUpdateAsOneLine`, `TestAnUpdateIsNotInTheMessageHistory`

**Verify.** `go test ./internal/acpwire/ ./internal/app/tui/ -run 'Update'` and
`go test ./web/bridge/ -run 'Thread'`

**Commit.** `Threads on the daemon: Task 2 — the update's words`

## Task 3 — Handed back once

**Goal.** D4.

**Files.** `web/bridge/marshal_watcher.go`, `web/bridge/marshal_watcher_test.go` or the file that tests its
hand-backs.

**Steps.** Have the pass's computation also say whether the state it leaves, written now or already on
disk, contains the hand-backs it was given. Record them when it does and the call returned no error. Keep the first
pass as it is, and never record one whose write failed.

**Tests.** `TestAHandBackAlreadyInTheStateIsRecorded`, `TestAFailedWriteRecordsNoHandBack`,
`TestAHandBackIsToldOnce`.

**Verify.** `go test ./web/bridge/ -run 'Watch|HandBack|HandedBack'`

**Commit.** `Threads on the daemon: Task 3 — handed back once`

## Final verification

- `go vet ./...`, `gofmt -l .`, `scripts/test.sh`, `go test ./web/...`
- `go test -race ./web/bridge/ -run 'Thread|Watch'`
- `git diff --check`
