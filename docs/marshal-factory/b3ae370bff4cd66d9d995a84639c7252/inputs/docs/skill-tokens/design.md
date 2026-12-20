# `:<skill>` — skill activation from the composer

## Context

Skills are loaded into a session in two ways today: the model calls the
`skill.load` tool itself, or the person picks a copy in `/skills` and presses
"Load now". There is no way to name a skill from the composer, so a person who
wants a particular skill in front of the model for the next turn has to either
leave the composer, open the `/skills` panel, load it there, and come back —
or wait and hope the model notices the skill in the roster.

Other agents use slash commands (`/skill`) or a `$skill` sigil. Marshal's `/`
is its command namespace, and `/skills` already exists as the management panel,
so adding one slash command per installed skill would pollute the command list
and collide with a command named like a skill. This design uses a colon
instead: `:<skill>`, with a completion menu shaped like the existing `/` and
`@` popups.

A skill named in the composer is the person's own request, not a tool call the
model decided on. That distinction shapes the whole design: activation
bypasses the skill load gate, and an already-active skill is a success rather
than the panel's refusal.

## Design

### 1. Scope & architecture

`:<skill>` is a composer token in the TUI that names a skill to load into the
session before the turn starts. Ten behaviours are settled:

1. **On send**, the named skill activates into the session (the same load the
   `/skills` panel's "Load now" performs) and the token is stripped from the
   text the model receives. The rest of the message is the turn's prompt.
2. **A token that cannot activate** refuses the send and keeps the draft, with
   a note. Nothing goes out.
3. **Word-start `:name`, anywhere in the message**, several allowed. A word
   start is the start of the input or the byte after whitespace — the same
   boundary `@file` already uses.
4. **Unknown word-start `:`** over skill-name characters refuses with
   `unknown skill :tddd`; words that don't look like a skill reference
   (`:D`, `:100:`, `:)`) stay literal text. `\:name` escapes to the literal
   `:name`.
5. **An already-active skill is a success** — the token is stripped and the
   message is sent.
6. **The skill load gate is bypassed** — the person's own request is explicit
   consent. The gate keeps guarding the model's `skill.load` tool only.
7. **A token-only message still runs a turn**: its user message is the
   synthesized line `Follow the loaded skill: <name>` (the skill body
   instructs the agent; an empty user message is rejected by some providers).
8. **The completion menu** lists one row per declared skill name — the copy
   the session resolves — with its description and state marks (active,
   load-blocked). Accepting inserts `:name ` (trailing space).
9. **While a turn is running**, the token activates now and the stripped text
   is steered; a refusal keeps the draft and steers nothing.
10. **The load is the existing load**: the transcript shows the same skill tag
    the panel's "Load now" posts, with no extra confirmation.

**Where each half lives:**

| Part | Lives in | Because |
|---|---|---|
| Token grammar (word-start `:`, name over `[A-Za-z0-9_-]`, `\:` escape, strip) | pure scanner in `internal/skills`, called from `internal/acp/service` | prompt logic stays agent side; the scanner is unit-testable without a session |
| Activation + refusal | `internal/acp/service` `Prompt` and `Steer` (`turns.go`, `controls.go`) | the service already owns skill loading; no new ACP method is needed |
| `:` trigger + completion menu | `internal/app/tui` (`completions.go`, `model.go`, `console.go`) | rendering only, fed by the existing `session/skills_list` |
| Refusal answer | `internal/app/tui` on a new `acpwire.CodeSkillUnavailable` | the same shape as the existing `CodeVisionUnsupported` draft restore |
| Active mark in the menu | a new `Active bool` on `acpwire.SkillEntry` | `LoadBlocked` already carries the panel's "already active" wording; parsing English in the TUI would be fragile |

**Ordering.** `Prompt` activates first (`skills.LoadSkillIntoSession` posts
the body and the skill tag and marks the skill active), then starts the turn,
so the first model call already sees the body through `appendSkillBodies`
(`internal/agent/route.go:669`). `Steer` activates first, then pushes the
stripped text, so the running turn's next boundary sees the body. A refusal
activates nothing, starts no turn, and queues nothing.

**Precedent.** `@path` tokens (`internal/agent/atfile.go`) already stay in the
prompt text and are parsed agent side; the TUI only completes them. This
design follows that shape: the TUI knows how to complete `:` from the skill
listing and how to restore a refused draft; the meaning of a token is decided
by the agent side.

**Not touched.** `session/skills_load` and the `/skills` panel keep their
"already active — unload it first" refusal; the skill load gate keeps guarding
the model's `skill.load` tool; a `/command` line (`/review :tdd`) is dispatched
as a command and never parsed for tokens; `@path` pinning and the `skill.load`
tool are unchanged; no new ACP method is added.

### 2. Components & data flow

#### Pure scanner — `internal/skills/skilltoken.go`

```go
// SkillToken is one word-start :<word> candidate in a prompt text: the name
// after the colon and the byte range the token covers (the ':' included).
type SkillToken struct {
	Name  string
	Start int
	End   int
}

// ScanSkillTokens returns every word-start :<word> candidate in text, in
// order. A candidate starts at ':' at the start of text or immediately
// after ASCII whitespace, and its name is the non-empty run of
// [A-Za-z0-9_-] after the colon. A '\' immediately before such a ':'
// escapes it: the colon is not a candidate.
func ScanSkillTokens(text string) []SkillToken

// LooksLikeSkillName reports whether name looks like a skill reference for
// refusal purposes: a lowercase ASCII letter followed by one or more
// [a-z0-9_-]. ':D', ':100:' and ':)' never look like one.
func LooksLikeSkillName(name string) bool

// CutSkillTokens returns text with each token range in drop removed, with
// the run of spaces/tabs that follows the token when there is one (else the
// run that precedes it), every '\:' unescaped to ':', and leading and
// trailing spaces/tabs trimmed. Newlines are left alone.
func CutSkillTokens(text string, drop []SkillToken) string
```

- Candidates cover `[A-Za-z0-9_-]`, so an installed skill whose declared name
  has uppercase letters or digits still activates by token.
- `LooksLikeSkillName` is what refuses an unknown word: `:tddd` refuses, `:D`,
  `:100:`, `:)` stay literal, `\:tddd` stays literal.
- Punctuation immediately after a token is not part of it and stays in the
  text (`use :tdd.` means the token is `:tdd`, the `.` remains).

#### Agent-side resolution — `internal/acp/service/skilltokens.go`

```go
// resolveSkillTokens parses text for :<skill> tokens and activates each one.
// It validates every token before the first load (a refusal activates
// nothing), then loads each name with skills.LoadSkillIntoSession — the same
// entry point the panel's "Load now" and skill.load use, so the gate is
// never consulted and an already-active skill is a success. It returns the
// text the turn carries; when nothing remains of it, the text becomes
// "Follow the loaded skill: <name>." (plural for several).
func (s *Session) resolveSkillTokens(text string) (out string, names []string, err error)
```

Rules, in order:

1. Candidate names are resolved against the session's index (`s.index()`,
   `internal/acp/service/skills.go:82`).
