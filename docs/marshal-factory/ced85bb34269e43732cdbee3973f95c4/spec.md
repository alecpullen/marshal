# When an external agent's account reaches its limit

## Why

A Claude subscription has a 5-hour limit and weekly limits. When a factory worker on Claude Code reaches one, its turn
fails. The factory does not recognise the failure, so the item stops and asks a person what happened. Every other item on
that account then fails the same way. When a model provider such as Ollama reaches its limit, the factory already does
the right thing: it pauses that provider, gives the lane back, and sends the turn again later. An external agent should
be treated the same. This is also needed before an external agent can join a routing list.

## Decisions

- **A1. A used-up account pauses the agent, not the item.** The worker is parked in the same round, its lane is freed, no
  round is spent and nobody is asked. When the pause ends, the same turn is sent again in the same conversation.
- **A2. The pause lasts until the account's limit resets.** The agent says when that is, so the pause ends one minute
  later, even when that is days away. With no time given, the pause grows from five minutes to an hour, as it does for a
  provider.
- **A3. Other items on that agent wait too.** A queued item whose implementer is that agent does not start until the pause
  ends. Items on other agents and on models are not affected.
- **A4. A limit on one model pauses that model only.** Claude has weekly limits for single models. Reaching Opus's leaves
  items on Haiku running.
- **A5. A short refusal is a short pause.** Too many requests at once, or an overloaded service, pauses for the usual five
  minutes and is not described as a used-up account.
- **A6. Only what the agent reports in a structured way counts.** Marshal reads the agent's error code and data, never the
  wording of its message. An agent that reports neither behaves as it does today.
- **A7. A person's own conversation says it plainly.** The turn ends with "Claude Agent has reached its usage limit" and
  the agent's own words. Marshal does not resend a person's message by itself.
- **A8. The Studio names the agent.** Work, Overview and Health show "Claude agent" with the time the pause ends, where
  they show a paused provider now.

## Not included

- Using a different account or model while one is paused. A person can still change an item's route.
- Showing how much of the account is left before it runs out.
- External agents in a routing list, and separate accounts for each person.
