package sandbox

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"marshal/internal/app/config"
)

// throwawayPlan is everything the throwaway sandbox command line depends on.
// throwawayArgs reads no state beyond these arguments, so the order of the
// mounts can be tested without starting bubblewrap.
type throwawayPlan struct {
	Dir, Workspace, Home string
	Keep, Hide, Sockets  []string
	Packages             []packageMount
}

type packageMount struct{ From, To string }

// throwawayHomePrivate are the home-relative folders a contained command must
// never see, even before Marshal's own data and config folders are hidden.
var throwawayHomePrivate = []string{
	".ssh",
	".gnupg",
	".config/gh",
	".local/share/keyrings",
}

// throwawayArgs is the bubblewrap command line before the command itself. It
// reads no state but its arguments, so its order can be tested. Later mounts
// sit on top of earlier ones: the hidden folders come before the workspace
// overlay, the workspace before the package mounts, and the kept folders last.
func throwawayArgs(p throwawayPlan) []string {
	args := []string{"--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc"}

	home := cleanAbs(p.Home)
	if home != "" && home != "/" {
		if resolved, ok := realDirNoLink(home); ok {
			args = append(args, "--overlay-src", resolved, "--tmp-overlay", resolved)
		}
	}

	args = append(args, "--tmpfs", "/run", "--tmpfs", "/tmp", "--tmpfs", "/var/tmp")

	hidden := make([]string, 0, len(p.Hide)+len(throwawayHomePrivate))
	// hiddenPaths also carries the folder's own path when it is a symbolic
	// link, so a socket reported under the link counts as under a hidden
	// folder.
	hiddenPaths := make([]string, 0, 2*(len(p.Hide)+len(throwawayHomePrivate)))
	addHidden := func(path string) {
		resolved, ok := hiddenDir(path)
		if !ok {
			return
		}
		if abs := cleanAbs(path); abs != "" {
			hiddenPaths = append(hiddenPaths, abs)
		}
		if containsPath(hidden, resolved) {
			return
		}
		hidden = append(hidden, resolved)
		hiddenPaths = append(hiddenPaths, resolved)
	}
	for _, h := range p.Hide {
		addHidden(h)
	}
	if home != "" && home != "/" {
		for _, rel := range throwawayHomePrivate {
			addHidden(filepath.Join(home, rel))
		}
	}
	for _, h := range hidden {
		args = append(args, "--tmpfs", h)
	}

	for _, socket := range p.Sockets {
		if !filepath.IsAbs(socket) {
			continue
		}
		clean := filepath.Clean(socket)
		underHidden := false
		for _, h := range hiddenPaths {
			if pathWithin(clean, h) {
				underHidden = true
				break
			}
		}
		if underHidden {
			continue
		}
		args = append(args, "--ro-bind", "/dev/null", clean)
	}

	if workspace, ok := realDirNoLink(p.Workspace); ok {
		args = append(args, "--overlay-src", workspace, "--tmp-overlay", workspace)
	}
	for _, mount := range p.Packages {
		from, ok := realDirNoLink(mount.From)
		if !ok || !filepath.IsAbs(mount.To) {
			continue
		}
		args = append(args, "--overlay-src", from, "--tmp-overlay", filepath.Clean(mount.To))
	}

	kept := make([]string, 0, len(p.Keep))
	for _, k := range p.Keep {
		dir, ok := keepAllowed(k, p.Workspace, home)
		if !ok || containsPath(kept, dir) {
			continue
		}
		kept = append(kept, dir)
		args = append(args, "--bind", dir, dir)
	}

	dir := p.Dir
	if dir == "" {
		dir = p.Workspace
	}
	args = append(args,
		"--unshare-net", "--unshare-pid", "--unshare-ipc",
		"--new-session", "--die-with-parent", "--chdir", dir,
	)
	return args
}

// keepAllowed reports whether a keep folder may be bound through to the
// session: a real directory that is neither the workspace, the home folder, /
// or /tmp nor holds any of them, and one reached through no link.
func keepAllowed(raw, workspace, home string) (string, bool) {
	abs, ok := realDirNoLink(raw)
	if !ok {
		return "", false
	}
	protected := []string{"/", "/tmp"}
	if workspace != "" {
		if ws, ok := realDirNoLink(workspace); ok {
			protected = append(protected, ws)
		} else if clean := cleanAbs(workspace); clean != "" {
			protected = append(protected, clean)
		}
	}
	if home != "" {
		if clean := cleanAbs(home); clean != "" {
			protected = append(protected, clean)
		}
	}
	for _, p := range protected {
		if abs == p || isAncestorDir(abs, p) {
			return "", false
		}
	}
	return abs, true
}

func cleanAbs(path string) string {
	if strings.TrimSpace(path) == "" {
		return ""
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	return filepath.Clean(abs)
}

// realDirNoLink returns path's cleaned absolute form when it is an existing
// directory that is not reached through a symbolic link at any component.
func realDirNoLink(path string) (string, bool) {
	abs := cleanAbs(path)
	if abs == "" {
		return "", false
	}
	info, err := os.Lstat(abs)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", false
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil || filepath.Clean(resolved) != abs {
		return "", false
	}
	return abs, true
}

// hiddenDir returns the directory a hidden folder refers to. A symbolic link
// is followed, so a dotfile-managed ~/.ssh (or a linked data folder) hides its
// real target rather than being silently left exposed (B4).
func hiddenDir(path string) (string, bool) {
	abs := cleanAbs(path)
	if abs == "" {
		return "", false
	}
	if _, err := os.Lstat(abs); err != nil {
		return "", false
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", false
	}
	resolved = filepath.Clean(resolved)
	if resolved == "/" {
		return "", false
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return "", false
	}
	return resolved, true
}

func containsPath(list []string, path string) bool {
	for _, item := range list {
		if item == path {
			return true
		}
	}
	return false
}

func pathWithin(path, dir string) bool {
	if path == dir {
		return true
	}
	if dir == "/" {
		return filepath.IsAbs(path)
	}
	return strings.HasPrefix(path, dir+string(filepath.Separator))
}

func isAncestorDir(dir, target string) bool {
	if dir == target {
		return false
	}
	if dir == "/" {
		return filepath.IsAbs(target)
	}
	return strings.HasPrefix(target, dir+string(filepath.Separator))
}

// dropThrowawayEnv removes the variables that would let a contained command
// reach a live local service from the inherited environment.
func dropThrowawayEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		key, _, _ := strings.Cut(kv, "=")
		switch key {
		case "SSH_AUTH_SOCK", "DBUS_SESSION_BUS_ADDRESS", "XDG_RUNTIME_DIR":
			continue
		}
		out = append(out, kv)
	}
	return out
}

