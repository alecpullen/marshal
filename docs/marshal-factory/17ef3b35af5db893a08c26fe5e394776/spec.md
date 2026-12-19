# Studio round cause labels: describe what each round actually did

**Factory key** `studio-round-cause-labels`
**Authored against** `origin/main` at `bc79ac9cf`.

## Problem

In `app/lib/src/model/work_item_model.dart:1582-1591`, `roundCauseWords` maps
the journal's round `causes` to labels that mislead the reader in both
`work_item_screen.dart:656` and `floor_item_view.dart:457`:

```dart
String roundCauseWords(String cause) => switch (cause) {
  'first' => 'repair',
  'ci' => 'CI failure',
  'review' => 'review',
  'continuation' => 'continuation',
  'conflict' => 'merge with main',
  'question' => 'answered question',
  'resume' => 'resumed',
  _ => cause,
};
```

On item `0aa9c013`, this renders as:
- `Round 1 — repair` (when it was actually the initial implementation!)
- `Round 2 — review` (looks like a review-only round, when it was a repair round triggered by Round 1's review)
- `Round 3 — review`
- `Round 4 — review`

## Decisions

### D1 — Label each cause clearly by what triggered the round

Update `roundCauseWords` in `app/lib/src/model/work_item_model.dart`:

| Cause | Old label | New label |
| --- | --- | --- |
| `'first'` | `'repair'` | `'initial implementation'` |
| `'ci'` | `'CI failure'` | `'repair after CI failure'` |
| `'review'` | `'review'` | `'repair after review'` |
| `'continuation'` | `'continuation'` | `'continuation'` |
| `'conflict'` | `'merge with main'` | `'merge with main'` |
| `'question'` | `'answered question'` | `'answered question'` |
| `'resume'` | `'resumed'` | `'resumed'` |
| unknown | `cause` | `cause` |

Update the doc comment on `WorkItemRound.causes` and `roundCauseWords`, and
check `WorkItemRound.causesWords` rendering on both `work_item_screen.dart` and
`floor_item_view.dart` so there is no truncation or awkward wrapping.

## Constraints

- No wire/contract change; Go backend stays untouched.
- Unknown causes from newer bridges still fall through unchanged (`_ => cause`).
- Follow `docs/studio-flutter/design-system.md` (no kit/token changes needed).
