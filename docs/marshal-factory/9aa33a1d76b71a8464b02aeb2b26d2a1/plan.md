# Audit 6: the person behind tailscale serve

Factory: `key: audit-6`, `needs: []`, `notAlongside: []`.

A Studio published with `tailscale serve` records which tailnet user made
each change. Where that cannot be done safely, the Studio's Access section
says so and why, instead of every change reading "someone unidentified".

- **Design:** [audit-wording.md](../audit-wording.md), D9, and the
  who-did-what spec's D1 and D2.
- **Authored against:** `main` at `e3d92d55d`.
- **Executed as:** one commit per task, `audit-6: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.

## Findings

1. **How strix publishes the Studio.** `tailscale serve` publishes
   `https://<host>.ts.net:8443` (tailnet only) and proxies it to the daemon's
   web listener on `127.0.0.1:7700`. The daemon's unit sets no identity
   header.
2. **What Tailscale sends.** For a request from a tailnet user,
   `tailscale serve` adds `Tailscale-User-Login` and `Tailscale-User-Name`
   (and `Tailscale-User-Profile-Pic`). It does not add a header the operator
   chooses, so it cannot send `[daemon] web_proxy_secret`.
3. **What the daemon trusts.** `web/bridge/webidentity.go`: an identity
   header is believed on a unix web listener, which the socket's mode and
   peer check admit, or on a loopback listener whose proxy also sends the
   operator's secret. Elsewhere it is ignored and Access says why. The
   flags are `--web-identity-header`, `--web-identity-name-header` and
   `--web-proxy-secret-file` (`[daemon] web_identity_header`,
   `web_identity_name_header`, `web_proxy_secret`).
4. **Tagged devices.** A request from a tagged device carries no user
   headers, so it stays unidentified; that is correct, not a failure.

## Decisions

1. **Find out before building.** Establish, on Linux and macOS, whether
   `tailscale serve` can proxy to a unix socket (`unix:` targets), which user
   the connecting process runs as (`tailscaled` is usually root on Linux and
   the app's user on macOS), and whether the web listener's peer check and
   socket mode admit it without admitting other local users.
2. **If it can,** the supported setup is: a unix web listener,
   `tailscale serve` pointed at it, and `web_identity_header =
   Tailscale-User-Login` with `web_identity_name_header =
   Tailscale-User-Name`. Document it beside the existing proxy setups, and
   have Access suggest it when it sees a `Tailscale-User-Login` header on a
   loopback listener it cannot trust.
3. **If it cannot,** D2 stands. Access's message for this case names
   `tailscale serve` and says why its header is not believed on loopback.
   Record the finding in the design document.
4. **No weaker trust rule.** A header on a loopback listener without the
   operator's secret is never believed, whatever its name.

## Non-goals

- Changing strix's own setup. The operator does that after this lands.
- Tailscale's identity API (`whois` over the local API). It is a separate
  design: it would make the daemon depend on reaching `tailscaled`.

## Tasks

1. **Find out.** Try `tailscale serve` to a unix socket on Linux and macOS,
   note the peer's user, and record the results, with versions, in
   `docs/who-did-what/audit-wording.md` under D9.
2. **Access says what to do.** Add the Tailscale case to the Access
   section's explanation of an untrusted identity header, worded for the
   outcome of task 1, with fixture states registered in
   `app/test/support/screens.dart`.
3. **Document the setup,** if task 1 found one, where the daemon's other
   proxy setups are documented, with the exact `tailscale serve` command and
   the `[daemon]` keys.
4. **A test for the trust rule's edge:** a loopback listener with
   `Tailscale-User-Login` and no secret records the request as unidentified.
   If task 1 found a setup, a unix listener with the same header records the
   named person.

## Verification

- `go test ./web/bridge/...`, `TestWebIsStdlibOnly`, and
  `cd app && flutter test`.
- If a setup was found, follow the documentation on a tailnet machine and see
  a change made in the Studio recorded under the tailnet user's login.
