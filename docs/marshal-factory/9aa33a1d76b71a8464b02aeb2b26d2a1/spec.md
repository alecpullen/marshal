From `docs/who-did-what/audit-wording.md` (design, 17 December 2026):

### D9. The person behind `tailscale serve` is named

- `tailscale serve` adds `Tailscale-User-Login` and `Tailscale-User-Name` to each request it proxies for a tailnet user. Behind a unix web listener, D2 already trusts a header the operator names.
- Find out whether `tailscale serve` on Linux and macOS can proxy to a unix socket, and whether that socket's peer check admits the `tailscaled` process. If it can, document the setup and have the Studio's Access section suggest it when it sees a Tailscale header on a loopback listener it cannot trust. If it cannot, record why in this document and in Access's message, and leave D2 as it is: a header on loopback without a secret is still worth nothing.

From the who-did-what spec (`docs/marshal-factory/2f6e2b92391a8f50dffce4b735cac146/spec.md`):

D2. The header is trusted only where only the proxy can send it: when the web listener is a unix socket, so only processes the socket's mode and `web_group` admit can reach it; or when it is a loopback address and the request also carries `[daemon] web_proxy_secret` in a header the proxy is configured to add. In any other case the daemon starts, ignores the identity header, and the Studio's Access section says why. A request whose identity header is missing, where one is configured, is recorded as "unidentified" and is not refused.