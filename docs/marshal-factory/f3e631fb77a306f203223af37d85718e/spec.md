# Undo keeps working while many agents run

## Why

"Rollback snapshot unavailable" is common in the transcripts of factory workers. On 24 December, 44 of 46 worker
checkouts had it, 419 times in all, and an edit made in that state cannot be undone. The disk was not full. All 419 came
from time limits: 100 snapshots took too long, 117 waited too long for the store, and 202 were skipped in the five
minutes that follow either one.

One lock covers the snapshot store of every project on the machine, and a snapshot holds it from start to finish. So one
slow snapshot fails its own and makes the others wait past their five seconds. Measured on a copy of the real store
(9.7 GB, 585,000 files, about 350 workspaces) with a new checkout of 6,666 files:

| What | Time |
|---|---|
| A repeat snapshot, everything already known | 0.4 s |
| Counting the size of the whole store, which every new process does | 2 s |
| A first snapshot on a quiet disk | 2.5 to 4.6 s |
| A first snapshot while other work writes to the disk | 13 to 35 s |

Four causes:

1. A first snapshot asks the disk to finish all its writing after every 64 files, about 100 times. Each request also waits
   for whatever other programs are writing. In a sampled 18 second snapshot, 79% of the time was this wait.
2. Each new process counts every file of the whole store, because the sizes it learns are kept only in memory.
3. A snapshot ignores the person's `global_max_bytes`. Only the clean-up sweep reads it. This machine allows 24 GB, but
   snapshots use the built-in 10 GB, and the store is at 9.7 GB. A new checkout therefore starts deleting old history to
   make room, and counts the whole store again for each deletion.
4. Waiting too long for the lock counts as a failed snapshot, so a workspace with nothing wrong loses undo for five
   minutes.

## Decisions

- **U1.** A snapshot obeys the same limits as the clean-up sweep, the person's `global_max_bytes` included.
- **U2.** A first snapshot asks the disk to finish after every 512 files or 64 MB. One that is cut short still keeps
  every group it finished.
- **U3.** The measured size of each workspace's store is shared between processes through a file beside the store. It is
  used only while that workspace's store is unchanged, and for at most an hour. A missing or damaged file means counting
  again, never an error.
- **U4.** Making room for a snapshot uses the shared sizes too, and counts again only what changed.
- **U5.** A snapshot that only waited too long for the lock is tried again after 15 seconds. Every other failure keeps the
  five-minute pause.
- **U6.** What makes a snapshot safe does not change: Git checks every object, the reference is written last, and nothing
  is reported saved before the disk confirms it.

## Not included

- A lock for each workspace. The limits cover the whole machine, so it needs a design of its own. Look at it again if the
  warnings remain after this change.
- Sharing files between the checkouts of one project. Factory workers use full clones, so 9.3 GB of the 9.7 GB is mostly
  the same files again.
- The wording of the warning.

## How to tell it worked

Count the warnings in worker transcripts for a day after the release and compare them with the 419 above.
