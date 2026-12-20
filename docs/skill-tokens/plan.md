# `:<skill>` — implementation plan

Spec: [`design.md`](./design.md) (approved 2026-12-20).
Authored against: `466484931` (`main`), with unrelated uncommitted changes under
`app/lib/src/ui/`; `docs/skill-tokens/` is untracked.

## Goal

Let a person name a skill from the composer with a word-start `:<name>` token.
`session/prompt` and `session/steer` parse the token **agent side**, load each
named skill through the existing `skills.LoadSkillIntoSession` (so the load gate is
never consulted and an already-active skill is a success), strip the token from the
text the turn carries, and refuse the whole message with
`acpwire.CodeSkillUnavailable` when a skill-shaped name is unknown. The TUI gains
a `:` completion menu over `session/skills_list` and puts the draft back on a
refusal.

## Non-goals

Carried verbatim from `design.md` — do not implement any of these:

- A `:` completion menu in the Studio (Flutter) composer.
- Composer chips or syntax highlighting for tokens.
- Persistent activation across sessions.
- Any change to `/skills`, the skill load gate, the `skill.load` tool, or `@path`
  pinning.
- Parsing tokens inside commands or `/send-now`.

## Assumptions

From `design.md`, plus what the authoring pass confirmed in the tree:

- Skill lookup is `Index.Load(name) (Skill, bool)` (`internal/skills/skill.go:56`);
  there is no `Find`. The resolver uses `Load`.
- `(*session.State).HasActiveSkill(name)` exists
  (`internal/app/session/session.go:4539`) and is what `Skills()` reads for the
  new `Active` field.
- Service refusals are `*acpwire.Error` values; the vision refusal this one
  mirrors is `errImageRunner` (`internal/acp/service/images.go:23`).
- The TUI's code matcher is `acpclient.IsCode(err, code)`; the new refusal
  branch sits beside the `CodeVisionUnsupported` branch in `handleAgentFinished`
  (`internal/app/tui/model.go:5657`).

## Contracts

Declarations more than one task depends on. Do not change their shapes without
changing every task that names them.

```go
// internal/skills/skilltoken.go

// SkillToken is one word-start :<word> candidate in a prompt text: the name
// after the colon and the byte range the token covers (the ':' included).
type SkillToken struct {
	Name  string
	Start int
	End   int
}

// ScanSkillTokens returns every word-start :<word> candidate in text, in order.
func ScanSkillTokens(text string) []SkillToken

// LooksLikeSkillName reports whether name has the shape of a skill reference
// for refusal purposes.
func LooksLikeSkillName(name string) bool

// CutSkillTokens returns text with each token range in drop removed, every
// '\:' unescaped to ':', and leading and trailing spaces/tabs trimmed.
func CutSkillTokens(text string, drop []SkillToken) string
```

```go
// internal/acpwire/errors.go, beside CodeVisionUnsupported (line 38)

// CodeSkillUnavailable is the refusal for prompt or steering text whose
// :<skill> token cannot be activated: the session's index lacks the skill,
// or the session has no index. The message names the cause and the fix.
CodeSkillUnavailable ErrorCode = "skill_unavailable"

// internal/acpwire/browsers.go, SkillEntry (line 34)

type SkillEntry struct {
	// ... existing fields unchanged ...
	// Active reports that the skill is loaded into this session now, so the
	// :<skill> menu can mark it and a :<skill> token can strip it as a
	// success.
	Active bool `json:"active,omitempty"`
}
```

```go
// internal/acp/service/skilltokens.go

// resolveSkillTokens parses text for :<skill> tokens and activates each one.
func (s *Session) resolveSkillTokens(text string) (out string, names []string, err error)
```

---

## Task 1: The `:<skill>` scanner (`internal/skills`)

**Goal:** a pure, session-free scanner that finds word-start `:<name>`
candidates with a `\:` escape, a refusal predicate for the name's shape, and a
cutter that removes the tokens from the text. No caller yet.

**Files:** new `internal/skills/skilltoken.go`, new
`internal/skills/skilltoken_test.go`.

