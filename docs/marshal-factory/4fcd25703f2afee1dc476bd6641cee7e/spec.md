# Merging a work item works on every forge

## The problem

A person pressed "Merge and complete" on a finished item whose pull request is on
Forgejo, and nothing happened. The button looks for a node id, which only GitHub
gives a pull request. Forgejo and Gitea give a numeric id, which the factory already
records as the forge id and merges by. The Studio never looks at it, so it decided
the item had nothing to merge and sent nothing.

Three places in the bridge make the same mistake: the list of actions an item
offers, a merge chosen from a card in a Marshal thread, and the `factory_merge` tool
an outside agent uses.

## What changes

**R1. The button works.** "Merge and complete" is offered, and merges, for a reviewed
pull request on GitHub, Forgejo and Gitea.

**R2. The item offers it.** An item ready to merge lists its merge actions on every
forge.

**R3. A thread's merge card works.** Choosing merge on a card in a thread merges a
pull request on any of those forges.

**R4. An outside agent can merge.** `factory_merge` takes a pull request's forge id. A
caller that sends only a node id is still served.

## What stays the same

- What is checked before a merge: the number, the reviewed head, the base, the order
  of stacked work and what happens to a run still working.
- A pull request with neither id is not offered for merge, and the button says why.
- GitHub merges carry the node id as before.

## Not included

- Merging from the pull requests page, which points to the work item instead.
