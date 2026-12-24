# Pictures go in with a plan and come back with the work

## Why

An approved mockup never reaches the factory: a plan is text, so the builder and the reviewer compare
the screen with a description of the picture. And a person who wants to judge the result has to wait
for someone to render it.

## Decisions

- **P1. A draft carries pictures.** Up to six PNG or JPEG files of at most 2 MiB each, each with a name and a
  one-line description, given when the draft is made or changed. They are part of what is approved: a
  changed picture is a changed draft.
- **P2. Both workers open them.** The seed writes them beside the plan in the item's folder on the
  branch, and each prompt lists their paths and descriptions. The reviewer compares the rendered
  screen with them.
- **P3. The implementer renders before and after.** One command renders the screens it touched on the
  item's base and on its own head.
- **P4. The daemon keeps them for each round,** at most 40 pictures and 20 MiB for each item. A later
  round replaces an earlier one's. They go when the item's stored evidence goes.
- **P5. The work item shows them.** *Changes* has a Pictures part: the approved picture where there is
  one, then before and after side by side, or one above the other on a phone. A new screen has no
  before. An item with none shows nothing.
- **P6. A missing picture never stops an item.** A capture that fails is said in the report.

## Not included

- Comparing pictures automatically.
- Pictures from a worker on another host, or in threads' documents.
- Putting them in the pull request.
