# Open Code Review in Marshal Factory

Proposal • 15 December 2026 • baseline 0d0709784

## D1. One reviewer owns the decision

Use Alibaba's unmodified OCR CLI as an optional second source of evidence. The Marshal reviewer still reads the approved inputs, checks scope and CI, verifies defects and produces the sole Factory report. Keep the existing completeness, repair cap, convergence, human acceptance and readiness logic. Never infer inputsAccessible from OCR. No second PR comment bot, automatic fixes, standalone OCR approval, new runtime dependency for default installs or fork.

Ship in order. Plans 1–4 make shadow evaluation possible. Hold 5 and 6 for the pilot decision in D7. The first release runs synchronously in the reviewer workspace before its first prompt for a review effect. This adds bounded latency but reuses checkout ownership, cancellation and recovery. Defer overlapping CI until measurements justify another checkout and scheduling lifecycle. Leave container workers unsupported initially. Never run on the bridge host as a fallback.

## D2. Permission and reproducibility

Disabled by default. A user-global profile names one trusted absolute executable and SHA-256, exact version, provider, model, endpoint, secret reference if needed, and optional trusted rule file with its digest. Start with OpenAI-compatible chat endpoints, including local ones, and tool-capable models. Explicitly allow each canonical project on its host. A project can request only an allowed profile by name. Surface the destination without credentials at approval. No repository-controlled command, endpoint, environment, provider fallback or inherited login. A changed profile or revoked grant invalidates execution until reapproved. Freeze a digest of nonsecret settings including effective rules, budgets and version. Never freeze credentials.

Run in the agent process boundary via a dedicated bridge-only ACP call bound to the live review session. Reject viewer calls, path overrides, untrusted roots and dirty or wrong heads. Use a private temporary HOME and OCR_HOME outside the checkout with a minimal generated config, no external MCP, setup, telemetry or shell credential helpers. Isolate Git configuration and disallow fetching missing objects. Use approved rules exclusively. Verify against the pinned source that project rules, references and filters cannot override or extend them. If necessary supply a sanitized read-only snapshot of the Git objects and checkout without candidate-controlled OCR configuration, retaining commit identities. Refuse unsupported isolation. Limit subprocess output, cancel descendants, remove secrets and temporary files on all exits. Preserve only bounded sanitized evidence. Treat all generated text as untrusted.

## D3. Input and output contract

Run the equivalent of the following as an argv vector. The runner owns every flag and file. Pass a bounded UTF-8 background containing approved requirements and reviewer instructions, with prior findings on repairs. Exclude developer environment and transcripts. Make disclosure of source and context to the chosen endpoint explicit.

    ocr review --from BASE --to HEAD --format json --audience agent
      --background-file CONTEXT --rule RULES --effort low
      --concurrency 2 --max-tokens-budget 150000

Initial pilot limits per run are two OCR subtasks, a soft 150k token budget and a hard ten-minute wall deadline. One active OCR run per host for the pilot, report busy without queuing. Limit stdout to 8 MiB, stderr to 64 KiB, background to 32 KiB, evidence to 64 KiB and 40 findings. Mark truncation. The CLI's token limit is soft. Record actual usage.

Require a tested build with ocr.run-manifest/v1. Check operation, range mode, resolved base and head, model and coverage. OCR computes a merge base. A mismatched range is unusable, including after restacks. Distinguish complete, partial, skipped, failed and unavailable. Exit zero alone proves nothing. A failed task, truncation or missing coverage cannot look complete. Show excluded paths separately. Even a complete run covers only eligible files. Discard findings for malformed or mismatched identity. A valid partial result may show findings with a warning.

Persist a compact OCRRun on the round keyed by effect ID, approval revision, base, head and profile digest. Include state, reason code, engine version, provider/model, optional session ID, coverage counts and bounded samples, elapsed time, token counts and findings. Each finding has a run-local ID, original severity, category, relative path, optional line range and explanation. Keep unknown severity explicit. No raw logs, full session, absolute paths or credentials in the journal. Keep optional fields appended with omitempty. Never repurpose ReviewFinding.ReportedSeverity, which records Factory's repair cap.

## D4. Shadow

An approval may freeze shadow mode. Missing support, busy, cancellation or errors must never fabricate a clean run. OCR failure alone cannot start a repair, fail CI, consume another round or change a human decision. Cancellation of the parent still stops work. Reuse matching evidence across continuation and recovery. Journal a start before launch and a terminal result before prompting. After ambiguous interruption mark unavailable and continue on normal resume without repeating paid work. Discard stale callbacks. Never attach old evidence to a new candidate. A carried review retains its original provenance.

Shadow results remain outside prompts, synthesis, PR text and backlog. Show them separately in Checks with coverage, cost and links to valid candidate locations. Preserve existing UI and wire behaviour when off.

## D5. Assisted review

An explicit new approved mode supplies valid OCR findings as quoted evidence. The reviewer independently checks the plan, CI and source, merges duplicates, and records confirmed, duplicate, dismissed or unverified with a reason per ID. Map confirmed evidence to final findings. Use Marshal's blocking, should-fix and nit definitions. No numeric mapping from critical/high/medium/low. Keep the ordinary reviewer as fallback on absent, partial or invalid evidence and flag the gap. Missing adjudications remain visibly unverified. Never silently drop a reviewer finding because attribution failed. Only final Factory findings feed repairs and backlog.

## D6. Repairs

Use the previous complete review head of the same approval as the OCR repair base only when it is an ancestor. Otherwise skip the incremental run and explain why. Marshal still receives the full approved base and candidate, previous findings and repair scope. Compare compatible sessions for the same item, project, profile and approval with ocr session compare --json. New, persisting, resolved and not_reviewed are advisory. A missing file, expired session or incomplete run never proves resolution. Keep history private, bounded and separate from config. If stable session identity across worktrees cannot be demonstrated, show comparison unavailable. Never invent matching by title or line alone.

## D7. Pilot and decision

Use an isolated project with permission to send code to its selected endpoint. Replay at least ten fixed candidate ranges including initial and repair heads, a stacked change, Go and Flutter changes and, if available, the changes discussed in docs/studio-fleet-factory/factory-convergence-design.md. Include a clean control, an intentionally filtered file, and a forced budget stop. Use recorded Marshal reports as the baseline. Review unique defects blind to source where possible. Record verified additional defects, missed plan tasks, false positives, duplicate rate, coverage gaps, tokens and added wall time. Compare repairs against actual fixes. Do not claim fewer repair rounds from shadow data alone.

Before enabling assisted mode require demonstrated incremental actionable findings, no effect on baseline decisions in shadow tests, no false clean status and explicit operator acceptance of latency and cost. If the pilot fails, keep shadow optional and revisit routing or stop. Live model use is opt-in outside CI.

## Upstream references

Verify these against the exact build selected in plan 1. Upstream main can lead released packages.

- [CLI, exit codes and comparison](https://github.com/alibaba/open-code-review/blob/9cb5ae13aa2a842e0f03e5638e5ac2f00df56931/pages/src/content/docs/en/cli-reference.md)
- [Coverage contract](https://github.com/alibaba/open-code-review/blob/9cb5ae13aa2a842e0f03e5638e5ac2f00df56931/internal/session/manifest.go)
- [Configuration](https://github.com/alibaba/open-code-review/blob/9cb5ae13aa2a842e0f03e5638e5ac2f00df56931/pages/src/content/docs/en/configuration.md)
- [Rules](https://github.com/alibaba/open-code-review/blob/9cb5ae13aa2a842e0f03e5638e5ac2f00df56931/pages/src/content/docs/en/review-rules.md)
