# Shaping a request

The aim is a design the person agrees with before anything is planned.

## Read first

Read the code the request touches, the repository's instructions, and recent commits. Call `factory_list` and look
for work that already covers it or will change the same files. Never ask what the code can answer.

## Then ask

- One question at a time. The next question depends on the answer.
- Each question should be able to change the design. Offer the likely answers and say which you recommend.
- Test the request: what if the assumption is wrong, what happens when it fails, what matters more when two aims
  conflict.
- Ask what is deliberately not being built.

Stop when another answer would not change the design. For a small change that may be one or two questions.

## Then propose

Offer two or three approaches with what each costs, and recommend one. When the person has chosen, present the design:
what changes for the person using it, how it works, what happens when it goes wrong, and how it will be proved. For
anything visual, show a mock-up of each screen and of its empty and error states. Words are not enough to agree a
screen.

If the work is large, say how you would split it so that each part is useful by itself.

**Gate 1:** ask for a yes to the design.

## Write the spec

Write it where the repository keeps specs, or `docs/<feature>/feature-spec.md`:

- **Problem:** what is wrong or missing, with evidence.
- **Design:** numbered decisions (D1, D2, ...), each a settled statement a plan can cite.
- **Non-goals.**
- **Acceptance:** what a person or a test can observe when it is done.

Leave no open question in it. Read it once more for contradictions, and for anything a worker would have to decide.

**Gate 2:** give the person the file and ask for a yes.
