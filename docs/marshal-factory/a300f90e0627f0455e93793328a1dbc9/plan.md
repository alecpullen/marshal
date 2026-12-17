# Audit 5: the Studio reads the daemon's words

Factory: `key: audit-5`, `needs: [audit-4]`, `notAlongside: []`.

The Audit section words each record with the summary the daemon wrote, and
its detail shows what changed. The Studio's own table stays only for records
written before the daemon wrote words.

- **Design:** [audit-wording.md](../audit-wording.md), D7 and D8.
- **Authored against:** `main` at `e3d92d55d`, before plan 4.
- **Executed as:** one commit per task, `audit-5: task N — <title>`.

Read `docs/studio-flutter/design-system.md` before changing anything under
`app/lib/src/ui/`; it is normative there. Re-read every anchor below on
`main` before starting: line numbers move.

## Findings

1. **The model.** `AuditLogModel` in `app/lib/src/model/audit_log_model.dart`
   turns each `AuditRecord` into an `AuditRow`: who (`auditActorWords`), what
   (the verb from `auditWording`, or `_fallbackVerb`'s "changed something",
   plus the item, session or project the record names), detail (the route
   template), when, surface, refusal and reason.
2. **The screen.** `app/lib/src/ui/settings/audit_section.dart` lists the rows
   with filter chips (person, surface, project, item) and opens a record in a
   sheet showing Who, What, When, Where and Route, with the note that the log
   records what changed, never what was said.
3. **Plan 4** adds two optional fields to the record: the daemon's summary
   and the list of changed fields, each with a value only where the daemon's
   allowlist permits one. Plan 4 regenerated the Dart contract.
4. **The item filter.** On 16 December a screenshot of the section filtered
   to one item showed rows for unrelated routes. The daemon filters
   correctly: `GET /api/audit?item=<id>` answered only that item's records.
   Whether the screen showed a list it had not yet reloaded is not known.

## Decisions

1. **The daemon's summary wins.** A row's what is the record's summary, then
   the name of the thing it acts on, as today. The table is used only when
   the record has no summary, and its fallback stays for a route neither
   knows.
2. **The detail shows what changed.** A record with changes gets a "What
   changed" block in its sheet: one line per field, "lanes → 16" where a
   value was recorded and the field's name alone where it was not. A row in
   the list adds a short form of the same under its route, cut to one line.
3. **No new component.** Build both from the kit. If the kit lacks a piece,
   extend the design system first, as its §10 says.
4. **The item filter shows only that item's records,** including while a
   reload is in flight: a filtered list never shows rows from before the
   filter changed.

## Non-goals

- Removing the wording table: it words older records.
- Any daemon change.

## Tasks

1. **Words from the record.** Use the summary when present, keep the table as
   the fallback, and cover both in the model's tests with fixture records
   with and without a summary.
2. **What changed.** Add the block to the record's sheet and the short form
   to the row, with fixture data for a record with values, one with names
   only, and one with no changes. Register any new state in
   `app/test/support/screens.dart`.
3. **The item filter.** Write a test that changes the item filter while a
   load is pending and asserts the list never shows the earlier rows. Fix
   what it finds; if it finds nothing, keep the test.

## Verification

- `cd app && flutter analyze && flutter test`, including the design-rule,
  tooltip, state, overflow and gallery tests. Regenerate goldens on Linux
  only if the gallery changes.
- On strix, the host-settings record from plan 4's verification reads, for
  example, "the owner changed the factory's host settings", and its sheet
  lists the changed fields.
