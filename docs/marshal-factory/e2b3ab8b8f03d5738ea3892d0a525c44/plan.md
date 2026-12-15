# The composer: slash commands, file mentions and attachments

A plan to make a thread's composer do what the TUI's prompt does: run Marshal's
slash commands, mention a file in the work, and attach a text file. It also
removes the two buttons that do nothing. The **Findings** section is the spec.

- **Authored against**: `main` at `b7b238db`.
- **Needs**: `docs/external-agents/` plan 2 merged, because its task 11 changes
  the composer and the new-work model. Re-read the files each task names
  against `main` before starting.
- **Executed as**: one commit per task, `composer: task N — <title>`.
- **Verification runs on Linux.**

## How the findings were gathered

On 2026-12-03, by reading `main`.

## Findings

**Slash commands**

1. **The agent serves its commands, and the bridge does not relay them.**
   *(read)* `session/command_list` answers each command's name, description,
   arguments, group and kind: `headless`, `prompt` or TUI-only. A prompt
   command carries its `promptBody` (`internal/acpwire/commands.go`).
   `session/command` runs a headless one and answers `CommandResult`: `text`,
   or a `doc` panel of rows (`internal/acp/commands.go`). It refuses while a
   turn runs. The bridge has no route for either.
2. **A command's panel is rows, not a screen.** *(read)* `WireDoc` is a title,
   a footer and rows. A row is a header, a title with detail, a drill-in or an
   action that runs through `session/command_action`.

**Mentions**

3. **A prompt is one text block.** *(read)* `PromptRequest` is `{text}`
   (`contract/session.go`), and `Registry.PromptResult` sends a single `text`
   block. The agent also accepts `resource_link` blocks with an `https:` or
   `file:` URI without `..`, and writes each into the prompt as `Resource link:
   <name> (<uri>)` (`internal/acp/protocol.go`, `normalizePrompt`). It reads
   nothing behind the link. The model reads the file with its own tools.
4. **The Studio already lists a thread's files** for the inspector's Files tab
   (`files`, `FilesModel`).

**Buttons that do nothing**

5. **Attach and Dictate are disabled icons** in the kit's composer
   (`ui/kit/composer.dart`), with the tooltips `Attach: not in this phase` and
   `Dictate: not in this phase`.
6. **The agent accepts no image block.** *(read)* `normalizePrompt` refuses
   every type but `text` and `resource_link`. Images for external agents are
   `docs/external-agents/` plan 7.
7. **There is no rewind.** *(read)* No `session/…` method restores an earlier
   turn. Snapshots are reached only through `marshal snapshots`.

## Decisions

1. **The bridge relays the two command methods.** `GET
   /api/sessions/{id}/commands` lists them, and `POST
   /api/sessions/{id}/commands/{name}` runs one with `{args}`. TUI-only
   commands are not listed.
2. **`/` at the start of an empty composer opens the command menu.** Typing
   filters it. Choosing a prompt command puts its body in the composer for the
   person to send. Choosing a headless one runs it, with what follows its name
   as arguments split on spaces, as the TUI does. Its result is shown under the
   composer: text as text, a panel as read-only rows. A panel's actions are not
   offered.
3. **`@` opens a file menu**, filtered by what follows it, from the thread's
   file list. A chosen file is a chip in the composer and a link in the
   request. The Studio sends paths relative to the session's directory. The
   bridge makes the `file:` URI from the session's own working directory, so a
   containerized agent's path is right, and refuses `..` and absolute paths.
4. **Attach takes text files**, up to 256 KiB each and 1 MiB in all. Each is
   sent as a text block that begins `Attached file <name>:` with the contents in
   a fence. Anything else is refused at the picker with `Only text files can be
   attached. Images come with external agents.`
5. **Dictate goes.** The system's own dictation works in the field on macOS,
   iOS and in browsers that offer it, and a button that does nothing is worse
   than none.
6. **Rewind is not built here.** It needs an agent method that restores a turn
   and its snapshot together. That is agent work, for a later plan.
7. **The command and mention menus are one new kit piece**, `SuggestionMenu`:
   a list anchored to the caret that the keyboard drives. It is added through
   the design system's §10, not as a one-off.

## Non-goals

- Images (`docs/external-agents/` plan 7, finding 6).
- Rewind (decision 6).
- A command panel's row actions and drill-ins.
- Slash commands in the new-work composer, which starts work rather than
  continuing it.

## Contracts

```go
// web/bridge/contract/session.go

// PromptRequest is a POST /api/sessions/{id}/prompt body.
type PromptRequest struct {
	Text        string       `json:"text"`
	Links       []PromptLink `json:"links,omitempty"`
	Attachments []PromptFile `json:"attachments,omitempty"`
}

// PromptLink is a file the person mentioned, relative to the session's
// directory.
type PromptLink struct {
	Path string `json:"path"`
}

// PromptFile is a text file the person attached.
type PromptFile struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

// CommandInfo, CommandList, CommandRun ({args}) and CommandResult mirror
// internal/acpwire/commands.go's shapes, with WireDoc and its rows, as the
// contract's own types (web/ imports nothing from internal/).
```

