See `docs/who-did-what/audit-wording.md` (design, 17 December 2026), D7 and D8, as submitted with Audit 4 (item 056be2f036ee06f90ce54d74bdcf9837).

D7: the daemon writes each state-changing record's words (a summary fragment), from one table beside the routes, with a test that every recorded route and state-changing MCP tool has one.

D8: a settings route records which fields it changed; a value is recorded only for a field on an explicit allowlist of plain settings (counts, durations, percentages, booleans, model references). Bodies, secrets, tokens, URLs, addresses, prompts, plans and free text are never recorded.

Non-goals: recording request bodies, old values, or any value not on the allowlist; coalescing repeated records; a second audit store or editing records.