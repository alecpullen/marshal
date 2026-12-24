# Factory OCR setup

Open Code Review (OCR) is an optional second source of evidence for the Marshal
Factory. OCR is **off by default**: nothing runs until a user-global profile is
configured and at least one canonical project is explicitly allowed on it.
The Marshal reviewer still owns the decision; OCR never infers
`inputsAccessible` and never produces a standalone report.

## Configure a profile (user-global only)

Profiles live in the user config, `~/.config/marshal/config.toml`, under
`[ocr.profiles.<alias>]`. A project-local `.marshal/config.toml` cannot add or
widen a profile: an `[ocr]` table there is ignored with a diagnostic.

```toml
# ~/.config/marshal/config.toml — redacted example
[ocr.profiles.local]
binary        = "/opt/open-code-review/bin/ocr"     # trusted absolute executable
binary_sha256 = "<64 lowercase hex SHA-256 of that executable>"
version       = "0.1.0"                              # exact `ocr version` output
provider      = "local"                             # OpenAI-compatible provider name
model         = "qwen3-coder"                       # tool-capable model
endpoint      = "http://127.0.0.1:11434/v1"         # destination; origin shown at approval
secret_env    = "OCR_LOCAL_API_KEY"                 # host env var read only at invocation
rule          = "/home/you/.config/marshal/ocr-rule.json"   # optional trusted rules
rule_sha256   = "<64 lowercase hex SHA-256 of the rule file>"
projects      = ["/home/you/src/project"]           # canonical project roots allowed
max_tokens       = 800000                           # optional: token budget of one run
concurrency      = 4                                # optional: groups read at once
timeout_minutes  = 20                               # optional: wall limit of one run
```

- `binary` and `rule` are absolute files outside the project; their SHA-256
  digests are verified at dispatch. `rule` is optional; when absent, the
  runner supplies a private override that never reads project or global rules.
- `secret_env` names a host environment variable. It is the only way a
  credential enters; the value is read at invocation through the host lookup,
  never stored in the file and never frozen into the profile digest. Omit it
  for a local endpoint that ignores the key.
- `projects` lists the canonical absolute project roots the profile is allowed
  on. A symlink alias resolves to its canonical root; a clone at another path
  is a different project and is refused.
- `max_tokens`, `concurrency` and `timeout_minutes` set how much one run may
  spend: the token budget, how many file groups OCR reads at once, and how many
  minutes it may take. Omitted (or `0`), they default to `150000`, `2` and `10`.
  Their bounds are `max_tokens` 50000–40000000, `concurrency` 1–8 and
  `timeout_minutes` 1–60; a value outside them is refused as an invalid
  profile. A budget too small for a change's largest group of files leaves that
  group unread, and the run reports itself partial with no findings from it, so
  raise `max_tokens` when a change has a large group.
- `rule` may exclude generated files from the review so the budget goes to
  hand-written code. A minimal trusted rule file:

  ```json
  {
    "exclude": ["**/*.pb.go", "**/mock_*.go", "**/generated/**"],
    "rules": [{ "path": "**/*", "rule": "", "merge_system_rule": true }]
  }
  ```

  Pin its digest in `rule_sha256`; the runner verifies it at dispatch.
- The frozen digest hashes every nonsecret setting, the policy version, the
  invocation budgets and rule handling. Changing any of them (including the
  three limits) invalidates an approval until reapproved; a profile that sets
  none of the limits keeps the digest it had before they existed.

## Disable

- Delete the `[ocr.profiles.<alias>]` table (or all of `[ocr.profiles]`) from
  `~/.config/marshal/config.toml`. The next discovery or review call sees no
  profile; nothing runs.
- Or remove the project from that profile's `projects` list: the grant is
  revoked and dispatch is refused.
- OCR never touches the default install path or any repository config.

## Revoke

- **Revoke a project's grant:** remove that canonical root from `projects`.
  The profile digest changes and dispatch rechecks the grant, refusing with
  `profile_denied`.
- **Revoke a profile:** delete its table. An approval that froze its digest
  can no longer resolve the profile.
- **Invalidate a binary or rule:** a changed executable or rule file no longer
  matches its pinned digest (`binary_untrusted` / `rule_untrusted`), and
  changing the digest in config changes the profile digest (`profile_changed`).
- **Untrust a project:** a project with trust-gated config that is not trusted
  is refused at dispatch.
- **Remove a secret:** unset the named host environment variable; dispatch is
  refused with `secret_missing`.

## Driver-only calls (D2)

Both calls are served on the bridge's supervising (driver) connection only.
A viewer connection is refused them, and neither is on
`contract.ContainerViewerMethods`. The bridge may select an allowed profile
alias but cannot supply a command, endpoint or credential.

### Spawn binding (trusted control metadata)

A factory reviewer session is bound to its trusted project and worker at
spawn (`session/new`, and carried on `session/load` / `session/resume`) by
trusted control metadata. The checkout comes from the live reviewer session;
the review request never carries a path.

```json
{
  "cwd": "/home/you/src/project",
  "mcpServers": [],
  "ocrWorker": {
    "project": "/home/you/src/project",
    "worker": "worker-1"
  }
}
```

A session spawned without `ocrWorker` is an ordinary session and
`session/ocr_review` refuses it; guessing a session id does not help.

### host/ocr_profiles

