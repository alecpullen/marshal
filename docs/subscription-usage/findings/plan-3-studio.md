# Plan 3, the Studio: what the build settled

Notes from executing
[plan 3](../../marshal-factory/5ee79f14bab8430c8104fb3cf6ccedef/plan.md) against
the design's U5. Each of these is a place where the plan's words and the tree
disagreed, and what the code does about it.

## The model is `plan_usage_model.dart`

The plan's contract names `app/lib/src/model/usage_model.dart`. That file
already exists at the branch's base: F7's spend and audit model, which
`usage_section.dart` imports. The plan's model is
`app/lib/src/model/plan_usage_model.dart`, and its tests are
`app/test/model/plan_usage_model_test.dart`.

## Connections draws a *Plans* group, not a card per row

Decision 2 says the meters go "under a provider that reports usage", and U5
"beside each provider". The section draws them as a `Plans` group above its
rows instead: one card per provider that reported usage, each naming its
provider. The reason is the kit, not a preference: `Rows`/`RowItem` have no
slot for content inside a row, so attaching a meter to a provider's row means
extending the kit (`design-system.md` §10: the document, the kit, the gallery
and the goldens together), which is a system change rather than a screen
change.

Two things keep the group honest while it is one:

- the cards follow the section's own provider order, so scanning the group is
  scanning the rows below it, and no card is drawn for a provider the section
  does not list;
- a reading whose provider has no row — the config could not be read, or the
  provider has since been renamed — is still drawn, after the others, rather
  than dropped: it is what the host reports.

**Settled with the person: the group stays.** Decision 2 was amended to it
rather than the code to the original sentence. The alternative — a `RowItem`
slot plus the §10 work, with the group then going away — is a kit change and
not taken in this plan; if the meters are ever wanted in the rows, that is a
design-system change with its own document, gallery and goldens, and the group
goes at the same time.

## A balance line carries no period

Decision 2's exemplar reads "Included $72.50 of $100 · until 15 Jan". The wire's
`UsageBalance` has no period (`web/bridge/contract`): U1 puts the period end on
windows, and the balance is money left. So the drawn line is
`Included $72.50 of $100` / `Purchased $25`, and the month window's meter carries
the reset ("month · resets 13 Dec 14:00") beside it.

## A stale reading still warns

U5 forbids hiding stale data. A reading older than ten minutes is drawn with the
kit's stale treatment, and it still counts for the Overview's warning: a 94%
window read twelve minutes ago may already have reset, and the warning names the
reset time it was told about. Suppressing it would be the safer-looking choice
and the worse one — the person would stop being told a plan is nearly spent
exactly when the readings stop arriving.

## Starting a read while a view is being built

The Overview rebuilds on the readings (decision 4), and a view starts its first
read as it mounts. The model therefore announces that a read has begun one
microtask after it starts, not inline: notifying listeners inside the frame that
mounted the view asks Flutter to rebuild a widget that is already being built.
The end of the read has always been asynchronous and needed nothing.
