# A factory builder works unattended in its own folder

## The problem

Auto does two things at once: it answers every approval, and it turns on System access, Marshal's permission to work outside
the workspace. A factory builder that runs with Auto therefore has System access to the whole computer.

Provider lists rule L11 turned Auto on for every builder a pool puts on an external agent, and #890 turned it on when a person
switches an approved item to an agent. Both gave the same reason: an agent without Auto stops at its first command.

That reason is wrong. In Act without Auto, Marshal already allows ordinary work in the workspace: edits, builds, tests and
programs. Of the 90 most recently updated items on 28 December 2026, 81 were approved with Auto off. The commands still
readable from recent builders, 897 of them and 52 of those from Claude, were judged again with Auto off:

- 890 were allowed without a question.
- 7 asked. All seven ran `pip install` from a virtual environment inside the builder's own checkout, such as
  `.venv/bin/pip install -q numpy`.

Marshal reads every `pip install` as a change to the computer, whichever environment it installs into. That one mistake is what
stopped the Claude builder.

## Rules

- **B1 A builder runs in Act without Auto.** This holds for every implementer: on a Marshal model, on an agent a pool chose,
  on an agent an item names, and for a saved session that is loaded again. No route change turns Auto on.
- **B2 An item's `implementerAuto` decides nothing.** It is still accepted, stored and returned, so clients and stored items keep
  working. A difference in it never makes a route change read as a change to the approved work.
- **B3 Installing into the workspace's own environment is workspace work.** `pip install` is a workspace write when the program
  that runs it is `<environment>/bin/pip`, `pip3` or `python…` and that environment's folder is inside the workspace or a
  scratch folder. The environment does not have to exist yet, because the same command often creates it.
- **B4 Any other `pip install` still asks.** That covers a `pip` found on the PATH, an environment elsewhere, a path starting
  with `~`, and an install with `--user`, `--prefix`, `--root` or `--python` after the word `install`.
- **B5 `python -m pip` is judged as `pip`.** Today it is an unknown program and is allowed anywhere.
- **B6 Work outside the folder asks a person.** A builder's question reaches the item as it does now. A person can still turn
  Auto on for one running builder from its session.

## What this does not do

This is a check of commands, not a sandbox. Marshal asks before file-tool edits outside the workspace, destructive commands
aimed outside it, and changes to the computer's packages or settings. A shell command that writes outside in some other way, such
as a script that does it, is not noticed, with or without this change. A `pip` whose path is a variable is an unknown program and
runs without a question, as today. Closing that needs the builder to run contained, which is
separate work.
