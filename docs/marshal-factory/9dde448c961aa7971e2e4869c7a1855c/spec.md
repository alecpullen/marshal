# A worker's pictures are kept after every turn

## Why

When an implementer finishes a turn, the factory keeps the before and after pictures its last `scripts/ui-shots.sh --compare`
made, and the Studio shows them on the item. That happens only in `CollectTurn`, which runs when a turn outlived a daemon
restart. An ordinary turn ends in `ExecuteTurn`, or in `ContinueTurn` after its subagents, and its pictures are lost. On
2026-12-25, of the 26 newest items with a round, only items with a collected turn had a picture record.

## Decisions

- **S1. Every way an implementer's turn can complete keeps its pictures**: run, continued or collected.
- **S2. A turn that did not complete keeps nothing**, so a failed turn never replaces an earlier round's pictures.
- **S3. A capture that fails is logged and stops nothing**, as today.
- **S4. A round that made no pictures does not hide the last ones.** Today it replaces the record with an empty one. The record
  keeps the round its pictures came from, and the Studio already names that round.

## Acceptance

An item whose implementer ran `--compare` in an ordinary turn shows its pictures in the Studio.
