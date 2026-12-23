# Choosing the model and effort of a Marshal conversation

## What is missing

A conversation on Marshal's own agent shows its model beside the message box, and the
Studio offers no way to change it. The start composer says "The project default". A
person who wants one conversation on another Ollama Cloud or OpenAI-compatible model has
to change the project's defaults for every conversation.

`docs/external-agent-options/` adds Model and Effort menus for external agents. This
gives Marshal's own conversations the same menus in the same places.

## Decisions

- **M1.** The two routes that part 1 of external agent options adds, `GET` and
  `POST /api/sessions/{id}/agent-options`, also serve a session on Marshal's own agent.
  This replaces that feature's decision to refuse them there. The answer has the same
  shape: one option of category `model`, and one of category `thought_level` when the
  current model has an effort control.
- **M2.** The models offered are the ones the session's own config can run: every model
  its configured providers were last seen to offer, the configured slots, the override
  keys and the model in use. A provider that the privacy setting forbids is left out.
  Embedding models are left out where they are known to be such.
- **M3.** A choice belongs to one session, is stored with it and survives a restart. It
  changes no config file, no project default and no other session.
- **M4.** A model chosen while a turn runs applies from the next message. An effort
  chosen while a turn runs applies as `session/set_effort` applies it today.
- **M5.** Changing the model keeps the chosen effort when the new model offers it, and
  otherwise returns to the new model's own default.
- **M6.** The choice covers the conversation's own turns. Small background jobs, the
  reviewer slot and subagents with a model of their own keep theirs.
- **M7.** A factory worker's session refuses a change: its item decides its route. The
  Studio shows its model as a label, as today.
- **M8.** The start composer offers the same two menus for Marshal's own agent. They
  open on the project's default, which sends nothing.

## Not in scope

The TUI's `/models`, which changes the user's default, editing defaults from the
composer, and choosing a different provider account.
