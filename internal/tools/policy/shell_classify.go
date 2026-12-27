package policy

import "strings"

// classifyShellOperations assigns effects to every parsed operation.
func classifyShellOperations(ops []ShellOperation) {
	for i := range ops {
		if ops[i].Redirect {
			// A redirect-only operation is a write to its target. It has no
			// executable to classify, and its effects are already final.
			continue
		}
		classifyShellOperation(&ops[i])
	}
}

// markOperandWrites marks the operands an operation writes, so the target list
// tells a write from a read: `go test ./pkg` reads ./pkg and writes only
// caches, while `touch notes.md` writes notes.md. It runs after classification
// because it reads what the classifier proved: an operation whose operands are
// the files it writes is marked, and for every other operation an operand is a
// read — the write, when there is one, is the redirect recorded in
// WriteTargets.
func markOperandWrites(ops []ShellOperation) {
	for i := range ops {
		op := &ops[i]
		if !operandsAreWrites(op) {
			continue
		}
		for t := range op.Targets {
			op.Targets[t].Effect |= ShellWrite
		}
	}
}

// operandsAreWrites reports whether an operation's operands are the files it
// writes. The classifier above has already proved the command writes; this says
// which of its words the write lands on, so a policy that checks write targets
// refuses `touch notes.md > coverage.out` (notes.md is written) without
// refusing `git diff HEAD~1 > /tmp/patch.diff` (HEAD~1 is only read).
func operandsAreWrites(op *ShellOperation) bool {
	if op.Redirect {
		// A redirect-only statement's every operand is a write; resolveTargets
		// has already marked them, and this keeps that judgement here too.
		return true
	}
	switch lastPathSegment(op.Executable.Value) {
	case "tee", "cp", "mv", "touch", "mkdir", "rmdir", "ln", "chmod", "chown", "rm":
		// The whole operand list is where these land. `cp a b` reads a as
		// well, but which operand is which is per-command knowledge; marking
		// both errs toward refusing, as the read-only ceiling always has.
		return true
	case "sed":
		// `sed -n` is the bounded print query the classifier calls a read;
		// every other form writes what it is given.
		return !hasFlag(op, "-n")
	}
	return false
}

