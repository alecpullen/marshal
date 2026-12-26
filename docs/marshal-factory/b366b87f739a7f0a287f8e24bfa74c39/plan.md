# Sign in to a ChatGPT subscription from the Studio — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key** `subscription-sign-in`
**Needs:** `sign-in-storage` merged. This plan uses `signins.Store` (`Takes`, `Where`), `provider.OpenSignIns` and
`Engine.Renewing` as that plan declares them.
**Base commit:** `main` at `10d1a2fdeb564c2a17bbeea8e324c9e1bcc86c07`, with that item on top. Every other anchor was
checked there.
**Skill:** `marshal-writing-plans`

## Goal

A person signs in to a ChatGPT subscription from the Studio or the terminal with a code, on any device (S1–S8).

## Non-goals

MCP sign-ins, several accounts, Codex's files, and any change to how the provider talks to ChatGPT.

## Assumptions (verified at the base)

- `docs/codex-spike-findings-2026-09-14.md` §1 and `cmd/marshal/probe_codex/auth.go` (`authBeginDevice`, `pollDevice`,
  `exchangeCodeRaw`) hold the flow. It is not RFC 8628. No record says the probe completed a real code sign-in, so every
  unexpected answer must become plain words, never a hang.
- `oauth.Exchange` makes the same token request the probe does. `Engine.persistLocked` is the only writer of tokens.
- The control process serves `config/*` through `ConfigManager` (`internal/acp/config.go`), registered in
  `internal/acp/host.go`. The daemon reaches it with `Fleet.controlCall`, a plain request and answer with no progress. So a
  sign-in is started, asked about and cancelled in three calls.
- `ConfigManager.CreateProvider` writes a provider once and answers a conflict for a taken name.
- `provider.Lookup("openai-codex")` is the template: type `openai_codex`, auth `oauth`.
- `config/login_provider` with `$/progress` is the terminal's sign-in. Its context is cancelled with the call.
- In the app, `ProviderTemplateChoice.terminalSignIn` is read by nothing. `LinkActions` (`ui/kit/link_actions.dart`) is
  the kit's open and copy pair. `RowItem.control` holds a control at a row's end. `ConfirmAction` asks before a loss.

## Contracts

`internal/llm/provider/codex_device.go` (new):

```go
// DeviceCode is one sign-in waiting for a person: the page to open, the code
// to type there, and when it stops working.
type DeviceCode struct {
	URL       string
	Code      string
	ExpiresAt time.Time
}

// ErrDeviceCodeUnavailable: ChatGPT gave no code. The account may not allow
// signing in with one.
var ErrDeviceCodeUnavailable = errors.New("chatgpt gave no sign-in code")

// ErrDeviceCodeExpired: nobody approved the code in time.
var ErrDeviceCodeExpired = errors.New("the sign-in code ran out")

// ErrDeviceCodeRefused: ChatGPT ended the sign-in.
var ErrDeviceCodeRefused = errors.New("chatgpt refused the sign-in")

// AuthorizeCodexDevice asks for a code, hands it to show once, waits until it
// is approved, and stores the tokens through engine. It ends with ctx, with
// one of the errors above, or with the store's. Until it succeeds nothing is
// stored, and an existing sign-in is untouched.
func AuthorizeCodexDevice(ctx context.Context, engine *oauth.Engine, show func(DeviceCode)) error

// CodexPlan is the plan the stored access token names, such as "plus". It is
// empty when nothing is stored or the token does not say.
func CodexPlan(ctx context.Context, engine *oauth.Engine) string
```

`internal/oauth/oauth.go`:

```go
// StoreTokens replaces the stored tokens with ones a flow outside this
// package obtained, under the renewal lock when there is one.
func (e *Engine) StoreTokens(ctx context.Context, t StoredTokens) error

// SignOut removes the stored tokens from this machine. It is idempotent.
func (e *Engine) SignOut(ctx context.Context) error
```

`web/bridge/contract/models.go`, with the same JSON in `internal/acpwire/settings.go`:

```go
// ProviderSignIn is where a subscription's sign-in stands: the answer of
// GET, POST and DELETE /api/models/providers/{name}/sign-in.
type ProviderSignIn struct {
	// State is "out", "waiting", "in" or "failed". "failed" is only the last
	// attempt's; it is "in" when an older sign-in still stands.
	State string `json:"state"`
	// URL, Code and ExpiresAt are set while State is "waiting".
	URL       string `json:"url,omitempty"`
	Code      string `json:"code,omitempty"`
	ExpiresAt string `json:"expiresAt,omitempty"`
	// Reason is why the last attempt failed: "expired", "refused",
	// "unavailable", "storage" or "network". Message is its sentence.
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
	// Kept is "keychain" or "file": where the sign-in is, or would go.
	Kept string `json:"kept,omitempty"`
	// Plan is the subscription's plan, when known.
	Plan string `json:"plan,omitempty"`
}
```

