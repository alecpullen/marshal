package bridge

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// workspaceDirFor is the host directory bind-mounted at /work for one agent.
func workspaceDirFor(stateDir, agentID string) string {
	return filepath.Join(stateDir, "work", agentID)
}

// PrepareTree creates one agent's working tree from the shared mirror
// and returns its path.
//
// The clone source is the LOCAL MIRROR, never the remote URL. Two
// reasons: on the same filesystem git hardlinks the object store, so the
// second agent on a repo is nearly free; and a credential-bearing URL is
// never written into .git/config, which lives inside the agent's
// workspace where the agent can read it.
//
// The remote is repointed at the real URL afterwards so that S2b can push
// without the agent tree depending on a server-internal path.
//
// PrepareTree takes no credential: its only remote is the local mirror,
// which needs none. Authentication happens in EnsureMirror.
func (g *gitRunner) PrepareTree(stateDir, agentID, mirror, url, ref string) (string, error) {
	dir := workspaceDirFor(stateDir, agentID)
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return "", fmt.Errorf("create workspace parent: %w", err)
	}
	// A leftover tree from a previous generation would be checked out at
	// the wrong ref and silently reused.
	if err := os.RemoveAll(dir); err != nil {
		return "", fmt.Errorf("clear stale workspace: %w", err)
	}
	return g.cloneTree(dir, mirror, url, ref, false)
}

// PrepareTreeIn is PrepareTree into a directory a running container has
// already mounted, as a warm-pool container has. The directory itself is
// kept (removing it would orphan the mount) and only its contents are
// replaced.
func (g *gitRunner) PrepareTreeIn(dir, mirror, url, ref string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create workspace: %w", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("read workspace: %w", err)
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return "", fmt.Errorf("clear stale workspace: %w", err)
		}
	}
	return g.cloneTree(dir, mirror, url, ref, true)
}

// validateGitRef rejects a ref git would read as one of its own options, or as
// something other than the single ref the caller meant. SpawnRequest.Ref comes
// from the Studio and from an agent's own request, so it is untrusted: a
// leading "-" turns it into a flag (-f, --upload-pack=..., --output=...), ".."
// turns one ref into a range of commits, and whitespace or a control character
// splits it into more arguments than the caller wrote.
func validateGitRef(ref string) error {
	if ref == "" {
		return errors.New("ref is required")
	}
	if strings.HasPrefix(ref, "-") {
		return errors.New(`ref must not start with "-"`)
	}
	if strings.HasSuffix(ref, "/") {
		return errors.New(`ref must not end with "/"`)
	}
	for _, r := range ref {
		switch {
		case r < 0x20 || r == 0x7f:
			return errors.New("ref must not contain control characters")
		case unicode.IsSpace(r):
			return errors.New("ref must not contain whitespace")
		}
	}
	if strings.Contains(ref, "..") {
		return errors.New(`ref must not contain ".."`)
	}
	if strings.Contains(ref, "@{") {
		return errors.New(`ref must not contain "@{"`)
	}
	return nil
}

// cloneTree clones the mirror into an empty dir and checks out ref. It
// removes dir's contents on failure, and dir itself unless keepDir.
func (g *gitRunner) cloneTree(dir, mirror, url, ref string, keepDir bool) (string, error) {
	if ref != "" {
		// Checked here as well as at the request boundary: the checkout below
		// passes ref as an argument, and this is the last place that knows it
		// is one argument and not a flag.
		if err := validateGitRef(ref); err != nil {
			return "", fmt.Errorf("checkout: %w", err)
		}
	}
	clean := func() {
		if entries, err := os.ReadDir(dir); err == nil {
			for _, e := range entries {
				_ = os.RemoveAll(filepath.Join(dir, e.Name()))
			}
		}
		if !keepDir {
			_ = os.Remove(dir)
		}
	}
	// No credential needed: the source is a local path.
	if _, err := g.run("", Credential{Kind: "none"}, "clone", mirror, dir); err != nil {
		clean()
		return "", fmt.Errorf("create workspace: %w", err)
	}
	if _, err := g.run(dir, Credential{Kind: "none"}, "remote", "set-url", "origin", url); err != nil {
		clean()
		return "", fmt.Errorf("repoint origin: %w", err)
	}
	if ref != "" {
		if _, err := g.run(dir, Credential{Kind: "none"}, "checkout", ref); err != nil {
			clean()
			return "", fmt.Errorf("checkout %s: %w", ref, err)
		}
	}
	if err := g.excludeMarshalDir(dir); err != nil {
		clean()
		return "", fmt.Errorf("exclude .marshal: %w", err)
	}
	return dir, nil
}

// attachFactoryBranch seats a new Factory checkout on its recorded commit
// before the runtime can see it. A local branch that already exists must name
// that same commit.
func (g *gitRunner) attachFactoryBranch(ctx context.Context, dir, branch, head string) error {
	current, err := g.factoryBranchHead(ctx, dir, branch)
	if err != nil {
		return err
	}
	if current != "" && current != head {
		return fmt.Errorf("factory: local delivery branch points to a different commit")
	}
	args := []string{"switch", "--no-guess", "--no-overwrite-ignore", branch}
	if current == "" {
		args = []string{"switch", "--no-track", "--no-overwrite-ignore", "-c", branch, head}
	}
	if _, err := g.runCtx(ctx, dir, Credential{}, args...); err != nil {
		return fmt.Errorf("factory: attach delivery branch: %w", err)
	}
	got, err := g.runCtx(ctx, dir, Credential{}, "rev-parse", "HEAD")
	if err != nil || strings.TrimSpace(string(got)) != head {
		return fmt.Errorf("factory: delivery branch changed during checkout")
	}
	return nil
}

func (g *gitRunner) factoryBranchHead(ctx context.Context, dir, branch string) (string, error) {
	out, err := g.runCtx(ctx, dir, Credential{}, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	if isGitExit(err, 1) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("factory: local delivery branch could not be read: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// excludeMarshalDir keeps the .marshal/ a session writes out of the checkout's
// status without editing the repository's own tracked .gitignore (Decision 5):
// the ignore lives in .git/info/exclude, which git never commits.
//
// It writes nothing when the repository already ignores
// .marshal/config.toml. Excluding the directory would override a repository's
// own "!.marshal/skills/" rule, because git cannot re-include a path beneath an
// excluded directory; such a repository keeps its skills tracked and visible.
func (g *gitRunner) excludeMarshalDir(dir string) error {
	if _, err := g.run(dir, Credential{Kind: "none"}, "check-ignore", "-q", "--no-index", ".marshal/config.toml"); err == nil {
		return nil
	}
	path := filepath.Join(dir, ".git", "info", "exclude")
	body, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	rule := ".marshal/\n"
	if len(body) > 0 && !strings.HasSuffix(string(body), "\n") {
		rule = "\n" + rule
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, append(body, rule...), 0o644)
}

// RemoveTree deletes one agent's working tree. The shared mirror is left
// alone — other agents depend on it.
func (g *gitRunner) RemoveTree(stateDir, agentID string) error {
	// The project record beside the tree describes a checkout that is going
	// away; a stale pairing must not outlive it.
	forgetAgentProject(stateDir, agentID)
	return os.RemoveAll(workspaceDirFor(stateDir, agentID))
}
