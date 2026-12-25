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

// verifyContains reports whether a command verify refuses may run contained:
// in.Shell.Input.Contain is set and no operation publishes or changes the
// environment (reviewer sandbox B1, B2).
func verifyContains(in Input) bool {
	if in.Shell == nil || !in.Shell.Input.Contain {
		return false
	}
	for i := range in.Shell.Operations {
		op := &in.Shell.Operations[i]
		if op.Effects&(ShellPublish|ShellEnvironment|ShellPrivilege|ShellCatastrophic) != 0 {
			return false
		}
	}
	return true
}

// PathIgnoredByRepo reports whether a resolved path inside the workspace is
// ignored by the repository's own .gitignore rules. It is the exported form of
// the check a verify decision uses, for the launch path that keeps
// .marshal/ui-shots writable through the throwaway sandbox (B5).
func PathIgnoredByRepo(workspaceRoot, path string) bool {
	return pathIgnoredByRepo(workspaceRoot, path)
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
		inner := expandVerifyScripts(in, body, depth+1).Operations
		if len(op.WriteTargets) > 0 && len(inner) > 0 {
			// The statement's own redirect is part of what running it writes,
			// and the body's operations do not carry it: dropping it here
			// would admit `scripts/ui-shots.sh shell > notes.md` (D1).
			inner[0].WriteTargets = append(inner[0].WriteTargets, op.WriteTargets...)
			inner[0].Effects |= ShellWrite
		}
		expanded.Operations = append(expanded.Operations, inner...)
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

	// A build or test run has three kinds of write to check: the ones it
	// carries on purpose (a redirect), the output path a flag names, and the
	// artifact directories a toolchain rewrites beside its manifest. Every one
	// of them must land where a check may write.
	if op.Effects&ShellBuildTest != 0 {
		for _, target := range op.WriteTargets {
			if !verifyTargetAdmits(in, target) {
				return refuse("this command writes into the workspace: " + targetName(target))
			}
		}
		paths, unknown := buildWritePaths(op)
		if unknown {
			return refuse("this command names an output path that cannot be resolved, so verify does not admit it")
		}
		for _, path := range append(paths, inCheckoutArtifactPaths(in, op)...) {
			if isNullPath(path) {
				// `go build -o /dev/null` discards its output exactly as a
				// redirect to /dev/null does, and the redirect case is
				// already exempt.
				continue
			}
			target := verifyResolveTarget(in, op, path)
			if !verifyTargetAdmits(in, target) {
				return refuse(verifyWriteRefusal(target))
			}
		}
		return PolicyReason{}, true
	}

	// Any other write is a write into the workspace unless every target it
	// writes resolves outside it, or inside it on an ignored path. Both a
	// redirect and a named write operand are writes, so both are checked: a
	// redirect must not launder the operand beside it (`touch notes.md >
	// coverage.out` creates notes.md too). An operand the command only reads
	// is not a write and is not checked: `git diff HEAD~1 > /tmp/patch.diff`
	// writes nothing in the checkout, and naming HEAD~1 as a workspace write
	// would refuse the reviewer idiom D3 asks for. A write with no placeable
	// target fails closed: `git commit` rewrites the index without naming a
	// path.
	targets := make([]ShellTarget, 0, len(op.WriteTargets)+len(op.Targets))
	targets = append(targets, op.WriteTargets...)
	for _, target := range op.Targets {
		if target.Effect&ShellWrite != 0 {
			targets = append(targets, target)
		}
	}
	if len(targets) == 0 {
		return refuse("this command writes into the workspace")
	}
	for _, target := range targets {
		if !verifyTargetAdmits(in, target) {
			return refuse(verifyWriteRefusal(target))
		}
	}
	return PolicyReason{}, true
}

// verifyWriteRefusal is the refusal for a write target that is not somewhere a
// check may write. A target inside the workspace is a workspace write; one
// anywhere else is a write outside the places a check may write, and saying so
// keeps the reason true when the path is simply not a place checks write
// (`-o $HOME/marshal`).
func verifyWriteRefusal(target ShellTarget) string {
	if target.Scope == ShellScopeWorkspace {
		return "this command writes into the workspace: " + targetName(target)
	}
	return "this command writes outside the places a check may write: " + targetName(target)
}

