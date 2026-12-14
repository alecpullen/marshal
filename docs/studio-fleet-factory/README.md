# Marshal Studio: fleet manager and software factory planning

This is the full product planning archive developed with Alec on 10–11 November 2026, published on 12 November 2026. It covers the larger evolution of Marshal Studio beyond the initial bootstrap factory.

Start with the [design and decision record](design-notes.md), which distinguishes approved directions, proposals, deferred work and unresolved questions. The [journey map and gap inventory](journey-map.md) connects the flows. [Environment feasibility research](environment-feasibility.md) records the portable runtime direction and its unverified integration points.

## What a forge must offer

Whoever connects an instance — Marshal's own Gitea, or a customized Forgejo such
as NearArc's — needs to know what the factory asks of it. A repository declares
its forge as `github`, `gitea` or `forgejo`; the factory then probes the
instance and records what it reports.

**Required.** A repository that cannot do these is refused at preflight, with
the missing operation named:

- read a head's commit statuses — that is the CI evidence on this family;
- find a pull request by its head and base branches, and read one back;
- write a pull request's draft state; on Gitea and Forgejo that is the
  work-in-progress title prefix, so the instance must accept a title edit;
- merge a pull request guarded by the head commit it was reviewed at
  (`head_commit_id`). A merge with no such guard is refused, because the factory
  will not merge a pull request somebody else has pushed to.

**Optional.** Each one present is used; each one absent degrades one thing and
refuses nothing:

- a run's jobs, and a job's log — a failed check then carries the job's log, or
  the job's own page where that is all the instance serves;
- base retarget, so a dependent's pull request moves onto another base;
- branch delete, so an integration branch is retired rather than left behind;
- writing a pull request's description.

The instance's own API description (`swagger.v1.json`) decides this, not its
version, which is how a customized instance is met without an allowlist of
versions. An instance that serves no description is probed by trying the
read-only endpoints, where an answer is present and a 404 is absent. The answer
is recorded on the repository, read-only; a repository whose declared kind
disagrees with the instance keeps working and carries a notice naming the kind
to declare.

## Planning documents

