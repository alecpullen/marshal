# A daily share of a provider's week

Status: approved 2026-12-29, with the mockups in `mockups/index.html`.

A subscription sells a week or a month of use. One busy day can spend most of it, and the factory then has
nothing left until the reset. With a daily share, the factory spreads what is left over the days that remain.

## 1. The share

- **S1. It is worked out again each day.** Today's share is what was left when the day began, divided by the
  days until the reset. A quiet day leaves more for the later ones, and a busy one leaves less.
- **S2. A day runs from midnight to midnight** in the host's own time. The day the plan resets counts as a day
  when at least six hours of it come before the reset.
- **S3. The last day has no share.** Everything that is left may be used.
- **S4. It is read from the provider's own figure** for the week, or for the month when there is no week. When
  a provider reports both, the one with less room today decides. A provider that reports neither has no share.
- **S5. Everything counts.** The figure covers the whole account, so threads, conversations, other people and
  use outside Marshal all take from today's share.

## 2. What it holds back

- **S6. New factory turns only.** A turn that runs is never stopped, so a day may end a little over. The next
  day's share is smaller by as much.
- **S7. Threads and conversations are never held.** Somebody waits for those.
- **S8. Work goes to the next provider in its pool.** It waits only when no provider in the pool has room, or
  when its exact model was chosen. It starts by itself after midnight.
- **S9. Urgent work may go over,** unless the host's settings say it may not.
- **S10. It replaces the share kept for high priority** for that provider's week or month. The other windows,
  such as five hours, keep that rule. The limit that stops work just before a plan is full also stays.
- **S11. A missing reading does not lift it.** Once today's share is used, it stays used until midnight, the
  reset, or a person's choice.

## 3. What a person can do

- **S12. Use more today** adds one more day's share, for today only. It can be pressed again.
- **S13. Ignore until the reset** drops the share for the rest of this week or month.
- **S14. Go back to the daily share** undoes both.
- **S15.** All three are a person's. An agent cannot press them.
- **S16. Off by default,** and set for each provider. Nothing suggests turning it on.

## 4. Where it shows

- **S17. The *Inference* panel** has a *Today* line for each provider with a share, a mark on the week's bar
  where today's share ends, and the two choices once the share is used. The bar's gauge button says so too.
- **S18. *Inference › Usage*** adds the week as days: what each used, today against its share, and about what
  is left for each later day.
- **S19. *Inference › Order*** has *Spread the week out*, with a switch for each provider and one for urgent
  work.
- **S20. A work item that waits** says which provider's share it waits for and that it starts after midnight.
  It offers *Use more today*, *Change the model* and *Ignore until the reset*.

## 5. Order of work

| Step | What | Needs |
|---|---|---|
| 1 | The share, the hold and the choices, on the daemon | |
| 2 | The screens | 1 |
