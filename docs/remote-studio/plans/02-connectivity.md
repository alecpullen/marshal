# SSH, previews and terminal handoff implementation plan

> For implementation, use the executing-plans or subagent-driven-development workflow task by task.

**Goal** — an enrolled host carries real API and preview traffic, and a remote device receives a usable destination or an actionable reason.
**Architecture** — keep the home daemon's outbound OpenSSH connection and existing web forward. Verify forwarding with a real SSH client and a disposable server.
**Tech stack** — OpenSSH, Go, Flutter. **Spec** — [remote Studio programme](../README.md), F03, F09 and F11.

## Global Constraints

Keep verified host keys, BatchMode, user SSH aliases and connection routing. Maintain the single-hop and socket-only route boundaries. Each subprocess, temporary control socket and allocated port belongs to one host attempt.

## Review Focus

Test inherited forwards, an alias with nondefault connection settings, one host failing during reconnect, remote previews without a published origin, and a copied terminal action on another laptop.

## Task 1: Make explicit forwards work without inheriting unrelated forwards

- [ ] In `internal/tunnels/ssh_test.go` reproduce the effective-config result with the installed `ssh -G` and an isolated SSH config. Add a Linux integration fixture with disposable sshd, keys, known_hosts, a remote Unix-socket HTTP responder and preview responder. Require payloads from both responders and prove an unrelated configured LocalForward is absent. Include a socket-only host.
- [ ] In `internal/tunnels/ssh.go`, `exec.go` and `tunnels.go` prototype a private supervised master with all inherited forwards cleared, then request just the required forwards with a separate multiplex control operation using a clean client configuration and the private control socket. Keep alias resolution, identity selection and configured jump/proxy on the master. Prevent fallback to an independent connection. Verify this design against actual stream-local forwarding before replacing the current runner. An argument-list assertion cannot settle this task. [OpenSSH configuration](https://man.openbsd.org/ssh_config)
- [ ] Tear down the entire attempt on partial setup, port change, timeout or master exit. Keep the existing through-socket readiness probe. Test reconnect and concurrent removal without leaving listeners or a master alive.
- [ ] Run `scripts/test.sh full ./internal/tunnels` plus the new isolated real-SSH fixture in Linux CI. Check that both application requests succeed, unrelated forwarding stays absent and the fake unit suite remains offline. Commit.

## Task 2: Make enrollment and preview failures actionable

- [ ] Extend `web/bridge/daemonhosts.go`, `web/bridge/hostforward.go`, `web/bridge/preview.go`, the host contract and Settings › Hosts. Show the result of adding a profile separately from verified transport readiness. Surface status probe, binary path, host-key/authentication, daemon-down and forwarding failures. Let the form supply the existing optional remote Marshal path. Host setup instructions refer to the service account on the home daemon.
- [ ] Add a preview capability for callers using the published Studio. When a public preview origin is missing, return an unavailable reason and setup action before emitting a link. A local user can still use a loopback preview. Preserve the separate origin, expiring tokens and relays for a configured forwarded host. Cover expired tokens, changed tunnel ports and two hosts with the same internal preview address.
- [ ] Run `scripts/test.sh full ./web/bridge ./cmd/webbridge -run 'Host|Forward|Preview'` and `cd app && flutter test test/model/hosts_model_test.dart test/client/relayed_transport_test.dart`. Plan 7 follows the returned link from the second device. Commit.

## Task 3: Align the optional terminal handoff with the CLI

- [ ] Add a shared table of UI command examples that the CLI parser accepts in `app/test/model/tui_command_test.dart` and `cmd/marshal/main_test.go`. Include an agent on the home daemon, a named remote host and a browser hostname with no matching local profile. Verify the ID kind and owning daemon before claiming an exact attachment.
- [ ] Extend `cmd/marshal/main.go` and `internal/daemon/client.go` to resolve remote fleet agent IDs through the existing agent attach handshake on the named tunnel, preserving plain session attach. In `app/lib/src/model/tui_command.dart` and the modal, distinguish a command to run on the owning host from one valid on a client with a matching profile. Never infer that profile from the public web hostname. Keep opening the browser transcript as the primary tap.
- [ ] Run both parser and formatter suites and the Factory Floor modal tests. Exercise the generated command against the fixture from Task 1. Commit.
