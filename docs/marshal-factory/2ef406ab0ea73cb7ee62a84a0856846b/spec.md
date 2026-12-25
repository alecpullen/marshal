# Studio: five small fixes

Five things noticed while using the Studio. Each is small and none changes how
the factory works.

## S1. Titles inside a sentence keep their capitals

A row that waits for another item lower-cases the first letter of its title:
"Waits for claude's plan usage". The title is now written as it is, in quotes:
"Waits for “Claude's plan usage”". A row with several needs names the one the
daemon says it waits for, not always the first on its list.

## S2. A plan reads as paragraphs

A plan written with lines wrapped at 80 characters keeps those breaks on screen,
in the middle of sentences. In a document, a single line break inside a
paragraph is a space, which is what Markdown means by it. An agent's reply in a
conversation is not a document and is drawn as before.

## S3. What changed is drawn as Markdown

The worker's summary on an item's Overview, and the steps left for a person,
show raw backticks. *What changed* is drawn as prose, with code as code. The
left-for-a-person rows are single lines, so their backticks are taken out.

## S4. A drop from the backlog picker can be undone

*Drop* in a new thread's backlog picker acts at once, and the only way back is
the project's Backlog tab. The line that says what was dropped gains an *Undo*
until the next drop, the next choice, or the picker closes. Undo reopens the
notes; it does not choose them again. A note that cannot be reopened is named
with the reason, as a failed drop is.

## S5. The credential menus tick the one in use

The two menus that choose a credential do not show which is in use. They use the
menu's own `selected`.

## Not in scope

- Any change to the daemon.
- New kit components.