**Steps**

1. Write `internal/skills/skilltoken.go` verbatim:

```go
package skills

import "strings"

// SkillToken is one word-start :<word> candidate in a prompt text: the name
// after the colon and the byte range the token covers (the ':' included).
type SkillToken struct {
	Name  string
	Start int
	End   int
}

// ScanSkillTokens returns every word-start :<word> candidate in text, in
// order. A candidate starts at ':' at the start of text or immediately after
// ASCII whitespace, and its name is the non-empty run of [A-Za-z0-9_-] after
// the colon. A '\' immediately before such a ':' escapes it: the colon is not
// a candidate, and the escape is consumed in the scan.
func ScanSkillTokens(text string) []SkillToken {
	var tokens []SkillToken
	for i := 0; i < len(text); {
		if text[i] == '\\' && i+1 < len(text) && text[i+1] == ':' {
			i += 2
			continue
		}
		if text[i] == ':' && tokenBoundary(text, i) {
			j := i + 1
			for j < len(text) && isSkillNameByte(text[j]) {
				j++
			}
			if j > i+1 {
				tokens = append(tokens, SkillToken{Name: text[i+1 : j], Start: i, End: j})
				i = j
				continue
			}
		}
		i++
	}
	return tokens
}

// LooksLikeSkillName reports whether name looks like a skill reference for
// refusal purposes: a lowercase ASCII letter followed by one or more
// [a-z0-9_-]. ':D', ':100:' and ':a' never look like one.
func LooksLikeSkillName(name string) bool {
	if len(name) < 2 || name[0] < 'a' || name[0] > 'z' {
		return false
	}
	for i := 1; i < len(name); i++ {
		if !isRefusalByte(name[i]) {
			return false
		}
	}
	return true
}

// CutSkillTokens returns text with each token range in drop removed, with the
// run of spaces/tabs that follows the token when there is one (else the run
// that precedes it), every '\:' unescaped to ':', and leading and trailing
// spaces/tabs trimmed. Newlines are left alone.
func CutSkillTokens(text string, drop []SkillToken) string {
	if len(drop) == 0 {
		return strings.Trim(unescapeColons(text), " \t")
	}
	var b strings.Builder
	at := 0
	for _, tok := range drop {
		if tok.Start < at || tok.End > len(text) {
			continue
		}
		b.WriteString(text[at:tok.Start])
		at = tok.End
		end := at
		for end < len(text) && (text[end] == ' ' || text[end] == '\t') {
			end++
		}
		if end > at {
			at = end
		} else {
			trimmed := strings.TrimRight(b.String(), " \t")
			b.Reset()
			b.WriteString(trimmed)
		}
	}
	b.WriteString(text[at:])
	return strings.Trim(unescapeColons(b.String()), " \t")
}

// tokenBoundary reports whether i is a word start for a token: the start of
// the text or the byte after ASCII whitespace.
func tokenBoundary(text string, i int) bool {
	if i == 0 {
		return true
	}
	switch text[i-1] {
	case ' ', '\t', '\n', '\r':
		return true
	}
	return false
}

// isSkillNameByte is the candidate charset [A-Za-z0-9_-]. It is wider than
// isRefusalByte so an installed skill whose name has uppercase letters or
// digits still activates by token.
func isSkillNameByte(b byte) bool {
	return isRefusalByte(b) || b >= 'A' && b <= 'Z'
}

// isRefusalByte is the refusal charset [a-z0-9_-].
func isRefusalByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b == '_' || b == '-'
}

// unescapeColons turns every '\:' into ':', so '\\:tdd' becomes '\:tdd'.
func unescapeColons(text string) string {
	return strings.ReplaceAll(text, `\:`, ":")
}
```

