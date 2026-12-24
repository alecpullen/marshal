# Factory OCR compatibility

This records the upstream contract `internal/ocr` is pinned to, so a reviewer
can verify the decoder, invocation flags and rule isolation against one exact
OCR source tree.

## Pinned upstream revision

| Field | Value |
| --- | --- |
| Repository | `github.com/alibaba/open-code-review` |
| Revision | `9cb5ae13aa2a842e0f03e5638e5ac2f00df56931` |
| Manifest schema | `ocr.run-manifest/v1` |
| Source files inspected | `internal/session/manifest.go`, `internal/diff/git.go`, `internal/diff/comparison.go`, `internal/agent/{identity.go,agent.go,selection.go,preview.go}`, `internal/scan/agent.go`, `internal/model/review.go`, `internal/config/rules/{system_rules.go,snapshot.go}`, `internal/ocrhome/home.go`, `cmd/opencodereview/{review_cmd.go,shared.go,output.go}`, and the linked `cli-reference.md`, `configuration.md`, `review-rules.md` |

The spec links the same commit; no tagged release in this tree declares v1, so
the adapter starts from that commit. A build pinned by a profile must report
the exact same `ocr_version` in `manifest.execution.ocr_version`; the decoder
rejects an empty or different version.

## Supported CLI invocation

The runner owns every flag and file and passes the exact argv vector below
(D3). No shell is involved.

```text
ocr review --from BASE --to HEAD --format json --audience agent
  --background-file CONTEXT --rule RULES --effort low
  --concurrency 2 --max-tokens-budget 150000
```

- `BASE` and `HEAD` are exact resolved commit SHAs, passed as `--from` /
  `--to`. OCR computes the merge base itself, so range mode is
  `merge-base(BASE, HEAD)..HEAD`.
- `--rule RULES` is always supplied: either the profile's approved rule file
  or a private empty override (see below).
- `--provider` and `--model` are not passed; the generated private config
  pins them (and the endpoint) so nothing from the developer environment or a
  repository file can select a provider.
- `--format json --audience agent` keeps stdout a single JSON document with no
  progress lines (`--audience agent` quiets the `[ocr]` progress writer).
- Exit codes (cli-reference): `0` for a completed or skipped review and for a
  partial review caused only by configured budget limits; `1` for a fatal or
  operational failure (timeout, provider error, bad configuration). A failed
  manifest can still be published on stdout before the non-zero exit; the
  decoder verifies the exit code against coverage rather than trusting it.

## Exact JSON fields consumed

Envelope (`cmd/opencodereview/output.go`, `jsonOutput`):

- `status` — equals `manifest.terminal_state` when a manifest is present.
- `llm.provider`, `llm.model` — resolved LLM identity (model always present).
- `summary.files_reviewed`, `comments`, `total_tokens`, `input_tokens`,
  `output_tokens`, `cache_read_tokens`, `cache_write_tokens`, `elapsed`,
  `budget_exceeded`.
- `comments[]` — `path`, `content`, `start_line`, `end_line`, `category`,
  `severity` (`critical`/`high`/`medium`/`low`), plus optional
  `suggestion_code`, `existing_code`, `thinking`. `thinking` is never copied
  into evidence.
- `session_id` — persisted review session ID, optional.
- `manifest` — required for any result to be usable.

Manifest (`internal/session/manifest.go`, `RunManifest`):

- `schema_version`, `run_id`, `operation` (`review`), `terminal_state`
  (`complete`/`partial`/`failed`/`skipped`).
- `input.mode` (`range`), `input.resolved_base` (the merge base),
  `input.resolved_head`, `input.exact_range` (`base..head`),
  `input.requested_from`, `input.requested_head`.
- `execution.ocr_version`, `execution.provider`, `execution.model`,
  `configured_concurrency`, `max_tool_request_times`,
  `rule_config_sha256`, `runtime_config_sha256`.
- `coverage.selected/completed/reused/failed/waived/excluded[]` with
  `item_id`, `path`, optional `old_path`, and per-item `classification` /
  `reason` (failed, waived) or `exclude_reason` (excluded).
- `run_failure.classification` / `reason` (optional), `elapsed_ms`.

## Decoder invariants (`internal/ocr/result.go`)

- Reject missing manifest, unknown `schema_version`, non-review operation,
  non-range mode, workspace snapshot, unresolved/invalid SHAs, a head or base
  that does not match the expected request (including swapped endpoints), a
  merge base that does not equal `expected.MergeBase`, and `exact_range` that
  is not `resolved_base..resolved_head`.
- Reject a model/provider/version that does not match the pinned profile.
- Reject unsafe relative paths (absolute, volume-qualified, traversal,
  backslash-ambiguous, empty segments, control characters).
- Require the coverage partition (`completed+reused+failed+waived == selected`)
  with unique item IDs, a valid per-item failure class, a valid run-failure
  class and a reason on every waived item.
- Recompute the terminal state from coverage plus `run_failure`; the manifest
  state, envelope status and exit code must agree. Exit zero alone proves
  nothing.
