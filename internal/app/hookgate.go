package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/hooks"
	"marshal/internal/redact"
	"marshal/internal/sandbox"
	"marshal/internal/sandbox/envutil"
	"marshal/internal/tools/policy"
	"marshal/internal/trust"

	"mvdan.cc/sh/v3/syntax"
)

// Hook review statuses. Only "approved" (and "unavailable", which stays
// dispatchable so the failure policy applies) may execute.
const (
	HookStatusApproved    = "approved"
	HookStatusPending     = "pending"
	HookStatusChanged     = "changed"
	HookStatusDeclined    = "declined"
	HookStatusUnavailable = "unavailable"
	HookStatusInactive    = "inactive"
)

// HookReviewItem is one external hook's consent state for review.
type HookReviewItem struct {
	Entry    hooks.Entry
	Previous trust.HookReview
	Proposed trust.HookReview
	Status   string
}

// HookGate binds executable hooks to reviewed code and the session's policy.
// It builds a dormant hooks.Engine from fresh approvals and executes one
// approved entry only after revalidating consent, trust and policy admission.
type HookGate struct {
	Root            string
	RequiredBackend string
	Store           *trust.Store
	State           *session.State
	Backend         sandbox.Sandbox
	Authorizer      *policy.Authorizer
	Current         func([]hooks.Native) (hooks.Catalog, error)
	// RouteGate reports the resolved route preset's explicit legacy
	// verification_gate preference for the current turn, or nil when the
	// preset sets none. It is a legacy opt-out below explicit new settings.
	RouteGate func() *bool
}

type hookReviewDefinition struct {
	Version    int      `json:"version"`
	Event      string   `json:"event"`
	Matcher    string   `json:"matcher,omitempty"`
	Paths      []string `json:"paths,omitempty"`
	Exclude    []string `json:"exclude,omitempty"`
	Command    string   `json:"command"`
	TimeoutMS  int      `json:"timeout_ms"`
	DataAccess string   `json:"data_access"`
	OnError    string   `json:"on_error"`
	Dir        string   `json:"dir"`
	Script     string   `json:"script,omitempty"`
}

type hookReviewFingerprint struct {
	Version    int      `json:"version"`
	Event      string   `json:"event"`
	Matcher    string   `json:"matcher,omitempty"`
	Paths      []string `json:"paths,omitempty"`
	Exclude    []string `json:"exclude,omitempty"`
	Command    string   `json:"command"`
	TimeoutMS  int      `json:"timeout_ms"`
	DataAccess string   `json:"data_access"`
	OnError    string   `json:"on_error"`
	Dir        string   `json:"dir"`
	Script     string   `json:"script,omitempty"`
	Digest     string   `json:"digest,omitempty"`
}

func hookBackendName(cfg config.Config) string {
	if b := cfg.Tools.Shell.Sandbox.Backend; b != "" {
		return b
	}
	return "restricted"
}

// identityRoot is the project identity used for trust, consent records and
// review fingerprints. It stays on the project root even when the session is
// worktree-bound, so approvals granted at the project apply in its worktrees
// and a worktree binding never changes a hook's fingerprint.
func (g *HookGate) identityRoot() string {
	if g.State != nil {
		ws := g.State.Workspace()
		if ws.ProjectRoot != "" {
			return trust.Canonicalize(ws.ProjectRoot)
		}
		if g.State.WorkingDir != "" {
			return trust.Canonicalize(g.State.WorkingDir)
		}
	}
	if g.Root == "" {
		return ""
	}
	return trust.Canonicalize(g.Root)
}

// execRoot is the directory hook commands run in, and that path matching and
// workspace accounting resolve against: the session's active workspace root
// (a worktree while isolated), read live and recovering a stale worktree to
// the project root like the tools do.
func (g *HookGate) execRoot() string {
	if g.State != nil {
		ws := g.State.EnsureWorkspaceRoot()
		if ws.ActiveRoot != "" {
			return trust.Canonicalize(ws.ActiveRoot)
		}
		if ws.ProjectRoot != "" {
			return trust.Canonicalize(ws.ProjectRoot)
		}
	}
	return g.identityRoot()
}

func entryReviewEvent(e hooks.Entry) string {
	if e.Meta.Event != "" {
		return e.Meta.Event
	}
	return e.Definition.Event
}

func entryReviewOnError(e hooks.Entry) string {
	if e.Definition.OnError != "" {
		return e.Definition.OnError
	}
	if e.Meta.OnError != "" {
		return e.Meta.OnError
	}
	return "warn"
}

func entryReviewAccess(e hooks.Entry) string {
	if e.Definition.DataAccess != "" {
		return e.Definition.DataAccess
	}
	if e.Legacy && entryReviewEvent(e) == hooks.EventPreToolUse {
		return "full"
	}
	return "summary"
}

func entryReviewTimeout(e hooks.Entry) int {
	if e.Definition.TimeoutMS != nil && *e.Definition.TimeoutMS > 0 {
		return *e.Definition.TimeoutMS
	}
	return 5000
}

func entryReviewDir(root string, e hooks.Entry) string {
	if e.Dir != "" {
		return e.Dir
	}
	return root
}