```dart
// app/lib/src/client/bridge_client.dart
//   Future<CommandList> commands(String sessionId);
//   Future<CommandResult> runCommand(String sessionId, String name, List<String> args);

// app/lib/src/model/composer_model.dart (the thread composer's model) gains
//   List<CommandInfo> get commands;            // loaded once per thread
//   List<String> get mentions;                 // relative paths
//   List<PromptFile> get attachments;
//   Suggestions? get suggestions;              // what the open menu lists
//   CommandResult? get lastResult;
//   Future<void> attach(String name, Uint8List bytes);  // refuses non-text

// app/lib/src/ui/kit/suggestion_menu.dart (new)
class SuggestionMenu extends StatelessWidget {
  const SuggestionMenu({
    super.key,
    required this.items,       // (title, detail)
    required this.selected,
    required this.onChoose,
  });
}
```

## Task 1: The bridge relays commands, links and attachments

**Goal.** A session's commands can be listed and run through the bridge, and a
prompt can carry links and attachments.

**Files.** `web/bridge/contract/session.go`, `web/bridge/contract/commands.go`
(new), `web/bridge/http.go`, `web/bridge/registry.go`, `web/bridge/commands_test.go`
(new), `web/bridge/registry_test.go`, `app/lib/src/client/contract.g.dart`
(regenerated)

**Steps.**
1. Add the contract types (Contracts). Mirror `acpwire`'s JSON exactly, and
   check it with a new shared fixture, `test/contract/commands.json`, added to
   both `fixtureFiles` (`web/bridge/contract/fixture_test.go`) and the Dart
   fixture test's list.
2. `GET /api/sessions/{id}/commands` calls `session/command_list` and leaves
   out TUI-only commands. `POST …/commands/{name}` calls `session/command` with
   the args, and answers the result. The agent's "already has an active turn"
   is a 409 with `Wait for the turn to finish.`
3. Add `Registry.PromptRequest(ctx, id, PromptRequest)`, and make
   `PromptResult` call it with `PromptRequest{Text: text}`, so the seven
   existing callers (factory workers, intake, recipes, MCP tools) are
   unchanged. It sends the text block, then one text block per attachment, then
   one `resource_link` per link, named by its base name, with a URI made from
   the session's `Cwd` and the path. A path that is absolute or contains `..` is
   a 400 before anything is sent. Only the prompt route calls it with links or
   attachments.
4. Tests: `TestCommandsListLeavesOutTUIOnly`, `TestCommandRunsAndAnswers`,
   `TestCommandDuringATurnIsAConflict`, `TestPromptSendsLinksAsResourceLinks`
   (the agent receives `file://<cwd>/<path>`),
   `TestPromptRefusesAnEscapingLink`, and `TestPromptSendsAttachmentsAsText`.

**Verify.** `go test ./web/bridge/... -run 'TestCommand|TestPrompt|TestContract|TestDartContract' -count=1`

## Task 2: The kit has a suggestion menu

**Goal.** One kit component lists suggestions at the caret, driven by arrows,
Enter and Escape.

**Files.** `docs/studio-flutter/design-system.md`, `app/lib/src/ui/kit/suggestion_menu.dart`
(new), `app/lib/src/ui/kit/kit.dart`, `app/lib/src/ui/gallery/gallery.dart`,
`app/test/kit/suggestion_menu_test.dart` (new), the gallery goldens

**Steps.**
1. The design system's component list gains `SuggestionMenu`, with its
   tokens, states (some items, none, loading) and keyboard behaviour.
2. Build it from tokens only. Each item is a title in mono and a detail in
   muted small text. The selected item uses the selection surface the kit's
   `Menu` uses.
3. Add it to the gallery and regenerate the goldens on macOS.
4. Tests: arrows move the selection, Enter chooses, Escape closes, and an empty
   list says `No matches`.

**Verify.** `cd app && flutter analyze && flutter test test/kit/suggestion_menu_test.dart test/design_rules_test.dart test/tooltips_test.dart test/overflow_test.dart`

## Task 3: Slash commands run from the composer

**Goal.** `/` in a thread's composer lists the session's commands, and choosing
one fills the prompt or runs the command and shows its answer.

**Files.** `app/lib/src/client/bridge_client.dart`, `app/lib/src/model/composer_model.dart`,
`app/lib/src/ui/thread/thread_composer.dart`, `app/lib/src/ui/kit/composer.dart`,
`app/lib/src/ui/thread/command_result.dart` (new), `app/test/model/composer_model_test.dart`,
`app/test/ui/thread/commands_test.dart` (new), `app/test/support/screens.dart`