- Discard findings whose path is malformed or outside the selected coverage
  (mismatched identity); keep unknown severities explicit as `unknown`.
- Bound findings to 40 and total explanation evidence to 64 KiB, marking
  `Truncated`. Bound coverage samples (20 items, 256 bytes per reason).
- Mask secrets (`internal/redact`) and strip terminal control characters from
  every decoded string; preserve UTF-8 boundaries when truncating.

## Profile secret contract

`Profile.SecretRef` carries the effective API key value already resolved from
the user-global profile's secret reference for this run. Resolution (credential
store lookup, OAuth exchange and so on) is the caller's responsibility and is
outside this package; in this plan it is a later hook. The value is never
written to argv, the child environment, the manifest digest or decoded output;
it is written only into the private 0600 generated provider config as
`api_key`. When it is empty the generated config uses the explicit local
placeholder `marshal-local-no-key`, appropriate only for locally hosted
endpoints that ignore the key.

Exit-code consistency for a partial result is decided over the full
`coverage.failed` list, not the bounded evidence sample: upstream exits `1` when
any failed item is not a `budget` failure (`reviewManifestRequiresNonZeroExit`
in `cmd/opencodereview/review_cmd.go`), even when the non-budget item is beyond
the 20-item sample kept in `Coverage.FailedItems`.

## Rule isolation proof (pinned revision)

The project-level rule file and the global rule file are evaluated through
`rules.NewResolver` in `internal/config/rules/system_rules.go`:

1. `Resolve` walks layers in order `custom (--rule)`, `project
   (<repo>/.opencodereview/rule.json)`, `global (OCR_HOME/rule.json)`,
   `system (embedded)`. The first layer with a matching entry wins.
2. `buildFileFilterFor` selects the `include`/`exclude` filter from the first
   layer that configures any pattern (`custom > project > global`).
3. Rule-entry values that look like paths (`looksLikeFilePath`) are resolved
   by `resolveRuleEntries`. Custom and global layers are trusted
   (`confineRoot == ""`), while project entries are confined to the checkout
   and only `.md`/`.txt`/`.markdown` references are accepted. The spec's D2
   requires approved rules exclusively, so this package only accepts a
   self-contained JSON rule file whose entries contain inline text (entries
   that look like a path reference are rejected before launch).

Therefore, to ensure project rules and filters cannot override or extend the
approved rules:

- The runner always passes `--rule RULES`.
- When the profile supplies an approved rule file, `prepare` verifies its
  SHA-256 and requires it to be self-contained (no path-like rule bodies), so
  the custom layer is loaded verbatim.
- When no rule file is supplied, `prepare` writes a private rule file
  containing `exclude: ["**/__marshal_ocr_private_sentinel_never_match__/**"]`
  and a catch-all custom entry `{"path":"**/*","rule":"",
  "merge_system_rule":true}`. The catch-all matches every path in the custom
  layer (`matchProjectRuleEntry` accepts an entry with an empty rule when
  `merge_system_rule` is true), and `mergeWithSystemRule` returns the system
  rule unchanged when the custom rule text is empty. Project and global rule
  entries are therefore never reached, and the embedded system rules are the
  effective rules.
- The filter sentinel is placed in `exclude`, not `include`. Verified in the
  pinned source: `buildFileFilterFor` gives the filter to the first layer that
  configures any `include` or `exclude` pattern (`custom > project > global`),
  so the custom layer owns it and candidate project/global filters never
  apply. `FileFilter.IsUserExcluded` is a denylist check (`staticExclusion` in
  `internal/agent/selection.go`; same logic in `internal/scan/agent.go`), so a
  pattern matching no path changes nothing. By contrast `include` in this
  revision is consulted only as a force-include (`HasInclude() &&
  IsUserIncluded(path)` returns `ExcludeNone` early), and non-matching paths
  fall through to the built-in extension/default-path gates; using the sentinel
  in `exclude` is robust under either interpretation. A rule file without its
  own filter gets the same sentinel exclude appended to a private copy.
- `OCR_HOME` and `HOME` point at a fresh private directory outside the
  checkout, so no global `rule.json`, session data, config or credential is
  read. No repository-provided command, endpoint, environment or provider
  fallback is used.

Because the approved file can still be affected by Git configuration and
candidate-controlled checkout files, the runner also isolates Git
configuration and disallows fetching (Task 2/3): the temporary environment
sets `GIT_CONFIG_NOSYSTEM=1`, points `GIT_CONFIG_GLOBAL`/`GIT_CONFIG_SYSTEM` at
empty files and `HOME` at the private directory, and unsets `GIT_DIR`,
`GIT_WORK_TREE`, and other developer Git overrides. The checkout is required
to be clean at the exact base/head commits before and after the run.

## Fixture provenance

All fixtures in `internal/ocr/testdata/` are hand-written, minimal, redacted
documents shaped from the pinned `jsonOutput` / `RunManifest` structs above.
No real repository paths, credentials, session IDs, logs or live endpoint
data are present. SHA-1-shaped values are repeated hex digits chosen only to
make base/head/merge-base mismatches visible.

