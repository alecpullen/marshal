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
  on the item wins. An approved item keeps the routes it was approved with. An item that follows a default, or whose
  pool's routes changed, takes the new routes from its next turn (`docs/model-groups/feature-spec.md`, G7).

## Threads

- **R13.** Threads the person opens have a model slot of their own, `thread`. When it is empty they use `marshal`, then
  `default`, as they do now. The always-on Marshal thread keeps `marshal`, then `default`.
- **R14.** When the slot's provider is at its limit, a new thread offers the default model instead and says why. The
  person can choose otherwise. A thread already open never changes model by itself.

## An order for each priority

- **R15.** A pool may state its own order for a tier: the models to try, first to last. A model the order leaves out is not
  used for that tier in that pool. The order replaces R5's `priorities` there.
- **R16.** A tier with no order keeps the rules above. Urgent work with no order of its own uses high's.
- **R17.** The order says which provider is tried first. High and urgent work goes down it once. Normal and low work goes
  down it once, using an unlimited provider only while it has a full-speed lane free and a metered one only under the spill
  percentage. Then it tries the unlimited providers again as slower work, unless `waitForFullSpeed`. A model group's
  metered providers that stand next to each other in that order are shared between instead of tried strictly
  first-to-last (`docs/model-groups/feature-spec.md`, G11).
- **R18.** The order is read when a turn starts, so a change applies to work already approved. It can only reorder or leave
  out the routes that the approval froze, never add one. An item that follows a default, or whose pool's routes changed,
  takes the new routes from its next turn (`docs/model-groups/feature-spec.md`, G7).
- **R19.** When a turn did not get the first provider in its order, the recorded reason names it: "normal priority,
  openscale.so had no room".

## Screens

Approved by the user on 2026-12-24 from `mockups/`, with the title *Inference*. Built outside the factory.

- **Work:** a working item's line ends with its provider: "Implementing · Openscale". A queued item names one only when it
  waits for it. A paused provider is one line above the list, saying until when and where its work goes.
- **The usage meter** names the provider its number belongs to. It opens *Inference*: every configured provider and agent,
  how many turns it is running, its lanes or its usage with the reset, and a link to the order. On a phone it opens from
  the "…" button.
- **An item's Overview** shows who builds and who reviews, each with its provider and the recorded reason.
- **Settings › Inference** has a list each for high, normal and low, and the rules for a busy provider under them. The word
  in every label is "provider", not "AI".

## Left for later

- Outside agents, such as Claude, in a pool: see `docs/provider-lists/feature-spec.md` (rules L1 to L11 for the routing,
  S1 to S8 for the screen).

## One Inference panel and page (approved 2026-12-25, pictures `mockups/usage-*.png`)

The usage tracker in the bar, the Inference panel on Work and the Usage settings page show the same providers from the same
readings. They become one panel and one page.

- One panel, *Inference*, opens from the bar on every page. On a phone it is a sheet. Work has no panel of its own.
- The bar shows only a button. It names a provider when one in use passes 75%, or is at its limit with the time it is back. It
  shows today's spend only when there is some. A provider that nothing is routed to never appears there.
- The panel lists each provider in use with its windows or lanes, who is working, and when it resets, and then those not in use.
- Settings has one *Inference* page with two tabs. *Usage* has the plans, tokens a day, and where they went. *Order* is the page
  approved before (`mockups/settings-*.png`). "Usage and audit" goes: Audit has a page already, and disk moves to Factory.
