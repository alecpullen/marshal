# A worker takes its own recommendation

**Goal**: a factory worker that ends a turn offering choices, with one it recommends and that stays within the item's scope, carries on with that choice instead of stopping for a person. The person sees what was chosen and can change it. A decision that really needs the person still stops.

**Base**: `3c66f908c4fd463ef12d24ed9eafd6e3ad568000`. **Design**: [Factory reliability](../README.md), finding 9.

**Scope and assumptions**: the worker prompt, the report and its synthesis, the controller's handling of a question decision, and the project's factory defaults. It does not change how decisions that are not questions are raised.

## Background

The worker prompt (`web/bridge/factory_prompts.go`) already says to return `needs_input` only for a decision only the person can make. In practice a turn that ends by offering options is turned into a `needs_input` report with choices, either by the worker or by report synthesis (`web/bridge/factory_synthesize.go`, `internal/acp/synthesize.go`). `factoryCleanChoices` keeps the first recommendation.

On December 14 this happened three times. Each time a person took the recommended option without needing to think about it.
- B9 asked whether to leave a pre-existing race to its owner.
- CI speed 4 asked whether to extend a check to one more push.
- 6e82b0c1 asked how to treat a red CI that came from main, and its question held a deploy drain for most of an hour.

## Task 1: the report says whether the person is needed

**Files**: `web/bridge/factory_prompts.go`, `web/bridge/factory_synthesize.go`, `internal/acp/synthesize.go`, `web/bridge/contract` (the report and decision types), the regenerated Dart contract, tests.

- [ ] Add an optional field to a `needs_input` report saying that only the person can decide. Name the reasons in its doc comment: product intent, a scope change, a conflict between plan and spec, missing access, or editing another feature's files. Absent means the worker would proceed on its recommendation.
- [ ] Update the worker prompt to set it under those conditions only, and to mark a recommendation only for an option inside the item's plan and scope.
- [ ] Update report synthesis the same way, so a turn that closed with an offer is classified with the same rule.
- [ ] Tests on both paths: an offer with an in-scope recommendation and no person-only flag, and an offer flagged as person-only.

## Task 2: the controller answers with the recommendation

**Files**: `web/bridge/factory_controller.go` (where a question decision is raised), `web/bridge/factory_defaults.go` and `web/bridge/contract/projectsettings.go` (`FactoryDefaults`), the Studio's factory settings model and screen, tests.

- [ ] Write the failing controller tests first. A question decision with a recommended choice and no person-only flag is answered with that choice by the factory on the next pass, through the same path as a person's `answer`. It is journalled as answered by the factory's policy, and the history names the choice. A person-only question, a question without a recommendation, and a project with the policy off all stay waiting.
- [ ] Add a per-project factory default that turns this on or off, defaulting to on. Show it in the Studio's factory settings in plain words, using existing kit components.
- [ ] When the factory answered, the item page shows the choice it took and the other options. The person can still steer the item through the existing retry with a brief. Do not add a new command for undoing an answer.
- [ ] A question answered this way never counts toward needs-you.

## Verify

Run the controller, prompt and synthesis tests in `./web/bridge` and `./internal/acp` with a short `TMPDIR`. Run the contract and Dart-currency tests, `go vet ./...`, and `flutter analyze` and `flutter test` in `app/`. Commit each task separately.
