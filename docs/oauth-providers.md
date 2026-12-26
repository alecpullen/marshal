# OAuth-backed providers

Marshal can talk to the ChatGPT subscription endpoint through the
`openai_codex` provider type. This document covers what that provider is, how
to set it up, and the terms-of-service considerations you should weigh before
using it.

## What it is

The `openai_codex` backend authenticates with a **ChatGPT subscription login**
rather than an API key. It speaks the OpenAI Responses API against
`https://chatgpt.com/backend-api/codex/responses`, using the same public
client identity as the `codex` CLI.

It is a distinct provider type from `openai_compatible`. The two are not
interchangeable: the codex endpoint is streaming-only, requires a specific
`include` field on every request, and serves a different model catalog.

## Setup

1. Open the sign-in: in the Studio, **Settings › Connections › Add provider ›
   ChatGPT subscription** (or **Sign in again** on the row), or in the TUI
   `/connect` and pick **OpenAI (ChatGPT subscription)**.
2. Open the page the panel shows on any device and type the short code there;
   in the TUI press `c` if it started with the browser instead. The page is
   `auth.openai.com/codex/device`, and the code lasts fifteen minutes.
3. Once it is approved, Marshal stores the tokens under
   `marshal:provider:<name>` in your OS keyring, or — on a Linux machine whose
   keyring cannot keep them — in a private file under `<data dir>/sign-ins/`,
   and proceeds to model selection.

There is no API key to paste. A machine with no display starts with a code by
itself, and the browser loopback flow is still offered when you switch to it.
The provider entry in `config.toml` looks like:

```toml
[providers.codex]
type = "openai_codex"
base_url = "https://chatgpt.com/backend-api"
auth = "oauth"
```

`auth = "oauth"` is mutually exclusive with `api_key` / `api_key_env`; config
diagnostics reject the combination.

## Terms of service

**Read this before using the provider.**

- **This is not an officially supported API.** The ChatGPT subscription
  endpoint is the one the `codex` CLI uses. It is not the OpenAI Platform API,
  it is not covered by a Platform API agreement, and it is not documented as a
  public integration surface. Marshal reaches it by using the same public
  client identity the CLI does.
- **Usage is subject to fair-use caps.** The endpoint reports subscription
  quota through `x-codex-*` response headers, which Marshal surfaces in the
  status line and the `/agents` roster. Exceeding the caps is a subscription
  matter between you and OpenAI, not something Marshal can negotiate.
- **Your subscription terms govern.** Whether this use is permitted is
  determined by the agreement you accepted with OpenAI. Marshal does not
  grant you any rights there, and using this provider does not change your
  obligations.
- **Review the terms yourself.** Marshal respects OpenAI's terms and does not
  attempt to circumvent any control. You should read the current terms and
  decide whether this usage fits them.

If you need a supported, contractually-backed integration, use the
`openai_compatible` provider type with a Platform API key instead.

## Operational notes

- **Tokens are per provider entry.** Two `openai_codex` entries hold two
  independent logins, keyed `marshal:provider:<name>`.
- **Harness instructions.** Marshal sends the leading system prompt in the
  Responses API `instructions` field. Later system guidance is sent as
  `developer` input messages, preserving its conversation position; Codex
  rejects `system` input messages.
- **Refresh is automatic.** A background worker refreshes proactively using
  the server's `earliest_refresh_at` hint, and the provider refreshes inline
  as a safety net. Both paths share one mutex, so they cannot race. Across
  Marshal processes, a per-sign-in lock file in the data directory ensures
  only one renewal runs at a time, because ChatGPT replaces the refresh token
  at each use and refuses the old one.
- **Where the sign-in is kept.** `[credentials] sign_ins` in the user config
  is `"auto"` (the default), `"keychain"` (never a file) or `"file"` (always
  the file); a project config cannot set it. On Linux, auto keeps the token in
  the keyring when it can save it and read it back within five seconds, and
  otherwise in a private file `<data dir>/sign-ins/<id>.json` (`0600`, in a
  `0700` directory). A keyring that prompts or hangs counts as unable, and a
  file or directory other users can read is refused, not repaired. The file is
  not encrypted: anything running as your user can read it, as it can the API
  keys in `config.toml` and Codex's own `auth.json`. A sign-in stays where it
  was saved, so a renewal of a file-kept sign-in never moves it back to the
  keyring. On macOS and Windows auto only uses the keychain. `marshal daemon
  check` reports where a subscription's sign-in is kept.
- **Re-authentication.** If a refresh is rejected, the provider surfaces an
  auth-required error and the TUI offers a `/connect` hint. ACP sessions get a
  recoverable error naming the TUI, since ACP has no login flow.
- **Model list.** The provider prefers the live catalog, falls back to a disk
  cache, then to a static list. Only models the endpoint will actually serve
  are offered — a model outside your catalog is rejected with a 400.
  Catalog discovery sends the Codex client version `0.177.4` as a seed. Too old
  a version still succeeds but returns a legacy catalog without newer models
  (`0.160.0` did so within two weeks of being verified current, and `0.163.0`
  within two months), so the provider detects a legacy-shaped catalog, retries
  once with `999.0.0`, and remembers in the model cache the version that
  returned a current catalog. A stale seed therefore costs one extra request
  instead of hiding models until someone bumps the constant; when even the
  ceiling gets a legacy catalog, that fetch logs a warning.
- **Token material never reaches logs, wire captures, or exports.** The
  redaction chain is pinned by `internal/llm/provider/leak_audit_test.go`.

## Where the wire details come from

Every constant in the provider (client id, endpoints, headers, the required
`include` value, the quota header names) is transcribed from the `codex` CLI
source and confirmed against the live endpoint. The evidence is recorded in
`docs/codex-spike-findings-2026-09-14.md`, including the claims from secondary
sources that turned out to be wrong.