2. A candidate whose name the index holds is dropped and scheduled for
   activation; names are deduplicated in first-appearance order.
3. A candidate whose name the index lacks is refused when
   `LooksLikeSkillName` matches it; otherwise it is kept literal in the text.
4. After every candidate is decided, each scheduled name is loaded with
   `skills.LoadSkillIntoSession(index, s.state, name)`
   (`internal/skills/tool.go:43`). The loader posts the `ContentTypeSkillBody`
   body (`WrapBody`) and the `ContentTypeSkill` tag, marks the skill active,
   applies `skills.max_active` eviction, and treats an already-active skill as
   a success that resets its body age with no second body block. The gate
   (`session.SkillGateApplies`) is never consulted on this path.
5. `CutSkillTokens` produces the text the turn carries. When the trimmed
   result is empty and at least one name activated, the text is
   `Follow the loaded skill: <name>.` for one name and
   `Follow the loaded skills: <name>, <name>.` for several, in activation
   order.
6. A text with no `:` returns unchanged with no names — the cheap path.

#### Call sites

- `internal/acp/service/turns.go:79` `Prompt`: parse after the `closed`
  check and **before** the `currentRunner` check, so a prompt that cannot
  start and is requeued (`s.requeue(params)`) carries the parsed text rather
  than the tokens. `params.Text = out` before the turn starts. A
  `WatchResume` prompt writes its own text and ignores `Text`, so it is not
  parsed.
