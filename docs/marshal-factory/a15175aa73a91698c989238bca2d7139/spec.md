# Merge a stack with one press

Status: approved 2026-12-29. The screens follow their mockups in `mockups/`.

A work item can be built on another that has not merged. Its pull request merges into the other one's branch,
so it has to wait for that merge. A person who has two finished items presses *Merge and complete*, waits for
Marshal to move and rebase the second, and presses again. Only the presses need a person.

## 1. The press

- **M1. One press for a stack.** It covers an item and every unmerged item it builds on, in the order they have
  to merge. From an item at the bottom, it covers the ready items that build on it.
- **M2. Every item it covers is ready.** An item that is not is named, with what it waits for, and the press is
  not offered over it.
- **M3. One confirmation** lists the pull requests in order, with each one's review and checks. An item can be
  left off when no other item in the list needs it. The merge style is chosen once.
- **M4. It is a person's press.** No agent, thread or Factory watch can start one.

## 2. What the press allows

- **M5. The work as it was reviewed.** Marshal merges the first item, moves the next onto the target branch,
  rebases it, waits for its checks and merges it.
- **M6. A rebase that changes nothing in the work keeps the press.** A rebase that conflicts, or changes the
  work, ends it. So does a failed check, a question, a hold, a new plan, and any command that changes an item.
- **M7. Ending it undoes nothing.** What merged stays merged. The rest are ordinary items again, and each says
  why the stack stopped.
- **M8. Each merge happens once,** also when Marshal restarts in the middle.

## 3. While it runs

- **M9. Every item says where the stack stands:** how many have merged and what the next one waits for.
- **M10. *Stop after this one*** ends it for every item whose merge has not been sent.

## 4. Where it is offered

- **M11. On an item that builds on others,** *Merge stack* takes the place of the merge that cannot be pressed.
- **M12. On the item at the bottom,** *Merge and complete* stays first, with *Merge stack* beside it.
- **M13. In the Work list,** ready items that build on each other stand together, with one *Merge stack*.

## 5. Not included

- Items of different projects, and pull requests that are not a work item's own.
- A press by an agent.
- Merging a stack while part of it is still being built.

## 6. Order of work

| Step | What | Needs |
|---|---|---|
| 1 | The press and its progress, on the daemon | |
| 2 | The screens | 1, and approved mockups |
