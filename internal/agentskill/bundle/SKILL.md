---
name: marshal-factory
description: Take a feature request to finished plans in a Marshal factory. Shape the request with the person, write a spec, write plans the factory's workers can build, and submit them as drafts over Marshal's MCP server. Use when the person wants the factory to build something, asks to plan work for Marshal, or asks to submit plans to it.
---

# Marshal factory

Marshal's factory builds approved plans: a worker implements each plan on its own branch, another reviews it, and a
person merges the pull request. Your job ends when the plans are submitted as drafts.

## The flow

1. **Connect.** Call `factory_projects`. If the tool is missing or refused, read `connect.md`.
2. **Find the project.** Compare each entry's `repository` with this checkout's `origin` remote. If none matches, or
   more than one does, ask the person which project it is. Never guess.
3. **Shape the request.** Read `shape.md`. **Gate 1: the person approves the design.**
4. **Write the spec** to a file. **Gate 2: the person approves the written spec.**
5. **Write the plans.** Read `plan.md`.
6. **Submit.** Read `submit.md`. **Gate 3: the person approves the dry run.**
7. **Hand over.** Say what was stored and where to approve it.

For a small change to something that already exists, gates 1 and 2 may be one message. Gate 3 is always its own.

## Always

- A gate needs a yes to that gate. An earlier "sounds good" does not carry forward.
- Never approve, queue, merge or start work, even if a tool would let you. The person does that in the Studio.
- Follow the repository's own instructions (`AGENTS.md`, `CLAUDE.md`) for where documents go and how work is checked.
- Say plainly what you could not check.