2. Write `internal/skills/skilltoken_test.go` as table tests, one `Test` per
function, with the cases from `design.md` §4:

   - `ScanSkillTokens`: `":tdd"`, `"use :tdd here"`, `"\n:tdd"`,
     `"http://x"` (none), `"12:30"` (none), `"note: foo"` (none),
     `"a :tdd b :review c"` (two, in order), `":tdd."` (name `tdd`, `End`
     before the `.`), `"\\:tdd"` (none).
   - `LooksLikeSkillName`: `tdd`, `marshal-writing-plans`, `a1` true;
     `D`, `a`, `100`, `:`, `)`, `Tdd` false.
   - `CutSkillTokens`: `"use :tdd here"` → `"use here"`, `":tdd use"` →
     `"use"`, `"use :tdd"` → `"use"`, `":tdd"` → `""`, `"a\n:tdd\nb"` →
     `"a\n\nb"`, two adjacent tokens → `""`, `"use :tdd."` → `"use ."`,
     `"\:tdd"` → `":tdd"`, `"\\:tdd"` → `"\:tdd"`, no drops with `"\:tdd"`
     → `":tdd"`.

**Verification:** `go test ./internal/skills/...` — green before Task 2 starts.

---

## Task 2: The `skill_unavailable` code and `SkillEntry.Active`

**Goal:** the wire carries the new refusal code and tells a client whether a
listed skill is already active in the session.

**Files:** `internal/acpwire/errors.go`, `internal/acpwire/browsers.go`,
`internal/acp/service/skills.go`, `internal/acpwire/images_test.go`,
`internal/acpwire/browsers_test.go`, `internal/acp/service/skills_test.go`.

**Steps**

1. In `internal/acpwire/errors.go`, add `CodeSkillUnavailable` immediately
   after `CodeVisionUnsupported` (line 38, whose doc comment runs from line 36),
   with the doc comment from Contracts. Keep it inside the same `const` block.

2. In `internal/acpwire/browsers.go`, add the `Active` field to `SkillEntry`
   (line 34) after `Preferred`, verbatim from Contracts.

3. In `internal/acp/service/skills.go` `Skills` (line 125), add one field to
   the `acpwire.SkillEntry{...}` literal in the loop at line 156:

```go
				Preferred:   preferred[candidate.Skill.Name],
				Active:      s.state.HasActiveSkill(candidate.Skill.Name),
```

4. In `internal/acpwire/images_test.go`, add `TestCodeSkillUnavailable`
   beside `TestCodeVisionUnsupported` (line 82) pinning
   `string(CodeSkillUnavailable) == "skill_unavailable"`.

5. In `internal/acpwire/browsercalls_test.go`, extend
   `TestSkillEntryCarriesTheWinnerAndThePreference` (line 178): set `Active:
   true` on the `winner` entry, assert it survives `json.Marshal`/`Unmarshal`,
   and assert the existing `plain` entry (line 213, no `Active`) marshals
   without an `"active"` key (`omitempty`). A `SkillEntry` with `Active: true`
   also fits the `TestTheBrowserResultsRoundTrip` table (line 94).

6. In `internal/acp/service/skills_test.go`, add a listing test beside
   `TestAnActiveSkillBlocksTheNextLoadOfItsName` (line 365): activate a skill
   through `newSkillSession`, list with `Skills(ctx)`, and assert the active
   skill's entry has `Active: true` and another skill's entry has `Active: false`.

**Verification:** `go test ./internal/acpwire/... ./internal/acp/service/...`

---

## Task 3: Agent-side resolution (`internal/acp/service`)

**Goal:** one function that turns a prompt's text into the text the turn
carries plus the skills it activated, refusing the whole text when a
skill-shaped name is unknown. Not yet called from `Prompt` or `Steer`.

**Files:** new `internal/acp/service/skilltokens.go`, new
`internal/acp/service/skilltokens_test.go`.

**Steps**

1. Write `internal/acp/service/skilltokens.go` verbatim:

