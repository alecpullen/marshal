# Marshal's checks run on the home Gitea as well as on GitHub

**Goal:** the six required checks can run on Gitea Actions, and nothing changes on GitHub.
**Spec:** `docs/home-gitea/feature-spec.md`
**Factory key:** `home-gitea-ci`
**Needs:** none
**Base commit:** `a5ae88d7e0fca2397e134eaf65e0005b44c26cbc`
**Non-goals:** changing what a check proves; moving releases; registering a runner; changing any repository's settings; Forgejo's Actions.

**Assumptions, verified at the base:**

- `.github/workflows/go-checks.yml` has the jobs `changes`, `go`, `drain-fixture`, `forge-conformance`, `usability`, `app-tests`, `app-build`, `app`, `remote-operator` and `release-config`. The required checks are the names *Go tests and vet*, *App tests and Studio build*, *Installer and release config*, *Scripted usability*, *The update helper's fixture* and *Remote operator acceptance (plan 7)*.
- `app-build` uploads the artifact `studio-web-appjob`, and `remote-operator` downloads it. The uploads `usability-report` and `remote-operator-report` are for a person to read, and the latter's content is also printed to the log.
- `release.yaml` calls `go-checks.yml` through `workflow_call`, and has jobs on `macos-latest`. `android.yml` runs for a pull request or by hand.
- `scripts/ci/changes.sh` selects everything for a change under `.github/` or `scripts/ci/`.

Do not contact any Gitea server, and do not run or register a runner. Commit each task with the subject `home-gitea-ci: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

The condition, written the same way everywhere:

```yaml
if: github.server_url == 'https://github.com'
```

Joined to a condition that is already there with `&&`, the older one in brackets.

```sh
# scripts/ci/workflows_test.sh (new)
# Checks the rules of docs/home-gitea/feature-spec.md on the workflow files.
# Usage: sh scripts/ci/workflows_test.sh [DIR], DIR being .github/workflows.
# Exit 0 when they hold, 1 with one line for each fault.
```

```
packaging/ci/Containerfile       the image a home job runs in
packaging/ci/runner-config.yaml  the runner's settings, with no secret in it
```

## Task 1: Say what only GitHub runs

**Goal:** on another server, no job waits for a machine or a service that is not there.
**Files:** `.github/workflows/release.yaml`, `.github/workflows/android.yml`, `.github/workflows/go-checks.yml`

**Steps:**

1. Every job of `release.yaml` gets the condition, the one that calls `go-checks.yml` included. A job with `always()` or a condition of its own keeps it, joined.
2. `debug-apk` in `android.yml` gets the condition, and the workflow also runs on a push to `main` with the same `paths`.
3. `forge-conformance` in `go-checks.yml` gets the condition, joined to the one it has.
4. Every step that uses `actions/upload-artifact` or `actions/download-artifact` gets the condition, joined.

**Verify:** `python3 -c "import yaml,glob;[yaml.safe_load(open(f)) for f in glob.glob('.github/workflows/*')]"`

## Task 2: The Studio without an artifact

**Goal:** *Remote operator acceptance* serves a Studio built from the same commit on either server.
**Files:** `.github/workflows/go-checks.yml`

**Steps:**

1. In `remote-operator`, after Go is set up, add steps for a server that is not GitHub: set up Flutter as `app-build` does, with the same version, then `flutter pub get` and the exact `flutter build web` command `app-build` uses, in `app`. Their condition is `github.server_url != 'https://github.com'`, joined to the one the job's other steps have.
2. After both ways of getting the Studio, add a step for either server that fails with one sentence when `share/marshal/studio/index.html` is missing or empty. The two ways are then held to one result.
3. Change nothing else in the job, and leave its `needs` as it is.

**Verify:** the `python3` line of task 1

## Task 3: The rules are checked

**Goal:** a later change to the workflows cannot quietly break the home server.
**Files:** new `scripts/ci/workflows_test.sh`, `.github/workflows/go-checks.yml`

**Steps:**

1. The script reads the workflows with `python3` and `yaml`, and reports:
   - a job whose `runs-on` names `macos` or `windows`, directly or through its matrix, without the GitHub condition;
   - an artifact step without it;
   - a job in `release.yaml` without it;
   - a required check's name, from the list in this plan's assumptions, that no job has, or that has the GitHub condition on its job;
   - a Flutter version that differs between steps.
2. It ends by running itself on small faulty files made in a temporary folder, one for each rule, and fails if any passes.
3. Run it in the `changes` job after *Test the app shard selector*. Install `python3-yaml` there only if importing it fails.

**Verify:** `sh scripts/ci/workflows_test.sh`

## Task 4: The image and the runner's settings

**Goal:** a job at home finds the tools GitHub's image gives it.
**Files:** new `packaging/ci/Containerfile`, new `packaging/ci/runner-config.yaml`

**Steps:**

1. Start from `docker.io/library/ubuntu:24.04`. Install what the jobs use and do not install themselves: `git`, `curl`, `ca-certificates`, `build-essential`, `python3`, `python3-yaml`, `shellcheck`, `sudo`, `unzip`, `xz-utils`, `zip`, `jq`, `procps`, `file`. Install also what they add with `apt-get`, so that step finds it there: `openssh-server`, `brotli`, `clang`, `cmake`, `ninja-build`, `pkg-config`, `libgtk-3-dev`, `liblzma-dev`, `xvfb`, `libayatana-appindicator3-dev`. Install Node 20, which the actions need, from a release named with its SHA-256.
2. Read the jobs' `run` steps once more for any other program, and add what is missing.
3. Make `/run/sshd`. Add the user `runner` with id 1001 and `sudo` without a password, and end with `USER runner`: some Go tests check a file that cannot be read, which root always can.
4. Bake in no source, token or cache. Do not remove the `apt-get` steps from the workflow, which GitHub still needs.
5. In `runner-config.yaml`: `capacity: 2`; the label `ubuntu-latest:docker://localhost/marshal-ci:latest`; no privileged containers; no mounted container socket; container options that limit a job to 8 processors and 16 GB; the runner's own cache on; and a 60 minute limit for a job. Explain each in one comment line, and say that the registration token is given on the command line and never written here.