**Steps.**
1. Add `commands` and `runCommand` to the client.
2. The composer model loads the commands the first time `/` is typed in an
   empty composer, and lists the ones whose name starts with what follows it.
   A list that fails to load says so in the menu.
3. Choosing a prompt command replaces the text with its `promptBody`. Choosing
   a headless one, or pressing Enter on `/<name> <args>`, runs it.
4. `command_result.dart` draws a result under the composer: `text` as
   paragraphs, and a `doc` as its title, its rows (headers, then title and
   detail) and its footer. A row with an action is drawn without it. The
   result can be dismissed.
5. Register screen cases for a text result, a panel result and a refused
   command.
6. Tests: `'slash lists commands'`, `'a prompt command fills the composer'`,
   `'a headless command shows its text'`, `'a panel is drawn as rows'`, and `'a
   command during a turn says to wait'`.

**Verify.** `cd app && flutter analyze && flutter test test/model/composer_model_test.dart test/ui/thread test/states_test.dart test/tooltips_test.dart test/overflow_test.dart`

## Task 4: Files can be mentioned

**Goal.** `@` in a thread's composer offers the thread's files, and a chosen
file is sent as a link.

**Files.** `app/lib/src/model/composer_model.dart`, `app/lib/src/ui/thread/thread_composer.dart`,
`app/lib/src/ui/kit/composer.dart`, `app/lib/src/ui/shell/shell.dart`,
`app/test/model/composer_model_test.dart`, `app/test/ui/thread/mentions_test.dart` (new)

**Steps.**
1. The composer reads the same file list the inspector's Files tab reads for
   this thread. A thread with none offers no mentions, and `@` types an `@`.
2. `@` followed by text lists matching paths, best match first: the base name
   starts with it, then contains it, then the path contains it. At most 50.
3. A chosen path becomes a chip in the composer, which can be removed, and is
   sent in `links`. The `@query` text is removed from the prompt.
4. Tests: `'@ lists the thread’s files'`, `'a chosen file is sent as a link'`,
   `'a removed chip is not sent'`, and `'a thread without files types @'`.

**Verify.** `cd app && flutter analyze && flutter test test/model/composer_model_test.dart test/ui/thread`

## Task 5: Text files can be attached, and Dictate goes

**Goal.** The paperclip attaches text files, and the microphone is gone.

**Files.** `app/pubspec.yaml`, `app/pubspec.lock`, `app/lib/src/ui/kit/composer.dart`,
`app/lib/src/model/composer_model.dart`, `app/lib/src/ui/thread/thread_composer.dart`,
`app/test/model/composer_model_test.dart`, `app/test/ui/thread/attachments_test.dart`
(new), `app/test/kit/composer_test.dart`, `docs/studio-flutter/design-system.md`

**Steps.**
1. Add `file_selector`, the Flutter team's own picker, which works on macOS
   and the web. Record the version in the PR.
2. `attach` decodes the bytes as UTF-8, and refuses on a decode failure or a
   NUL byte, with decision 4's words. It also refuses past 256 KiB for one file
   or 1 MiB in all, naming the limit.
3. An attachment is a chip with its name and size, removable, and sent in
   `attachments`.
4. Remove the microphone from the kit's composer and from the gallery, and
   update the design system's composer section.
5. Tests: `'a text file attaches'`, `'a binary file is refused'`, `'the limits
   are enforced'`, `'attachments are sent'`, and `'the composer has no
   microphone'`. Update the composer's golden on macOS.

**Verify.** `cd app && flutter analyze && flutter test test/model/composer_model_test.dart test/ui/thread test/kit test/tooltips_test.dart`

## Final verification

1. `go vet ./... && CGO_ENABLED=1 go build ./...`
2. `scripts/test.sh` from the repository root.
3. `cd app && flutter analyze && flutter test`
4. `cd app && flutter build web --base-href / --no-web-resources-cdn --output ../share/marshal/studio`
5. Revert each of these alone and watch a named test fail: task 1's `..`
   refusal; task 1's TUI-only filter; task 3's prompt-command fill; task 5's
   binary refusal.
6. On a throwaway daemon with a model the user names: run `/help` (or the
   first headless command listed), mention one file, attach one text file, and
   send. Confirm in the agent's transcript that the prompt held the link and the
   attachment. Record it in the PR.

## Integration notes

- `docs/external-agents/` plan 7 adds image blocks to the prompt. It should add
  a field beside `links` and `attachments`, not replace the request type again.
- The real-bridge plan's table gains `commands` and `runCommand`. Cover them in
  its fleet area.
- A containerized agent's viewers are limited to
  `contract.ContainerViewerMethods`. The command methods go through the
  bridge's control connection, not a viewer, so that list is unchanged. Confirm
  this in task 1 with a containerized fixture if one exists.
