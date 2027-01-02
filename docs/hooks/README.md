# Marshal hooks

Marshal hooks are programmable lifecycle checks for the agent loop. Built-in
checks are compiled Go handlers; custom checks are external commands that read
one version 1 JSON event on standard input and write one response on standard
output. Both run through the same registry, matching, dispatch, aggregation and
activity path.

The approved design and target release are in [`feature-spec.md`](feature-spec.md).
The wire contract is in [`protocol-v1.md`](protocol-v1.md), and runnable
examples are in [`examples/`](examples/config.toml).

## Defaults and silence

A fresh installation has two compiled built-ins, both enabled:

| ID | Event | When it fires | Effect |
|---|---|---|---|
| `verification-reminder` | `turn_end` | Known workspace changes with no completed check after the last change | Asks the agent to run a relevant check or explain why it cannot |
| `unresolved-verification-failures` | `turn_end` | At least one outstanding failed check | Names the failing checks and asks the agent to address or report them |

Neither runs commands, edits files, reads the answer for meaning, scans the
repository or calls a model. Both are corrective, independently toggleable,
fail open with a diagnostic and ask for work at most once per turn. A failed
check after an edit triggers only the failure check; a later edit can make both
applicable. A read-only research turn triggers neither.

When nothing matches, or every matching hook returns an empty response, the
hook is **silent**: nothing is added to model context. The no-op path is
benchmarked (`BenchmarkBuiltinHookSilence`) and makes no external call.
Disabling all hooks (`[hooks] enabled = false` or disabling both built-ins)
leaves observation, evidence collection, file tracking, cancellation,
permissions, trust, sandboxing, hard limits and factory gates intact.

## Failure conditions

A valid negative finding (for example
`{"decision":"block","reason":"Protected configuration."}`) is a successful
execution. Execution errors are: a missing executable, launch failure, timeout,
crash, nonzero exit, malformed or oversized response, wrong types, incompatible
combinations, unknown decisions, out-of-event actions and invalid rewrites.

Capture is bounded at **64 KiB per stream per invocation** (the former legacy
limit was 1 MiB). Oversized stdout is rejected without parsing a prefix; stderr
is bounded (its overflow is recorded internally and never becomes a decision).
Streams are drained concurrently, descendants are cancelled and wait/cleanup are
bounded. User cancellation wins over policy and produces no reminder or retry.

| `on_error` | Before a tool | After success or failure | At completion |
|---|---|---|---|
| `warn` (default) | Warn and proceed | Warn and keep the result | Warn and allow other decisions |
| `block` | Refuse the operation | Invalid configuration | Block the turn, retaining the proposed answer |

Native internal errors are always warnings. A declined, pending or inactive
hook enforces nothing; an approved, enabled command that cannot start is an
execution error and follows its `on_error`.

## Configuration scopes

Global definitions and preferences live in the user configuration
(`~/.config/marshal/config.toml` by default). Shared definitions live in the
project configuration (`.marshal/config.toml`). Scripts may live beside them in
`hooks/`. Discovery never executes or registers a file by its presence.

Only the user can set `visibility` and `max_continuations` (integer 1 through 5,
default 1); project attempts are ignored with a diagnostic. The global
`enabled` setting is a master switch (default true).

Resolution order: built-in defaults, trusted shared preferences, explicit user
settings, then personal project overrides. The master switch and trust
restrictions win. Personal overrides change enablement only, never definition
or approval, and are kept in host-owned state rather than tracked files.

## Matching and ordering

Entries match event first, then tool matcher and paths, before anything launches.
Tool matchers keep `filepath.Match` semantics, with empty or `*` matching all
tools, `|` for alternatives and the `file.write_patch` alias for `file.edit`
(whichever spelling appears in the matcher or the tool name). The `paths` and
`exclude` filters use workspace-relative slash-separated names; `**` matches
zero or more directory levels, and exclusion wins per path. Path filters match
the lexical tool target, so a hook that must catch in-workspace symlink aliases
should omit the filter and check the resolved path in the command. An entry
with filters and no known paths does not match. `turn_end` has no tool matcher.
Entry fields omitted by configuration default to a 5000 ms `timeout_ms`.

