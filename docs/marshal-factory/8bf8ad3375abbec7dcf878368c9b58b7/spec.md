# Agent state tail: status notes stop reading as a new request

## Problem

Long turns re-plan from the start on almost every step. On 2026-12-22 one implementer spent
3 hours 45 minutes and 107 iterations writing no code: 95% of its output was reasoning.
Another asked itself one question 14 times in 25 minutes. Their stored reasoning nearly
always opens by restating the plan.

After every tool result, `Runner.withWorkingState` (`internal/agent/route.go`) appends two or
three messages with `Role: user`: the workspace, the working state (budget and todos) and the
interaction state. The working state's header says "act on the latest user or system message
above". In a long turn that is the original task. Every step therefore ends the way a new
request does.

## Evidence

A settled investigation was replayed with its tail in three places, 20 runs each (12 on
DeepSeek V4.1 Flash, 8 on GLM-5.3-Flash). Matching was by keyword.

| Tail | Restates the plan | Reopens the settled question | Median reasoning, DeepSeek / GLM |
|---|---|---|---|
| user messages (today) | 7 of 20 | 9 of 20 | 202 / 1,042 characters |
| inside the last tool result | 0 of 20 | 4 of 20 | 0 / 94 |
| not sent | 1 of 20 | 2 of 20 | 0 / 0 |

It did not show a difference in whether the next step wrote code (3, 3 and 5 of 20). A
separate probe showed the hosts do keep earlier reasoning, so replay is not the fault.

## Design

- **D1. Fold the tail on the wire.** When a request's last stable message is a tool result, the
  OpenAI-compatible, Responses, Codex and Ollama encoders send the Volatile tail as the end of
  that tool result, inside a `<session-state>` block. No user message follows it.
- **D2. The agent's messages do not change.** `withWorkingState` keeps producing Volatile
  messages, so estimates, compaction, snapshots and the prefix rule work as they do now. The
  stored transcript never holds the state.
- **D3. Anthropic stays as it is.** Its encoder already puts the tail in the same user message as
  the tool result, after the cache breakpoint.
- **D4. Other endings stay as they are.** When the last stable message is not a tool result, such
  as the first request of a turn, a steer or a nudge, the tail is still sent as messages.
- **D5. New header words.** "Current working state (status only, not a request; continue the work
  in progress):". It no longer points back at the task.
- **D6. A no-change nudge.** A turn that has been given a plan and goes 20 model steps without a
  changed file or a finished todo is told once to act on what it knows, or to say what blocks it.
  It is told at most 3 times in a turn.
- **D7. An off switch.** `MARSHAL_STATE_TAIL=messages` restores today's layout, for comparison and
  for a host that rejects the new one.

## Cache

The reusable prefix now ends at the last tool result's own text, not after it. The bytes before
it are unchanged from one request to the next, so automatic prefix caching keeps everything but
that one block boundary.

## Non-goals

Changing what the state says beyond D5, thinking levels, and reasoning replay.

## Acceptance

- In a tool loop, no request to the four encoders ends with a user message the agent made up.
- The live mode, workspace and todos still reach the model on every request.
- `TestPromptPrefixStableAcrossSteps` passes unchanged.
- With the switch set, requests are byte for byte what they are today, apart from D5's words.
