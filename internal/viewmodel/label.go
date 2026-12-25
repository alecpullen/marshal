package viewmodel

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"marshal/internal/tools/registry"
)

// testCommand matches a shell command that runs a test suite, so its exit
// status is the tests' own.
var testCommand = regexp.MustCompile(`^(go|cargo|flutter|dart|npm|pnpm|yarn|make) (run )?test\b|^(python3? -m )?pytest\b|^(\./)?scripts/test\.sh\b`)

// WorkLabel says what a step's finished calls did, in at most two parts: "Ran
// tests, read 4 files". It is worked out from the calls alone and is never a
// headline. It is empty when the step has no finished call.
func WorkLabel(children []*Node) string {
	counts := map[workKind]int{}
	var order []workKind
	var testResults []string
	readTargets := map[string]bool{}
	imageTargets := map[string]bool{}
	editTargets := map[string]bool{}

	for _, c := range children {
		if c == nil {
			continue
		}
		for _, ev := range c.Tools {
			k := workKindOf(ev)
			switch k {
			case workRead:
				target := ToolTarget(ev)
				if readTargets[target] {
					continue
				}
				readTargets[target] = true
			case workImage:
				target := ToolTarget(ev)
				if imageTargets[target] {
					continue
				}
				imageTargets[target] = true
			case workEdit:
				target := ToolTarget(ev)
				if editTargets[target] {
					continue
				}
				editTargets[target] = true
			case workTests:
				testResults = append(testResults, testResult(ev))
			}
			if _, seen := counts[k]; !seen {
				order = append(order, k)
			}
			counts[k]++
		}
	}
	if len(order) == 0 {
		return ""
	}

	first := make(map[workKind]int, len(order))
	for i, k := range order {
		first[k] = i
	}
	ranked := append([]workKind(nil), order...)
	sort.SliceStable(ranked, func(i, j int) bool {
		a, b := ranked[i], ranked[j]
		if (a == workTests) != (b == workTests) {
			return a == workTests
		}
		if counts[a] != counts[b] {
			return counts[a] > counts[b]
		}
		return first[a] < first[b]
	})

	parts := []string{workWords(ranked[0], counts[ranked[0]], testResults)}
	if len(ranked) > 1 {
		parts = append(parts, lowerFirst(workWords(ranked[1], counts[ranked[1]], testResults)))
	}
	return strings.Join(parts, ", ")
}

// workKind is what one call counts as in a label.
type workKind int

const (
	workOther workKind = iota
	workRead
	workSearch
	workImage
	workEdit
	workChanges
	workTests
	workCommand
	workAgent
	workWeb
	workWait
)

// workKindOf classifies one finished call by its tool, and a shell call by its
// command.
func workKindOf(ev registry.AuditEvent) workKind {
	name := ev.ToolName
	switch {
	case name == "shell.run" || name == "shell.sudo" || name == "ext.execute":
		return shellWorkKind(ev)
	case name == "file.read" || name == "ext.read" || strings.HasPrefix(name, "lsp."):
		return workRead
	case name == "repo.search" || name == "codebase.search" || name == "codebase_search" ||
		name == "ext.search" || strings.HasPrefix(name, "symbols") || strings.HasPrefix(name, "search."):
		return workSearch
	case name == "image.view" || name == "image.capture" || name == "browser.screenshot":
		return workImage
	case name == "file.write" || name == "file.edit" || name == "file.write_patch" ||
		name == "ext.edit" || name == "ext.delete" || name == "ext.move" || strings.HasPrefix(name, "patch."):
		return workEdit
	case name == "git.diff" || name == "git.log" || name == "git.status" || name == "git.blame" ||
		name == "git.branches" || name == "git.show" || name == "git.search":
		return workChanges
	case name == "test.run":
		return workTests
	case name == "agent.await":
		return workWait
	case name == "agent.run":
		return workAgent
	case strings.HasPrefix(name, "web.") || strings.HasPrefix(name, "browser.") || name == "ext.fetch":
		return workWeb
	default:
		return workOther
	}
}

