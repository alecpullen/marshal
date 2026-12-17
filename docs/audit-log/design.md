# Who did what: the person behind the proxy, and an audit log

Status: draft, 2026-12-14. Builds on the one-daemon access model ([one-daemon](../one-daemon/design.md) D10, D13).

## Why

NearArc, the first beta, puts its development tools behind Authentik, and a few people will share one daemon through the browser Studio. Today the daemon knows only that a request came through the web listener. Every approval, merge, answer, discard and prompt reads the same whoever made it. The factory's journal records an MCP client's identity on what it does (`factoryPrincipal` in `web/bridge/factory_types.go`), but a Studio command carries none.

An audit log is useful on its own as well. One person running one daemon still wants to know what changed, when, and from where.

This is attribution, not access control. Accounts, roles and permissions stay out of scope, as the Studio programme says. Everyone the proxy lets in can still do everything.

## Decisions

**D1. The proxy says who the person is, in a header the operator names.** `[daemon] web_identity_header` names the request header that carries the signed-in person, for example `X-authentik-username`. `[daemon] web_identity_name_header` may name a second header with a display name or email. The web listener reads these, and only these, on each request (`Server.ServeHTTP`). The socket and `/mcp` ignore them: the socket's caller is the owner by the kernel's peer check, and an MCP client already has a principal of its own.

**D2. The header is trusted only where only the proxy can send it.** A header anyone can set is worth nothing. The daemon trusts the identity header only when:

- the web listener is a unix socket (`web_listen = "unix"` or an absolute path), so only processes the socket's mode and `web_group` admit can reach it; or
- the web listener is a loopback address and the request also carries `[daemon] web_proxy_secret` in a header the proxy is configured to add.

In any other case the daemon starts. It ignores the identity header, and the Studio's Access section says why. A request whose identity header is missing, where one is configured, is recorded as "unidentified" and is not refused: refusing is the proxy's job.

**D3. One actor, everywhere the daemon attributes.** Each state-changing request has an actor:

- `owner` for the socket;
- `person` with a name for the web listener when D2 holds;
- `unidentified` for the web listener otherwise;
- `client` with the MCP client's ID for `/mcp`;
- `agent` for a built-in session acting through its own tools.

The factory's principal carries it, so an item's history says "approved by alice". Session prompts, permission answers, project and host changes carry it too.

**D4. The audit log is an append-only file of what changed, not of what was said.** Each state-changing request writes one record: when, the actor, the surface (socket, web or MCP), the route by its template with the IDs it named, the outcome's status, and the reason for a refusal. Bodies are not recorded. A prompt, an answer, a plan or a secret stays where it already lives, such as the transcript or the factory journal, and the record points at the session or item instead. Reads are not recorded.

Records go to `<stateDir>/audit/YYYY-MM.jsonl`, one file a month. A file older than `[daemon] audit_retention_days` (default 90) is removed at start-up and once a day.

**D5. The log is read in the Studio and over the API, never edited.** `GET /api/audit` answers records newest first, filtered by time, actor, surface, project and item, and paged. Settings has an Audit section that lists them and opens the item, session or project a record names. No route changes or deletes a record. Retention is the only removal.

**D6. Standard library only.** All of this is in `web/bridge` and `web/bridge/contract`. Nothing imports `marshal/internal/…` (`TestWebIsStdlibOnly`).

## Plans

1. [The person behind the proxy](plans/2026-12-14-01-proxy-identity-plan.md)
2. [The audit log](plans/2026-12-14-02-audit-log-plan.md), after plan 1
3. [The audit log in the Studio](plans/2026-12-14-03-audit-log-screen-plan.md), after plan 2