// hookExecDir maps an entry's reviewed directory onto the execution root: the
// project-root default follows the session's active workspace (a worktree
// while isolated), while an explicit directory is used as written.
func hookExecDir(execRoot, projectRoot string, e hooks.Entry) string {
	if e.Dir == "" || e.Dir == projectRoot {
		return execRoot
	}
	return e.Dir
}

// hookReviewFields builds the versioned execution fields a decision covers.
// script is the resolved direct script path, empty when the command runs none.
func hookReviewFields(root string, e hooks.Entry, script string) hookReviewFingerprint {
	return hookReviewFingerprint{
		Version:    1,
		Event:      entryReviewEvent(e),
		Matcher:    e.Definition.Matcher,
		Paths:      e.Definition.Paths,
		Exclude:    e.Definition.Exclude,
		Command:    e.Definition.Command,
		TimeoutMS:  entryReviewTimeout(e),
		DataAccess: entryReviewAccess(e),
		OnError:    entryReviewOnError(e),
		Dir:        entryReviewDir(root, e),
		Script:     script,
	}
}

// hookDefinitionString renders the reviewable definition (the fingerprint's
// execution fields plus the resolved script path, without its digest) as
// canonical JSON.
func hookDefinitionString(fields hookReviewFingerprint) (string, error) {
	data, err := json.Marshal(hookReviewDefinition{
		Version:    fields.Version,
		Event:      fields.Event,
		Matcher:    fields.Matcher,
		Paths:      fields.Paths,
		Exclude:    fields.Exclude,
		Command:    fields.Command,
		TimeoutMS:  fields.TimeoutMS,
		DataAccess: fields.DataAccess,
		OnError:    fields.OnError,
		Dir:        fields.Dir,
		Script:     fields.Script,
	})
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// inspectHook parses the entry's command, identifies a direct executable or
// interpreter script operand that resolves into the project, reads that
// script's reviewed bytes and computes the versioned review and fingerprint.
// It never writes or runs anything, and it refuses ambiguous project
// resolution rather than inferring trust.
func inspectHook(root string, entry hooks.Entry) (trust.HookReview, []byte, error) {
	review, data, _, err := inspectHookDetailed(root, entry)
	return review, data, err
}

// inspectHookDetailed is inspectHook plus whether the command reaches
// project-controlled code indirectly (for example a project path named inside
// an inline interpreter program), which requires project trust even when no
// script operand can be pinned.
func inspectHookDetailed(root string, entry hooks.Entry) (trust.HookReview, []byte, bool, error) {
	canonicalRoot := trust.Canonicalize(root)
	dir := entryReviewDir(canonicalRoot, entry)
	script, projectRef, err := findHookScript(canonicalRoot, dir, entry.Definition.Command)
	if err != nil {
		return trust.HookReview{}, nil, false, err
	}
	if script != "" {
		projectRef = true
	}
	var scriptBytes []byte
	digest := ""
	if script != "" {
		if data, err := os.ReadFile(script); err == nil {
			scriptBytes = data
			sum := sha256.Sum256(data)
			digest = hex.EncodeToString(sum[:])
		}
	}
	fields := hookReviewFields(canonicalRoot, entry, script)
	defData, err := hookDefinitionString(fields)
	if err != nil {
		return trust.HookReview{}, nil, false, err
	}
	fields.Digest = digest
	fpData, err := json.Marshal(fields)
	if err != nil {
		return trust.HookReview{}, nil, false, err
	}
	sum := sha256.Sum256(fpData)
	return trust.HookReview{
		Fingerprint: hex.EncodeToString(sum[:]),
		Definition:  string(defData),
		Script:      script,
		Digest:      digest,
	}, scriptBytes, projectRef, nil
}

// hookInterpreters maps interpreter names whose first file operand is a
// script the project may control.
var hookInterpreters = map[string]bool{
	"sh": true, "bash": true, "dash": true, "zsh": true, "ksh": true, "fish": true,
	"python": true, "python3": true, "node": true, "deno": true, "bun": true,
	"ruby": true, "perl": true, "php": true, "lua": true,
}

var hookScriptExtensions = map[string]bool{
	".sh": true, ".bash": true, ".zsh": true, ".py": true, ".js": true,
	".mjs": true, ".cjs": true, ".ts": true, ".rb": true, ".pl": true,
	".php": true, ".lua": true,
}

func looksLikeScriptPath(value string) bool {
	if strings.ContainsAny(value, "/\\") || strings.HasPrefix(value, ".") {
		return true
	}
	return hookScriptExtensions[strings.ToLower(filepath.Ext(value))]
}

// findHookScript returns the project-controlled script operand of command, or
// "" when the command runs no project script, and whether the command reaches
// project-controlled code without an identifiable script operand (for example
// a project path named inside an interpreter's inline program).
func findHookScript(root, dir, command string) (string, bool, error) {
	file, err := syntax.NewParser().Parse(strings.NewReader(command), "")
	if err != nil {
		return "", false, fmt.Errorf("parse hook command: %w", err)
	}
	simple := len(file.Stmts) == 1 && !file.Stmts[0].Background
	var simpleCall *syntax.CallExpr
	if simple {
		call, ok := file.Stmts[0].Cmd.(*syntax.CallExpr)
		if !ok {
			simple = false
		} else {
			simpleCall = call
		}
	}
	var found []string
	projectRef := false
	var walkErr error
	syntax.Walk(file, func(node syntax.Node) bool {
		if walkErr != nil {
			return false
		}
		call, ok := node.(*syntax.CallExpr)
		if !ok {
			return true
		}
		script, ref, err := callScriptOperand(root, dir, call, 0)
		if ref {
			projectRef = true
		}
		if err != nil {
			if simple && call == simpleCall {
				walkErr = err
				return false
			}
			// In a compound command, an unresolvable script reference is not
			// inferred as trusted.
			if strings.Contains(err.Error(), "resolves outside") {
				walkErr = err
				return false
			}
			return true
		}
		if script != "" {
			found = append(found, script)
		}
		return true
	})
	if walkErr != nil {
		return "", false, walkErr
	}
	unique := map[string]bool{}
	for _, s := range found {
		unique[s] = true
	}
	if len(unique) == 0 {
		return "", projectRef, nil
	}
	if len(unique) > 1 {
		return "", projectRef, errors.New("hook command references multiple project scripts ambiguously")
	}
	if !simple {
		return "", projectRef, errors.New("hook command is compound and references a project script")
	}
	for s := range unique {
		return s, true, nil
	}
	return "", projectRef, nil
}

// interpreterHookFlag reports whether an interpreter option word denotes an
// inline program or module rather than a script file operand (inline), and
// whether the option takes its value as the next argument (consumesNext), so
// that value is never mistaken for a script operand either.
func interpreterHookFlag(interp, arg string) (consumesNext, inline bool) {
	switch interp {
	case "sh", "bash", "dash", "zsh", "ksh":
		if arg == "-c" || arg == "--command" {
			return true, true
		}
		if strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "--") && len(arg) > 2 {
			// Combined short options, e.g. -ec or -eo.
			for _, r := range arg[1:] {
				if r == 'c' {
					return true, true
				}
			}
			for _, r := range arg[1:] {
				if r == 'o' {
					return true, false
				}
			}
		}
		switch arg {
		case "-o", "+o", "--rcfile", "--init-file":
			return true, false
		}
	case "fish":
		switch arg {
		case "-c", "--command":
			return true, true
		case "-C", "--init-command":
			return true, false
		}
	case "python", "python3":
		switch arg {
		case "-c", "-m":
			return true, true
		case "-W", "-X", "-Q", "--check-hash-based-pycs":
			return true, false
		}
	case "node", "bun":
		switch arg {
		case "-e", "--eval", "-p", "--print":
			return true, true
		case "-r", "--require", "--loader", "--import", "--env-file",
			"--conditions", "--input-type", "--title", "--experimental-loader":
			return true, false
		}
		if strings.HasPrefix(arg, "--eval=") || strings.HasPrefix(arg, "--print=") {
			return false, true
		}
	case "deno":
		switch arg {
		case "-e", "--eval":
			return true, true
		case "-c", "--config", "--import-map", "--lock", "--cert", "--location",
			"--v8-flags", "--seed", "--node-modules-dir", "--ext":
			return true, false
		}
	case "ruby":
		switch arg {
		case "-e":
			return true, true
		case "-I", "-r", "-C", "-E", "-F", "-K", "-T", "-x", "-0":
			return true, false
		}
	case "perl":
		switch arg {
		case "-e", "-E":
			return true, true
		case "-I", "-M", "-m", "-0", "-x":
			return true, false
		}
	case "php":
		switch arg {
		case "-r":
			return true, true
		case "-c", "-d", "-z", "-F", "-B", "-R", "-E", "-f":
			return true, false
		}
	case "lua":
		switch arg {
		case "-e":
			return true, true
		case "-l":
			return true, false
		}
	}
	return false, false
}

