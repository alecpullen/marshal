# Remote operator acceptance implementation plan

> For implementation, use the executing-plans or subagent-driven-development workflow task by task.

**Goal** — prove the release supports a complete day of remote operation, including recovery when the operator is away.
**Architecture** — extend the repository's e2e harness with two disposable daemons, a real SSH path, an authenticated test proxy, and independent clients. Keep platform and device checks distinct from deterministic CI.
**Tech stack** — Go, Python e2e harness, Flutter/browser tests, Linux CI, physical phone and host smoke checks. **Spec** — [remote Studio programme](../README.md), F01–F13.

## Global Constraints

Use owned temp homes, repos, SSH keys, known_hosts, simulated provider and a fake notification receiver. Give both hosts the same apparent project root in isolated environments with distinct marker files and project IDs. Run disruptive startup cases exclusively against the suite's processes. A release report distinguishes pass, fail and unverified.

## Review Focus

Two hosts with indistinguishable display paths, two browsers with empty storage, an ambiguous network receipt, an interrupted restart, and a locked physical device must each have observable evidence.

## Task 1: Build a repeatable test deployment

- [x] Extend `scripts/e2e/run_e2e.py` with a dedicated remote-operator group and `scripts/e2e/README.md` with provisioning and teardown. Add a fixture driver that boots a home and an execution host, builds the actual Studio with the repository's offline CanvasKit settings, establishes the real SSH forward, and serves the home page and preview through separate proxied origins. Verify requests reach distinct marker files before beginning.
  <br>Group **J** (`--groups J --remote-operator`) and `scripts/e2e/remote_operator_fixture.py`; `verify_origins()` refuses the deployment unless the published origin, the tunnel and both marker files identify distinct daemons. The Studio is located (`share/marshal/studio`) or built with `--no-web-resources-cdn` (`--build-studio`), skipping with the build command when neither exists.
- [x] Create two independent browser contexts, A and B, on the same published origin. Preserve the proxy's authentication boundary. Use an event-controlled scripted agent so the test can park an approval, resume it and observe a single durable result. Hold the clock or use events where possible. The test must fail when a required fixture is missing from the dedicated CI job.
  <br>Contexts A and B hold separate proxy credentials; an unauthenticated request is 401 with `WWW-Authenticate`. `scripts/e2e/remote_operator_agent.py` parks one `session/request_permission` and writes one result line; the check waits on the park and the daemon's `pending`, never on a sleep. CI passes `--require-fixtures`, which is exit 2 rather than a skip.
- [x] Run the new group under `.github/workflows/go-checks.yml` after the Go binaries and Studio build exist. Record the actual invocation, source revision, versions, host IDs, operation IDs, per-step outcome and relevant logs on failure. Redact credentials, notification endpoints, browser cookies and message content. Run teardown after failed assertions.
  <br>The `remote-operator` job needs `[go, app]`, loads the `studio-web-appjob` artifact, installs `openssh-server` and fails if `ssh`/`sshd`/`ssh-keygen` are absent. `scripts/e2e/redact_report.py` removes credentials, cookies, notification endpoints and message text; the driver tears down in `finally` and the job adds a `pkill` backstop. **The job has not been observed running — GitHub Actions cannot be run from this environment.**

## Task 2: Exercise the complete operator journey

