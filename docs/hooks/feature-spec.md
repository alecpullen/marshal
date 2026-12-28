# Marshal hooks: programmable agent lifecycle and completion checks

Status: design approved, written specification awaiting review. This describes the target release, not the current CLI.

## 1. Scope and decisions

A user who edits code with a fresh installation should get one reminder if the agent tries to finish without checking its work. A developer should be able to add a repository-specific check without changing the agent or installing an SDK. Both use the same event and decision contract.

Today `internal/hooks` runs external `pre_tool_use` and `turn_end` commands. The runner keeps the last continuation message. `internal/agent/progress.go` and `runner.go` also handle missing verification outside that mechanism. A failed test counts as an attempt. Keep that distinction, move the reminder into the registry and give all completion hooks one shared budget.

Use native Go handlers for built-ins and external commands for custom hooks. Native checks can read existing evidence without process startup, a scripting runtime or inference. Developers can inspect and disable a native handler but cannot replace its implementation through configuration. Bundled scripts would add interpreter dependencies to default behaviour. A general extension runtime would duplicate plugin work.

The agent owns observation and emits events. The engine owns registration, effective configuration, matching, dispatch, aggregation and activity. The agent applies the decision once. Clients render agent-owned state. Adding another built-in for an existing event must not require an agent-loop branch.

Disabling all hooks leaves observation, file tracking, cancellation, permissions, trust, sandboxing, hard limits and factory gates intact. No optional hook can grant privileges or overturn a mandatory denial.

## 2. Evidence and the default collection

Keep one ordered record per turn, independent of hook toggles. Project the existing progress classifier into this record, retaining outstanding failures even if the recent tool history rolls over. Record step, tool, known changed paths, check identity, safe display command, directory, outcome, duration and exit code when known. Keep unknown values distinct from zero, success and an empty set. Isolate concurrent sessions and subagents.

- Count successful known mutations using the existing file and shell mutation rules. A failed edit, read or unrelated command does not arm the reminder. Include observed hook writes in changes, snapshots, diffs, rollback and stale-read detection. Refresh affected file state and tell the agent about changes it did not make. Do not recursively dispatch hooks for hook actions.
- Recognise `test.run` and verification-shaped `shell.run` using the existing patterns, excluding dry runs. Folded edit diagnostics do not count. A completed pass or failure counts as an attempt. A denied, cancelled or never-started check does not. Record incomplete checks separately.
- Match checks by tool, exact command or canonical structured arguments, canonical working directory and execution context (host/workspace and explicit environment overrides). Keep sensitive identity inputs private. Compare before display redaction. If identity is uncertain, do not clear a failure. Only a later success for that identity supersedes it. Keep the history. A successful vet, formatter or broader test command cannot clear a different failing test.
- Track freshness separately: an attempt must follow the latest known change. Show outstanding failures even when checks are stale. Failure before edits is evidence, not proof the agent introduced it.

Summary priority: `failed` for outstanding failures, `unverified` for changes without a fresh attempt or uncertain freshness, `passed` for completed successful checks with no outstanding failure or later change, otherwise `not_applicable`. Show incomplete checks as such. Say “Checks passed”, not “Implementation correct”. Render the summary beside the answer with expandable check history, superseded results, changes since the last check and hook interventions. Preserve it with the turn across reconnects.

| Built-in ID | Trigger at proposed completion | Action |
|---|---|---|
| `verification-reminder` | Known changes without a subsequent completed check | Ask for a relevant check or an explanation of why it cannot run. |
| `unresolved-verification-failures` | At least one outstanding failed check | Identify the checks and ask the agent to address or report them. |

Both are default-on, corrective, independently togglable and fail open with a diagnostic. Neither runs commands, edits files, reads the answer for meaning, scans the repository or calls a model. Each can request work once per turn. A failed check after an edit triggers only the second. A later edit can make both applicable. Read-only research without failures triggers neither.

Register ID, display name, description, category, event, behaviour (advisory, corrective, automation or enforcement), default, settings schema, command/write capabilities, failure policy, intervention limit and activation/silence conditions alongside each handler. Use this metadata for validation, clients and documentation. Only compiled handlers get native trust. Default-on additions require a demonstrated failure mode, positive and negative tests, deterministic decisions, low false-positive risk, bounded intervention and negligible idle cost. Benchmark the no-op path. Keep command-running or file-changing automations opt-in.