// interpreterHookSubcommand reports an interpreter subcommand word that
// precedes the script operand (for example `deno run script.ts` or
// `bun run script.ts`) and must be skipped rather than taken for the script.
func interpreterHookSubcommand(interp, value string) bool {
	switch interp {
	case "deno":
		switch value {
		case "run", "test", "bench", "task", "compile", "serve", "cache",
			"info", "doc", "fmt", "lint", "bundle", "repl":
			return true
		}
	case "bun":
		switch value {
		case "run", "test", "x", "build", "install", "add", "remove", "pm", "repl":
			return true
		}
	}
	return false
}

// interpreterHookInlineSubcommand reports a subcommand that takes an inline
// program as its next argument (deno eval).
func interpreterHookInlineSubcommand(interp, value string) bool {
	return interp == "deno" && value == "eval"
}

func callScriptOperand(root, dir string, call *syntax.CallExpr, depth int) (string, bool, error) {
	if len(call.Args) == 0 {
		return "", false, nil
	}
	exe, lit := literalWordHook(call.Args[0])
	if !lit {
		return "", false, errors.New("hook executable is not a literal word")
	}
	if interp := filepath.Base(exe); hookInterpreters[interp] {
		var candidates []string
		var inlinePrograms []string
		projectRef := false
		unknownInline := false
		sawNonLiteral := false
		lookingForScript := true
		optionsDone := false
		for i := 1; i < len(call.Args) && lookingForScript; i++ {
			value, ok := literalWordHook(call.Args[i])
			if !ok {
				sawNonLiteral = true
				continue
			}
			if !optionsDone && value == "--" {
				optionsDone = true
				continue
			}
			if !optionsDone && strings.HasPrefix(value, "-") && value != "-" {
				consumes, inline := interpreterHookFlag(interp, value)
				if consumes {
					if i+1 >= len(call.Args) {
						return "", false, errors.New("hook interpreter option requires an argument")
					}
					next, nextLit := literalWordHook(call.Args[i+1])
					if inline {
						if nextLit {
							inlinePrograms = append(inlinePrograms, next)
						} else {
							unknownInline = true
						}
					}
					// The option's value (an inline program, module name or
					// option argument) is not a script operand.
					i++
					if inline {
						lookingForScript = false
					}
					continue
				}
				if inline {
					if idx := strings.Index(value, "="); idx >= 0 {
						inlinePrograms = append(inlinePrograms, value[idx+1:])
					}
					lookingForScript = false
				}
				continue
			}
			if !optionsDone && interpreterHookInlineSubcommand(interp, value) {
				// deno eval PROGRAM: the program is inline code, not a script.
				if i+1 >= len(call.Args) {
					return "", false, errors.New("hook interpreter subcommand requires an argument")
				}
				next, nextLit := literalWordHook(call.Args[i+1])
				if nextLit {
					inlinePrograms = append(inlinePrograms, next)
				} else {
					unknownInline = true
				}
				i++
				lookingForScript = false
				continue
			}
			if !optionsDone && len(candidates) == 0 && interpreterHookSubcommand(interp, value) {
				// A subcommand word precedes the script operand; keep scanning
				// options and the script after it.
				continue
			}
			// First non-option argument after any subcommand is the script
			// operand; everything after it is an argument to that script.
			lookingForScript = false
			if value == "-" {
				continue
			}
			if !looksLikeScriptPath(value) {
				continue
			}
			p := joinHookDir(dir, value)
			inProject, path, err := projectScriptPath(root, p)
			if err != nil {
				return "", true, err
			}
			if inProject {
				candidates = append(candidates, path)
			}
		}
		for _, program := range inlinePrograms {
			if inlineProgramProjectReference(root, dir, interp, program) {
				projectRef = true
			}
		}
		if unknownInline {
			projectRef = true
		}
		if len(candidates) > 1 {
			return "", true, errors.New("hook command passes multiple project scripts to the interpreter")
		}
		if len(candidates) == 1 {
			return candidates[0], true, nil
		}
		if sawNonLiteral {
			return "", projectRef, errors.New("hook script operand is not a literal path")
		}
		return "", projectRef, nil
	}
	if !looksLikeScriptPath(exe) {
		return "", false, nil
	}
	inProject, path, err := projectScriptPath(root, joinHookDir(dir, exe))
	if err != nil || !inProject {
		return "", false, err
	}
	return path, true, nil
}