```go
package service

import (
	"fmt"
	"strings"

	"marshal/internal/acpwire"
	"marshal/internal/skills"
)

// skillUnavailable is the refusal of a :<skill> token that cannot be
// activated. It carries its own code so a client can tell a refused token
// from a failed run, and its message names the cause and the fix.
func skillUnavailable(format string, args ...any) *acpwire.Error {
	return &acpwire.Error{
		Code:    acpwire.CodeSkillUnavailable,
		Message: fmt.Sprintf(format, args...),
	}
}

// resolveSkillTokens parses text for :<skill> tokens and activates each one.
// It validates every candidate before the first load, so a refusal activates
// nothing, then loads each name with skills.LoadSkillIntoSession — the same
// entry point the panel's "Load now" and skill.load use, so the load gate is
// never consulted and an already-active skill is a success. It returns the
// text the turn carries; when nothing remains of it, the text becomes
// "Follow the loaded skill: <name>." (plural for several), because an empty
// user message is rejected by some providers.
func (s *Session) resolveSkillTokens(text string) (string, []string, error) {
	if !strings.Contains(text, ":") {
		return text, nil, nil
	}
	candidates := skills.ScanSkillTokens(text)
	if len(candidates) == 0 {
		return text, nil, nil
	}
	index := s.index()
	var drop []skills.SkillToken
	var names []string
	seen := make(map[string]bool, len(candidates))
	for _, c := range candidates {
		if index == nil {
			if skills.LooksLikeSkillName(c.Name) {
				return "", nil, skillUnavailable("this session has no skill index — restart Marshal to build one")
			}
			continue
		}
		if _, ok := index.Load(c.Name); ok {
			drop = append(drop, c)
			if !seen[c.Name] {
				seen[c.Name] = true
				names = append(names, c.Name)
			}
			continue
		}
		if skills.LooksLikeSkillName(c.Name) {
			return "", nil, skillUnavailable(
				"unknown skill :%s — this session has no such skill; write \\:%s to send the text literally",
				c.Name, c.Name)
		}
	}
	for _, name := range names {
		if err := skills.LoadSkillIntoSession(index, s.state, name); err != nil {
			return "", nil, err
		}
	}
	out := skills.CutSkillTokens(text, drop)
	if out == "" && len(names) > 0 {
		if len(names) == 1 {
			out = "Follow the loaded skill: " + names[0] + "."
		} else {
			out = "Follow the loaded skills: " + strings.Join(names, ", ") + "."
		}
	}
	return out, names, nil
}
```

2. Write `internal/acp/service/skilltokens_test.go`, built on
   `newSkillSession` (`internal/acp/service/skills_test.go:103`) with a
   goal-recording `Deps.Runner` (the `fakeRunner` pattern,
   `internal/acp/conformance_controls_test.go:26`) and a skill directory
   holding at least `tdd` and `review`:

   - `Prompt("use :tdd here")` → the goal the runner saw is `use here`,
     `HasActiveSkill("tdd")`, a `ContentTypeSkillBody` body block and a skill
     tag row present.
   - `Prompt(":tdd")` → goal `Follow the loaded skill: tdd.`.
   - `Prompt(":tdd :review fix it")` → goal `fix it`, both active.
   - `Prompt(":tdd :review")` → goal `Follow the loaded skills: tdd, review.`
     (activation order).
   - `Prompt("use :tddd here")` → `acpclient.CodeOf(err) ==
     acpwire.CodeSkillUnavailable`, the runner never called, `HasActiveSkill`
     false for everything. With `:tdd :tddd` the same: nothing loaded.
   - Literal `:D`, `:100:`, `:)` → goal unchanged, nothing active;
     `Prompt("\:tdd")` → goal `:tdd`, nothing active.
   - Gate bypassed: `Skills.MaxActive` above the count and the load gate on →
     `Prompt(":tdd x")` loads with no `PendingSkillGate`.
   - Already active: `state.ActivateSkill`… use the loader path to activate
     `tdd`, then `Prompt(":tdd x")` → success, goal `x`.
   - No index (a session built with no skill index): `Prompt(":tdd x")`
     refuses naming the missing index.
   - `Stop`/`Steer` cases belong to Task 4.

**Verification:** `go test ./internal/acp/service/... -run SkillToken`

---

## Task 4: Call it from `Prompt` and `Steer`, and pin it on the wire

**Goal:** a prompt or a steering text carrying `:<skill>` activates it before
the turn starts (respectively before the text is queued), and a refusal starts
nothing and queues nothing.

