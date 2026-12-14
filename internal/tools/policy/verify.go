package policy

import (
	"os"
	"path/filepath"
	"strings"

	"marshal/internal/pathutil"
	"marshal/internal/repo"
)

// The verify grant widens Ask's shell ceiling and nothing else (D1). A shell
// operation is admitted when it is read-only, or when it writes only where the
// checkout cannot see: caches, the temp directory, a scratch root, or a path
// the repository ignores. The file tools are untouched — they are refused by
// evaluateNonShell before any of this is reached.

// verifyShellAdmits reports whether an Ask session holding the verify grant
// may run this command. Every operation must be admissible: one write into the
// workspace refuses the whole command, as the read-only ceiling always has.
func verifyShellAdmits(in Input) (PolicyReason, bool) {
	if in.Shell == nil {
		return PolicyReason{}, true
	}
	for i := range in.Shell.Operations {
		if reason, ok := verifyAdmitsOperation(in, &in.Shell.Operations[i]); !ok {
			return reason, false
		}
	}
	return PolicyReason{}, true
}

// Bounds for reading a repository script. A decision reads the source a command
// runs; it does not read a large file or follow a script that runs a script that
// runs a script.
const (
	maxVerifyScriptDepth = 2
	maxVerifyScriptBytes = 256 << 10
)

// expandVerifyScripts replaces each operation that runs a repository script
// with the operations that script really runs, so every later gate judges the
// work the command does rather than the name it was started by. It is applied
// only to an Ask session holding the verify grant: Act keeps the conservative
// "unknown executable" confirmation it has always had, so nothing here changes
// what Act does.
func expandVerifyScripts(in Input, a *ShellAnalysis, depth int) *ShellAnalysis {
	if a == nil || depth >= maxVerifyScriptDepth {
		return a
	}
	expanded := *a
	expanded.Operations = nil
	for i := range a.Operations {
		op := a.Operations[i]
		if op.Effects&ShellUnknown == 0 {
			expanded.Operations = append(expanded.Operations, op)
			continue
		}
		body, ok := verifyScriptBody(in, &op)
		if !ok {
			// Not a repository script, or not readable: leave the operation
			// exactly as it was, so it is refused as an unanalyzed payload.
			expanded.Operations = append(expanded.Operations, op)
			continue
		}
		expanded.Operations = append(expanded.Operations, expandVerifyScripts(in, body, depth+1).Operations...)
	}
	return &expanded
}

// verifyAdmitsOperation decides one operation. The refusal it returns names the
// effect that refused it — "writes into the workspace", "publishes" — rather
// than saying the mode is wrong: Act would not be the answer for a reviewer
// either (D1, D5).
func verifyAdmitsOperation(in Input, op *ShellOperation) (PolicyReason, bool) {
	refuse := func(message string) (PolicyReason, bool) {
		return PolicyReason{Code: ReasonVerifyRefused, OperationID: op.ID, Message: message}, false
	}

	switch {
	case op.Effects&ShellPublish != 0:
		return refuse("this command publishes")
	case op.Effects&ShellDestructive != 0:
		return refuse("this command deletes or restores files")
	case op.Effects&ShellEnvironment != 0:
		return refuse("this command changes the environment outside the workspace")
	case op.Effects&ShellUnknown != 0:
		// An operation that could not be analyzed is refused. A repository
		// script is not one of these: expandVerifyScripts has already replaced
		// it with what it runs, and one it could not read stayed unknown.
		return refuse("this command cannot be analyzed, so verify does not admit it")
	}

	// A read is what Ask already admits.
	if op.Effects&(ShellWrite|ShellBuildTest) == 0 {
		return PolicyReason{}, true
	}

	// A build or test run writes its own caches and artifacts. Those are
	// outside the checkout by construction, so only the writes it carries on
	// purpose — a redirect, a build output beside the package — are checked.
	if op.Effects&ShellBuildTest != 0 {
		for _, target := range op.WriteTargets {
			if !verifyTargetAdmits(in, target) {
				return refuse("this command writes into the workspace: " + targetName(target))
			}
		}
		for _, path := range buildOutputPaths(op) {
			target := verifyResolveTarget(in, op, path)
			if !verifyTargetAdmits(in, target) {
				return refuse("this command writes into the workspace: " + targetName(target))
			}
		}
		return PolicyReason{}, true
	}

	// Any other write is a write into the workspace unless every target it
	// names resolves outside it, or inside it on an ignored path. A write with
	// no placeable target fails closed: `git commit` rewrites the index
	// without naming a path, and that is a workspace write.
	targets := op.WriteTargets
	if len(targets) == 0 {
		targets = op.Targets
	}
	if len(targets) == 0 {
		return refuse("this command writes into the workspace")
	}
	for _, target := range targets {
		if !verifyTargetAdmits(in, target) {
			return refuse("this command writes into the workspace: " + targetName(target))
		}
	}
	return PolicyReason{}, true
}

// verifyTargetAdmits reports whether one write target is somewhere a check may
// write: a scratch root or the temp directory, or a path inside the workspace
// that the repository ignores.
func verifyTargetAdmits(in Input, target ShellTarget) bool {
	switch target.Scope {
	case ShellScopeScratch:
		return true
	case ShellScopeWorkspace:
		return pathIgnoredByRepo(in.WorkspaceRoot, target.Path)
	}
	return false
}

