---
name: marshal-reviewing-work
description: Use when a person asks for a review of a substantial change in this repository — before marking a pull request ready, after finishing a plan, or when asked to review a branch or completed work. Covers both lanes this repo reviews in — parallel subagent reviewers over disjoint areas, and a visual pass over rendered screenshots of the actual UI. The visual lane needs a model that sees images: the lead, or a child whose model route carries them. Not for a factory reviewer, which follows its own review prompt.
risk: workspace_write
---

# Reviewing work in Marshal

Two lanes, run together. Code review finds logic; the screenshot pass finds
what logic cannot — controls that render but do nothing, a label drawn twice,
copy that reads wrong once two sources are joined. Neither substitutes for
the other.

Dispatch reviewers, never review inline (AGENTS.md says the same): a reviewer
with a fresh context reads the diff as written, not as you remember writing
it.

## Lane 1: subagent reviewers

One child per area, with files that do not overlap, so findings and any
follow-up edits cannot collide:

| Area | Paths |
|---|---|
| Go bridge | `web/bridge/`, `cmd/webbridge/` |
| Go core | `internal/`, `cmd/marshal/` |
| Flutter UI | `app/lib/src/ui/` |
| Flutter model, wire and tests | `app/lib/src/model/`, `app/lib/src/client/`, `app/test/` |

- `agent.run`, `workspace: "isolated"`, one area each, a cheap strong model
  (`ollama-cloud/glm-5.3-flash` has worked well).
- Give the base — `HEAD`, `origin/main`, and `git diff origin/main...HEAD` —
  and the plan or spec path the work claims to implement.
- Ask for three sections. **VERIFIED**: wrong, with `file:line` and why.
  **SUSPECTED**: cannot confirm from here, say what would. **CLEAN**: what was
  checked and found sound. The CLEAN section is what proves the child looked;
  without it a short report means little.
- Forbid edits and require the area's tests actually run when the area has
  them. A finding with no test run is a guess.
- Ask for a diff against `origin/main` where the plan says a regression was
  fixed: "would this test fail on the old code?" is the question that catches
  hollow tests.

## Lane 2: look at the screens

This pass needs real pixels and a model that sees them. A child is offered `image.view` only when its model route carries images (Marshal attempts it unless the model is configured text-only or has refused an image), so run it in the lead, or in a child on a vision-capable model.

```bash
scripts/ui-shots.sh "work item" handoff           # name filters
UI_SHOTS_CASES=all UI_SHOTS_WIDTHS=390,1440 scripts/ui-shots.sh shell
```

It renders the screens registered in `app/test/support/screens.dart` with
their fixture data, at real widths, with the bundled Geist fonts, and prints
the PNG paths. It never compares bytes, so an intentional change cannot fail
it — golden comparison stays in `gallery_test.dart`.

`image.view` each PNG and read it for, in this order:

- **A control that does nothing.** A rendered form with no submit; an action
  label no dispatch handles (`default: return`); a callback renamed out from
  under its button. This is the most expensive class to miss: it looks
  finished.
- **A label drawn twice** — once as the row heading and again as the field's
  own label.
- **Copy joined into a run-on** — two sentences from different owners
  concatenated: "the plan names two The Studio cannot answer yet."
- **Empty where the read failed.** "Connect one in Settings" when the host
  read threw is wrong; design-system §7 makes unavailable its own state.
- **Clipping, overflow, truncation and off-token spacing**, especially at
  390 wide, and text that wraps into its neighbour.

If what you changed is not in the registry, add it to `screens.dart`: that
registry is already held to the design system by `tooltips_test.dart`,
`states_test.dart` and `overflow_test.dart`, and it is what the harness
enumerates.

## Collate

- Verify every finding against the code before acting. A child's line numbers
  are a lead, not evidence.
- Drop design preferences, out-of-scope cleanups, and anything you cannot
  confirm — and say that you dropped them.
- Deduplicate: reviewers over adjacent code report the same seam twice.
- Fix verified findings only, one test per fix that fails without it, then
  re-run the narrowest checks (the area's `go test` / `flutter test`, plus
  `flutter analyze`) before saying it is done.

## Gate before pushing

The CI formatting check is **global**, and work split across tasks misses it:
each task's diff looks formatted, but the tree as a whole does not have to be.
Run both formatters over everything, not just the files you touched.

```bash
(cd app && dart format lib test)      # CI: --output=none --set-exit-if-changed
go=$(git diff --name-only origin/main...HEAD -- '*.go')
[ -n "$go" ] && gofmt -l $go
```

`dart format` exits non-zero when it rewrites anything; `gofmt -l` prints a
path per unformatted file. Both must come back clean before you push.

This is worth its own step because of how it fails: the job dies on a step that
never reached `flutter test`, so the red check says nothing about whether the
code works. A branch can sit at "failing CI" for commits at a time over whitespace.

## Report

Say what was verified, what was fixed, and what was deliberately left. A
summary of the CLEAN lists is worth including: it is the record that the
change was reviewed rather than skimmed.
