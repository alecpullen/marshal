# An external agent's model and effort

## What is missing

A conversation on Claude Agent has no way to choose Claude's model or effort. The
adapter offers both: `session/new` answers with `configOptions`, one of category `model`
and one of category `thought_level`, each with its values and the one in use. Marshal
reads only the option for the permission mode.

The Studio also names the wrong model. The *Route* row and the agent lists show the
model Marshal's own agent would use in that project, such as a DeepSeek route. Marshal
uses that model for titles and other small jobs in such a session, but never for its
turns.

One more fault is on the same path. When Marshal reopens an agent's session after a
restart, it discards the answer to `session/load`, so it does not know the agent's modes
and stops applying the session's Ask or Act mode to it.

## Decisions

- **O1.** Marshal reads the options an agent offers whose category is `model` or
  `thought_level`. It calls them agent options. Every other option is ignored, and the
  permission mode stays Marshal's: an agent option never changes it.
- **O2.** A person's choice belongs to one session. It is stored with the session, is
  applied before the next prompt, and survives a restart of Marshal and of the agent's
  process. A choice made while a turn runs applies from the next one.
- **O3.** Options are applied in the order the agent lists them, and what the agent
  answers after each change is what the next one is checked against, because a model can
  change which effort levels exist.
- **O4.** A choice the agent no longer offers does not stop the turn. The turn runs on
  what the agent has, a system message says so by name, and the choice is dropped.
- **O5.** A session with no choice runs on the agent's own settings, as today.
- **O6.** Marshal remembers the options each configured agent last offered, so that a
  conversation can be started with a choice before the agent has run. They come from
  the last session or the last test of that entry, and are forgotten when the entry's
  command changes or the entry is removed. They hold no secret and no account detail.
- **O7.** For a session on an external agent, every place that names the model it
  answers on names the agent's model, and its effort when it has one. When the agent has
  not said, no model is named. Marshal's own route is never shown for it.
- **O8.** `session/load`'s answer is read as `session/new`'s is, for the modes and for
  the options.
- **O9.** The Studio offers the options in two places: beside the message box of a
  conversation on an external agent, and in the start composer once an external agent is
  chosen. Both list exactly what the agent offers, in its words, with its descriptions.
- **O10.** A change of a session's option is refused for a session on Marshal's own
  agent, for an option or a value the agent does not offer, and by a daemon too old to
  know the call. The Studio says why and keeps what was shown before.

## Not in scope

A default model per agent or per project, the same controls in the TUI, options of other
categories, factory workers on external agents, and more than one account per agent.
