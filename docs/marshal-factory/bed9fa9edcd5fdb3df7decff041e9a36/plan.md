# Factory skill 1: factory_projects names each project — implementation plan

**Goal:** `factory_projects` answers a name and a repository for each project, so an agent can match its checkout.
**Spec:** [feature-spec.md](../feature-spec.md) (D13), included as the submission's spec.
**Factory key:** `factory-skill-project-names`
**Needs:** none.
**Authored against:** `main` at `6ba82eeaa`.

## Non-goals

- Changing `factory_defaults`, whose repository list is every repository the client may name on this host.
- Answering a host path, or listing a project the client holds no grant on.

## Assumptions (verified at the base)

- `web/bridge/mcp_factory_tools.go`: `factoryToolProjects` builds one `entry` map per grant, from the `root` that
  `ProjectRootByID` answers. `"List the opaque project ids this client holds factory authority on…"` is the tool's
  description.
- `web/bridge/marshal_studio_tools.go`: `factoryToolProjectsBuiltin` builds the same entry for a built-in session.
- `web/bridge/git.go`: `(*gitRunner).runCtx(ctx, dir, cred, args…)` runs git; the fleet holds one as `s.fleet.git`,
  which may be nil.
- `web/bridge/forge.go`: `parseOwnerRepo(remoteURL)` answers the owner and the repository of an HTTPS or SSH remote.
- `web/bridge/mcp_factory_integration_test.go`: `assertNoHostPath(t, text, root)`.

## Contracts

```go
// web/bridge/factory_project_identity.go

// factoryProjectIdentity is what a client may be told a project is: never a
// path, and never a remote's own URL, which may carry a credential.
type factoryProjectIdentity struct {
	Name       string // the last element of the project's root
	Repository string // "host/owner/repo" of its origin remote, or ""
}

// factoryProjectIdentityOf reads root's identity. A project with no origin
// remote, or whose remote cannot be read within factoryRemoteTimeout, answers
// its name alone.
func (s *Server) factoryProjectIdentityOf(ctx context.Context, root string) factoryProjectIdentity

// factoryRemoteName answers "host/owner/repo" for an HTTPS or SSH remote URL,
// with the host in lower case and without a user, password, port or ".git".
// ok is false for a local path and for anything it cannot read.
func factoryRemoteName(remoteURL string) (name string, ok bool)

const factoryRemoteTimeout = 2 * time.Second
```

## Task 1: name each project

**Goal:** both listings carry `name`, and `repository` when it is known.

**Files:** `web/bridge/factory_project_identity.go` (new), `web/bridge/factory_project_identity_test.go` (new),
`web/bridge/mcp_factory_tools.go`, `web/bridge/marshal_studio_tools.go`.

**Steps:**

1. Create the file with the declarations above. Read the remote with `git remote get-url origin` in the root, with an
   empty `Credential`. Use `parseOwnerRepo` for the path and take the host from the URL, or from the text between
   `@` and `:` for the `user@host:path` form.
2. In `factoryToolProjects`, set `name` on every entry and `repository` when it is not empty.
3. In `factoryToolProjectsBuiltin`, resolve the root with `ProjectRootByID(status.ProjectID)` and do the same.
4. Extend the tool's description with: "Each entry also carries the project's name and, when its origin remote is
   known, its repository as host/owner/repo, to match against a checkout's own remote."

**Tests:**

- `TestFactoryRemoteName`: HTTPS, HTTPS with a user and password, HTTPS with a port, `git@host:owner/repo.git` and
  `ssh://git@host/owner/repo`. A local path and an empty string answer false. No answer contains the password.
- `TestFactoryProjectsNamesTheProject`: a granted project with an origin remote answers both fields, and the result
  passes `assertNoHostPath`.
- `TestFactoryProjectsWithoutARemote`: the entry has a name and no `repository` key.
- `TestBuiltinFactoryProjectsNamesTheProject`: a built-in session's listing carries the same fields.

**Verify:** `go test ./web/bridge -run 'FactoryRemoteName|FactoryProjects' -count=1` passes.

## Final verification

```bash
gofmt -l web | (! grep .)
go vet ./web/...
go test ./web/... -count=1
```
