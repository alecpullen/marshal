# Marshal as Factory supervisor

The approved [interactive reference](https://marshal-supervisor-studio-578.smartazure128.chatgpt.site) illustrates four states of Studio's existing `/marshal` destination. Access is private. All worker instructions and fixture data needed to reproduce those states are here. The prototype's numbers, replies, host names, PR states and buttons are illustrative. The implementation uses the current daemon's evidence and authority.

## What the operator should be able to do

1. Ask what is holding up the queue, read the answer alongside current capacity and open the affected work without losing the conversation.
2. Review nine proposed drafts, understand their dependencies, approve the intended set, and see exactly which commands succeeded.
3. Inspect a failed check and downstream work alongside the responsible worker's read-only transcript. Carry that context back to Marshal for investigation.
4. Start a scoped conversation or resume a previous one. Nothing is dispatched merely by opening a view, attaching a reference or choosing a starter.

## D1 · One conversation, one panel

Keep Studio's navigation. Under Marshal, expose New conversation and the host's recent conversations with a clear current selection. Reuse the existing host-qualified task and draft routes, back behavior and remembered selection. Leave the global Overview, Needs you and Pull requests destinations intact. Use a history picker where navigation is collapsed.

At 1440×900 target about 240 px navigation, a flexible conversation with up to 720 px readable text and a 390–405 px panel. At 1280×800 keep the conversation and operational summary visible. Use Studio's tokens, density preferences and responsive breakpoints. Compress navigation first. At phone width use one dismissible sheet with drill-in and Back, never two overlaid sheets. Restore the initiating control, draft and reading anchor. Keep a compact attention and capacity strip above the composer when the panel is hidden.

The header holds task title, serving host, recorded scope, connection state, Permissions and the panel toggle. Move existing stacked access, scope, attention, remote assignment and handoff bands into these surfaces. Preserve handoff results, source links and retries. Reserve the center for the shared Transcript, inline work references and ThreadComposer. Reuse session supervision's density, grouping, folding, find, follow, plan and child behavior where available. No fork of Transcript. Distinguish interrupting the current response from stopping the coordinated task. The latter explains which owned submissions and workers are affected and which linked conversations remain independent. Keep stopping pending until acknowledged.

## D2 · Three panel views

**Overview** starts with the coordinator's own current plan and investigative agents only while active. Allow reopening completed work. Then show Needs you, Factory, Marshal's work and Hosts. Group by urgency without hiding an unanswered question. Show the source, why it matters, age, host and supported destination. Count distinct requests, never duplicates of an assignment. Factory totals for running, queued, blocked and in review use the same definitions as the Floor. A blocked subset need not be additive. Show occupied versus known lanes, with per-host breakdown. Keep other data visible if a source fails. Show a timestamp and missing coverage. Only a complete fresh read can say all clear.

**Work** separates this conversation's owned assignments, observed links and verified submissions from other Factory work in scope. Show title, state, owner, completion evidence, blockers and progress. Expand by submission and inspect a plan, its prerequisites and what it unlocks. All, Ready and Waiting filter the displayed list only. Distinguish no dependencies, approved, queued, runnable, worker started and completed. Use the scheduler's readiness when available. Do not predict dispatch or merge requirements from topology. Single items and ungrouped work remain reachable.

**Activity** shows timestamped assignment changes, authoritative Factory and PR events, approvals, questions and recovery outcomes. Link to source or show a noninteractive row with a reason. Keep routine updates out of chat. Mark incomplete history. Changing tabs preserves selection and scroll. A historical message remains historical even when a referenced card has fresh status.

## D3 · Scope, references and replies

On an empty destination show “What should we work on?”, project/host picker, starter prompts and recent tasks. Existing tasks show their recorded scope. Changing it opens a new draft after explicit choice. An all-projects read is limited to verified accessible sources and never expands a task's authority. Before first send show the serving daemon and actual selected targets. Keep host identity separate from alias and project ID. Preserve the current first-send request key across ambiguous retries.

Let people attach projects, hosts, items, submissions, PRs, checks and worker/session links from a picker or Discuss with Marshal. Reuse the Floor's Ask Marshal route. Show removable chips and preview exactly what will be sent. Never auto-send. Exclude hidden resources and secrets. A reference is context, never consent. The agent may discuss a plan without creating it. Render an actionable proposal only for recorded drafts. Do not execute text parsed from an assistant message. Keep discussion possible when no action is available.

## D4 · Authority and evidence

The signed-in operator's available actions and the coordinator's effective access are distinct. Show grants and their origins in the existing read-only Permissions view. Honor person-only decisions, linked versus owned work and host denials. A review names exact host, project, targets, versions, consequences and current conflicts. Re-read before acting. A stale selection requires renewed review. Use existing command routes and receipt semantics. A changed title or similarly named object never retargets an action.

Use approveTogether's per-item, prerequisites-first sequence. Show each result and retain the untouched remainder after refusal. The design's “Approve all 9” means approving the reviewed set, without a promise of atomicity or immediate starts. A CI rerun requires a capability scoped to that failed check and revision. On the audited base, offer the check's source and Discuss with Marshal. A separate Factory retry requires its own eligible decision. Assignment retry, dispatching a fix, rerunning CI and reconciling an uncertain result have different effects.

## D5 · Sources and boundaries on main at b3b1d41ab

| Existing source | Design consequence |
| --- | --- |
| MarshalPlace and _MarshalRegion in app/lib/src/ui/marshal/marshal_place.dart and ui/shell/shell.dart | A real coordinator transcript and composer already exist. Keep their lifetime independent of panel rebuilds. |
| MarshalModel, MarshalRead, MarshalTarget and MarshalAssignment in app/lib/src/model/marshal_model.dart | Task selection, attention, ID-based dispatch, remote freshness, idempotent creation and stopping already have owners. Attention is task-scoped. Do not create a dummy task for entry statistics. |
| web/bridge/contract/coordinator.go and marshalaccess.go | Intake ID, assignment ID and Factory submission ID are different. An assignment can observe an existing thread. A session's effective grants can differ from project defaults. |
| web/bridge/contract/factory.go and web/bridge/factory_item_summary.go | Group by submission identity. FactoryEvent provenance can name a session. A lightweight summary may omit that history. Keep unattributed work separate. |
| FactoryStore, QueueModel, InboxModel, PullsModel and AuditLogModel in app/lib/src/model | Reuse existing reads, freshness, commands and subscriptions. No independent fleet polling, repeated worker streams, unrestricted audit feed or new write privilege. |
| docs/studio-supervision in PR #578 | The shared session UI is planned separately. Merging its design alone does not deliver the widgets. See the integration gate below. |

## D6 · Acceptance fixture

Use a synthetic check-in across four accessible projects on two daemons. Five lanes are busy out of eight (4/5 and 1/3). Include a blocked PR, an approval group and one worker clarification. Make the same host-local item ID occur on both hosts. Include one observed link, a failed owned assignment and an attention read with one unreachable source. The latter variant must lose the all-clear claim and show last evidence.

The Studio example uses the nine transcript plans from PR #578. Fixture edges are 01→03, 02→05, 03→05, 04→05, 05→06, 06→07, 07→08 and 08→09. Three drafts have no predecessors. The separate controller recovery example has a failing check on PR #559 and two dependent items. Do not infer any relationship between these examples. Include a partial approval, host outage, late response after switching tasks, a phone with keyboard open and a stopped task. Never contact the example hosts or live PRs.

## Delivery

See the [Factory intake sheet](README.md) for run order. Scope covers the four approved scenarios. Persistent monitoring rules, arbitrary forge writes, scheduling changes, a new PR importer and a replacement for the Floor are outside this delivery.
