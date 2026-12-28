# Marshal page 1: the daemon keeps what Factory watch said

**Goal:** a client can show Factory watch's last updates, and its answer to a message, without a transcript.
**Spec:** `docs/marshal-page/feature-spec.md`, P7 and P9
**Factory key:** `marshal-page-1`
**Needs:** nothing
**Base commit:** `7deb48668b4c18d0255c7199e4d7c23ce2f33b33`
**Non-goals:** any screen; another model call; the words of threads other than Factory watch; words for updates sent before this change.

**Assumptions, verified at the base:**

- `marshalSendUpdate` (`web/bridge/marshal_update.go`) records a `MarshalUpdate`, then runs `go admission.dispatch()`. The dispatch returns when the turn has ended, as `threadDeliver` in `web/bridge/threads.go` relies on.
- `Registry.Turn` (`web/bridge/registry_turn.go`) answers the last finished turn, with its `FinalMessage`.
- A person's message to Factory watch arrives at `POST /api/sessions/{id}/prompt` (`web/bridge/http.go`), which admits it and calls `s.answerSend`. That runs the same kind of dispatch.
- `coordinatorPrimaryConversation` names Factory watch's session and registry. `WatcherApply` is the store's one way to change the watch state, and tells clients when the change is visible.

Commit each task with the subject `marshal-page-1: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```go
// web/bridge/contract/marshal_watch.go

// MarshalUpdate gains:
	// Text is what Marshal wrote about it, at most 240 characters and one
	// paragraph. "" while the turn runs, when it failed, and for an update from
	// before this field.
	Text string `json:"text,omitempty"`

// MarshalWatching gains:
	// Reply is Marshal's answer to the person's newest message, nil before the
	// first.
	Reply *MarshalReply `json:"reply,omitempty"`

// MarshalReply is the end of one turn a person's message started.
type MarshalReply struct {
	RequestID string    `json:"requestId"` // of the message
	Text      string    `json:"text"`      // at most 600 characters
	At        time.Time `json:"at"`
}

// web/bridge/marshal_said.go (new)

const (
	marshalUpdateTextLimit = 240
	marshalReplyTextLimit  = 600
)

// marshalPlainText is a message as a small box shows it: its paragraphs joined
// by a space, without Markdown's marks for bold, code, headings, list items and
// links (a link keeps its words), cut at a word with "…" past limit characters.
func marshalPlainText(message string, limit int) string

// marshalTurnText reads what the turn that just ended said, "" when it cannot
// be read within ten seconds or the turn did not end normally.
func marshalTurnText(ctx context.Context, reg *Registry, sessionID string) string

// marshalKeepUpdateText stores the words of update id.
func (s *Server) marshalKeepUpdateText(store *marshalWatchStore, id, text string)

// marshalReplyDispatch wraps the dispatch of a person's message to Factory
// watch, so its answer is kept when the turn ends. It answers dispatch itself
// for any other session, for a nil dispatch and for an empty request id.
func (s *Server) marshalReplyDispatch(reg *Registry, sessionID, requestID string, dispatch func()) func()
```

## Task 1: The contract

**Goal:** the two fields are on the wire and in the app's generated client.
**Files:** `web/bridge/contract/marshal_watch.go`, `app/lib/src/client/contract.g.dart`.

**Steps:**

1. Add the fields and the type.
2. Regenerate: `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.

**Verify:** `go test ./web/bridge/contract/... && cd app && flutter analyze`

## Task 2: Keep the words

**Goal:** each finished turn of Factory watch leaves its words in the watch state.
**Files:** `web/bridge/marshal_said.go`, `web/bridge/marshal_said_test.go`, `web/bridge/marshal_update.go`, `web/bridge/marshal_watch_store.go`, `web/bridge/http.go`.

**Steps:**

1. Write `marshalPlainText`. A code block becomes nothing, so the box never shows half of one.
2. In `marshalSendUpdate`, replace `go admission.dispatch()` with a goroutine that dispatches, reads `marshalTurnText`, and calls `marshalKeepUpdateText`. Text that is empty writes nothing.
3. `marshalKeepUpdateText` finds the update by its id and does nothing when it is gone. It answers a visible change, so clients read again.
4. In the prompt route of `http.go`, set `admission.dispatch = s.marshalReplyDispatch(…)` after `marshalWatchPersonSpoke` and before `answerSend`. A new reply replaces the one before it.
5. Copy `Reply` where `marshal_watch_store.go` copies the watching state, in the snapshot and in the undo of a failed write, so no caller shares the pointer.

A turn that ends while the daemon restarts leaves no words. The update then shows as it did before this change.

**Tests**, with the fixture of `marshal_update_test.go`:

- `TestMarshalPlainText`, with a table: two paragraphs, bold and code, a link, a list, a code block, a cut at a word, characters of more than one byte.
- `TestUpdateKeepsItsWords`: the text is stored under the update that started the turn, and clients are told once.
- `TestUpdateOfAFailedTurnHasNoWords`.
- `TestReplyToAPersonIsKept`: it carries the message's request id, and the next one replaces it.
- `TestReplyIsForFactoryWatchOnly`: a prompt to another session leaves the watch state alone.
- `TestWatchStateKeepsWordsAcrossARestart`.

**Verify:** `go test ./web/bridge/ -run 'TestMarshalPlainText|TestUpdate|TestReply|TestWatchState|TestPersonPaths'`

## Final verification

```bash
gofmt -l web/bridge
go vet ./...
go test ./web/...
```

**Integration note:** both fields are left out when empty, so an older client reads the watch as before.