Request:

```json
{}
```

Response (sanitized; the origin has no credentials or path, and inspection
never contacts a provider):

```json
{
  "profiles": [
    {
      "alias": "local",
      "digest": "3f6c…<64 lowercase hex>",
      "origin": "http://127.0.0.1:11434",
      "model": "qwen3-coder",
      "version": "0.1.0",
      "available": true
    }
  ]
}
```

### session/ocr_review

Request (extra fields, path inputs and noncanonical SHAs/digests are
rejected):

```json
{
  "sessionId": "sess-1",
  "effectId": "effect-1",
  "profile": "local",
  "digest": "3f6c…<64 lowercase hex>",
  "base": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  "head": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
  "background": "Approved requirements and reviewer instructions."
}
```

Response (mirrors the D3 result shape; `state` distinguishes complete,
partial, skipped, failed and unavailable, and `truncated` marks a bounded
result):

```json
{
  "state": "complete",
  "reasonCode": "",
  "runId": "run-1",
  "engineVersion": "0.1.0",
  "provider": "local",
  "model": "qwen3-coder",
  "ocrSessionId": "ocr-session-1",
  "coverage": {
    "selected": 2,
    "completed": 2,
    "completedPaths": ["a.go", "b.go"],
    "excludedPaths": ["vendor/x.go"]
  },
  "elapsedMs": 1234,
  "usage": {
    "inputTokens": 10,
    "outputTokens": 5,
    "totalTokens": 15
  },
  "findings": [
    {
      "id": "f1",
      "severity": "high",
      "category": "bug",
      "path": "a.go",
      "startLine": 1,
      "endLine": 2,
      "explanation": "…"
    }
  ]
}
```

Refusals before invocation (viewer, unknown session, unbound session, non-Ask
mode, untrusted project, unsupported workspace, wrong digest, revoked grant)
return a JSON-RPC error and never invoke the runner.

## Host capacity

One OCR run is active per host; a second review waits its turn for up to 20
minutes, then reports `busy` if the slot is still held.
Every ACP child process of the user (project child and agent child alike)
shares one OS-backed advisory lock file at `<data dir>/ocr/ocr-host.lock`
(`~/.local/share/marshal/ocr/ocr-host.lock` by default):

- The lock is exclusive (`flock`/advisory lock); another run waits for it,
  trying again every two seconds until it holds the lock, the 20-minute wait
  passes (`busy`), or the request is cancelled, and invokes no runner while it
  waits.
- The OS releases it automatically when the owning process exits, including an
  abrupt kill — there is no PID file to read or guess.
- The claim is held through the runner's child-process cleanup and temp-file
  removal, and is released after.
- Cancellation propagates: a cancelled request claims nothing and returns an
  error.
- The state directory is created `0700` and the lock file `0600`; a state
  directory that is not owned by the current user, is group- or
  world-accessible, or is a symlink is refused (`lease_unsafe`), so the lock
  never lives on a cross-user writable path.

Supported OS restrictions: advisory file locks are available on Linux, macOS
(`darwin`), FreeBSD, OpenBSD, DragonFly BSD, NetBSD and illumos. On Solaris
(whose `syscall` package has no `Flock`) and on non-Unix platforms the lease
fails closed with `unsupported_platform` rather than allowing an unguarded run;
the OCR runner's process-group isolation has the same restriction.

## Session history, retention and deletion

An approved repair round compares its OCR session with the previous compatible
session of the same item, project, profile and approval digest. The bridge sends
the trusted scope (item and approval revision) beside the review effect, and the
agent retains only the session's JSONL data in private agent state under
`<data dir>/ocr-history/`, keyed by a SHA-256 of the trusted project root,
item, approval revision and profile digest. The generated provider config and
the isolated `HOME`/`OCR_HOME` are never retained.

- **Bound:** the last two sessions per scope, 32 MiB each and seven days. Every
  use sweeps expired sessions, older sessions past the last two, and files an
  interrupted write left behind (`.tmp-*`).
- **Validation:** a session's first record must be `session_start` naming that
  session and its canonical checkout. A session recorded in another project,
  another worktree or a renamed path is refused, never relabelled. Symlinked
  session files and directories are refused (`unsafe_path`), past-bound
  artifacts (`output_limit`), and an incompatible profile digest is a different
  scope and is never compared.
- **Comparison:** the runner restores the previous retained session into the
  isolated `OCR_HOME`'s sessions directory for the checkout and runs the pinned
  `ocr session compare --json` with both session ids. The bounded categories
  are `new`, `persisting`, `resolved` and `not_reviewed`. A finding is reported
  `resolved` only when the after run's actual reviewed coverage proves it; a
  partial or incomplete run reports those findings `not_reviewed` instead. A
  missing file, expired session or incomplete run never proves resolution.
  Invalid comparison ids or an incompatible artifact leave the comparison
  unavailable.
- **Deletion:** retained sessions are deleted by the sweep on use (expired,
  past the last two, or an interrupted write). Deleting the private history
  directory, or the scope's hashed directory inside it, removes that scope's
  retained sessions. Deleting the profile or revoking the project's grant
  leaves the old sessions under a scope that is never resolved again; they
  expire by the seven-day bound. Removing the item's state removes its entries.

See `compatibility.md` for the pinned OCR contract, rule-isolation proof and
output bounds.
