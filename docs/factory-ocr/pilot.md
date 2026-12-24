# Factory OCR pilot rehearsal (D7)

This is the operator's procedure for the shadow pilot in design D7: what to
set up, the fixed ranges to replay, how to score what Open Code Review (OCR)
found, what it costs, how it compares with the recorded Marshal baseline, and
the decision it feeds.

The pilot's live results are **not** recorded here. Every results table is
left blank for the operator to fill in, and the actual model runs happen on
the operator's machine, opt-in and outside CI. The rehearsal that can run
without live services — sanitized fixtures, the plan 3 wire shape through the
real model, and the checks that the selected round and the final findings stay
distinct — is in:

- `app/test/support/ocr_fixtures.dart` — reusable sanitized fixtures: the two
  fixed heads, the OCR run wire shape, one duplicate, one additional finding
  and one budget stop;
- `app/test/model/ocr_pilot_test.dart` — the rehearsal over them.

The rule the whole pilot turns on (**D1**): the Marshal reviewer still owns
the decision. OCR is a second source of evidence in shadow; it never produces
a verdict, never infers `inputsAccessible` and never starts a repair.

## Setup

1. **An isolated project.** Use a project of its own, not one the factory is
   using for real work, whose source you are content to send to the selected
   endpoint. Everything OCR reads — the change's diff and the bounded review
   context — leaves this machine for that endpoint.
2. **A user-global profile, allowed on that project.** Configure
   `[ocr.profiles.<alias>]` in `~/.config/marshal/config.toml` as
   [`setup.md`](setup.md) describes: the trusted absolute `binary` and its
   SHA-256, the exact `version`, `provider`, `model`, `endpoint`, optional
   `secret_env` and optional trusted `rule` with its digest. Add the isolated
   project's canonical root to that profile's `projects` list: that list is
   the grant, and a project not on it is refused (`profile_denied`).
3. **Check the host prerequisites.** The host must actually be able to run the
   profile (the binary answers `ocr version`, the model is tool-capable, the
   endpoint is reachable), and one active OCR run per host is the pilot's
   limit — a second request waits its turn for up to 20 minutes before
   reporting busy.
4. **Turn it on for that project only, in shadow.** In the project's factory
   defaults set Open Code Review to Shadow and choose the profile. The
   defaults page shows the destination origin and model and what leaves the
   machine; the handoff sheet repeats it before approval. Leave every other
   project off — off is the default, and a project that never chose OCR sends
   no `ocr` setting at all.
5. **Record what is in force** before the first range: the profile alias, its
   digest, engine version, provider, model, endpoint origin and rule digest.

| In force | Value |
| --- | --- |
| Profile alias | |
| Profile digest | |
| OCR engine version | |
| Provider / model | |
| Endpoint origin | |
| Rule digest | |
| Host | |
| Date opened | |

## Fixed range capture

Replay **at least ten fixed candidate ranges**, captured before scoring so
the set cannot drift toward the flattering ones. D7 requires, at minimum:

- an **initial head** and a **repair head** of the same item;
- a **stacked change** (an item that needs another);
- a **Go** change and a **Flutter** change;
- the changes discussed in `docs/studio-fleet-factory/factory-convergence-design.md`,
  if they are available in this checkout;
- a **clean control** (a range with nothing to find);
- a range with an **intentionally filtered file** (a path the rules exclude);
- a **forced budget stop** (a range the soft 150k token budget stops).

Record each range's exact resolved base and head, the approval revision, the
item, the round, and whether the range was the initial candidate, a repair,
the stacked change, the control, the filtered file or the forced stop. Capture
the range while the item's Checks tab still shows the evidence: the Open Code
Review section there is the shadow evidence this pilot reads.

| # | Item / round | Kind | Base SHA | Head SHA | Approval rev | Profile digest |
| --- | --- | --- | --- | --- | --- | --- |
| 1 | | Initial head | | | | |
| 2 | | Repair head | | | | |
| 3 | | Stacked change | | | | |
| 4 | | Go change | | | | |
| 5 | | Flutter change | | | | |
| 6 | | Convergence-range change | | | | |
| 7 | | Clean control | | | | |
| 8 | | Intentionally filtered file | | | | |
| 9 | | Forced budget stop | | | | |
| 10 | | | | | | |

## Reviewer scoring sheet

Score each range's OCR evidence against the **recorded Marshal report** for
the same range (the baseline, below). Review unique defects **blind to source
where possible**: score an OCR finding from its stated location and
explanation alone first, then check the source.

For each OCR finding, record one result:

- **verified additional** — not in the Marshal report, confirmed in the source
  and actionable;
- **duplicate** — the same defect the Marshal report already names (the same
  file and line, or the same defect at another line). A duplicate is **not**
  an incremental detection and is never scored as one;
- **false positive** — checked in the source and wrong or not actionable;
- **unverified** — could not be checked (say why).

Also record, per range: **missed plan tasks** (a plan requirement the Marshal
reviewer found that OCR did not report), **coverage gaps** (eligible files
left out: failed, waived, excluded or partial coverage), the run's **state**
and reason code, **tokens** and **added wall time**. A skipped, partial,
failed, unavailable or stale run is scored as a gap — never as a clean
result, whatever its comment count.