**Files:** `internal/acp/service/turns.go`,
`internal/acp/service/controls.go`, `internal/acp/service/skilltokens_test.go`,
`internal/acp/conformance_test.go` (or a sibling conformance case file).

**Steps**

1. In `internal/acp/service/turns.go` `Prompt` (line 79), insert between the
   `closed` check (lines 80–82) and `runner := s.currentRunner()` (line 83):

```go
	// A :<skill> token is the person's own request to load a skill: it is
	// resolved before the turn starts, so the first model call already sees
	// the body. A refusal returns here, before any requeue: nothing is
	// queued and no turn runs.
	text, _, err := s.resolveSkillTokens(params.Text)
	if err != nil {
		return acpwire.PromptResult{}, err
	}
	params.Text = text
```

   Note the existing `images, err := s.promptImages(...)` a few lines below
   declares `err` again; change that one to `images, imageErr :=` or the
   compiler will reject the redeclaration — whichever the tree's style
   prefers, keep `images` and the following `if err != nil` block working.

   `WatchResume` writes its own text and ignores `params.Text`, so it is not
   parsed. A prompt that cannot start (`runner == nil`) requeues `params`,
   which now carries the parsed text, not the tokens.

2. In `internal/acp/service/controls.go` `Steer` (line 20), insert before
   `s.state.PushSteering(text)` (line 24):

```go
	text, _, err := s.resolveSkillTokens(text)
	if err != nil {
		return err
	}
	s.state.PushSteering(text)
```

   A refusal returns the code and pushes nothing. `SendNow` is not touched:
   `/send-now`'s payload is literal steering text by design.

3. Extend `internal/acp/service/skilltokens_test.go` (Task 3) with:

   - `Steer(":tdd fix it")` → the steering queue holds `fix it` and
     `tdd` is active; `Steer(":tddd x")` returns
     `CodeSkillUnavailable` and `PopSteering` reports an empty queue.
   - No runner: `Prompt(":tdd x")` with `runner == nil` returns
     `errNoRunner` and `PopSteering` returns `x`, not `:tdd x`.

4. Add one conformance case over both `seamArms()`
   (`internal/acp/conformance_test.go:159`): a prompt carrying `:tdd` reaches
   the scripted runner stripped (the goal text is the stripped text) with `tdd`
   active, and an unknown token returns `skill_unavailable` over the wire — the
   client-mirror arm proves the code survives JSON-RPC. A steering case
   mirrors it. Register the case the way the neighbouring skill or vision cases
   are registered.

**Verification:** `go test ./internal/acp/service/... ./internal/acp/...`

---

## Task 5: The `:` completion menu (TUI)

**Goal:** typing `:` at a word start opens a completion popup listing one row
per declared skill name from the session's own listing, with its description
and state marks; accepting inserts `:name `. Enter on the popup keeps editing.

**Files:** `internal/app/tui/completions.go`, `internal/app/tui/model.go`,
`internal/app/tui/console.go`, `internal/app/tui/completions_test.go`,
`internal/app/tui/model_test.go`, `internal/app/tui/console_test.go`.

**Steps — `completions.go`**

1. Add a `completionSkill` kind to the `const` block at line 92, after
   `completionSetting`.

2. Add `Mark string` to `completionItem` (line 98), after `Description`.

3. In `accept()` (line 221), add a `case completionSkill:` beside the
   `completionFile` case (line 239):

```go
	case completionSkill:
		p.acceptedText = ":" + chosen.Text + " "
```

   The other cases leave `acceptedText` empty for a `Disabled` item, which is
   what keeps a blocked row from inserting anything.

**Steps — `model.go`**

4. Add `skillPopup *completionPopup` beside `cmdPopup`, `filePopup`,
   `setPopup` (lines 281–283), and a `skillItemsLoaded bool` beside whatever
   marks the file index, or reuse `skillPopup.items == nil` as the "not
   fetched" mark: the listing is refetched every time the popup opens, so
   `items == nil` is only ever "never fetched", not "stale".

