# Self-resolving stops 5: approved inputs are reachable

**Goal**:
- **At approval:** a draft whose approved inputs name a commit or file the repository lacks is refused, with the reason, rather than stopping mid-run.
- **In the checkout:** the seed writes every approved input into the checkout's factory folder.
- **A shortened input** says it was shortened, and where the rest is.

**Base**: current `origin/main`. **Design**: [The factory settles its own stops](../design.md), D5.

**Scope and assumptions**:

- **Code:**
  - the draft's approval validation in `web/bridge` (where a draft's inputs are checked);
  - the `seed` effect, which writes `docs/marshal-factory/<item>/` with the plan and spec;
  - the review prompt's input pack, where inputs are cut to fit;
  - tests.
- **From strix:**
  - two items could not read `docs/latency-diagnostics/async-title-design.md` at commit `ec9825634`, which was not in their checkouts;
  - one review's "input pack ended mid-sentence";
  - one reviewer could not read an input and asked what to do.

## Task 1: refuse an unreachable input at approval

- [ ] Write the failing tests first:
  - approving a draft whose inputs name a commit the bridge's mirror of the repository cannot fetch is refused, naming the input and the commit;
  - an input naming a file missing at a reachable commit is refused the same way;
  - a draft with reachable inputs is approved as today.
- [ ] Check the inputs where a draft is approved, using the bridge's git.

## Task 2: inputs in the checkout

- [ ] Write the failing test first: after the seed, every approved input is in `docs/marshal-factory/<item>/inputs/`, as the approved bytes, and the implementer and reviewer prompts name those paths.
- [ ] Write them in the seed, beside the plan and spec.

## Task 3: a shortened input says so

- [ ] Write the failing test first: an input cut to fit the pack ends with a line saying it was shortened, by how much, and the path in the checkout where the whole input is.
- [ ] Add the line where inputs are cut.

## Verify

- Run `go test ./web/bridge/...`, `go vet ./web/bridge/` and `TestWebIsStdlibOnly`.
- Commit each task separately.
