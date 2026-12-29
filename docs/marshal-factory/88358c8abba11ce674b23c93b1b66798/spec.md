# The factory's git commands do not trip each other

## What went wrong

On 29 December the factory was moving pull request #924 onto its need's new head. While it replayed the last of eight commits, another git command took the checkout's index lock, and the rebase stopped:

```
fatal: Unable to create '…/.git/index.lock': File exists.
```

The factory then ran `git rebase --abort` and ignored its result. The checkout was found still in the middle of the rebase, on no branch, with the eighth commit staged, so the abort had failed as well. The item stopped with "restack outcome or worker ownership unconfirmed", and *Check again* could not clear it, because the checkout was neither where it started nor where it was going. A person had to finish the abort by hand.

`git status` takes that lock whenever it can, to save what it learned. The factory reads the status of a checkout from several places, and none of them asks git not to.

## What changes

- **D1.** The daemon's git commands never take a lock that git calls optional. Commands that write still take the locks they need.
- **D2.** An abort that finds the index lock held tries again for a few seconds before it gives up.
- **D3.** An abort that still fails is logged with git's own words.

## What stays

- The factory never deletes a lock file: it may belong to a command that is still running.
- What a failed restack means for the item, and every message a person sees.
