# A quick look at the screens a worker made

## Why

An implementer that changes a screen renders it before and after, and the factory keeps those pictures. The reviewer renders and
looks again, which is slow, and a fault it misses reaches the person. A decision model can look at every changed picture in
seconds and tell the reviewer where to look first.

Clef 2 was tried on Marshal's own screens. Of 96 kept pictures it flagged 1. Faults were then drawn onto 16 of them: cut off
buttons and text, overlaps, faint text, a badge over a label. It flagged all 16 at the 35% the picture review uses. Two
were close to the line.

## Decisions

- **V1. When:** just before a review starts, on the pictures of the round it reviews. Only those that are new, or differ from the
  picture before.
- **V2. Two looks,** as in the picture review: quick decisions first, then the project's chosen model on what was flagged.
- **V3. The reviewer decides.** Confirmed faults go in its prompt as places to look, never as findings. Only a finding the reviewer
  makes can send work back.
- **V4. A project chooses** *Off*, *Record only* or *On*, and the model for the second look. It starts *Off*.
- **V5. Record only** keeps the answers and shows them on the item. The reviewer is not told.
- **V6. It says what it did.** The item's pictures read "Looked at 28 changed pictures: 1 to check", or "No pictures to check" when the
  worker made none.
- **V7. It never holds a review up for long.** After 90 seconds the review starts with what is known. No answer is no opinion.
- **V8. At most the pictures a round keeps**, which the factory already limits.

## Not now

Pictures the reviewer renders, sending work back without the reviewer, and projects whose workers do not write the picture manifest.

## Acceptance

- *Off*, no request is made and the review's prompt has the bytes it had.
- *On*, a cut off button is named in the reviewer's prompt with its screen, state, width and theme.