- `internal/acp/service/controls.go:20` `Steer`: parse before
  `s.state.PushSteering`; a refusal returns the error and pushes nothing.
- `SendNow` is not parsed: `/send-now`'s payload is literal steering text by
  design.

#### Listing gains active state

- `internal/acpwire/browsers.go:34` `SkillEntry` gains one field:

  ```go
  Active bool `json:"active,omitempty"`
  ```

- `internal/acp/service/skills.go:125` `Skills()`: sets
  `Active: s.state.HasActiveSkill(candidate.Skill.Name)`. `LoadBlocked` keeps
  its wording for the panel.

#### TUI completion — `completions.go`, `model.go`, `console.go`

- `completions.go:90` `completionKind`: a `completionSkill` kind.
  `completionItem` (`completions.go:98`) gains `Mark string`.
  `accept()` (`completions.go:221`): `completionSkill` sets
  `acceptedText = ":" + Text + " "`.
- `model.go:164` `Model`: `skillPopup *completionPopup` beside `cmdPopup`,
  `filePopup`, `setPopup`; a `skillItems []completionItem` cache (nil until
  the listing is fetched).
- `model.go:3623` `updateCompletionPopups`: a `:` branch after the
  `/` branch and before the `@` branch. A new `skillTrigger(value)` mirrors
  `fileTrigger` (`model.go:3790`): the last `:` at a word start and no
  whitespace between it and the end of the value; the query is the text after
  `:`. On opening the popup (it was not visible when the trigger matched),
  enqueue a call through `m.enqueueCall` that fetches `sess.Skills(ctx)`
  (`internal/acpclient/rpc/browsers.go:228`), builds the items, stores them,
  resets `m.lastInputForPopups` and re-runs `updateCompletionPopups`. While
  the popup stays visible, the cached items filter per keystroke.
- Item per declared `Name`: taken from the entry with `Effective`;
  `Text = Name`, `Description = Description`, `Disabled = LoadBlocked != ""
  && !Active`, `Mark = "active"` when `Active`, otherwise
  `"unavailable — " + LoadBlocked` when blocked. A failed listing becomes a
  single disabled row `(skills unavailable: <err>)`, like the `@` placeholder
  row.
- `model.go:3839` `activeCompletionPopup`, `model.go:3852`
  `dismissCompletionPopups`, `model.go:3875` `completionShouldSubmit`
  (false for `completionSkill` — keep editing, like `@file`),
  `model.go:3906` `acceptCompletion`, and `replaceTriggerToken`: add the
  `skillPopup` and the `:<word>` word-start case so accepting `:td` rewrites
  it to `:tdd `.
- `applyNewSession`: clears the skill popup and cache beside
  `m.cmdPopup.items = nil`.
- `console.go:278` `completionSection`: title `Skills`, hint
  `↑↓ select · ↵ insert · esc dismiss`; the display is `:`-prefixed for
  `completionSkill`; `Mark` renders dimmed after the name, before the
  description.

#### Send, refusal and steering — `keypress.go`, `vision.go`, `model.go`

- Enter (`keypress.go:380-430`) sends the raw line unchanged; tokens travel
  in `PromptParams.Text` (`internal/acpwire/turns.go:4`) or the `Steer` text.
  The stash `m.visionDraft = &visionDraft{line, text, images}` at
  `keypress.go:414` already holds every submitted line.
