# A conversation always says what is happening

## Problem

In a thread it is hard to tell whether a message was sent and whether the
agent is doing anything:

- "Sending" is drawn only after a second, and nothing ever says "sent".
- Between a message being taken and the agent's first step, the page shows
  nothing. The same gap returns between steps, while the model is thinking up
  the next one, and it can last minutes.
- A thread with work items ends in their cards, which push what the agent is
  doing out of view.
- *Send* looks ready with nothing to send.

The person approved a playable mock-up of the behaviour below on
28 December 2026.

## What must be true

### A message from the person

- **P1.** On Send the bubble is drawn at once, rising from below as it fades
  in, with "Sending" under it from the first frame.
- **P2.** When the daemon has taken the message, the words become "Sent" with a
  tick. When the transcript holds the message, the words close and nothing
  under them jumps.
- **P3.** A message added to running work says "Marshal will read this after the
  current step", naming the agent of that conversation. When it is read, the
  word is "Read" with a tick, and then it closes.
- **P4.** A message that failed stays where it is, says why in the error colour,
  and offers *Send again* and *Dismiss*, as today.

### What the agent is doing

- **P5.** From the moment a message is taken until its reply is finished, the
  last thing in the conversation is one status line: a pulsing dot, a few words
  and the time that has passed. There is never a gap.
- **P6.** It says one thing, the first of these that is true:
  1. nothing at all, while the agent waits for an answer from the person: the
     question says so itself;
  2. "Reconnecting. Marshal keeps working", with no time and a still dot, when
     the host is not connected;
  3. the call that is running ("Running go test ./web"), with its latest line of
     output under it, and "and 2 more" when several run at once;
  4. "Thinking", while the agent shares its thinking;
  5. "Writing", while a reply is arriving;
  6. "Starting the agent", before the session exists;
  7. "Waiting for the model" for Marshal's own agent, "Working" for an outside
     one, which does not say what it waits for.
- **P7.** After 30 seconds without any news while waiting for the model, the
  words are "Still waiting for the model. It is slower than usual" and the dot
  turns quiet.
- **P8.** A time is shown only where its start is known: from the daemon's own
  record, or from a change this page saw. A page opened in the middle of a wait
  shows no time until something changes.
- **P9.** The status line comes after everything else, cards included, so a
  person at the end of the conversation always sees it. The running call is
  drawn there and not a second time above it.
- **P10.** *Jump to live* says the same words as the status line.

### Motion

- **P11.** A row that arrives at the live end fades in and rises a little. It
  takes its full height at once, so nothing below or above it slides, and the
  scrolling rules do not change. Nothing animates on a first load, after a
  reconnect, or while the person is reading earlier rows.
- **P12.** The status line's words change with a short crossfade; its place does
  not move.
- **P13.** Under Reduce Motion every change is immediate.

### The box

- **P14.** *Send* and *Steer* are off while there is nothing to send.

## Where

Marshal threads, Factory watch and agent conversations: every transcript with a
message box. A factory worker's transcript, a parked one and a subagent's keep
what they have.

## Not in this work

How thinking itself is drawn (`docs/thread-thinking/feature-spec.md`); streaming a reply word
by word where the agent does not send it that way; any change to the daemon or
the wire.
