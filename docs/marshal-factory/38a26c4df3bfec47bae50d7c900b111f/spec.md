# Messages survive a restart, and a restart is named

**Factory key** `messages-survive-restart`

## What is wrong

A message sent while an agent works waits until the agent's current step ends. It is held in memory only. On 27 December two
messages waited behind a stuck step for over twenty minutes; the daemon was updated, the agent's process was replaced, and
both were gone without a word. The Studio had accepted them.

The turn itself then read "Ended without an answer", which is not what happened: a restart stopped it. The only way to go on
was to type the request again.

A page that is reloaded while a message waits also stops showing it, because only the page that sent it knew of it.

## What changes

- **R1.** A waiting message is saved with its session when it is accepted, and removed when a model request has carried it,
  or when the person takes it back or clears it. Shutting down does not remove it.
- **R2.** A session that starts again holds the messages that were waiting. The next turn reads them, in order.
- **R3.** Every page showing the session draws the waiting messages, whichever page sent them. A message is drawn once.
- **R4.** A turn that a restart stopped says *Stopped by a restart*.
- **R5.** On the last turn, that line has a *Run again* button, on Factory watch and on a thread. It sends the same request
  again. Messages that were waiting go with it. Nothing runs again by itself: the turn may have acted before it stopped.

## Not here

Resuming a stopped turn from the step it reached, and holding a restart back while a message waits.