## 3. Configuration and resolution

Global definitions live in the user config (`~/.config/marshal/config.toml` by default), shared definitions in `.marshal/config.toml`. Respect existing directory overrides. Scripts may live in the corresponding `hooks/` directory. Discovery never executes or registers a file by its presence.

```toml
# User configuration
[hooks]
enabled = true
max_continuations = 1
visibility = "normal"

[hooks.builtin.verification-reminder]
enabled = true

[hooks.builtin.unresolved-verification-failures]
enabled = true
```

```toml
# Project configuration
[[hooks.entries]]
id = "format-go"
name = "Format Go files"
description = "Format the edited Go source."
event = "post_tool_use"
matcher = "file.edit|file.write"
paths = ["**/*.go"]
exclude = ["vendor/**"]
command = ".marshal/hooks/format.sh"
timeout_ms = 3000
enabled = true
data_access = "summary"
on_error = "warn"

[[hooks.entries]]
id = "check-contract"
event = "turn_end"
command = ".marshal/hooks/check-contract.py"
on_error = "block"
```

- Global `enabled` is a master switch (default true). Only the user can set visibility and the shared limit (integer 1 through 5, default 1). Ignore project attempts with a diagnostic. Reject invalid edits without losing the last valid saved configuration. Both initial built-ins expose `enabled` only.
- Resolve built-in defaults, trusted shared preferences, explicit user settings, then personal project overrides, in that order. The master switch and trust restrictions win. A personal override changes enablement, never the definition or approval. Offer global, shared project and personal project scopes where applicable. Do not edit tracked files for personal choices.
- Keep global and project entry lists separate. Identity is `(source, id)` within the executing user and project context. IDs are nonempty ASCII letters, digits, dots, underscores or hyphens. Reject same-source duplicates and keep invalid entries visible but inactive. Require event and nonempty command. Default name to ID, description to empty, enabled to true, timeout to 5000 ms. Accept positive integer timeouts. New entries receive explicit IDs.
- Match event first, then tool and paths before launching anything. Tool matchers retain `filepath.Match`, empty or `*` for all, and the `file.write_patch` alias for `file.edit`. Support `|` alternatives, not regular expressions. Match paths against workspace-relative slash-separated names, with `**` matching zero or more directory levels. Exclusion wins per path. Run once if any known path qualifies. Without filters no path is required. With filters unknown paths do not match. Use proposed targets before execution, effective targets and known changes afterwards, turn changes at completion. No tool matcher at completion.
- Default `on_error` to `warn`; explicit per-entry policy wins over legacy source-local `hooks.fail_closed`. Reject `block` on post events. Never let a project weaken a global policy. Surface malformed patterns, unknown events, unsupported settings and invalid policy combinations before execution.

## 4. Event contract v1

Native handlers receive typed data. External commands receive one UTF-8 JSON object on stdin. Keep existing field names. Common fields are `version: 1`, `event`, `session_id`, `turn_index` and `work_dir` (omit unavailable context). Consumers ignore additive fields. Incompatible changes require a new version.

| Event | Timing and payload | Permitted results beyond pass and feedback |
|---|---|---|
| `pre_tool_use` | Proposed `tool_name`, `args`, before dispatch | Rewrite arguments, block call, halt run |
| `post_tool_use` | Successful execution, effective tool and arguments, `result` | None |
| `post_tool_use_failure` | Failed execution, effective tool and arguments, `result` including available error and exit code | None |
| `turn_end` | Proposed answer before acceptance, `changes`, `verification`, `continuation` | Request continuation |

Emit one post event per executed tool, not for a pre-dispatch refusal. Cancellation stops dispatch. Post feedback cannot replace a tool result or undo success.

```json
{
  "version": 1, "event": "post_tool_use", "session_id": "s1", "turn_index": 4,
  "work_dir": "/projects/app", "tool_name": "file.edit",
  "args": {"path": "internal/agent/runner.go"},
  "result": {"success": true, "duration_ms": 12, "modified_files": ["internal/agent/runner.go"]}
}
```

