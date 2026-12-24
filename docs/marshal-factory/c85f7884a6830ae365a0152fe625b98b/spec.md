# Two causes of checks that fail for no good reason

## Why

- `TestDurableDrainEndToEnd` attaches to a daemon that has just restarted. While that daemon recovers it answers
  503 with `daemon_recovering` and "try again shortly". The test does not try again, so it sometimes fails.
- CI checks the format of Dart code. No document tells a worker to format it, so workers push unformatted
  code and spend a round on it. Three pull requests did on 2026-12-24.

## Decisions

- **C1.** The test's attach tries again while the daemon says it is recovering, and fails on any other answer.
- **C2.** `AGENTS.md` names the Dart format command and the check CI runs.