// isNullPath reports whether a path is the null device, whose writes go
// nowhere.
func isNullPath(path string) bool {
	return filepath.Clean(path) == "/dev/null" || filepath.Clean(path) == os.DevNull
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

// buildWritePaths returns the paths a build or test command names for its own
// output. A redirect is recorded elsewhere on the operation, but a flag names a
// file the command rewrites inside the checkout, and D2 admits those only where
// the repository ignores them. An unresolvable value reports unknown rather
// than being skipped, so the caller refuses instead of guessing.
func buildWritePaths(op *ShellOperation) (paths []string, unknown bool) {
	if lastPathSegment(op.Executable.Value) != "go" {
		return nil, false
	}
	switch firstOperand(op) {
	case "build":
		if values, bad := argvFlagValues(op, "o", "output"); len(values) > 0 || bad {
			return values, bad
		}
		// Without an output flag go writes the last package's binary into the
		// operation's directory. Anything but the plain single-package form is
		// left alone rather than guessed at.
		pkgs := op.Operands[1:]
		if len(pkgs) != 1 || !pkgs[0].Known {
			return nil, false
		}
		name := lastPathSegment(pkgs[0].Value)
		if strings.ContainsAny(pkgs[0].Value, "*?[") || name == "" || name == "." {
			return nil, false
		}
		return []string{name}, false
	case "test":
		// Profiles and a cross-compiled binary are files, not caches.
		return argvFlagValues(op, "o", "coverprofile", "cpuprofile", "memprofile", "blockprofile", "mutexprofile", "trace")
	}
	return nil, false
}

// argvFlagValues reads one flag's values from an operation's argv, in both the
// "=value" and the space-separated spelling. A value it cannot read reports
// unknown: a flag that names where a command writes must never be skipped,
// because being in the struct is not the same as being checked.
func argvFlagValues(op *ShellOperation, names ...string) (values []string, unknown bool) {
	wanted := make(map[string]bool, len(names))
	for _, name := range names {
		wanted[name] = true
	}
	for i := 0; i < len(op.Argv); i++ {
		w := op.Argv[i]
		if !w.Known || len(w.Value) < 2 || w.Value[0] != '-' || w.Value == "--" {
			continue
		}
		name, value, hasValue := strings.Cut(strings.TrimLeft(w.Value, "-"), "=")
		if !wanted[name] {
			continue
		}
		if hasValue {
			if value == "" {
				unknown = true
				continue
			}
			values = append(values, value)
			continue
		}
		if i+1 >= len(op.Argv) || !op.Argv[i+1].Known || op.Argv[i+1].Value == "" {
			unknown = true
			continue
		}
		values = append(values, op.Argv[i+1].Value)
		i++
	}
	return values, unknown
}

// inCheckoutArtifactPaths returns the paths a build or test command rewrites
// inside the checkout itself: the artifact directory and reports a toolchain
// keeps beside the manifest it runs for. D2 admits those only when the
// repository ignores them, since a write to an ignored path cannot change what
// `git status` reports. A command whose manifest is not found claims nothing:
// it cannot run for a package, so it cannot write that package's artifacts.
func inCheckoutArtifactPaths(in Input, op *ShellOperation) []string {
	var marker string
	var rel []string
	switch lastPathSegment(op.Executable.Value) {
	case "flutter":
		marker = "pubspec.yaml"
		rel = []string{".dart_tool"}
		switch firstOperand(op) {
		case "build":
			rel = append(rel, "build")
		case "test":
			if hasFlag(op, "--coverage") {
				rel = append(rel, filepath.Join("coverage", "lcov.info"))
			}
		}
	case "cargo":
		marker = "Cargo.toml"
		rel = []string{"target"}
	default:
		return nil
	}
	root := packageRootFor(in, op, marker)
	if root == "" {
		return nil
	}
	paths := make([]string, 0, len(rel))
	for _, name := range rel {
		paths = append(paths, filepath.Join(root, name))
	}
	return paths
}

// packageRootFor returns the directory of the package a command runs for: the
// nearest ancestor of the directory it runs in that holds marker, never above
// the workspace root. An empty result means the command has no package here.
func packageRootFor(in Input, op *ShellOperation, marker string) string {
	if in.Shell == nil || in.WorkspaceRoot == "" {
		return ""
	}
	root, err := pathutil.ResolveAbsolute(in.WorkspaceRoot)
	if err != nil {
		root = filepath.Clean(in.WorkspaceRoot)
	}
	dir := in.Shell.Input.Dir
	if len(op.Directories) > 0 {
		dir = op.Directories[0]
	}
	if dir == "" {
		return ""
	}
	if resolved, rerr := pathutil.ResolveAbsolute(dir); rerr == nil {
		dir = resolved
	}
	for isWithinRoot(dir, root) {
		if _, serr := os.Stat(filepath.Join(dir, marker)); serr == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
	return ""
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
	// Every prefix is read as a directory, the path itself included: a
	// directory-only pattern (`build/`, `.dart_tool/`) ignores the directory
	// and therefore everything a check writes inside it, and a build command
	// creates directories rather than files. A file that shares a name with a
	// directory-only pattern is read as ignored too; the alternative is
	// refusing paths the repository plainly ignores.
	for i := range parts {
		if stack.Match(strings.Join(parts[:i+1], "/"), true) {
			return true
		}
	}
	return stack.Match(relSlash, false)
}
