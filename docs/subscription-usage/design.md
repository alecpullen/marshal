# Subscription usage

Draft design, 13 December 2026.

Some providers sell a plan, not tokens: a ChatGPT subscription through Codex,
an Ollama Cloud plan, and others like them. A plan has limits, such as a
five-hour window, a week, or a monthly allowance, and a person needs to know how
close they are. The factory needs to know too, so that it can wait for a reset
instead of failing every item at once.

Marshal reads one provider's plan usage today, and only in the terminal. This
design gives every subscription provider one way to report its usage, shows it
in the Studio, and lets the factory plan around it.

## Order

| Plan | Milestone | Needs |
| --- | --- | --- |
| [1. The agent reads plan usage](plans/2026-12-13-subscription-usage-1-agent-plan.md) | One provider-neutral usage reading. Codex fills it from its headers, Ollama Cloud from its balance endpoint, and `config/provider_usage` returns it. | — |
| [2. The bridge relays it](plans/2026-12-13-subscription-usage-2-bridge-plan.md) | `GET /api/models/usage` answers each provider's latest reading on a host, merged across the daemon's agents, and keeps the polling within the provider's limits. | 1 |
| [3. The Studio shows it](plans/2026-12-13-subscription-usage-3-studio-plan.md) | Meters in Connections and Settings › Usage, and an Overview warning near a limit. | 2 |
| [4. The factory plans around it](plans/2026-12-13-subscription-usage-4-factory-plan.md) | A limit pauses the provider until its real reset, and the factory stops starting turns on a provider close to a limit. | 2, and the factory's provider pause |

## Findings

**What Marshal reads today**

1. **Codex only.** `internal/llm/provider/quota.go` reads the `X-Codex-*`
   headers on every response from the ChatGPT-subscription backend. Those
   headers carry, for a primary and a secondary window: the used percentage,
   seconds until the reset, the window's length, and the plan type. The
   result is `schema.QuotaInfo`.
2. **Where it goes.** The session's status carries it as `acpwire.Quota`
   (`internal/acpwire/status.go`, copied by `quotaOf` in
   `internal/acp/service/service.go`). Each turn's row in `turn_metrics`
   records the primary window. The TUI shows it in the status line
   (`⚡ N%`) and the agents panel.
3. **It only updates during a turn.** A reading is a side effect of a
   response, so a provider that is not in use reports nothing, and an idle
   person sees the last reading with no age.
4. **The bridge and the Studio never see it.** Nothing under `web/` or
   `app/lib` reads quota. The kit already has a `Meter` for capacity and quota
   (`app/lib/src/ui/kit/meter.dart`).

**What Ollama Cloud offers**

