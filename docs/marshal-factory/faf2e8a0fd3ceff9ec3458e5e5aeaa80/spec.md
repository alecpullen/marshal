# One failed read does not take back a ready pull request

## What is wrong

On 27 December a ready item (#882) went back to draft and asked the person a question, though nothing about it had changed. One
`git ls-remote` had failed. The next one, seconds later, answered with the same commit.

The factory already waits out a network fault for ten minutes. It did not see one here. `runCtx` drops what git printed, so the
failure read only `git ls-remote …: exit status 128`, and a failure the factory cannot sort counts as one that waiting cannot cure.
On a ready item that means: back to draft, then *The pull request's readiness was revoked.*

An item that has not started already waits out a failure it cannot sort. A ready item does not.

## Decisions

- **R1. A failed read of the remote says why.** The error of an observation's `git ls-remote` ends with what git printed, cut to 400
  bytes, with any name or password in an address removed. The existing rules then sort it: an unknown host or a dropped connection is
  waited out, and a refused sign-in is not.
- **R2. A ready item waits out a failure the factory cannot sort,** as an item that has not started does. It stays ready and keeps its
  pull request ready. After ten minutes of failures back to back it asks `ci_unavailable`, which clears itself when a read succeeds.
- **R3. A refusal by the forge's own API is still acted on at once:** 401, 403 (unless it is a rate limit) and 404.
- **R4. Evidence that was read and has changed is still acted on at once:** another head, a closed pull request, failed checks.

## Not in this work

- The other uses of git: a clone, a fetch, a push, and `factoryGit.remoteHead`.
- The ten-minute window and the waits between attempts.
- What *Check again* does on the readiness question.
