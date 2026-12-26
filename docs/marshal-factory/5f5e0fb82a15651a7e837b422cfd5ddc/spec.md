# Factory merge clears the draft: a merge the person asks for is not refused as a draft

## Problem

On 2026-12-26 a work item on a Forgejo project had green checks and a finished review with one open
`should-fix` note, and had used all its rounds. Its actions offered *Merge and complete*, and the person chose
it. The batch was authorized, the merge was sent, and the forge answered
`405: Work in progress PRs cannot be merged`. The batch stopped and the item went on waiting, still offering
the same merge, which would have failed the same way every time.

The factory keeps its pull request a draft until `set_ready`, which runs only once a review is settled. A
merge from any earlier state meets a draft, and GitHub refuses those too. The way through was *Accept*, wait
for ready, then merge: nothing on screen says so.

## Design

- **D1.** A person's merge of the item's own delivery pull request takes it out of draft first, and then sends
  the merge. The person already chose to merge that exact head, so no second question is asked.
- **D2.** The draft is cleared only after today's guards have passed: the reviewed identity, the acceptance
  criteria, and the checks on the reviewed head. A refused guard leaves the draft alone.
- **D3.** After clearing it, the pull request is read again. It has to match the reviewed identity, be open and
  not be a draft. Otherwise the step fails with a sentence, and no merge is sent.
- **D4.** When the forge refuses the merge, a delivery pull request the journal still holds as a draft goes back
  to draft, because a later `set_ready` expects one. This also covers a restart between the two calls. It is
  best effort: a failure to restore is added to the reason and does not hide the refusal.
- **D5.** A linked pull request that is not the item's own is never taken out of draft. The step fails before
  anything is sent, with "pull request #N is still a draft; mark it ready on the forge, then merge again".

## Non-goals

Changing what *Accept* or `set_ready` do, writing the pull request description at merge, any wire or Studio
change, and restoring a draft after an uncertain merge: that merge may have landed.

## Acceptance

- *Merge and complete* on an item stopped with its rounds used, its checks green and its pull request a draft
  merges it with one press, on GitHub and on Forgejo.
- A refused merge leaves the pull request as the journal describes it.
- A person's own draft is not touched.
