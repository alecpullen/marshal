# Marshal's confirmations reach the person, and work

**Factory key** `marshal-confirmations`

## What is wrong

On 27 December a person asked Factory watch to change the model on three work items. It found them, called `factory_act`, and
stopped. The factory wants a person's confirmation for that action. Nobody was shown one, and the turn waited 28 minutes
until a restart ended it. Four separate faults stand between the person and the action:

1. **The confirmation is always read as expired.** The bridge sends `receiptExpiresAt`. Marshal's MCP client reads
   `expiresAt`, finds nothing, and keeps a zero time, which is in the past. Approving at once is refused too. The client's
   tests pass because their fake bridge sends the wrong name as well.
2. **A confirmation for any project but one is refused.** The session's ledger wants the confirmation's project to equal the
   session's. Factory watch and a thread act on every project, and their session is bound to the first of them.
3. **The Studio does not show it on Factory watch.** The request is parked on the session, and nothing the Studio reads
   carries it: not the watch, not the thread list, not the fleet's sessions. The page passes no asks to its transcript.
4. **It lapses after five minutes**, counted from when Marshal asked, not from when the person answered.

## What changes

- **M1.** The client reads the field the bridge sends. One shared example of the refusal is checked on both sides, so the
  two names cannot part again.
- **M2.** A verified session may record a confirmation for any project the bridge challenged it on. The bridge still decides:
  it minted the receipt for that exact operation and checks it again when it is presented.
- **M3.** A confirmation does not lapse while the person reads it. If the receipt has lapsed when they approve, Marshal sends
  the same request again without a receipt, gets a fresh one for the same operation, and presents that. The bridge's five
  minutes stay as they are. If the fresh challenge describes a different operation, nothing is run.
- **M4.** The thread list a daemon answers with also says what Factory watch is waiting for, and the Studio is told when that
  changes.
- **M5.** Factory watch shows the request as a card in the conversation, with *Approve once* and *Deny*, and *Needs you* lists
  it on every page. Its title is the bridge's own sentence for the action, not a tool name.
- **M6.** A question Factory watch asks through the same channel is shown the same way.

## Not here

Keeping messages through a restart (`messages-survive-restart`), what needs a confirmation, and the terminal's own card.