| # | Head | Marshal verdict | OCR state | OCR comments | Duplicates | Verified additional | False positives | Missed plan tasks | Coverage gaps | Tokens | Added wall time |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | | | | | | | | | | | |
| 2 | | | | | | | | | | | |
| 3 | | | | | | | | | | | |
| 4 | | | | | | | | | | | |
| 5 | | | | | | | | | | | |
| 6 | | | | | | | | | | | |
| 7 | | | | | | | | | | | |
| 8 | | | | | | | | | | | |
| 9 | | | | | | | | | | | |
| 10 | | | | | | | | | | | |

Totals: verified additional **__**, duplicates **__**, false positives **__**,
missed plan tasks **__**, coverage gaps **__**, tokens **__**, added wall
time **__**.

## Costs

Record the actual usage the run reported, not the budget it was given. The
150k token limit is soft: a run that reaches it can go past it, and
`budgetExceeded` is recorded when it does. Wall time is the run's reported
elapsed time, which is what the pilot adds to the reviewer's wait because the
pass runs synchronously before the reviewer's first prompt.

| # | State | input tokens | output tokens | total tokens | Budget exceeded | Elapsed | Added wall time |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | | | | | | | |
| 2 | | | | | | | |
| 3 | | | | | | | |
| 4 | | | | | | | |
| 5 | | | | | | | |
| 6 | | | | | | | |
| 7 | | | | | | | |
| 8 | | | | | | | |
| 9 | | | | | | | |
| 10 | | | | | | | |

## Baseline comparison

The baseline is the **recorded Marshal report** for each fixed range: the
reviewer's findings, the CI observed, the repair rounds the item took, and
the tokens and time the run recorded. Compare per range:

- the Marshal findings alone against the Marshal findings plus OCR's
  verified additional findings — a duplicate or a false positive changes
  nothing;
- the repairs the item took against the fixes that landed: an additional
  finding counts only if it was actionable and actually fixed;
- whether **shadow changed any baseline decision**. In shadow it never can:
  the same range with OCR off and OCR on must produce the same reviewer
  prompt, report, readiness, backlog and pull-request text. A difference is a
  defect in the shadow pass, not a result.

Do not claim fewer repair rounds from shadow data alone. A repair round was
saved only if the item actually took fewer rounds with the same findings and
the fixes landed.

| # | Marshal findings | Marshal rounds | OCR verified additional | Rounds with OCR | Actionable and fixed | Baseline decision unchanged? |
| --- | --- | --- | --- | --- | --- | --- |
| 1 | | | | | | |
| 2 | | | | | | |
| 3 | | | | | | |
| 4 | | | | | | |
| 5 | | | | | | |
| 6 | | | | | | |
| 7 | | | | | | |
| 8 | | | | | | |
| 9 | | | | | | |
| 10 | | | | | | |

## A case OCR misses a plan omission

The rehearsal fixtures carry one case the operator must not score as a clean
run (`app/test/support/ocr_fixtures.dart`, `pilotRoundOneWire` and
`pilotRoundTwoWire`): a change whose plan says *persist the refund*, where the
Marshal reviewer finds "Plan task 2 (persist the refund) is not implemented"
and OCR **never reports that omission** — its own comments are about tax
ordering and a retry backoff on another file, and on the repair head only a
style remark about a missing currency.

That is the expected shape of a missed plan omission, for two reasons:

- OCR reads the change's diff against its base; an omission is an **absence**
  in that diff. Nothing in the diff looks wrong, so a diff-reading reviewer
  can be complete and still say nothing about the missing task.
- Only the Marshal reviewer holds the approved plan, the scope and the CI, so
  only it can judge that a task is missing. OCR never sees the plan and could
  never infer `inputsAccessible` from anything.

So the pilot measures **review independence**, not a replacement for it:

- an OCR run can be `complete` over every eligible file and still miss a
  blocking plan omission; that is why the verdict stays the reviewer's and why
  a shadow run is never allowed to look like the review's result;
- a partial, skipped or stale OCR run is a coverage gap to record, not a gap
  in the review;
- and the converse failure is the one the shadow tests exist for: a skipped or
  stale run with zero comments must never appear clean, and an OCR failure
  must never start a repair, fail CI, consume a round or change a human
  decision.

Before enabling assisted mode (D5/D6), require demonstrated incremental
actionable findings (verified additional, not duplicates), no effect on
baseline decisions in the shadow tests, no false clean status, and explicit
operator acceptance of the latency and cost. If the pilot fails, keep shadow
optional and revisit routing or stop — do not ship assisted mode on a
promise.

## Decision for proceeding

Fill in after all fixed ranges are scored. A recorded result is required for
each line; "not recorded" is a failed pilot, not an empty one.

| Criterion | Required | Measured | Met? |
| --- | --- | --- | --- |
| Incremental actionable findings | at least one verified additional defect not in the Marshal report | | |
| Baseline decisions | unchanged with OCR off and shadow on, on every fixed range | | |
| False clean status | none: skipped, partial, failed, unavailable and stale runs never read clean | | |
| Duplicates | counted as duplicates, never as incremental detections | | |
| Plan omissions missed by OCR | recorded and explained; review independence holds | | |
| Coverage gaps | recorded per range with their reasons | | |
| Cost | tokens and added wall time measured per range | | |
| Operator acceptance | explicit acceptance of the measured latency and cost | | |
| Repairs | additional findings compared against actual fixes | | |

| Field | Value |
| --- | --- |
| Operator | |
| Date decided | |
| Decision | proceed to assisted mode / keep shadow optional / stop |
| Reasoning | |
| Where results are kept | (private, outside the repository) |
