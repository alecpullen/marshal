# A backlog a person can use

## Why

The main project's backlog holds 2,561 open entries. The factory filed all of them from review findings: 2,544 are
nits and 17 are should-fix. No person or agent wrote any. Nothing ever closes one: none has been started or dropped.
2,280 of them are about a file that has changed on main since the note was filed, about 40 repeat another's title,
and 175 are near copies about the same file. The New thread screen offers all of them as one menu.

This changes what `docs/factory-backlog/design.md` decided. Filing findings so that they are not lost was right.
Putting them in the list a person plans from, with nothing that ends them, was not.

## Decisions

### Two lists

- **B1.** The backlog is what a person, a thread or another agent wrote. A finding the factory filed is a *review
  note* and has a list of its own. Both stay in one store. The entry's source tells them apart, so nothing is
  migrated or lost. A finding a person sent with "Add to backlog" is theirs, and stays in the backlog.
- **B2.** Counts, the New thread screen and an agent's backlog list mean the backlog. Review notes are asked for by
  name.
- **B3.** Review notes are served in groups by area of the code, with a count for each, and in pages. They can be
  searched, and the should-fix ones can be listed alone.
- **B4.** Closing a note keeps it, with a reason in words. Anyone who can edit the backlog can reopen it.
- **B5.** A finding that says what an open note already says about the same file is not filed again. Neither is one
  that matches a note closed as not worth doing.

### The check

- **B6.** A background job compares each review note with today's code and gives one answer: fixed, out of date, a
  duplicate, not worth doing, still true, or unsure. Each answer has a one-sentence reason and the commit it read.
- **B7.** It follows the background lanes rules (`docs/background-lanes/feature-spec.md` D6 to D13): off until a
  person turns it on, only on a provider marked unlimited, only while a lane is free, one call at a time, and it
  stops at once when a build needs the lane. It has a daily limit. It only reads.
- **B8.** It is given the notes about one file with the parts of that file they concern. It has no tools. "Fixed" and
  "out of date" must quote a line of today's code. When the quote is not in the file, the answer becomes unsure.
- **B9.** At first it only suggests. A person looks through the suggestions and closes them in one go. With a second
  switch it closes notes itself, except should-fix notes, which always wait for a person.
- **B10.** When a person turns down more than a quarter of its last 20 judged answers, it goes back to suggesting
  only, and says so.
- **B11.** A "still true" note is checked again when its file has changed and 14 days have passed.

### What happens to what is left

- **B12.** Notes that are still true are offered by area as one tidy-up. Choosing one starts a thread with those
  notes, and the thread writes the plan the person approves. The job writes no drafts.
- **B13.** Marshal is told only the result of a day: how many were closed, and which areas have a tidy-up ready. The
  notes themselves never enter its conversation.

## Build order

1. **Review notes apart from the backlog** (B1 to B5). Useful alone: the New thread menu holds real entries only.
2. **The check** (B6 to B11), after 1.
3. **The Studio's screens** (B3, B9, B12, B13), from the pictures the person chooses, outside the factory.

## Not included

Finding new problems, changing code, and closing anything in the backlog itself.

## Acceptance

- New thread offers no review notes among the backlog's entries.
- An agent's backlog list holds written entries, and holds review notes only when it asks for them.
- With the check off, no model is called. A model whose provider is not marked unlimited is refused.
- A person can sample the suggestions before anything closes, and can reopen everything that closed.