// classifyShellOperation assigns the effect set for one operation. Unknown
// executables and unsupported syntax stay unknown rather than being guessed
// read-only.
func classifyShellOperation(op *ShellOperation) {
	if !op.Executable.Known {
		op.Effects |= ShellUnknown
		return
	}
	base := lastPathSegment(op.Executable.Value)
	if pythonRunsPip(op) {
		switch pipSubcommand(op) {
		case "install", "cache":
			// `python -m pip` is judged as pip itself, so an install through a
			// Python module gets the same effect as the pip program. Other
			// subcommands stay whatever a python invocation is.
			base = "pip"
		}
	}
	switch base {
	case "pwd", "cd", "true", "false", "echo", "printf", "cat", "head", "tail",
		"wc", "stat", "readlink", "realpath", "ls", "du", "date", "uname",
		"diff", "cmp", "cut", "tr", "basename", "dirname", "test", "[",
		// Shell builtins that change nothing on disk: they set or read the
		// shell's own variables, exit status or control flow. A script's
		// `set -euo pipefail` is not a filesystem effect.
		"set", "unset", "export", "shift", "exit", "return", ":", "let",
		"declare", "local", "readonly", "typeset", "wait", "sleep":
		op.Effects |= ShellRead
	case "sort":
		classifySort(op)
	case "uniq":
		classifyUniq(op)
	case "file":
		classifyFile(op)
	case "tree":
		classifyTree(op)
	case "gofmt":
		classifyGofmt(op)
	case "dart":
		classifyDart(op)
	case "command":
		if hasFlag(op, "-v") || hasFlag(op, "-V") {
			op.Effects |= ShellRead
		} else {
			op.Effects |= ShellUnknown
		}
	case "grep":
		op.Effects |= ShellRead
	case "rg":
		// --pre executes a helper per file; it is not a proven read.
		if hasFlag(op, "--pre") {
			op.Effects |= ShellUnknown
		} else {
			op.Effects |= ShellRead
		}
	case "find":
		op.Effects |= ShellRead
	case "sed":
		// Only a bounded numeric print query is a read.
		if hasFlag(op, "-n") {
			op.Effects |= ShellRead
		} else {
			op.Effects |= ShellWrite
		}
	case "git":
		classifyGit(op)
	case "tee", "cp", "mv", "touch", "mkdir", "rmdir", "ln", "chmod", "chown":
		op.Effects |= ShellWrite
	case "rm":
		// A single-file removal is an ordinary workspace write; a recursive
		// one is additionally destructive (classifyDestructive). It is never
		// effect-free: an unclassified removal would clear the Ask ceiling and
		// fall through to Allow.
		op.Effects |= ShellWrite
	case "diskutil":
		// A disk erase is catastrophic (classifyDestructive); every other
		// diskutil subcommand mutates state outside the workspace.
		op.Effects |= ShellEnvironment
	case "truncate", "shred", "dd", "mkfs", "mke2fs", "newfs",
		"shutdown", "reboot", "halt", "poweroff",
		"sudo", "sudoedit", "doas", "pkexec", "su", "run0":
		// Effects are assigned by classifyDestructive.
	case "go":
		classifyGo(op)
	case "flutter":
		classifyFlutter(op)
	case "cargo":
		classifyCargo(op)
	case "make":
		op.Effects |= ShellWrite
	case "npm", "pnpm", "yarn":
		classifyNode(op)
	case "pip", "pip3":
		classifyPip(op)
	case "brew":
		classifyBrew(op)
	case "apt", "apt-get", "dnf", "yum":
		classifySystemPackage(op)
	case "awk", "source", ".", "sh", "bash", "zsh", "dash", "ksh", "eval":
		op.Effects |= ShellUnknown
	default:
		op.Effects |= ShellUnknown
	}
	classifyDestructive(op)
	// A write the command makes because of how it was invoked is a workspace
	// write, whatever else it is: no build/test artifact excuse covers it
	// (D2). This is what keeps `go test -update`, `go generate` and an
	// UPDATE_* assignment out of an Ask session's reach.
	if op.SideEffectWrite {
		op.Effects |= ShellWrite
		op.Effects &^= ShellBuildTest
		op.Reasons = append(op.Reasons, PolicyReason{
			Code:        ReasonSideEffectWrite,
			OperationID: op.ID,
			Message:     "rewrites files as a side effect",
		})
	}
}

func classifyGit(op *ShellOperation) {
	switch gitSubcommand(op) {
	case "diff", "log", "show", "diff-tree":
		classifyGitDiffFamily(op)
	case "grep":
		classifyGitGrep(op)
	case "status", "rev-parse",
		"ls-files", "ls-tree", "describe", "blame", "cat-file",
		"merge-base", "rev-list", "shortlog",
		"for-each-ref", "check-ignore", "show-ref", "name-rev",
		"cherry", "patch-id":
		op.Effects |= ShellRead
	case "branch":
		classifyGitBranch(op)
	case "remote":
		classifyGitRemote(op)
	case "config":
		classifyGitConfig(op)
	case "commit", "add", "rm", "mv", "checkout", "switch", "merge", "rebase",
		"reset", "clean", "restore", "stash", "tag", "push", "pull", "fetch",
		"clone", "init", "worktree":
		op.Effects |= ShellWrite
	default:
		op.Effects |= ShellUnknown
	}
}

