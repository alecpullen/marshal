# Factory OCR limits — implementation plan

**Goal:** an OCR profile can set its token budget, concurrency and time limit.
**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key:** `factory-ocr-limits`
**Needs:** none.
**Authored against:** `main` at `0be344954`.

## Non-goals

- Choosing limits by the size of a change.
- More than one OCR run at a time on a host. A second run still answers `busy`.
- A Studio control: profiles are edited in the user's config file.

## Assumptions (verified at the base)

- `internal/ocr/invocation.go`: `prepare` builds the arguments, with the literals `"--concurrency", "2"` and
  `"--max-tokens-budget", "150000"`. `validateProfileFields(p Profile) error` checks a profile's fields.
- `internal/ocr/profile.go`: `grantConcurrency`, `grantMaxTokens` and `grantWallMS` go into `profileDigestFor`'s
  payload. `validateProfile` builds the `Profile` from a `ProfileSpec`.
- `internal/ocr/result.go` or a file beside it declares `Profile`; `runner.go` declares `MaxWallTime` (10 minutes)
  and uses it when `Runner.Deadline` is not set.
- `internal/app/config/types.go`: `OCRProfileConfig` is the `[ocr.profiles.<name>]` table, copied whole by
  `merge.go` and `save.go`. `internal/acp/ocr.go`: `ocrSpecFromConfig` maps it to a `ProfileSpec`.
- `web/bridge/factory_ocr.go`: `factoryOCRShadowDeadline` is `11 * time.Minute`.
- `TestInvocation` in `internal/ocr/invocation_test.go` and a check in `runner_test.go` pin the arguments.
  `TestOCRProfile` in `profile_test.go` has the fixture `profileFixture`.

## Contracts

```go
// internal/app/config/types.go — OCRProfileConfig gains, last. Zero is today's value.
//   MaxTokens is the token budget of one run, Concurrency how many groups it reads
//   at once, and TimeoutMinutes how long it may take.
MaxTokens      int `toml:"max_tokens,omitempty" json:"maxTokens,omitempty"`
Concurrency    int `toml:"concurrency,omitempty" json:"concurrency,omitempty"`
TimeoutMinutes int `toml:"timeout_minutes,omitempty" json:"timeoutMinutes,omitempty"`

// internal/ocr — ProfileSpec and Profile each gain, last:
Limits Limits

// internal/ocr/limits.go
// Limits are what one OCR run may spend. A zero field is the default.
type Limits struct {
	MaxTokens   int
	Concurrency int
	Timeout     time.Duration
}

const (
	MinMaxTokens   = 50_000
	MaxMaxTokens   = 10_000_000
	MaxConcurrency = 8
	MaxTimeout     = 30 * time.Minute
)

// resolved fills each zero field with its default: 150000, 2 and MaxWallTime.
func (l Limits) resolved() Limits

// validate refuses a resolved value outside its bounds with CodeInvalidRequest.
func (l Limits) validate() error
```

## Task 1: limits in the runner

**Goal:** a profile's limits reach the OCR process and the digest.

**Files:** `internal/ocr/limits.go` (new), `internal/ocr/limits_test.go` (new), `internal/ocr/profile.go`,
`internal/ocr/invocation.go`, `internal/ocr/runner.go`, and the file that declares `Profile`.

**Steps:**

1. Create `limits.go` from Contracts. The defaults are the existing constants.
2. Add `Limits` to `ProfileSpec` and `Profile`, and copy it in `validateProfile`. In `validateProfileFields`, return
   `p.Limits.resolved().validate()` when the other checks pass.
3. In `profileDigestFor`, put the spec's resolved limits in the payload's existing `Concurrency`, `MaxTokensBudget`
   and `WallMS` fields. Add no field and leave `GrantPolicyVersion` alone, so an unset profile keeps its digest.
4. In `prepare`, format the two arguments from the resolved limits.
5. In `Runner.Run`, when `Deadline` is not set, use the request profile's resolved `Timeout`.

**Tests:**

- `TestLimitsDefaults`: an empty `Limits` gives 150000, 2 and ten minutes.
- `TestLimitsBounds`: each bound is accepted, and one step past it is refused.
- `TestDigestUnchangedWithoutLimits`: compute the digest of the fixture profile before you change
  `profile.go`, pin that value, and assert it still holds.
- `TestDigestChangesWithEachLimit`: setting each of the three changes the digest.
- `TestInvocationUsesProfileLimits`: the arguments carry `4000000` and `5`. The existing argument tests stay as they
  are.
- `TestRunnerUsesProfileTimeout`: a short timeout in the profile ends a run that would last longer.

**Verify:** `go test ./internal/ocr -count=1` passes.

## Task 2: the config and the bridge

**Goal:** the three keys work in `config.toml`, and the bridge waits for the longest run.

**Files:** `internal/app/config/types.go`, `internal/app/config/ocr_test.go`, `internal/acp/ocr.go`,
`internal/acp/ocr_test.go`, `web/bridge/factory_ocr.go`, `docs/factory-ocr/setup.md`.

**Steps:**

1. Add the three fields to `OCRProfileConfig`, and map them in `ocrSpecFromConfig`.
2. Set `factoryOCRShadowDeadline` to `31 * time.Minute`, and say in its comment that it is the longest profile
   timeout, `internal/ocr.MaxTimeout`, plus a minute. `web/` cannot import that package.
3. In `setup.md`, add the keys to the example and a bullet with their defaults and bounds. Say that a budget too
   small for a change's largest group of files leaves that group unread, and show a `rule` file that excludes
   generated files.

**Tests:**

- Extend `TestOCRProfileLoadsFromTheUserConfig` and `TestOCRProfileSavedConfigRoundTrip` with the three keys.
- `TestOCRSpecCarriesLimits` in `internal/acp/ocr_test.go`: the config's values reach the spec.

**Verify:** `go test ./internal/app/config ./internal/acp -run OCR -count=1` and
`go test ./web/bridge -run OCR -count=1` pass.

## Final verification

```bash
gofmt -l internal web | (! grep .)
go vet ./internal/... ./web/...
go test ./internal/ocr ./internal/acp ./internal/app/config ./web/bridge -count=1
```
