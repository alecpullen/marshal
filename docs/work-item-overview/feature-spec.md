# The work item's Overview

Status: approved 2026-12-24 (direction and mockups).

A person opening a work item sees what it is for, what is happening now and what has been
done, without reading a transcript.

## 1. Why

- The Overview opens on properties and asks. What the item is for, and what it is doing, are
  not on it.
- Plan steps look random. A step is ticked only when a commit's title says `task N` in a set
  form, which no prompt asks for, and the count is read from the worker's checkout, so it goes
  when that is cleaned up. Of 37 recent items with steps, none shows a tick now.
- Rounds show no times, though the journal has them.
- A worker's row says nothing about what the worker did or is waiting for.

## 2. The page

![Building](mockups/building-desktop.png)
![Reviewing](mockups/review-desktop.png)
![Ready](mockups/ready-phone.png)

- **O1. What it is for** comes first: the plan's own goal, one or two sentences.
- **O2. Now** is one box: a sentence, a line of detail and how long. When the item waits on the
  person, its existing ask card takes the box's place. A ready item's box says it is ready and
  is not counted as needing the person.
- **O3. What changed** is two plain sentences from the worker's newest report, with the round it
  came from. It is absent until there is a report.
- **O4. Plan** lists the steps: done, being done, not started, left, or not confirmed, with
  times where known. When all are done they fold into one line that opens.
- **O5. Rounds**, newest first: total time, a bar of build, checks and review, the same in
  words, and one line on what came of it. Time spent waiting on a person is named apart.
- **O6. Workers**, newest first: role and round, what each did or waits for, and its time.
  Pressing one opens its transcript.
- **O7. Properties** stay at the side, and last on the phone.
- **O8. The activity list leaves the Overview** and opens from the ⋯ menu.
- **O9.** Existing cards keep their places above the plan: a hold, a worker's question, a plan
  change, steps left for the person.

## 3. Where the words come from

- **O10. The daemon writes every sentence** from its records, on each read. No model is called
  for the page. O1 is the plan's text and O3 the worker's.
- **O11. The plain summary** is asked of the worker in its report and carried in the report's
  existing structuring step, so it costs no extra call. When a report has none, the first two
  sentences of its summary are used.
- **O12. Nothing is guessed.** What the records do not say is left out.

## 4. Plan steps that can be trusted

- **O13. Asked for.** The implementer is told to commit once per step and end the message with
  `Plan-step: N`.
- **O14. Accounted for.** Its report says for each step whether it is done or left. The report
  writer is given the list of steps, so a long plan is not cut before the last one.
- **O15. Kept.** The step each commit named, and when, is recorded in the journal at the end of
  a turn, so it outlives the checkout.
- **O16. While a worker is building**, the step being done is the one whose files the newest
  unnumbered changes touch, or else the first that is not done.
- **O17. A step nobody accounts for is "not confirmed"**, never ticked. The reviewer is told to
  look for it in the change, and a step that is missing is a blocking finding, which sends the
  item back. A review that passes confirms the rest.
- A step counted by the reviewer replaces sending the worker back for its words alone: that
  would spend a round on a sentence, and a continuation with no new commit stops the item.

## 5. Not included

- A summary written by a background model. It can take O3's place later.
- Steps for items finished before this, beyond what their review confirms.
- Changes to the other tabs.

## 6. Order of work

| | What | Built by |
|---|---|---|
| 1 | Workers open the right transcript | Sonnet (started) |
| 2 | Steps, the plain summary and `GET /api/factory/items/{id}/overview` | Factory |
| 3 | The page | Sonnet, after 1 and on 2's contract |

## 7. How we know it works

- A real item with four steps shows each ticked within a minute of its commit, and still shows
  them after its workers are cleaned up.
- An implementer that never mentions a step shows it as not confirmed, and the reviewer is
  asked about it.
- While the automated review runs, the page says so.
- Every state matches its mockup at 1440 and 390 wide, light and dark.
