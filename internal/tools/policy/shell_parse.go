package policy

import (
	"fmt"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// maxShellDepth bounds nested-executable recursion. Exhaustion records an
// unknown effect rather than silently dropping the payload.
const maxShellDepth = 8

// AnalyzeShell parses one command into executable operations. Quoted data is
// never an operation; executable substitutions, wrappers, xargs and find
// payloads are.
func AnalyzeShell(in ShellInput) (ShellAnalysis, error) {
	if err := checkCommandControls(in.Command); err != nil {
		return ShellAnalysis{}, err
	}
	f, err := syntax.NewParser().Parse(strings.NewReader(in.Command), "")
	if err != nil {
		return ShellAnalysis{}, fmt.Errorf("parse shell command: %w", err)
	}
	a := &shellAnalyzer{in: in, env: in.Env}
	a.cwd = in.Dir
	if a.cwd == "" {
		a.cwd = in.WorkspaceRoot
	}
	a.walkFile(f)
	a.resolveShellScopes()
	classifyShellOperations(a.ops)
	a.settleLocalInstalls()
	markOperandWrites(a.ops)
	return ShellAnalysis{Input: in, Operations: a.ops, NoStatements: len(f.Stmts) == 0}, nil
}

type shellAnalyzer struct {
	in ShellInput
	// env is what the captured environment still says: in.Env without the
	// variables the command itself may change.
	env    map[string]string
	cwd    string
	ops    []ShellOperation
	nextID int
}

func (a *shellAnalyzer) walkFile(f *syntax.File) {
	a.forgetChangedVariables(f)
	for _, stmt := range f.Stmts {
		a.walkStmt(stmt, 0)
	}
}

// walkScript analyzes a wrapper's payload as shell syntax. Every statement the
// wrapped shell runs becomes its own operation, so a read-only first statement
// cannot hide what follows it.
func (a *shellAnalyzer) walkScript(w ShellWord, depth int) {
	if !w.Known {
		a.addOperation([]ShellWord{w}, depth)
		return
	}
	f, err := syntax.NewParser().Parse(strings.NewReader(w.Value), "")
	if err != nil || len(f.Stmts) == 0 {
		// An unparseable or empty payload stays visible as one unknown
		// operation: it must never be dropped from the analysis.
		a.addOperation([]ShellWord{w}, depth)
		return
	}
	// The wrapped shell is a child process: its cd must not leak into the
	// parent's statements, but it does apply to the payload's own remainder.
	saved := a.cwd
	a.forgetChangedVariables(f)
	a.walkStmts(f.Stmts, depth)
	a.cwd = saved
}

func (a *shellAnalyzer) walkStmt(stmt *syntax.Stmt, depth int) {
	if stmt == nil {
		return
	}
	if depth > maxShellDepth {
		a.addUnknown(depth)
		return
	}
	a.walkRedirects(stmt.Redirs, depth)
	before := len(a.ops)
	a.walkCommand(stmt.Cmd, depth)
	if !a.hasWriteRedirect(stmt.Redirs) {
		return
	}
	if len(a.ops) > before {
		a.recordRedirectWrites(stmt.Redirs)
		a.ops[len(a.ops)-1].Effects |= ShellWrite
		return
	}
	// The statement is only a redirect. It writes its target, so it must not
	// analyze to nothing.
	a.addRedirectWrites(stmt.Redirs)
}

// recordRedirectWrites attaches a statement's write-redirect targets to the
// operation it writes from. Without it a command's own redirect would be
// invisible to the write-target check: `go test ./... > out.txt` writes out.txt
// even though the only operand is the package it reads.
func (a *shellAnalyzer) recordRedirectWrites(redirs []*syntax.Redirect) {
	if len(a.ops) == 0 {
		return
	}
	op := &a.ops[len(a.ops)-1]
	for _, r := range redirs {
		if r == nil || r.Word == nil || !isWriteRedirect(r) || a.isNullRedirectTarget(r.Word) {
			continue
		}
		op.WriteTargets = append(op.WriteTargets, ShellTarget{Word: a.decodeWord(r.Word), Effect: ShellWrite})
	}
}

// addRedirectWrites records a write operation for each write redirect of a
// statement that runs no command of its own.
func (a *shellAnalyzer) addRedirectWrites(redirs []*syntax.Redirect) {
	for _, r := range redirs {
		if r == nil || r.Word == nil || !isWriteRedirect(r) || a.isNullRedirectTarget(r.Word) {
			continue
		}
		target := a.decodeWord(r.Word)
		op := ShellOperation{
			ID: a.nextID,
			// The redirect operator stands in for an executable so rule
			// matching and floor prefixes see a non-empty argv0.
			Executable:  ShellWord{Text: ">", Value: ">", Known: true, SingleField: true},
			Argv:        []ShellWord{{Text: ">", Value: ">", Known: true, SingleField: true}, target},
			Operands:    []ShellWord{target},
			Directories: []string{a.cwd},
			Effects:     ShellWrite,
			Redirect:    true,
		}
		a.nextID++
		a.ops = append(a.ops, op)
	}
}

// isWriteRedirect reports whether one redirect writes a file.
func isWriteRedirect(r *syntax.Redirect) bool {
	if r == nil {
		return false
	}
	switch r.Op {
	case syntax.RdrOut, syntax.AppOut, syntax.RdrClob, syntax.RdrInOut, syntax.RdrAll, syntax.AppAll:
		return true
	case syntax.DplOut:
		// `2>&1` or `2>&-` duplicates/closes a descriptor; `>&file` writes a file.
		return !isFDWord(r.Word)
	}
	return false
}

// hasWriteRedirect reports whether a statement redirects output to a file
// other than /dev/null.
func (a *shellAnalyzer) hasWriteRedirect(redirs []*syntax.Redirect) bool {
	for _, r := range redirs {
		if isWriteRedirect(r) && !a.isNullRedirectTarget(r.Word) {
			return true
		}
	}
	return false
}

// isNullRedirectTarget reports whether a redirect target resolves strictly to
// /dev/null, which discards output without modifying the filesystem.
func (a *shellAnalyzer) isNullRedirectTarget(w *syntax.Word) bool {
	if w == nil {
		return false
	}
	target := a.decodeWord(w)
	return target.Known && target.Value == "/dev/null"
}

func (a *shellAnalyzer) walkRedirects(redirs []*syntax.Redirect, depth int) {
	for _, r := range redirs {
		if r == nil {
			continue
		}
		if r.Hdoc != nil {
			a.walkWordExecutables(r.Hdoc, depth)
		}
		if r.Word != nil {
			a.walkWordExecutables(r.Word, depth)
		}
	}
}

func (a *shellAnalyzer) walkCommand(cmd syntax.Command, depth int) {
	if cmd == nil {
		// A statement with no command is a redirect-only statement, handled
		// by walkStmt.
		return
	}
	switch c := cmd.(type) {
	case *syntax.CallExpr:
		a.addCall(c, depth)
	case *syntax.BinaryCmd:
		saved := a.cwd
		a.walkStmt(c.X, depth)
		afterX := a.cwd
		if c.Op == syntax.OrStmt {
			// The right side runs only when the left failed, so it starts
			// from the cwd the left started from.
			a.cwd = saved
		}
		a.walkStmt(c.Y, depth)
		if c.Op == syntax.OrStmt {
			// After the alternative, the cwd is the left's success path or
			// the right's path; keep the right's as the conservative choice.
			_ = afterX
		}
	case *syntax.Block:
		a.walkStmts(c.Stmts, depth)
	case *syntax.Subshell:
		saved := a.cwd
		a.walkStmts(c.Stmts, depth)
		a.cwd = saved
	case *syntax.IfClause:
		// The condition runs before the branch, so it is never data.
		a.walkStmts(c.Cond, depth)
		a.walkStmts(c.Then, depth)
		if c.Else != nil {
			a.walkCommand(c.Else, depth)
		}
	case *syntax.ForClause:
		a.walkLoop(c.Loop, depth)
		a.walkStmts(c.Do, depth)
	case *syntax.WhileClause:
		// The condition runs once per iteration, before the body.
		a.walkStmts(c.Cond, depth)
		a.walkStmts(c.Do, depth)
	case *syntax.CaseClause:
		a.walkWordExecutables(c.Word, depth)
		for _, item := range c.Items {
			if item == nil {
				continue
			}
			for _, pattern := range item.Patterns {
				a.walkWordExecutables(pattern, depth)
			}
			a.walkStmts(item.Stmts, depth)
		}
	case *syntax.FuncDecl:
		a.walkStmt(c.Body, depth)
	case *syntax.TimeClause:
		a.walkStmt(c.Stmt, depth)
	case *syntax.CoprocClause:
		a.walkStmt(c.Stmt, depth)
	case *syntax.TestClause: // [[ ]]
		a.walkTest(c.X, depth)
	case *syntax.ArithmCmd: // (( ))
		a.walkArithm(c.X, depth)
	case *syntax.LetClause:
		for _, expr := range c.Exprs {
			a.walkArithm(expr, depth)
		}
	case *syntax.DeclClause: // export/local/declare/readonly/typeset/nameref
		for _, as := range c.Args {
			a.walkAssign(as, depth)
		}
	default:
		// A node type nobody handled could hide an executable. Fail closed
		// rather than dropping it.
		a.addUnknown(depth)
	}
}

func (a *shellAnalyzer) walkStmts(stmts []*syntax.Stmt, depth int) {
	for _, s := range stmts {
		a.walkStmt(s, depth)
	}
}

// walkLoop walks a for clause's loop header: the iteration words, or a
// C-style loop's three arithmetic expressions.
func (a *shellAnalyzer) walkLoop(loop syntax.Loop, depth int) {
	switch l := loop.(type) {
	case nil:
		return
	case *syntax.WordIter:
		for _, item := range l.Items {
			a.walkWordExecutables(item, depth)
		}
	case *syntax.CStyleLoop:
		a.walkArithm(l.Init, depth)
		a.walkArithm(l.Cond, depth)
		a.walkArithm(l.Post, depth)
	default:
		a.addUnknown(depth)
	}
}

// walkAssign walks an assignment's values for executable substitutions. A
// bare `X=$(cmd)` runs cmd even though the call has no arguments.
func (a *shellAnalyzer) walkAssign(as *syntax.Assign, depth int) {
	if as == nil {
		return
	}
	a.walkArithm(as.Index, depth)
	if as.Array != nil {
		for _, elem := range as.Array.Elems {
			if elem == nil {
				continue
			}
			a.walkArithm(elem.Index, depth)
			a.walkWordExecutables(elem.Value, depth)
		}
	}
	a.walkWordExecutables(as.Value, depth)
}

// walkArithm walks one arithmetic expression for executable word parts.
func (a *shellAnalyzer) walkArithm(expr syntax.ArithmExpr, depth int) {
	switch e := expr.(type) {
	case nil:
		return
	case *syntax.Word:
		a.walkWordExecutables(e, depth)
	case *syntax.BinaryArithm:
		a.walkArithm(e.X, depth)
		a.walkArithm(e.Y, depth)
	case *syntax.UnaryArithm:
		a.walkArithm(e.X, depth)
	case *syntax.ParenArithm:
		a.walkArithm(e.X, depth)
	case *syntax.FlagsArithm:
		a.walkArithm(e.X, depth)
	default:
		a.addUnknown(depth)
	}
}

// walkTest walks one extended-test expression for executable word parts.
func (a *shellAnalyzer) walkTest(expr syntax.TestExpr, depth int) {
	switch e := expr.(type) {
	case nil:
		return
	case *syntax.Word:
		a.walkWordExecutables(e, depth)
	case *syntax.BinaryTest:
		a.walkTest(e.X, depth)
		a.walkTest(e.Y, depth)
	case *syntax.UnaryTest:
		a.walkTest(e.X, depth)
	case *syntax.ParenTest:
		a.walkTest(e.X, depth)
	default:
		a.addUnknown(depth)
	}
}

// walkWordExecutables finds executable substitutions inside a word. Single
// quotes are data; double quotes may contain executable substitutions.
func (a *shellAnalyzer) walkWordExecutables(w *syntax.Word, depth int) {
	if w == nil {
		return
	}
	for _, part := range w.Parts {
		a.walkPartExecutables(part, depth)
	}
}

func (a *shellAnalyzer) walkPartExecutables(part syntax.WordPart, depth int) {
	switch p := part.(type) {
	case nil:
		return
	case *syntax.Lit, *syntax.SglQuoted, *syntax.ExtGlob:
		// Literal data never recurses. An extglob pattern is a literal.
		return
	case *syntax.DblQuoted:
		for _, dp := range p.Parts {
			a.walkPartExecutables(dp, depth)
		}
	case *syntax.CmdSubst:
		saved := a.cwd
		a.walkStmts(p.Stmts, depth+1)
		a.cwd = saved
	case *syntax.ProcSubst:
		saved := a.cwd
		a.walkStmts(p.Stmts, depth+1)
		a.cwd = saved
	case *syntax.ParamExp:
		a.walkParamExp(p, depth)
	case *syntax.ArithmExp:
		a.walkArithm(p.X, depth)
	case *syntax.BraceExp:
		for _, elem := range p.Elems {
			a.walkWordExecutables(elem, depth)
		}
	default:
		// A word part nobody handled could hide an executable. Fail closed
		// rather than dropping it.
		a.addUnknown(depth)
	}
}

// walkParamExp walks the words and expressions a parameter expansion can hold:
// `${X:-word}`, `${X/word/word}`, `${a[index]}` and `${a:x:y}` all expand them,
// and a command substitution among them runs.
func (a *shellAnalyzer) walkParamExp(p *syntax.ParamExp, depth int) {
	a.walkArithm(p.Index, depth)
	if p.Slice != nil {
		a.walkArithm(p.Slice.Offset, depth)
		a.walkArithm(p.Slice.Length, depth)
	}
	if p.Repl != nil {
		a.walkWordExecutables(p.Repl.Orig, depth)
		a.walkWordExecutables(p.Repl.With, depth)
	}
	if p.Exp != nil {
		a.walkWordExecutables(p.Exp.Word, depth)
	}
	if p.NestedParam != nil {
		a.walkPartExecutables(p.NestedParam, depth)
	}
}

func (a *shellAnalyzer) addUnknown(depth int) {
	a.ops = append(a.ops, ShellOperation{
		ID:      a.nextID,
		Effects: ShellUnknown,
		Reasons: []PolicyReason{{Code: ReasonDepthLimit, OperationID: a.nextID, Message: "nested shell depth limit reached"}},
	})
	a.nextID++
}

func (a *shellAnalyzer) addCall(call *syntax.CallExpr, depth int) {
	if call == nil {
		return
	}
	// Assignments are executable: their values expand before the command runs,
	// even when no command word follows (`X=$(cmd)`).
	for _, as := range call.Assigns {
		a.walkAssign(as, depth)
	}
	if len(call.Args) == 0 {
		return
	}
	argv := make([]ShellWord, 0, len(call.Args))
	for _, w := range call.Args {
		argv = append(argv, a.decodeWord(w))
	}
	// Executable substitutions in the arguments are operations too.
	for _, w := range call.Args {
		a.walkWordExecutables(w, depth)
	}
	before := len(a.ops)
	a.addOperation(argv, depth)
	// An UPDATE_* (or *_UPDATE) assignment is D2's second side-effect write: it
	// asks the command it prefixes to rewrite its fixtures. The assignment is
	// not an operation of its own, so it is recorded on what it prefixes — and
	// also when it arrives through an `env` wrapper, whose prefix words are
	// still in argv here.
	if callUpdatesOnDisk(call, argv) {
		for i := before; i < len(a.ops); i++ {
			a.ops[i].SideEffectWrite = true
		}
	}
}

// callUpdatesOnDisk reports whether a call is prefixed with an environment
// assignment that names an update switch: `UPDATE_STUDIO_REQUESTS=1 flutter
// test` and `env REGEN_UPDATE=1 make` both rewrite what they test or build.
func callUpdatesOnDisk(call *syntax.CallExpr, argv []ShellWord) bool {
	for _, as := range call.Assigns {
		if as != nil && isUpdateEnvName(as.Name.Value) {
			return true
		}
	}
	for _, w := range argv {
		if !w.Known {
			continue
		}
		name, _, found := strings.Cut(w.Value, "=")
		if found && isUpdateEnvName(name) {
			return true
		}
	}
	return false
}

// isUpdateEnvName reports whether an environment variable name is one of the
// update switches D2 names: an UPDATE_* or *_UPDATE name.
func isUpdateEnvName(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	return strings.HasPrefix(name, "UPDATE_") || strings.HasSuffix(name, "_UPDATE")
}

func (a *shellAnalyzer) addOperation(argv []ShellWord, depth int) {
	if len(argv) == 0 {
		return
	}
	exe := argv[0]
	name := exe.Value
	if !exe.Known {
		name = exe.Text
	}
	base := lastPathSegment(name)

	// A wrapper that runs a shell script hands its payload to a shell: parse it
	// as shell syntax so every statement it executes is analyzed. The depth
	// increment is the wrapper boundary, as for the argv wrappers below.
	if payload, ok := scriptPayload(base, argv[1:]); ok {
		a.walkScript(payload, depth+1)
		return
	}

	// Transparent wrappers: consume their own flags and recurse into the
	// payload they execute.
	if payload, ok := wrapperPayload(base, argv[1:]); ok {
		a.addOperation(payload, depth+1)
		return
	}
	if base == "xargs" {
		if payload, ok := xargsCommandPayload(argv[1:]); ok {
			a.addOperation(payload, depth+1)
			return
		}
	}
	if base == "find" {
		for _, payload := range findPayloads(argv[1:]) {
			a.addOperation(payload, depth+1)
		}
	}

	op := ShellOperation{
		ID:          a.nextID,
		Executable:  exe,
		Argv:        argv,
		Directories: []string{a.cwd},
	}
	a.nextID++
	op.Flags, op.Operands = splitFlags(argv[1:])
	a.ops = append(a.ops, op)
	if base == "cd" {
		if next, ok := cdTarget(&op, a.cwd); ok {
			a.cwd = next
		}
	}
}

// scriptPayload returns the shell script a wrapper executes, as one word.
// Shells (`sh -c`, `bash -lc`, …) and `eval` hand their payload to a shell, so
// the payload must be parsed as shell syntax: every statement the wrapped shell
// runs is its own operation, not one flattened argv.
func scriptPayload(base string, args []ShellWord) (ShellWord, bool) {
	switch base {
	case "sh", "bash", "zsh", "dash", "ksh":
		for i := 0; i < len(args); i++ {
			v := args[i].Value
			if !args[i].Known {
				return ShellWord{}, false
			}
			if v == "-c" || (strings.HasPrefix(v, "-") && strings.Contains(v, "c")) {
				// Shells accept further option words between the flag and the
				// command string (`bash -c -l 'cmd'`, `bash -c -- 'cmd'`).
				j := i + 1
				for j < len(args) && len(args[j].Value) > 1 && strings.HasPrefix(args[j].Value, "-") {
					j++
				}
				if j < len(args) && args[j].Known {
					return args[j], true
				}
				return ShellWord{}, false
			}
		}
		return ShellWord{}, false
	case "eval":
		if len(args) == 0 {
			return ShellWord{}, false
		}
		parts := make([]string, 0, len(args))
		for _, arg := range args {
			if !arg.Known {
				return ShellWord{}, false
			}
			parts = append(parts, arg.Value)
		}
		joined := strings.Join(parts, " ")
		return ShellWord{Text: joined, Value: joined, Known: true, SingleField: true}, true
	}
	return ShellWord{}, false
}

// wrapperPayload returns the argv a transparent shell wrapper executes.
func wrapperPayload(base string, args []ShellWord) ([]ShellWord, bool) {
	switch base {
	case "env":
		i := 0
		for i < len(args) {
			v := args[i].Value
			if !args[i].Known {
				return nil, false
			}
			// Environment assignments: FOO=bar
			if strings.Contains(v, "=") && !strings.HasPrefix(v, "-") {
				i++
				continue
			}
			if v == "-i" || v == "--ignore-environment" {
				i++
				continue
			}
			if v == "-u" || v == "--unset" {
				i += 2
				continue
			}
			if strings.HasPrefix(v, "--unset=") {
				i++
				continue
			}
			break
		}
		if i >= len(args) {
			return nil, false
		}
		return args[i:], true
	case "nice":
		i := 0
		if i < len(args) && (args[i].Value == "-n" || args[i].Value == "--adjustment") {
			i += 2
		} else if i < len(args) && strings.HasPrefix(args[i].Value, "--adjustment=") {
			i++
		}
		if i >= len(args) {
			return nil, false
		}
		return args[i:], true
	case "exec", "builtin", "nohup", "setsid", "busybox":
		if len(args) == 0 {
			return nil, false
		}
		return args, true
	case "command":
		// `command -v`/`-V` is a lookup, not a wrapper around a command.
		if len(args) == 0 || args[0].Value == "-v" || args[0].Value == "-V" {
			return nil, false
		}
		return args, true
	case "time":
		i := 0
		for i < len(args) && strings.HasPrefix(args[i].Value, "-") {
			i++
		}
		if i >= len(args) {
			return nil, false
		}
		return args[i:], true
	case "timeout":
		i := 0
		for i < len(args) && strings.HasPrefix(args[i].Value, "-") {
			switch args[i].Value {
			case "-k", "-s", "--kill-after", "--signal":
				i += 2
			default:
				i++
			}
		}
		if i < len(args) {
			i++ // the duration operand
		}
		if i >= len(args) {
			return nil, false
		}
		return args[i:], true
	case "watch":
		i := 0
		for i < len(args) {
			v := args[i].Value
			if v == "-n" || v == "--interval" {
				i += 2
				continue
			}
			if strings.HasPrefix(v, "-") {
				i++
				continue
			}
			break
		}
		if i >= len(args) {
			return nil, false
		}
		return args[i:], true
	}
	return nil, false
}

// xargsCommandPayload returns the command xargs runs.
func xargsCommandPayload(args []ShellWord) ([]ShellWord, bool) {
	i := 0
	for i < len(args) {
		v := args[i].Value
		if !args[i].Known {
			return nil, false
		}
		if v == "--" {
			i++
			break
		}
		if !strings.HasPrefix(v, "-") || v == "-" {
			break
		}
		// Flags that consume a value.
		if xargsFlagConsumesValue(v) && i+1 < len(args) {
			i += 2
			continue
		}
		i++
	}
	if i >= len(args) {
		return nil, false
	}
	return args[i:], true
}

func xargsFlagConsumesValue(flag string) bool {
	switch flag {
	case "-n", "-I", "-P", "-L", "-s", "-d", "-E", "-a",
		"--arg-file", "--delimiter", "--eof", "--max-args", "--max-chars",
		"--max-lines", "--max-procs", "--process-slot-var", "--replace":
		return true
	}
	return false
}

// findPayloads returns every -exec/-execdir/-ok payload.
func findPayloads(args []ShellWord) [][]ShellWord {
	var out [][]ShellWord
	for i := 0; i < len(args); i++ {
		v := args[i].Value
		if !args[i].Known {
			continue
		}
		switch v {
		case "-exec", "-execdir", "-ok", "-okdir":
			var payload []ShellWord
			j := i + 1
			for j < len(args) {
				if args[j].Known && (args[j].Value == ";" || args[j].Value == "+") {
					break
				}
				payload = append(payload, args[j])
				j++
			}
			if len(payload) > 0 {
				out = append(out, payload)
			}
			i = j
		}
	}
	return out
}

// splitFlags separates leading flags from operands.
func splitFlags(args []ShellWord) ([]ShellFlag, []ShellWord) {
	var flags []ShellFlag
	var operands []ShellWord
	for _, a := range args {
		v := a.Value
		if a.Known && strings.HasPrefix(v, "-") && v != "-" && v != "--" {
			name, value, hasValue := strings.Cut(v, "=")
			flags = append(flags, ShellFlag{Name: name, Value: ShellWord{Text: value, Value: value, Known: a.Known, SingleField: true}, HasValue: hasValue})
			continue
		}
		operands = append(operands, a)
	}
	return flags, operands
}

// forgetChangedVariables drops from env every variable the script may give
// another value, so a path built from one is unknown rather than read by the
// value it had before the command. It does not follow the script's order: a
// variable changed anywhere is unknown everywhere. Naming a variable outside an
// expansion counts as a change, which covers read, unset, printf -v and env.
func (a *shellAnalyzer) forgetChangedVariables(f *syntax.File) {
	if len(a.env) == 0 {
		return
	}
	changed := map[string]bool{}
	syntax.Walk(f, func(node syntax.Node) bool {
		switch n := node.(type) {
		case *syntax.Assign:
			if n.Name != nil {
				changed[n.Name.Value] = true
			}
		case *syntax.WordIter:
			if n.Name != nil {
				changed[n.Name.Value] = true
			}
		case *syntax.Word:
			if w := decodeWord(n, nil); w.Value != "" {
				name := w.Value
				if i := strings.IndexAny(name, "=+-*/%&|^<>["); i > 0 {
					name = name[:i]
				}
				changed[name] = true
			}
		}
		return true
	})
	kept := make(map[string]string, len(a.env))
	for name, value := range a.env {
		if !changed[name] {
			kept[name] = value
		}
	}
	a.env = kept
}

// expansionValue is what a parameter expansion produces, when the captured
// environment settles it: the plain variable, or a default for one that is set.
// Any other form, such as ${TMPDIR%/*}, produces something else and is unknown.
func expansionValue(p *syntax.ParamExp, env map[string]string) (string, bool) {
	if p.Param == nil || p.Excl || p.Length || p.Width || p.Index != nil || p.Slice != nil || p.Repl != nil || p.Names != 0 {
		return "", false
	}
	v, ok := env[p.Param.Value]
	if !ok {
		return "", false
	}
	if p.Exp == nil {
		return v, true
	}
	switch p.Exp.Op {
	case syntax.DefaultUnset, syntax.DefaultUnsetOrNull, syntax.AssignUnset, syntax.AssignUnsetOrNull, syntax.ErrorUnset, syntax.ErrorUnsetOrNull:
		return v, v != ""
	}
	return "", false
}

// decodeWord decodes one word with a quote-aware decoder. It never executes
// expansion callbacks; environment values come only from the captured map.
func (a *shellAnalyzer) decodeWord(w *syntax.Word) ShellWord {
	return decodeWord(w, a.env)
}

func decodeWord(w *syntax.Word, env map[string]string) ShellWord {
	if w == nil {
		return ShellWord{}
	}
	var printed, value strings.Builder
	syntax.NewPrinter().Print(&printed, w)
	known := true
	single := true
	for _, part := range w.Parts {
		switch p := part.(type) {
		case *syntax.Lit:
			value.WriteString(unescapeLit(p.Value))
		case *syntax.SglQuoted:
			value.WriteString(p.Value)
		case *syntax.DblQuoted:
			for _, dp := range p.Parts {
				switch d := dp.(type) {
				case *syntax.Lit:
					value.WriteString(unescapeLit(d.Value))
				case *syntax.ParamExp:
					if v, ok := expansionValue(d, env); ok {
						value.WriteString(v)
					} else {
						known = false
					}
				default:
					known = false
				}
			}
		case *syntax.ParamExp:
			if v, ok := expansionValue(p, env); ok {
				value.WriteString(v)
			} else {
				known = false
			}
		case *syntax.CmdSubst, *syntax.ArithmExp, *syntax.ProcSubst, *syntax.ExtGlob:
			known = false
		default:
			known = false
		}
	}
	// An unquoted glob or an unquoted expansion can split into several fields.
	if !isQuoted(w) {
		single = false
	}
	return ShellWord{Text: printed.String(), Value: value.String(), Known: known, SingleField: single}
}

// isQuoted reports whether every part of the word is quoted.
func isQuoted(w *syntax.Word) bool {
	if w == nil || len(w.Parts) == 0 {
		return false
	}
	for _, part := range w.Parts {
		switch part.(type) {
		case *syntax.SglQuoted, *syntax.DblQuoted:
		default:
			return false
		}
	}
	return true
}

// lastPathSegment returns the final path component of a command name.
func lastPathSegment(s string) string {
	if i := strings.LastIndexByte(s, '/'); i >= 0 {
		return s[i+1:]
	}
	return s
}
