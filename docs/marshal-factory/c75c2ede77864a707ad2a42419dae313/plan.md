# A thread keeps what is being typed: plan

**Goal:** text typed in a thread is never lost to a reconnect, a rebuilt page or a reload.
**Spec:** `docs/thread-unsent-text/feature-spec.md`
**Factory key:** `thread-unsent-text`
**Needs:** nothing
**Base commit:** `788d434059963886323be1f7bdbf199576a44de0`
**Non-goals:** no daemon or wire change; no change to how sending, working or thinking look; attachments and mentioned files are not saved.

**Assumptions, verified at the base:**

- `_ShellState._bodyContent` in `app/lib/src/ui/shell/shell.dart` returns `content` alone when the state is null and a `Column` around it when stale. A trial test counted a second `initState` of the content when the state went from null to stale. The change in Task 1 step 1 was tried at the base: the count stayed at one, and `test/ui/shell_test.dart`, `test/ui/shell` and `test/states_test.dart` passed.
- `_ShellState._contentOf` wraps the place in a `Column` only while `widget.notice` is set: the same fault.
- `_TalkPageState._follow` in `app/lib/src/ui/marshal/talk_page.dart` makes `ThreadViewState()` when the session changes, and `_release` disposes it.
- `ComposerModel._clearDraft` sets `view.draft = ''` only once a send is accepted, and a failed send leaves the draft.
- `ComposerModel._sendAgain` returns at once on a disposed composer, so an `Outgoing.again` made by a page that is gone does nothing.
- `TalkDesk._composer` holds the request IDs of unsettled sends in a local `pending` map, so a new composer would mint a new ID for the same message.

Commit each task with the subject `thread-unsent-text: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```dart
// app/lib/src/model/thread_drafts.dart

/// The text typed and not sent in each thread, kept on this device.
///
/// It reads the store again before each change, so two windows of one browser
/// do not undo each other. Without a store it holds the text for this visit.
class ThreadDrafts {
  ThreadDrafts({this.read, this.write});

  /// The key the texts are kept under.
  static const key = 'talk-unsent';

  /// The most threads whose text is kept; the one typed in longest ago goes.
  static const most = 50;

  final String? Function(String key)? read;
  final void Function(String key, String value)? write;

  /// The text kept for a thread, or '' when there is none or what the device
  /// holds cannot be read.
  String of(String host, String threadId);

  /// Keeps [text] for a thread, as the one typed in last. Empty text forgets
  /// the thread.
  void keep(String host, String threadId, String text);
}
```

The value under `talk-unsent` is a JSON list, the thread typed in longest ago first:

```json
[{"host": "local", "thread": "t-1", "text": "half a thought"}]
```

```dart
// app/lib/src/model/talk_desk.dart, on TalkDesk

/// The unsent text of every thread.
late final ThreadDrafts drafts = ThreadDrafts(
  read: readPreference,
  write: writePreference,
);

/// The view of one thread's session: its unsent text, the messages on their
/// way, and where it was being read. The desk owns it, so it outlives the
/// page; a caller never disposes it. A thread given a new session gets a new
/// view, with the text the thread had.
ThreadViewState viewFor(String host, String threadId, String sessionId);
```

```dart
// app/lib/src/model/thread_view_state.dart, on Outgoing

/// The whole request it was sent as, for a composer that takes it over.
PromptRequest? request;
```

```dart
// app/lib/src/model/composer_model.dart, on ComposerModel

/// Makes this composer the one that sends the view's unsettled messages
/// again, in place of the closed composer that first sent them. A message
/// with no [Outgoing.request] is left as it is.
void takeOver();
```

`TalkDesk._composer` gains one named parameter, `Map<String, String>? requestIds`: the IDs of unsettled sends, by content. Null makes a new map, as today.

## Task 1: The place stays under a stale mark and a notice

**Goal:** a mark or notice that comes or goes never rebuilds the place.

**Files:** `app/lib/src/ui/shell/shell.dart`, `app/test/ui/shell_test.dart`, `docs/studio-flutter/design-system.md`

**Steps:**

1. In `_bodyContent`, remove the early `if (state == null) return content;` and the `if (state == StateKind.stale) { … }` block. Leave the phone exception for Now, Agents and More where it is. After that exception and before the final `PageBody`, return one `Column` for both a null and a stale state:

   ```dart
   if (state == null || state == StateKind.stale) {
     // Stale keeps the last data and marks it: never present old data as
     // current, and never infer failure from a lost connection. The place is
     // the same child with and without the mark, so what is typed, open or
     // scrolled in it stays.
     return Column(
       crossAxisAlignment: CrossAxisAlignment.stretch,
       children: [
         if (state == StateKind.stale)
           Padding(
             padding: const EdgeInsets.fromLTRB(
               Layout.pageSide,
               Layout.pageTop,
               Layout.pageSide,
               0,
             ),
             child: StateMessage.stale(
               age: _oldestContact(),
               detail:
                   'The fleet has not answered; this is what it last said.',
             ),
           ),
         Expanded(key: const ValueKey('place'), child: content),
       ],
     );
   }
   ```

   The key matters: without it Flutter matches the children by position and builds the place again.
2. In `_contentOf`, always return the `Column`: `ShellNoticeLine` and its `Hairline` only while there is a notice, then `Expanded(key: const ValueKey('body'), child: body)`.
3. In `docs/studio-flutter/design-system.md` §7, where the stale state is described, add: "The mark comes and goes above the page; the page under it is never built again, so what is typed, open or scrolled in it stays."

**Tests** in `app/test/ui/shell_test.dart`, with a small stateful probe as the `content` that counts its `initState`:

- `a stale mark comes and goes over the same page`: state null, then stale, then null; one `initState`; the mark's text is shown only while stale.
- `a notice comes and goes over the same page`: a notice, then none; one `initState`.

**Verify:** `cd app && flutter test test/ui/shell_test.dart test/ui/shell test/states_test.dart` passes, and `flutter analyze` finds nothing.

## Task 2: Unsent text is kept for each thread

**Goal:** the device holds each thread's unsent text.

**Files:** `app/lib/src/model/thread_drafts.dart` (new), `app/lib/src/model/talk_desk.dart`, `app/test/model/thread_drafts_test.dart` (new), `app/test/model/talk_test.dart`

**Steps:**

1. Write `ThreadDrafts` as declared. Both methods read and decode the stored list each time. With no `read`, or when it returns null, use the list held in memory. A value that is not a JSON list, or an entry without three strings, counts as absent. `keep` removes the thread's entry, appends the new one unless the text is empty, drops entries from the front past `most`, holds the list in memory and writes it. It writes nothing when the text is what is already kept.
2. In `TalkDesk` add `drafts`, and `viewFor` over a map keyed by host, thread and session. A new view takes `drafts.of(host, threadId)` as its `draft`, then listens to itself and calls `drafts.keep` when its `draft` changed, as the `draft` getter does for the *New thread* box.
3. Dispose every view in `TalkDesk.dispose`, beside `_draft`. Keep the views of earlier sessions until then: a send under way may still settle on one.

**Tests** in `app/test/model/thread_drafts_test.dart`:

- `keeps each thread's text apart`: two threads, and one thread ID on two hosts.
- `empty text forgets the thread`
- `a second reader sees the first one's text`: two instances over one map, each keeping a different thread; both texts survive.
- `the fifty-first thread drops the one typed in longest ago`
- `a value it cannot read counts as nothing`: `not json`, `{}` and `[1]`.
- `without a store it keeps text for the visit`

