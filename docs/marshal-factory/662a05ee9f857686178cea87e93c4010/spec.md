# ChatGPT plan usage in the Studio

## Problem

Marshal reads a ChatGPT subscription's usage only from the headers on a model
response. The reading stays in the memory of the process that made the request.
The daemon collects readings from its control agent and from the project
children, never from a factory worker's own process. So a factory reviewer
running on `openai-codex` spends the plan, and the Studio shows nothing for it:
no meter in the Inference panel, and nothing for the factory's limit and spill
rules to act on. Before the first response there is no reading anywhere.

Ollama Cloud and OpenCode Go do not have this problem, because the control
agent asks their usage endpoints once a minute.

## What changes

Marshal asks ChatGPT for the plan's usage the way it asks the other two. The
reading then travels the path that already exists, to the Inference panel, the
tray, the pickers, the Order page and the factory's limit rules.

OpenAI's own Codex client makes this request: `GET {base}/wham/usage`, with the
base URL `https://chatgpt.com/backend-api`. The path and the answer's fields
were read in its source (`codex-rs/backend-client`). The request has not been
tried from Marshal with a real sign-in.

## Rules

- **C1. Asked like the others.** An `openai_codex` provider whose base URL is
  `https://chatgpt.com/...` has a polled reading. The existing holds apply: at
  most one request a minute per provider, and `Retry-After` on a 429.
- **C2. The sign-in goes only to ChatGPT.** Any other scheme, host, subdomain
  or provider type has no reader. A redirect to another host is not followed.
  The token and the account id appear in no error, URL or log line.
- **C3. Same windows, same words.** The primary and secondary windows are
  labelled from their length by the function the response headers use, so they
  read "5 hours" and "week". The plan name comes from the answer.
- **C4. The newest reading wins.** A response's reading that is newer than the
  polled one is still the one shown.
- **C5. Reading usage does not disturb the sign-in.** The request uses the
  normal token source, which renews an expired token. A renewal in progress is
  not cancelled when the caller gives up. A refused token is reported and never
  forces a renewal or removes the sign-in.
- **C6. Failure is a sentence.** Signed out, refused or unreadable, the
  provider keeps its last reading beside a short error. Other providers'
  readings are unaffected.
- **C7. It is called ChatGPT.** The provider `openai-codex` reads "ChatGPT"
  wherever the Studio names a provider. A provider the person named themselves
  keeps that name.
- **C8. Tests stay off the network.** A poller built without a sign-in
  resolver reports an error and sends nothing.

## Not included

- Collecting response readings from factory workers. The usage belongs to the
  account, so the control agent's request already covers them.
- Credits, spend controls and the separate limits of individual models, which
  the same answer carries.
- Changing any limit, spill or order setting. The factory's existing rules
  apply to ChatGPT once it has a reading: by default a window at 95% or more
  holds the next turn on it.
- Any new screen or control.
