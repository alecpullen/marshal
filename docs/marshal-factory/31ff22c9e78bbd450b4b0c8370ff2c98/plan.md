# Factory forges 5: Gitea and Forgejo in the Studio

Factory: `key: factory-forges-5`, `needs: [factory-forges-1]`, `notAlongside: []`.

A person connects a Gitea or Forgejo repository to the factory from the
Studio:
- the forge kind;
- its API base;
- a token credential;
- expected checks discovered as commit status contexts.

The Studio says "the forge", or the forge's name, wherever it now says GitHub
about something that is not GitHub's alone.

- **Design:** [design.md](../design.md), F1 and F6.
- **Authored against:** `main` at `144ce73e5`.
- **Executed as:** one commit per task, `factory-forges-5: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move. Read
`docs/studio-flutter/design-system.md` first: it is normative under
`app/lib/src/ui/`.

## Findings

1. **Expected checks.** The project defaults tab,
   `app/lib/src/ui/project/defaults_tab.dart` around lines 820–1050, already
   accepts `commit_status:<name>` lines beside `check_run:<name>:<app id>`.
   It asks for an "App id" field, which a Gitea or Forgejo repository does
   not need.
2. **Connecting repositories.** The repository connection flow, and its
   mock at `docs/studio-fleet-factory/connect-repo.html`, registers a
   repository with `forge` and `apiBase`, and a credential by reference.
   Find the screen under `app/lib/src/ui/` before changing it.
3. **The probe.** Plan 3, if it has merged, records on each repository the
   product, version and operations. If it has not, this plan shows only what
   plan 1's capability report gives.
4. **Refusal wording.** Plan 1 changed the factory's refusals to name the
   forge, and the Studio shows them as given.

## Decisions

1. **Choosing a forge.**
   - Connecting a repository offers GitHub, Gitea and, once plan 3 has
     merged, Forgejo.
   - For Gitea and Forgejo the API base is required. It is pre-filled from
     the repository URL's host as `https://<host>/api/v1`, and the person can
     edit it.
2. **What the forge offers.** After a repository is saved, its row shows the
   forge's capability report:
   - the operations present;
   - for any missing that the factory needs, the reason;
   - the probed product and version, when plan 3 provides them.
3. **Expected checks by forge.**
   - For Gitea and Forgejo, the defaults tab offers commit status contexts
     only, without the App id field.
   - Its discovery lists the contexts seen on the target branch's recent
     commits, for the person to pick from.
4. **Wording.** Every string in the factory's screens that says GitHub about
   something any forge does says the forge's name instead.
5. **States.** Each new or changed screen handles loading, empty, stale,
   error and unavailable, and is registered with fixtures for each in
   `app/test/support/screens.dart`.

## Non-goals

- Creating repositories on the forge from the Studio.
- Managing forge tokens. Credentials stay references to secrets the host
  holds.

## Contracts

No new wire types beyond plans 1 and 3. If the discovery in Decision 3 needs
an endpoint, add it to `web/bridge/contract` and regenerate the Dart contract.

## Tasks

1. **Choosing a forge.** Implement Decision 1, with widget tests for each
   forge and for an API base that fails to parse.
2. **What the forge offers.** Implement Decision 2, with a widget test and
   fixtures for a full report, a report missing a required operation, and an
   unreachable forge.
3. **Expected checks.** Implement Decision 3, with the discovery endpoint if
   needed (Go tests for it) and widget tests.
4. **Wording and states.** Implement Decisions 4 and 5.
5. **Goldens and shots.** Update the gallery goldens if the kit changed (on
   Linux), and render the changed screens with `scripts/ui-shots.sh` for the
   PR description.
6. **Documentation.** Update the connection mock's notes or
   `docs/studio-fleet-factory/README.md` with the forge choice. Mark the
   Studio's part done in `docs/factory-forges/design.md`.

## Verification

`cd app && flutter analyze && flutter test`, the Dart contract currency test,
`CGO_ENABLED=1 go test ./web/...` if Go changed, and the screenshots.
