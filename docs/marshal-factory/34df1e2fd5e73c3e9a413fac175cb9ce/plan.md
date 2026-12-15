# Reviewer verify 3: every factory worker's children on the approved model

**Goal**: a factory worker, implementer or reviewer, can start subagents only on its approved model. Whether a consent prompt fires no longer matters. Also, the consent check that should have fired for deepseek-v4-pro is fixed.

**Base**: current `origin/main`, after [plan 2](2026-12-15-02-factory-reviewers-verify-plan.md). **Design**: [Reviewers may run commands, never edit](../design.md), D7.

**Why a plan of its own**: plan 2 refuses a reviewer's consent request for another model. On strix, implementers started children on glm-5.3, deepseek-v4-pro and kimi-k3.1-pro without any consent request, so refusing consent stops none of them. deepseek-v4-pro and kimi-k3.1-pro are Ollama Cloud's most expensive tier.

**Scope and assumptions**:

- **Code:**
  - `web/bridge/factory_workers.go` (`SpawnFactoryWorker`) and `web/bridge/factory_ownership.go` (the recovery resume);
  - the seam that carries a worker's settings into its session;
  - `agent.run` and the consent rule in `internal/agent/subagent.go`;
  - the delegation section of `web/bridge/factory_prompts.go`;
  - tests.
- **Unchanged:** a person's own session.

## Task 1: children on the approved model, for every factory worker

- [ ] Write the failing tests first:
  - a factory worker's `agent.run` that names a model other than its allowed model is refused before the child starts, with the allowed model named in the error. This must hold for an implementer and for a reviewer, and in each of these cases:
    - both models unpriced (glm-5.3 from glm-5.3-flash);
    - both priced (deepseek-v4-pro from glm-5.3-flash);
    - priced from unpriced (kimi-k3.1-pro from deepseek-v4.1-flash);
  - an `agent.run` that names no model, or names the allowed one, starts the child on the allowed model and raises no consent;
  - with `FactorySubagentSettings.Model` empty, the allowed model is the worker's own route;
  - a model-cost consent that a factory worker still raises is refused by the factory within one pass, the reason names the allowed model, and the item does not wait on the person;
  - a person's own session is unchanged: it may name any model, and it gets the consent prompt as today.
- [ ] The factory gives each worker's session its allowed subagent model when it spawns or resumes it (`SpawnFactoryWorker`, and the recovery resume in `factory_ownership.go`). `agent.run` refuses any other model in a session that carries one. Find the narrowest seam that carries it from the bridge to the session, the way the worker's mode and subagent settings already travel.
- [ ] Plan 2's Task 5 already refuses a factory worker's remaining consent for a reviewer. Make it hold for an implementer too, by the same path.
- [ ] Tell the worker in its delegation section which model its children run on, so it does not ask for another.

## Task 2: why deepseek-v4-pro raised no consent

On strix on 14 December at 22:08Z, a factory implementer on `ollama-cloud/glm-5.3-flash` (priced 15/50 cents per MTok) started a child on `ollama-cloud/deepseek-v4-pro:0813` (priced 66/198). That is more than twofold, so `modelChangeNeedsConsent` should have asked, and it did not. The tool call was recorded as `not_required`, and no consent request appears in the session.

- [ ] Reproduce with the same two price overrides, keyed as strix's config keys them (provider prefix and the `:0813` tag), and a parent on the first model. Find which price lookup comes back unknown, or where else the check is skipped.
- [ ] Fix it, and add the case to the consent tests. A person's session that does the same must now get the prompt.

## Verify

- Run `go test ./web/bridge/... ./internal/agent/...`, `go vet` on both, and `TestWebIsStdlibOnly`.
- On a local daemon, show in the pull request:
  - a factory implementer's `agent.run` naming another model being refused, with the allowed model named;
  - a person's session getting the consent prompt for the deepseek-v4-pro case.
- Commit each task separately.