5. Construct `m.skillPopup = newCompletionPopup(nil)` where `cmdPopup` and
   `filePopup` are constructed (line 1363), and clear it in
   `applyNewSession` (`internal/app/tui/commands_dispatch.go:237`) beside
   `m.cmdPopup.items = nil`: `m.skillPopup.items = nil` and
   `m.skillPopup.dismiss()`.

6. Add `skillTrigger` (a free function beside `replaceTriggerToken` at line
   3957, and a method beside `fileTrigger` at line 3787):

```go
// skillTrigger returns (true, query) when value has a ':' at a word start
// with no whitespace between it and the end of the value. The query is the
// text after the ':'. It mirrors fileTrigger's boundary rule, so 'http://x'
// and '12:30' never trigger.
func (m *Model) skillTrigger(value string) (bool, string) {
	idx := strings.LastIndex(value, ":")
	if idx < 0 {
		return false, ""
	}
	if idx > 0 && !isAtFileBoundary(value[idx-1]) {
		return false, ""
	}
	rest := value[idx+1:]
	if strings.ContainsAny(rest, " \t\n") {
		return false, ""
	}
	return true, rest
}
```

   Use whatever the tree already calls the whitespace boundary predicate that
   `fileTrigger` uses at line 3787 (`isAtFileBoundary`, the same one
   `replaceTriggerToken` uses at line 3960); if the file's helper is
   `isAtFileBoundary`, reuse it unchanged rather than adding a second one.

7. In `updateCompletionPopups` (line 3623), add a `:` branch after the
   `cmdTrigger` block's `return` (line 3684) and before `fileTrigger` (line
   3689), shaped like the `cmdTrigger` block:

   - When `skillTrigger` matches and `m.skillPopup.items == nil`, enqueue a
     listing fetch through `m.enqueueCall` (`internal/app/tui/asynccalls.go:54`,
     whose call shape is the one `internal/app/tui/asynccalls_test.go:159`
     shows): the run calls `sess.Skills(ctx)` (`internal/acpclient/acpclient.go:740`,
     over `internal/acpclient/rpc/browsers.go:228`), builds the items with
     `skillCompletionItems(entries, err)` below, stores them on
     `m.skillPopup.items`, sets `m.lastInputForPopups = ""` so the popup
     update is not skipped by the idempotency guard (line 3643), and returns a
     message or re-runs `updateCompletionPopups` when it lands.
   - While `m.skillPopup.items != nil`, filter per keystroke exactly as the
     `cmdPopup` branch does: `showAll()` for an empty query, `update(query)`
     otherwise, then dismiss `cmdPopup`, `filePopup` and `setPopup` and
     `return`.

```go
// skillCompletionItems builds the ':' menu's rows: one per declared skill
// name, from the entry the session resolves (Effective). A failed listing
// becomes one disabled row, the way the '@' placeholder does, so the menu
// can say why it is empty.
func skillCompletionItems(entries []acpwire.SkillEntry, err error) []completionItem {
	if err != nil {
		return []completionItem{{
			Text:     "(skills unavailable: " + err.Error() + ")",
			Kind:     completionSkill,
			Disabled: true,
		}}
	}
	items := make([]completionItem, 0, len(entries))
	for _, e := range entries {
		if !e.Effective {
			continue
		}
		item := completionItem{
			Text:        e.Name,
			Description: e.Description,
			Kind:        completionSkill,
		}
		switch {
		case e.Active:
			item.Mark = "active"
		case e.LoadBlocked != "":
			item.Disabled = true
			item.Mark = "unavailable — " + e.LoadBlocked
		}
		items = append(items, item)
	}
	return items
}
```

   A `Disabled` item with `Mark` keeps the mark visible (see `console.go`
   below); `Active` wins over `LoadBlocked` so an already-active skill is
   selectable and marks `active`, matching the agent side's "already active is
   a success".

8. Add `m.skillPopup` to `activeCompletionPopup` (line 3839) after the
   `setPopup` branch, to `dismissCompletionPopups` (line 3852), and to
   `completionShouldSubmit` (line 3875): `completionSkill` returns **false** —
   keep editing, like `@file` and `/set` keys, because a `:` token is usually
   part of a larger message.

