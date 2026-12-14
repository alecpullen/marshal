package permissions

import (
	"path"
	"strings"
)

type Action string

const (
	ActionAllow Action = "allow"
	ActionAsk   Action = "ask"
	ActionDeny  Action = "deny"
)

type Rule struct {
	Permission string
	Pattern    string
	Action     Action
}

var SafeCommands = []Rule{
	{Permission: "shell", Pattern: "ls", Action: ActionAllow},
	{Permission: "shell", Pattern: "pwd", Action: ActionAllow},
	{Permission: "shell", Pattern: "date", Action: ActionAllow},
	{Permission: "shell", Pattern: "uname", Action: ActionAllow},
	{Permission: "shell", Pattern: "wc", Action: ActionAllow},
	{Permission: "shell", Pattern: "cat", Action: ActionAllow},
	{Permission: "shell", Pattern: "echo", Action: ActionAllow},
	{Permission: "shell", Pattern: "true", Action: ActionAllow},
}

func Matches(pattern, subject string) bool {
	if pattern == subject {
		return true
	}
	if strings.Contains(pattern, "/") {
		return matchPath(pattern, subject)
	}
	return matchGlob(pattern, subject)
}

// MatchSubject matches one rule pattern against the subject it is evaluated
// for, choosing the matcher the permission's subject belongs to. Shell
// permissions carry command lines; everything else carries paths (or URLs).
// Keeping the choice here is what lets shell rules keep their whole-command
// prefix semantics while file rules stay segment-strict.
func MatchSubject(permission, pattern, subject string) bool {
	if isShellPermission(permission) {
		return matchCommand(pattern, subject)
	}
	return Matches(pattern, subject)
}

// isShellPermission reports whether p names the shell tool or one of the two
// faces the agent exposes for it.
func isShellPermission(p string) bool {
	return p == "shell" || p == "shell.run" || p == "test.run" || p == "shell.*"
}

// matchGlob matches a path-like subject against a pattern. A single '*' matches
// within one segment and never spans '/'; only '**' crosses separators, which
// is why a pattern containing '**' is handed to the segment matcher.
//
// There is deliberately no "pattern ends with '*'" prefix fallback: it made a
// bare '*' match every nested path, so a rule naming one file could be
// satisfied by something it never mentioned.
func matchGlob(pattern, subject string) bool {
	if !strings.Contains(pattern, "*") {
		return pattern == subject
	}
	if strings.Contains(pattern, "**") {
		return matchPath(pattern, subject)
	}
	ok, err := path.Match(pattern, subject)
	return err == nil && ok
}

// matchCommand matches a shell command against a rule pattern. A command line
// is not a path: its arguments routinely contain '/', so a trailing '*' is a
// prefix over the whole command and an `rm *` deny still governs
// `rm -rf /tmp/x`. Without that, every shell rule written for a command taking
// a path argument silently stopped applying.
func matchCommand(pattern, subject string) bool {
	if !strings.Contains(pattern, "*") {
		return pattern == subject
	}
	if strings.Contains(pattern, "**") {
		return matchPath(pattern, subject)
	}
	ok, err := path.Match(pattern, subject)
	if err != nil {
		return false
	}
	if ok {
		return true
	}
	if strings.HasSuffix(pattern, "*") {
		return strings.HasPrefix(subject, strings.TrimSuffix(pattern, "*"))
	}
	return false
}

func matchPath(pattern, subject string) bool {
	patSegs := strings.Split(pattern, "/")
	subSegs := strings.Split(subject, "/")
	return matchSegments(patSegs, subSegs)
}

func matchSegments(pat, sub []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			if len(pat) == 1 {
				return true
			}
			for i := 0; i <= len(sub); i++ {
				if matchSegments(pat[1:], sub[i:]) {
					return true
				}
			}
			return false
		}
		if len(sub) == 0 {
			return false
		}
		ok, err := path.Match(pat[0], sub[0])
		if err != nil || !ok {
			return false
		}
		pat = pat[1:]
		sub = sub[1:]
	}
	return len(sub) == 0
}

func PermissionForTool(toolName string) string {
	switch toolName {
	case "shell.run", "test.run":
		return "shell"
	case "file.write_patch", "file.edit":
		return "file.edit"
	default:
		return toolName
	}
}

func Evaluate(rules []Rule, permissionName, subject string) (Action, bool) {
	var matched Action
	found := false
	for _, r := range rules {
		if !permissionMatches(r.Permission, permissionName) {
			continue
		}
		if MatchSubject(permissionName, r.Pattern, subject) {
			matched = r.Action
			found = true
		}
	}
	return matched, found
}

// PermissionMatches reports whether a rule's permission name governs a tool's
// permission name, using the same relation permissionMatches implements.
func PermissionMatches(rulePermission, toolPermission string) bool {
	return permissionMatches(rulePermission, toolPermission)
}

func permissionMatches(rulePermission, toolPermission string) bool {
	if rulePermission == toolPermission {
		return true
	}
	// A rule written for either face of the shell tool governs the normalized
	// "shell" permission the policy engine evaluates. Without this a
	// `deny shell.run "rm *"` rule never applied: shell.run and test.run are
	// evaluated as "shell", so the rule's permission named nothing that was
	// ever checked.
	if isShellPermission(rulePermission) && toolPermission == "shell" {
		return true
	}
	if rulePermission == "shell" && isShellPermission(toolPermission) {
		return true
	}
	// Legacy alias: rules written for the retired model-facing
	// file.write_patch tool keep governing its successor, in either direction.
	if (rulePermission == "file.write_patch" && toolPermission == "file.edit") ||
		(rulePermission == "file.edit" && toolPermission == "file.write_patch") {
		return true
	}
	if strings.HasSuffix(rulePermission, ".*") {
		prefix := strings.TrimSuffix(rulePermission, ".*")
		return strings.HasPrefix(toolPermission, prefix+".")
	}
	return false
}
