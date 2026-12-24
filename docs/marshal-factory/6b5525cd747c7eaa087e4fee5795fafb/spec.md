# The Overview names the round a review belongs to

## Why

A review's effect is stored with round 0; only an implementer's turn carries its number. The Overview reads
the number directly, so on real items it says "Reviewing round 0", never says that the automated review is
running, gives reviewers no round, and says "passed it" of a review that sent the work back. The factory's
review statistics have the same fault: only the first review of each item is counted, and it is credited with
the newest reviewed round's findings.

## Decisions

- **R1.** A review's round is found from the records: the round whose review names that effect, or else the
  newest round that had started when the effect was made.
- **R2.** Everything that asks for a review's round uses that one answer.
- **R3.** Counts read properly: "1 small note was left open", "Sent back: 1 fault. …".
- **R4.** What is stored does not change, so existing items read correctly at once.
