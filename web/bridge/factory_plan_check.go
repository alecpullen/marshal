package bridge

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"

	"marshal/web/bridge/contract"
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
