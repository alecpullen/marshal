package plugins

import (
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"strings"

	"marshal/internal/app/config"
)

// NormalizeSource converts a user-supplied source into a clone URL and a
// default plugin name. "github:owner/repo" expands to the HTTPS clone URL;
// every other form (full URL, local path) passes through unchanged, with
// the name derived from the basename minus any ".git" suffix.
func NormalizeSource(source string) (cloneURL, name string, err error) {
	if strings.HasPrefix(source, "github:") {
		repo := strings.TrimPrefix(source, "github:")
		parts := strings.Split(repo, "/")
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return "", "", fmt.Errorf("invalid source %q: want github:owner/repo", source)
		}
		return "https://github.com/" + repo + ".git", parts[1], nil
	}
	name = path.Base(filepath.ToSlash(strings.TrimSuffix(source, ".git")))
	if !ValidName(name) {
		return "", "", fmt.Errorf("cannot derive a plugin name from %q; pass --name", source)
	}
	return source, name, nil
}

// SplitSourceRef splits an inline "@ref" off a source. Only the github:
// shorthand supports inline refs; full URLs (which may legitimately
// contain "@", e.g. git@host:path) pass through untouched and callers
// should use the --ref flag for them.
func SplitSourceRef(arg string) (source, ref string, err error) {
	if !strings.HasPrefix(arg, "github:") {
		return arg, "", nil
	}
	i := strings.LastIndex(arg, "@")
	if i == -1 {
		return arg, "", nil
	}
	if i == len(arg)-1 {
		return "", "", fmt.Errorf("invalid source %q: empty ref after @", arg)
	}
	return arg[:i], arg[i+1:], nil
}

// ValidName reports whether name is safe to use as a single directory
// name in the plugin store.
func ValidName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	return !strings.ContainsAny(name, `/\`)
}

// ValidateCloneSource validates that a file:// clone source is contained
// within the workspace root, after resolving symlinks. Remote sources, and
// plain filesystem paths the user typed at a prompt, always pass: git handles
// remote URLs with its own transport security, and a plain path is a supported
// interactive install source (the user explicitly provides it, so installing
// from a directory outside the workspace is their choice).
//
// The file:// form is gated because it is the one that arrives from somewhere
// other than the user's own keystrokes (an ACP request, a config value): this
// prevents a malicious config or request from cloning arbitrary local paths
// (file:///etc/passwd) or a workspace-internal symlink pointing outside it.
//
// A source that is re-cloned without anyone typing it — a lockfile's
// entry.Source, which `plugin update` replays — needs the stricter
// ValidateLockedSource.
func ValidateCloneSource(source, workspaceRoot string) error {
	local, fromFileURL, err := localSourcePath(source)
	if err != nil {
		return err
	}
	if local == "" || !fromFileURL {
		return nil
	}
	return validateLocalContainment(local, workspaceRoot)
}

// ValidateLockedSource validates a clone source a lockfile names, which
// `plugin update` re-clones with nobody typing it. It is ValidateCloneSource
// plus containment for plain filesystem paths: a tampered lockfile must not be
// able to clone any directory on the disk (a private repository, a directory
// of secrets) into the plugin store, where the plugin is loaded and can run
// hooks. Local development and testing clone from a path inside the workspace.
func ValidateLockedSource(source, workspaceRoot string) error {
	local, _, err := localSourcePath(source)
	if err != nil {
		return err
	}
	if local == "" {
		return nil // a remote source; git owns its transport security
	}
	return validateLocalContainment(local, workspaceRoot)
}

// validateLocalContainment reports whether the local clone source local lies
// inside workspaceRoot, after resolving symlinks on both.
func validateLocalContainment(local, workspaceRoot string) error {
	// Make the path absolute (relative to the process cwd) so symlink
	// resolution and containment compare against a consistent base.
	abs, err := filepath.Abs(local)
	if err != nil {
		return fmt.Errorf("invalid local path %q: %w", local, err)
	}
	// Resolve symlinks on both the source and the workspace root so a
	// symlink inside the workspace pointing outside is caught, and so a
	// workspace root reached via a symlink compares consistently.
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		// The path may not exist yet (git clone will fail on it anyway);
		// fall back to the cleaned absolute path for the containment check.
		resolved = abs
	}
	wsAbs, err := filepath.Abs(workspaceRoot)
	if err != nil {
		return fmt.Errorf("invalid workspace root %q: %w", workspaceRoot, err)
	}
	wsResolved, err := filepath.EvalSymlinks(wsAbs)
	if err != nil {
		wsResolved = wsAbs
	}

	// Check containment: resolved must be inside wsResolved.
	rel, err := filepath.Rel(wsResolved, resolved)
	if err != nil {
		return fmt.Errorf("local source %q is outside the workspace root", local)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("local source %q is outside the workspace root", local)
	}
	return nil
}

// localSourcePath classifies a clone source: it returns the local filesystem
// path the source names, or "" when the source is remote (an https://, ssh://
// or git:// URL, the github: shorthand, or an scp-style git@host:path remote).
// fromFileURL reports that the path came from a file:// URL rather than from a
// plain path the user typed. A file:// URL naming a non-local host is an
// error: that is a remote file share, never a legitimate plugin source here.
func localSourcePath(source string) (path string, fromFileURL bool, err error) {
	u, err := url.Parse(source)
	if err != nil {
		// Malformed sources fail later in git clone; treat as remote so this
		// function never becomes the thing that rejects an unusual URL.
		return "", false, nil
	}
	switch strings.ToLower(u.Scheme) {
	case "":
		if isScpStyleRemote(source) {
			return "", false, nil
		}
		return source, false, nil
	case "file":
		// Only an empty host or "localhost" is a local file URL. A non-empty
		// host (file://attacker-host/path) is a remote file share and must be
		// rejected outright.
		if u.Host != "" && u.Host != "localhost" {
			return "", true, fmt.Errorf("file:// source %q has a non-local host %q", source, u.Host)
		}
		return u.Path, true, nil
	default:
		return "", false, nil
	}
}

// isScpStyleRemote reports whether a scheme-less source is git's scp-style
// remote ([user@]host:path) rather than a local path. A local path starts with
// a path prefix, or has a separator before any colon; a remote's host is the
// text before the first colon and contains no separator.
func isScpStyleRemote(source string) bool {
	if source == "" {
		return false
	}
	if strings.HasPrefix(source, "/") || strings.HasPrefix(source, "./") ||
		strings.HasPrefix(source, "../") || strings.HasPrefix(source, "~") {
		return false
	}
	colon := strings.IndexByte(source, ':')
	if colon <= 0 {
		return false
	}
	return !strings.ContainsAny(source[:colon], `/\`)
}

// GlobalStoreDir is where user-scope plugins are installed.
func GlobalStoreDir(home string) string {
	return filepath.Join(config.UserDir(home), "plugins")
}

// GlobalLockPath is the user-scope lockfile path.
func GlobalLockPath(home string) string {
	return filepath.Join(config.UserDir(home), "plugins-lock.json")
}

// ProjectStoreDir is where project-scope plugins are installed.
func ProjectStoreDir(work string) string {
	return filepath.Join(work, ".marshal", "plugins")
}

// ProjectLockPath is the project-scope lockfile path.
func ProjectLockPath(work string) string {
	return filepath.Join(work, ".marshal", "plugins-lock.json")
}