`internal/acpwire/settings.go`: `MethodSignIn = "config/sign_in"` with
`SignInParams{Name string; Action string}`, where `Action` is `"status"`, `"start"`, `"cancel"` or `"sign_out"`;
`LoginParams` gains `Code bool` (`code,omitempty`); `LoginProgress` gains `Code` and `ExpiresAt` (both omitted when empty).

`internal/acp/signin.go` (new):

```go
// signIns runs the sign-ins this control process was asked for, one for each
// provider name. A sign-in outlives the call that started it and ends with
// the process.
type signIns struct{ /* mu, byName, engine, create, now */ }

// SignIn handles config/sign_in. Starting one that is waiting answers the one
// that is waiting, so two screens show the same code.
func (m *ConfigManager) SignIn(ctx context.Context, params json.RawMessage) (any, error)
```

`app/lib/src/model/subscription_sign_in_model.dart` (new):

```dart
/// One provider's sign-in on one host, as its sheet draws it.
class SubscriptionSignInModel extends ChangeNotifier {
  ProviderSignIn? get signIn;
  Duration? get left;      // until the code runs out; null when not waiting
  String? get failure;     // a request to the host that failed, in words
  Future<void> start();    // also "Get a new code"
  Future<void> cancel();   // safe to call in any state
}
```

`app/lib/src/ui/settings/subscription_sheet.dart` (new): `Future<bool> showSubscriptionSheet(BuildContext context,
ConnectionsModel model, {required String name, required String host})`, true once signed in.

## Task 1: The code sign-in

**Goal:** `AuthorizeCodexDevice` completes against a test server that speaks the recorded protocol.

**Files:** `internal/llm/provider/codex_device.go`, `codex_device_test.go` (new), `internal/oauth/oauth.go`,
`oauth_test.go`, `internal/llm/provider/openai_codex.go`.

**Steps**
1. The addresses are the probe's: `/api/accounts/deviceauth/usercode`, `/api/accounts/deviceauth/token`,
   `/codex/device`, and the redirect `/deviceauth/callback`, all under `codexIssuer`. Tests replace the issuer through the
   engine's `Flow.Issuer` and `HTTPClient`.
2. Accept the code as `user_code` or `usercode`, and the interval as a string or a number. An interval under 1 second or
   missing is 5 seconds. The code lasts 15 minutes from the answer.
3. While polling, 403 and 404 mean wait. A failed connection or a 5xx is tried again at the same pace until the code runs
   out. 429 doubles the pace, up to 30 seconds. Any other answer is `ErrDeviceCodeRefused`.
4. A refusal at the first request is `ErrDeviceCodeUnavailable`, but a failed connection there keeps its own error.
5. Exchange with `oauth.Exchange`, the server's verifier and the fixed redirect. Set `ClientID` and `TokenEndpoint` as
   `Authorize` does, register the tokens for redaction, then `StoreTokens`.
6. `CodexPlan` reads `chatgpt_plan_type` beside `chatgpt_account_id`, with the decoder in `openai_codex.go`.
7. Error texts and logs hold a status and never a body, a code or a token.

**Tests**
- `TestDeviceSignInStoresTheTokens`, `TestDeviceSignInWaitsWhileItIsPending`, `TestDeviceSignInSurvivesABrokenPoll`,
  `TestDeviceSignInSlowsDownWhenAsked`, `TestDeviceSignInRunsOut`, `TestDeviceSignInWithoutACode`,
  `TestDeviceSignInRefused`, `TestDeviceSignInEndsWithItsContext`, `TestAFailedSignInKeepsTheOldOne`,
  `TestTheIntervalMayBeANumber`, `TestDeviceSignInLeaksNothing`, `TestCodexPlanFromTheToken`.
- `TestSignOutIsIdempotent`, `TestStoreTokensWaitsForARenewal`.

**Verify:** `go test -race ./internal/llm/provider/... ./internal/oauth/...`

**Commit:** `Subscription sign-in 1: signing in with a code` · `Plan-step: 1`

## Task 2: The daemon runs a sign-in

**Goal:** three calls start, follow and end a sign-in, and an approved one leaves a provider (S5, S7).

**Files:** `internal/acpwire/settings.go`, `internal/acp/signin.go`, `signin_test.go` (new), `internal/acp/host.go`,
`web/bridge/models.go`, `models_test.go`, `web/bridge/audit_fragments.go`, `web/bridge/contract/models.go`,
`fixture_test.go`, the generated `app/lib/src/client/contract.g.dart`, `app/test/contract/provider_sign_in.json` (new,
listed in both fixture tests), `docs/ARCHITECTURE.md`.