// inlineProgramProjectReference reports whether an interpreter's inline
// program names project-controlled code. Inline programs are never pinned as a
// script operand, but a global hook that runs project paths inside one still
// requires project trust (spec §7).
func inlineProgramProjectReference(root, dir, interp, program string) bool {
	if strings.TrimSpace(program) == "" {
		return false
	}
	if rootAbs, err := filepath.Abs(root); err == nil {
		if cleaned := filepath.Clean(rootAbs); cleaned != "" && cleaned != string(filepath.Separator) &&
			strings.Contains(program, cleaned) {
			return true
		}
	}
	if isShellHookInterpreter(interp) {
		if file, err := syntax.NewParser().Parse(strings.NewReader(program), ""); err == nil {
			ref := false
			syntax.Walk(file, func(node syntax.Node) bool {
				if ref {
					return false
				}
				call, ok := node.(*syntax.CallExpr)
				if !ok {
					return true
				}
				for _, arg := range call.Args {
					value, lit := literalWordHook(arg)
					if !lit {
						if containsProjectPathLexeme(root, dir, argText(arg)) {
							ref = true
							return false
						}
						continue
					}
					if hookTokenReferencesProject(root, dir, value) {
						ref = true
						return false
					}
				}
				return true
			})
			if ref {
				return true
			}
		}
	}
	for _, token := range inlineProgramTokens(program) {
		if hookTokenReferencesProject(root, dir, token) {
			return true
		}
	}
	return false
}

func isShellHookInterpreter(interp string) bool {
	switch interp {
	case "sh", "bash", "dash", "zsh", "ksh", "fish":
		return true
	}
	return false
}

func argText(w *syntax.Word) string {
	if w == nil {
		return ""
	}
	var b strings.Builder
	for _, part := range w.Parts {
		switch p := part.(type) {
		case *syntax.Lit:
			b.WriteString(p.Value)
		case *syntax.SglQuoted:
			b.WriteString(p.Value)
		case *syntax.DblQuoted:
			for _, pp := range p.Parts {
				if lit, ok := pp.(*syntax.Lit); ok {
					b.WriteString(lit.Value)
				}
			}
		}
	}
	return b.String()
}

func containsProjectPathLexeme(root, dir, text string) bool {
	for _, token := range inlineProgramTokens(text) {
		if hookTokenReferencesProject(root, dir, token) {
			return true
		}
	}
	return false
}

func inlineProgramTokens(program string) []string {
	return strings.FieldsFunc(program, func(r rune) bool {
		switch r {
		case ' ', '\t', '\n', '\r', '"', '\'', '`', '(', ')', '[', ']', '{', '}', ',', ';', ':', '=':
			return true
		}
		return false
	})
}