// classifyGitBranch classifies `git branch` by mode: listing and inspection
// flags with no branch-creation operands are read-only; branch creation,
// deletion, renaming, copying, forcing, or upstream changes are writes (and
// deletions also carry ShellDestructive from classifyGitDestructive).
func classifyGitBranch(op *ShellOperation) {
	start := gitSubcommandArgStart(op, "branch")
	if start < 0 {
		op.Effects |= ShellUnknown
		return
	}
	args := op.Argv[start:]
	var listMode, readFlag, mutationFlag, unfamiliarFlag bool
	var operands int
	afterDoubleDash := false

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !arg.Known {
			unfamiliarFlag = true
			continue
		}
		v := arg.Value
		if !afterDoubleDash && v == "--" {
			afterDoubleDash = true
			continue
		}
		if !afterDoubleDash && strings.HasPrefix(v, "-") && v != "-" {
			name, _, hasEq := strings.Cut(v, "=")
			switch {
			case gitBranchMutationFlag(name):
				mutationFlag = true
			case name == "--list":
				listMode = true
				readFlag = true
			case gitBranchReadFlag(name):
				readFlag = true
				if gitBranchListFilterFlag(name) {
					listMode = true
				}
				if !hasEq && gitBranchFlagTakesValue(name) && i+1 < len(args) {
					if !strings.HasPrefix(args[i+1].Value, "-") {
						i++
					}
				}
			case !strings.HasPrefix(name, "--"):
				if !classifyGitBranchShortFlags(name[1:], &readFlag, &mutationFlag) {
					unfamiliarFlag = true
				}
			default:
				unfamiliarFlag = true
			}
			continue
		}
		operands++
	}

	switch {
	case mutationFlag:
		op.Effects |= ShellWrite
	case unfamiliarFlag:
		op.Effects |= ShellUnknown
	case operands > 0 && !listMode:
		// `git branch <name> [<start-point>]` creates a branch.
		op.Effects |= ShellWrite
	case readFlag || operands == 0:
		op.Effects |= ShellRead
	default:
		op.Effects |= ShellUnknown
	}
}

func gitBranchMutationFlag(name string) bool {
	switch name {
	case "-d", "-D", "--delete",
		"-m", "-M", "--move",
		"-c", "-C", "--copy",
		"-f", "--force",
		"-u", "--set-upstream-to", "--unset-upstream", "--set-upstream",
		"--edit-description", "--create-reflog",
		"-t", "--track", "--no-track":
		return true
	}
	return false
}

func gitBranchReadFlag(name string) bool {
	switch name {
	case "--all", "--remotes", "--verbose", "--show-current",
		"--abbrev", "--no-abbrev", "--color", "--no-color",
		"--column", "--no-column", "--ignore-case", "--no-ignore-case",
		"--omit-empty", "--quiet", "--sort", "--format",
		"--contains", "--no-contains", "--merged", "--no-merged", "--points-at":
		return true
	}
	return false
}

func gitBranchListFilterFlag(name string) bool {
	switch name {
	case "--contains", "--no-contains", "--merged", "--no-merged", "--points-at":
		return true
	}
	return false
}

func gitBranchFlagTakesValue(name string) bool {
	switch name {
	case "--contains", "--no-contains", "--merged", "--no-merged",
		"--points-at", "--sort", "--format", "--color", "--column", "--abbrev":
		return true
	}
	return false
}

func classifyGitBranchShortFlags(flags string, readFlag, mutationFlag *bool) bool {
	for i := 0; i < len(flags); i++ {
		switch flags[i] {
		case 'd', 'D', 'm', 'M', 'c', 'C', 'f', 'u', 't':
			*mutationFlag = true
		case 'a', 'r', 'v', 'l', 'i', 'q':
			*readFlag = true
		default:
			return false
		}
	}
	return len(flags) > 0
}

