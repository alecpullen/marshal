# ChatGPT requests reuse their cache

## Problem

On 28 December 2026 two factory reviews on `openai-codex/gpt-6.2-sol` used a
ChatGPT Plus plan's whole five-hour window twice without finishing. The second
time took about six and a half minutes. The turn metrics of the four turns that
did any work:

- 24,320 of 1,000,967 input tokens came from the cache (2%)
- 764,160 of 3,547,135 (22%)
- 244,480 of 2,236,611 (11%)
- 421,888 of 2,196,477 (19%)

An agent's requests repeat almost all of the one before. A DeepSeek builder on
the same host reused 91%.

Marshal sends `prompt_cache_key` in the request body. OpenAI's own Codex client
also sends the conversation's id in a `session-id` header, and says why in its
source (`codex-rs/core/src/client.rs`): "ChatGPT derives cache affinity from the
Responses session-id header." Marshal does not send that header.

This is the likely cause. It has not been proved against the live service.

## Rules

- **K1.** Every chat request to the ChatGPT endpoint carries `session-id`, with
  the same value as the request's `prompt_cache_key`.
- **K2.** The value is the hashed key Marshal already derives. Marshal's own
  session id is not sent.
- **K3.** All requests of one session carry the same value, retries included.
  Two sessions carry different values.
- **K4.** A provider built without a session sends no header.
- **K5.** If the endpoint rejects `prompt_cache_key` in the body, the header is
  still sent: it is a separate mechanism.
- **K6.** No other provider's requests change.

## Not included

- The `x-codex-turn-state` token. It must be sent only within one turn, and the
  provider does not know where a turn begins.
- Changing prompts, or how much a reviewer reads.
- How long the factory waits after a refusal. The ChatGPT usage reading
  (`chatgpt-usage`) gives it the reset time.
