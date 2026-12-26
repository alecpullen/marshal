# A second opinion on small review notes

## Why

A review grades each finding. Only blocking and should-fix ones send work back, so a real fault graded as a nit is easy to miss.
A decision model read past findings from this factory, using only their title and text. Of 200 nits it rated 11 as serious at 80%
or more, and several were real faults: answers dropped without a word, a request that never ends blocking a list. Of 121 serious
findings it rated 7 low, and there the reviewer was mostly right, so it is not trusted to lower anything.

## Decisions

- **O1. It can only raise a concern.** It reads nits alone. It never changes a severity, a count, a decision or what a review says.
- **O2. A raised nit never sends work back** and never costs a round. A person asked for this to stay so until it has been tested
  more. No setting changes it.
- **O3. A project chooses** *Off*, *Record only* or *On*. It starts *Off*. The model is the machine's quick decisions model.
- **O4. A nit is raised at 80% or more.**
- **O5. Record only** keeps the answers. The item's page says how many were raised, and which, under the findings.
- **O6. On** also marks each raised nit "May be more serious: 89%" and lists it before the other nits. When the item is being
  repaired for another reason, the implementer is told those nits are worth fixing, still only in code the repair touches.
- **O7. No answer is no opinion.** With no model, an error or 20 seconds gone, the review stands as it is and nothing is shown.

## Not now

Reading the code itself, reading serious findings, and changing the reviewer's prompt.

## Acceptance

- *Off*, no request is made and every prompt has the bytes it had.
- With every nit raised, a clean review still makes the item ready.
