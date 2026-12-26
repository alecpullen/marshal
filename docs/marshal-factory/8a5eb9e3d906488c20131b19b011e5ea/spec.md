# A review report never loses its findings

**Factory key** `factory-review-findings-counted`

## What is wrong

After a review, a model copies the reviewer's message into the factory's report. Nothing checks that every finding was
copied. A report that says "complete" with an empty list reads as a clean review, and the pull request is marked ready.

On 26 December twenty real finished turns were run through this step on two models. One model turned a review with
fourteen findings, five of them should-fix, into a complete report with none, four times out of four. Its own summary said
"five should-fix findings". The report was accepted each time.

Asking the model to count the findings before listing them fixed that review: all fourteen came back at the first try.
The other model once counted nine nits as seven and listed all nine, so a list longer than the count must be accepted.

## What changes

- **C1.** A review's report counts the findings that still stand, by seriousness, before it lists them.
- **C2.** A list with fewer blocking or should-fix findings than the count, or an empty list with any count above zero, is
  sent back once, saying what is missing. If it is still short, the report is refused.
- **C3.** A list short only of nits is sent back once, and is then accepted.
- **C4.** A list longer than the count is accepted.
- **C5.** An empty list with a count of zero, where the reviewer's message or the summary speaks of standing findings, is
  asked about once: list them, or say why none stands. The second answer is accepted if it gives a reason.
- **C6.** A refused report is never read as a clean review. It is a report that could not be written, which the factory
  already asks for again or puts in front of a person, and the reason says how many findings were missing.

Findings the reviewer says are fixed do not count. An OCR suggestion counts only as the finding the reviewer made of it.

## Not here

Reading the reviewer's message without a model, checking the wording of each finding, and builders' reports.