**Tests** in `app/test/model/talk_test.dart`:

- `a thread's unsent text outlives the desk`: type through `viewFor(...).draft`, build a second desk over the same kept map, read it back.
- `a new session keeps the thread's unsent text`: `viewFor` with `s-1`, type, then `viewFor` with `s-2`.

**Verify:** `cd app && flutter test test/model/thread_drafts_test.dart test/model/talk_test.dart` passes.

## Task 3: A message on its way survives its page

**Goal:** a composer can take over the messages an earlier one sent, under the same IDs.

**Files:** `app/lib/src/model/thread_view_state.dart`, `app/lib/src/model/composer_model.dart`, `app/lib/src/model/talk_desk.dart`, `app/test/model/composer_model_test.dart`, `app/test/model/talk_test.dart`

**Steps:**

1. Add `Outgoing.request`, and set it in `ComposerModel._sendMessage` where `out.again` is set.
2. Add `ComposerModel.takeOver`: for each of `view.outgoing` with a `request`, set `again` to `() => _sendAgain(out, request)`.
3. In `TalkDesk`, keep a map of request IDs for each host and thread, and pass it to `_composer` from `composerFor` as `requestIds`; `_composer` uses it in place of its local `pending` map. Call `takeOver()` on the composer `composerFor` returns. The *New thread* composer passes nothing and behaves as before.

**Tests:**

- `composer_model_test.dart`, `a new composer sends an earlier one's failed message again`: a send fails, the composer is disposed, a second one over the same view takes over; `again()` posts the same text, links and attachments, and the message settles as sent.
- `talk_test.dart`, `sending again from a new box repeats the request ID`: the first POST of a thread's message fails, a second `composerFor` over the same view sends it again; both bodies carry one `requestID`.
- `talk_test.dart`, `a message accepted after its box closed clears the kept text`: hold the POST's answer, dispose the composer, answer with success; `desk.drafts.of` is empty.

**Verify:** `cd app && flutter test test/model/composer_model_test.dart test/model/talk_test.dart test/model/composer_receipts_test.dart` passes.

## Task 4: The thread page uses the kept view

**Goal:** a thread's page, however often it is built, shows the text that was typed.

**Files:** `app/lib/src/ui/marshal/talk_page.dart`, `app/test/ui/talk/unsent_test.dart`

**Steps:**

1. In `_follow`, take the view from `widget.desk.viewFor(host, thread.id, session)` in place of `ThreadViewState()`.
2. Where `takeFirst` answers, add its message as today, and set the draft to `first.typed` only when that is not empty.
3. In `_release`, stop disposing `_view`; still set it to null.

**Tests** in `app/test/ui/talk/unsent_test.dart`, with `pumpThread`'s `desk` and `preferences`:

- `text typed in a thread survives its page being rebuilt`: type, replace the page with an empty box, pump it again with the same desk; the field shows the text.
- `text typed in a thread survives a reload`: the same with a new desk over the same `preferences`.
- `each thread shows its own text`: type in one, open another, come back.
- `a sent message leaves nothing behind`: type, send, accepted; pump the page again; the field is empty and the message is not drawn twice.
- `a refused message is still in the box after a rebuild`: the send fails, pump again; the text and the reason are there.
- `text survives the window crossing the phone width`: a `Shell` whose `content` is the `TalkPage`, pumped at 1200 wide, then 390, then 1200.

**Verify:** `cd app && flutter test test/ui/talk test/ui/shell` passes.

## Final verification

Run these separately, since each is slow:

- `cd app && dart format --output=none --set-exit-if-changed lib test`
- `cd app && flutter analyze`
- `cd app && flutter test --exclude-tags browser`

No screen changes its look, so no golden image changes. If one does, the change is wrong: do not regenerate it.

**Integration:** only the Studio's build changes; the daemon and the wire are untouched. Text typed before this ships is not carried over.
