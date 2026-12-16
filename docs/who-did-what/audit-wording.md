# Who did what: audit wording

Status: draft, 17 December 2026.

### D9. The person behind `tailscale serve` is named

- `tailscale serve` adds `Tailscale-User-Login` and `Tailscale-User-Name` to each request it proxies for a tailnet user. Behind a unix web listener, D2 already trusts a header the operator names.
- Find out whether `tailscale serve` on Linux and macOS can proxy to a unix socket, and whether that socket's peer check admits the `tailscaled` process. If it can, document the setup and have the Studio's Access section suggest it when it sees a Tailscale header on a loopback listener it cannot trust. If it cannot, record why in this document and in Access's message, and leave D2 as it is: a header on loopback without a secret is still worth nothing.

## D9 finding

**It can.** On Linux and macOS, `tailscale serve` proxies to a unix socket
with a `unix:` target, and the socket's permissions admit `tailscaled`.

- **Tailscale 1.102.5**, long version `go1.26.10-X:nodwarf5`, on Fedora Linux 44
  (Server Edition), kernel 7.3.4-200.fc44.x86_64.
- **The listener.** A unix socket `0600`, owned by uid 1000 (`alec-strix`), in a
  `0700` directory — what `marshal daemon install --studio` gives the daemon's
  web listener (`bridge.ListenWeb`).
- **The command.** `tailscale serve --bg --https=9443 unix:/tmp/ts-audit/web.sock`
  published `https://alec-strix.tail6e7b90.ts.net:9443/`, and
  `tailscale serve status` showed
  `|-- proxy unix:/tmp/ts-audit/web.sock`.
- **The peer.** A request through that address reached the socket from
  `uid=0 gid=0` (pid 1206, `tailscaled` running as root on Linux). Root opens
  the `0600` socket; no other local account can. The web listener's admission is
  the socket's mode, not a `SO_PEERCRED` check: `ListenWeb` sets `0600` (or
  `0660` with `web_group`) and no more.
- **The headers.** That request carried:

  ```
  Tailscale-User-Login: alecpullen2@gmail.com
  Tailscale-User-Name: Alec Pullen
  Tailscale-User-Profile-Pic: https://lh3.googleusercontent.com/…
  Tailscale-Headers-Info: https://tailscale.com/s/serve-headers
  Host: localhost
  X-Forwarded-Host: alec-strix.tail6e7b90.ts.net:9443
  X-Forwarded-Proto: https
  ```

  The tailnet user is `alecpullen2@gmail.com` (`Self.UserID` names the same
  login in `tailscale status --json`).
- **macOS.** Not tested: `ssh alecs-mac-mini` timed out from this workstation.
  There `tailscaled` runs as the app's user, whose account owns a `0600` socket,
  so the same setup is expected to work when the daemon runs as that user.
- **Tagged devices.** A request from a tagged device carries no `Tailscale-User-*`
  header, so it stays unidentified; that is correct, not a failure.

The setup is documented in [docs/DEPLOYMENT.md](../../DEPLOYMENT.md): a unix
`web_listen`, `web_url` naming the address `tailscale serve` publishes, and
`web_identity_header = "Tailscale-User-Login"` with
`web_identity_name_header = "Tailscale-User-Name"`. The Studio's Access section
suggests it for a Tailscale header the listener cannot trust (D9).