- `model.go:5634` `handleAgentFinished`: a branch beside the vision branch
  (`model.go:5657`) on `acpclient.IsCode(msg.err,
  acpwire.CodeSkillUnavailable)` restores the stashed line and images into
  the composer, notes the refusal's own message, and arms nothing.
  `restoreVisionDraft` (`vision.go:24`) is the model; only the
  `CodeVisionUnsupported` branch arms the alt+r override.
- `keypress.go:453` `submitLine`: the busy branch calls
  `m.sess.Steer(m.ctx, line)` (line 462) and ignores its error today. It
  checks the error: on `CodeSkillUnavailable` restore the same draft and note
  the message; nothing was steered.

#### End-to-end flow

`:` keystroke → `skillTrigger` → `sess.Skills` listing → `skillPopup` →
accept inserts `:tdd ` → Enter → `Prompt`/`Steer` text with tokens →
`resolveSkillTokens` → validate all → `LoadSkillIntoSession` per name (body +
skill tag + active) → `runner.Run` on the stripped text (or
`Follow the loaded skill: tdd.`) → `appendSkillBodies`
(`internal/agent/route.go:669`) puts the body on the wire. Refusal →
`CodeSkillUnavailable` → draft restored, note shown, no turn started,
nothing steered.

### 3. Error handling

**One error surface.** Refusals travel as a new `acpwire.Error` code,
`CodeSkillUnavailable = "skill_unavailable"` (`internal/acpwire/errors.go`,
beside `CodeVisionUnsupported` at line 38), returned by `session/prompt` and
`session/steer`. The message names the cause and the fix; the TUI shows it
verbatim as the note.

| Refusal | Message |
|---|---|
| Word looks like a skill reference, index lacks it | `unknown skill :tddd — this session has no such skill; write \:tddd to send the text literally` |
| Session has no index | `this session has no skill index — restart Marshal to build one` |
| `LoadSkillIntoSession` returns an error (defensive: validation missed it) | its own message, unchanged |

**Validate all, then activate.** Every candidate is decided against the index
before the first load. A refusal activates nothing, starts no turn and pushes
no steering; the leftmost offending token decides the message. Since
validation already covers the loader's only failure (an unknown skill),
activation after validation cannot leave half the tokens loaded; if the loader
still errors, the error is reported as-is and skills already loaded stay
loaded.

**What is never an error.** An already-active skill (the loader resets its
body age and succeeds); a word that does not look like a skill reference
(`:D`, `:100:`, `:)` — kept literal, never stripped); a `\:name` escape; a
token-only message (the synthesized prompt); a failing skills listing (the
menu shows one disabled row; sending is unaffected until a token is typed).

**TUI answers to `CodeSkillUnavailable`.**

- From `Prompt` (`model.go:5634` `handleAgentFinished`, beside the vision
  branch at 5657): restore the stashed draft (`m.visionDraft` — `line`, `text`,
  `images`) into the composer verbatim, tokens included, and note
  `msg.err.Error()`. Same mechanics as `restoreVisionDraft`; nothing is
  armed. Like the vision refusal it restores unconditionally.
- From `Steer` (`keypress.go:453` `submitLine` busy branch): on
  `CodeSkillUnavailable` restore the same draft and note the message;
  nothing was pushed to the steering queue.
- Other prompt and steering errors keep their current handling.

**Never requeued.** `Prompt` returns before `runTurn`, so a refusal never
reaches `s.requeue(params)` — nothing lands on the steering queue — and the
text a genuinely unstartable prompt requeues is the parsed text, not the
tokens.

**No agent runner ready.** `submitLine` echoes the line as a user note
(existing behaviour) and makes no `Prompt` call, so tokens stay literal text:
there is nothing to load into.

**Refusal order.** Command dispatch (`/…`) runs before any parse, so a command
line never produces a skill refusal; among several tokens the leftmost refusal
wins; a vision refusal cannot coexist with a skill refusal because the skill
parse runs before the turn and the vision check runs inside it.

