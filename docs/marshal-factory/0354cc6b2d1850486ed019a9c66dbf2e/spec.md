# One gallery picture for each section

**Factory key:** `gallery-section-pictures`

## Problem

The kit gallery is checked against two pictures of the whole page, one light and one dark, 2.7 MB each. Any change to any component changes both. Two pieces of work that touch different components therefore always conflict, and git cannot merge pictures. In the week to 28 December, 17 of the 46 times an item could not be moved onto newer work were these two files. They changed 47 times, which added about 250 MB to the repository.

A failure also says little: it reports that something on a very tall page differs.

## Behaviour

- **R1.** Each section of the gallery has its own picture for light and for dark, in `app/test/goldens/gallery/<section>_<light|dark>.png`. The section's name in lower case, with every run of other characters replaced by one hyphen, is the file name.
- **R2.** Changing one component changes only the pictures of the sections that draw it. Adding a section adds two files and changes none.
- **R3.** A failing check names every section that differs, not only the first.
- **R4.** The check fails when two sections would have the same file name, and when a picture belongs to no section. A renamed or removed section cannot leave its old picture behind.
- **R5.** The pictures of the open menu and the open sheet stay as they are. The two whole-page pictures are deleted.
- **R6.** The gallery looks the same on screen as before.

## Not in scope

- Rewriting the repository's history to remove the old pictures.
- Any change to a kit component, or to which computers compare the pictures.
