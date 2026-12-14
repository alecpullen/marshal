# Reviewer verify 1: the verify grant in the policy engine

**Goal**: an Ask session can carry a verify grant that admits build and test commands whose writes stay outside the workspace. The file tools, workspace writes, publishing, destructive, environment, privilege and unclassified operations stay refused. A session asks for the grant when it is created, as it asks for `auto`.

**Base**: current `origin/main`. **Design**: [Reviewers may run commands, never edit](../design.md), D1 and D2.

**Scope and assumptions**:

- **Code:**
  - `internal/interaction/state.go` (`State`, `Patch`, `Ceiling`, `Defaults`);
  - the policy engine in `internal/tools/policy/`, starting with `evaluation.go`'s Ask ceiling (the checks at about lines 103, 288 and 320);
  - the shell analyzer (`shell_classify.go`, `shell_scope.go`, `shell_types.go`);
  - the session's policy parameters in `internal/acp/sessionpolicy.go` and `internal/acp/interaction.go`;
  - the bridge's `SpawnOptions` in `web/bridge` and the contract type that carries a spawn's policy;
  - tests.
- **Rules to read first:**
  - how `auto` and `system_access` travel from `session/new` to the state and the admission check;
  - how the analyzer resolves a write target's scope and how it recognises build and test commands (`ReasonBuildTest`).

  Add verify the same way. Do not add a third mode.
- **Unchanged:** Act's behaviour, the destructive floor, explicit deny rules, `ModeHasEditing`, and the prompt-prefix rule (nothing here touches prompts).

## Task 1: the grant

- [ ] Write the failing tests first:
  - verify round-trips through the interaction state and its JSON (`verify`, omitted when false, so existing stored states are unchanged);
  - a session created with Ask and verify reports it;
  - a ceiling that forbids it refuses it;
  - verify on an Act session is accepted and changes nothing.
- [ ] Add verify to `State`, `Patch`, `Ceiling` and the session policy parameters, and carry it through `session/new` and the access commit exactly as `auto` is carried.
- [ ] Add verify to the bridge's spawn options and the spawn's policy parameters. Regenerate the Dart contract if a contract type changed. `web/` stays standard library only.

## Task 2: the Ask ceiling with verify

- [ ] Write the failing tests first, as a table over commands evaluated in Ask with verify, Ask without it, and Act:
  - **admitted with verify:** `go test ./web/bridge -run X`, `go vet ./...`, `go build ./cmd/marshal`, `flutter analyze`, `flutter test test/model`, `scripts/ui-shots.sh shell`, `git diff`, `git log`;
  - **refused with verify:**
    - `go test ./x -update`;
    - `UPDATE_STUDIO_REQUESTS=1 flutter test`;
    - `go generate ./...`;
    - `gofmt -w .`;
    - `sed -i s/a/b/ f.go`;
    - `git checkout -- f.go`, `git commit`, `git push`;
    - `python3 -c "open('x','w')"`;
    - `rm -rf app/build`;
    - `file.write` and `file.edit`;
  - **without verify:** every admitted case is refused, as today.
- [ ] Admit, in Ask with verify, an operation whose effects are a read, plus writes whose resolved targets are all outside the workspace (scratch, the temp directory, caches) or inside it on a path the repository ignores. Ask whether a path is ignored with the repository's own ignore rules (the scanner in `internal/repo` has a gitignore reader). Every other effect keeps Ask's refusal and its reason.
- [ ] Teach the analyzer the side-effect writes D2 names: a `-update` flag on a test run, an `UPDATE_*` or `*_UPDATE` environment assignment, `go generate`, a formatter's write flag, and the git subcommands that change the tree or the index. Each is classified as a workspace write. If a command's targets cannot be resolved, it is unknown, and verify does not admit it.
- [ ] The refusal reason for a command verify does not admit says what was refused and why ("writes into the workspace", "publishes"), not "requires Act". A reviewer reading it then knows Act would not be granted either.

## Verify

- Run `go test ./internal/interaction/... ./internal/tools/policy/... ./internal/acp/... ./web/bridge/...`, `go vet ./...`, and the contract currency test. `TestWebIsStdlibOnly` must pass.
- For each table row, revert the admission change and confirm the row's test fails: the admitted rows must fail closed without it.
- Commit each task separately.
