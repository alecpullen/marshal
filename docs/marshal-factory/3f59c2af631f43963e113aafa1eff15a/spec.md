# A thread can make its plans card in a project with no factory settings

## The problem

A thread wrote a spec and four plans for a project that had never used the factory. The
person approved them, and the thread could not make the card that starts them. It tried
five times, then told the person that the factory rejected the workspace, and stopped.
The plans were good; only the settings sent with them were wrong. Marshal misled the
thread each time:

- It said "select native or a published workspace; name one in config.workspace". The
  thread sent `workspace: "native"`. The right setting is `native: true`.
- The answer to that was "workspace unavailable".
- Plans that wait for each other must be named as `key:<key>`. The thread wrote the key
  alone, as the tool's own description suggests, and got "invalid factory tool
  arguments".
- Refusals reached the thread with "unknown tool" in front, although the tool exists.
- Each problem was found one call at a time. Behind the workspace were two more: the
  project has no default models and names no expected checks.

## What changes

**R1. The card fills in what has one answer.** When a plan's settings leave them out, the
card uses the project's only registered repository, that repository's default branch, and
running without a workspace. The card shows these settings, so the person sees them
before starting.

**R2. A plan's key works with or without `key:`** in the card's needs and "not alongside".

**R3. Refusals say what to do.** Naming a plan or item that does not exist says which
name is wrong. `workspace: "native"` is answered with "native is not a workspace: set
config.native to true and leave config.workspace out". The list of required settings
says the same.

**R4. All missing settings in one answer.** When the card is refused, it names every
setting each plan still lacks. For models and checks it adds that the person can set them
for the project in Settings, or say which to use.

**R5. No false "unknown tool".** A refused setting is not reported as a missing tool.

**R6. The thread says what the person can do.** When a card cannot be made because the
person has to choose something, the thread asks that one question instead of stopping.

## What stays the same

- A thread never picks models or expected checks by itself.
- `factory_create_draft` and `factory_submit_plans` keep their rules for what is allowed.
  They only get the clearer messages.
- An outside client learns nothing about items it may not see.

## Not included

- New screens. Default models and checks already have their place in Settings.
