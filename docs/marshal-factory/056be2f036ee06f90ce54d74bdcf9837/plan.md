# Audit 4: the daemon says what changed

Factory: `key: audit-4`, `needs: []`, `notAlongside: []`.

Every state-changing route the daemon answers records its own words, and a
settings route also records which fields it changed, with the values of the
plain ones. A route added without words fails a test.

- **Design:** [audit-wording.md](../audit-wording.md), D7 and D8.
- **Authored against:** `main` at `e3d92d55d`.
- **Executed as:** one commit per task, `audit-4: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.

## Findings

1. **The recorder.** `web/bridge/audit_requests.go` holds the three edges
   (socket, web listener, `/mcp`) and `requestRecorder`, which writes one
   record per state-changing request after the status is known.
   `auditRecordsMethod` decides which methods are recorded. A handler adds
   what only it knows through `noteRequestDetail` (today a factory command's
   kind and the caller's request id). Two handlers call it.
2. **The record.** `contract.AuditRecord` in `web/bridge/contract/audit.go`:
   time, actor, surface, method, route template, ids, project, item, tool,
   client id, kind, status, reason and request id. It has no words of its own
   and no record of what changed.
3. **The Studio's words.** `auditWording` in
   `app/lib/src/model/audit_log_model.dart` maps about sixty route templates to
   a verb and, for the factory's command route, a verb per kind. A route it
   lacks reads "changed something". On strix on 16 December these routes read
   that way: `PUT /api/operator/destinations`, `PUT /api/factory/host-settings`,
   `PUT /api/projects/settings`, `POST /api/marshal/enroll`.
4. **Settings routes already read the old value.** The host-settings and
   project-settings PUTs take an `If-Match` etag, so their handlers hold both
   the stored and the requested settings when they write.
5. **The contract is generated into Dart.** A change to
   `web/bridge/contract` is regenerated with
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`,
   and that test fails on a change that is not regenerated.

## Decisions

1. **Two new optional fields on the record:**
   - a summary: the record's verb and what it acts on, as a fragment that
     follows the actor ("changed the factory's host settings");
   - the changes: a list of changed fields, each with the field's name and,
     only when the field is on the allowlist, its new value.

   Older records have neither, and readers must accept that.
2. **One table of fragments, beside the routes,** keyed by route template,
   with a fragment per factory command kind for the command route and one
   per state-changing MCP tool. The factory kinds reuse the words the
   Studio's table already has, so the screen does not change for them.
3. **The recorder fills the summary from the table** when it commits, so no
   handler has to remember it.
4. **Settings handlers pass the changed field names,** through the same
   kind of note `noteRequestDetail` is, after comparing stored with
   requested settings. A field whose value did not change is not listed.
5. **The allowlist** is a set of field names in `web/bridge`, scoped by
   route. It covers the factory's host settings (lanes, checkout grace, disk
   floor, provider limit percent) and a project's factory defaults (the
   implementer's and reviewer's model and thinking, max rounds, CI wait and
   poll). Anything not on it is named without a value.
6. **Values are written as plain text,** cut to one short line, like a
   refusal's reason is today.

## Non-goals

- Recording old values, request bodies, or any value not on the allowlist.
- Changing the Studio. Plan 5 reads the new fields.
- Coalescing repeated records.

## Tasks

1. **The record's new fields.** Add the summary and the changes to the
   contract and regenerate the Dart module. Record them in the store and
   return them from `GET /api/audit`. A record without them still reads.
2. **The fragments and their test.** Write the table and have the recorder
   use it. Add a test that registers the server, walks every pattern whose
   method is recorded, and every MCP tool that changes state, and fails
   naming each one without a fragment. A dry-run MCP call still records
   nothing.
3. **What changed.** Have the host-settings and project-settings handlers,
   the operator destinations handler, and any other settings PUT the walk in
   task 2 finds, note their changed field names. Add the allowlist and a test
   that no field whose name contains "secret", "token", "key", "password",
   "url" or "address" is on it.
4. **Prove it end to end.** A test that sends a host-settings PUT changing
   lanes and disk floor reads back one record whose summary names the host
   settings and whose changes carry both fields with their new values; a
   destinations PUT reads back the field names and no values.

## Verification

- `go test ./web/bridge/...` and the Dart contract currency test pass.
- `TestWebIsStdlibOnly` still passes.
- On a running daemon, change the factory's lanes from the socket and read
  `GET /api/audit?limit=1`: the record says what changed and to what.