5. **A documented balance endpoint.** `GET https://ollama.com/api/balance`
   ([docs](https://docs.ollama.com/api/balance)) takes the same API key as
   inference (`Authorization: Bearer`) and no parameters. It answers:
   - `included`, in one of two shapes:
     - for current plans: `balance_usd` (what is left of the monthly
       allowance), `allowance_usd`, and `period.from`/`until`;
     - for older plans: `session` and `weekly`, each with
       `remaining_percent` (0–100) and `resets_at`;
   - `purchased.balance_usd`, for credits bought on top.
6. **A usage history.** `GET https://ollama.com/api/usage`
   ([docs](https://docs.ollama.com/api/cloud-usage)) takes `range` (`24h`,
   `7d`, `30d`), `scope` and `group_by=model`. It answers totals and
   per-hour or per-day buckets of requests, `usage_usd` and input, cached and
   output tokens.
7. **Limits on both.** 10 requests a minute per user, shared across that
   user's keys and devices; Ollama suggests polling about once a minute. A 429
   from them carries `Retry-After`.
8. **Nothing on inference responses.** Neither page documents usage headers
   on chat responses, and the 429 a limit causes carries only an error
   sentence. Usage has to be polled.
9. **The shape has moved before.** In November `/api/usage` stopped
   returning the session and weekly percentages it used to carry
   ([ollama#19511](https://github.com/ollama/ollama/issues/19511)); the
   balance endpoint is where they live now.
10. **Ollama Cloud in Marshal.** The `ollama-cloud` template
    (`internal/llm/provider/templates.go`) is an `ollama`-type provider at
    `https://ollama.com` with the key in `OLLAMA_API_KEY`.

**What it cost on 12 December**

11. **Strix overnight.** The Ollama Cloud session limit ran out around 16:48
    UTC. Eight factory items failed within twenty minutes with HTTP 429 ("you
    have reached your session usage limit"). Each was recorded as uncertain and
    stopped for a person, and the eight held eight of fourteen lanes until
    morning. A separate fix (the provider pause, branch
    `fix/factory-provider-pause`) turns a limit into one pause per provider
    with a guessed backoff. The reset time this design reads replaces the
    guess.

## Decisions

### U1. One reading for every provider

A **usage reading** belongs to one configured provider. It says:
- the plan, when the provider names one;
- zero or more **windows**, each with a label (`5 hours`, `week`, `month`),
  how much is used as a fraction (0–1), and when it resets, when known;
- zero or more **balances** in a currency, each with a label (`included`,
  `purchased`) and, when known, the allowance it is out of;
- when it was observed, and its source: `response` (read from a response)
  or `poll` (asked for).

A fraction is stored as used, not remaining: Codex reports used and Ollama
remaining, and one direction keeps every comparison simple. A field the
provider did not report is absent, never zero: 0% used is a real reading. A
monthly allowance with a balance is also a window (used = 1 − balance ÷
allowance), so anything that reasons about limits reads windows alone.

### U2. Readers, per provider

- **Codex:** its headers, as today, converted to the reading. Primary and
  secondary become windows labelled from their lengths. `schema.QuotaInfo`
  and the session status's `Quota` stay for the TUI.
- **Ollama Cloud:** the balance endpoint, for an `ollama`-type provider whose
  base URL's host is `ollama.com`. Both `included` shapes are read; a field
  that is missing or of the wrong type makes that part unknown, not the
  reading an error.
- **Any other provider:** no reading. Adding one later is a new reader and
  nothing else.

Ollama's `/api/usage` history is not read in this design: spend and tokens are
already in Settings › Usage, from Marshal's own records.

### U3. Polling is the agent's, and polite

The agent polls a polled provider no more than once a minute, and only when
asked. It caches the last reading and answers from the cache inside that
minute. A 429 from the endpoint sets the next poll to its `Retry-After`. The
key is the provider's own and never leaves the agent side. Response readings
cost nothing and are kept as they arrive.

### U4. One answer per host

The bridge asks its agents and keeps the newest reading per provider:
- the control agent, which polls;
- each running project child, whose sessions saw responses.

It asks while a Studio client is looking or the factory has turns running on
that provider, and never more than once a minute per host. `GET
/api/models/usage` answers what it holds, with each reading's age. A host
forwarded through `/api/hosts/<name>/…` answers its own.

### U5. The Studio shows windows and balances

- **Connections:** a meter per window and a line per balance beside each
  provider that reports usage, with the reset time and the reading's age.
- **Settings › Usage:** a *Plans* group above the spend chart, one row per
  provider and host.
- **Overview:** a warning when any window passes 90%, naming the provider,
  the host and the reset time. It goes away when the reading drops.

A stale reading (older than ten minutes) is shown as stale, never hidden. A
provider with no reader shows nothing, not an empty meter.

### U6. The factory waits for the reset

Building on the provider pause:
- When a turn fails on a provider's limit and the provider's reading has a
  window at or near full with a reset time, the pause lasts until that reset
  (plus a minute), not a guessed backoff.
- Before starting a worker turn, the factory reads the provider's usage. If a
  window is at or above the factory's threshold (95% by default, a host
  setting), it does not start the turn. The item waits with the reason
  `provider_limit` and holds no lane, and starts when the window resets or
  the reading drops.
- A turn already running is never interrupted.
- With no reading, or a stale one, the factory behaves as today.

## Non-goals

- Spending decisions: buying credits, changing plans.
- Per-key or per-team-member breakdowns (Ollama lists them as coming soon).
- Readers for other providers (a Claude subscription, OpenRouter credits).
  Each needs its own check of what it exposes, and U1 leaves room for them.
- Routing around a limit to another provider or model. A person's slots stay
  theirs.
- Changing `turn_metrics`.

## Acceptance (by hand, after plan 4)

1. On a host with Ollama Cloud configured, open Connections: the plan's
   windows show with reset times.
2. Run turns until a window passes 90%: the Overview warns.
3. With the factory threshold set low, queue an item on that provider: it
   waits with `provider_limit` and holds no lane, and it starts after the reset.
4. Record each step in `docs/subscription-usage/findings/`.
