# Pre-push check

The factory runs a project's own quick check in a work item's checkout before it
pushes a round, so a failure the host can find costs the round minutes instead of
a fifteen-to-twenty-minute CI round. This is decision C4 of the CI-speed design.

It is not CI. CI still runs on every push and still decides whether a pull
request is ready. This only keeps a push that cannot pass from being made.

**Status: done.** C4 is implemented: the setting is
`contract.FactoryConfig.PrePushCheck`, the check runs before both of the
factory's pushes (`web/bridge/factory_prepush.go`), Marshal's own script is
`scripts/ci/prepush.sh`, and the round and the item's timeline record each run.

## The setting

`FactoryConfig.PrePushCheck` is optional and omitted when a project names none,
in which case the factory pushes exactly as it did before.

| Field | Meaning |
| --- | --- |
| `command` | The program and its arguments, as a list. Never a shell string: what runs is exactly what the project configured. |
| `timeoutSeconds` | The bound. Zero means the default of 900 seconds; the ceiling is 3600. |
| `env` | Variable **names**, read from the host's own environment. Never values, so a journal never stores a secret. |

Four things are refused where the check is written, rather than discovered at
publish time:

- an empty command list, or an empty program;
- a timeout past the ceiling, or a negative one;
- a relative program that leaves the checkout (`../deploy.sh`);
- an `env` entry that carries a value (`TOKEN=secret`) or an empty name.

The check a round runs is the one its approval revision in force names, never the
draft's: a revision that removed the check stops running it from the round it
applies to.

## When it runs

The factory pushes in two places, and the check runs before both of them:

- **`publish`**, after the round's commit and before the push.
- **`update`**, after the merge of the target branch that moved and before the
  merge is pushed. A merge git makes cleanly can still not build, and CI finding
  that costs the same round a failing publish does. Here the command runs on the
  merged tree with the **target commit** in `MARSHAL_CHECK_BASE` — the base the
  merged head will stand on — and a failure undoes the merge, so the checkout is
  left exactly where the round left it and nothing is pushed.

It runs on the host, where the checkout is, whether the worker is containerized
or not: a containerized worker's checkout is on the host too.

The command runs in the checkout with:

- the base of the push in `MARSHAL_CHECK_BASE` — the base the round stands on for
  a publish, the target commit for an update — which is what lets a project point
  the check at a diff of its own;
- the host's environment, plus every variable the project named, read from the
  host.

## What the outcomes mean

| Outcome | What happened | What follows |
| --- | --- | --- |
| pass | The check exited zero. | The push goes ahead as it always did, and the round records the check, how long it took, and that it passed. |
| `prepush_failed` | The check ran and failed, or ran past its timeout. | Nothing is pushed. The effect's outcome carries the last 64 KiB of output, cut the way a check log is. For an `update`, the merge it was checking is undone, so the checkout is exactly where the round left it. |
| `prepush_unavailable` | The program is not there, is a directory, or is not executable. | A decision for a person. The implementer is never asked to fix the host. |

A timeout is a failure and never a pass: nothing was proven.

## What follows a failure

The implementer resumes **in the round it is already in**: no round is spent, and
the round allowance is not consulted. Its prompt names the command and its
output, in the same shape a CI failure is reported, so a round reads one list of
evidence whatever stage found it. After an `update` failure the prompt also names
the target commit and says the factory's merge was undone, so the implementer
makes that merge itself to see what the check saw.

After three pre-push failures in a row on one round the factory raises a
`prepush_failed` decision instead of repairing again: a check that fails three
times with the implementer's answers in between is a question about the check or
the work, not another repair.

## Visibility

The round records that a check ran, how long it took, whether it passed, and how
many times in a row it has failed on that round (`FactoryRound.PrePush`). The
item's activity names the failure and the count; the Studio shows the configured
command read-only on the item's Settings, beside its other approved settings.

## Marshal's own script

`scripts/ci/prepush.sh` is what Marshal's own drafts point at:

- it runs `scripts/test.sh changed --base "$MARSHAL_CHECK_BASE"`, the Go packages
  the diff can affect;
- it adds `flutter analyze` and `flutter test` when the diff touches `app/` and
  `flutter` is on the path;
- it says which checks ran, and on a legacy configured-command check a host
  without flutter skips the app checks and passes: the project asked for a
  quick check, not for a toolchain it may not have. Under the isolated
  verification runner (below) the same missing toolchain is a required portion
  that could not run, reported as unavailable.

`scripts/ci/prepush_test.sh` exercises it against throwaway checkouts: a Go-only
change, an app change, an app change with no flutter (legacy and typed), a
failing Go check, a missing test script (legacy and typed), and a run with no
base.

## Approved isolated profiles (plan 1, design D1–D2)

An approval may select a fast pre-publish profile instead of `prePushCheck`
(`FactoryConfig.PrePublishProfile`); selecting both is refused. The user-global
`[[verification.profiles]]` catalog (example:
`docs/studio-fleet-factory/verification-profiles.example.toml`) owns the argv
vector, allowed canonical projects, timeout (at most 120 s), workspace
capability and optional image identity. A project config cannot define profiles;
it is ignored and diagnosed. Plans and project defaults may name a profile and
nothing else — never a command, path, flag, script or environment override. A
dry run, approval and every later revision resolve the name through the host's
`host/verification_profiles` operation and freeze the descriptor, including its
settings digest, on `FactoryApproval.PrePublish`. The profile catalog digest is
part of the settings version, so a profile changed between review and approval
is refused as a settings conflict.

`session/verification_run` runs the frozen profile against the exact committed
candidate in a disposable checkout derived from the worker's owned session:
base/head/tree and profile digest are machine-owned, the original worktree is
left untouched (even when dirty), the executable identity is rechecked and may
not live in the project tree, the environment is an allowlist with a private
HOME and no provider credentials, and cancellation/timeout kills the process
group. It returns bounded typed evidence (`FactoryVerificationEvidence`) with
item and effect identity, approval revision, phase, candidate identity, profile
digest, environment, duration, verdict, exit reason and a short sanitized
diagnostic. Under the runner (`MARSHAL_VERIFY_TYPED=1`, set by its allowlisted
environment) `scripts/ci/prepush.sh` gives typed results through its exit
status: 0 passed, 1 test failure, 2 setup failure, 3 required portion
unavailable. A legacy configured-command check runs the script without that
marker and keeps the original behavior — a missing flutter is a skip and the
run passes, and only the exit statuses the script always used are produced.

Hooks extended by the change:

- **publish** (`web/bridge/factory_effects.go`) and **update**
  (`web/bridge/factory_merge_target.go`) call `factoryRunPrePushForPush` after
  the commit or merge and before the push. The profile path runs the frozen
  descriptor; the legacy `prePushCheck` path is unchanged.
- **controller dispatch** writes `prepush_started` intent in the same journal
  append that dispatches a profile push effect, and dispatches profile publish
  asynchronously so a slow check does not hold the scheduler pass open for
  other eligible items.
- **`CompleteFactoryEffect`** records bounded evidence on the round; a failed
  test reuses the same-round repair path and three-failure cap, while
  unavailable/timeout raises `prepush_unavailable` for a person. Late or
  duplicate results are rejected by the existing effect recovery model.
- **prompts** name the profile, verdict/exit reason and bounded diagnostic for a
  same-round repair; **timeline** splits the recorded check duration into a
  `prepublish` span so it is not counted as publish work twice.

An unsupported workspace surfaces as a person's decision, never as an
implementer repair: `host/verification_profiles` reports `capability.available:
false` with the reason (for example a passthrough sandbox or a container runtime
that cannot start), approval refuses the profile on that host, and a run that
cannot meet the capability returns `unavailable` evidence mapped to
`prepush_unavailable`'s decision with the host-side reason. Legacy configured
command checks keep their existing behavior and journal bytes.