// classifyGitRemote classifies `git remote` by subcommand: bare listing,
// `get-url`, and `show` with known read flags are read-only; mutating
// subcommands are writes; unfamiliar subcommands or flags stay unknown.
func classifyGitRemote(op *ShellOperation) {
	start := gitSubcommandArgStart(op, "remote")
	if start < 0 {
		op.Effects |= ShellUnknown
		return
	}
	args := op.Argv[start:]
	var unfamiliarLeadingFlag bool
	subcmd := ""
	subcmdIdx := -1
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !arg.Known {
			op.Effects |= ShellUnknown
			return
		}
		v := arg.Value
		if strings.HasPrefix(v, "-") && v != "-" {
			if v != "-v" && v != "--verbose" {
				unfamiliarLeadingFlag = true
			}
			continue
		}
		subcmd = v
		subcmdIdx = i
		break
	}

	switch subcmd {
	case "":
		if unfamiliarLeadingFlag {
			op.Effects |= ShellUnknown
			return
		}
		op.Effects |= ShellRead
	case "get-url":
		if unfamiliarLeadingFlag || !gitRemoteFlagsAllowed(args[subcmdIdx+1:], "--push", "--all") {
			op.Effects |= ShellUnknown
			return
		}
		op.Effects |= ShellRead
	case "show":
		if unfamiliarLeadingFlag || !gitRemoteFlagsAllowed(args[subcmdIdx+1:], "-n") {
			op.Effects |= ShellUnknown
			return
		}
		op.Effects |= ShellRead
	case "add", "remove", "rm", "rename", "set-url", "set-head", "set-branches", "prune", "update":
		op.Effects |= ShellWrite
	default:
		op.Effects |= ShellUnknown
	}
}

