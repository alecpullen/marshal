# Factory watch wakes only when it matters

## Why

Factory watch sends its model an update for every step an item it watches takes. In 2.5 days that was 229 updates, about 80
seconds each. In 9 of them the model asked the person something or acted. The rest rewrote its own notes and said what the page
already lists.

Two ways to tell them apart were tried on those 229. A rule on the state an item moved to would have sent about 70, and kept 8 of
the 9. A decision model did no better. So this uses the rule and no model.

## Decisions

- **W1. What wakes it:** an item enters `needs_input`, `recovering`, `stopped` or `ready`; a change closes the last item of an open
  commitment; a thread hands a question back; or the scheduler stops or is stuck.
- **W2. Everything else worth telling is routine**, such as `checking`, `reviewing`, `repairing` and other items closing. It is
  held, and told with the next update.
- **W3. Routine news waits an hour at most.** When the oldest has waited that long, an update goes out for it alone.
- **W4. The other rules stand:** the 60 second gather, 5 minutes between updates, never talking over a person, pausing, and what a
  person did themselves not starting an update.
- **W5. The page does not change what it lists.** Every change still shows as it happens. Changes that wait are not counted as
  waiting to be told until they are due or something wakes it, so the page can say the watch is quiet.

This changes D5 and D6 of `docs/marshal-always-on/feature-spec.md`, which is updated with it.

## Not now

A setting for the hour, and using a decision model here.

## Acceptance

- An item that goes from building to checking to reviewing to ready causes one update, which lists it as ready.
- An item that needs the person is told as fast as today.
- An item that only repairs and is checked for three hours causes at most three updates.
