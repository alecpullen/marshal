# Factory health that can be read

Work shows the factory's troubles in a block called "Factory health", one settings-style row for each. The list column is
304 pixels wide, so the row's name takes half of it and the sentence is cut after four or five words: on 26 December 2026 a
person saw "The forge asked the fac…" and "paused", and not the part that mattered, which was that it ended a minute later.
The host's early warnings are chips beside the status word and are cut the same way.

The picture `mockups/health.png` shows today's block and the three kinds of message below. The design was agreed on
26 December 2026; since then a restart button became the command to run, and a button to list unreadable items was dropped.

## Decisions

**H1. Nothing is cut.** Every word of a health message is on the screen, at every width and text size. It wraps.

**H2. What clears by itself is not a warning.** A pause with a known end is said on the status line, after "Running":
"Checks resume at 02:51", "Ollama Cloud takes more work at 03:20". It wraps to a second line where it has to. It is `muted`,
never amber.

**H3. Trouble is a card.** A title that says what happened, then one or two sentences that say what it means. Amber when
work is slower or something is failing, red when work has stopped, plain for a restart on its way.

**H4. The worst first, two at a time.** Red cards come first, then amber, then plain. With more than two, two are drawn and
"Show 1 more" opens the rest; "Show fewer" closes them.

**H5. A card has a button only for something the person can do there.** A stopped or stuck factory shows the command that
restarts it, with *Copy command*. A restart on its way keeps *Pause running work now* and gains *See the update*.

**H6. The early warnings are cards too**, in the same block, and there are no chips on the status line. Their words are
sentences: "Temporary storage is 91% full".

**H7. Plain words.** No "forge", "scheduler", "pass" or "daemon". Where the Studio shows more than one host, the title ends
"on <host>".

**H8. A stopped factory says "Stopped"**, in red, on the status line. Today it says "Paused", which is what a person's own
pause is called.

**H9. A paused provider is said once.** The line above the list already names it, says until when and links to *Inference*.
The health block no longer repeats it.

## Not in this change

Restarting Marshal from the Studio: the Studio has no route for it. Naming the items that can't be read: the health answer
carries only their number.
