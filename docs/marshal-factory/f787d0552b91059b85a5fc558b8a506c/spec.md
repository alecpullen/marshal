# Marshal's own development on the home Gitea

`docs/factory-forges/design.md` planned this move, with a runbook for a person. The forge work it waited for is done. What is left in the repository is the checks: they were written for GitHub's machines.

## What is there

- The server is Gitea 28.4.0 at `git.home.alecpullen.dev`, reachable only on the tailnet. It has a public pull mirror of Marshal, updated every eight hours, with pull requests and Actions off.
- Gitea Actions reads `.github/workflows` and gives each commit a status named `checks / <job name> (<event>)`.
- `.github/workflows/go-checks.yml` runs on `ubuntu-latest`. GitHub's image for that has tools a plain container has not: `shellcheck`, `python3-yaml`, `sudo`, an SSH server and more.
- `actions/upload-artifact@v4` and `download-artifact@v4` refuse any server that is not GitHub. One required check, *Remote operator acceptance*, gets the Studio through them.
- `release.yaml` needs macOS machines, signing keys and GitHub releases. The installer and Homebrew read from there.

## Decisions

- **H1. One set of workflows for both servers.** A step or job that only GitHub can run says so with `github.server_url == 'https://github.com'`. There is no second copy to keep in step.
- **H2. Releases stay on GitHub.** The home server pushes `main` and tags there, and a tag still starts the release.
- **H3. The six required checks run in full at home.** None is made weaker to fit.
- **H4. The Android build and the forge conformance job run on GitHub only,** for each push to `main`. Neither is a required check. A fault they find is found after the merge.
- **H5. Jobs run in containers, not as root,** two at a time to begin with, with a limit on processors and memory, because the machine is shared with the factory.
- **H6. A trial comes first,** in a repository of its own called `marshal-trial`. Nothing about the real repository changes until it passes.

## Order

1. The factory plan `home-gitea-ci`: checks that run on both servers.
2. A person's trial, by `docs/factory-forges/home-gitea.md`.
3. The switch, by the same page, once the items on GitHub are finished.
