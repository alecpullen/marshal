# Audit 3: the audit log in the Studio

**Goal**: Settings has an Audit section that lists what changed on this host, newest first, and filters by person, surface, project and item. Each record opens the item, session or project it names. An item's page links to the audit records about it.

**Base**: `6a4ae292f`, after [plan 2](2026-12-14-02-audit-log-plan.md). **Design**: [Who did what](../design.md), D5.

**Scope and assumptions**: a new Settings section under `app/lib/src/ui/settings/`, its model in `app/lib/src/model/`, the client call in `app/lib/src/client/bridge_client.dart`, the item page's links, the screen registry and goldens. The daemon does not change.

## Task 1: the model and the client

**Files**: `bridge_client.dart`, a new model, and tests under `app/test/model/`.

- [ ] Write the failing tests first: the first page loads; the next page appends; a filter change reloads from the start; and an old daemon without the route reads as "this host keeps no audit log yet" rather than an error.
- [ ] Word each record in plain language from its route and kind, for example "alice approved Factory reliability 2" or "the owner added host neararc". Keep the route template in the record's detail. Put the wording in one table in the model, so a new route gets one entry rather than scattered strings.
- [ ] Name an item, session or project by its title when the Studio has it loaded, and by its short ID when it does not.

## Task 2: the section

**Files**: the new section, the Settings place's section list, the kit if something is missing, the screen registry, and goldens.

- [ ] Read `docs/studio-flutter/design-system.md` first. Use `ThreadRow`-style rows and `StateMessage` for the empty, loading, stale, error and unavailable states. Extend the kit as §10 says if a piece is missing, and add no one-off widget.
- [ ] Filters for person, surface, project and item. The person list comes from the records themselves, not from an account list, which does not exist.
- [ ] A record opens what it names in one tap. A refused request shows its reason.
- [ ] Register fixtures for a list with records from every surface, a filtered list, a refused change, the empty state, and a host with no audit log.

## Task 3: from an item to its records

**Files**: the item page's actions and the factory section's links.

- [ ] An item's page links to "changes to this item", which opens the Audit section filtered to that item.

## Verify

- Run `flutter analyze` and `flutter test` in `app/`.
- Render the new fixtures with `scripts/ui-shots.sh` and include the shots in the pull request.
- Commit each task separately.
