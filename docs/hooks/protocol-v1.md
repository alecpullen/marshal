# Marshal hook event contract, version 1

This document describes the wire contract between Marshal and an external hook
command. Native compiled handlers receive the equivalent typed values and never
cross this boundary.

## Transport

Marshal writes **one UTF-8 JSON object** to the command's standard input and
closes it. The command must write **one UTF-8 JSON object** to standard output.
Standard error is diagnostic text for humans and is never a decision. The
command exits zero for a normal decision (including a valid negative finding)
and nonzero only for an execution error.

Marshal captures at most 64 KiB of each stream per invocation. Oversized stdout
is rejected without parsing a prefix; oversized stderr is truncated and marked.
A missing executable, launch failure, timeout, crash, nonzero exit, malformed
or oversized response and invalid action all follow the entry's `on_error`
policy (`warn` by default, `block` where allowed).

## Common fields

Every event carries:

| Field | Type | Meaning |
|---|---|---|
| `version` | integer | Always `1` for this contract |
| `event` | string | One of `pre_tool_use`, `post_tool_use`, `post_tool_use_failure`, `turn_end` |
| `session_id` | string | Session identifier (omitted when unavailable) |
| `turn_index` | integer | Turn index (omitted when unavailable) |
| `work_dir` | string | Active workspace root (omitted when unavailable) |
| `step` | integer | Step index when known |

Consumers must ignore unknown additive fields; incompatible changes require a
new version.

## Events

### `pre_tool_use`

Sent before a proposed tool call is dispatched, after ordinary approval.

```json
{
  "version": 1,
  "event": "pre_tool_use",
  "session_id": "s1",
  "turn_index": 4,
  "work_dir": "/projects/app",
  "tool_name": "file.edit",
  "args": {"path": "internal/agent/runner.go"},
  "paths": ["internal/agent/runner.go"]
}
```

Permitted results beyond pass and feedback: rewrite the argument object, block
the call, or halt the run. A rewrite replaces the entire argument object, never
the tool name, and is revalidated through schema, mandatory policy and
permissions before execution.

### `post_tool_use`

Sent once after a tool call succeeds, with the effective tool and arguments.

```json
{
  "version": 1,
  "event": "post_tool_use",
  "session_id": "s1",
  "turn_index": 4,
  "work_dir": "/projects/app",
  "tool_name": "file.edit",
  "args": {"path": "internal/agent/runner.go"},
  "result": {"success": true, "duration_ms": 12, "modified_files": ["internal/agent/runner.go"]}
}
```

No decision beyond pass or feedback is permitted.

### `post_tool_use_failure`

Sent once after a tool call fails, with available error and exit code.

```json
{
  "version": 1,
  "event": "post_tool_use_failure",
  "session_id": "s1",
  "turn_index": 4,
  "work_dir": "/projects/app",
  "tool_name": "shell.run",
  "args": {"command": "go test ./..."},
  "result": {"success": false, "exit_code": 1, "error": "exit status 1"}
}
```

No decision beyond pass or feedback is permitted. Feedback never replaces the
tool result or undoes its success.

### `turn_end`

Sent with a proposed answer before acceptance.

```json
{
  "version": 1,
  "event": "turn_end",
  "session_id": "s1",
  "turn_index": 4,
  "work_dir": "/projects/app",
  "changes": {"modified_files": ["internal/agent/runner.go"], "last_step": 12},
  "verification": {
    "status": "failed",
    "after_last_edit": true,
    "checks": [
      {"command": "go test ./internal/agent", "step": 14, "outcome": "failed", "exit_code": 1, "outstanding": true}
    ]
  },
  "continuation": {"used": 0, "limit": 1}
}
```

The only decision beyond pass and feedback is to request a continuation. The
completion finding asks for work; it is not a permanent veto. A required
completion command that cannot execute blocks acceptance under `on_error = block`.

A post event is emitted once per executed tool, never for a pre-dispatch
refusal. Cancellation stops dispatch.

## Data access

`data_access = "summary"` supplies the fields above, restricts arguments to
known paths and uses redacted command/error summaries. `full` adds effective
argument bodies, available tool output (`result.output`) or the proposed answer
(`proposed_response`) where applicable. New entries default to `summary`.
Rewrites require `full`; approval displays the selected access. Never send the
entire transcript, credential store or inherited secret environment.

## Responses

Exit zero with empty stdout or `{}` means pass. Otherwise return exactly one
JSON object. Examples, one response per invocation:

```json
{"message":"Check API compatibility."}
{"decision":"allow","rewrite":{"path":"src/new.go","content":"package src\n"}}
{"decision":"block","reason":"Edit the schema instead."}
{"decision":"halt","reason":"Stop this run."}
{"continue":true,"message":"Regenerate the Dart bindings or explain why you cannot."}
```

- Omitted `decision` means `allow`.
- `rewrite` replaces the entire argument object, never the tool name.
- A denial requires a nonempty `reason`.
- A continuation requires a nonempty `message`.
- Unknown decisions, incompatible combinations, wrong types and actions outside
  the event are execution errors.

### Valid and invalid examples

Valid:

```json
{}
```
```json
{"decision":"allow"}
```
```json
{"decision":"block","reason":"Protected configuration."}
```
```json
{"continue":true,"message":"Regenerate the bindings."}
```
```json
{"decision":"allow","rewrite":{"path":"src/new.go","content":"package src\n"}}
```

Invalid:

```json
{"decision":"deny"}
```
Unknown decision value.

```json
{"decision":"block"}
```
A denial without a reason.

```json
{"continue":true}
```
A continuation without a message (and `continue` is only valid on `turn_end`).

```json
{"decision":"halt","reason":"Stop","rewrite":{"command":"echo ok"}}
```
Incompatible combination: halt cannot also rewrite.

```json
{"decision":"allow","rewrite":{"path":"a.go"}}
```
Only an object replacement is accepted; a `pre_tool_use` rewrite also requires
an approving entry with `data_access = "full"`.

```json
[{"message":"one"},{"message":"two"}]
```
One object is required, not an array or multiple documents.

## Script hygiene

Scripts should treat all event strings as untrusted data: never interpolate them
into shell commands, resolve paths against `work_dir`, bound them inside the
workspace with a real path check (refusing symlink escapes) and use minimal
`data_access`. Set `timeout_ms` so a hung command cannot consume the turn. Use
nonzero exit only for execution errors, not for valid negative decisions.
