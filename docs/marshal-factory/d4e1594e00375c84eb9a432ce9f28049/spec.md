# The factory names what an item is really waiting for

Three things a work item's status says are wrong or hard to read. All three are
the bridge's words, so they are fixed there and every client gains.

## W1. A finished item held by the one it builds on says so

An item can be marked ready only while every item it needs is ready or merged
(`factoryReadyNeedsMet`). When its own checks and review are done but a need has
gone back for a repair, it waits in `checking`. Today its status says
`waitingOn: worker` with "the scheduler is about to derive this item's next step:
its checks finished on … and nothing else is running". Nothing is about to
happen, and the item looks stuck. Seen on 26 December 2026: a finished item sat
that way for over half an hour while the item under it was repaired.

Its status says instead `waitingOn: need`, names the needs in `waitingItems`,
and gives a reason that names the first and counts the rest. Factory health no
longer counts it as an idle item, because it is not one.

A need that is held or paused keeps the reason it has today, which says more.

The scheduler does not change. Only what is reported does.

## W2. A route the item no longer uses is not shown

The status names the route of the newest turn that drew from a provider pool. An
item moved from a pool to a pinned model keeps the old pool turn in its history,
so its row went on naming the old provider while its worker ran on another. The
route is now the newest implement or review turn's own: none when that turn drew
from no pool, as a pinned item has always reported.

## W3. A turn that outlived a restart is described in plain words

"the turn kept running through a restart; collecting it" becomes "Marshal
restarted while this step was running; it is finishing". Events already written
to a journal keep their words.

## Not in scope

- Any change to when an item is made ready, restacked or repaired.
- Naming the provider of a pinned turn. The status has no field for it.
