# Background lanes 2: the plan check, code half — implementation plan

**Goal:** a draft or queued item answers which of the files, functions and tests its plan names are not on the
target branch.
**Spec:** [feature-spec.md](../feature-spec.md), section 5.1's code half, included as the submission's spec.
**Factory key:** `background-lanes-2`
**Needs:** none.
**Authored against:** `main` at `0cf919ef7`.

## Non-goals

- The model half of the check, the `background` slot, and the shared rules of section 4.
- Refusing a draft or an approval. The check only reports.
- Studio screens. The result is served here and drawn in a separate pull request.
- Journalling results. Each read checks the current plan against the branch's current head.

## Assumptions (verified at the base)

- `factoryAPI` in `web/bridge/factory_http.go` has `store`, `controller`, `fleet` and `assessor`, and every
  value of it is made as `&factoryAPI{…}`.
- `factoryReadSource` in `web/bridge/factory_sources.go` prepares a mirror and resolves a branch with
  `a.fleet.ws.Repo`, `a.fleet.creds.Resolve(ctx, DefaultOwnerID, repo.CredRef)`,
  `a.fleet.git.EnsureMirrorCapped(ctx, a.fleet.stateDir, repo.URL, cred, a.fleet.limits.MaxCloneMB<<20)`,
  `a.fleet.factoryFetchBranch(ctx, repo, mirror, ref, ref)` and `a.factorySourceCommit(ctx, mirror, ref)`.
- `(g *gitRunner) runCtx(ctx, dir, cred, args...) ([]byte, error)` in `web/bridge/git.go` wraps the command's
  error with `%w`, so `errors.As` finds an `*exec.ExitError`.
- `GET /api/factory/items/{id}/usage` in `factory_http.go` shows the route pattern to follow:
  `api.Get(id)`, a 404 for `ErrFactoryNotFound`, and `api.(*factoryAPI)` for the concrete service.
- `factoryToolStoredItem` in `web/bridge/mcp_factory_tools.go` is the answer of `factory_create_draft` and
  `factory_update_draft`. `factoryToolCreateDraft` ends with
  `writeFactoryToolResult(w, id, factoryToolStored(…))`, and `factoryToolUpdateDraft` builds its answer in a
  variable named `result`. `s.factory` is the service.
- `newSourceFixture` in `web/bridge/factory_sources_test.go` gives an offline repository `repo-1` on `main`
  with an `api`, and its `commit(t, branch, files)` pushes files.

## Contracts

```go
// contract/factory_plan_check.go
package contract

// FactoryPlanCheck is which names in an item's plan are on its target branch.
type FactoryPlanCheck struct {
	ItemID       string `json:"itemId"`
	TargetBranch string `json:"targetBranch"`
	Commit       string `json:"commit"`
	// Checked is how many distinct names were looked up.
	Checked int `json:"checked"`
	// Truncated is true when the plan names more than the check looks up.
	Truncated bool `json:"truncated,omitempty"`
	// Missing are the names not found, in the plan's order.
	Missing []FactoryPlanCheckName `json:"missing"`
}

// FactoryPlanCheckName is one name the target branch does not have.
type FactoryPlanCheckName struct {
	Kind    string `json:"kind"` // "path" or "symbol"
	Name    string `json:"name"`
	Line    int    `json:"line"`    // the plan's own line number, from 1
	Section string `json:"section"` // the nearest heading above it
}
```

```go
// factory_plan_check.go
type factoryPlanName struct {
	Kind, Name, Section string
	Line                int
}

func factoryPlanNames(plan string) []factoryPlanName
func (a *factoryAPI) PlanCheck(ctx context.Context, item FactoryItem) (contract.FactoryPlanCheck, error)
```

## Task 1: read the names out of a plan

**Goal:** a pure function lists the names a plan says exist.

**Files:** `web/bridge/factory_plan_check.go` (new), `web/bridge/factory_plan_check_test.go` (new).

**Steps:**

