# Thinking worth looking at

## Problem

While an agent thinks, the Studio draws a grey "Thinking" with a *Details*
control under it. The words behind it, and how long it has been going, are
hidden. When the thinking ends the row vanishes: the finished thoughts and
their durations reach the Studio with each step, and it draws them nowhere.

The person approved a playable mock-up of the behaviour below on
28 December 2026, and chose to see the latest lines while it runs.

## What must be true

- **T1.** While the agent thinks, the row says "Thinking" with a soft light
  moving through the word, and the time that has passed. Under it are the
  latest three lines of the thinking, fading out at the top.
- **T2.** The three lines have a fixed height from the first word, so nothing
  moves as they pass.
- **T3.** Pressing the row shows all of the thinking so far and keeps it open
  while more arrives. Opening is reading: the list stops following the live
  end. Pressing again folds it.
- **T4.** When a turn has finished thinking once, one line says "Thought for
  12s" and how the thinking began. Pressing it shows the whole text.
- **T5.** Several thoughts in one turn share one line: "Thought 4 times · 1m
  10s". Pressing it shows each, under its own time.
- **T6.** That line stands directly above what the agent is doing now. When the
  turn is finished it is the first thing inside the line for the turn's work,
  so a finished conversation still reads as question and answer.
- **T7.** In the *Everything* view each step shows its own thoughts, where they
  happened.
- **T8.** A thought without a recorded duration says "Thought", never a time of
  zero.
- **T9.** Thinking is always `small` and `muted`: quieter than anything the
  agent says to the person.
- **T10.** An agent that shares no thinking shows none of this. Its status line
  says it is working.
- **T11.** Under Reduce Motion the light does not move and lines appear at once.
- **T12.** Finding a word that is inside a thought opens the row that holds it.

## Where

Every transcript. Where the conversation has a status line
(`docs/thread-progress/feature-spec.md`), live thinking is drawn there; a factory worker's
transcript, which has none, draws it as its last row.

## Not in this work

Any change to the daemon, the wire, or which agents share their thinking.