9. In `acceptCompletion` (line 3906): `replaceTriggerToken` (line 3957) gains
   a `:<word>` word-start case, beside the `@` case, that rewrites the most
   recent word-start `:` token (`value[:idx] + replacement`). `replaceTriggerToken`
   is a free function with two callers today (line 3922 and
   `model_test.go:7620`); adding the `:` branch must keep the `/` and `@`
   behaviour its tests pin.

**Steps — `console.go`**

10. In `completionSection` (line 278), add the `Skills` section: title
    `Skills`, hint `↑↓ select · ↵ insert · esc dismiss` (the same shape the
    other sections use), and for `completionSkill` rows display `":"`-prefixed
    text with `Mark` rendered dimmed after the name and before the description.

**Steps — tests**

11. `completions_test.go`: `completionSkill` accepts to `:tdd `; a `Disabled`
    blocked row dismisses and inserts nothing; a `Mark` renders (through
    `completionSection`).

12. `model_test.go`: a `skillTrigger` table (`":"`, `"fix :td"`, `"http://"`,
    `"12:30"`, `"note: foo"`, `":tdd more"`, `":tdd"`); the popup opens from
    a seeded skill store through `testModel` / `testModelStub`
    (`internal/app/tui/seam_test.go:159`) whose `Skills(ctx)` answers from the
    stores; `replaceTriggerToken(":td", ":tdd ")` → `":tdd "` and the existing
    `@`/`/` cases unchanged.

13. `console_test.go`: the `Skills` section's title and hint, and the mark
    rendering.

**Verification:** `go test ./internal/app/tui/...`

---

## Task 6: A refused `:<skill>` puts the draft back (TUI)

**Goal:** the composer shows the `skill_unavailable` note and gets the person's
line back verbatim, tokens included, for both a refused prompt and a refused
steering text. Nothing is armed and nothing is steered.

**Files:** new `internal/app/tui/skilldraft.go`, `internal/app/tui/model.go`,
`internal/app/tui/keypress.go`, `internal/app/tui/model_test.go`,
`internal/app/tui/keypress_test.go`.

**Steps**

1. Write `internal/app/tui/skilldraft.go` verbatim:

```go
package tui

// restoreSkillDraft puts a prompt refused for an unloadable :<skill> token
// back in the composer verbatim, tokens included, and notes the refusal's
// own message. It arms nothing: a name this session does not have has no
// send-anyway. It is restoreVisionDraft without the arming.
func (m *Model) restoreSkillDraft(err error) {
	d := m.visionDraft
	if d == nil {
		m.note(err.Error())
		return
	}
	m.input.SetValue(d.line)
	m.images = append([]acpwire.PromptImage(nil), d.images...)
	m.note(err.Error())
}
```

   The draft it restores is the one the Enter path already stashes at
   `internal/app/tui/keypress.go:414` (`m.visionDraft = &visionDraft{line:
   line, text: value, images: images}`), and the restore of `line` and
   `images` is what `restoreVisionDraft` does at
   `internal/app/tui/vision.go:24`. Keep this file out of the vision code's
   way: do not add the skill refusal to `restoreVisionDraft`'s arms, since
   `visionDraftIntact` and the alt+r override belong to the vision route.

2. In `internal/app/tui/model.go` `handleAgentFinished` (line 5634), insert a
   branch immediately before the vision branch (line 5657), so a skill refusal
   is matched before any other handling of the error:

```go
	// A prompt refused because a :<skill> token names no skill this session
	// has is the user's draft, not a failed run: the composer gets the
	// line back, tokens included, and the note carries the refusal's own
	// message. Nothing is armed.
	if acpclient.IsCode(msg.err, acpwire.CodeSkillUnavailable) {
		m.busy = false
		m.turnStartedAt = time.Time{}
		m.agentCancel = nil
		m.cancelling = false
		m.restoreSkillDraft(msg.err)
		m.updateViewportHeight()
		m.refreshViewport()
		return m.afterRun(msg.err, msg.followed, nil)
	}
```