// verifyResolveTarget classifies a path a check writes beside itself (a build
// output) against the same roots its operands were classified against.
func verifyResolveTarget(in Input, op *ShellOperation, path string) ShellTarget {
	dir := in.Shell.Input.Dir
	if len(op.Directories) > 0 {
		dir = op.Directories[0]
	}
	if !filepath.IsAbs(path) && dir != "" {
		path = filepath.Join(dir, path)
	}
	scope, resolved := classifyShellPath(path, in.Shell.Input)
	return ShellTarget{Path: resolved, Scope: scope, Effect: ShellWrite}
}

// verifyScriptBody reads and analyzes a repository script the command runs. It
// reports false for anything that is not a readable shell script inside the
// checkout, so the caller leaves that operation unknown and refused.
func verifyScriptBody(in Input, op *ShellOperation) (*ShellAnalysis, bool) {
	if in.Shell == nil {
		return nil, false
	}
	path, ok := verifyScriptPath(in, op)
	if !ok {
		return nil, false
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxVerifyScriptBytes {
		return nil, false
	}
	data, err := os.ReadFile(path)
	if err != nil || !looksLikeShellScript(path, data) {
		return nil, false
	}
	// The script runs in the caller's directory, not its own: a shell resolves
	// a relative path against the cwd. The rest of the input is kept so the
	// body's targets are classified against the same roots.
	bodyIn := in.Shell.Input
	bodyIn.Command = string(data)
	body, err := AnalyzeShell(bodyIn)
	if err != nil {
		return nil, false
	}
	return &body, true
}

// verifyScriptPath resolves the file an operation executes, when that file is
// a path inside the workspace rather than a name looked up on PATH.
func verifyScriptPath(in Input, op *ShellOperation) (string, bool) {
	if !op.Executable.Known || in.WorkspaceRoot == "" {
		return "", false
	}
	name := op.Executable.Value
	// A bare name is a PATH lookup — `bash`, `make`, `flutter` — not a file in
	// the checkout, so there is nothing here to read.
	if !strings.ContainsRune(name, filepath.Separator) {
		return "", false
	}
	dir := in.Shell.Input.Dir
	if len(op.Directories) > 0 {
		dir = op.Directories[0]
	}
	path := name
	if !filepath.IsAbs(path) {
		if dir == "" {
			return "", false
		}
		path = filepath.Join(dir, path)
	}
	root, rerr := pathutil.ResolveAbsolute(in.WorkspaceRoot)
	if rerr != nil {
		root = filepath.Clean(in.WorkspaceRoot)
	}
	resolved, err := pathutil.ResolveAbsolute(path)
	if err != nil {
		resolved = filepath.Clean(path)
	}
	if !isWithinRoot(resolved, root) {
		return "", false
	}
	return resolved, true
}

// looksLikeShellScript reports whether a file is shell source: a .sh name, or a
// shebang naming a shell.
func looksLikeShellScript(path string, data []byte) bool {
	if strings.HasSuffix(path, ".sh") {
		return true
	}
	line, _, _ := strings.Cut(string(data), "\n")
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "#!") {
		return false
	}
	for _, shell := range []string{"sh", "bash", "zsh", "dash", "ksh"} {
		if strings.Contains(line, shell) {
			return true
		}
	}
	return false
}

// targetName is the target a refusal names: the resolved path when there is
// one, else the word the caller wrote.
func targetName(target ShellTarget) string {
	if target.Path != "" {
		return target.Path
	}
	if target.Word.Value != "" {
		return target.Word.Value
	}
	return target.Word.Text
}

// buildOutputPaths returns the paths a check writes into the checkout itself,
// which D2 admits only when the repository ignores them. Only the paths the
// analyzer can determine are listed, and an unexpected shape returns nothing:
// this is a tightening for the ordinary case, not a place to guess.
func buildOutputPaths(op *ShellOperation) []string {
	if lastPathSegment(op.Executable.Value) != "go" || firstOperand(op) != "build" {
		return nil
	}
	// `-o <path>` writes wherever it says; anything else about the invocation
	// than the plain single-package form is left alone.
	for _, f := range op.Flags {
		if f.Name == "-o" || f.Name == "--output" {
			return nil
		}
	}
	pkgs := op.Operands[1:]
	if len(pkgs) != 1 || !pkgs[0].Known {
		return nil
	}
	name := lastPathSegment(pkgs[0].Value)
	if strings.ContainsAny(pkgs[0].Value, "*?[") || name == "" || name == "." {
		return nil
	}
	return []string{name}
}

// pathIgnoredByRepo reports whether a resolved path inside the workspace is
// ignored by the repository's own .gitignore rules, reading them the way git
// does: the root file, then each ancestor directory's, deepest last. A write to
// an ignored path cannot change what `git status` reports (D2).
func pathIgnoredByRepo(workspaceRoot, path string) bool {
	if workspaceRoot == "" || path == "" {
		return false
	}
	root, err := pathutil.ResolveAbsolute(workspaceRoot)
	if err != nil {
		root = filepath.Clean(workspaceRoot)
	}
	rel, rerr := filepath.Rel(root, path)
	if rerr != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	relSlash := filepath.ToSlash(rel)
	rootIgnore, _ := repo.LoadGitignore(filepath.Join(root, ".gitignore"))
	stack := repo.NewGitignoreStack(rootIgnore)
	parts := strings.Split(relSlash, "/")
	dir := root
	for i := 0; i < len(parts)-1; i++ {
		dir = filepath.Join(dir, parts[i])
		nested, nerr := repo.LoadGitignore(filepath.Join(dir, ".gitignore"))
		if nerr != nil {
			continue
		}
		stack.Push(strings.Join(parts[:i+1], "/"), nested)
	}
	return stack.Match(relSlash, false)
}
