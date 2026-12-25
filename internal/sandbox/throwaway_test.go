package sandbox

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"marshal/internal/tools/native"
)

func requireThrowaway(t *testing.T, workspace string) *Restricted {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the throwaway sandbox needs Linux with bubblewrap")
	}
	r := newRestricted(Config{Backend: "restricted"}, nil)
	if !r.CanContain(workspace) {
		t.Skip("bubblewrap is not available here")
	}
	return r
}

func TestThrowawayArgsOrder(t *testing.T) {
	home := t.TempDir()
	workspace := t.TempDir()
	hide := t.TempDir()
	keep := t.TempDir()
	pkgFrom := t.TempDir()
	pkgTo := filepath.Join(workspace, "node_modules")
	socket := filepath.Join(t.TempDir(), "srv.sock")

	plan := throwawayPlan{
		Dir:       workspace,
		Workspace: workspace,
		Home:      home,
		Keep:      []string{keep},
		Hide:      []string{hide},
		Sockets:   []string{socket},
		Packages:  []packageMount{{From: pkgFrom, To: pkgTo}},
	}
	got := throwawayArgs(plan)
	want := []string{
		"--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc",
		"--overlay-src", home, "--tmp-overlay", home,
		"--tmpfs", "/run", "--tmpfs", "/tmp", "--tmpfs", "/var/tmp",
		"--tmpfs", hide,
		"--ro-bind", "/dev/null", socket,
		"--overlay-src", workspace, "--tmp-overlay", workspace,
		"--overlay-src", pkgFrom, "--tmp-overlay", pkgTo,
		"--bind", keep, keep,
		"--unshare-net", "--unshare-pid", "--unshare-ipc",
		"--new-session", "--die-with-parent", "--chdir", workspace,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("throwawayArgs =\n %v\nwant\n %v", got, want)
	}
}

func TestThrowawayLeavesOutLinks(t *testing.T) {
	home := t.TempDir()
	workspace := t.TempDir()
	target := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	keepLink := filepath.Join(t.TempDir(), "keep-link")
	if err := os.Symlink(target, keepLink); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "missing")
	plan := throwawayPlan{
		Dir:       workspace,
		Workspace: workspace,
		Home:      home,
		Hide:      []string{link, missing},
		Keep:      []string{keepLink},
	}
	joined := strings.Join(throwawayArgs(plan), " ")
	for _, unwanted := range []string{link, keepLink, missing} {
		if strings.Contains(joined, unwanted) {
			t.Fatalf("the argument list carries %q: %s", unwanted, joined)
		}
	}
}

// TestThrowawayHidesLinkedHiddenFolder: a dotfile-managed ~/.ssh is a symbolic
// link, and the folder it points at is hidden rather than left exposed (B4).
func TestThrowawayHidesLinkedHiddenFolder(t *testing.T) {
	home := t.TempDir()
	workspace := t.TempDir()
	target := filepath.Join(home, "dotfiles", "ssh")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(home, ".ssh")); err != nil {
		t.Fatal(err)
	}
	args := throwawayArgs(throwawayPlan{Dir: workspace, Workspace: workspace, Home: home})
	hides := false
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--tmpfs" && args[i+1] == target {
			hides = true
			break
		}
	}
	if !hides {
		t.Fatalf("the linked hidden folder %q is not hidden: %v", target, args)
	}
}

func TestKeepRefusesWideFolders(t *testing.T) {
	home := t.TempDir()
	workspace := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	wide := []string{workspace, home, "/", "/tmp", filepath.Dir(workspace)}
	plan := throwawayPlan{
		Dir:       workspace,
		Workspace: workspace,
		Home:      home,
		Keep:      wide,
	}
	args := throwawayArgs(plan)
	for i := 0; i < len(args); i++ {
		if args[i] == "--bind" {
			t.Fatalf("a wide folder was kept: %v", args)
		}
	}
}

func gitRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	for rel, body := range files {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("add", "-A")
	run("commit", "-q", "-m", "init")
	return dir
}