## Runner lifetime and output bounds (`internal/ocr/runner.go`)

`Runner.Run` prepares the isolated invocation, verifies the checkout is clean
at exactly `HEAD == req.Head`, that `req.Base` exists and that the computed
merge base matches `req.MergeBase` when supplied, then launches the argv vector
without a shell in the checkout root.

- Both stdout and stderr are drained concurrently and capped (8 MiB / 64 KiB,
  overridable for tests). Exceeding either cap, the hard ten-minute wall
  deadline (D3), or parent cancellation terminates the whole process group and
  waits (bounded) for it to be gone, so descendants cannot survive. Overflow is
  reported as `output_limit` with `Truncated` set; timeout as `timeout`;
  cancellation as `cancelled`.
- One active run per host (process-wide) is enforced; a concurrent call waits
  its turn for up to 20 minutes, then reports `busy`.
- The checkout is verified again after the process exits, including non-zero
  exits. A dirty checkout, wrong head or changed merge base makes the result
  unavailable and returns typed codes only.
- Non-zero exit with a valid failed manifest decodes to `StateFailed` with its
  manifest reason code; a non-zero exit without usable JSON maps to
  `exit_failure`. Errors never carry raw stderr, logs or credentials.
- On platforms without Unix process-group isolation the runner fails closed
  with `unsupported_platform`.
- Decoded strings are bounded, control-character-stripped and secret-masked
  (including the profile's explicit secret reference if echoed).

## Optional local compatibility procedure

Ordinary tests never run an installed OCR binary or make model requests. To
verify a local build against the pinned contract:

1. Build OCR from revision `9cb5ae13aa2a842e0f03e5638e5ac2f00df56931` and record
   its SHA-256 and `ocr version` output.
2. Point a disposable, trusted profile at that absolute binary, a local
   OpenAI-compatible fixture provider, and a disposable repository checked out
   at an exact base/head pair with a clean working tree.
3. Run the adapter once with that profile and inspect `Result`: manifest
   identity, coverage, findings and usage should match the local provider's
   recorded session. No live credentials or production endpoints are needed
   for the fixture provider.
4. Do not commit the resulting session, logs or evidence.

The opt-in Go test `TestRunLiveCompatibility` (`internal/ocr/runner_test.go`)
automates step 3 only when `MARSHAL_OCR_LIVE_TEST=1` is set; otherwise it skips.
It reads `MARSHAL_OCR_ROOT`, `MARSHAL_OCR_BASE`, `MARSHAL_OCR_HEAD`, optional
`MARSHAL_OCR_MERGE_BASE` / `MARSHAL_OCR_BACKGROUND`, and the profile fields
`MARSHAL_OCR_BINARY`, `MARSHAL_OCR_BINARY_SHA256`, `MARSHAL_OCR_VERSION`,
`MARSHAL_OCR_PROVIDER`, `MARSHAL_OCR_MODEL`, `MARSHAL_OCR_ENDPOINT`,
`MARSHAL_OCR_SECRET`, plus optional `MARSHAL_OCR_RULE` /
`MARSHAL_OCR_RULE_SHA256`. Use a local fixture provider and a disposable
repository; do not point it at a shared checkout or production endpoint.

## Opt-in two-checkout compatibility check (D6)

Session history is scoped by the canonical trusted project root, the item, the
approval revision and the profile digest. Two checkouts — two worktrees of one
repository, a clone at another path, or a renamed directory — are different
scopes: a session retained in one is never restored or compared in the other, and
its recorded checkout is never relabelled.

The ordinary unit coverage is `TestOCRHistory` (`internal/ocr/history_test.go`),
which uses fake sessions for two projects, multiple worktrees and a rename. To
check a real build with two disposable checkouts, opt in explicitly
(`MARSHAL_OCR_LIVE_TEST=1`) and use only local fixture providers and disposable
repositories:

1. Prepare two clean checkouts A and B of the same disposable repository, each
   with a base and head commit, and two trusted profiles that allow only their
   own canonical project root with the same frozen digest.
2. Run a review in A, then a repair round in A: its session is retained in A's
   private history and restored into A's isolated `OCR_HOME` for
   `ocr session compare --json`. Both session ids identify the two runs compared.
3. Run a review of the same item and approval in B, then a round that asks for a
   comparison. B's history has no previous session for its own scope, so the
   comparison is reported unavailable (`no_session`); B never reads A's session.
4. Rename A's checkout and retain another session. The session's recorded
   checkout no longer names the canonical root, so history refuses it as
   incompatible (`identity_mismatch`) and the comparison is unavailable. No
   recorded checkout or session id is rewritten to make it match.
5. Delete the retained sessions through the sweep (expiry, the last-two bound or
   removed state) and confirm no session, logs or credentials are committed.

Do not share one checkout between the two runs and do not relabel repository
identities: a missing file, expired session or incomplete run never proves a
finding resolved.