// defaultHide is Marshal's own data and config folders, as internal/app
// resolves them, for the readiness probe that runs without a caller.
func defaultHide(home string) []string {
	if home == "" {
		return nil
	}
	return []string{config.DataDir(home), config.UserDir(home)}
}

// packageMounts pairs each node_modules the implementer's checkout has with
// its place in workspace (B8). It reads the implementer path from the file
// marshal-packages in workspace's git directory. Any doubt means no mount.
func packageMounts(workspace string) []packageMount {
	workspace = cleanAbs(workspace)
	if workspace == "" {
		return nil
	}
	gitDir := checkoutGitDir(workspace)
	if gitDir == "" {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(gitDir, "marshal-packages"))
	if err != nil {
		return nil
	}
	other := cleanAbs(strings.TrimSpace(string(raw)))
	if other == "" || other == workspace {
		return nil
	}
	if info, err := os.Stat(other); err != nil || !info.IsDir() {
		return nil
	}
	wsFiles, ok := trackedFiles(workspace)
	if !ok {
		return nil
	}
	otherFiles, ok := trackedFiles(other)
	if !ok {
		return nil
	}
	folders := packageFolders(wsFiles)
	mounts := make([]packageMount, 0, len(folders))
	for _, rel := range folders {
		if len(mounts) >= 50 {
			break
		}
		if !trackedPath(otherFiles, pathInFolder(rel, "package.json")) {
			continue
		}
		to := filepath.Join(workspace, filepath.FromSlash(rel), "node_modules")
		from := filepath.Join(other, filepath.FromSlash(rel), "node_modules")
		if _, err := os.Lstat(to); !os.IsNotExist(err) {
			continue
		}
		info, err := os.Lstat(from)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if !packageLockfilesMatch(workspace, other, rel, wsFiles, otherFiles) {
			continue
		}
		mounts = append(mounts, packageMount{From: from, To: to})
	}
	return mounts
}

var packageLockNames = []string{"pnpm-lock.yaml", "package-lock.json", "yarn.lock", "bun.lock"}

func packageLockfilesMatch(workspace, other, rel string, wsFiles, otherFiles map[string]bool) bool {
	for _, name := range packageLockNames {
		key := pathInFolder(rel, name)
		inWS := trackedPath(wsFiles, key)
		inOther := trackedPath(otherFiles, key)
		if inWS != inOther {
			return false
		}
		if !inWS {
			continue
		}
		a, err := os.ReadFile(filepath.Join(workspace, filepath.FromSlash(key)))
		if err != nil {
			return false
		}
		b, err := os.ReadFile(filepath.Join(other, filepath.FromSlash(key)))
		if err != nil {
			return false
		}
		if !bytes.Equal(a, b) {
			return false
		}
	}
	return true
}

func trackedPath(files map[string]bool, key string) bool {
	return files[key]
}

// packageFolders returns the sorted folders with a tracked package.json.
func packageFolders(files map[string]bool) []string {
	seen := make(map[string]bool)
	var folders []string
	for path := range files {
		if path == "package.json" || strings.HasSuffix(path, "/package.json") {
			dir := filepath.ToSlash(filepath.Dir(path))
			if dir == "" {
				dir = "."
			}
			if !seen[dir] {
				seen[dir] = true
				folders = append(folders, dir)
			}
		}
	}
	sort.Strings(folders)
	return folders
}

func pathInFolder(rel, name string) string {
	if rel == "." || rel == "" {
		return name
	}
	return rel + "/" + name
}

// trackedFiles lists every file git tracks in dir, keyed by its slash path.
func trackedFiles(dir string) (map[string]bool, bool) {
	out, err := exec.Command("git", "-C", dir, "ls-files", "-z").Output()
	if err != nil {
		return nil, false
	}
	files := make(map[string]bool)
	for _, entry := range bytes.Split(out, []byte{0}) {
		if len(entry) == 0 {
			continue
		}
		files[filepath.ToSlash(string(entry))] = true
	}
	return files, true
}

// checkoutGitDir resolves the git directory of a checkout without invoking git:
// a directory .git, or a .git file naming the gitdir of a linked worktree.
func checkoutGitDir(workspace string) string {
	dotGit := filepath.Join(workspace, ".git")
	info, err := os.Stat(dotGit)
	if err != nil {
		return ""
	}
	if info.IsDir() {
		return dotGit
	}
	raw, err := os.ReadFile(dotGit)
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(string(raw))
	const prefix = "gitdir:"
	if !strings.HasPrefix(line, prefix) {
		return ""
	}
	target := strings.TrimSpace(strings.TrimPrefix(line, prefix))
	if target == "" {
		return ""
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(workspace, target)
	}
	target = filepath.Clean(target)
	if info, err := os.Stat(target); err != nil || !info.IsDir() {
		return ""
	}
	return target
}
