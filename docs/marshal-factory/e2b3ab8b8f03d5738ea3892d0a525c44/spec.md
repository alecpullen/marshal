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