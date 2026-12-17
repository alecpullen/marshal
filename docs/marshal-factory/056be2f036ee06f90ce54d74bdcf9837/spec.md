# Who did what: an audit record says what it changed

Design, 17 December 2026. Follows the who-did-what design (D1–D6), whose
spec is kept with its factory item in
`docs/marshal-factory/2f6e2b92391a8f50dffce4b735cac146/spec.md`.
Audit 1–3 (#473, #494, #499) are on `main`. This document is
`docs/who-did-what/audit-wording.md`.

## Why

The first night of the audit log on strix showed three gaps. A record opened in
the Studio's Audit section read, in full:

> **someone unidentified changed something** — Web · `PUT /api/operator/destinations`

1. **"changed something".** The Studio words a record from a table of route
   templates (`auditWording`, `app/lib/src/model/audit_log_model.dart`). It
   names about sixty routes, most of them the factory's. A route it does not
   name falls back to "changed something". On 16 December that was every
   settings change made: `PUT /api/operator/destinations`,
   `PUT /api/factory/host-settings`, `PUT /api/projects/settings` and
   `POST /api/marshal/enroll`. Nothing checks the table against the routes the
   daemon serves, so each new route lands the same way.
2. **Nothing says what changed.** D4 records the route, its ids, the actor and
   the outcome, and never the body. For a factory command the handler passes
   on the command's kind, so "retried Native apps 3" reads well. For a
   settings route there is nothing more to say than its name: raising the
   factory's lanes from 12 to 16 and lowering the disk floor read the same.
3. **"someone unidentified".** strix publishes its web listener with
   `tailscale serve` on a loopback address. D2 trusts an identity header on
   loopback only with the operator's proxy secret, which `tailscale serve`
   cannot add, so every change made in the Studio is unidentified, although
   Tailscale knows exactly who made it.

## Decisions

### D7. The daemon writes the record's words

- Each state-changing route has one sentence fragment, written by the daemon
  when it records the request: its verb and what it acts on, such as
  "changed the factory's host settings" or "enrolled a Marshal client". A
  factory command's fragment comes from its kind, as the Studio's table does
  today.
- The fragment travels on the record as a new optional field. The contract
  and the generated Dart module carry it.
- The fragments live beside the routes in `web/bridge`, in one table.
- **A test fails when a state-changing route has no fragment.** It walks
  every pattern the server registers with a method that records (D4) and
  every MCP tool that changes state.

### D8. A settings change names its fields, and the values that are safe

D4's rule stands: bodies are not recorded. A settings route may add one
thing to its record: which fields it changed.

- The handler, which has already decoded the body and read the old settings,
  passes the names of the fields whose value differs.
- **A value is recorded only for a field on an explicit allowlist** of plain
  settings: counts, durations, percentages, booleans, and model references.
  Lanes, checkout grace, disk floor, provider limit, and a project's factory
  model routes are on it.
- Every other field is named without its value. A secret, a token, a URL
  that may embed credentials, a destination's address, a prompt, a plan and
  free text are never on the allowlist.
- The allowlist is code in `web/bridge`, beside the fragments, and its test
  asserts that no field whose name suggests a secret is on it.

### D9. The person behind `tailscale serve` is named

(Plan 6.)

## Non-goals

- Recording request bodies, old values, or any value not on D8's allowlist.
- Coalescing repeated records.
- A second audit store, or editing records.
