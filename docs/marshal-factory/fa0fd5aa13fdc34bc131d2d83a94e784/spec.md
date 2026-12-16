# Faster checks for factory pull requests — C5

From `docs/ci-speed/design.md` (design of 12 December 2026; C1–C4 are on main, C5 added 16 December 2026).

### C5. Flutter tests in shards — not started

Measured on 16 December 2026, on pull request #545: the app job took 14
minutes, and `flutter test` alone took 9m28 of it, against 4m47 on 12
December. The suite grows with every Studio screen the factory adds, and most
factory pull requests touch the Studio, so the app job is now the longest
required check.

- **The tests run in shards.** `flutter test` is split across several parallel
  jobs with its own shard options. The number of shards is chosen from
  measured per-file times, starting at three or four: each shard pays about
  half a minute to set up Flutter, so more shards cost runner-minutes, which
  is what a burst of factory pull requests is short of.
- **The build runs beside the tests,** not after them: analysis, the drain
  journey, the web build and its smoke test are one job, and the shards
  another.
- **"App tests and Studio build" still reports once,** as the gate over both:
  it passes only when every shard and the build passed. Its name, and so the
  factory's expected checks and the branch protection, do not change.
- **Nothing is skipped by path inside the app.** Every Dart test still runs
  whenever the app job runs; C1 already decides when that is.

## Non-goals (design-wide)

- **More runners.** A self-hosted runner, or moving development to a forge
  where one is safe, is a separate decision.
- **Changing what CI proves on `main`.** Pushes to `main` still run
  everything.
