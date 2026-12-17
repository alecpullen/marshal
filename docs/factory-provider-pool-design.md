# Factory provider pools

A Factory operator can give native Marshal implementers an ordered list of inference routes from configured provider profiles. Each profile can opt into a capacity budget. The same pool works with any supported Marshal inference provider. An initial configuration uses eight OpenScale Pro slots for DeepSeek V4.1 Flash and lets Ollama Cloud take overflow. The Factory keeps sending eligible work to the first available route as capacity returns.

## Admission and affinity

- Preserve the Factory's host-wide work-item lane limit and its existing scheduling order, dependency, pause, and exclusion rules. The pool chooses a route after those checks. Twelve eligible implementer turns with twelve host lanes take eight OpenScale reservations and four Ollama reservations when both routes have capacity.
- Opt in explicitly at approval, including when a project supplies the default. Freeze ordered canonical model refs and their effort options on the approval. A named provider in an explicit pinned route keeps its existing semantics. Only native Marshal implementers use the pool initially, including Marshal workers in a workspace container. Reviewers and external agents keep their current route selection.
- Hold one route reservation for an implementer turn, including its delegated children and continuation, until the turn and its children settle. Keep affinity to that provider for the active turn and its retries while available. CI, human waits and parked sessions release the reservation after any child work settles. Use the first available route for each newly admitted turn. Both saturated routes yield a routine queue wait.
- Journal the chosen route with the effect before prompt dispatch. Recover reservations from journal and ownership evidence across a daemon restart. Preserve existing worktree, session, tool state, repair budget, and round on a limit. Change route only at an established continuation or retry boundary after reconciling earlier work. A refused first call can use overflow immediately when no part of the turn ran. A failure after visible model output or tool activity must settle through the worker recovery path before any further call.
- Treat a full plan response as temporary saturation. Rate and quota responses use the existing provider pause policy and honor Retry-After. The pool can use the next approved route during the pause. If each is temporarily unavailable, show the earliest eligible retry or capacity wait. Ordinary capacity waits never create a Needs You request.

## Request limits

A Factory lane reserves a work item. A route reservation admits a turn. A request slot covers an actual in-flight inference HTTP exchange through response-body completion or cancellation. Tool execution can leave request slots idle while a turn holds its reservation.

Use host-scoped budgets keyed by connection profile, shared across projects and worker processes. Every model call using a capped profile counts, including parallel child calls and retries. OpenScale Pro has eight reserved turns and eight request slots. The pilot assumes a dedicated OpenScale profile and plan key used by one Marshal host. Separate hosts sharing a key are bounded by the provider's own limit.

Use existing provider headers for optional vendor behavior. Each provider profile may declare exact HTTP 429 error codes that indicate temporary concurrency saturation. An omitted list uses the existing rate-limit policy for all 429s. OpenScale's example sets `X-Wait-For-Slot: false` and lists `plan_slots_busy`. These values belong to the operator's configuration. Scheduling, accounting, and recovery use the same code for every provider. A local request waits contextually for its own provider's request slot when its turn already has a reservation. It does not change provider during an active stream. The operator can cap any primary or overflow profile independently. Removing or lowering a cap must preserve outstanding accounting until the affected calls drain.

## Operator experience

In Studio, configure named pools and limits on the host, select a pool for the implementer at handoff or approval, and show the selected route, reservations, request usage, and capacity or cooldown wait reason. Use the host's existing provider settings and secret store for the API key. Show reservation and request counts independently.

The rollout fixture uses OpenScale standard `deepseek/deepseek-v4.1-flash` and Ollama Cloud `deepseek-v4.1-flash:1214`. The OpenScale alias tracks current versions. The automated acceptance run uses local fixture servers and fake time for cooldown. A real subscription is needed only for the optional live pilot after checking plan eligibility and data policy. [OpenScale model versions](https://openscale.so/docs/models) · [Rate limits](https://openscale.so/docs/rate-limits) · [Terms](https://openscale.so/terms) · [Privacy](https://openscale.so/privacy)
