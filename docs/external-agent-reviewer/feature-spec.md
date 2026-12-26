# The factory's reviewer can run on an external agent

## Why

`docs/external-agent-implementer/` lets a work item be built by an external agent. The reverse is
as useful: a cheap model builds, and a stronger agent such as Claude Code checks the work. This
allows an external agent for the first review, the later reviews, or both.

## Decisions

- **V1. The same route, on the reviewer's two fields.** `reviewerRouting` and
  `followUpReviewerRouting` each take a model or an external agent, in the shape the implementer's
  route has. Each is chosen on its own, so the first review can run on Claude and the later ones on a
  cheaper model, or the other way round. With no follow-up route, every review uses the reviewer's.
- **V2. Chosen and checked as the implementer's is.** Per work item, never as a project default or for
  every item in flight; refused before approval, and again at the start, when the agent cannot run.
- **V3. It can run checks and cannot edit.** It runs in Ask with the build-and-test grant, as every
  factory reviewer does, and Marshal answers its requests from that: tests and builds are allowed,
  edits and changes of mode are refused. An agent with no mode for asking first is refused, because
  nothing would make it ask.
- **V4. The checkout is still checked afterwards.** An agent acts without asking on what its own
  settings allow, so refusing requests is not the only guard. The existing ones stay: a review whose
  checkout moved to another commit is invalid, and files it changed are named in the review and reset.
- **V5. Its prompt fits it.** It is not told about Marshal's grant, `image.view` or `agent.run`, none
  of which it has. It is told in plain words that it may run checks, that edits are refused, and to
  open rendered pictures with its own tools.
- **V6. The automated review is unchanged.** It runs first, on the same session, and its evidence is
  in the prompt whichever agent reads it.
- **V7. A Marshal model still structures the report.** A report is asked of each
  approved Marshal model in turn: the implementer's (its pool's routes, or its
  route), the reviewer's, then the follow-up reviewer's, with external agents passed
  over and a repeat asked once. A provider limit moves to the next model at once;
  when none names a model, the host's own implementer slot answers, then its default
  model. An item is refused when none of these exists.
- **V8. A review never continues on the wrong agent.** A parked reviewer is reused only when it runs
  on what the next review's route names; otherwise a new one starts.

## Not included

- More than one reviewer on the same head.
- Choosing the agent in the Studio's handoff sheet or project settings.
- Judging which agent reviews better. The factory's usage and findings per item already record it.
