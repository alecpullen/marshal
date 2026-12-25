//go:build linux

package sandbox

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"marshal/internal/tools/native"
)

// containProbeTimeout bounds the one readiness probe CanContain runs.
const containProbeTimeout = 5 * time.Second

// CanContain tries the throwaway sandbox once on workspace and remembers the
// answer for the life of the runner. Off Linux, or without bwrap on the path,
// the answer is false.
func (r *Restricted) CanContain(workspace string) bool {
	r.containMu.Lock()
	defer r.containMu.Unlock()
	if r.containChecked {
		return r.containOK
	}
	r.containChecked = true

	path, err := exec.LookPath("bwrap")
	if err != nil {
		return false
	}
	home := homeDir()
	plan := throwawayPlan{
		Dir:       workspace,
		Workspace: workspace,
		Home:      home,
		Hide:      defaultHide(home),
		Sockets:   currentSockets(),
		Packages:  packageMounts(workspace),
	}
	args := throwawayArgs(plan)
	shell := shellCommand("true")
	args = append(args, shell.Args...)

	ctx, cancel := context.WithTimeout(context.Background(), containProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = dropThrowawayEnv(os.Environ())
	if workspace != "" {
		cmd.Dir = workspace
	}
	configureProcessGroup(cmd)
	if err := cmd.Run(); err == nil && ctx.Err() == nil {
		r.containOK = true
		r.bwrapPath = path
	}
	return r.containOK
}

// bwrapPathFor returns the bubblewrap binary an earlier successful probe
// pinned.
func (r *Restricted) bwrapPathFor() string {
	r.containMu.Lock()
	defer r.containMu.Unlock()
	return r.bwrapPath
}

// runContained executes one command in the throwaway sandbox: a read-only
// disk with a throwaway overlay for the checkout and the home folder, no
// network and no view of other processes (B3, B4). It never falls back to an
// uncontained run: a runner that cannot contain answers ErrCannotContain.
func (r *Restricted) runContained(ctx context.Context, req native.CommandRequest) (native.CommandResult, error) {
	if req.Contain == nil {
		return native.CommandResult{}, native.ErrCannotContain
	}
	if !r.CanContain(req.Contain.Workspace) {
		return native.CommandResult{}, native.ErrCannotContain
	}
	dir, err := resolveConfinedDir(req.Dir)
	if err != nil {
		return native.CommandResult{}, err
	}
	home := homeDir()
	plan := throwawayPlan{
		Dir:       dir,
		Workspace: req.Contain.Workspace,
		Home:      home,
		Keep:      req.Contain.Keep,
		Hide:      req.Contain.Hide,
		Sockets:   currentSockets(),
		Packages:  packageMounts(req.Contain.Workspace),
	}
	args := throwawayArgs(plan)
	shell := shellCommand(restrictedWrapCommand(req.Command, r.cfg))
	args = append(args, shell.Args...)

	cmd := exec.Command(r.bwrapPathFor(), args...)
	cmd.Dir = dir
	var env []string
	if req.Environment != nil {
		env = cloneEnvStrings(req.Environment)
	} else {
		env = r.buildEnv()
	}
	cmd.Env = dropThrowawayEnv(env)

	runCtx, cancel := runWithTimeout(ctx, req)
	defer cancel()

	caps := Capabilities{
		Backend:             "throwaway",
		ResourceLimits:      restrictedResourceLimitsSupported(),
		NetworkIsolation:    true,
		FilesystemIsolation: true,
	}
	return executeCommand(runCtx, cmd, req, metaFor(caps, r.cfg))
}

// socketPath returns the path column of one /proc/net/unix line. The first
// seven columns are separate fields and the path is the rest of the line, so
// spaces inside it are kept.
func socketPath(line string) string {
	rest := line
	for i := 0; i < 7; i++ {
		rest = strings.TrimLeft(rest, " \t")
		idx := strings.IndexAny(rest, " \t")
		if idx < 0 {
			return ""
		}
		rest = rest[idx:]
	}
	return strings.TrimLeft(rest, " \t")
}

// currentSockets returns the absolute paths of the local sockets that exist,
// read from /proc/net/unix. Abstract sockets (not file paths) are skipped.
func currentSockets() []string {
	raw, err := os.ReadFile("/proc/net/unix")
	if err != nil {
		return nil
	}
	seen := make(map[string]bool)
	var sockets []string
	for _, line := range strings.Split(string(raw), "\n") {
		path := socketPath(line)
		if !strings.HasPrefix(path, "/") || !filepath.IsAbs(path) || seen[path] {
			continue
		}
		if _, err := os.Stat(path); err != nil {
			continue
		}
		seen[path] = true
		sockets = append(sockets, path)
	}
	sort.Strings(sockets)
	return sockets
}
