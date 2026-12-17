# Add a model provider in Studio

Date: 2026-12-16
Status: implemented in the Studio (provider setup 1 and 2).

## Why

Studio already had an add-provider form at the foot of Settings →
Connections. Models and routing had no entry into that flow, the form left
model discovery as a separate task, and it wrote the provider and its key in
separate requests. A person setting up a model in the Studio could miss the
flow, and a failure between the two writes could leave a provider with no key.

Provider setup makes adding and discovering a provider possible from Studio
through one visible flow on the selected host, in one write.

## Entry points

- **Add provider** sits beside the heading of **Settings → Models and
  routing** and at the top of **Settings → Connections**. The footer action
  Connections used to carry is gone; its repository setup action ("Connect a
  repository") stays at the foot of the list. Both entry points open the same
  sheet.
- The first-run Models state offers **Add provider** even when the empty slots
  make the settings list nonempty: the note above the rows says no provider
  is configured yet and points at the action. **Add override** stays beside
  Add provider whenever a provider is configured.
- The sheet shows the selected host (`On <host>`) and that setup applies to
  that host user's projects: the provider is saved in the config of the user
  Marshal runs as on that host. A loopback URL (`127.0.0.1`, `localhost`)
  refers to that host, because the daemon on that host — not the browser —
  does the saving and the probing.
- The sheet captures the host's host-bound Connections model when it opens, so
  a host switch behind the sheet never sends unfinished input to another host,
  and a fresh sheet is needed on the new host.
- Mutations are disabled when the host's write capability is unconfirmed: a
  read-only fixture, or a stale, unauthorized or unavailable host, keeps its
  rows visible and disables Add provider.

## The sheet

One form, one submit:

- Name, protocol (OpenAI-compatible, Anthropic, native Ollama) and base URL.
  The base URL follows the protocol's default until it is edited by hand, and
  a manually edited URL survives a protocol switch. Local Ollama defaults to
  its native local URL (`http://127.0.0.1:11434`).
- Authentication is chosen explicitly: **API key** (masked input, write-only),
  **Host environment variable**, or **No authentication**. A hard-coded key is
  stored in the user config and never read back.
- An expandable **Advanced** area holds tool calling and optional static
  request headers (name and value, write-only). A header example is the inert
  `X-Wait-For-Slot: 1` sent to a slot-serving endpoint; vendor URLs and
  headers are examples, not provider requirements.

Example: a hosted OpenAI-compatible endpoint

- Protocol: OpenAI-compatible
- Base URL: `https://openrouter.ai/api/v1` (any standard HTTP or HTTPS URL)
- Authentication: API key, pasted once and never shown again
- Advanced: tool calling on, `X-Wait-For-Slot: 1` as a static header

Sample: OpenScale onboarding through custom endpoints. OpenScale's
OpenAI-compatible endpoint is one use of the custom base URL and key: the
deployment's base URL under `/v1`, an API key or a host environment
variable (`OPENSCALE_API_KEY`), and no provider-specific field. The sample
shows that any OpenAI-compatible service is added the same way; dedicated
provider support for a specific service is not part of this slice.

**Save and discover models** creates the profile once, with its key and
static headers in the same user-config transaction, on the selected host's
daemon. A failed create keeps the form open with what was typed. On success
the secret input leaves the sheet at once and the sheet runs discovery:
`POST /api/models/probe` on the captured profile. A discovery failure leaves
the saved provider in place and offers **Retry discovery**, which probes again
without rewriting the provider. An empty successful model list is reported
separately, and a manual `provider/model` entry still works. The sheet lists
the discovered model IDs (`<provider>/<model>`) and lets the operator close
it. No model slot, Factory approval or pool changes automatically.

## Persistence and safety

- The add is create-only: `POST /api/models/providers` and
  `config/create_provider`. A duplicate name, including concurrent creates,
  returns HTTP 409 (`code: provider_exists`) and leaves the existing endpoint
  and credentials intact. The save checks existence inside the
  authoritative read-modify-write path under the shared config lock.
- The saved view exposes only header names: no key or header value is returned
  from Studio or ACP read APIs, included in error details, or written to logs.
- A create whose answer is lost is reconciled by reading the host's provider
  list again. A name the host now holds is shown as already existing, with a
  link to its detail in Connections, and is never retried as a write;
  nothing is treated as an authenticated success.
- Request headers are validated server-side: ordinary static extension headers
  are allowed; invalid names, newline values, duplicates ignoring case and
  auth, framing or hop-by-hop overrides are rejected; configured headers
  reach the base URL origin only and never follow a cross-origin redirect.
- Existing provider settings, legacy profiles and keys are preserved, and
  existing key replacement and removal in Connections remain available.

## Out of scope

- Studio setup for subscription OAuth (the terminal sign-in entries) and
  editing saved endpoints.
- Concurrency limits and error-code policy: those stay with the Factory
  provider-pool settings, so the setup flow works on its own.

## Where it lives

- Bridge: `web/bridge/models.go` (`POST /api/models/providers`), the
  contract in `web/bridge/contract/models.go`, and the generated Dart
  `app/lib/src/client/contract.g.dart`.
- Daemon: `internal/acp/config.go` (`CreateProvider`), `internal/acp/host.go`,
  `internal/acpwire/settings.go` and `internal/acpwire/errors.go`; the
  create-only save and cross-process lock in `internal/app/config/`.
- Provider factory and clients: `internal/llm/provider/factory.go` and the
  OpenAI-compatible, Anthropic and native Ollama clients.
- Studio: `app/lib/src/client/bridge_client.dart`,
  `app/lib/src/model/connections_model.dart`,
  `app/lib/src/model/models_model.dart`,
  `app/lib/src/ui/settings/{connection_forms,connections_section,models_section}.dart`,
  `app/lib/src/ui/kit/field.dart` (`Field.secret`, with the gallery,
  goldens and `docs/studio-flutter/design-system.md`), and the shared setup
  action in `app/lib/main.dart`.
- Acceptance journeys with fixture endpoints and inert credentials:
  `app/test/ui/settings/provider_setup_e2e_test.dart`.
