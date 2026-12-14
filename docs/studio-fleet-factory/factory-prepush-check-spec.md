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
- it says which checks ran, and a host without flutter is reported as a skip
  rather than a failure: the project asked for a quick check, not for a
  toolchain it may not have.

`scripts/ci/prepush_test.sh` exercises it against throwaway checkouts: a Go-only
change, an app change, an app change with no flutter, a failing Go check, and a
run with no base.