Dispatch order is: native handlers in registry order, then global entries in
file order, then project entries in file order. Each remaining handler is
matched against current arguments. Rewrites are validated and mandatory policy
and permissions are reapplied to the final call. Dispatch stops on `block` or
`halt`. No later hook can erase a denial.

Combined model feedback is capped at 4 KiB per event, deduplicated, with
blocking reasons first, truncated on UTF-8 boundaries and marked when detail was
omitted. A decision is never truncated into a different action. Feedback is
labelled as harness feedback, placed at the volatile working-state tail, and is
never a user request.

## Visibility

The user-global `visibility` preference is one of:

- `minimal` — warnings, enforcement and interventions.
- `normal` (default) — adds compact, expandable successful automation.
- `detailed` — adds execution details.

Silent native passes are hidden in ordinary transcripts. Blocks show their
reason and management links.

## Data access

`data_access = "summary"` (the default for new entries) supplies the common
fields and `changes`/`verification`/`continuation`, restricts arguments to known
paths and uses redacted command/error summaries. `full` adds effective argument
bodies, tool output or the proposed answer. Rewrites require `full`. Approval
always displays the selected access. The entire transcript, credential store
and inherited secret environment are never sent. Redaction still applies to
diagnostics and display. Payload selection does not isolate a hook process
from files it can read.

## Status versus claims

The evidence summary says **Checks passed**, never that the implementation is
correct. Priority is `failed` (outstanding failures), `unverified` (changes
without a fresh attempt or uncertain freshness), `passed` (completed successful
checks with no outstanding failure or later change), otherwise
`not_applicable`. Outstanding failures remain visible even when checks are
stale. Freshness is tracked separately: an attempt must follow the latest known
change.

## Continuation limits and consent duration

All completion hooks share one continuation budget per turn (`max_continuations`,
default 1). A unit is spent only when a continuation is actually dispatched,
not when a draft is blocked. Retry, reconnect and compaction never reset it.
When the budget is spent, completion is accepted with visible outstanding
evidence unless an enforcement failure prevents acceptance or a completion hook
changed the workspace while the draft was being assessed; that stale draft
blocks so the agent must propose a fresh answer rather than have an obsolete one
accepted.

Consent records live in user-owned host state, keyed by canonical project
identity, source and ID, with the decision, a versioned fingerprint and the
prior reviewed definition. Permanent decisions include declines. Session-only
decisions live in session state and expire with it. Trusting a folder does not
implicitly approve its executable hooks; previously trusted projects get one
grouped, non-blocking review.

Approval fingerprints execution fields (event, filters, command, timeout,
access, policy and working directory) plus the resolved direct project script
path and its content digest. Changed scripts pause pending review and never run
under old consent. Script pinning does **not** pin transitive imports,
interpreters or tools a script calls — review the script with that in mind.

## CLI

```
marshal hooks list
marshal hooks inspect ID
marshal hooks validate
marshal hooks test ID --event-file FILE [--preview]
```

`ID` is a bare id or `source:ID` (`builtin:ID`, `global:ID`, `project:ID`).
Ambiguous bare ids are rejected. `validate` and `--preview` launch nothing;
`--preview` reports matching, policy and effective state only. `test` requires
an explicit v1 event file and launches the hook with real side effects, so it
warns on stderr. Exit status is zero for a successful run (including a valid
negative finding such as a block) and nonzero for invalid input, denied
execution or an execution failure. Replies are one JSON object on stdout;
errors also name the cause on stderr.

## Migration and compatibility

Legacy `[[hooks.entries]]` rows, `fail_closed`, `sh -c` command semantics,
matching aliases, silent success and pre-tool rewriting are preserved where
supported. Anonymous legacy entries derive a stable ID from source, event,
matcher and command (with an occurrence suffix for identical duplicates), never
from list position. Legacy pre-tool entries without `data_access` keep `full`
argument access and may rewrite; legacy completion entries keep the old context
fields plus `version` and do not receive the draft. New entries should use
explicit IDs and `summary` access.