func hookTokenReferencesProject(root, dir, token string) bool {
	token = strings.TrimSpace(token)
	token = strings.Trim(token, "\"'`()[]{},;")
	if token == "" || !looksLikeScriptPath(token) {
		return false
	}
	inProject, _, err := projectScriptPath(root, joinHookDir(dir, token))
	if err != nil {
		return true
	}
	return inProject
}

func joinHookDir(dir, value string) string {
	if filepath.IsAbs(value) {
		return value
	}
	return filepath.Join(dir, value)
}

// projectScriptPath resolves p against root. A path inside root lexically but
// whose symlinks resolve outside root is an ambiguous project reference and is
// refused rather than trusted.
func projectScriptPath(root, p string) (bool, string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return false, "", err
	}
	abs = filepath.Clean(abs)
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return false, "", err
	}
	rootAbs = filepath.Clean(rootAbs)
	if !withinPath(rootAbs, abs) {
		return false, "", nil
	}
	resolved := abs
	if eval, err := filepath.EvalSymlinks(abs); err == nil {
		evalAbs, err := filepath.Abs(eval)
		if err != nil {
			return false, "", err
		}
		evalAbs = filepath.Clean(evalAbs)
		rootResolved := rootAbs
		if r, err := filepath.EvalSymlinks(rootAbs); err == nil {
			rootResolved = r
		}
		if !withinPath(rootResolved, evalAbs) {
			return false, "", fmt.Errorf("hook script %s resolves outside the project root", abs)
		}
		resolved = evalAbs
	}
	return true, resolved, nil
}

