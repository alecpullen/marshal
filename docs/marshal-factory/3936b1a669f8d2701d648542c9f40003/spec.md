# Remove a project from the Studio

Approved mockups: `docs/remove-project/mockups/index.html` (29 December).

## Why

A Studio a team shares lists every project its daemon has ever run. The person who owns it wants personal projects gone before a teammate joins, without deleting any files. The daemon has `DELETE /api/projects`, but the Studio never used it, and it does too little:

- finished work items and threads stay on every page, and a recently finished item keeps the project's row in the sidebar;
- running `marshal` in the folder lists the project again;
- the project's id is dropped, so adding it back gives a new one and its threads no longer belong to it.

## Decisions

- **R1. Removing hides, and deletes nothing.** The folder, its branches, its pull requests, the factory's records, its threads and its agents' history all stay on the computer.
- **R2. It is for everyone** who uses that daemon's Studio.
- **R3. Unfinished work blocks it.** While any work item is not closed or discarded, drafts included, the project is not removed, and the answer names those items.
- **R4. A project that is not listed is not shown.** Its finished work items, its threads and its agents leave every list. A thread belongs to it when every project the thread names is unlisted. This is a rule about what is listed now, so it also covers projects removed before this work.
- **R5. A link still opens.** An item or thread opened by its own address is served as before.
- **R6. It stays removed.** Running `marshal` in the folder, or attaching to it, works in the terminal and does not list the project again. Only adding it does.
- **R7. Adding it back restores it**: the same id, its settings, its finished work and its threads. *Add a project* lists the removed ones.
- **R8. Access ends for good.** What outside apps and Marshal were allowed to do in the project is revoked, and is not restored.
- **R9. The repository connection stays unless asked.** A choice in the confirmation, off by default, also removes the repository and deletes its saved token. It covers only a repository no other listed project uses.
- **R10. A finished thread can be deleted.** `DELETE /api/threads/{id}` refuses a thread that submitted work. It is allowed once every item it submitted is closed or discarded.

## Not covered

Deleting a project's files; removing a project for one person only; removing a project on several hosts at once; the audit log, which keeps its record.
