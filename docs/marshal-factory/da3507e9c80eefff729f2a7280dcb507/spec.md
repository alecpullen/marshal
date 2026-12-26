# The tray menu: what needs you, what is left, what is running

Status: approved 2026-12-27 from mockups (the right-click menu). The Mac panel
on a left click is a later piece of work and is not specified here.

## Problem

The menu-bar item's menu is about the daemon: one status line with a process
id, start or stop, the log, launch at login. It says nothing about the three
things a person glances at it for: whether anything needs them, how much of
each plan is left, and what is running. An app that connects to a daemon
elsewhere shows even less: a line for each host.

The app already knows all of it. The Studio in the same process holds the Now
page's list, the Inference panel's readings and each host's pause.

## The menu

One host, everything in use:

```
2 things need you                          >
6 working, 1 waiting
--------------
OpenCode Go: 43% of the week, 4 working    >
Openscale: 2 of 2 lanes, 3 slower          >
Claude: 85% of the week                    >
Ollama Cloud: full, back Monday 11:00      >
Open Inference…
--------------
Pause factory
Open Studio
Open Fleet…
Marshal is running                         >
--------------
Quit
```

**M1. What needs you.** The first line counts the entries of Now's *Needs you*,
*Stopped* and *Ready to merge* groups, across every host: "1 thing needs you",
"2 things need you". It opens to one line for each, in that group order and
Now's order within a group. A line reads `<title>: <why>`, where why is
"stopped", "ready to merge", or for *Needs you* the entry's own sentence. The
title is cut at 48 characters and the reason at 40, with an ellipsis. At most
ten are listed; an eleventh line, "3 more…", opens Now. Choosing a line opens
the window on Now with that entry selected. With nothing to do the line reads
"Nothing needs you" and is disabled.

The number can be larger than the badge on the Studio's *Now* row, which counts
only *Needs you*. The menu also counts what has stopped and what waits to be
merged, because those wait for a person too.

**M2. What is running.** The second line is a disabled fact: the entries of
Now's *Running* group, and the orders the Floor calls queued: "6 working, 1
waiting". A zero is left out; with neither it reads "Nothing is running". When
every connected host's factory is paused it reads "Factory paused", followed by
", 6 finishing" while something runs.

**M3. One line for each provider in use**, in the Inference panel's order. A
provider nothing is routed to is left out, by the panel's own rule. The line is
the name, a colon and the first of these that applies:

1. at its limit: "full, back Monday 11:00", or "full" when it did not say when;
2. it has lanes: "2 of 2 lanes", then ", 3 slower" when more run than fit;
3. it has windows: the fullest one, "43% of the week", then ", 4 working";
4. turns run on it: "4 working";
5. otherwise "nothing running".

It opens to disabled lines: one for each window ("Week: 43%, resets Monday
11:00"), the lanes ("Lanes: 2 of 2 busy"), each balance that is not zero, how
many are working, "Read at 14:05" when the reading is over ten minutes old, and
"The last read failed" when it did.

**M4. When.** Under 24 hours away: "at 04:36". Under seven days: "Monday
11:00". Later: "26 January".

**M5. Open Inference…** opens the window on Settings › Inference.

**M6. Pause factory** pauses at once, with no question: running work finishes
and nothing new starts, and the line then reads "Resume factory". It is absent
while the host is not connected or its health has not been read. A refusal is
shown as a disabled line under it, "Could not pause: <reason>" or "Could not
resume: <reason>", until the next pause or resume is tried.

**M7. The last line about Marshal** opens to what the menu shows today: the
full status line, *Stop Daemon*, *Update Marshal Daemon…* in an AppImage, *Open
Log…* and *Launch at Login*. Its own label is short: "Marshal is running",
"Marshal is stopped", "Marshal is not answering", "Marshal is not installed",
"Marshal is starting", "marshal was not found" or "Marshal: status
unavailable". *Start Daemon* and *Install Marshal Daemon…* are what a person
needs when nothing works, so they stay in the main menu, above *Open Studio*.

**M8. An app that connects elsewhere** shows the same menu without *Open
Fleet…* and without any daemon command. Its last line reads "Connected to
strix", "strix is unreachable", "2 hosts, 1 connected" or "No host added yet",
and opens to a line for each host and *Launch at Login*.

**M9. Several hosts.** M1 and M2 cover all of them, and a line in M1 ends with
the host in brackets. The providers are grouped under a disabled line with the
host's name. A host that is not connected has one line, "tower: unreachable",
and no providers. Pause is offered for each host: "Pause factory on strix".

**M10. Beside the icon.** Normally nothing. While a provider in use is at its
limit, a few words: "Ollama Cloud back Monday", "Claude back 04:36", or
"Claude full" when it did not say. With several, the first in menu order.

**M11. A click always lands.** The menu is rebuilt every five seconds. Today
each rebuild gives every item a new number, so a click in a menu that was open
across a rebuild is ignored, and on Linux the rebuild closes the open menu. An
item keeps its number across rebuilds, and an unchanged menu is not sent again.

**M12. A failed read never empties the menu.** If the app cannot build the new
lines, the last ones stay.

## Boundaries

The tray still opens no socket and reads no file. The app hands it lines
already worded, as it hands it each host's reach today. The words are built in
`lib/src/model/`, where they are plain unit tests. macOS and Linux get the same
menu; native menus draw words, not bars.

## Non-goals

- The Inference panel under the icon on a left click (Mac only, later).
- Answering, approving or merging from the menu.
- Notifications.
- New routes, or any change to the daemon or the wire contract.
