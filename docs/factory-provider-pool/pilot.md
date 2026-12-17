# Factory provider pools — pilot settings

A pilot host runs Factory implementer turns on an ordered pool of two configured
provider profiles: OpenScale Pro as the primary and Ollama Cloud as the overflow.
The pool, the caps and the capacity error code are operator configuration: no code
change swaps the providers, their order, their caps or the code.

## Host settings

`GET`/`PUT /api/factory/host-settings` (Settings › Factory in the Studio):

```json
{
  "lanes": 12,
  "providerPools": [
    {"name": "pilot", "routes": [
      {"model": "openscale/deepseek/deepseek-v4.1-flash", "thinking": "high"},
      {"model": "ollama-cloud/deepseek-v4.1-flash:1214"}
    ]}
  ],
  "providerBudgets": {
    "openscale":    {"turns": 8, "requests": 8, "capacityErrorCodes": ["plan_slots_busy"]},
    "ollama-cloud": {"turns": 4}
  }
}
```

- `lanes: 12` — twelve work items at once: eight primary turns and four overflow
  turns. A host with eight lanes runs the eight primary turns, and the overflow
  waits until a primary settles.
- `providerPools[].routes` — the order the host tries. OpenScale's standard
  DeepSeek route is first and the existing Ollama Cloud DeepSeek route is second.
  A route's `thinking` is optional.
- `providerBudgets.<profile>.turns` — the implementer turns that may reserve the
  profile at once. `requests` is the in-flight inference request cap the provider
  transport enforces across every worker process that holds the profile's budget.
- `providerBudgets.<profile>.namespace` — optional: profiles that name one
  namespace are aliases of one provider account and share one slot directory and
  its `requests` cap, so their in-flight requests count against the same slots.
  Profiles sharing a namespace must declare the same `requests`; a profile that
  names no namespace keeps its own.
- `capacityErrorCodes` are exact HTTP 429 error codes that mean capacity
  saturation: `plan_slots_busy` for OpenScale. An omitted or empty list keeps the
  existing rate-limit policy, so a 429 without a listed code pauses the provider
  for the pause it names (`Retry-After`), as before.
- The approval freezes the ordered routes the host holds at approval: a later host
  edit changes the next approval and never an approved item. An item approved with
  an explicit implementer route pinned keeps its pin and takes no pool slot.

## Provider profiles

`~/.config/marshal/config.toml`:

```toml
[providers.openscale]
type = "openai_compatible"
base_url = "https://api.openscale.so/v1"
api_key_env = "OPENSCALE_API_KEY"
tool_calling = true

[providers.openscale.headers]
"X-Wait-For-Slot" = "false"

[providers.ollama-cloud]
type = "openai_compatible"
base_url = "https://ollama.com/v1"
api_key_env = "OLLAMA_CLOUD_API_KEY"
tool_calling = true
```

Keep the API keys in the existing secret store (`api_key_env`, or
`marshal connect`), never in the host settings, and never as a header: the
`headers` table refuses a credential header (`Authorization`, `Cookie`,
`Proxy-Authorization`) and the headers the transport sets itself (`Host`,
`Content-Length`, `Transfer-Encoding`, `Connection`).

OpenScale's `X-Wait-For-Slot: false` asks the provider not to hold a slot open
for a request it cannot serve. A provider profile's `headers` table sends such
vendor headers on every inference request to that profile, after the adapter's
own headers; capacity classification works from `plan_slots_busy` alone. A
vendor that reads its own configuration or a proxy instead needs no profile
change.

## Replacing either profile

- Replacing the primary: name another configured profile's canonical model first in
  `providerPools[].routes` and save the host settings. The next approval freezes
  the new order; an item already approved keeps the routes it froze.
- Replacing the overflow: change the second route, or add a third for a longer
  chain.
- A provider that publishes no machine-readable capacity code: leave out
  `capacityErrorCodes`. A 429 then pauses the provider for the wait the response
  names (`Retry-After`, held between 30 seconds and an hour), which is the
  existing rate-limit policy.
- A route whose provider reports no usage and no capacity code still works: its
  turns are admitted while its reservation and request caps allow, and a 429 on it
  pauses it under the existing policy.

## What the host reports

- `GET /api/factory/health` lists `providerPools`: per capped or pooled profile,
  its `turns` and `requests` caps, the `reserved` implementer turns, the
  `inFlight` requests read from the shared slot lease state (with
  `inFlightKnown: false` where the lease state cannot be read), and `retryAt` when
  a temporary capacity wait lifts.
- An item's status names `route` — the model reference and effort its implementer
  turn was admitted on — and its `waitingOn` is `pool` while every route of its
  pool is at its cap or temporarily unavailable. A pool wait never raises a
  Needs You item.

## Measurements

Record, for both profiles and before and after holding the request cap at eight:

- time to first token, per profile;
- cached input tokens, as the provider reports them;
- request occupancy — how many of a profile's request slots are in flight over a
  window (`providerPools[].inFlight`);
- completed jobs per hour, per host.

## Opt-in live pilot

The automated acceptance runs on local fixture servers and fake time. A live pilot
needs a real OpenScale subscription: check plan eligibility and data policy first.
The fixture routes are OpenScale `deepseek/deepseek-v4.1-flash` and Ollama Cloud
`deepseek-v4.1-flash:1214`; the OpenScale alias tracks current versions.
