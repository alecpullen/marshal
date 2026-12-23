# Factory shared build cache: workers stop storing a copy of every build

## Problem

On 2026-12-22 the disk of a factory host fell below the factory's floor several times, and steps waited on
`disk` for up to 25 minutes. Go's build cache held 271 GB, and most of it was less than a day old.

Every worker builds in its own checkout, and Go keys a compiled package by the directory it was built in. So
each checkout stores its own copy of every package, although the source is the same. Go trims only files unused
for five days.

Measured on `main` with two checkouts of the same commit, compiling the tests of `web`, `internal/agent`,
`internal/tools` and `internal/app`:

| | Second checkout adds | Second checkout takes |
|---|---|---|
| today | 539 MB | 22 s |
| `GOFLAGS=-trimpath` | 2 MB | under 1 s |

With `-trimpath`, six tests in this repository fail, because they find their own source file with
`runtime.Caller`, which then answers a path that is not on disk.

## Design

- **D1. A host may set environment variables for its factory workers**: `workerEnv` in the factory's host
  settings, a map of names to values. Host processes of factory workers get them. Nothing else does.
- **D2. It is off until the operator sets it.** `-trimpath` can break a project's own tests, so the factory does
  not choose it for a project it does not know.
- **D3. Names the factory owns are refused**: `TMPDIR`, `GOTMPDIR`, `HOME`, `PATH`, and any name starting with
  `MARSHAL_` or `WEBBRIDGE_`. Values are not secrets, and the settings document says so.
- **D4. A change applies to workers started after it.** A running worker keeps its environment.
- **D5. This repository's tests pass with `-trimpath`**, so its own factory can turn it on.

## Non-goals

Limiting or clearing the cache, containerized workers, and per-project environment.

## Acceptance

- With `workerEnv` `{"GOFLAGS": "-trimpath"}`, a new worker's process has that value and still has its own
  `TMPDIR`.
- `GOFLAGS=-trimpath go test ./internal/...` has no failure it does not have without the flag.
- A setting that names `PATH` is refused with a sentence that says why.
