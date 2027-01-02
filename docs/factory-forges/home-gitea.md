# Marshal on the home Gitea

This is the page a person follows to move Marshal's own development onto the
home Gitea at `git.home.alecpullen.dev`. Decisions and the reasoning behind
them are in [`design.md`](design.md); the ci-speed rules still apply, because
the workflows are one set for both servers.

The six required checks are the same on either server, and each runs in full at
home. Releases stay on GitHub: the home server pushes `main` and tags there, and
a tag still starts the release. The Android build and the forge conformance job
run on GitHub only, for each push to `main`; neither is a required check.

## The runner

Register `act_runner` on strix under its own user, with jobs in rootless podman
containers. Its settings are in `packaging/ci/runner-config.yaml`: two jobs at a
time, the `ubuntu-latest` label pointing at the image in
`packaging/ci/Containerfile`, no privileged containers, no mounted container
socket, at most 8 processors and 16 GB of memory per job, the runner's own cache
on, and a one-hour limit for a job. The registration token is given on the
command line and is never written into the config.

The image is built from the image definition and tagged under the name the
label asks for:

```sh
podman build -t localhost/marshal-ci:latest -f packaging/ci/Containerfile packaging/ci
```

It carries the tools GitHub's `ubuntu-latest` image gives a job, Node 20 for
the actions, and a `runner` user with uid 1001 and passwordless `sudo`. Nothing
of Marshal's source, tokens or caches is baked in.

The workflow's own `apt-get` steps stay: GitHub still needs them, and at home
they find the packages already installed.

## The trial

Nothing in the real repository changes until the trial passes.

1. Make `marshal-trial` on the home server as a plain copy, not a mirror, with
   pull requests and Actions on.
2. Run `scripts/forge-conformance.sh --workflow` against the server.
3. Run every check on `main` three times, one of them while the factory is
   busy, and note the times each run takes.
4. Take one small factory item from start to merge. It starts as a draft, is
   worked by the factory, and merges from the trial repository.

The trial passes when all six required checks are green each of the three times
and the item merges with no step taken by hand. Do not register the trial's
checks or change the real repository's settings on the strength of a partial
run.

The expected checks at home are commit statuses, named `checks / <job name>
(<event>)`. For a pull request they are:

- `checks / Go tests and vet (pull_request)`
- `checks / App tests and Studio build (pull_request)`
- `checks / Installer and release config (pull_request)`
- `checks / Scripted usability (pull_request)`
- `checks / The update helper's fixture (pull_request)`
- `checks / Remote operator acceptance (plan 7) (pull_request)`

Compare this list with the statuses the home server itself shows for the trial
pull request before saving them as expected checks anywhere.

## The switch

Once the trial passes, do this in order:

1. Finish or close the factory items that are still on GitHub.
2. Pause the factory.
3. Sync the pull mirror one last time and compare `main` on both servers.
4. Convert the home repository from a pull mirror to a regular repository, with
   pull requests and Actions turned on.
5. Connect it in Marshal and make it the project's forge.
6. Add the push mirror to GitHub.
7. Resume the factory.

The push mirror makes GitHub the same as the home server. A branch that exists
only on GitHub is deleted by the next sync, and its open pull request closes.
The push mirror's fine-grained GitHub token needs *Contents* and *Workflows*,
both read and write, for this one repository.

Pull requests and their numbers do not move: old pull requests stay on GitHub
as they were, and new pull requests at home start again from 1. A release tag
pushed through the mirror still runs the GitHub release workflow.

## Going back

If the move has to be undone:

1. Pause the factory.
2. Remove the push mirror.
3. Point the project at the GitHub repository again in Marshal.
4. Resume the factory.

Open pull requests at home are not moved by this; open them again by hand on
GitHub.
