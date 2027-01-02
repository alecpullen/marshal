# Model groups, default roles and shared work

Status: agreed 2026-12-29. The screens get mockups of their own before they are planned.

One model can be sold by several providers. Today its name is written once for each provider in every pool, order,
project default and work item, so a change of model means a change in many places. The order is also strict: the
second provider gets work only when the first is full.

A person now names the model once, as a group, and chooses who builds and who reviews by default. The factory shares
the work between the group's providers, and always shows which provider and model a turn uses.

## 1. Model groups

- **G1. A group is one model at several providers.** It has a name and at most one model from each provider. A person
  decides what counts as the same model.
- **G2. Marshal suggests, and never chooses.** For the first model of a group it lists the likely matches of the other
  providers, best first, and says how each differs. Nothing is chosen for the person.
- **G3. A group remembers the build** each provider named when the model was added. When a provider moves its model
  to another build, the group says so. The model stays in the group.
- **G4. A pool names groups.** Each model of a group is a route of the pool. Adding a model to a group adds it to every
  pool that names the group. A pool may name several groups: later ones are the backup.

## 2. Default roles

- **G5. A host has a default builder and a default reviewer.** Each is a pool. A project may have its own.
- **G6. An item follows the default** unless a person chose a pool or a model for it. The item says so.
- **G7. A new default reaches approved items too,** from their next turn. A turn that runs keeps its model. This
  replaces R12 and R18 of priority routing for items that follow a default, and for items on a pool that changed.
- **G8. Each change is on the item's record** as a change of route, like one a person makes on the item. The approved
  plan is untouched.
- **G9. Only a person changes a default** or a group.
- **G10. An exact choice stays** until a person gives the role back to the default, on the item or for many at once.

## 3. Sharing the work

- **G11. The order between kinds of provider stays.** Normal and low work still takes a free full-speed lane of an
  unlimited provider first. Sharing decides only between metered providers of one group that stand next to each other
  in the order.
- **G12. The next turn goes to the provider with the largest part of today's share left,** whether or not the daily
  share is turned on for it.
- **G13. Running turns count,** because a provider's figure arrives late.
- **G14. A provider near the limit of another window,** such as five hours, comes after those that are not.
- **G15. An item stays with its provider,** to keep the provider's prompt cache. It moves when that provider has no
  room, or has at least 20 points less of today's share left than the best one.
- **G16. A provider with no figure** comes after those with one.
- **G17. The reason is recorded** with the route, in words, as before.
- **G18. A group can keep its order instead.** Sharing is on for a new group.

## 4. Not included

- Threads and conversations keep the model they started with.
- Models named for one small job: quick decisions, the look at pictures, backlog checks and the automated review.
- Hours at which a provider charges more. A share that runs down faster already moves work away.

## 5. Order of work

| Step | What | Needs |
|---|---|---|
| 1 | Groups, suggestions and default roles, on the daemon | |
| 2 | Sharing, on the daemon | 1 |
| 3 | The screens | 1, 2, daily share 2 |