Intentional behaviour changes:

- Completion findings from multiple hooks are merged into one continuation
  message and spend one shared budget unit.
- Executable hooks require separate approval even in a trusted folder; folder
  trust alone never executes them.
- Unsupported outcomes and malformed responses are validated as execution
  errors instead of being silently ignored.
- Per-stream capture drops from 1 MiB to 64 KiB.

Explicit old reminder opt-outs (`[agent] verification_gate = false`) are
preserved unless superseded by an explicit `[hooks.builtin.verification-reminder]`
setting. A `verification_gate = false` on a resolved model preset is likewise
kept below explicit new hook settings.

## Blocked draft retry workflow

When an `on_error = "block"` completion hook fails, Marshal does not publish the
draft or report success. It keeps the draft, evidence, pending findings, failed
IDs, configuration fingerprints, budget and workspace revision with the turn.
The transcript shows the cause, preserved changes, an expandable draft (marked
not accepted), **Retry check**, **View hook** and **Manage hooks**. Reconnecting
restores the same state.

On explicit retry Marshal revalidates trust, configuration and workspace. For
unchanged inputs it reuses successful results and retries only failed checks
without model inference. A pass accepts the draft; findings follow the normal
continuation rules; another failure stays blocked. Deliberately disabling a
hook removes its requirement on reevaluation. Changed hooks need fresh approval.
Changed or unverifiable workspace state invalidates stale results and requires a
new proposed answer rather than accepting an obsolete draft. Marshal never
auto-bypasses an enforcement failure or retries in a loop.

## Troubleshooting

- **`needs approval` / `changed`** — open `/hooks` (or the Studio hooks screen)
  and review the definition and script diff; a changed script is paused until
  approved again.
- **`script unavailable`** — a previously approved script is missing or a
  symlink now resolves outside the project. Restore it or re-review.
- **`hook execution is not released` / policy denial** — check the workspace
  sandbox backend; a container or restricted session never falls back to
  unrestricted host execution.
- **A hook is missing from the list** — confirm the file is in the user or
  trusted project config; a project layer is ignored while the folder is
  untrusted.
- **`validate` reports an error** — malformed patterns, unknown events,
  unsupported settings and invalid policy combinations (for example
  `on_error = "block"` on a post event) are rejected before execution.
- **`test` rejects the event file** — it must be one UTF-8 JSON object with
  `version: 1` and a known event; invalid input exits nonzero with the parse
  error on stderr.

## Runnable examples

[`examples/config.toml`](examples/config.toml) defines six opt-in project hooks
with scripts beside it:

| Hook | Event | What it demonstrates |
|---|---|---|
| `format-go` | `post_tool_use` | Formats a validated in-workspace Go target after a successful edit |
| `deny-generated` | `pre_tool_use` | Denies generated-file writes before dispatch (`on_error = "block"`) |
| `protect-config` | `pre_tool_use` | Denies protected-config writes and symlink aliases before dispatch (`on_error = "block"`) |
| `failure-diagnostics` | `post_tool_use_failure` | Returns concise diagnostic feedback on a failed tool |
| `contract-check` | `turn_end` | Requests a continuation on stale fixture bindings |
| `completion-notify` | `turn_end` | Records a local notification marker in the user state directory without network |

Install them in a repository's `.marshal/` directory, trust the folder, approve
the entries, then run them with `marshal hooks test <id> --event-file FILE`.
The two protective pre-tool examples use `on_error = "block"` so a missing
interpreter, timeout or malformed reply refuses the write instead of failing
open. They use `data_access = "full"` because a `file.write_patch` payload
carries its target paths in the patch body, which `summary` access does not
include; both scripts parse `File:` headers and unified-diff `---`/`+++` paths
(tracking hunk bodies so removed comment lines are not read as headers, and
unwrapping quoted paths), accept absolute paths contained in the workspace,
and refuse a write whose target cannot be resolved. The notification marker
goes to `$HOME/.local/state/marshal/` rather than the workspace, because a
`turn_end` write inside the workspace would make its own draft stale.
