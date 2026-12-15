# Reviewers may run commands, never edit

Status: draft, 2026-12-15.

## Why

A factory reviewer starts in Ask mode with auto off (`SpawnFactoryWorker` in `web/bridge/factory_workers.go`, and the recovery resume in `factory_ownership.go`). Ask admits only operations the shell analyzer calls positively read-only (`internal/tools/policy/evaluation.go`). `go test`, `flutter test` and `scripts/ui-shots.sh` all write something: build caches, test output, rendered PNGs. So a reviewer that wants to verify a claim has one way to do it: it calls `mode.request` for Act, which also grants editing. The worker then parks on the person until someone approves.

On 15 December that is exactly what held #444's reviewer. It also held one of the daemon's drain blockers.

Running a check is ordinary review work and should not need a person. Editing the code under review should stay impossible. A reviewer that changes the checkout and then tests it reports on code that is not the pull request.

Reviewers on strix can already view images. `image.view` is offered whenever the model route carries images, and Marshal attempts that by default. What they could not do was render the screens, because rendering writes.

## Decisions

**D1. Ask gains a verify grant.** The interaction state gets a third grant beside `auto` and `system_access`: **verify**. It means the session may run build and test commands while staying in Ask.

- **Admitted:** with verify, a shell operation is admitted if it is read-only, or if it is a build or test command whose every write lands outside the workspace: caches, the temp directory, a scratch directory.
- **Still Act-only:** the file tools (`file.write`, `file.edit` and the rest).
- **Still refused:**
  - any shell write whose target is in the workspace;
  - publish, destructive, environment and privilege effects;
  - unknown executables, flags, targets or payloads (an interpreter given inline code, for example).

There is no new mode. Ask and Act remain the only two, and verify widens Ask's shell ceiling, never its tool ceiling. `ModeHasEditing` stays false for Ask with verify.

**D2. Writes a check makes into the checkout count as workspace writes.** The analyzer already resolves write targets and their scope. Commands that rewrite tracked files as a side effect must be classified as workspace writes, so verify refuses them. Examples are a `-update` test flag, an `UPDATE_*=1` environment assignment, `go generate`, a formatter run with its write flag, and `git` commands that change the tree.

- **Build output inside the checkout:** `app/build`, `.dart_tool` and a coverage file under the module are admitted only when the path is ignored by the repository's `.gitignore`. A write to an ignored path cannot change what `git status` reports.
- **Not a security boundary:** this is about integrity, not hostile code. The backstop is D4.

**D3. Factory reviewers start with verify.** The spawn and the recovery resume pass `verify` with Ask. The review prompt stops saying "Use ask mode; do not edit files" and instead says:

- you may run commands to check a claim, but you cannot change the code;
- the factory's required checks run the full suites on this head separately, so run targeted checks (one test, a small reproduction, one package's build) rather than the whole suite;
- for a visible change, `scripts/ui-shots.sh` renders the affected screens and `image.view` shows them.

It still gives no CI state, because design C3 starts the reviewer before the checks finish.

**D4. The factory checks the reviewer's checkout afterwards.**

- **What it checks:** when a review effect completes, the factory runs `git status --porcelain` in the reviewer's checkout (ignored files are excluded, as git always excludes them).
- **If anything changed:**
  - the review is recorded with a `reviewer_checkout_dirty` history event naming the paths;
  - the review's summary gains a line saying its checks ran on a modified checkout;
  - the checkout is reset to the reviewed head before the reviewer is parked or reused.
- **Severity:** that line is a fact for the person and the implementer, not a blocking finding. A clean checkout adds nothing.

**D5. A reviewer's request for Act is answered by the factory.** With verify there is nothing left a reviewer needs Act for. A `mode.request` from a factory reviewer is refused by the factory itself, with the reason "a reviewer cannot edit; run checks with your verify grant", so it never parks on a person. A reviewer's question to the person (`needs_input`) is unchanged.

**D6. The repository's review skill is for a person-led review, not a factory reviewer.**

- **What happened on 15 December:** #444's reviewer did as AGENTS.md says and loaded `.marshal/skills/marshal-reviewing-work.md`. That procedure is written for a lead reviewing a branch by hand:
  - split the review across `agent.run` children, one per area;
  - require each area's tests to run;
  - do the screenshot pass.

  Followed by a factory reviewer, each step parked on the person: first for Act, then for a child on another model.
- **The fix:** the skill's description and the AGENTS.md paragraph say they are for a review a person asks for, and that a factory reviewer follows its own prompt. The review prompt says the same in one sentence, so a reviewer that loads the skill anyway knows which one wins.

**D7. Every factory worker's children run on the approved model.**

- **Which model:** the approval's subagent settings already carry an optional model (`FactorySubagentSettings.Model`, for implementers and for reviewers). When it is set, children run on it. When it is empty, children run on the worker's own route.
- **Where it is enforced: when the child starts, not through consent.** A factory worker's `agent.run` that names any other model is refused before the child starts, with an error naming the model it may use, so the worker can retry on that one. This holds whatever the two models cost and whether or not their prices are known.
- **Why consent is not enough:** in the five hours before 15 December's 00:20Z, factory workers on strix started these children, and not one raised a consent request:
  - four on glm-5.3 from glm-5.3-flash;
  - one on deepseek-v4-pro from glm-5.3-flash (948k tokens in);
  - two on kimi-k3.1-pro from deepseek-v4.1-flash.

  deepseek-v4-pro and kimi-k3.1-pro are Ollama Cloud's most expensive tier and draw heavily on the plan's usage. The consent rule (`modelChangeNeedsConsent` in `internal/agent/subagent.go`) asks only when both prices are known and differ more than twofold. Most of these models carry no price on strix, so it never asked. The one that is priced, deepseek-v4-pro at 66/198 against glm-5.3-flash's 15/50, should have asked and did not.
- **Any consent request that still arrives** from a factory worker (a route the pin did not cover) is refused by the factory with the same reason, rather than parked on the person. On 15 December a reviewer asked for glm-5.4, at nine times glm-5.3-flash's price, and waited on the person for it.
- **The missed consent is a bug of its own.** It is found and fixed with this work, because a person's own session relies on that prompt.

## Out of scope

- Implementers' modes. They already run in Act. D7 applies to them; D1 to D6 do not.
- A verify grant for people's own sessions. The grant is general, but only the factory sets it for now. A settings switch can follow.
- Sandboxing test code. A test can still write anywhere its process can. D4 catches what lands in the checkout, and the lane's container or host isolation is unchanged.

## Plans

1. [The verify grant in the policy engine](plans/2026-12-15-01-verify-grant-plan.md)
2. [Factory reviewers run with verify](plans/2026-12-15-02-factory-reviewers-verify-plan.md), after plan 1 (D3 to D7, for reviewers)
3. [Every factory worker's children on the approved model](plans/2026-12-15-03-worker-children-model-plan.md), after plan 2 (D7, for implementers too, enforced when the child starts; and the missed consent)