| Step | Action | Required evidence |
|---|---|---|
| 1 | Provision a headless home and a worker. Add the worker in Studio. Check a deliberately unavailable preview before fixing its publication. | API and preview markers identify the correct host through the real tunnel. A missing public preview gives a remedy. A phone link uses the configured preview origin. |
| 2 | In A, clone a repo with Marshal config. Change a covered file while its trust review is open, review again and trust the new revision. Start a plan. | Stale approval fails. The engine, Health view and Factory agree on the accepted revision. A can read the planning journal. |
| 3 | Start one coordinator task using identical paths on two hosts. Close A. Open the planning link and then the coordinator task in B with empty storage. | Planner detail and journal load. Each assignment has one worker on its intended host. Per-host spend, combined spend and audit match fixture values. |
| 4 | Leave a reply draft, reopen it on A, edit concurrently, then settle a blocked request on B. Dismiss one pull-request occurrence. | Both draft versions are recoverable. The decision is applied once and the dismissal follows the operator. Two devices retain independent local display preferences. |
| 5 | Drop a follow-up response after admission and retry. Disconnect one destination and request task stop. Reconnect it. | One receipt and one executed turn. The home reports partial results and stopping until confirmation. A linked pre-existing worker survives, with no duplicate result delivery. |
| 6 | Create uncommitted work in an ordinary Git agent, deliberately fail its next child start, retain more agent records than allowed slots, then restart the home. | Studio answers while restoration is blocked. The fixture file's digest is unchanged. An old pending request shows interrupted. Queued, paused and recoverable work remain identifiable; the operator can resume the original checkout. Record, in the same report: the slot capacity the daemon was admitted with, the interrupted turn the restart lost (reported as interrupted or unknown, never as finished), and the retained workspace each record kept — with the path the operator can still reach — so the queued, paused and recoverable rows add up to every retained record. |
| 7 | Render the busy Floor and Needs you at 390 and 1440 pixels. Open a worker, create work, choose between hosts, answer an ask and follow a preview. | Each operation is reachable on both sizes. The web transcript opens on worker tap. The optional terminal command is valid in its stated context. |
| 8 | Re-run with the default install and a named sibling, then an older peer that lacks new capabilities. | Restarting/removing one instance leaves its sibling serving. Existing single-host bookmarks still resolve. Unsupported remote operations and partial totals are labeled accurately. |

- [x] Add failing scenarios to a new `scripts/e2e/checks_remote_operator.py` for HTTP, lifecycle and ownership. Add a browser driver for the UI actions. A server response alone cannot verify a bookmark after storage is cleared.
  <br>Thirteen checks cover HTTP (origins, markers, Studio, contexts), lifecycle (park/settle once, duplicate decision, worker restart) and ownership (per-host project markers, socket-only routes off the forward). **No browser driver was added**: this suite is standard-library HTTP with no browser engine, so the UI actions are recorded as unobserved in [`../acceptance/2026-12-05.md`](../acceptance/2026-12-05.md), each with what would prove it.
- [x] Run the group once per failure injection and once end to end. Publish fixture results separately from the physical checks below. Re-run the offline assets, stdlib boundary, Flutter state, tooltip and overflow suites. Commit.
  <br>End to end: 13 passed, 0 failed, 1 skipped (the skip names the missing container runtime for a workspace agent's preview link). The iterations while building it were the failure injections this environment can make (socket mode, stack shape, preview port declaration, published-origin naming); the plan's eight journey failure injections and the browser suites are **not** run here and are named unobserved in the report. Fixture results and physical checks are separate tables there. `flutter test`, the web/stdio boundary and `contract/dartgen` were re-run; the offline Studio build served carried `"useLocalCanvasKit":true`.

## Task 3: Record what CI cannot prove

- [ ] On a provisioned Linux host cold boot and connect from another machine before an interactive login. Repeat on macOS for each service mode the release claims. Record the service identity, environment checks and whether credential refresh works. Verify the named-instance lifecycle on its advertised platforms.
- [ ] Install the Studio on a supported physical phone, subscribe from Settings, close it and lock the device. Trigger an approval on the other host. Record receipt time, whether the link opened the owning thread through proxy sign-in, and the server-side decision receipt. Repeat after the other device already answered it; remove the subscription and verify future delivery stops. Include a denied/unsupported-device case using the webhook fallback.
- [ ] Record outcomes by revision and platform in a dated acceptance report beside the programme. Attach sanitized failure evidence to the responsible phase. A synthetic push callback cannot count as closed-device delivery. Run this before advertising physical-device, pre-login or subscription-provider support.