### 4. Testing

**Scanner — `internal/skills/skilltoken_test.go`** (pure, no session):

- `ScanSkillTokens`: boundaries (start, after space/tab/newline; not after
  `http://`, `12:30`, `note:`), name charset `[A-Za-z0-9_-]` and its end,
  several tokens in order, `\:` escaped (not a candidate), `\\:tdd` (the
  second backslash escapes; output keeps `\:tdd`).
- `LooksLikeSkillName`: `tdd`, `marshal-writing-plans` true; `D`, `a`, `100`,
  `:)` false.
- `CutSkillTokens`: token with a following space, leading token, trailing
  token, token across a newline (newlines kept), token-only → `""`, two
  adjacent tokens, punctuation after a token kept (`:tdd.` → `.`), escapes
  unescaped.

**Agent-side resolution — `internal/acp/service/skilltokens_test.go`.**
`newSkillSession` (`internal/acp/service/skills_test.go:103`) with a
goal-recording `Deps.Runner` (the `fakeRunner` pattern,
`internal/acp/conformance_controls_test.go:26`) and a seeded skill directory:

- `Prompt("use :tdd here")` → the runner's goal is `use here`,
  `HasActiveSkill("tdd")`, a `ContentTypeSkillBody` body and a skill tag
  present.
- `Prompt(":tdd")` → goal `Follow the loaded skill: tdd.`;
  `Prompt(":tdd :review fix it")` → goal `fix it`, both active; two-token-only
  → `Follow the loaded skills: review, tdd.`
- `Prompt("use :tddd here")` → `acpclient.CodeOf(err) ==
  acpwire.CodeSkillUnavailable`, the runner never called, nothing active —
  including a valid first token before an offending second one.
- Literal `:D`, `:100:`, `:)` → goal unchanged, nothing active; `\:tdd` →
  goal `:tdd`, nothing active.
- Gate bypassed: threshold > 0 with the gate on → `Prompt(":tdd x")` loads
  with no `PendingSkillGate`.
- Already active: `state.ActivateSkill("tdd")`, then `Prompt(":tdd x")` →
  success, token stripped.
- No index → the refusal names the missing index.
- `Steer(":tdd fix it")` → the steering queue holds `fix it`, `tdd` active;
  a refusal pushes nothing and returns the code.
- No runner: `Prompt(":tdd x")` requeues the parsed text (`PopSteering`
  returns `x`, not `:tdd x`).

**Wire pins and listing.**

- `internal/acpwire`: a `TestCodeSkillUnavailable` pins `"skill_unavailable"`
  beside `TestCodeVisionUnsupported` (`internal/acpwire/images_test.go:82`); the
  `browsers_test.go` round-trip table gains a `SkillEntry` with
  `Active: true`.
- `internal/acp/service/skills_test.go`: a listing test that an active skill's
  entry carries `Active: true`, beside
  `TestAnActiveSkillBlocksTheNextLoadOfItsName` (line 365).

**Conformance — `internal/acp`.** One registered case over both
`seamArms()` (`internal/acp/conformance_test.go:159`, `seam` at line 50): a
prompt carrying `:tdd` runs through the scripted runner, lands `tdd` active
and reaches the runner stripped; an unknown token returns
`skill_unavailable` over the wire (the client-mirror arm proves the code
survives JSON-RPC). A steering case mirrors it.

**TUI — `internal/app/tui`.**

- `completions_test.go`: `completionSkill` accepts to `:tdd `; a disabled
  blocked row dismisses and inserts nothing; `Mark` renders.
- `model_test.go`: `skillTrigger` table (`:`, `fix :td`, `http://`, `12:30`,
  `note: foo`, `:tdd more`); the popup opens from a seeded skill store
  (through `testModel` / `stubSession`, `internal/app/tui/seam_test.go:159`,
  whose real `Skills(ctx)` answers from the stores); `replaceTriggerToken`
  rewrites `:td` to `:tdd `.