func TestPackageMounts(t *testing.T) {
	packages := map[string]string{
		"package.json":         `{"name":"app"}`,
		"package-lock.json":    `{"lockfileVersion":3}`,
		"app/package.json":     `{"name":"app-child"}`,
		"app/pnpm-lock.yaml":   "lockfileVersion: 6\n",
		"app/sub/package.json": `{"name":"sub"}`,
	}
	cases := []struct {
		name   string
		mutate func(t *testing.T, workspace, other string)
		want   []packageMount
	}{
		{
			name: "same lockfile",
			want: []packageMount{
				{From: "", To: filepath.Join("", "app", "node_modules")},
			},
		},
		{
			name: "changed lockfile",
			mutate: func(t *testing.T, workspace, other string) {
				path := filepath.Join(workspace, "app", "pnpm-lock.yaml")
				if err := os.WriteFile(path, []byte("lockfileVersion: 5\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "already installed",
			mutate: func(t *testing.T, workspace, other string) {
				if err := os.MkdirAll(filepath.Join(workspace, "app", "node_modules"), 0o755); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "linked node_modules",
			mutate: func(t *testing.T, workspace, other string) {
				if err := os.RemoveAll(filepath.Join(other, "app", "node_modules")); err != nil {
					t.Fatal(err)
				}
				target := t.TempDir()
				if err := os.Symlink(target, filepath.Join(other, "app", "node_modules")); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "no file",
			mutate: func(t *testing.T, workspace, other string) {
				if err := os.Remove(filepath.Join(workspace, ".git", "marshal-packages")); err != nil {
					t.Fatal(err)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			workspace := gitRepo(t, packages)
			otherFiles := map[string]string{}
			for k, v := range packages {
				otherFiles[k] = v
			}
			other := gitRepo(t, otherFiles)
			// The implementer's checkout has installed the app package's
			// packages; the reviewer's has none.
			if err := os.MkdirAll(filepath.Join(other, "app", "node_modules"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(workspace, ".git", "marshal-packages"), []byte(other+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.mutate != nil {
				tc.mutate(t, workspace, other)
			}
			got := packageMounts(workspace)
			if len(tc.want) == 0 {
				if len(got) != 0 {
					t.Fatalf("packageMounts = %v, want none", got)
				}
				return
			}
			want := []packageMount{{From: filepath.Join(other, "app", "node_modules"), To: filepath.Join(workspace, "app", "node_modules")}}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("packageMounts = %v, want %v", got, want)
			}
		})
	}
}

func TestOtherRunnersRefuseContain(t *testing.T) {
	contain := &native.Containment{Workspace: t.TempDir()}
	dir := t.TempDir()
	cases := []struct {
		name string
		run  func() (native.CommandResult, error)
	}{
		{"container", func() (native.CommandResult, error) {
			return (&Container{}).Run(context.Background(), native.CommandRequest{Command: "echo hi", Dir: dir, Contain: contain})
		}},
		{"passthrough", func() (native.CommandResult, error) {
			return (&Passthrough{}).Run(context.Background(), native.CommandRequest{Command: "echo hi", Dir: dir, Contain: contain})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.run()
			if err != native.ErrCannotContain {
				t.Fatalf("err = %v, want ErrCannotContain", err)
			}
		})
	}
}

func TestThrowawayDiscardsWrites(t *testing.T) {
	workspace := t.TempDir()
	r := requireThrowaway(t, workspace)
	if err := os.MkdirAll(filepath.Join(workspace, "tracked"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "tracked", "f.txt"), []byte("original\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := r.Run(context.Background(), native.CommandRequest{
		Command: "echo new > newfile; echo edited > tracked/f.txt; rm -rf tracked",
		Dir:     workspace,
		Contain: &native.Containment{Workspace: workspace},
	})
	if err != nil {
		t.Fatalf("Run: %v\n%s%s", err, res.Stdout, res.Stderr)
	}
	if res.Meta.Backend != "throwaway" || !res.Meta.NetworkIsolated || !res.Meta.FilesystemIsolated {
		t.Fatalf("meta = %+v, want the throwaway backend and both isolations", res.Meta)
	}
	if _, err := os.Stat(filepath.Join(workspace, "newfile")); !os.IsNotExist(err) {
		t.Fatalf("a new file survived: %v", err)
	}
	body, err := os.ReadFile(filepath.Join(workspace, "tracked", "f.txt"))
	if err != nil || string(body) != "original\n" {
		t.Fatalf("the edit survived: %q, %v", body, err)
	}
}

func TestThrowawayKeepsKeep(t *testing.T) {
	workspace := t.TempDir()
	keep := t.TempDir()
	r := requireThrowaway(t, workspace)
	path := filepath.Join(keep, "kept.txt")
	res, err := r.Run(context.Background(), native.CommandRequest{
		Command: "echo kept > " + quoteShell(path),
		Dir:     workspace,
		Contain: &native.Containment{Workspace: workspace, Keep: []string{keep}},
	})
	if err != nil {
		t.Fatalf("Run: %v\n%s%s", err, res.Stdout, res.Stderr)
	}
	body, err := os.ReadFile(path)
	if err != nil || strings.TrimSpace(string(body)) != "kept" {
		t.Fatalf("kept file = %q, %v", body, err)
	}
}

func quoteShell(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

func TestThrowawayHidesSockets(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	workspace := t.TempDir()
	hidden := t.TempDir()
	r := requireThrowaway(t, workspace)

	homeSock := filepath.Join(home, "home.sock")
	hiddenSock := filepath.Join(hidden, "hidden.sock")
	for _, path := range []string{homeSock, hiddenSock} {
		ln, err := net.Listen("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
	}
	command := fmt.Sprintf("test -S %s && echo reachable-home || echo gone-home; test -S %s && echo reachable-hidden || echo gone-hidden",
		quoteShell(homeSock), quoteShell(hiddenSock))
	res, err := r.Run(context.Background(), native.CommandRequest{
		Command: command,
		Dir:     workspace,
		Contain: &native.Containment{Workspace: workspace, Hide: []string{hidden}},
	})
	if err != nil {
		t.Fatalf("Run: %v\n%s%s", err, res.Stdout, res.Stderr)
	}
	if strings.Contains(res.Stdout, "reachable") {
		t.Fatalf("a socket was reachable: %s", res.Stdout)
	}
}

func TestSocketPathKeepsSpaces(t *testing.T) {
	cases := []struct {
		line string
		want string
	}{
		{"0000000000000000: 00000002 00000000 00010000 0001 01 12345 /tmp/my dir/x.sock", "/tmp/my dir/x.sock"},
		{"0000000000000000: 00000002 00000000 00010000 0001 01 12345 /run/user/1000/bus", "/run/user/1000/bus"},
		{"0000000000000000: 00000002 00000000 00010000 0001 01 12345", ""},
		// The header's path column is "Path"; currentSockets skips it as not absolute.
		{"Num       RefCount Protocol Flags    Type St Inode Path", "Path"},
	}
	for _, c := range cases {
		if got := socketPath(c.line); got != c.want {
			t.Errorf("socketPath(%q) = %q, want %q", c.line, got, c.want)
		}
	}
}

func TestThrowawayHidesSocketWithSpace(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	workspace := t.TempDir()
	spacedHome := filepath.Join(home, "dir with space")
	if err := os.MkdirAll(spacedHome, 0o755); err != nil {
		t.Fatal(err)
	}
	r := requireThrowaway(t, workspace)
	sock := filepath.Join(spacedHome, "x.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	res, err := r.Run(context.Background(), native.CommandRequest{
		Command: "test -S " + quoteShell(sock) + " && echo reachable || echo gone",
		Dir:     workspace,
		Contain: &native.Containment{Workspace: workspace},
	})
	if err != nil {
		t.Fatalf("Run: %v\n%s%s", err, res.Stdout, res.Stderr)
	}
	if strings.Contains(res.Stdout, "reachable") {
		t.Fatalf("a socket with a space in its path was reachable: %s", res.Stdout)
	}
}

// TestThrowawayHidesSymlinkedCredentials: a command cannot read a file behind
// a symlinked ~/.ssh inside the sandbox (B4).
func TestThrowawayHidesSymlinkedCredentials(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	workspace := t.TempDir()
	target := filepath.Join(home, "dotfiles", "ssh")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "id_secret"), []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(home, ".ssh")); err != nil {
		t.Fatal(err)
	}
	r := requireThrowaway(t, workspace)
	res, err := r.Run(context.Background(), native.CommandRequest{
		Command: "cat " + quoteShell(filepath.Join(home, ".ssh", "id_secret")),
		Dir:     workspace,
		Contain: &native.Containment{Workspace: workspace},
	})
	if err == nil && res.ExitCode == 0 {
		t.Fatalf("the linked credentials were readable: %s", res.Stdout)
	}
}

func TestThrowawayHasNoNetwork(t *testing.T) {
	workspace := t.TempDir()
	r := requireThrowaway(t, workspace)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	command := fmt.Sprintf(`python3 -c 'import socket,sys; s=socket.socket(); s.settimeout(1); sys.exit(0 if s.connect_ex(("127.0.0.1", %d))==0 else 1)'`, port)
	res, err := r.Run(context.Background(), native.CommandRequest{
		Command: command,
		Dir:     workspace,
		Contain: &native.Containment{Workspace: workspace},
	})
	if err == nil && res.ExitCode == 0 {
		t.Fatalf("the contained command reached a local listener: %s", res.Stdout)
	}
}

func TestThrowawayCancelStopsEverything(t *testing.T) {
	workspace := t.TempDir()
	r := requireThrowaway(t, workspace)
	marker := fmt.Sprintf("marshal-throwaway-cancel-%d", time.Now().UnixNano())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := r.Run(ctx, native.CommandRequest{
			Command: fmt.Sprintf("setsid bash -c 'exec -a %s sleep 300' & sleep 300", marker),
			Dir:     workspace,
			Contain: &native.Containment{Workspace: workspace},
		})
		done <- err
	}()
	deadline := time.Now().Add(5 * time.Second)
	for processRunning(marker) == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if processRunning(marker) == 0 {
		cancel()
		t.Fatal("the contained command never started")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the cancelled contained command did not return")
	}
	deadline = time.Now().Add(5 * time.Second)
	for processRunning(marker) > 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if n := processRunning(marker); n != 0 {
		t.Fatalf("%d process(es) survived the cancel", n)
	}
}

// processRunning counts processes whose command line contains marker.
func processRunning(marker string) int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	count := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "cmdline"))
		if err != nil {
			continue
		}
		if strings.Contains(string(raw), marker) {
			count++
		}
	}
	return count
}
