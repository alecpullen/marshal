# Work item 4 — provider concurrency tests

Factory: `key: async-title-4`, `needs: []`, `notAlongside: []`.

Design: [`../async-title-design.md`](../async-title-design.md) assumptions A1
and A2.

## Goal

Item 1 makes Marshal hold two requests against one provider at a time: the
turn's main request and the title. This item proves, per backend, that doing so
is safe — that the adapters keep the two streams independent, that a second
request is accepted while the first is streaming, and that the streams do not
share mutable state.

It changes tests only. If a backend is found to corrupt state under concurrent
`Chat` calls, stop and report it: that is a bug, not something to paper over in
the test.

## Depends on

Nothing. This item can run in a lane alongside item 1.

## Files

- new `internal/llm/provider/concurrency_test.go` (or three files, one per
  backend, if the shared helpers grow past a screen — keep the helpers shared)

## Task 1 — a two-request server

Write one `httptest` handler per wire format, parameterised by a "release"
channel so the test controls ordering:

- The handler records each request (path, headers, decoded body).
- The **first** request is held until the second arrives (with a timeout so a
  broken adapter fails instead of hanging).
- Both then stream a distinct, recognisable answer, each with its own content,
  so a crossed stream is detectable.
- Each response is a valid stream for its format: SSE `data:` frames ending with
  `data: [DONE]` for the OpenAI-compatible and Anthropic paths; newline-delimited
  JSON ending with `done: true` for Ollama-native.

## Task 2 — one test per backend

Build each provider the way its existing tests do (mirror the setup in
`openai_compatible_test.go` / `anthropic_test.go` / `ollama_native_test.go`,
with the base URL pointed at the test server), then:

1. Start request A with a context and consume its channel in a goroutine.
2. Wait until the server reports A is held.
3. Start request B (a title-shaped request: different messages, small
   `max_tokens`) while A is still streaming.
4. Assert the server saw **both** requests concurrently — the hold only releases
   once B arrives, so success proves A was not finished first.
5. Drain both. Assert each channel yields its own text and its own completion
   event, and neither yields the other's text.
6. Assert the adapter did not mutate A's request when building B (the recorded
   bodies differ exactly where the test made them differ).

Subtests: `TestConcurrentChatOpenAICompatible`,
`TestConcurrentChatAnthropic`, `TestConcurrentChatOllamaNative`.

## Task 3 — independent cancellation and timeout

One test, per backend or table-driven over the three:

- Start A, hold it, start B with a context cancelled immediately.
- Assert B returns `context.Canceled` promptly and A keeps streaming to
  completion.
- Repeat with a per-request deadline on B: B returns `context.DeadlineExceeded`,
  A is unaffected.

This is the behaviour item 1 relies on when the join grace expires (B is the
title, A the main request).

## Task 4 — the serializing provider

Add one more server variant: it accepts A, and for B it *holds the connection
open without responding* until A completes (the Ollama `num_parallel=1` shape).
Assert:

- the adapter does not fail, time out client-side, or close the stream while it
  waits;
- when A completes, B is served and its stream completes normally.

This is the case that a call-time title deadline would have broken; the test
documents the shape the design relies on. If an adapter applies a client-side
timeout that cannot be configured away, the test should fail and the finding
belongs in the design doc, not in a relaxed assertion.

## Verification

```bash
gofmt -l internal/llm/provider
CGO_ENABLED=1 go test ./internal/llm/provider -run 'Concurrent' -race -count=1 -v
CGO_ENABLED=1 go test ./internal/llm/provider -count=1
```

Run with `-count=1` and `-race`: the point is the absence of shared-state
races, which a cached pass would hide.

## Done when

- The three backends pass concurrent, cancellation and serializing cases under
  `-race`.
- A deliberately introduced shared mutable field in one adapter (e.g. a request
  reused across calls) makes at least one of these tests fail.

## Risks

- Keep every held request bounded by a test timeout; an unbounded hold turns a
  regression into a hung CI job.
- Do not assert on wall-clock durations.
- These are unit tests with in-process servers: no real endpoint, no network.

## Non-goals

- Testing the agent's title lifecycle (items 1 and 2).
- Load or throughput testing.
- Changing any adapter's behaviour.
