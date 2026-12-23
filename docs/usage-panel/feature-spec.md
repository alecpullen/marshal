# `/usage` dock panel design

## Context

`/usage` currently fetches provider plan-usage data and appends the formatted result as a plain system note in the conversation transcript. The user wants the result to look like the framed surfaces in the bottom area. The existing dock can host a panel above the input while leaving the transcript visible, and the shared TUI chrome draws the panel border.

## Approved design

- Running `/usage` opens a read-only, docked panel titled **Usage**. It uses the shared bottom-area frame and leaves the transcript visible above it.
- The panel immediately shows a brief loading message while the existing provider-usage request runs.
- When the request completes, the panel displays the existing formatted usage report, including the current error message or empty-result message where applicable.
- The report is shown in the panel, not appended to the transcript.
- The panel follows the dock's standard height budget and close behavior. If a report is longer than the available panel area, it is clipped to fit; no new scrolling or navigation is added.

## Decisions and trade-offs

- Use a docked panel rather than a full-frame panel: this matches the bottom-area presentation and keeps conversation context visible, at the cost of showing less of a long report at once.
- Reuse the current provider-usage request and report formatter so the command's data and wording do not change as part of this visual tweak.
- Preserve the existing error and no-usage outcomes inside the panel, avoiding a separate failure or empty-state interaction.

## Assumptions

- Re-running `/usage` is the way to request a fresh report; the panel does not add polling or a refresh action.

## Explicit non-goals

- Changing provider usage collection, caching, or formatting.
- Adding periodic refresh, a refresh key, report scrolling, or report-specific navigation.
- Changing the transcript's rendering for other system notes.
- Hiding the transcript while the usage panel is open.

## Open questions

None.