- `keypress_test.go` / `model_test.go`: a `CodeSkillUnavailable` prompt
  refusal restores the stashed line with the token and notes the message; a
  steering refusal leaves the steering queue empty and restores the draft.
- `console_test.go`: the completion section's `Skills` title and hint, and the
  mark rendering.
- Untouched: `TestTUIStaysOnTheClientSeam`
  (`internal/app/tui/boundary_test.go:187`) and the `acpclient/methods.go`
  coverage test (no new wire method).

**Verification.** `go test ./internal/skills/... ./internal/acp/service/...
./internal/acp/... ./internal/app/tui/...` narrow, then `scripts/test.sh`
over the diff-touched packages, and `go vet ./...`.

### 5. Documentation

- This spec lives at `docs/skill-tokens/design.md` and is committed with the
  implementation it describes.
- `docs/skills.md` gains a "Using skills from the composer" section: the
  `:<skill>` syntax, word-start boundary, `\:` escape, refused vs literal
  word, already-active is a success, token-only turns, the `:` menu, the gate
  bypass, and that activation lasts the session like any load.

## Decisions & trade-offs

| Decision | Trade-off accepted |
|---|---|
| Agent-side parse in `Prompt`/`Steer` | A refusal arrives as a prompt error (the TUI restores the draft) instead of before send; any client, Studio included, inherits `:` |
| Validate all tokens, then load | A refusal leaves nothing loaded; the leftmost refusal decides the message |
| New refusal code `skill_unavailable` | One new wire error code; a TUI branch beside `CodeVisionUnsupported` |
| Candidate charset `[A-Za-z0-9_-]`; refusal shape `[a-z][a-z0-9_-]+` | An installed uppercase name still activates; `:D`, `:100:`, `:)` stay literal; `:smile:` refuses (write `\:smile:`) |
| Strip = token plus one adjacent spaces/tabs run, trim ends, keep newlines and punctuation | `:tdd.` leaves `.` behind — a simple grammar over clever punctuation handling |
| Token-only → `Follow the loaded skill: <name>.` (plural for several) | A synthetic line the person did not type, to avoid the empty-user-message provider rejection |
| `Active bool` on `SkillEntry` rather than parsing `LoadBlocked` wording in the TUI | One wire field; the panel's wording is untouched |
| Listing refetched each time the `:` menu opens | One `session/skills_list` call per menu open, for fresh active marks |
| Draft restored unconditionally, matching the vision refusal | A late refusal can overwrite new typing; consistent with the one existing refused-prompt path |
| No new ACP method; `skills_load` and `/skills` unchanged | `:name` loads the session index's winner, not a chosen copy; the panel keeps its copy-specific flow |

## Assumptions

- The session's index is authoritative: a name absent from it refuses as
  unknown even if a copy exists on disk (disk changes apply after restart, as
  `/skills` already says).
- A skill blocked in the panel's listing but present in the index still
  activates by `:name` — the panel's copy revalidation is its own concern.
- `/send-now`'s payload and `/command` arguments are never parsed for tokens
  (their text is literal by design).
- `\:` is the only escape: `CutSkillTokens` turns every `\:` into `:`, so
  `\\:tdd` yields `\:tdd`. A colon after a `\` is never a candidate,
  because a `\` is not whitespace.
- No extra success note is shown for a `:name` load beyond the skill tag row the
  loader already posts.
- The `:` popup is mutually exclusive with the `/` and `@` popups exactly as
  those two are with each other (`updateCompletionPopups` clears the others).

## Non-goals

- A `:` completion menu in the Studio (Flutter) composer — the agent-side parse
  means a Studio prompt containing a token activates it, but no Studio menu is
  built here.
- Composer chips or syntax highlighting for tokens — they stay plain text in the
  draft until send.
- Persistent activation across sessions.
- Any change to `/skills`, the skill load gate, the `skill.load` tool, or
  `@path` pinning.
- Parsing tokens inside commands or `/send-now`.

## Open questions

None.
