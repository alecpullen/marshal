# Marshal Learning acceptance fixes

**Basis** — ML-05 requires each accessible turn to appear once after rollover. ML-03's preference editor test should exercise prefill, editing and confirmation on a styled terminal. The walkthrough tested `main` at `f39ddbf10`. The plans were checked against `main` at `6ba82eeaa`.

## R1. Recall duplicates a user message during repeated compaction

In an isolated project with a 4,096-token model context, one prompt containing the phrase “quartz release decision” triggered repeated in-turn rollover. Recall returned four user hits in the same session. The original was generation 0, turn 0. The other three were turn 2 in generations 1, 2 and 3. SQLite showed the same goal followed by a generated progress summary and continuation instruction in each of those later generations. The same fixture with a 32,768-token model context and ordinary end-of-turn rollover returned one hit.

`rolloverAndContinue` copies the original goal into the rebuilt model prompt so the model can continue the turn. It resets the archival cursor for that wire. The legacy archive stores each copy with a new generation and sequence. Recall's live/archive pairing consumes the live copy against the archive and retains all the archived copies. A global comparison by message text would also erase independently submitted turns that happen to say the same thing.

### Acceptance

- Recall returns one hit for the submitted goal after repeated in-turn rollover. The hit retains its original accessible source reference and works in both Inspect and Quote to draft.
- Recall excludes replayed goals, generated progress summaries and generated continuation instructions in that compaction block from search, inspection neighbours and quote selection. An explicitly requested reference to one of those synthetic rows is unavailable. Assistant answers generated after compaction remain eligible under the existing answer rules.
- Identical text submitted in two genuine turns remains searchable twice, even in one session. Search, inspection and quotes remain project-scoped and use the existing ACP contract.
- Newly written archives carry an internal marker on the generated block. Existing archives recognise the complete legacy block at the beginning of a later generation. An incomplete or unrecognised legacy sequence keeps its existing eligibility. Existing archive rows and FTS entries remain intact.
- Provider prompt content, roles, order and cache anchors are preserved. General history and transcript tools retain their view of the raw archive.

## R2. ANSI styling breaks the TUI preference editor test

`TestPreferencesEditTypesTheNewWording` failed on an ANSI-coloured view even though the composer rendered the expected wording. It compared the raw view to a contiguous plain-text substring. ANSI codes around the prompt glyph split that substring. An isolated run stripping ANSI before this assertion passed the complete test.

### Acceptance

- The test checks the prefilled wording in plain text and still fails if it is missing.
- The test still checks that typing does not write, Enter submits the expected revision and edited wording, and the prior memory filter is restored.
- The change is confined to the test. TUI styling and behavior are preserved.

The two Factory plans have no dependencies on each other.