1. Create `factory_plan_check.go` with the code below. The rules it encodes: only inline code spans outside
   fenced blocks count; a name the plan declares in a fenced block, or marks as new, is
   expected to be missing; "new" must sit right beside the name, so "add a call to" an existing function still
   checks that function; a `Test…` name counts only under a heading that contains "Assumptions", because
   everywhere else a plan names the tests it will add.

   ```go
   package bridge

   import (
   	"regexp"
   	"strings"
   )

   // The code half of the plan check (background lanes 5.1): which files and
   // symbols a plan names are not on its target branch. It reads text and git
   // only, and no model.

   type factoryPlanName struct {
   	Kind, Name, Section string
   	Line                int
   }

   var (
   	factoryPlanSpan    = regexp.MustCompile("`([^`]+)`")
   	factoryPlanPath    = regexp.MustCompile(`^[A-Za-z0-9_.\-]+(/[A-Za-z0-9_.\-]+)*\.(go|dart|md|sh|py|json|toml|yaml|yml|sql|ts|js|html|css)$`)
   	factoryPlanLineRef = regexp.MustCompile(`(:\d+)+(-\d+)?$`)
   	factoryPlanSymbol  = regexp.MustCompile(`^\*?([A-Za-z_][A-Za-z0-9_]*\.)*([A-Za-z_][A-Za-z0-9_]*)(\(.*\))?$`)
   	factoryPlanWord    = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)
   	factoryPlanCamel   = regexp.MustCompile(`[a-z0-9][A-Z]`)
   	// factoryPlanNew matches the text just before a name the plan adds: "add",
   	// "create a", "a new field". One word may stand between, so "add a call to"
   	// does not match.
   	factoryPlanNew = regexp.MustCompile(`(?i)\b(new|add|adds|create|creates|gain|gains|introduce|introduces|called|named)(\s+(a|an|the))?(\s+\w+)?\s*$`)
   )

   // factoryPlanNames lists the names a plan says are already on its base, each
   // once, in the plan's order.
   func factoryPlanNames(plan string) []factoryPlanName {
   	lines := strings.Split(plan, "\n")
   	declared := map[string]bool{}
   	fenced := make([]bool, len(lines))
   	in := false
   	for n, line := range lines {
   		if strings.HasPrefix(strings.TrimSpace(line), "```") {
   			in = !in
   			fenced[n] = true
   			continue
   		}
   		if fenced[n] = in; in {
   			for _, word := range factoryPlanWord.FindAllString(line, -1) {
   				declared[word] = true
   			}
   		}
   	}
   	// A file the plan creates is named again by later tasks, so its mark holds
   	// for the whole plan.
   	created := map[string]bool{}
   	for n, line := range lines {
   		if fenced[n] {
   			continue
   		}
   		for _, at := range factoryPlanSpan.FindAllStringSubmatchIndex(line, -1) {
   			if kind, name := factoryPlanNameOf(line[at[2]:at[3]]); kind == "path" && factoryPlanMarkedNew(line, at) {
   				created[name] = true
   			}
   		}
   	}
   	var out []factoryPlanName
   	seen := map[string]bool{}
   	section := ""
   	for n, line := range lines {
   		if fenced[n] {
   			continue
   		}
   		if strings.HasPrefix(line, "#") {
   			section = strings.TrimSpace(strings.TrimLeft(line, "#"))
   		}
   		assumed := strings.Contains(section, "Assumptions")
   		for _, at := range factoryPlanSpan.FindAllStringSubmatchIndex(line, -1) {
   			kind, name := factoryPlanNameOf(line[at[2]:at[3]])
   			if kind == "" || seen[kind+name] {
   				continue
   			}
   			adds := factoryPlanMarkedNew(line, at) || created[name] ||
   				kind == "symbol" && (declared[name] || strings.HasPrefix(name, "Test"))
   			if adds && !assumed {
   				continue
   			}
   			seen[kind+name] = true
   			out = append(out, factoryPlanName{Kind: kind, Name: name, Section: section, Line: n + 1})
   		}
   	}
   	return out
   }

   // factoryPlanMarkedNew reports whether the line marks the span at as something
   // the plan adds: "add" or "new" just before it, or "(new)" just after it.
   func factoryPlanMarkedNew(line string, at []int) bool {
   	return factoryPlanNew.MatchString(line[:at[0]]) || strings.HasPrefix(line[at[1]:], " (new)")
   }

   // factoryPlanNameOf reads one code span as a path or a symbol, or as neither.
   // A symbol must look like one: mixed case, an underscore or a call.
   func factoryPlanNameOf(span string) (kind, name string) {
   	span = strings.TrimSpace(span)
   	if path := factoryPlanLineRef.ReplaceAllString(span, ""); factoryPlanPath.MatchString(path) {
   		return "path", path
   	}
   	match := factoryPlanSymbol.FindStringSubmatch(span)
   	if match == nil {
   		return "", ""
   	}
   	name = match[2]
   	if len(name) < 4 || !(strings.Contains(name, "_") || match[3] != "" || factoryPlanCamel.MatchString(name)) {
   		return "", ""
   	}
   	return "symbol", name
   }
   ```

2. Create `factory_plan_check_test.go` with:
   - `TestPlanNamesReadsPathsAndSymbols`: a path, a path with `:12`, a bare file name, a function, a method and
     a field are listed with their line and section.
   - `TestPlanNamesSkipsWhatThePlanAdds`: a symbol declared in a fenced block, a path marked `(new)`, and a
     test named outside Assumptions are not listed.
   - `TestPlanNamesKeepsCallsToExistingCode`: in "add a call to" a function and "Add" another, only the first
     is listed.
   - `TestPlanNamesKeepsAssumptions`: under "Assumptions", a test and a declared symbol are listed.
   - `TestPlanNamesSkipsProse`: `main`, `true`, `--flag`, a URL and a shell command are not listed.

**Verify:** `go test ./web/bridge -run 'PlanNames' -count=1` passes.

## Task 2: look the names up on the target branch

**Goal:** `PlanCheck` answers the missing names for an item at its target branch's head.

**Files:** `web/bridge/contract/factory_plan_check.go` (new), `web/bridge/factory_plan_check.go`,
`web/bridge/factory_plan_check_test.go`, `app/lib/src/client/contract.g.dart` (generated).

**Steps:**

1. Create the contract file from Contracts, and regenerate the Dart contract with
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
2. Add to `factory_plan_check.go`, extending its imports with `context`, `errors`, `fmt`, `os/exec` and
   `marshal/web/bridge/contract`:

   ```go
   // factoryPlanCheckLimit is how many names one check looks up.
   const factoryPlanCheckLimit = 200

   // factoryItemPlan is the plan an item would run now: its newest approval's,
   // or its draft's while none is approved.
   func factoryItemPlan(item FactoryItem) (plan string, config FactoryConfig) {
   	if n := len(item.Approvals); n > 0 {
   		return item.Approvals[n-1].Plan, item.Approvals[n-1].Config
   	}
   	return item.Draft.Plan, item.Draft.Config
   }

   // factoryTargetCommit is the repository's mirror and the head of the
   // configuration's target branch in it.
   func (a *factoryAPI) factoryTargetCommit(ctx context.Context, c FactoryConfig) (mirror, branch, commit string, err error) {
   	if a.fleet == nil || a.fleet.ws == nil || a.fleet.git == nil {
   		return "", "", "", fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable)
   	}
   	repo, ok := a.fleet.ws.Repo(c.RepoID)
   	if !ok || repo.URL == "" {
   		return "", "", "", factoryConfigRefusal("config.repoId", "repository is not registered", nil)
   	}
   	if branch = c.TargetBranch; branch == "" {
   		branch = repo.Branch
   	}
   	cred, err := a.fleet.creds.Resolve(ctx, DefaultOwnerID, repo.CredRef)
   	if err != nil {
   		return "", "", "", fmt.Errorf("%w: the repository's credential is unavailable", ErrFactoryUnavailable)
   	}
   	if mirror, err = a.fleet.git.EnsureMirrorCapped(ctx, a.fleet.stateDir, repo.URL, cred, a.fleet.limits.MaxCloneMB<<20); err != nil {
   		return "", "", "", fmt.Errorf("%w: the repository's mirror is unavailable", ErrFactoryUnavailable)
   	}
   	if err = a.fleet.factoryFetchBranch(ctx, repo, mirror, branch, branch); err != nil {
   		return "", "", "", fmt.Errorf("%w: the target branch could not be read", ErrFactoryUnavailable)
   	}
   	if commit, err = a.factorySourceCommit(ctx, mirror, branch); err != nil {
   		return "", "", "", fmt.Errorf("%w: the target branch could not be read", ErrFactoryUnavailable)
   	}
   	return mirror, branch, commit, nil
   }

   // PlanCheck looks up every name the item's plan says exists on the target
   // branch's current head. It writes nothing.
   func (a *factoryAPI) PlanCheck(ctx context.Context, item FactoryItem) (contract.FactoryPlanCheck, error) {
   	plan, config := factoryItemPlan(item)
   	mirror, branch, commit, err := a.factoryTargetCommit(ctx, config)
   	if err != nil {
   		return contract.FactoryPlanCheck{}, err
   	}
   	out := contract.FactoryPlanCheck{ItemID: item.ID, TargetBranch: branch, Commit: commit, Missing: []contract.FactoryPlanCheckName{}}
   	names := factoryPlanNames(plan)
   	if len(names) > factoryPlanCheckLimit {
   		names, out.Truncated = names[:factoryPlanCheckLimit], true
   	}
   	listing, err := a.fleet.git.runCtx(ctx, mirror, Credential{}, "ls-tree", "-r", "--name-only", commit)
   	if err != nil {
   		return contract.FactoryPlanCheck{}, fmt.Errorf("%w: the target branch's files could not be listed", ErrFactoryUnavailable)
   	}
   	// Each path is kept with a leading slash, so a plan may name a file by its
   	// last parts and a part is never matched in the middle.
   	files := "\n/" + strings.ReplaceAll(strings.TrimSpace(string(listing)), "\n", "\n/") + "\n"
   	for _, name := range names {
   		found := false
   		if name.Kind == "path" {
   			found = strings.Contains(files, "/"+name.Name+"\n")
   		} else if found, err = a.factoryTreeHasWord(ctx, mirror, commit, name.Name); err != nil {
   			return contract.FactoryPlanCheck{}, err
   		}
   		out.Checked++
   		if !found {
   			out.Missing = append(out.Missing, contract.FactoryPlanCheckName{Kind: name.Kind, Name: name.Name, Line: name.Line, Section: name.Section})
   		}
   	}
   	return out, nil
   }

   // factoryTreeHasWord reports whether word is anywhere in the commit's code. A
   // document naming it is not proof, so documents are left out.
   func (a *factoryAPI) factoryTreeHasWord(ctx context.Context, mirror, commit, word string) (bool, error) {
   	_, err := a.fleet.git.runCtx(ctx, mirror, Credential{}, "grep", "-q", "-w", "-F", "-e", word, commit, "--", ".", ":(exclude)*.md")
   	if err == nil {
   		return true, nil
   	}
   	var exit *exec.ExitError
   	if errors.As(err, &exit) && exit.ExitCode() == 1 {
   		return false, nil
   	}
   	return false, fmt.Errorf("%w: the target branch could not be searched", ErrFactoryUnavailable)
   }
   ```

3. Add these tests, using `newSourceFixture` and its `commit` onto `main`:
   - `TestPlanCheckFindsMissingNames`: a present path, a present function, a missing path and a missing
     function. Two are missing, with their lines and sections, and `Checked` is 4.
   - `TestPlanCheckAcceptsPartOfAPath`: a file is found by its last two parts, and is missing by the end of its
     name alone.
   - `TestPlanCheckIgnoresDocuments`: a function named only in a `.md` file is missing.
   - `TestPlanCheckFollowsTheBranch`: after another commit adds the function, the next check finds it and names
     the new commit.
   - `TestPlanCheckUsesTheNewestApproval`: an approved plan is checked rather than the draft's.
   - `TestPlanCheckUnknownRepository`: the error is a refusal and nothing panics.

**Verify:** `go test ./web/bridge ./web/bridge/contract/... -run 'PlanCheck|PlanNames|DartContract' -count=1`
passes.

## Task 3: serve it

**Goal:** a person's client and a plan's author can read the check.

**Files:** `web/bridge/factory_http.go`, `web/bridge/mcp_factory_tools.go`,
`web/bridge/factory_plan_check_test.go`.

**Steps:**

1. In `factory_http.go`, after the `/usage` item route, add `GET /api/factory/items/{id}/plan-check`. Follow
   that route's shape: `api.Get(id)`; 404 with `unknown factory item` for `ErrFactoryNotFound`; 404 with
   `the plan check is not available` when `api` is not a `*factoryAPI`; `factoryWriteError(w, err, id, 0)` for
   an error of the check; and 200 with the result. Run it under a context with a 30 second timeout.
2. In `mcp_factory_tools.go`, add this last to `factoryToolStoredItem`:
   `PlanCheck *contract.FactoryPlanCheck` with the tag `json:"planCheck,omitempty"`, and a comment that it is
   absent when the check could not run.
3. Add this method, which never fails the call it reports on:

   ```go
   // factoryToolPlanCheck is the stored draft's plan check, or nil when it could
   // not run: the draft is already written, so a check that fails says nothing.
   func (s *Server) factoryToolPlanCheck(item FactoryItem) *contract.FactoryPlanCheck {
   	api, ok := s.factory.(*factoryAPI)
   	if !ok || item.State != "draft" {
   		return nil
   	}
   	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
   	defer cancel()
   	check, err := api.PlanCheck(ctx, item)
   	if err != nil {
   		slog.Default().Warn("webbridge: factory plan check", "item", item.ID, "err", err)
   		return nil
   	}
   	return &check
   }
   ```

   In `factoryToolCreateDraft`, build the answer in a variable, set its `PlanCheck` from this method, and write
   it. In `factoryToolUpdateDraft`, set `result.PlanCheck` the same way.
4. In the descriptions of `factory_create_draft` and `factory_update_draft`, add the sentence: "The answer's
   planCheck lists files and symbols the plan names that are not on the target branch."
5. Add these tests:
   - `TestPlanCheckRoute`: 200 with the missing names, and 404 for an unknown item.
   - `TestCreateDraftReportsPlanCheck`: the tool's answer has `planCheck`, and a repository whose mirror cannot
     be read still creates the draft and omits it.

**Verify:** `go test ./web/bridge -run 'PlanCheck|FactoryTool|CreateDraft' -count=1` passes.

## Final verification

```bash
gofmt -l web | (! grep .)
go vet ./web/...
go test ./web/bridge/... -count=1
(cd app && flutter analyze)
```

## Integration notes

`web/` is standard library only. If a pinned list of tool descriptions or routes fails, update that list in the
same task: the change is intended.
