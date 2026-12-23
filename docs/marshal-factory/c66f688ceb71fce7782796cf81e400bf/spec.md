# A hold without names can be let go

Status: draft for review, 2026-12-23.

## Problem

A daemon that is not told who its web callers are records them all as "unidentified". A hold made there has an
unidentified owner, and `factoryHoldOwnedBy` answers that such an owner matches nobody. So the bridge refuses
`release_hold` and `extend_hold` to everyone, the holder included, and taking the hold over only makes another
unidentified owner. The way out is to wait until a day after the end-time question, and a hold with no end time waits
longer. Decision D16 of the factory hold design says that everyone is asked to confirm in this case, not refused.

## Decisions

- **D1.** When the hold's owner is unidentified or has no name, an unidentified caller may release or extend it. The
  bridge cannot tell the two people apart, and a hold is a lock against accidents, not a permission (hold design D17).
- **D2.** Only release and extend. Everything else is still refused until the hold is released, so an unnamed caller
  must say that the hold is over before acting on the item.
- **D3.** An agent, an MCP client or a named person is not an unidentified caller. They are refused as they are today,
  and may take over where they already can.
- **D4.** The Studio asks for confirmation. The bridge does not need a new field.

## Non-goals

Changing holds where names are on, and turning names on.
