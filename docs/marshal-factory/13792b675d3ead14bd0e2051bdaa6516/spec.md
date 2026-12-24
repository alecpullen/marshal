# Work goes to the right provider by its priority

Builds on `docs/factory-provider-pool-design.md` and section 3 of the background lanes design (#712). Where this document
and that section differ, this one decides.

## Why

A host has several model providers with different limits. One is fast and spends a weekly quota. One has no quota, runs a
few agents at full speed and more of them slowly. One may be a small model on the host itself. The person wants the
quota kept for work that matters, and the rest to use what costs nothing, without setting a model on every item.

## Which provider a turn uses

- **R1. Priority alone decides.** A turn's tier is its item's effective priority, which already rises when a higher item
  needs it. A repair round, or another item waiting, no longer makes a turn urgent.
- **R2. High and urgent** turns try the pool's routes in the order the pool lists them.
- **R3. Normal and low** turns try, in the pool's order within each step:
  1. unlimited providers with a full-speed lane free;
  2. metered providers under the spill percentage;
  3. unlimited providers whose full-speed lanes are busy, up to their top limit. This is slower work.
- **R4.** `waitForFullSpeed` leaves out step 3, so the turn waits. It is off unless the person turns it on.
- **R5. A provider may take only some tiers.** `priorities` lists them; empty means all. A route whose provider does not
  take the turn's tier is not used for it. Every pool must have a provider for each tier, checked when it is saved. If a
  later change leaves an approved item with none, its whole list is used.
- **R6. A pool with no unlimited provider** keeps its listed order for every tier, after R5.
- **R7. The always-on Marshal thread counts.** While it has a turn running, it takes one lane of the provider it runs on.
- **R8. The reason is recorded with the route**, in words, and shown on the item: "normal priority", "low priority, on a
  busy provider".

## Reviews

- **R9.** A review draws from a pool of its own, `reviewerPool`, by the same rules.
- **R10.** A model that must not review is left out of that pool. The local model is.
- **R11.** A reviewer chosen on the item itself wins over the project's default pool. An external agent as reviewer
  never uses a pool.

## Defaults

- **R12.** A project's factory defaults may name the implementer's pool and the reviewer's pool. A route or a pool chosen
  on the item wins. An approved item keeps the routes it was approved with.

## Threads

- **R13.** Threads the person opens have a model slot of their own, `thread`. When it is empty they use `marshal`, then
  `default`, as they do now. The always-on Marshal thread keeps `marshal`, then `default`.
- **R14.** When the slot's provider is at its limit, a new thread offers the default model instead and says why. The
  person can choose otherwise. A thread already open never changes model by itself.

## Left for later

- A Settings page for all of this, and the provider and reason on the item's page. Drawn first, then built outside the
  factory.
- Outside agents, such as Claude, in a pool. It waits until a full account can be noticed.
