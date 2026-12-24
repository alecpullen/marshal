# One fresh run, then a repair

When a pull request's check fails and its run merged an older target branch, the factory merges the target as it is now
and lets the checks run again, so that a failure `main` has since fixed never costs a repair. It decides this from the
newest run alone. When `main` moves while each run is going, every failure looks old, and the item merges and waits again
without end.

On 2026-12-24 pull request 796 did this five times in an hour. The same three Go tests failed every time, nobody was
told, and no repair started, while two other items built on it.

- **N1.** One round asks for at most one fresh run for one failed check. When the same check fails again on the head that
  run made, the failure is the work's own, however far the target has moved since.
- **N2.** Such a failure goes on as a failure on the current target does: compared with the target's own failures first,
  re-run in place once where the forge can, then repaired.
- **N3.** The repair says the check failed, not that the target must be merged, and it counts as a repair.
- **N4.** A different check that fails for the first time after a fresh run may ask for its own.
- **N5.** A new round, or a head the factory did not make, starts again.

## GitHub answers late (added 2026-12-25)

GitHub accepts the request and pushes the merge a few seconds later. The factory reads the pull request at once, sees the old
head, and records that nothing was asked for. It then adopts the new head as somebody's push and forgets what the round
knew. Pull request 796 took this path all five times, so the rules above never applied.

- **N6.** An accepted request whose new head is not there yet is a fresh run that was asked for, not one that was skipped.
- **N7.** The head that request produces keeps the round's memory of its fresh runs, also after a restart. Only one head may
  use this. A later push starts again, as N5 says.