```json
{
  "version": 1, "event": "turn_end", "session_id": "s1", "turn_index": 4,
  "work_dir": "/projects/app",
  "changes": {"modified_files": ["internal/agent/runner.go"], "last_step": 12},
  "verification": {
    "status": "failed", "after_last_edit": true,
    "checks": [{"command": "go test ./internal/agent", "step": 14, "outcome": "failed", "exit_code": 1, "outstanding": true}]
  },
  "continuation": {"used": 0, "limit": 1}
}
```

`data_access = "summary"` supplies the fields shown, restricting arguments to known paths and using redacted command/error summaries. `full` adds effective argument bodies, available tool output (`result.output`) or the proposed answer (`proposed_response`) as applicable. Default new entries to summary. Require full for argument rewrites. Approval displays the selected access. Never send the entire transcript, credentials store or inherited secret environment. Apply existing redaction to diagnostics and display. Payload selection does not isolate a process from files it can read.

Exit zero with empty stdout or `{}` means pass. Otherwise return one JSON object. Stderr is diagnostic, never a decision. Examples, one response per invocation:

```jsonl
{"message":"Check API compatibility."}
{"decision":"allow","rewrite":{"path":"src/new.go","content":"package src\n"}}
{"decision":"block","reason":"Edit the schema instead."}
{"decision":"halt","reason":"Stop this run."}
{"continue":true,"message":"Regenerate the Dart bindings or explain why you cannot."}
```

Omitted decision means `allow`. Rewrite replaces the entire argument object, never the tool name. Require a reason for denial and a message for continuation. Unknown decisions, incompatible combinations, wrong types and out-of-event actions are execution errors. A completion finding asks for work, not a permanent veto. A required completion command that cannot execute blocks acceptance under §6.

## 5. Dispatch and feedback

1. Resolve trust and configuration. Run native handlers in registry order, global entries in file order, then project entries in file order. Match each remaining handler against current arguments. Validate rewrites and reapply mandatory policy and permissions to the final call. Stop on block or halt. No later hook can erase a denial.
2. Accumulate distinct findings with source attribution in order. Attach tool feedback beside the actual result. Label it as harness feedback, never as a user request. Use the working-state tail, not the stable prompt prefix or historical messages. Silent passes add no model context.
3. At completion evaluate all applicable checks, including enforcement when the budget is exhausted. A required execution failure takes precedence. Otherwise combine corrective requests into one message, including relevant advisory feedback. Advice alone does not start inference. Spend one shared unit only when dispatching a continuation. Mark participating built-ins spent then, not when a draft is blocked.
4. Reevaluate on each new proposed completion. Custom requests can use the remaining budget. When spent, accept with visible outstanding evidence and unmet requests unless enforcement prevents acceptance. Retain findings even when a built-in cannot intervene again. Retry, reconnect and compaction never reset the turn budget. Hard execution and context limits prevail.

Limit combined model feedback to 4 KiB per event. Deduplicate, preserve blocking reasons first, truncate on UTF-8 boundaries and indicate omitted detail. Do not truncate a decision into a different action. Coalesce repeated user warnings by hook and cause.

## 6. Failures and recovery

A valid negative finding is a successful hook execution. Missing executable, launch failure, timeout, crash, nonzero exit, malformed or oversized response and invalid actions are execution errors. Capture at most 64 KiB per stream per invocation. Reject oversized stdout without parsing a prefix. Bound and mark truncated stderr. Drain streams concurrently, cancel descendants and retain bounded wait/cleanup. User cancellation overrides policy and stops work without a reminder or retry.

| Policy | Before tool | After success or failure | Completion |
|---|---|---|---|
| `warn` | Warn and proceed | Warn and preserve result | Warn and allow other decisions |
| `block` | Refuse this operation | Invalid configuration | Block turn, retain proposed answer |

Record a warning for native internal errors. Do not spend model calls repairing broken automation. An inactive, declined or pending hook does not enforce anything. Distinguish that from an approved enabled command that fails to start.

For blocked completion show the hook, cause, preserved changes, expandable draft, **Retry check**, **View hook** and **Manage hooks**. Never publish the draft as accepted or report success to automation. Keep draft, evidence, pending findings, failed IDs, configuration fingerprints, budget and workspace revision with the turn. Reconnect restores the same state.

