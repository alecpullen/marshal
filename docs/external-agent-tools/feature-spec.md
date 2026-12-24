# Marshal's tools for external agents

Status: approved 2026-12-24. Built as plan 4 after `docs/marshal-threads/`, on the tool server
its plan 3 adds.

An external agent working in a project, such as Claude, gets the Marshal tools it has no
equivalent for, with access that belongs to its session.

## 1. What happens today

Checked on 2026-12-24 with Claude Code 2.1.357 and adapter 0.119.2, started the way the Studio
starts it, in an empty repository.

| Question | Answer |
|---|---|
| Does Marshal give it any tools? | No |
| Does it load the person's own Claude setup? | Yes: servers, plugins and skills |
| Does it have factory tools? | Yes, where `marshal mcp setup` was run: 25, through that machine-wide credential |
| Do those include discarding items, and starting, messaging and cancelling agents? | Yes |
| Did it ask before a factory read? | No |
| Can it ask the person a question? | Yes, its question arrives as a form Marshal already shows |
| If Marshal passes its own server named `marshal`? | It replaces the person's; the others stay |

So today a Claude agent either has no factory at all, or every project that credential covers.

## 2. Decisions

- **E1. Every external agent's session is given one server, named `marshal`.** It is the tool
  server threads use, with another list. Because of its name it replaces the machine-wide one
  inside the Studio. Nobody has to run `marshal mcp setup` to use an agent in the Studio; it
  stays for agents run outside it.
- **E2. The list is what an agent cannot do for itself.**

  | Tools | For |
  |---|---|
  | Factory reads: projects, defaults, items, status, health, queue, activity, transcripts, timeline | Knowing what is being built, and why something stopped |
  | Create or submit drafts, and revise its own | Turning what it found into work for the factory |
  | Search and read this project's earlier transcripts | Finding what was already tried or decided |
  | Read the saved lessons: what people have asked for, and what is known about this project | Working the way the person has asked before |

- **E3. It is not given** file, search, shell, Git, todo or question tools. Its own do those,
  and a second set costs context and makes it choose between two.
- **E4. Access is the session's.** It covers the session's project, follows that project's
  Marshal access settings, and ends with the session. No setting widens it past E2: approving,
  answering, starting, stopping, reordering, discarding and merging are refused by the daemon.
- **E5. Marshal applies the session's mode itself** and does not count on the agent to ask.
  Reads run. Creating or changing a draft follows the rules a Marshal agent's does in Ask, Edit
  and Auto, and an approval is the Studio's usual card.
- **E6. The person's own servers, plugins and skills stay** in an ordinary session. They are
  their own setup. Threads load none of them, as their spec says.
- **E7. The agent is told the tools exist** by the server's own instructions, in a few lines:
  read the lessons before starting, look for earlier work, and offer large work to the factory.
- **E8. A server that cannot start** does not stop the session. The name `marshal` is still
  taken, so the machine-wide credential does not come back, and a line in the transcript says
  Marshal's tools are missing.
- **E9. Every agent that accepts servers over ACP gets it.** That a shared name replaces the
  person's own is proved for Claude only, and has to be checked for each other agent.

## 3. Not included

- Being woken by a watch, and handing work to Factory watch or a new thread. Both can start
  work, so they need rules of their own. They come after threads can be started from the Studio.
- An external agent as the factory's worker.
- Changing what `marshal mcp setup` grants outside the Studio.

## 4. How we know it works

- A Claude agent in the Studio, on a machine where `marshal mcp setup` was run, lists only E2's
  tools under `marshal`, before and after a restart.
- Each call E4 forbids is refused by the daemon with that session's access, with every
  capability turned on in the project's settings.
- It cannot read another project's items or transcripts, or change a draft it did not make.
- In Ask it cannot create a draft. In Edit the person sees the approval card.
- With the server unable to start, no machine-wide factory tool is listed.
- On a machine without `marshal mcp setup`, it creates a draft from a branch it pushed.
