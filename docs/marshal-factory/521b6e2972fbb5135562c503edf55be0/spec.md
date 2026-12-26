# Transcripts load light and scroll under a finger

**Factory key** `transcript-light-touch` · **Status** reported by the user 2026-12-26, measured the same day

## What is wrong

**Factory watch is slow to fill.** Its transcript is 28.5 MB, and opening it reads that twice. 23.9 MB of it is one
mistake: a tool call's arguments and output are cut at 4 KB, but its *summary* is sent whole, and its *summary line* is
the "first line" of the summary. The factory's tools answer in a single line of JSON, so both fields hold the whole
answer, up to 52 KB each, for 1,346 calls. With both cut to 400 bytes the same transcript is 3.9 MB, and 0.5 MB as the
browser receives it, instead of 4.3 MB.

**A transcript jumps and jitters on a touch screen.** Measured with a scripted finger:

- The layer that lets a mouse select text also takes a finger's drag. Within 44 px of the top or bottom edge it starts
  its own scrolling, the way a mouse selection needs. For a finger that is the *opposite* way: a drag that moved the page
  +15 px a frame turned into −32 px a frame.
- While an agent is writing and the view follows its end, dragging up is undone each time a line arrives, until the
  finger has got more than 44 px away between two lines.

## What changes

- **L1.** A call's summary and summary line in a transcript are at most 400 bytes each, cut between characters. Its
  arguments, output and full details are as they were. This applies to every session: threads, agents and workers.
- **L2.** A finger's drag only scrolls. It never selects text and never starts edge scrolling. A mouse is unchanged.
- **L3.** Holding a finger still on a message selects the word there and opens the menu, with *Copy* and *Copy the
  message*. A tap elsewhere clears it. This replaces selecting by dragging, which could not be used on a touch screen.
- **L4.** Nothing moves the list while a person is dragging it or it is still gliding. What would have moved it waits.
- **L5.** Scrolling towards earlier messages stops following the live end at once, by finger, wheel or trackpad.
  Following starts again when the person comes to rest at the end, or presses *Jump to live*.

## What stays the same

*Jump to live* and its count, keeping your place when rows above change, find, resting a finished conversation at its
answer, mouse selection with its double and triple click, and the terminal.

## Not here

An always-on conversation keeps growing by about 1 MB a day even with this. Reading only its newest part, with older
turns on request, is a separate change. "Transcripts open fast" (already queued) removes the second read.
