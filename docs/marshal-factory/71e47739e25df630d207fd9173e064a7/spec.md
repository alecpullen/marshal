# Release a forgotten hold from the Studio

Date: 2026-12-23. Follows `factory-hold-names-off` (PR #734), which made the
Studio's Release and Extend work on a hold with no name.

## What is wrong

A day after a hold's owner was asked about an end time that passed, anyone may
release it. The factory accepts that command from any signed-in caller, but the
Studio never offers it to someone who is not the owner. It reads the status's
`actions`, which the bridge fills for a held item by asking as no caller at all,
and a held item refuses that caller every hold command.

## Decisions

- **D1.** For a held item, `actions` is what a signed-in caller who is not the
  owner may do. It is not asked as an unidentified caller: with names off, that
  caller may release a hold with no name at once, and a named one may not.
- **D2.** The gate, `ownerActions` and the Studio do not change.
- **D3.** `TestRecycleEscalatesAStubbornGeneration` failed in CI on #734 for a
  reason of its own: its helper process says it is ready before it ignores the
  stop signal, so a quick signal ends it. The helper ignores the signal first.
- **D4.** `TestStudioAttachRebuildRetargetsLiveRegistry` (`internal/app`) failed
  in CI on #734 too. It stops a worker on another goroutine and lets the
  worker's request answer at once, so the answer can arrive before the stop. The
  test waits for the stop first. The code under test is right and does not
  change.
