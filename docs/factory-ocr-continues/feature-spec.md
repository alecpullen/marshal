# Factory OCR: a long plan and an answered question do not stop a review

## What happened

The review of #736 (2026-12-23) stopped three ways in a row:

1. OCR failed at once with `exit_failure`. The engine refuses a background file
   over 8,000 characters ("exceeding the hard limit of 8000 (aborting)"). Marshal
   sends the approved plan and spec, up to 32 KiB. That item's were 29,663
   characters. Every item with a long plan loses OCR, on every round.
2. The reviewer finished with six nits and flagged the missing OCR evidence, as
   it is told to. The report was then read as "could not read an input", so a
   person was asked a question that had no point.
3. The person answered. The answer starts a second review effect on the same
   round, and the round already carries the first effect's OCR run, so the review
   was refused before it started: "the round already carries ocr evidence for
   another range or state". Every retry is refused the same way.

## Decisions

- **D1.** What OCR is sent fits the engine: at most 8,000 bytes, which is never
  more than 8,000 characters. The host enforces it too. `MaxBackgroundBytes`
  stays 32 KiB: it is part of the profile digest that approved items froze, and
  changing it would refuse OCR for all of them.
- **D2.** The limit is shared so that nothing important is lost from the end: the
  commits, the reviewer instructions and the earlier findings come first, then
  the spec, then as much of the plan as fits. A part that is cut says so.
- **D3.** OCR evidence is never an input a review needs. The reviewer and the
  report synthesis are both told so: missing, partial or failed OCR is mentioned
  in the summary, and the review is complete.
- **D4.** A later review effect on the same round uses the settled OCR run the
  round has, when it is for the same approval, commits and profile. The run is
  moved to the new effect in the journal; OCR is not run again.
- **D5.** A run left by an earlier effect that does not match is replaced, not a
  reason to refuse. A run of the current effect keeps today's rules.

## Not in scope

Splitting a change across several OCR runs, and changing the token budget.