3. In `internal/app/tui/keypress.go` `submitLine` (line 453), the busy branch
   calls `m.sess.Steer(m.ctx, line)` (line 462) and ignores its error today.
   Replace that one call with:

```go
		if err := m.sess.Steer(m.ctx, line); acpclient.IsCode(err, acpwire.CodeSkillUnavailable) {
			// Nothing was steered: the agent side refuses before the push,
			// so the draft comes back and the note names the refusal.
			m.restoreSkillDraft(err)
			m.refreshViewport()
			return nil
		}
```

   Every other steering error keeps today's behaviour (ignored). `Steer` is
   called once on this path, so no second push is possible.

4. Tests in `internal/app/tui/model_test.go` and `keypress_test.go`:

   - A prompt refused with `CodeSkillUnavailable` restores the stashed line
     with its `:tdd` token and notes the message;
   - a `CodeSkillUnavailable` steering refusal leaves the steering queue
     empty and restores the draft;
   - another prompt error keeps its current handling (nothing restored);
   - a refusal with no stashed draft notes the message and does not panic.

**Verification:** `go test ./internal/app/tui/...`

---

## Task 7: Documentation and the whole-diff check

**Goal:** the `:<skill>` syntax is documented where a person looks for it, and
the diff is verified across every touched package.

**Files:** `docs/skills.md`.

**Steps**

1. Add a `## Using skills from the composer` section to `docs/skills.md`
   after `## The \`/skills\` panel` (line 94, the last section of the
   file). It covers, in this order:

   - The syntax: `:<skill>`, word-start only (start of the line or after
     whitespace), several in one message.
   - The `:` completion menu: one row per declared skill, its description,
     `active` and `unavailable — <reason>` marks, `↵` inserts `:name `.
   - Already active is a success; the token is stripped and the message sends.
   - A name this session does not have refuses the message and keeps the
     draft; a word that does not look like a skill reference (`:D`, `:100:`,
     `:)`) stays literal text; `\:name` writes `:name` literally.
   - A token-only message still runs a turn, with the synthesized line
     `Follow the loaded skill: <name>.` (plural for several).
   - The load gate does not apply: a token is the person's own request. The
     gate still guards the model's `skill.load` tool and the `/skills` panel
     keeps its "already active" refusal.
   - A token in a steering message activates now and the stripped text is
     steered; a refusal steers nothing.
   - Activation lasts the session, like any load; nothing persists across
     sessions.

2. Run the whole check over the diff:

```bash
gofmt -l internal/skills internal/acpwire internal/acp internal/acpclient internal/app/tui
go vet ./...
go test ./internal/skills/... ./internal/acpwire/... ./internal/acp/service/... ./internal/acp/... ./internal/app/tui/...
scripts/test.sh
```

   `scripts/test.sh` must cover the packages the diff touches; the two
   boundary tests must stay green without any exception:
   `TestTUIStaysOnTheClientSeam`
   (`internal/app/tui/boundary_test.go:187`) and the `acpclient` method
   coverage test (no new ACP method was added).

3. Commit `docs/skill-tokens/design.md`, `docs/skill-tokens/plan.md`,
   `docs/skills.md` and the code together: `AGENTS.md` says a feature design
   doc is committed with the work it describes.

## Done when

- A prompt or a steering text carrying `:<skill>` activates the named skill
  and reaches the turn stripped; a token-only message carries `Follow the
  loaded skill: <name>.`; an unknown skill-shaped name refuses with
  `skill_unavailable` and nothing loads, starts or queues.
- `:D`, `:100:`, `:)` and `\:<name>` are literal; an already-active skill
  is a success; the load gate is never consulted on this path.
- The `:` menu lists one row per declared skill with description and
  `active`/`unavailable` marks, accepts to `:name `, and keeps editing on
  `↵`.
- A refusal returns the draft to the composer with the tokens included and
  notes the refusal's own message, for both prompt and steering.
- `SkillEntry.Active` is on the wire, `docs/skills.md` documents the
  syntax, and `scripts/test.sh` is green.
