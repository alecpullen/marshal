# Factory OCR limits: a profile says how much of a change OCR may read

## Problem

Open Code Review (OCR) is merged and works, but on this repository's pull requests it reads almost nothing.
Every run gets a fixed budget of 150,000 tokens, two groups at a time and ten minutes.

On 2026-12-23 it was run by hand on Hold 1 (#716, 25 files) with DeepSeek V4.1 Flash:

| Token budget | Generated files | Files finished | Findings |
|---|---|---|---|
| 150,000 (today's) | included | 4 of 25 | 0 |
| 150,000 | left out | 0 of 24 | 0 |
| 800,000 | left out | 5 of 24 | 6 |

One group of this change needs more than 150,000 tokens by itself, so OCR stops before it starts it. The reviewer
is told the run was partial, but it gets no findings to work with.

## Design

- **D1. A profile may set its limits**: `max_tokens`, `concurrency` and `timeout_minutes`. The profile is
  user-global, so only the operator can raise what a run may spend.
- **D2. A profile that sets none keeps today's values and today's digest**, so an approval that froze it stands.
  Setting one changes the digest, as any other setting does.
- **D3. Limits are bounded**: `max_tokens` 50,000 to 10,000,000, `concurrency` 1 to 8, `timeout_minutes` 1 to 30.
  A value outside is refused as an invalid profile.
- **D4. The bridge waits long enough.** Its own deadline for a run, 11 minutes today, covers the longest timeout a
  profile may set.

## Non-goals

Choosing limits by the size of a change, more than one run at a time per host, and changing what OCR excludes.

## Acceptance

- A profile with `max_tokens = 4000000` runs OCR with that budget; one without it passes `150000` as now.
- The digest of an unchanged profile is the same before and after this work.
- A run may last 30 minutes, and the bridge does not give up on it first.
