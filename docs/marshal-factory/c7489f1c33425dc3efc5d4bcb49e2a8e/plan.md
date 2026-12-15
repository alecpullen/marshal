# Audit 1: the person behind the proxy

**Goal**: when the operator's proxy names the signed-in person in a header, and only the proxy can reach the web listener, the daemon attributes what that person does to them. A factory item's history then says who approved, answered, merged or discarded it, and the Studio shows who you are signed in as.

**Base**: `6a4ae292f`. **Design**: [Who did what](../design.md), D1, D2, D3 and D6.

**Scope and assumptions**: config (`internal/app/config/types.go`, `file_types.go`, `merge.go`, `save.go`) and how `cmd/webbridge` passes the settings to the bridge; the web listener's entry (`Server.ServeHTTP` in `web/bridge/http.go`); the factory principal (`web/bridge/factory_types.go`) and the HTTP command routes (`web/bridge/factory_http.go`); the contract; and the Studio's Access section and item history. The socket and `/mcp` keep the identities they have.

## Task 1: settings and the trust rule

**Files**: the config files above, the daemon unit's flags where `web_url` is passed today, `cmd/webbridge`, a new `web/bridge/webidentity.go`, and tests.

- [ ] Add `[daemon] web_identity_header`, `web_identity_name_header` and `web_proxy_secret`, following how `web_url` is read, merged and saved. The secret is a credential: keep it with the daemon's other secrets if a store is available to config, and never return it on a route.
- [ ] Write the failing tests for the trust rule first, as a table:
  - a unix socket listener trusts the header;
  - a loopback listener with no secret configured does not;
  - a loopback listener with the secret trusts the header only on a request that carries the secret;
  - a missing identity header is "unidentified";
  - the socket and `/mcp` never read the header.
- [ ] Read the identity once in `ServeHTTP`, after the web guard, and put the actor on the request's context. Strip the identity and secret headers from what later code sees, so nothing downstream reads them a second time.
- [ ] Report the trust state on the daemon's own document: whether identity is configured, whether it is trusted, and why not. Report no names.

## Task 2: the actor on every attributed action

**Files**: `web/bridge/factory_types.go`, `factory_http.go`, the session and permission routes that already record who answered, `web/bridge/contract/`, and tests.

- [ ] Add an actor (kind and name) to the principal and to the provenance a journal entry carries. A Studio command gets a principal from the request's actor, where today it has none. Keep the journal's request-identity rules as they are (`CreateDraftAuthorized` explains them).
- [ ] Find every place the bridge records who did something, such as factory commands, permission and consent answers, session steering and cancellation, and discard, and give each the actor. Where a record has no attribution today, add it rather than leaving it out.
- [ ] Regenerate the Dart contract, `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.

## Task 3: the Studio says who

**Files**: `app/lib/src/ui/settings/access_section.dart`, the item timeline's event rows, their models, the screen registry, and goldens.

- [ ] Read `docs/studio-flutter/design-system.md` first and build from the kit.
- [ ] Access shows "signed in as …" when identity is trusted, "the proxy does not say who you are" when it is not configured, and the reason when it is configured but not trusted.
- [ ] An item's timeline names the person on each event that has one ("approved by alice"). An event with no person reads as it does today.
- [ ] Register fixtures for the three Access states and a timeline with named events.

## Verify

- Run `go test ./web/bridge/... ./internal/app/config/...`, `go vet`, and the contract currency test.
- Run `flutter analyze` and `flutter test` in `app/`.
- Run the daemon locally with `web_listen = "unix"` behind a small reverse proxy that sets `X-authentik-username`, approve a draft from the Studio, and show the named event in the pull request.
- Commit each task separately.
