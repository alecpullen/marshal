# Studio copy: seven short strings lose their em dashes

**Factory key** `studio-copy-dashes`
**Needs** None. **Not alongside** `46f1802d207252057119dc46b4a20f51`, `cf5aa1dbd65d982c55230928594aa82b`, `19febe0d99e481ce5bb1d19bc6a79cec`.
**Spec** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Authored against** `main` at `07c4bfe02`.
**Executed as** one commit per task, `studio-copy-dashes: task N — <title>`.

**Goal** The review found em dashes in seven short Studio strings that read as
generated copy. Each becomes a comma, a colon, a period or a `·`, keeping the
same facts and the same screen; no string is reworded beyond the punctuation.
The one control placement change in the review is in
`studio-floor-empty-state`; this plan is only the punctuation.

**Tech stack** Dart / Flutter 3.50, the Studio screens in `app/lib/src/ui/`.

Read AGENTS.md before editing, and design-system.md §8 (Words). Re-read every
anchor named here on your execution base: line numbers drift between the base
the plan was authored against and the base it runs on.

## Global constraints

- Change no copy except the seven strings listed in Task 1, and no test
  assertion except the two that quote them.
- Those seven strings are the only edits: no layout, no widget, no behaviour.
- A lone `—` that stands for an empty value (a table cell, a missing value) is
  not short UI copy and is left alone.
- The strings may be wrapped across adjacent Dart string literals: join them
  after the edit so no stray space appears before the new punctuation, and
  `dart format` the touched files.
- `ui/` never imports Material or Cupertino (`app/test/boundary_test.dart`) and
  builds from `tokens.dart` only (`app/test/design_rules_test.dart`).

## Review focus

- The seven strings read exactly as the spec's Rewritten copy table gives them.
- No other user-visible string changed, and no screen changed beyond its words.
- `grep -n "—"` over the seven files finds em dashes only in comments, never in
  a quoted string shown on screen.

## Task 1 — The seven short strings lose their em dashes

**Files**
- `app/lib/src/ui/thread/thread_composer.dart`
- `app/lib/src/ui/automations/watches_tab.dart`
- `app/lib/src/ui/shell/new_project_sheet.dart`
- `app/lib/src/ui/shell/shell.dart`
- `app/lib/src/ui/floor/parked_transcript_body.dart`
- `app/lib/src/ui/project/health_tab.dart`
- `app/lib/src/ui/settings/models_section.dart`
- `app/test/ui/project/project_page_test.dart`
- `app/test/ui/shell_test.dart`

- [ ] Update the two failing assertions first, so the copy change is pinned by
  tests:
  - `app/test/ui/project/project_page_test.dart:852`:
    `find.text('Unavailable — not reported by the host')` becomes
    `find.text('Unavailable, not reported by the host')`;
  - `app/test/ui/shell_test.dart:2356` and `:2427`:
    `find.text('Parked — not live')` becomes `find.text('Parked · not live')`.
- [ ] Make exactly these seven edits, each in the one string literal that holds
  the sentence (the `—` is U+2014 EM DASH; `·` is U+00B7 MIDDLE DOT, the one the
  Studio already uses between facts):

  | File | Before | After |
  |---|---|---|
  | `thread_composer.dart` | `'This reply is on this device only — not saved yet.'` | `'This reply is on this device only, not saved yet.'` |
  | `watches_tab.dart` | `'A watch an agent starts — a command, a job or a file — is listed here with what it does when it trips.'` | `'A watch an agent starts (a command, a job or a file) is listed here with what it does when it trips.'` |
  | `new_project_sheet.dart` | `'$host clones with its own git setup — its SSH keys and credential helpers. Closing this sheet does not stop the clone.'` | `'$host clones with its own git setup: its SSH keys and credential helpers. Closing this sheet does not stop the clone.'` |
  | `shell.dart` | `'No project yet: add one — blank, cloned, or a folder already on a host — to start work in it.'` | `'No project yet: add a blank project, a clone, or a folder already on a host to start work in it.'` |
  | `parked_transcript_body.dart` | `'Parked — not live'` | `'Parked · not live'` |
  | `health_tab.dart` | `'Unavailable — not reported by the host'` | `'Unavailable, not reported by the host'` |
  | `models_section.dart` | `'… is write-only — it is written and never read back.'` | `'… is write-only. It is written and never read back.'` |

  Keep the surrounding sentence and the `$host` interpolation as they are; only
  the punctuation between the clauses changes. Do not touch the comments in
  these files that use em dashes in prose: the finding is short UI copy.
- [ ] Run `cd app && dart format lib/src/ui/thread/thread_composer.dart lib/src/ui/automations/watches_tab.dart lib/src/ui/shell/new_project_sheet.dart lib/src/ui/shell/shell.dart lib/src/ui/floor/parked_transcript_body.dart lib/src/ui/project/health_tab.dart lib/src/ui/settings/models_section.dart app/test/ui/project/project_page_test.dart app/test/ui/shell_test.dart`
  and confirm only the edited lines moved.
- [ ] Grep the changed files for any remaining em dash inside a quoted string:
  `cd app && grep -n "'[^']*—[^']*'" lib/src/ui/thread/thread_composer.dart lib/src/ui/automations/watches_tab.dart lib/src/ui/shell/new_project_sheet.dart lib/src/ui/shell/shell.dart lib/src/ui/floor/parked_transcript_body.dart lib/src/ui/project/health_tab.dart lib/src/ui/settings/models_section.dart`
  prints nothing.
- [ ] Confirm no doc quotes the old wording:
  `grep -rn "Parked — not live\|not reported by the host\|only — not saved\|git setup — \|add one — blank\|watch an agent starts — \|write-only — it is" app/test docs`
  prints nothing.
- **Verify** `cd app && flutter test test/ui/project/project_page_test.dart test/ui/shell_test.dart test/ui/watches_test.dart test/ui/settings_models_test.dart test/ui/thread/composer_test.dart test/ui/shell/new_project_test.dart test/design_rules_test.dart test/boundary_test.dart`
