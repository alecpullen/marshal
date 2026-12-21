# Agent stream activity and large-write resilience — spec

## Problem

The agent's idle watchdog (`internal/agent/chat.go`, `Runner.watchIdle`) cancels
a request when no `schema.ChatEvent` has arrived for `effectiveIdleTimeout`
(default 5m). The stream loop stamps `lastEvent` on every event, and the comment
beside it says any delta counts, including tool-call deltas. But no provider
emits an event for tool-call argument pieces:

- **OpenAI-compatible** (`internal/llm/provider/openai_compatible.go`, the
  stream loop around the `choice.Delta.ToolCalls` handling): it appends to
  `streamingToolCallBuffer` and sends nothing.
- **Anthropic** (`internal/llm/provider/anthropic.go`, `input_json_delta` case):
  it writes to `buf.args` and sends nothing. `ping` is a no-op.
- **Responses** (`internal/llm/provider/openai_compatible_responses.go`,
  `response.function_call_arguments.delta`): it writes to `buf.arguments` and
  sends nothing.
- **Usage-only chunks and SSE comment heartbeats:** the SSE decoder
  (`internal/llm/streaming/sse.go`, `Decoder.Next`) drops comment lines and
  returns a data-less event, which the OpenAI loop skips (`if data == ""`).

So while a model streams a large `file.write`, bytes arrive steadily but the
agent sees silence and cuts the turn off at 5m. On 2026-12-21, factory item
Studio redesign R1 (#663) died three times at the same point: "about to write
app/lib/src/ui/places/thread_place.dart", then "no stream activity from
deepseek/deepseek-v4.1-flash for 5m0s", with 86 bytes of text salvaged.

Other harnesses avoid this by treating argument deltas and pings as activity
(Claude Code, Codex CLI, Cline). They also surface write progress live, and
continue a cut-off write instead of repeating it (Aider, Roo).

## Requirements

- R1 Every provider emits a progress event for each tool-call argument piece.
  The OpenAI-compatible provider also emits one for each usage-only chunk and
  each heartbeat (an SSE event with no data). The Anthropic provider emits one
  for `ping`. A progress event carries the tool name and the cumulative argument
  bytes for that call.
- R2 Progress events reset the idle watchdog and are ignored by every other
  consumer. The existing consumers switch on `Type` with no `default`, so a new
  type is ignored without changing them.
- R3 While tool arguments stream, the session activity reads
  `writing <tool> … <N> KB`, updated at most once per second.
- R4 When an attempt ends by idle timeout or request ceiling after at least
  8 KiB of tool arguments streamed, the reconnect resend appends one user note:
  the previous response was cut off while streaming `<tool>` arguments
  (`<N>` KB); write large files in parts (`file.write` with the first part, then
  `file.edit` to append) and never repeat the whole content in one call. This
  happens at most once per runner step. The partial call is never executed.
- R5 The `file.write` tool description advises writing files over about 300
  lines in parts, and preferring `file.edit` for changes to existing files.
- R6 The idle default stays 5m. No wire or persistence change.

## Acceptance

- A fake OpenAI-compatible stream that sends only tool-argument chunks, every
  2s, for longer than a 1s test idle bound completes with the tool call intact.
  The same stream with real silence still times out.
- The Anthropic, Responses and heartbeat cases are covered the same way.
- The activity label updates while arguments stream.
- After an idle cut-off with 8 KiB or more of tool arguments, the resent request
  ends with the cut-off note, and only once.
