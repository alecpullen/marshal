# Reviewer verify words: a reviewer that may run checks is told so

## Problem

On 2026-12-22 the reviewer of Studio redesign R3 (PR #682) reported that it could not render or see
any screen, and asked the person how to go on. It could have rendered them. It held the verify
grant, which admits tests, builds and repository scripts such as `scripts/ui-shots.sh`
(`internal/tools/policy/verify.go`).

It was told two opposite things:

- The factory's review prompt says to run `scripts/ui-shots.sh` and open the pictures
  (`factoryReviewerVisualPrompt`, `web/bridge/factory_prompts.go`).
- The system prompt's Ask directive says "tests, builds, … scripts, … require Act. Use mode.request
  to ask the user to grant Act" (`interactionDirective`, `internal/agent/prompts.go`). It never looks
  at `State.Verify`.
- The per-request state line gives the mode, Auto and System, but not verify
  (`BuildInteractionStateMessage`).

So it asked for Act. The factory refused, as designed, and journalled "a reviewer cannot edit; run
checks with your verify grant". The reviewer only received "denied — mode ask, system access false".
Its reasoning then reads: "Can I render shots? No … Prohibited."

Of the 15 reviewers whose records remain, 5 asked for Act. All 5 were refused, and none of them ran a
test or a render. Two of the 10 that did not ask ran `scripts/ui-shots.sh` in the same mode and opened
their pictures (6 of 6, and 8 of 8).

It also tried to open the implementer's pictures. `image.view` is read-only and needs no Act, but it
reads only inside the session's own roots. That limit is right and stays.

## Design

- **D1.** With the verify grant, the Ask directive says what verify allows: tests, builds and
  repository scripts whose writes stay out of the tracked files, run directly. It does not suggest
  `mode.request` for them. Without the grant, the directive is unchanged.
- **D2.** The per-request state line says `verify=on` when the grant is held.
- **D3.** A refused `mode.request` from a session with the grant answers: "denied: you stay in Ask
  mode. You hold the verify grant, so run tests, builds and repository scripts directly; you do not
  need Act for them."
- **D4.** The review prompt tells the reviewer to render the screens in its own checkout and says that
  another worker's pictures cannot be opened.

## Non-goals

Widening what verify or `image.view` allows, and granting reviewers Act.

## Acceptance

- No text a verify session receives says that tests, builds or scripts require Act.
- A plain Ask session's prompt is byte for byte what it is today.
- After a refused Act request, a verify session has been told what it can run.