On explicit retry revalidate trust, configuration and workspace. For unchanged inputs reuse successful results and retry failed checks without model inference. Recombine pending decisions. Accept the draft on pass, apply ordinary continuation rules on findings, or remain blocked on failure. A deliberate disable removes that requirement on reevaluation. Changed hooks require fresh approval where applicable. For changed or unverifiable workspace state invalidate stale results, record changed or unknown freshness and rerun completion evaluation. Do not accept an obsolete draft as fresh: require a new proposed answer if the work changed. Never auto-bypass an enforcement failure or retry in a loop.

## 7. Trust without repeated prompts

Native checks run even in an untrusted repository. User-global commands need no separate hook approval. Neither source confers trust on project-controlled code, including a repository script referenced by a global command. Use the normal command policy, sanitised environment and applicable sandbox in the executing workspace. Never fall back to unrestricted host execution for a container or restricted session. If the required boundary is unavailable, refuse execution and report the cause. Hooks cannot elevate privileges.

For new projects with executable hooks, extend the existing project trust screen. Show count, names, events and an initially unchecked **Enable this project's executable hooks** choice. Expand inline for commands, scripts, access, scope, selection and select/deselect all. Keep permanent, session-only and don't-trust choices. Projects without commands see no extra controls. Trusting a project without selecting hooks leaves those commands off. No second dialog or per-invocation approval.

Store personal overrides and permanent decisions in user-owned host state, separate from tracked files. Key records by canonical project identity, source and ID. Record decision, versioned fingerprint and prior reviewable definition for comparison. Fingerprint execution fields (event, filters, command, timeout, access, policy and working directory) plus resolved direct project script path and content digest. Ignore display-only edits. Compare at launch, including symlink retargeting. Do not run changed bytes under old consent. Surface missing or unresolvable previously approved scripts as unavailable, applying failure policy when execution is required. Explain that review does not pin transitive imports, interpreters or tools called by scripts.

Remember permanent declines as well as approvals. Keep session decisions in session state only. Share applicable decisions across TUI, Studio, daemon and child agents on that host without expanding lifetime or crossing project or machine boundaries. Revoking trust suspends project execution. Existing project trust revalidation still applies.

Pause new or changed definitions pending review. Show one non-blocking grouped notice and a review list with definition and available script differences. Unchanged approvals continue while project trust holds. Allow individual or bulk approval, decline and later revision. Remove absent definitions from dispatch. Built-in updates preserve explicit choices and do not prompt. Examples, plugins and matching names never acquire native trust.

## 8. Management and developer tools

Expose one agent-side management interface for listing, inspecting, validating, saving, toggling, reviewing approvals, previewing matches, testing, viewing activity and retrying blocked completion. Return source, configured and effective state, reason, capabilities, settings, approval and last result. Respect existing viewer restrictions. Carry state through ACP and the Studio contract, keeping policy out of clients and `web/` independent of internal packages.

- TUI `/hooks` and Studio provide search, needs-review first, then built-in/global/project groups. Distinguish enabled, disabled, needs approval, changed, unavailable and invalid. Explain triggers, silence conditions, limits, side effects and preference source. Custom details include filters, command, access, timeout, policy, source file and script inspection.
- Creation flow: scope, event, tools, paths, command, timeout, failure policy, access, review and save. Write ordinary TOML, preserving unrelated settings. Support independent toggles and personal overrides. A saved definition still needs applicable approval.
- Match preview explains each filter, trust and effective state without executing. Test execution takes a sample event, displays possible real side effects, respects normal restrictions and reports duration, exit, parsing, decision and feedback. No model, live turn mutation or real continuation. Do not imply a dry run for commands.
- CLI: `marshal hooks list`, `marshal hooks inspect ID`, `marshal hooks validate`, `marshal hooks test ID --event-file FILE [--preview]`. Accept `source:ID` to disambiguate. Reject ambiguous names. Validation and preview launch nothing. Test requires an explicit event and reports findings separately from execution errors. Return nonzero for invalid input, denied execution or execution failure.
- Visibility: `minimal` shows warnings, enforcement and interventions, `normal` (default) adds compact expandable successful automation, `detailed` adds execution details. Hide silent native passes in ordinary transcripts. Show reasons and management links for blocks.
- Keep local per-turn activity with session history, not external telemetry. Include ID, source, event, step, time, duration, result category, safe reason, intervention and budget state. Aggregate counts, failures, timeouts and subsequent verification from retained records. Do not persist raw hook streams, arguments or drafts in activity logs.

