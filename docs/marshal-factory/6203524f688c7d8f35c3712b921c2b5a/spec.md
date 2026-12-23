# Factory hold release faults: letting go of a hold is safe in the cases Hold 2 missed

## Problem

Hold 2 (#717, item 87f2cf61) lets an owner extend, release and take over a hold. Its last review and an Open Code
Review run on 2026-12-23 found cases it gets wrong. Each was confirmed in the code at `91e4bfcfd`.

1. A release panics when the branch moved forward and the item has no pull request yet. The request fails, and the
   item stays held however often it is tried.
2. Marshal may release any agent's hold without asking a person. Hold's design says it may release only its own (D20).
3. Where names are off, releasing your own hold tells everyone that someone else released it.
4. A second release of the same item within a day is not announced, because both use one id. After a release, an
   earlier take-over is announced again under a new id.
5. If a hold is extended at the moment its end time is noticed, its owner is asked about a time that has not come,
   and is then not asked when it does.
6. A person the proxy verified is replaced by the person a client was registered with.

## Design

- **D1. A release without a pull request adopts the branch's head into the round.** The item goes on from its state,
  and opens its pull request as it would have.
- **D2. Marshal acts alone only on its own hold**, matched by its session. Any other hold needs the person, as other
  limited actions do.
- **D3. An unnamed owner's hold released by an unnamed caller is worded as the owner's own release.** The two cannot
  be told apart, so nobody is told that somebody else did it.
- **D4. Each take-over and each release is one announcement**, identified by the item, the event and its time.
- **D5. The overdue question is decided on the item as it stands when it is written.**
- **D6. The verified person wins**, then the client's registered person, then the call's own `for`.

## Non-goals

New hold actions, the Studio's hold controls, and who may release a person's hold (anyone, as decided).

## Acceptance

- Releasing a hold on a published branch with no pull request succeeds, and the next step opens the pull request.
- Marshal's release of another agent's hold needs a person's direction. Its own does not.
- With names off, a release raises no "someone else" notice.
- Two releases within a day are two notices, and a take-over is announced once even after a release.