// shellWorkKind classifies a shell call by its command.
func shellWorkKind(ev registry.AuditEvent) workKind {
	cmd := shellCommand(ToolTarget(ev))
	if fields := strings.Fields(cmd); len(fields) >= 2 && fields[0] == "git" {
		switch fields[1] {
		case "diff", "log", "show", "status", "blame":
			return workChanges
		}
	}
	if testCommand.MatchString(cmd) {
		return workTests
	}
	return workCommand
}

// shellCommand is a command line without what stands before the program: leading
// "cd DIR &&" parts and NAME=value assignments.
func shellCommand(line string) string {
	for {
		line = strings.TrimSpace(line)
		if line == "" {
			return ""
		}
		if strings.HasPrefix(line, "cd ") || strings.HasPrefix(line, "cd\t") {
			if i := strings.Index(line, "&&"); i >= 0 {
				line = line[i+2:]
				continue
			}
		}
		end := strings.IndexAny(line, " \t")
		token := line
		if end >= 0 {
			token = line[:end]
		}
		if idx := strings.IndexByte(token, '='); idx > 0 && isAssignmentName(token[:idx]) {
			if end < 0 {
				return ""
			}
			line = line[end+1:]
			continue
		}
		return line
	}
}

// isAssignmentName reports whether s is a NAME in a NAME=value assignment.
func isAssignmentName(s string) bool {
	for i, r := range s {
		if i == 0 {
			if r != '_' && !unicode.IsLetter(r) {
				return false
			}
			continue
		}
		if r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return false
		}
	}
	return s != ""
}

// testResult is what a test call's exit status proves: "passed", "failed", or ""
// when the status may belong to another program, or there is none.
func testResult(ev registry.AuditEvent) string {
	if ev.CommandExitCode == nil {
		return ""
	}
	cmd := shellCommand(ToolTarget(ev))
	cmd = strings.ReplaceAll(cmd, "2>&1", "")
	if strings.ContainsAny(cmd, "|;&\n\r`") || strings.Contains(cmd, "$(") {
		return ""
	}
	if *ev.CommandExitCode == 0 {
		return "passed"
	}
	return "failed"
}

// workWords is one kind's label with the singular where n is 1.
func workWords(k workKind, n int, results []string) string {
	switch k {
	case workRead:
		if n == 1 {
			return "Read 1 file"
		}
		return fmt.Sprintf("Read %d files", n)
	case workSearch:
		if n == 1 {
			return "Searched"
		}
		return fmt.Sprintf("Searched %d times", n)
	case workImage:
		if n == 1 {
			return "Looked at 1 image"
		}
		return fmt.Sprintf("Looked at %d images", n)
	case workEdit:
		if n == 1 {
			return "Edited 1 file"
		}
		return fmt.Sprintf("Edited %d files", n)
	case workChanges:
		return "Read the changes"
	case workTests:
		anyFailed, allPassed := false, len(results) > 0
		for _, r := range results {
			if r == "failed" {
				anyFailed = true
			}
			if r != "passed" {
				allPassed = false
			}
		}
		switch {
		case anyFailed:
			return "Tests failed"
		case allPassed:
			return "Tests passed"
		default:
			return "Ran tests"
		}
	case workCommand:
		if n == 1 {
			return "Ran 1 command"
		}
		return fmt.Sprintf("Ran %d commands", n)
	case workAgent:
		if n == 1 {
			return "Started 1 agent"
		}
		return fmt.Sprintf("Started %d agents", n)
	case workWeb:
		if n == 1 {
			return "Read 1 page"
		}
		return fmt.Sprintf("Read %d pages", n)
	case workWait:
		return "Waited"
	default:
		if n == 1 {
			return "Used 1 tool"
		}
		return fmt.Sprintf("Used %d tools", n)
	}
}

// lowerFirst lower-cases the first rune of s, so a second label part starts
// with a lower-case letter.
func lowerFirst(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError && size == 0 {
		return s
	}
	return string(unicode.ToLower(r)) + s[size:]
}