func gitRemoteFlagsAllowed(args []ShellWord, allowed ...string) bool {
	for _, arg := range args {
		if !arg.Known {
			return false
		}
		v := arg.Value
		if v == "--" {
			break
		}
		if !strings.HasPrefix(v, "-") || v == "-" {
			continue
		}
		ok := false
		for _, flag := range allowed {
			if v == flag {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

// classifyGitConfig classifies a `git config` invocation by mode (AUD-04). It
// is read only when it is provably a read: local setters mutate .git/config,
// global and system setters mutate state outside the workspace, and an
// unfamiliar form is unknown rather than read.
func classifyGitConfig(op *ShellOperation) {
	start := gitSubcommandArgStart(op, "config")
	if start < 0 {
		op.Effects |= ShellUnknown
		return
	}
	flags, operands := splitFlags(op.Argv[start:])
	scoped := false
	var readFlag, mutationFlag, unfamiliarFlag bool
	for _, f := range flags {
		if f.Name == "--global" || f.Name == "--system" {
			scoped = true
		}
		switch {
		case gitConfigReadFlag(f.Name):
			readFlag = true
		case gitConfigMutationFlag(f.Name):
			mutationFlag = true
		case !gitConfigModifierFlag(f.Name):
			unfamiliarFlag = true
		}
	}

	effects := ShellRead
	switch {
	case readFlag:
		// A read flag wins: git rejects it alongside a mutation, and an
		// unknown flag fails the invocation before anything is written.
	case mutationFlag:
		effects = gitConfigMutationEffects(scoped)
	case unfamiliarFlag:
		effects = ShellUnknown
	case len(operands) >= 2:
		// The bare setter form: `git config <key> <value>`.
		effects = gitConfigMutationEffects(scoped)
	}
	if scoped {
		// No --global/--system form is ever weaker than it was before: the
		// environment bit is kept on reads, mutations and unfamiliar forms.
		effects |= ShellEnvironment
	}
	op.Effects |= effects
}

// gitConfigMutationEffects is the effect of a `git config` form that writes.
func gitConfigMutationEffects(scoped bool) ShellEffect {
	if scoped {
		return ShellEnvironment
	}
	return ShellWrite
}

// gitConfigReadFlag reports whether name is a read-only git config flag.
func gitConfigReadFlag(name string) bool {
	switch name {
	case "--get", "--get-all", "--get-regexp", "--get-urlmatch", "--get-color",
		"--get-colorbool", "--list", "-l":
		return true
	}
	return false
}

// gitConfigMutationFlag reports whether name is a writing git config flag.
func gitConfigMutationFlag(name string) bool {
	switch name {
	case "--unset", "--unset-all", "--add", "--replace-all",
		"--rename-section", "--remove-section", "--edit":
		return true
	}
	return false
}

// gitConfigModifierFlag reports whether name is a git config flag that only
// selects a scope, a type, an output shape or includes. Any other flag makes
// the invocation unfamiliar.
func gitConfigModifierFlag(name string) bool {
	switch name {
	case "--global", "--system", "--local", "--file", "--worktree", "--type",
		"--bool", "--int", "--path", "--bool-or-int", "--expiry-date",
		"--show-origin", "--show-scope", "--name-only", "--null", "-z",
		"--fixed-value", "--includes", "--no-includes", "--default":
		return true
	}
	return false
}

// gitSubcommandArgStart returns the index just past subcmd in op.Argv, or -1
// when the operation is not a `git <subcmd>` invocation.
func gitSubcommandArgStart(op *ShellOperation, subcmd string) int {
	got, next := gitSubcommandPos(op)
	if got != subcmd {
		return -1
	}
	return next
}

// classifyGitDiffFamily classifies the subcommands that take git's diff
// options. They only read, except that `--output=<file>` (or `--output
// <file>`) writes their output to any path, so that form is a write. An
// argument the analyzer cannot resolve might expand to that option, so it
// leaves the command unknown rather than proven read-only.
func classifyGitDiffFamily(op *ShellOperation) {
	if gitArgsUnresolved(op) {
		op.Effects |= ShellUnknown
		return
	}
	if hasLongFlagOrAbbrev(op, "--output") {
		op.Effects |= ShellWrite
		return
	}
	op.Effects |= ShellRead
}

// classifyGitGrep classifies `git grep`. It only reads, except that
// `-O`/`--open-files-in-pager` runs a program on the matching files, which is
// not a read the analyzer can prove, so that form is unknown, as is an
// argument the analyzer cannot resolve.
func classifyGitGrep(op *ShellOperation) {
	if gitArgsUnresolved(op) {
		op.Effects |= ShellUnknown
		return
	}
	if hasLongFlagOrAbbrev(op, "--open-files-in-pager") || hasShortFlag(op, 'O') {
		op.Effects |= ShellUnknown
		return
	}
	op.Effects |= ShellRead
}

// hasLongFlagOrAbbrev reports whether op carries the long option full, or any
// abbreviation of it: git accepts an unambiguous prefix of a long option
// (`--open` for `--open-files-in-pager`), so an exact match alone would let
// the short spelling through. A prefix git would reject as ambiguous is still
// counted, which only errs toward refusing.
func hasLongFlagOrAbbrev(op *ShellOperation, full string) bool {
	for _, f := range op.Flags {
		if len(f.Name) > 2 && strings.HasPrefix(f.Name, "--") && strings.HasPrefix(full, f.Name) {
			return true
		}
	}
	return false
}

// gitArgsUnresolved reports whether any word after git's subcommand is one the
// analyzer could not resolve, such as an unquoted variable.
func gitArgsUnresolved(op *ShellOperation) bool {
	_, next := gitSubcommandPos(op)
	if next < 0 {
		return true
	}
	for _, w := range op.Argv[next:] {
		if !w.Known {
			return true
		}
	}
	return false
}

// classifySort marks `sort` read-only unless it writes an output file (-o /
// --output) or invokes a helper (--compress-program).
func classifySort(op *ShellOperation) {
	if hasFlag(op, "-o") || hasLongFlagOrAbbrev(op, "--output") || hasShortFlag(op, 'o') {
		op.Effects |= ShellWrite
		return
	}
	if hasLongFlagOrAbbrev(op, "--compress-program") {
		op.Effects |= ShellUnknown
		return
	}
	op.Effects |= ShellRead
}

// classifyUniq marks `uniq` read-only when given at most one input operand; a
// second positional operand is an output file path.
func classifyUniq(op *ShellOperation) {
	afterDoubleDash := false
	operands := 0
	unknownOperand := false
	args := op.Argv[1:]
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !arg.Known {
			unknownOperand = true
			operands++
			continue
		}
		v := arg.Value
		if !afterDoubleDash && v == "--" {
			afterDoubleDash = true
			continue
		}
		if !afterDoubleDash && strings.HasPrefix(v, "-") && v != "-" {
			switch v {
			case "-f", "-s", "-w", "--skip-fields", "--skip-chars", "--check-chars":
				if i+1 < len(args) {
					i++
				}
			}
			continue
		}
		operands++
	}
	if operands >= 2 {
		op.Effects |= ShellWrite
		return
	}
	if unknownOperand {
		op.Effects |= ShellUnknown
		return
	}
	op.Effects |= ShellRead
}

// classifyFile marks `file` read-only unless -C / --compile is passed (which
// compiles a magic.mgc file on disk).
func classifyFile(op *ShellOperation) {
	if hasFlag(op, "-C") || hasLongFlagOrAbbrev(op, "--compile") || hasShortFlag(op, 'C') {
		op.Effects |= ShellWrite
		return
	}
	op.Effects |= ShellRead
}

// classifyTree marks `tree` read-only unless -o writes output to a file.
func classifyTree(op *ShellOperation) {
	if hasFlag(op, "-o") || hasShortFlag(op, 'o') {
		op.Effects |= ShellWrite
		return
	}
	op.Effects |= ShellRead
}

// classifyGofmt marks `gofmt` read-only only when -w/--write and -cpuprofile
// are absent. Combined short flags such as -sw or -lw are treated as writes.
func classifyGofmt(op *ShellOperation) {
	if hasFlag(op, "-w") || hasFlag(op, "--write") || hasShortFlag(op, 'w') ||
		hasFlag(op, "-cpuprofile") || hasFlag(op, "--cpuprofile") {
		op.Effects |= ShellWrite
		return
	}
	op.Effects |= ShellRead
}

// classifyDart marks `dart format` read-only only when --output=none / -o none
// is passed without write flags; other `dart format` invocations write files,
// and all other `dart` subcommands remain unknown.
func classifyDart(op *ShellOperation) {
	if firstOperand(op) != "format" {
		op.Effects |= ShellUnknown
		return
	}
	formatIdx := -1
	for i := 1; i < len(op.Argv); i++ {
		if !op.Argv[i].Known {
			op.Effects |= ShellUnknown
			return
		}
		if strings.HasPrefix(op.Argv[i].Value, "-") {
			continue
		}
		if op.Argv[i].Value == "format" {
			formatIdx = i
			break
		}
		op.Effects |= ShellUnknown
		return
	}
	if formatIdx < 0 {
		op.Effects |= ShellUnknown
		return
	}
	var outputNone, hasWriteFlag bool
	args := op.Argv[formatIdx+1:]
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !arg.Known {
			hasWriteFlag = true
			continue
		}
		v := arg.Value
		switch {
		case v == "--output=none" || v == "-o=none" || v == "-onone":
			outputNone = true
		case v == "--output" || v == "-o":
			if i+1 < len(args) && args[i+1].Known && args[i+1].Value == "none" {
				outputNone = true
			} else {
				hasWriteFlag = true
			}
			i++
		case strings.HasPrefix(v, "--output=") || strings.HasPrefix(v, "-o=") ||
			(strings.HasPrefix(v, "-o") && len(v) > 2):
			hasWriteFlag = true
		case v == "--fix" || v == "-w" || v == "--write":
			hasWriteFlag = true
		}
	}
	if outputNone && !hasWriteFlag {
		op.Effects |= ShellRead
		return
	}
	op.Effects |= ShellWrite
}

func classifyGo(op *ShellOperation) {
	switch firstOperand(op) {
	case "test", "build", "vet":
		// A build or test run writes caches and its own artifacts, not the
		// sources it reads.
		op.Effects |= ShellWrite | ShellBuildTest
		op.Reasons = append(op.Reasons, PolicyReason{Code: ReasonBuildTest, OperationID: op.ID, Message: "build or test run"})
		// A test run asked to rewrite its fixtures is changing the workspace,
		// not checking it (D2).
		if hasUpdateFlag(op) {
			op.SideEffectWrite = true
		}
	case "run":
		// go run compiles and then runs the program, whose writes are not a
		// check's caches.
		op.Effects |= ShellWrite
	case "generate":
		// go generate runs the directives in the sources; its whole point is
		// to rewrite the checkout (D2).
		op.Effects |= ShellWrite
		op.SideEffectWrite = true
	case "get", "mod", "download":
		op.Effects |= ShellWrite
	case "install":
		// go install writes a binary into GOBIN, outside the workspace.
		op.Effects |= ShellEnvironment
	case "clean":
		// go clean -cache/-modcache destroys the shared build cache; a
		// plain go clean only removes workspace artifacts.
		if hasFlag(op, "-cache") || hasFlag(op, "-modcache") {
			op.Effects |= ShellEnvironment
		} else {
			op.Effects |= ShellWrite
		}
	default:
		op.Effects |= ShellUnknown
	}
}

// classifyFlutter treats a test, analyze or build run as the check it is: its
// writes are the tool's own caches and artifacts, exactly as `go test`'s are.
// Every other subcommand is a workspace write (pub get rewrites the lock file)
// or unknown.
func classifyFlutter(op *ShellOperation) {
	switch firstOperand(op) {
	case "test", "analyze", "build":
		op.Effects |= ShellWrite | ShellBuildTest
		op.Reasons = append(op.Reasons, PolicyReason{Code: ReasonBuildTest, OperationID: op.ID, Message: "build or test run"})
		if hasUpdateFlag(op) {
			op.SideEffectWrite = true
		}
	case "pub", "packages", "clean", "create", "upgrade", "downgrade", "get":
		op.Effects |= ShellWrite
	default:
		op.Effects |= ShellUnknown
	}
}

// hasUpdateFlag reports whether an operation is asked to rewrite the files it
// checks: a test run flagged to update its fixtures.
func hasUpdateFlag(op *ShellOperation) bool {
	for _, f := range op.Flags {
		switch f.Name {
		case "-update", "--update", "--update-goldens":
			return true
		}
	}
	return false
}

func classifyCargo(op *ShellOperation) {
	switch firstOperand(op) {
	case "check", "test", "build":
		op.Effects |= ShellWrite | ShellBuildTest
		op.Reasons = append(op.Reasons, PolicyReason{Code: ReasonBuildTest, OperationID: op.ID, Message: "build or test run"})
	case "run":
		op.Effects |= ShellWrite
	default:
		op.Effects |= ShellUnknown
	}
}

func classifyNode(op *ShellOperation) {
	switch firstOperand(op) {
	case "run", "test", "build":
		op.Effects |= ShellWrite
	case "install", "i", "ci":
		if hasFlag(op, "-g") || hasFlag(op, "--global") {
			op.Effects |= ShellEnvironment
		} else {
			op.Effects |= ShellWrite
		}
	case "cache":
		// npm/yarn cache clean destroys the shared package cache.
		if hasOperand(op, "clean") {
			op.Effects |= ShellEnvironment
		} else {
			op.Effects |= ShellUnknown
		}
	case "add":
		// yarn add installs packages and runs lifecycle scripts.
		op.Effects |= ShellEnvironment
	default:
		op.Effects |= ShellUnknown
	}
}

// pythonRunsPip reports whether op runs pip as a Python module: an executable
// whose last path segment starts with "python", followed directly by "-m" and
// "pip". Any other form, including one with interpreter flags first, is false.
func pythonRunsPip(op *ShellOperation) bool {
	if !strings.HasPrefix(lastPathSegment(op.Executable.Value), "python") {
		return false
	}
	if len(op.Argv) < 3 {
		return false
	}
	if !op.Argv[1].Known || op.Argv[1].Value != "-m" {
		return false
	}
	return op.Argv[2].Known && op.Argv[2].Value == "pip"
}

// pipSubcommand is the subcommand of a pip operation, run directly or through
// Python: the first operand, or for `python -m pip` the first word after "pip"
// that does not start with "-". It is "" when there is none.
func pipSubcommand(op *ShellOperation) string {
	if pythonRunsPip(op) {
		for _, w := range op.Argv[3:] {
			if strings.HasPrefix(w.Value, "-") {
				continue
			}
			return w.Value
		}
		return ""
	}
	return firstOperand(op)
}

func classifyPip(op *ShellOperation) {
	switch pipSubcommand(op) {
	case "install":
		// --target installs into a project-local directory; --user installs
		// into the user site-packages, outside the workspace.
		if hasFlag(op, "--target") {
			op.Effects |= ShellWrite
			return
		}
		op.Effects |= ShellEnvironment
	case "cache":
		if hasOperand(op, "purge") || hasOperand(op, "remove") {
			op.Effects |= ShellEnvironment
		} else {
			op.Effects |= ShellUnknown
		}
	default:
		op.Effects |= ShellUnknown
	}
}

// classifyBrew treats install/uninstall/cleanup as environment mutations:
// they run package scripts and write outside the workspace.
func classifyBrew(op *ShellOperation) {
	if hasOperand(op, "install") || hasOperand(op, "uninstall") || hasOperand(op, "cleanup") {
		op.Effects |= ShellEnvironment
		return
	}
	op.Effects |= ShellUnknown
}

// classifySystemPackage treats machine package-manager mutations as
// environment changes.
func classifySystemPackage(op *ShellOperation) {
	if hasOperand(op, "install") || hasOperand(op, "remove") || hasOperand(op, "purge") {
		op.Effects |= ShellEnvironment
		return
	}
	op.Effects |= ShellUnknown
}

func hasFlag(op *ShellOperation, name string) bool {
	for _, f := range op.Flags {
		if f.Name == name {
			return true
		}
	}
	return false
}

// hasOperand reports whether any operand equals name.
func hasOperand(op *ShellOperation, name string) bool {
	for _, o := range op.Operands {
		if o.Value == name {
			return true
		}
	}
	return false
}

func firstOperand(op *ShellOperation) string {
	if len(op.Operands) == 0 {
		return ""
	}
	return op.Operands[0].Value
}

// gitSubcommand returns the actual git subcommand.
func gitSubcommand(op *ShellOperation) string {
	subcmd, _ := gitSubcommandPos(op)
	return subcmd
}

// gitSubcommandPos returns the git subcommand and the index of its first
// following argument, skipping global flags and their values (-C, -c,
// --config, --git-dir, --work-tree, --exec-path, --namespace).
func gitSubcommandPos(op *ShellOperation) (string, int) {
	argv := op.Argv
	for i := 1; i < len(argv); i++ {
		if !argv[i].Known {
			return "", -1
		}
		v := argv[i].Value
		if v == "-C" || v == "-c" || v == "--config" || v == "--git-dir" ||
			v == "--work-tree" || v == "--exec-path" || v == "--namespace" {
			i++
			continue
		}
		if strings.HasPrefix(v, "-") {
			continue
		}
		return v, i + 1
	}
	return "", -1
}

// hasShortFlag reports whether a combined short flag (such as -fdx) contains
// the given single-character flag.
func hasShortFlag(op *ShellOperation, name byte) bool {
	for _, f := range op.Flags {
		n := f.Name
		if len(n) >= 2 && n[0] == '-' && n[1] != '-' && strings.ContainsRune(n[1:], rune(name)) {
			return true
		}
	}
	return false
}
