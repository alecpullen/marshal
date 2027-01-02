# Studio session supervision

Approved interaction design • 18 December 2026 • audit of main at `b3b1d41ab`

Someone returning to a session should see what the parent is waiting for, which step is active, who is working and whether they need to intervene without scrolling back. The [interactive reference](https://marshal-transcript-review-563x.smartazure128.chatgpt.site) is private to the owner. This document and the plans contain the requirements for workers without access. All example activity is illustrative.

## D1 · Layout and focus

Keep Studio navigation, session title, host and terminal state. At laptop width keep the transcript central and dock Overview on the right. Use the approved density as a target at 1440 px (about 230 px navigation, 390 px inspector, 720 px readable text maximum, 15 px prose with 1.6 line spacing, 12–13 px secondary text). Use Ember tokens and existing layout breakpoints. A narrow window uses the inspector sheet and keeps a single conversation readable. Collapse navigation before squeezing the conversation. At 390 px show the active step and agent count even when descriptions truncate. Give full text to assistive technology and in the expanded view.

Overview opens first for sessions and agent conversations. Its order is Work plan, Subagents, Session. Keep the separate Factory work item tabs and plan handoff intact. Respect explicit deep links, pinned selections, width controls and keyboard navigation. Changes, Files, Terminal, Preview and Inspect appear only where supported. An empty diff requires a successful read. Keep Inspect failures inside Inspect, preserve last good detail as stale, and offer retry with technical details. Opening a child never silently redirects a parent action.

## D2 · Work plan

The conversation's todo list is read-only. It is distinct from a submitted Factory plan. Show completed count and segmented progress, with one segment per step for short lists and a compact bar for long lists. Only completed work fills progress. Use a check for done, a labelled active marker for in progress, an open circle for pending and explicit text for any other reported status. Show a four-row window including the current step and upcoming work. For a pending-only list say “Next”. Keep all active steps accessible. Show “View all 9 steps” for the example. Wrapping descriptions, elapsed time and first-beat links belong in the expanded view. A missing link is plain text. Preserve the reading position on return.

Hide absent or cleared plans. A summary-only source may show counts and the current label without invented rows. Idle unfinished work remains available. Automatically fold a fully completed list to one expandable summary. Preserve manual expansion across refreshes. A stale plan is a maintenance signal, independent of child health. Only show the reported stale state and age. Never bind an agent to a step by matching prose, timing or position. Without explicit association show the team at session level outside step details.

## D3 · Team and controls

Always expose the running count and a path to the list, including when the dock is closed. Count running children separately from jobs and finished children. Rows show ID, assignment, labelled status, latest narration or current tool, elapsed time and available route details. Keep stable order within attention, running and terminal sections. Retain evidenced completions and reports. Report access is independent of drill access. Never claim an outcome from silence.

Open a readable child beside the parent, with its own plan, messages and controls. Expand to the routed full page with parent breadcrumb. Back restores selection, drafts, focus and scroll. Show a child-specific target such as “Steer #10 · Studio UI/UX”. Parent composer always targets the parent. Respect existing stop confirmation, request permissions and acknowledgement states. No action for a released, historical or unsupported target. A reported error or pending approval remains visible when tools are folded.

## D4 · Transcript and progress

Distinguish user input, steering, agent prose, activity and diagnostics. Use restrained user surfaces, normal Markdown prose and monospace for technical values. Replace prominent turn numbers and repeated tool/result descriptions with compact summaries. Keep exact details accessible. Conversation mode keeps messages, decisions, reports, important outcomes and risks. Activity defaults to collapsible groups. Detailed reveals every recorded operation and timing. Group consecutive compatible calls within a beat only, never across steering, warnings, decisions, agent changes or asynchronous completions. Group launches by stable child ID. Represent a steering interruption neutrally. Keep the loss of rollback protection visible even when repeated snapshot failures are collapsed.

Keep a compact step and activity strip above the composer independent of the inspector. Prioritize action needed, connectivity, current work, then explicit waiting. Running children alone do not prove a parent is waiting. Hide idle activity. Distinguish step ordinal from completed count. Show context estimate and capacity when known, otherwise a reported percentage or no meter. Keep model, provider, mode, elapsed time and attached terminal state when known. Preserve tool inspection, find, selection, keyboard browsing, approvals and stop. Reading older content suspends following. Offer jump to live with unseen activity count. Opening details, searching or changing agent never steals scroll.

## D5 · Persistence and reuse

Use the same rendering and projection for ordinary sessions, agent threads, live Factory workers, selected children and parked transcripts. Read-only surfaces need no composer. Preserve available plan, reports, timings and outcomes on reopen from recorded data. Detached snapshots never tick or imply currently running work. Missing evidence stays unknown. No new retention of raw prompts or tool output. No changes to scheduling, todo mutation, TUI layout or Factory policy.

## Source audit

| Evidence on main | Consequence |
| --- | --- |
| `internal/viewmodel/band.go` BandOf and `wire.go` ProjectBand emit the shared TUI data. `internal/acp/stack.go` diffs a separate band node. `web/bridge/contract/stack.go` WireTask includes status, timestamps, workMs and ref. | Read StackStore.node('band') even though roots omit it. StackStore._collect preserves it. The todos flag gates live pinning only. Tasks survive idle and completion where retained. No new plan endpoint. |
| `internal/app/session/todostale.go` requires busy, active work, five minutes and eight responses. | Render stale and staleSince or staleAgeMs. An unchanged timestamp alone cannot mark a plan stale. |
| `internal/acp/todos_update.go` and `web/bridge/contract/stream.go` expose summaries. `app/lib/src/model/fleet_store.dart` consumes deltas. `thread_ref.dart` threadFor carries them, threadOfSession only has SessionRow. | Fleet rows and terminal-attached project sessions differ. Test both. Explicit zero and empty updates clear old summaries. |
| Band entities include sub:N references and jobs. Tool launches and WireCompletion carry child IDs. WorkerSubagent includes route, headline and drillability. `internal/acp/service/runs.go` SubagentsOf holds that evidence for live sessions. | Merge using scoped numeric identity. Add bounded summary fields on the session stack for missing ordinary-session detail. Never open every child stream to populate rows. |
| `internal/acp/turn.go` builds pack estimates. `web/bridge/fleetevents.go` reduces usage to a percentage. | Supply optional estimates on the stack. Do not invert rounded percentages. |
| `app/lib/main.dart` already supplies openSession for session Inspect. `inspect_model.dart` retries 404 once. `thread_inspector_models.dart` eagerly loads changes and last request. `inspector_state.dart` offers sessions only Inspect. | The screenshot proves a visible error, not its cause. Test open ordering, unrelated 404s and missing request history separately. |
| `app/lib/src/ui/thread/transcript.dart` links tool starts. `child_thread_model.dart` reads launches and completions. `ui/floor/parked_transcript_body.dart` uses Transcript. | Extend these paths. No parallel transcript renderer or independent child command transport. |

## Factory intake

One work item per linked file. Set the predecessor edges in Factory when drafting. Task dependencies inside each file are sequential. Merge predecessors before dispatch and use the merged source for downstream tasks. Each row can be verified on its own branch.

| Plan | Requires | Acceptance |
| --- | --- | --- |
| [01 Session evidence](plans/01-session-evidence.md) | — | A plain session exposes child details and context without opening child streams. |
| [02 Inspect recovery](plans/02-inspect-recovery.md) | — | A failed detail read can recover independently. |
| [03 Shared model](plans/03-shared-model.md) | 01 | Plan and roster survive updates, clears and replay correctly. |
| [04 Transcript](plans/04-transcript.md) | — | Three detail levels preserve event order and actions. |
| [05 Overview](plans/05-overview.md) | 02, 03, 04 | Dock and sheet show live plan and five agents. |
| [06 Child inspection](plans/06-child-inspection.md) | 05 | Side view and full page keep control targets separate. |
| [07 Progress and navigation](plans/07-progress.md) | 06 | Compact supervision, receipts, search and follow work together. |
| [08 Factory and history](plans/08-history.md) | 07 | Live and parked workers share the same presentation. |
| [09 Acceptance](plans/09-acceptance.md) | 08 | Rendered reference cases and interaction tests pass. |

01, 02 and 04 can start together. 03 can follow 01 while the others finish. The later sequence serializes shared shell and screen edits. Visual checks belong in each UI change as well as the final pass.