func withinPath(root, p string) bool {
	if p == root {
		return true
	}
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func literalWordHook(w *syntax.Word) (string, bool) {
	if w == nil {
		return "", false
	}
	var b strings.Builder
	for _, part := range w.Parts {
		switch p := part.(type) {
		case *syntax.Lit:
			b.WriteString(p.Value)
		case *syntax.SglQuoted:
			b.WriteString(p.Value)
		case *syntax.DblQuoted:
			if p.Dollar {
				return "", false
			}
			for _, pp := range p.Parts {
				lit, ok := pp.(*syntax.Lit)
				if !ok {
					return "", false
				}
				b.WriteString(lit.Value)
			}
		default:
			return "", false
		}
	}
	return b.String(), true
}

// hookEvaluation is one entry's evaluated review/consent state.
type hookEvaluation struct {
	review       trust.HookReview
	bytes        []byte
	previous     trust.HookReview
	hasPrevious  bool
	needsConsent bool
	projectRef   bool
	status       string
	dispatchable bool
	inspectErr   error
}

func (g *HookGate) loadPermanent() (map[trust.HookKey]trust.HookReview, error) {
	out := map[trust.HookKey]trust.HookReview{}
	if g.Store == nil {
		return out, nil
	}
	records, err := g.Store.Hooks(g.identityRoot())
	if err != nil {
		return nil, fmt.Errorf("read hook decisions: %w", err)
	}
	for _, rec := range records {
		if rec.Review != nil {
			out[trust.HookKey{Root: g.identityRoot(), Source: rec.Key.Source, ID: rec.Key.ID}] = *rec.Review
		}
	}
	return out, nil
}

func (g *HookGate) priorReview(key trust.HookKey, permanent map[trust.HookKey]trust.HookReview) (trust.HookReview, bool) {
	if g.State != nil {
		hs := g.State.HookSession()
		if r, ok := hs.Lookup(key); ok {
			return r, true
		}
	}
	r, ok := permanent[key]
	return r, ok
}

// evaluateEntry computes one external entry's review and consent status.
func (g *HookGate) evaluateEntry(entry hooks.Entry, baseActive bool, permanent map[trust.HookKey]trust.HookReview) hookEvaluation {
	ev := hookEvaluation{}
	review, bytes, projectRef, err := inspectHookDetailed(g.identityRoot(), entry)
	ev.projectRef = projectRef
	if err != nil {
		ev.inspectErr = err
		ev.status = HookStatusInactive
		ev.dispatchable = false
		if !baseActive {
			return ev
		}
		ev.status = HookStatusUnavailable
		// A previously approved script that became unresolvable (for example
		// a symlink retargeted outside the project) stays dispatchable so its
		// failure policy applies, exactly as a missing script does. An entry
		// whose definition changed is not covered by the old consent.
		key := trust.HookKey{Root: g.identityRoot(), Source: entry.Source, ID: entry.ID}
		if prior, ok := g.priorReview(key, permanent); ok {
			ev.previous = prior
			ev.hasPrevious = true
			if prior.Approved && prior.Script != "" {
				if def, derr := hookDefinitionString(hookReviewFields(g.identityRoot(), entry, prior.Script)); derr == nil && def == prior.Definition {
					ev.dispatchable = true
				}
			}
		}
		return ev
	}
	ev.review = review
	ev.bytes = bytes
	ev.needsConsent = entry.Source == "project" || review.Script != ""
	if !ev.needsConsent {
		ev.status = HookStatusApproved
		ev.dispatchable = baseActive
		return ev
	}
	key := trust.HookKey{Root: g.identityRoot(), Source: entry.Source, ID: entry.ID}
	prior, ok := g.priorReview(key, permanent)
	ev.previous = prior
	ev.hasPrevious = ok
	if !ok {
		ev.status = HookStatusPending
		ev.dispatchable = false
		return ev
	}
	// A previously approved script that is now missing or unreadable remains
	// dispatchable so the entry's failure policy applies at execution.
	if prior.Approved && review.Script != "" && review.Digest == "" && prior.Digest != "" &&
		prior.Definition == review.Definition && prior.Script == review.Script {
		ev.status = HookStatusUnavailable
		ev.dispatchable = baseActive
		return ev
	}
	switch {
	case prior.Fingerprint != review.Fingerprint:
		ev.status = HookStatusChanged
		ev.dispatchable = false
	case prior.Approved:
		ev.status = HookStatusApproved
		ev.dispatchable = baseActive
	default:
		ev.status = HookStatusDeclined
		ev.dispatchable = false
	}
	return ev
}

// Review returns the consent review list for external hooks. Native hooks
// need no consent and are not listed. Previous comes from the session first,
// then permanent host state.
func (g *HookGate) Review() ([]HookReviewItem, error) {
	if g.Current == nil {
		return nil, errors.New("hook gate has no catalog source")
	}
	cat, err := g.Current(nil)
	if err != nil {
		return nil, err
	}
	permanent, err := g.loadPermanent()
	if err != nil {
		return nil, err
	}
	var items []HookReviewItem
	for _, entry := range cat.Entries {
		if entry.Source == "builtin" {
			continue
		}
		ev := g.evaluateEntry(entry, entry.Active, permanent)
		if !ev.needsConsent && !ev.hasPrevious && ev.inspectErr == nil {
			continue
		}
		items = append(items, HookReviewItem{
			Entry:    entry,
			Previous: ev.previous,
			Proposed: ev.review,
			Status:   ev.status,
		})
	}
	return items, nil
}

// Decide records approval or decline for a whole batch. It rechecks every
// item against fresh fingerprints before writing anything, and never grants
// project trust.
func (g *HookGate) Decide(items []HookReviewItem, permanent bool) error {
	if g.Current == nil {
		return errors.New("hook gate has no catalog source")
	}
	root := g.identityRoot()
	if root == "" {
		return errors.New("hook gate has no project root")
	}
	if permanent && g.Store == nil {
		return errors.New("hook gate has no decision store")
	}
	if !permanent && g.State == nil {
		return errors.New("hook gate has no session state")
	}
	cat, err := g.Current(nil)
	if err != nil {
		return err
	}
	byKey := map[hooks.Key]hooks.Entry{}
	for _, entry := range cat.Entries {
		if entry.Source == "builtin" {
			continue
		}
		byKey[entry.Key] = entry
	}
	existingStore := map[trust.HookKey]trust.HookRecord{}
	if permanent {
		records, err := g.Store.Hooks(root)
		if err != nil {
			return fmt.Errorf("read hook decisions: %w", err)
		}
		for _, rec := range records {
			existingStore[trust.HookKey{Root: root, Source: rec.Key.Source, ID: rec.Key.ID}] = rec
		}
	}

	type pendingDecision struct {
		key    trust.HookKey
		review trust.HookReview
	}
	var decisions []pendingDecision
	for _, item := range items {
		key := item.Entry.Key
		if key.Source == "builtin" || key.Source == "" || key.ID == "" {
			return fmt.Errorf("invalid hook key for review: %s:%s", key.Source, key.ID)
		}
		fresh, ok := byKey[key]
		if !ok {
			return fmt.Errorf("hook %s:%s is no longer defined", key.Source, key.ID)
		}
		ev := g.evaluateEntry(fresh, fresh.Active, map[trust.HookKey]trust.HookReview{})
		if ev.inspectErr != nil {
			return fmt.Errorf("hook %s:%s could not be inspected: %w", key.Source, key.ID, ev.inspectErr)
		}
		if item.Proposed.Fingerprint == "" || item.Proposed.Fingerprint != ev.review.Fingerprint ||
			item.Proposed.Definition != ev.review.Definition || item.Proposed.Script != ev.review.Script {
			return fmt.Errorf("hook %s:%s changed since it was reviewed", key.Source, key.ID)
		}
		selected := ev.review
		selected.Approved = item.Proposed.Approved
		decisions = append(decisions, pendingDecision{
			key:    trust.HookKey{Root: root, Source: key.Source, ID: key.ID},
			review: selected,
		})
	}

	if !permanent {
		batch := make(map[trust.HookKey]trust.HookReview, len(decisions))
		for _, d := range decisions {
			batch[d.key] = d.review
		}
		return g.State.HookSession().Decide(batch)
	}

	changes := make([]trust.HookRecord, 0, len(decisions))
	for _, d := range decisions {
		rev := d.review
		rec := trust.HookRecord{Key: d.key, Review: &rev}
		if existing, ok := existingStore[d.key]; ok && existing.Enabled != nil {
			v := *existing.Enabled
			rec.Enabled = &v
		}
		changes = append(changes, rec)
	}
	return g.Store.SaveHooks(root, changes)
}

// Engine builds the dormant hook engine from the current catalog and overlays
// consent on every external entry: native entries keep their resolved settings
// and need no consent; unapproved, changed, declined or unavailable project
// code is inactive (or dispatchable-to-fail for a missing previously approved
// script).
func (g *HookGate) Engine(native []hooks.Native, targets func(string, json.RawMessage) ([]string, error)) (*hooks.Engine, error) {
	if g.Current == nil {
		return nil, errors.New("hook gate has no catalog source")
	}
	cat, err := g.Current(native)
	if err != nil {
		return nil, err
	}
	permanent, err := g.loadPermanent()
	if err != nil {
		return nil, err
	}
	entries := make([]hooks.Entry, 0, len(cat.Entries))
	for _, entry := range cat.Entries {
		if entry.Source == "builtin" {
			entries = append(entries, entry)
			continue
		}
		baseActive := entry.Active
		ev := g.evaluateEntry(entry, baseActive, permanent)
		entry.Active = baseActive && ev.dispatchable
		if baseActive && !entry.Active {
			if ev.inspectErr != nil {
				entry.Reason = ev.inspectErr.Error()
			} else {
				switch ev.status {
				case HookStatusPending:
					entry.Reason = "needs approval"
				case HookStatusChanged:
					entry.Reason = "changed since approval; needs approval"
				case HookStatusDeclined:
					entry.Reason = "declined"
				default:
					entry.Reason = ev.status
				}
			}
		} else if entry.Active && ev.status == HookStatusUnavailable {
			entry.Reason = "script unavailable"
		}
		entries = append(entries, entry)
	}
	cat.Entries = entries
	return &hooks.Engine{
		Catalog:  cat,
		Native:   native,
		Executor: g,
		Targets:  targets,
	}, nil
}

type hookByteCounter struct {
	mu sync.Mutex
	n  int
}

func (c *hookByteCounter) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n += len(p)
	return len(p), nil
}

