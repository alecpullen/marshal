# Claude's plan usage in the Studio

## Why

The Studio shows how much of each model provider's plan is used. A Claude account has the same kinds of limit, a
five-hour one and a weekly one, and nothing shows them. A person finds out when a turn fails.

Claude Code can report them. Asked on this machine on 25 December 2026, version 2.1.357 answered in under a second, without
sending Claude a message. Anthropic marks that request as experimental, so an update may change or remove it.

## Decisions

- **U1.** An external agent whose own program reports plan usage is shown beside the model providers, in the same places and
  the same way. Claude Agent is the only one for now.
- **U2.** Marshal asks the user's own `claude` program. It reads no sign-in file, holds no token and calls no address of
  Anthropic's itself. Asking sends no message, so it uses none of the plan.
- **U3.** It is asked at most every five minutes for each account, and only when something wants the reading.
- **U4.** When the program does not answer, or answers something Marshal does not know, the last reading stays with its age
  and "Claude Agent did not report its plan usage". Nothing else is affected. An account with no plan limits, such as an API
  key, or one that is not signed in, shows no meter.
- **U5.** Each account is a reading of its own, so two people's accounts are two rows.

## Not included

Holding factory work before a limit is reached, prices, and usage of other external agents. Pausing at a limit is
`docs/external-agent-limits/`.