## 9. Compatibility and assumptions

Preserve legacy `[[hooks.entries]]`, `fail_closed`, `sh -c` command semantics where supported, matching aliases, silent success and pre-tool rewriting. Derive IDs for anonymous entries from a stable digest of source, event, matcher and command, with an occurrence suffix for identical duplicates. Never use list position alone for consent. Preserve explicit old reminder opt-outs unless superseded by an explicit new preference. Remove the old independent continuation path.

Previously trusted projects get a single non-blocking approval review, not implicit command consent. Document intentional changes: shared continuation aggregation, separate approval, validation of unsupported outcomes and the smaller capture limit (formerly 1 MiB). Do not publish new project execution paths ahead of trust enforcement.

Assumptions for details not selected separately:

- Anonymous legacy pre-tool entries lacking `data_access` use `full` for arguments and may rewrite them. Legacy completion entries without access receive the old context fields plus version, not the draft. Show this compatibility mode on inspection. New definitions use explicit IDs and summary access by default.
- Use project root as command working directory for new entries. Preserve legacy effective working directory for existing definitions. Scope personal state to the executing user's existing host trust storage, version records and keep them private. Retain activity and blocked drafts for the containing session's retention period.
- Use `--preview` for match-only CLI tests. Store the visibility preference globally. Script comparisons show a digest change when prior contents are unavailable rather than retaining private script copies.

## 10. Acceptance and delivery

Use scripted agent scenarios and isolated fixtures. Default tests require no credentials, live models, user configuration or running services.

| Phase | Exit criteria |
|---|---|
| 1. Engine | Existing hooks pass through one registry and result path. Test matching, aliasing, duplicate IDs, migration, order, rewrite then denial, post events, aggregation, limits, process cleanup and cancellation. Fuzz malformed, conflicting and oversized responses. |
| 2. Evidence | Test read-only turns, failed edits, missing checks, dry runs, pass, failure, cancellation, changes after checks, identical reruns, unrelated successes, two failures with one cleared, pre-existing failures and disabled hooks. Two findings cost one continuation. Test ignored reminders, ceilings, compaction and session isolation. Benchmark native silence. |
| 3. Trust | Prove no execution before consent, no repeat prompts on unchanged approvals or declines, expiry, revocation, changed script and command review, source isolation, shared host decisions, user limits, restricted execution, redaction and no host fallback. |
| 4. Management | Exercise configuration round trips, inspection, CLI validation, side-effect-free preview, authorised tests, activity, blocked drafts, retry without inference, changed workspaces and reconnect. |
| 5. Clients | Test equivalent TUI and Studio management, integrated trust, evidence, activity and recovery. Cover narrow keyboard layouts, accessibility, loading, empty, stale, unavailable and error states. Run Studio design, boundary, fixture and visual regression checks. |
| 6. Release | Publish versioned protocol, catalogue, configuration, migration and troubleshooting docs. Run example scripts for formatting, generated files, protected config, diagnostics, contract checks and notifications against the real runner. Pass end-to-end, performance and security regressions before release. |

These phases form one release. Keep intermediate execution paths gated until the trust and management flows work. Future opt-in evaluation can compare identical tasks with built-ins on and off across local and hosted models. Measure verification attempts and passes, unresolved failures, incorrect claims, task success, unnecessary interventions, extra calls, tokens, elapsed time and budget exhaustion. No assumed improvement or live CI dependency.

## Non-goals

No embedded scripting runtime, remote webhook transport, marketplace, model-based judgement, prose interpretation, coverage inference, native auto-formatting, wholesale migration of diagnostics or repetition heuristics, session/prompt events, factory/fleet/subagent lifecycle events or full benchmarking platform in this release.

## Open questions

None.