func (c *hookByteCounter) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n
}

// Run executes one approved external hook. It re-reviews the entry, verifies
// current trust and the exact catalog entry, admits the exact shell.run call
// through policy without fabricating approval, and runs it through the
// required sandbox backend.
func (g *HookGate) Run(ctx context.Context, entry hooks.Entry, input []byte) (hooks.Execution, error) {
	if entry.Source == "builtin" {
		return hooks.Execution{}, errors.New("hook gate does not execute native hooks")
	}
	if g.Current == nil {
		return hooks.Execution{}, errors.New("hook gate has no catalog source")
	}
	cat, err := g.Current(nil)
	if err != nil {
		return hooks.Execution{}, err
	}
	var fresh *hooks.Entry
	for i := range cat.Entries {
		e := &cat.Entries[i]
		if e.Source == entry.Source && e.ID == entry.ID {
			fresh = e
			break
		}
	}
	if fresh == nil {
		return hooks.Execution{}, hooks.ErrInactive
	}
	if fresh.Fingerprint != entry.Fingerprint {
		return hooks.Execution{}, hooks.ErrInactive
	}
	permanent, err := g.loadPermanent()
	if err != nil {
		return hooks.Execution{}, err
	}
	ev := g.evaluateEntry(*fresh, fresh.Active, permanent)
	// Recheck current trust for project code.
	projectCode := fresh.Source == "project" || ev.projectRef || ev.review.Script != "" || (ev.hasPrevious && ev.previous.Script != "")
	if projectCode {
		if g.State != nil {
			if !g.State.Trusted() {
				return hooks.Execution{}, hooks.ErrInactive
			}
		} else if !g.projectStoreTrusted() {
			return hooks.Execution{}, hooks.ErrInactive
		}
		if g.Store != nil {
			st, err := trust.StatusFor(g.Store, g.identityRoot())
			if err != nil {
				return hooks.Execution{}, err
			}
			// A stored trust record whose reviewed revision no longer matches
			// the project's current revision is stale consent, even when the
			// session's own trust flag has not yet caught up.
			if st.Reviewed != "" && st.Fingerprint != st.Reviewed {
				return hooks.Execution{}, hooks.ErrInactive
			}
		}
	}
	if ev.inspectErr != nil {
		if !ev.dispatchable || ev.status != HookStatusUnavailable {
			return hooks.Execution{}, hooks.ErrInactive
		}
		// A previously approved script became unresolvable. Report it as an
		// execution failure so the entry's failure policy applies; never run
		// the replaced path under old consent.
		return hooks.Execution{}, fmt.Errorf("hook script unavailable: %s", redact.Secrets(ev.inspectErr.Error()))
	}
	if !fresh.Active && !ev.dispatchable {
		return hooks.Execution{}, hooks.ErrInactive
	}
	if ev.status != HookStatusApproved && ev.status != HookStatusUnavailable {
		return hooks.Execution{}, hooks.ErrInactive
	}
	if !ev.dispatchable {
		return hooks.Execution{}, hooks.ErrInactive
	}
	if ev.review.Script != "" && ev.bytes == nil {
		return hooks.Execution{}, fmt.Errorf("hook script unavailable: %s", ev.review.Script)
	}

	execRoot := g.execRoot()
	projectRoot := g.identityRoot()
	dir := hookExecDir(execRoot, projectRoot, *fresh)
	command := fresh.Definition.Command
	// The reviewed script lives under the identity root, but a worktree-bound
	// session executes in the active workspace. Resolve the command's relative
	// script operand against the execution directory so script pinning matches
	// the operand the backend resolves there; the pinned bytes are still the
	// reviewed project script contents.
	script := ev.review.Script
	if script != "" {
		if resolved, _, err := findHookScript(dir, dir, command); err == nil && resolved != "" {
			script = resolved
		}
	}
	if g.Authorizer == nil {
		return hooks.Execution{}, errors.New("hook policy authorizer unavailable")
	}
	facts := policy.ShellInput{
		Command:       command,
		Dir:           dir,
		WorkspaceRoot: execRoot,
		HomeDir:       os.Getenv("HOME"),
		ScratchRoots:  []string{os.TempDir()},
	}
	call := policy.Call{
		InvocationID: "hook:" + fresh.Source + ":" + fresh.ID,
		ToolName:     "shell.run",
		Shell:        &facts,
		EffectKey:    ev.review.Fingerprint,
	}
	auth, _, err := g.Authorizer.Evaluate(ctx, call)
	if err != nil {
		return hooks.Execution{}, fmt.Errorf("hook policy evaluation failed: %s", redact.Secrets(err.Error()))
	}
	admitCtx := policy.WithAuthorization(ctx, auth)
	admission, err := g.Authorizer.BeginTool(admitCtx, call)
	if err != nil {
		return hooks.Execution{}, fmt.Errorf("hook denied by policy: %s", redact.Secrets(err.Error()))
	}
	defer admission.Release()
	if admission.Contained() {
		return hooks.Execution{}, errors.New("hook execution cannot be contained")
	}
	if err := admission.Commit(); err != nil {
		return hooks.Execution{}, fmt.Errorf("hook admission failed: %s", redact.Secrets(err.Error()))
	}

	env := hookEnvironment()
	stdout := &hookByteCounter{}
	stderr := &hookByteCounter{}
	res, runErr := sandbox.RunHook(ctx, g.Backend, sandbox.HookRequest{
		Command:         command,
		Dir:             dir,
		RequiredBackend: g.RequiredBackend,
		Script:          script,
		ScriptBytes:     ev.bytes,
		Input:           input,
		Environment:     env,
		Stdout:          stdout,
		Stderr:          stderr,
	})
	exitCode := res.ExitCode
	ex := hooks.Execution{
		Stdout:         []byte(res.Stdout),
		Stderr:         []byte(res.Stderr),
		StdoutOverflow: stdout.count() > 65536,
		StderrOverflow: stderr.count() > 65536,
		ExitCode:       &exitCode,
	}
	if runErr != nil {
		return ex, fmt.Errorf("%s", redact.Secrets(runErr.Error()))
	}
	return ex, nil
}