**Verify:** `python3 -c "import yaml;yaml.safe_load(open('packaging/ci/runner-config.yaml'))"`. Build the image only if `podman` works in the checkout, and say in the report whether it was built.

## Task 5: The page a person follows

**Files:** new `docs/factory-forges/home-gitea.md`, `docs/factory-forges/design.md`, `docs/dev-loop.md`

**Steps:**

1. Move the *Rollout: Marshal on the home Gitea* section of `design.md` to the new page, leaving a link, and bring it up to date with the spec's decisions. It has four parts: *The runner*, *The trial*, *The switch* and *Going back*.
2. *The trial*: make `marshal-trial` as a plain copy, not a mirror, with pull requests and Actions on. Run `scripts/forge-conformance.sh --workflow` against the server. Run every check on `main` three times, one of them while the factory is busy, and note the times. Then take one small factory item from start to merge. It passes when all six checks are green each time, and the item merges with no step taken by hand.
3. The expected checks are commit statuses there, named `checks / Go tests and vet (pull_request)` and so on. List all six in full, and say to compare them with what the server shows before saving them.
4. *The switch*, in this order: finish or close the items on GitHub; pause the factory; sync the pull mirror a last time and compare `main` on both; convert it to a regular repository, with pull requests and Actions on; connect it in Marshal and make it the project's; add the push mirror; resume.
5. Say plainly in that part: the push mirror makes GitHub the same as the home server, so a branch that exists only on GitHub is deleted, and its open pull request closes. Its token needs *Contents* and *Workflows*, both read and write, for this one repository. Pull requests and their numbers do not move: old ones stay on GitHub, and new ones start again from 1.
6. *Going back*: pause, remove the push mirror, point the project at the GitHub repository again, resume. Open pull requests at home are opened again by hand.
7. In `docs/dev-loop.md`, link the page.

**Verify:** `git grep -n 'home-gitea.md' docs` shows both links

## Final verification

- `sh scripts/ci/workflows_test.sh`, `sh scripts/ci/changes_test.sh` and `sh scripts/ci/app_test_shard_test.sh`
- `shellcheck scripts/ci/workflows_test.sh` when it is installed
- On the pull request, all six required checks pass on GitHub. This change selects every check, so *Remote operator acceptance* runs in full.

## Integration note

Merging this changes nothing on the home server. A person runs the trial afterwards, by the page in task 5. Whether the image is complete is only proved there.
