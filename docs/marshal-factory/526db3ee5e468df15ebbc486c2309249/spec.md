# The automated review reads the whole change

## What was found

The factory's 75 recorded automated reviews, up to 24 December 2026:

| Result | Runs | Why |
|---|---|---|
| Complete | 13 | |
| Part of the change | 29 | Every one ran out of its 4 million token budget. They had read 189 of 453 files. About nine tenths of those tokens were repeated text the provider had cached |
| Nothing | 13 | Another automated review was running. Only one runs at a time, and a second gives up at once |
| Nothing | 6 | The repair's starting point was no longer in the branch's history |
| Nothing | 3 | Took longer than its 15 minutes |
| Nothing | 4 | The tool failed, or the run was cancelled |
| Skipped | 6 | Four had nothing new to read |
| Failed | 1 | |

## Decisions

- **C1. A second review waits its turn,** up to 20 minutes, instead of giving up. The item says it is
  waiting. A pause or a stop ends the wait.
- **C2. A lost starting point is not the end.** When the last reviewed head is not in the branch's history,
  the item's whole own change is read, as in a first review.
- **C3. A larger budget is allowed:** up to 40 million tokens and 60 minutes. The defaults stay as
  they are; the person sets their profile.
- **C4. Files left unread are read next time.** A review that ran out of budget leaves its unread files on the
  record, and the item's next automated review takes its whole own change, not only the repair, so they
  are not lost.
- **C5. The reviewer knows what was not read.** Its prompt lists the files the automated review did not
  finish, so it can look at those first.
- **C6. The reason is said in words** on the item, for each of the results above.

## Not included

- Changing how the review tool counts cached text; it is a separate program.
- Running two automated reviews at once.