func (g *HookGate) projectStoreTrusted() bool {
	if g.Store == nil {
		return false
	}
	st, err := trust.StatusFor(g.Store, g.identityRoot())
	return err == nil && st.Trusted
}

// hookEnvironment builds the explicit sanitized environment hooks receive:
// the safe host allowlist with the trusted host PATH.
func hookEnvironment() []string {
	env := envutil.AllowList(os.Environ())
	if path, ok := os.LookupEnv("PATH"); ok && path != "" {
		env = envutil.Set(env, "PATH", path)
	} else {
		env = envutil.Set(env, "PATH", "/usr/local/bin:/usr/bin:/bin")
	}
	return env
}

// currentHookCatalog resolves the live global/project hook layers, personal
// overrides and trust for one gate, then calls hooks.Resolve with the supplied
// native registrations. An unreadable layer or decision store is an error, not
// a silent default approval.
func currentHookCatalog(gate *HookGate, homeDir string, native []hooks.Native) (hooks.Catalog, error) {
	root := gate.identityRoot()
	trusted := false
	if gate.State != nil {
		trusted = gate.State.Trusted()
	}
	layers, err := config.LoadSessionLayers(homeDir, root, trusted)
	if err != nil {
		return hooks.Catalog{}, err
	}
	hookLayers := append([]config.HookLayer(nil), layers.Merged.Hooks.Layers...)
	if gate.RouteGate != nil {
		if routeGate := gate.RouteGate(); routeGate != nil {
			v := *routeGate
			// The resolved route preference is the legacy per-model gate: it
			// beats the file-level legacy verification_gate, while explicit
			// new [hooks.builtin] settings still win in hooks.Resolve.
			for i := range hookLayers {
				if hookLayers[i].Source == "project" {
					hookLayers[i].VerificationGate = nil
				}
			}
			replaced := false
			for i := range hookLayers {
				if hookLayers[i].Source == "global" {
					hookLayers[i].VerificationGate = &v
					replaced = true
					break
				}
			}
			if !replaced {
				hookLayers = append(hookLayers, config.HookLayer{Source: "global", VerificationGate: &v})
			}
		}
	}
	personal := map[hooks.Key]bool{}
	if gate.Store != nil {
		records, err := gate.Store.Hooks(root)
		if err != nil {
			return hooks.Catalog{}, err
		}
		for _, rec := range records {
			if rec.Enabled != nil {
				personal[hooks.Key{Source: rec.Key.Source, ID: rec.Key.ID}] = *rec.Enabled
			}
		}
	}
	return hooks.Resolve(hookLayers, native, personal, trusted, root, root), nil
}