- [Product design and decisions](design-notes.md): optional project factories within the fleet manager, conversational planning and handoff, forge/CI/review, mobile/PWA, notifications, environments, hosts and recovery.
- [Journey map](journey-map.md) and [high-resolution visual](screenshots/journey-map.png).
- [Environment feasibility](environment-feasibility.md): Dev Containers/Compose/native execution, OrbStack ARM64 and Podman considerations.
- [Workers and external planners](worker-and-planner-integration.md): mobile-friendly Studio planning, reusable worker roles, complementary ACP and MCP paths, project context and opt-in planner delegation; a future direction to validate and plan.
- [Active factory plan revisions](factory-plan-revisions-design.md): approved direction for assessing and delivering changes during work, with an approved [implementation specification](factory-plan-revisions-spec.md) and [plan](plans/2026-11-16-factory-plan-revisions-plan.md). Implemented on branch `factory-revisions`: the specification's implementation record states the delivered commits, the four end-to-end tests, the deviations and the runtime limits (the planner seam is not wired in `cmd/webbridge/main.go`, so production runs the unavailable planner and the user chooses `wait_safe`, `interrupt` or `hold`; `wait_safe` claims no delivery; a `delivered` receipt is the runtime accepting the input, never compliance), while the live planner/daemon round trip and the 390px and desktop browser walkthrough remain **untested**.
- [Cross-device factory working drafts](factory-working-drafts-design.md): approved autosave and conflict-resolution design, with an approved [implementation specification](factory-working-drafts-spec.md) and [plan](plans/2026-11-15-factory-working-drafts-plan.md). Implemented on branch `factory-working-drafts`: the plan's implementation record states the delivered commits, the deviations (store wiring in `NewServer`, the existing settings `ETag` reused as the conversion version, the editor hosted in `WorkingDrafts.svelte`) and the known limitations (single-user unexpired store, browser-evicted local data, uncertain conversions, and a real-device 390px walkthrough still owed).
- [MCP factory handoff](mcp-factory-handoff-design.md): approved client-independent handoff direction, with an approved [implementation specification](mcp-factory-handoff-spec.md) and [plan](plans/2026-11-15-mcp-factory-handoff-plan.md). Implemented on branch `mcp-factory-handoff`: the specification's implementation record states the delivered commits, the seven registered tools, the deviations (the `mcpProjectId` contract field, `WithAuthorizedMutationAuthority`, the `answerQuestion:delegated` capability and the 2 MiB `/mcp` envelope) and what remains untested, while the [compatibility report](mcp-factory-handoff-compatibility.md) records the `2025-06-18` Streamable HTTP transport, the per-client bearer-token setup with no OAuth enrolment, the three end-to-end tests, and that no live Claude Code session, no second MCP client and no browser walkthrough were run.
- [Claude ACP planner and worker boundary](claude-acp-worker-design.md): approved design for Studio-hosted planning and optional selected-edit handoff, with an approved [implementation plan](plans/2026-11-15-claude-acp-planner-plan.md).
- [Combined project and factory settings](project-factory-settings-ui-design.md): approved UI and live inheritance behavior for project agent defaults and factory overrides, with an approved [implementation plan](plans/2026-11-15-project-factory-settings-plan.md). Implemented on branch `project-factory-settings`: the design's implementation record states the shipped precedence, the native-versus-workspace policy and the conditional-write contract, and `scripts/e2e/run_browser_checks.sh` exercises the combined and handoff screens at desktop and phone widths.
- [Factory convergence](factory-convergence-design.md): draft design for review rounds that end. Only blocking and should-fix findings block readiness, a repair round's review checks the repair, the factory stops with `not_converging` when three reviews do not improve, and the person can accept an item with its known findings, listed on the pull request. Four plans: [severity gate](plans/2026-12-10-factory-convergence-1-severity-gate-plan.md), [repair reviews](plans/2026-12-10-factory-convergence-2-repair-reviews-plan.md), [stop and accept](plans/2026-12-10-factory-convergence-3-stop-and-accept-plan.md) and [Studio](plans/2026-12-10-factory-convergence-4-studio-plan.md).
- [Partial hand-back](design-notes.md#5-factory-review-and-repair-loop): how an implementer that commits part of the plan and names what remains is continued rather than stopped for a person. §5 records the fourth synthesis outcome (`partial`, with `remaining`), the continuation of the same session in a new round against the allowance, the two `no_progress` stops (no new commit, or the same remaining list twice), the `exhausted` decision that carries the list, that publishing waits for the finished turn, and the `handed_back` and `continued` history kinds with the status's `continuing` count. Implemented across `internal/agent`'s synthesizer, the bridge's report reading and controller, and the Studio's status line; unit tests plus `TestFactoryEndToEndPartialHandBack` cover it.
- [Studio-side factory report synthesis](factory-report-synthesis-design.md): approved direction (Mode A on the item's implementer model) so factory workers finish in plain markdown and the Studio/bridge always synthesizes and stamps the canonical `FactoryReport` JSON through `host/synthesize_report`. Three plans: [engine and ACP RPC](plans/2026-12-12-factory-report-synthesis-1-engine-and-acp-plan.md), [bridge wiring and recovery](plans/2026-12-12-factory-report-synthesis-2-bridge-wiring-plan.md), and [plain-markdown prompts cutover](plans/2026-12-12-factory-report-synthesis-3-markdown-prompts-plan.md).
- [Initial bootstrap scope](bootstrap-factory-scope.md) and [source compatibility assessment](bootstrap-compatibility.md).
- [Original bootstrap design draft](bootstrap-factory-design.md) and [original implementation plan](bootstrap-factory-plan.md).
- [Earlier exploration overview](early-exploration-readme.md), retained as historical context; the decision record takes precedence over its older open-question lists.

## Active specification

- [Multi-host factory, plan 1: checkouts are reclaimed](../../docs/marshal-factory/3985f4a62ab373b09875a91306df76aa/plan.md): the first slice of [the multi-host factory design](../../docs/marshal-factory/3985f4a62ab373b09875a91306df76aa/spec.md) (H8). A closed or discarded item's checkouts are reclaimed after a host grace — the `retire` effect kind, one worker per pass, idempotent, with the worker kept in the journal so its transcript still reads from the project's database. Each host also keeps a free-space floor below which no new factory worker starts, and `GET /api/disk` reports what the factory's checkouts use (live and awaiting retirement) beside that floor and the host's free space. The grace is measured from the closure the journal already records, so a host that kept its finished items' checkouts before this change reclaims them on its first pass.
- [Existing-project connection and read-only discovery](existing-project-discovery-spec.md): the design output for gap 1 of the journey map, and the first slice taken from this archive. It states the approved behaviour as requirements, records the served `POST /api/repos/{id}/discover` contract in §5 with the ten capability keys, five states, status boundary and read-only guarantees, and lists the questions still open. The specification's implementation record lists the commits and acceptance gates.
- [Existing-project read-only discovery implementation plan](plans/2026-11-12-existing-project-discovery-plan.md): the reconciled, test-first execution plan for the first slice. It freezes the HTTP/report contract, capability taxonomy, read-only guarantees, task boundaries, verification gates, and draft-PR review policy.
- [Project factory defaults and per-handoff overrides](project-factory-defaults-spec.md): the design output for gap 2 of the journey map. It turns the approved "configuration can supply defaults and individual handoffs can override them" decision into a concrete contract: which fields are inheritable, how an override is expressed, when the resolved configuration is snapshotted, and why adopting independent work into a factory is deferred to the daemon track.
- [Narrated engineering report in the pull request description](factory-narration-spec.md): the design output for the remaining approved §6 forge-experience behaviour. It turns "Preferred narration is an engineer's technical reasoning, not merely a concise summary" into a concrete contract: the narration sections, what the implementer must produce, how the description is composed and published, and which §6 proposals stay out of scope.
- [Preview and test-environment capability discovery](preview-environment-discovery-spec.md): the design output for the provider-capability discovery the narration slice left open. It records what GitHub, Gitea/Forgejo and GitLab actually expose — read from the providers' own published API descriptions — and turns it into a read-only, per-instance and per-credential report of a repository's deployment environments, deployments and their provider-reported status and revision. It is served as `GET /api/repos/{id}/preview-environments`: three ordered capability keys, the discovery contract's five states and its contextual classifier, and the provider's own values verbatim. The pull-request presentation of those links stays out of scope: that is the proposal, not the agreed part.
- [Preview and test-environment links in the PR experience](preview-environment-links-spec.md): the design output that closes the discovery slice's open question — where the discovered links appear, and against which revision. It fixes the `## Preview and test environments` section the factory writes into a ready pull request and the live card on the studio work item, the case-insensitive revision badge, the labelled commit-status links, the bounds and rendering-safety rules, and it records the delivery and its acceptance gates.
- [Preview and test-environment links implementation plan](plans/2026-11-15-preview-environment-links-plan.md): the test-first execution plan for that slice, with the renderer's contracts, the `previewSource` seam, the studio fetch and the acceptance gates.
- [Studio UI/UX alignment: fleet manager and software factory](studio-uiux-alignment-design.md): the implemented Fleet-first Studio redesign. The design fixes the route contract, the Fleet projection and its section order, responsive navigation at phone/tablet/desktop widths, state ownership for the fleet and factory stores, the accessibility and browser-evidence rules, and three delivery slices with file ownership. §16 holds the per-slice implementation records — commits, browser results, test counts, screenshot locations and known baseline failures — and all three slices are implemented on branch `feat/studio-uiux-alignment` and verified in browsers.
- [Studio UI/UX alignment implementation plan](plans/2026-11-15-studio-uiux-alignment-plan.md): the approved task-by-task execution plan that delivered that redesign, from the route contract through the Fleet home, shared factory state, navigation, the project factory, handoff, and browser verification.

### Implementation status

This redesign is delivered, not pending. Each slice's evidence is in §16 of the design.

- **Slice 1 — Fleet home and responsive navigation: implemented and verified in browsers.** Browser checks at desktop 1440×900, tablet 768×1024 and phone 390×844: 63 cases, 54 pass, 9 fail, the 9 being the known baseline below. All 45 new cases pass at all three widths; the Fleet axe scan passes in both themes at every width and asserts no horizontal overflow, pinning the two palette defects it surfaced in `web/ui/src/app.css` and `web/ui/src/lib/ui/Button.svelte` until that palette is fixed. Screenshots, copied to the gitignored `.docs-archive/studio-uiux/`: `fleet-desktop.png`, `fleet-tablet.png`, `fleet-phone.png`.
- **Slice 2 — project factory dashboard and handoff: implemented and verified in browsers.** Same suite, same three widths: 99 cases, 87 pass, 12 fail on the run before a stale case was repaired — the 9 baseline cases plus one stale assertion in `project-settings.pw.ts` that task 15 updated in place. That repair returned the suite to the 9-case baseline, which is the state slice 3 inherits. All 36 slice-2 cases pass at every width, alongside a manual 200% browser-zoom smoke check of the factory and handoff. Screenshots: `factory-desktop.png`, `factory-phone.png`, `handoff-desktop.png`, `handoff-phone.png`, `draft-phone.png`.
- **Slice 3 — execution, decisions and recovery, CI-first review, and agent return paths: implemented and verified in browsers.** Same suite: 150 cases, 139 pass, 2 skip, 9 fail, the 9 being the same baseline and the 2 skips the 200% zoom case at the two widths it does not measure. All 17 slice-3 cases pass, with the zoom case asserted at desktop and skipped at the other two widths. Screenshots: `execution-desktop.png`, `execution-phone.png`, `decision-phone.png`, `recovery-desktop.png`, `ready-review-desktop.png`, `ready-review-phone.png`.

Unit and type baselines are unchanged across the redesign: as the last slice records, `npm test` reports 1154 passing and `npm run check` the same 5 errors and 1 warning in the same 6 files as before it.

**Known baseline browser failures.** Three `project settings` cases — `role overrides follow the agent default independently and reset`, `a stale save warns, keeps the edit, and offers reload`, and `unsaved edits are confirmed before in-app navigation` — fail at all three viewports because the credential-free fixture bridge serves no model profiles, so the "Model profile" select offers no `gamma` option. They are pre-existing, reproduced at the base commit `f42a7c59` at the two widths that existed then, and recorded in §16. No other case fails.

**What the browser evidence proves.** The mocked-presentation cases answer the fleet, inbox, project factory, handoff and session reads from Playwright fixtures. They are evidence about rendering and navigation only — never live agent execution, a real session event, or a factory state the bridge accepted or persisted. The isolated fixture bridge has no forge credential, and `factoryAPI.preflight` requires one for a repository whose forge supports what the factory needs (observe CI, find, read and draft a pull request, and merge one guarded by its reviewed head), so no create, approval, retry or recovery reaches the bridge in any case.

**Planned, not implemented.** The planning workspace, voice capture, the extensible workflow editor, host management, richer connection and environment flows, merge, and cross-device continuity remain product direction. They are reachable in the Studio UI as roadmap pages, which a real-bridge browser case asserts are planned and read-only; appearing there is not the same as being implemented.

## Visual explorations

The decision record links all approved and exploratory screens to their standalone HTML and high-resolution screenshots. These cover voice planning, narrated PR inspection, fleet/factory dashboards, work items, handoff, execution, human decisions, ready review, stalled-work recovery, agent/environment setup, hosts and disconnection, new/existing project onboarding, and the extensible workflow editor.

View PNGs directly on GitHub. HTML files are interactive throwaway studies using illustrative data; opening them locally or serving this directory can exercise their simulated controls. They do not connect to live agents, providers, repositories or services. Some use browser localStorage for local drafts. The factory dashboard screenshot still contains the purple workflow strip rejected in discussion; the decision record explicitly supersedes that detail.

## Relationship to the bootstrap implementation

[PR #57](https://github.com/alecpullen/marshal/pull/57) implements the narrowly scoped first factory loop. Its docs/bootstrap-factory documents describe the implementation and its current acceptance limits. Bootstrap documents preserved here are the original planning drafts; their draft-status wording records their historical state and is not a claim that implementation has not since occurred.

The broad design is a product direction, not a promise that every described feature is implemented or an instruction to build the entire vision before using the bootstrap loop. No new mockups or product decisions were introduced when preparing this archive. Source snapshots, temporary tooling, execution ledgers, credentials and implementation review artifacts are excluded.
