# Subscription usage 3: the Studio shows it

Factory: `key: subscription-usage-3`, `needs: [subscription-usage-2]`, `notAlongside: []`.

The Studio shows each subscription provider's windows and balances: in
Connections beside the provider, in Settings › Usage as a *Plans* group, and on
the Overview as a warning when a window passes 90%.

- **Design:** [design.md](../design.md), U5.
- **Authored against:** `main` at `91c3eb2d4`, plus plans 1 and 2.
- **Executed as:** one commit per task,
  `subscription-usage-3: task N — <title>`.

Before changing anything under `app/lib/src/ui/`, read
`docs/studio-flutter/design-system.md`: it is normative there. Re-read every
anchor below on `main` before starting: line numbers move.

## Findings

1. **The meter exists.** `app/lib/src/ui/kit/meter.dart` is the kit's
   labelled bar "for capacity and quota" (design-system §5).
2. **Connections.** `app/lib/src/ui/settings/connections_section.dart` lists
   providers with a probe action and `_ProbeAnswer` (around line 420);
   `app/lib/src/model/connections_model.dart` holds its state.
3. **Usage.** `app/lib/src/ui/settings/usage_section.dart` is "Usage and
   audit": spend and tokens by project, role or model, the audit log and the
   disk.
4. **Overview and attention.** `app/lib/src/model/overview_model.dart` and
   `app/lib/src/ui/overview/overview.dart` build the Overview;
   `app/lib/src/model/attention.dart` defines attention entries and where
   each came from.
5. **Rules.** Screens use the kit only, and every number and colour comes
   from `tokens.dart`. Every screen handles loading, empty, stale, error and
   unavailable, and registers fixture cases in `app/test/support/screens.dart`.
   Unlabelled controls get tooltips. `app/test/` holds the tests that enforce
   this.

## Decisions

1. **A usage model** in `app/lib/src/model/` reads `providerUsage()` per host
   in scope: when Connections, Usage or the Overview is shown, and again each
   minute while one stays open. It holds, per host and provider, the reading,
   its age and its error.
2. **Connections:** under a provider that reports usage, one meter per
   window, labelled with its name and reset ("5 hours · resets 14:00"), and a
   line per balance ("Included $72.50 of $100 · until 15 Jan"; "Purchased
   $25"). The reading's age shows when it is over a minute. A stale reading
   (over ten minutes) uses the kit's stale treatment. An error shows as the
   kit's error line beside the last reading.
3. **Settings › Usage:** a *Plans* group above the spend chart, with one row
   per host and provider, using the same meters and lines. It is absent when
   no provider reports usage.
4. **Overview:** a warning for each window at or above 90%, naming the
   provider, the host and the reset time, and opening Connections on that
   host. It comes from the usage model, not the bridge's attention feed, and
   says so in its source if it is shown as an attention entry. It goes away
   when the window drops below 90%.
5. **No reader, no meter.** A provider without a reading shows nothing new.
   The Studio never draws an empty meter or a 0% it did not read.

## Non-goals

- Changing the spend chart, the audit log or the disk view.
- Any setting for the warning's threshold (90% is fixed).
- The factory's threshold setting (plan 4).

## Contracts

- `app/lib/src/model/usage_model.dart` (new): the per-host, per-provider
  holdings, and the windows at or above 90%.
- If the kit's meter cannot show a reset label or a stale state, extend it
  through the design system first (design-system §10): the document, the kit,
  the gallery and the goldens together.

## Tasks

### Task 1: The usage model

1. Write the model (Decision 1) over the client's `providerUsage()`.
2. Tests: holdings per host; a host that fails keeps its last reading with
   the error; windows at or above 90% are listed; nothing is read when no
   view is open.

**Verify.** `cd app && flutter analyze && flutter test test/model/usage_model_test.dart`

### Task 2: Connections

1. Add the meters and balance lines under each provider (Decision 2).
2. Register screen cases: a legacy Ollama plan (two windows), a current plan
   (balance and month window), Codex (two windows), a stale reading, an error
   beside a reading, and a provider with no reading.
3. Tests: the windows and resets render; the stale treatment shows past ten
   minutes; a provider without a reading shows no meter.

**Verify.** `cd app && flutter analyze && flutter test test/ui/settings_connections_test.dart test/states_test.dart test/tooltips_test.dart test/overflow_test.dart test/design_rules_test.dart`

### Task 3: Settings › Usage and the Overview

1. Add the *Plans* group (Decision 3) and the Overview warning (Decision 4).
2. Register screen cases for each.
3. Tests: the group is absent with no readings; the warning appears at 90%,
   names the host and reset, opens Connections, and leaves below 90%.

**Verify.** `cd app && flutter analyze && flutter test test/ui test/states_test.dart test/tooltips_test.dart test/overflow_test.dart test/design_rules_test.dart`

## Verification

1. `cd app && flutter analyze && flutter test`
2. The gallery goldens on Linux, regenerated only if the kit changed
   (`flutter test --update-goldens test/gallery_test.dart`).
3. Revert each alone and watch a named test fail: the no-reader rule; the
   stale threshold; the 90% warning.
4. Render the new screens with `scripts/ui-shots.sh` and attach the PNGs to
   the PR.