**Steps**
1. `start`: refuse a name whose provider exists with another auth, and one where `Takes` says nothing would take it
   (`storage`, with `sign_ins = "file"` in the sentence). Then run `AuthorizeCodexDevice` on the process's own context and
   answer when there is a code or a failure, within 20 seconds.
2. On approval, in this order: the tokens are already stored; create the provider from the template when it is not there,
   through `CreateProvider`'s own path; then the state is `in`. When the provider cannot be written, sign out again and
   report `storage`, so no sign-in is left without a provider.
3. `cancel` ends a waiting one. `sign_out` cancels, then `Engine.SignOut`; the provider stays configured. `status` reads
   the store and never renews.
4. Register it beside the external agents' methods, with their refusal for a viewer connection.
5. Routes: `GET`, `POST` and `DELETE /api/models/providers/{name}/sign-in`. `DELETE` cancels a waiting sign-in and
   otherwise signs out. `POST` and `DELETE` go in the audit log as "started a provider sign-in" and "signed a provider
   out", with the name alone. An agent too old for the method answers 501, as `modelsTemplates` handles its own.
6. Regenerate Dart: `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.

**Tests**
- `TestSignInStartsAndShowsACode`, `TestASecondStartShowsTheSameCode`, `TestAnApprovedSignInCreatesTheProvider`,
  `TestCancelLeavesNoProvider`, `TestSignInNamesWhereItIsKept`, `TestSignInWhereNothingTakesIt`,
  `TestSignInAgainKeepsTheProvider`, `TestSignOutKeepsTheProvider`, `TestAViewerCannotSignIn`,
  `TestAProviderThatCannotBeWrittenLeavesNoSignIn`.
- Bridge: `TestSignInRoutes`, `TestSignInAuditNamesNoCode`, `TestSignInOnAnOlderAgent`.

**Verify:** `go vet ./... && go test ./internal/acp/... ./internal/acpwire/... ./web/...`

**Commit:** `Subscription sign-in 2: the daemon starts, follows and ends one` · `Plan-step: 2`

## Task 3: The Studio's client and model

**Goal:** the app follows a sign-in and knows how long is left.

**Files:** `app/lib/src/client/bridge_client.dart`, `app/lib/src/model/subscription_sign_in_model.dart`,
`app/lib/src/model/connections_model.dart`, `app/test/client/client_calls.dart`, `app/test/client/requests_test.dart`,
`web/bridge/testdata/studio_requests.json`, `app/test/model/subscription_sign_in_model_test.dart` (new),
`app/test/model/connections_model_test.dart`.

**Steps**
1. Client calls `providerSignIn(name)`, `startProviderSignIn(name)` and `endProviderSignIn(name)`. Regenerate the request
   list with `UPDATE_STUDIO_REQUESTS=1`.
2. The model asks every 2 seconds while waiting, only while it has listeners. A failed read keeps the code on screen, sets
   `failure`, and tries again. `left` is counted from `expiresAt` with the model's clock and reaches zero, never below it.
3. `cancel` and `dispose` end a waiting sign-in on the host. They do not sign out one that is `in`.
4. `ConnectionsModel` reads each `oauth` provider's sign-in with the rest of the section, one failure not failing the
   others, and gives `Connection` a `signIn`. "Out" needs attention. `removeProvider` ends the sign-in first; a failure
   there stops the removal and is shown.
5. Rename `terminalSignIn` to `subscription`: its comment is no longer true.

**Tests**
- `a code is followed until it is approved`, `a lost read keeps the code`, `closing ends a waiting sign-in`,
  `closing after it was approved does not sign out`, `the time left never goes below zero`,
  `a new code replaces one that ran out`, `a subscription that is signed out needs attention`,
  `removing a subscription signs it out first`, `an older host offers no subscription`.

**Verify:** `cd app && flutter test test/client test/model && flutter analyze`

**Commit:** `Subscription sign-in 3: the app follows one` · `Plan-step: 3`

## Task 4: The sheets and the rows

**Goal:** the approved screens (S1–S4, S6, S7).

**Files:** `docs/studio-flutter/design-system.md`, `app/lib/src/ui/kit/code_display.dart` (new, with its export, gallery
case, goldens and `kit/code_display_test.dart`), `app/lib/src/ui/settings/subscription_sheet.dart`,
`connection_forms.dart`, `connections_section.dart`, `app/lib/main.dart`, `app/test/support/screens.dart`,
`app/test/ui/settings/subscription_sheet_test.dart` (new), `app/test/ui/settings_connections_test.dart`.

**Steps**
1. Read the design system first. `CodeDisplay` is new in §5: a short code in mono with a *Copy* button. It is read out
   letter by letter, wraps the button below on a narrow width, and never cuts the code. Extend the document, the kit, the
   gallery and the goldens (on Linux) together.
2. `ProviderForm` starts with a row for each template whose `subscription` is true, then "or use a key or an address". A
   press closes this sheet and opens the subscription's, named with the template's id. When that name is a subscription
   already, it signs in again.
3. The sheet draws `waiting`, `in`, and each failure, with the words in the pictures and these for the rest: `refused`
   "ChatGPT refused the sign-in", `network` "This host could not reach ChatGPT", `storage` the host's own sentence. The
   ChatGPT setting is named for `unavailable`, `refused` and `expired`.
4. *Open the page* and *Copy link* are `LinkActions`. Below `Layout.narrow` it is a bottom sheet like the others.
5. After "Signed in" the model count comes from the probe `ProviderForm` already uses. While it runs, say "Reading its
   models". A failed probe is said below, and does not undo the sign-in.
6. Rows: `Sign out` and `Sign in again` are the row's `control`. The detail has both too, no *Set key*, and the facts
   "Kept in" and "Plan". *Sign out* asks first with `ConfirmAction`: "Work that uses it waits until someone signs in again.
   This signs out on {host} only."
7. Register the sheet's states in `screens.dart`: waiting, in, reading its models, ran out, refused, unavailable, offline.

**Tests**
- `add provider starts with the subscription`, `it shows the page, the code and the time left`,
  `it says the sign-in is kept in a file that is not encrypted`, `it says signed in by itself`,
  `a code that ran out offers a new one`, `each failure has its own words`, `cancel ends it on the host`,
  `a signed out row offers to sign in again`, `sign out asks first`, `a subscription has no set key`,
  `the code is whole at 320 and at twice the text size`.

**Verify:** `cd app && flutter test test/kit test/ui/settings test/ui/settings_connections_test.dart test/gallery_test.dart test/tooltips_test.dart test/states_test.dart test/design_rules_test.dart test/contrast_test.dart`

**Commit:** `Subscription sign-in 4: the sheets and the rows` · `Plan-step: 4`

## Task 5: The terminal

**Goal:** the terminal signs in with a code too (S8).

**Files:** `internal/acp/service/logins.go`, `internal/acp/settings.go`, `internal/acpclient/acpclient.go`,
`internal/acpclient/rpc/settings.go`, `internal/app/tui/connect/connect.go`, their tests, `docs/oauth-providers.md`,
`docs/DEPLOYMENT.md`.

**Steps**
1. `Host.LoginProvider` takes `acpclient.LoginOptions{Code bool}` and its `show` receives
   `acpclient.LoginPrompt{URL, Code string; ExpiresAt time.Time}`. With `Code` it runs `AuthorizeCodexDevice`.
2. In `stepOAuthLogin`, `c` stops the browser attempt and starts one with a code. The panel shows the address, the code and
   "Waiting for you to approve it". A code attempt does not open a browser, and its limit is the code's 15 minutes, not
   `oauthLoginTimeout`.
3. When the browser attempt fails because no registered port was free, or the session has no display
   (neither `DISPLAY` nor `WAYLAND_DISPLAY` on Linux), it starts with a code by itself.
4. Documentation: both documents describe the code first and keep the SSH forward as the other way. Remove "Browser-only
   sign-in from the Studio is not offered".

**Tests**
- `TestLoginWithACodeReportsIt`, `TestCSwitchesToACode`, `TestNoDisplayStartsWithACode`,
  `TestLeavingEndsACodeSignIn`, `TestALateBrowserResultIsIgnoredAfterC`.

**Verify:** `go vet ./... && go test ./internal/acp/... ./internal/acpclient/... ./internal/app/tui/...`

**Commit:** `Subscription sign-in 5: the terminal signs in with a code` · `Plan-step: 5`

## Final verification

```bash
gofmt -l . && go vet ./... && scripts/test.sh
cd app && dart format --output=none --set-exit-if-changed lib test && flutter analyze && flutter test
UI_SHOTS_CASES=all UI_SHOTS_WIDTHS=390,1440 UI_SHOTS_BRIGHTNESS=both scripts/ui-shots.sh subscription
```

Compare the sheets with the two pictures and commit both with the work. No test asks OpenAI for anything. A real sign-in
needs a person's account, so say in the report that it was not tried.

## Integration note

An older daemon has no `config/sign_in`; the Studio then leaves the subscription out of *Add provider*. A daemon restart
ends a waiting sign-in, and the sheet offers a new code. After the merge, the person tries one real sign-in from the
Studio before anyone relies on it.
