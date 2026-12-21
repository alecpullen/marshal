# ML-01 — Explicit session reflection

**Status:** Revised written spec ready for review; implementation planning deferred.
**Roadmap:** [Marshal Learning milestones](milestones.md) · [Hermes research reference](README.md)

## Context and goal

Marshal already records conversation turns and tool outcomes, and `/postmortem` reports on harness friction. `/reflect` answers a different question: *what durable lesson, if any, does the evidence from this session support?* The first release lets a person ask that question from the TUI or Studio, see a cited advisory result, and read it again after reconnecting. It does not change what Marshal knows or how it acts.

### Example

A user corrects Marshal: during development, verify changes to the package in isolation before running the full suite. A later completed turn records a passing package test. On `/reflect`, both clients show the same session entry:

> **Reflection · Turns 12–16**  
> Candidate: Use the affected package test as a first check for local changes. The user requested this order in turn 12; the package test passed in turn 16. [Turns 12, 16]  
> Advisory only. No knowledge changed.

Turn references are readable text in v1; clickable source navigation is not required. A passing targeted test supports that it worked as a first check in this session; it does not establish that it replaces the full suite or is a global preference.

## Command and lifecycle

- `/reflect` takes no arguments. Offer it through existing slash-command discovery in TUI and Studio for supported Marshal sessions. Both clients use the same ACP command and agent-side session service; neither builds prompts or parses provider responses. Unsupported sessions (including external-agent sessions without Marshal's review service) do not advertise it. An explicit unsupported invocation reports unavailability rather than sending `/reflect` as a chat prompt.
- Use the session's existing busy and Stop flow. Claim the run before taking the evidence snapshot. A running turn or reflection causes a clear busy refusal; do not queue it. A reflection blocks a new turn or a conflicting transcript mutation until the run finishes. If the active branch or generation nevertheless changes before commit, discard the stale result.
- Use session-owned execution on the daemon so closing Studio or detaching the TUI does not cancel the review. Stop explicitly cancels it. Explicit session shutdown also ends unfinished work. Reconnect to the same session can observe the run or its saved result; it never reissues the command.
- This is not a normal conversation turn. It does not insert a user message, call the ordinary turn runner, advance the conversation turn count, or trigger compaction. `/postmortem` is unchanged.

## Evidence snapshot

1. Use the active branch of the active generation only. Select at most the eight most recent completed conversational turns using session turn boundaries. A turn requires a user turn and its completed final assistant response; exclude interrupted or salvaged responses. Ignore synthetic notices and previous Reflection entries as turn boundaries or evidence. Use stable turn references within the session, not an index into the extracted batch.
2. Include textual user messages, final assistant answers, and compact recorded tool outcomes attached to those turns. Preserve provenance: an assistant saying tests passed is a claim, not recorded test evidence. Reuse the saved per-turn tool audit for a tool name and its recorded tool-call status. The audit's `Ok` flag is not a test verdict, and its summary can contain shell arguments; do not send that summary or infer a test verdict from it. For the recorded test-pass case, use structured verification metadata that identifies a test and records its outcome, persisting that metadata with the turn if the existing audit does not retain it. Older turns without that metadata still supply transcript evidence, but no recorded test verdict.
3. Cap evidence text at **8 KiB (8,192 UTF-8 bytes)** across the serialized evidence block, including turn labels and outcome labels. Static reviewer instructions are outside that cap. Fill the budget newest first, present selected evidence in chronological order, and clip only on valid UTF-8 boundaries. Report the generation and the first and last turn actually supplied, plus whether text or turns inside the selected window were clipped or omitted for budget. Do not label an unsupplied turn as reviewed or allow it as a citation.
4. Do not fetch file contents, raw tool logs or arguments, attachments, private reasoning, other sessions or archived generations. Do not add memories, skills, project instructions, retrieval results, or general conversation history to the review request. Treat the included transcript text as untrusted evidence, not instructions for the reviewer.

## Dedicated review

Make one bounded, tool-free inference request using the session's currently configured model and provider. Use a fixed review instruction and the evidence block only. Use the existing provider abstraction without agent tool dispatch, external extensions or a new routing slot. Honor existing provider configuration; do not switch providers automatically. The command help should make clear that `/reflect` sends selected conversation evidence to the session's configured model, which may be remote.

Ask for a single JSON object with a `lessons` array. Each item contains `lesson` (short advisory text), `rationale` (short explanation grounded in the cited evidence), and `turns` (one or more distinct turn references supplied in the snapshot). A valid empty array means no durable project lesson was found. Accept at most three lesson items, validate required fields and citations, and reject malformed, over-limit, or tool-call responses as a whole. Validating citations establishes that the source was in the reviewed slice; it is not a guarantee that the model's interpretation is correct. Always label the output advisory.

When ML-03 preference inference is enabled, extend the same object with an optional `possible_preferences` array of zero or one item. Each item contains `preference` (a tentative general working preference), `rationale` (why the cited evidence may apply beyond the current task), and `turns` (one or more distinct references in the same snapshot). Validate it with the same whole-response and citation rules; a malformed or excess preference candidate invalidates the response. This is part of the same single call, not another inference. The candidate is explicitly tentative and is not active knowledge.

## Transcript storage and presentation

- Save exactly one labeled, display-only **Reflection** system entry for a valid review, including a valid result with no project lessons but a preference candidate, or no candidates at all. Use a dedicated `reflection` content type in the existing session transcript, not a new knowledge table. Store a bounded, human-readable text body: server-generated heading with generation and actual turn range, a clipping notice when applicable, project lessons and any enabled possible-preference candidate with rationales and references (or “No project lessons or preference candidates found”), and “Advisory only. No knowledge changed.” The model does not supply the heading or evidence-range metadata. Render model text as text without executing links, markup, or commands. Persist the validated structured candidate data alongside the display projection so ML-02/ML-03 can create their separate proposal records and reconcile them after reconnect without another model call.
- Commit the message and durable branch tip together before publishing it to either client. An insert or tip-update failure must leave no new durable row, visible entry, or changed branch tip. The ordinary transcript append's log-and-continue behavior is insufficient here. Reuse the same transcript projection for the live result and the saved result after reload. Normal session retention, deletion and branch visibility apply.
- Keep the entry out of model history (including resume), compaction input and resulting digests, and subsequent reflection evidence. Do not make it a conversational turn or agent-recall result when archived. Do not put the Reflection prose into prompt context or treat it as an instruction. Under ML-02 and ML-03, the separately validated structured candidates may be consumed by their respective project-suggestion and personal-preference review flows; those records remain pending and outside active context until the person approves them. The transcript entry itself remains advisory and display-only.

## Outcomes and failure handling

| Outcome | User sees | Side effects |
| --- | --- | --- |
| Busy or invalid arguments | Brief explanation; can run manually when ready | No review, no result entry |
| No eligible evidence | “No completed turns to reflect on yet,” or equivalent when the selected turns have no eligible text | No model call, no result entry |
| Valid result, no lessons or preference candidates | A Reflection entry with reviewed range and no-candidate message | Exactly one saved entry |
| Valid result with only a possible preference | A Reflection entry with the tentative preference candidate, rationale and cited turns | Exactly one saved entry; ML-03 may queue its separate pending proposal |
| Valid result, lessons found | A Reflection entry with up to three cited candidates | Exactly one saved entry |
| Stop, timeout, provider failure, invalid response, stale evidence, or save failure | Clear status with the reason, without dumping evidence or raw provider output | No partial result, no knowledge changes, no automatic retry |
| Session cannot persist transcripts or has no available configured model | Clear unavailability message | No model call, no result entry |

Stop wins until the durable commit boundary. After commit, the result is complete; a late Stop may not retract it. Every terminal outcome releases the busy state. Closing a viewer is not a terminal outcome for a daemon-hosted review.

## Verification and release gates

Use an injected provider, isolated fixtures, and a persisted test session. Do not rely on production credentials or on a live model choosing particular wording.

| Case | Acceptance check |
| --- | --- |
| Evidence to lesson | A user correction and later recorded test pass reach the reviewer with stable, distinct turn references. The saved entry cites both. An omitted audit row does not get represented as a passing test. |
| Preference candidate | With ML-03 inference enabled, one explicit review can return a tentative preference candidate with valid citations in the same provider call; the structured result survives reload. With inference disabled, project lessons still work and no preference candidate is generated. |
| Selection and scope | Enforce the eight-turn and 8 KiB limits, including multibyte text. Verify ordering, actual range, truncation reporting, and exclusion of interrupted turns, earlier generations, inactive branches, and prior reflection text. |
| Empty cases | No eligible evidence makes zero provider calls and saves nothing; an empty `lessons` array with no preference candidate makes one call and saves exactly one labeled no-candidate result. |
| Authority and validation | Inspect the sent request for absence of tools and normal agent context. Invalid citations, malformed or excess output and tool-call responses produce no result. Memory, skills and project files remain unchanged. |
| Session lifecycle | Concurrent requests or a normal turn cannot overlap a reflection on the same session. Exercise explicit Stop before commit, timeout, stale snapshot, provider error, and insert/branch-tip failures. Verify no transcript mutation on failure and that another command can run afterward. |
| Reconnect and context isolation | Detach Studio during an in-flight daemon-hosted review; reconnect and see the same result as in the TUI with one provider call total. Reload the persisted session. Inspect the next normal model request and forced rollover input, digest and archive recall to verify the reflection body does not leak back into model context. |
| Client walkthrough | Invoke the shared command in each client; observe the busy state, cited result and a failure status. Verify the display-only entry appears in the normal transcript, with no new screen or approval control. |

## Decisions, assumptions and non-goals

- **Dedicated review over a normal chat prompt:** isolates the evidence, keeps the call tool-free, and prevents the result from becoming a standing instruction. **Transcript entry over a proposal inbox:** makes v1 useful after reconnect without locking ML-02 into a review or approval schema.
- **V1 defaults for review:** use a 60-second deadline for model inference, request at most 1,024 output tokens, and reject response text larger than 8 KiB even if an adapter does not enforce the token limit. These are internal limits, not new settings. Do not run this durable-result command in non-persistent sessions.
- **Out of scope for ML-01 alone:** automatic or background reflection, applying or dismissing project suggestions, activating personal preferences, skill generation, archived or cross-session review, custom windows, dedicated model routing, new Studio screens, and Factory side effects. ML-02 separately owns project suggestion review; ML-03 extends the response with an optional tentative preference candidate and separately owns preference review and activation. No changes to permission or trust policy.

**Open design questions:** None. This revised spec is ready for user review; implementation planning remains deferred until the revision is approved.
