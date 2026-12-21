# Spec: Per-model effort levels for DeepSeek models in TUI and Studio

## Motivation
OpenScale hosts multiple model families (DeepSeek, Qwen, GLM, Kimi, MiniMax) with different reasoning/effort options. DeepSeek `deepseek/deepseek-v4.1-flash` supports `none`, `low`, `high`, and `max`, but `factory_defaults` currently omits `thinkingLevels` and the TUI effort picker has no declared levels to show.

## Principle
Thinking/effort levels are a **per-model** capability, never a provider-wide hardcode. Precedence order:
1. User `[models.overrides."<ref>".thinking]`
2. Provider `/models` metadata (when present)
3. Per-model built-in catalog fallback (DeepSeek models only; never applied to unrelated models on the same provider).
