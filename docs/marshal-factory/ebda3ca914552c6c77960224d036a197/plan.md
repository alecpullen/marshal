# Studio provider setup implementation plan

> **For agentic workers.** Use superpowers:executing-plans or superpowers:subagent-driven-development. Implement and verify each task before committing.

**Goal** — Make adding and discovering a provider from Studio possible through a visible flow on the selected host.

**Architecture** — Reuse Connections' provider sheet, the host settings models and the existing discovery path. Add a create-only model-provider operation at the bridge and ACP seam to persist the complete profile with one write.

**Tech stack** — Go, ACP, the generated Dart contract, Flutter Studio and existing provider adapters.

**Spec** — [Add a model provider in Studio](../provider-setup-design.md). When executing this Factory draft, use the attached documents and land both at these paths with the feature.

## Global constraints

- Read `docs/studio-flutter/design-system.md` before changing Studio UI. Use kit components and tokens. Extend the kit, gallery and goldens together if masking requires a new capability.
- Keep `web/` standard-library-only. Use the generated contract and host-bound client. Providers are user-global and credentials are write-only.
- Use fixtures for all network and credential tests. No paid account is required. Provider budgets remain the Factory's settings.

## Review focus

- Concurrent creates and a lost response must never overwrite a provider or transfer an existing key to a different endpoint.
- Partial setup must distinguish configuration errors from a provider that saved successfully and failed discovery.
- Loading, empty, populated, stale, error, unauthorized and unavailable states must expose the correct setup affordance and no write action on the wrong host.
- Provider edits through older clients must retain header settings and credentials they do not model.
- Model discovery must update the Factory picker and routing settings without changing their selections.

## Task 1 — Create and persist a profile in one operation

**Files** — `web/bridge/models.go`, `web/bridge/contract/models.go`, `internal/acp/config.go`, `internal/acp/host.go`, `internal/app/config/{types,save}.go`, provider factory and adapter files, and their adjacent tests.

- [ ] Add bridge and ACP cases for single-step success, rejected or failed writes leaving both the key and profile absent, concurrent same-name creation, a duplicate read-back after a lost response, and existing provider entries surviving. Assert the serialized view and error body contain neither key nor header values.
- [ ] Add `POST /api/models/providers` and `config/create_provider`. Define `ProviderCreate` with `name`, the existing safe provider fields, optional `apiKey` or `apiKeyEnv`, and optional `headers`. Route through the existing models authorization path. Send the key in this create-only request and continue using `PUT /api/models/providers/{name}/key` for replacements. Validate against the current global provider rules, reject conflicts with HTTP 409, and return only the sanitized provider view. Reuse the app's current global provider persistence and key handling. Put the existence check inside the authoritative read-modify-write path and serialize it across config writers. Reuse an existing cross-process config lock if available, or add one shared by provider writes. Trigger the usual config reload and catalog notifications.
- [ ] Check the target branch for generic provider request headers. If absent, add optional `headers` to the user-global provider config and plumb through the common HTTP construction path for the supported protocols. Allow ordinary static extension headers, reject invalid names, newline values, duplicates ignoring case and auth, framing or hop-by-hop overrides. Do not expose values in provider views. Extend fixture tests to verify headers reach the intended endpoint but not another origin on redirect. Test that an existing provider patch omitting headers preserves the stored map, and that existing dynamic adapter headers still behave as before.
- [ ] Run `scripts/test.sh quick ./internal/acp ./internal/app/config ./internal/llm/provider ./web/bridge`. Regenerate and verify the contract with `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`. Commit the contract and persistence seam.

## Task 2 — Open one setup sheet from both settings pages

**Files** — `app/lib/main.dart`, `app/lib/src/client/bridge_client.dart`, `app/lib/src/model/{connections_model,models_model}.dart`, `app/lib/src/ui/settings/{connection_forms,connections_section,models_section}.dart`, `app/test/support/screens.dart` and the settings and model tests.

- [ ] Extend `settings_connections_test.dart` and `settings_models_test.dart` with first-run and populated entry points, a named second host, host-switch while typing, both stale and read-only fixtures, narrow width, a manually edited URL, and mocked responses for failed creates and failed or empty discovery. Assert the key is masked and the correct host transport receives exactly one create through a double click and through retry of discovery.
- [ ] Add `BridgeClient.createProvider(ProviderCreate request)` and make the current add sheet use the shared host-bound Connections model. Pass the same setup action to Models and routing through `main.dart`. Show **Add provider** adjacent to the section heading or in the first-run action. Keep Add override discoverable when configured. Use the existing sheet dismissal and host switching conventions, plus a host identity check before dispatch. Configuration changes apply only to the captured host; allow stale reads to remain visible while disabling add when the write capability is unconfirmed.
- [ ] Implement one form with explicit auth choices, protocol defaults, masked key input, and an expandable advanced area. Submit once. On success remove sensitive input and enter a dedicated saved/discovering state. Use `BridgeClient.probeProvider` on the captured profile. On a lost create response reconcile by refetching the host's provider list. If the name exists, show that it already exists and link to its detail for verification without treating it as an authenticated success or retrying a write over it.
- [ ] On successful save and discovery, reload the relevant Models and Connections views and invalidate the same-host model catalog using the existing picker paths. Verify the Factory handoff picker can see the model without restart and that user slot selections are preserved. Register fixture states and keep keyboard focus, error feedback and the sheet scrollable at narrow widths.
- [ ] Run the focused Flutter model, settings and handoff tests, then `flutter analyze`. Check the Studio kit boundary, accessibility and overflow tests for touched surfaces. Commit the shared onboarding flow and tests.

## Task 3 — Verify normal Studio entry points

**Files** — existing Studio acceptance fixtures and operator docs under `docs/studio-flutter/`.

- [ ] Add a browser or existing integration acceptance case that opens Models and routing, creates a keyless local Ollama fixture, and selects a discovered model in the existing Factory picker. Add a hosted OpenAI-compatible fixture with API key and an inert custom header, exercising probe refusal and subsequent retry. Assert that neither setup action changes the default model or enables a Factory provider pool.
- [ ] Update Studio documentation with both entry points, host-local URL meaning, and the Hosted OpenAI-compatible example. Include sample OpenScale onboarding as one use of custom endpoints. Keep additional service-specific policies in the Factory provider-pool settings.
- [ ] Run `scripts/test.sh quick ./internal/acp ./web/bridge ./web/bridge/contract/dartgen`, the affected Flutter acceptance checks, and the standard Studio web build without CDN resources. Commit the documented journey and its verification.
