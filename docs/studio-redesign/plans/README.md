# Studio redesign — implementation plans

These plans carry out phases R0–R7 of [the redesign](../README.md). They
follow the `marshal-writing-plans` skill
(`internal/skills/builtin/marshal-writing-plans.md`). They are run one task at
a time, with one commit per task, titled `<plan-slug>: task N — <title>`.

The rules in [`../../studio-flutter/plans/README.md`](../../studio-flutter/plans/README.md)
apply here too:
- steps are written as prose;
- names are pinned;
- verification runs on Linux;
- the design system binds every UI task;
- goldens are generated on Linux;
- no test reads the developer's machine.

## Order

| # | Plan | Runs after |
|---|---|---|
| 1 | [R0 Ember v3](2026-12-21-r0-ember-v3-plan.md) | `main` |
| 2 | [R1 Structure](2026-12-21-r1-structure-plan.md) | `main`; may run beside 1 |
| 3 | [R2 Now, desktop](2026-12-21-r2-now-desktop-plan.md) | 1, 2 |
| 4 | [R3 Work item](2026-12-21-r3-work-item-plan.md) | 1, 2; may run beside 3 |
| 5 | [R4 Work](2026-12-21-r4-work-plan.md) | 3 |
| 6 | [R5 Phone List](2026-12-21-r5-phone-list-plan.md) | 3, 4, 5 |
| 7 | [R6 Triage](2026-12-21-r6-triage-plan.md) | 6 |
| 8 | [R7 Palette and keys](2026-12-21-r7-palette-keys-plan.md) | 3 |

## The visual loop: building towards a picture

The design was settled with mockups, and an executor must not redesign it.
Any task that changes what a screen looks like carries a **Reference**
section. Its executor works through the loop below.

### 0. Make sure the mockups are in your checkout

The mockups are committed in `docs/studio-redesign/mockups/`. If your
checkout predates that, because its base is a `main` from before the spec PR
merged, extract them into the gitignored `.marshal/` folder rather than into
`docs/`. That way they never end up in your commit:

```bash
test -f docs/studio-redesign/mockups/README.md || {
  git fetch origin studio-redesign-spec
  mkdir -p .marshal/mockups
  git archive origin/studio-redesign-spec docs/studio-redesign/mockups \
    | tar -x -C .marshal/mockups --strip-components=3
}
```

Then read every `mockups/<file>` in a plan as `.marshal/mockups/<file>`. The
spec itself (`design.md`, `architecture.md`) can be read the same way, with
`git show origin/studio-redesign-spec:docs/studio-redesign/design.md`.

### 1. Look at the target

Open each PNG the task names with `image.view`, for example
`image.view {"path": "docs/studio-redesign/mockups/desktop-now-stopped.png"}`.

The task also names the matching `.html` file. Read it for exact strings and
for which elements are grouped together. Measurements come from the task's
**Measurements** list, never from the HTML. The mockups were drawn at
today's type sizes, and Ember v3 is one step larger (see
`../mockups/README.md`).

If the model has no vision, `image.view` tells you so, or the image is
dropped. Then build from the **Measurements** list and the HTML alone, and
say so in the task's report.

### 2. Build

Use only the kit and tokens. The design-rule tests reject anything else.

### 3. Render your result

```bash
UI_SHOTS_WIDTHS=1440,390 scripts/ui-shots.sh "<screen name>"
```

The script prints the absolute path of each PNG it writes, named
`<screen>--ready--<width>px.png`. Open the ones for the widths the task names
with `image.view`.

### 4. Compare and fix

Put your render beside the mockup and go through the task's **Check** list
one item at a time. Each item is a yes/no question about the picture, for
example "Is the selected row's fill `selected`, with no border?". Fix every
*no*, then render again. Two rounds is normal. If you reach a fourth round,
stop and report the items that still fail.

### 5. Report

The task's report lists:
- the paths of the final PNGs;
- the mockup each one was compared with;
- each Check item, answered;
- anything that differs from the mockup on purpose, with the spec decision
  that requires it. The usual reasons are the v3 type step and D2's real
  wording.

### 6. A person looks

After the phase's last task, the lead (or the user) opens the final renders
beside the mockups. The subagent reviewers in
`.marshal/skills/marshal-reviewing-work.md` cannot see images, so this step
is the visual lane. A plan is not finished until it is done.

## What the pictures do not decide

- **Values**: type sizes, spacing, colours and radii come from `design.md`
  §9 and `tokens.dart`.
- **Words**: what each row and pane says comes from the bridge (D2). The
  mockups' text is sample data.
- **States the mockups do not show** (loading, empty, error, stale,
  unavailable): `StateMessage`, placed where the mockup puts content.
