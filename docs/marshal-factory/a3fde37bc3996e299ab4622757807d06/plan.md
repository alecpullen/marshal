# Plan: Per-model effort levels (`none`/`off`, `low`, `high`, `max`) for DeepSeek models in TUI & Studio

## Task 1 — Resolve thinking options per model (never provider-wide)
Files: `internal/llm/provider/thinking_options.go`, `internal/llm/schema/` (where `ResolveThinkingOptions` lives), and tests beside each.
1. Inspect `schema.ResolveThinkingOptions` and the OpenAI-compatible provider model metadata path.
2. Enforce strict per-model precedence:
   1. Explicit user override (`[models.overrides."<ref>".thinking]`) — always wins.
   2. Model metadata returned by the provider's `/models` endpoint (if it advertises thinking/effort levels).
   3. Per-model built-in catalog fallback for DeepSeek models (e.g. `deepseek/deepseek-v4.1-flash` -> `none`/`off`, `low`, `high`, `max`), **never** a provider-wide hardcode for all `openscale.so` models.
3. Verify `ThinkingOptionsFor` returns those levels so both:
   - the TUI effort selector offers `off`/`none`, `low`, `high`, `max` for `openscale.so/deepseek/deepseek-v4.1-flash`, and
   - Studio's `factory_defaults` reports `thinkingLevels` for it while leaving non-DeepSeek models untouched.
4. Add unit tests confirming:
   - `openscale.so/deepseek/deepseek-v4.1-flash` resolves `off`/`none`, `low`, `high`, `max` and rejects unknown levels.
   - Non-DeepSeek models on `openscale.so` do NOT inherit DeepSeek's levels.
   - Explicit user `[models.overrides]` override both metadata and catalog defaults.

## Verification
- `go test ./internal/llm/provider/... ./internal/llm/schema/... -run 'Test.*Thinking|Test.*Effort' -v`
- `go vet ./internal/llm/...`

## Scope
No wire contract changes, no journal format changes.
