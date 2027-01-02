# No number until it is known

**Key:** `studio-loading-numbers`

## Why

On a phone, *Connections* said "5 connections need you" and "No credential — cannot push" on every repository. One connection had a problem. The page had drawn its repositories before their credentials arrived, because a usage reading landed in the middle of the load. A project's *Backlog* tab says 0 until it is opened, then 4094.

## Decisions

- **LN1. A page is drawn from a whole read.** *Connections* shows its loading rows until every part has arrived. During a later refresh it keeps showing the last whole answer.
- **LN2. A failed refresh changes nothing on the page,** apart from saying that it failed.
- **LN3. An unknown count is not zero.** A tab whose list has not been read shows its name with no number. A list that was read and is empty shows 0.

## Not covered

Loading the backlog before its tab is opened; the other settings pages, which have nothing that redraws them during a load.
