# A project in the sidebar opens its page

**Key:** `studio-sidebar-project`

## Why

Pressing a project in the sidebar filters Now and Work to it. Its own page, with its board, backlog, settings and *Remove from Studio…*, is only in the row's hidden `⋯` menu. On a phone, the project list has no way to it at all. Work already has a project filter of its own.

## Decisions

- **SP1. A press opens the project's page.** This holds for every project row in the desktop sidebar. It never filters, and a second press changes nothing.
- **SP2. The row is filled only while that project's page is open.**
- **SP3. The row's menu keeps *Agent*.** *Project page* leaves it, because the row does that.
- **SP4. On a phone, a project's name in the Agents list opens its page.** Its chevron still folds it, its agents are still listed under it, and *New* still starts one.
- **SP5. Filtering stays on the pages.** Work's own *Project* filter is unchanged. Now still follows it, and still shows the filter in its header with a way to clear it.

This replaces the second sentence of S3 in `docs/studio-work-layout/feature-spec.md`.

## Not covered

The Agents column beside an agent on a wide window: a project's name there still opens its last agent. The project page itself.
