//go:build linux

package bridge

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const testServiceGroup = "0::/system.slice/marshal-daemon.service\n"

// fakeProc makes a fake /proc folder with an uptime of 1000 seconds.
func fakeProc(t *testing.T) string {
	t.Helper()
	proc := t.TempDir()
	if err := os.WriteFile(filepath.Join(proc, "uptime"), []byte("1000.00 0.00\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return proc
}

// fakeProcess writes one program's folder into proc. An empty cwd writes no
// cwd link; an empty cgroup writes no cgroup file.
func fakeProcess(t *testing.T, proc string, pid int, name, state string, ppid int, started uint64, cwd, cgroup string) {
	t.Helper()
	dir := filepath.Join(proc, strconv.Itoa(pid))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	fields := make([]string, 20)
	fields[0] = state
	fields[1] = strconv.Itoa(ppid)
	for i := 2; i < 19; i++ {
		fields[i] = "0"
	}
	fields[19] = strconv.FormatUint(started, 10)
	stat := fmt.Sprintf("%d (%s) %s\n", pid, name, strings.Join(fields, " "))
	if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(stat), 0o600); err != nil {
		t.Fatal(err)
	}
	if cwd != "" {
		if err := os.Symlink(cwd, filepath.Join(dir, "cwd")); err != nil {
			t.Fatal(err)
		}
	}
	if cgroup != "" {
		if err := os.WriteFile(filepath.Join(dir, "cgroup"), []byte(cgroup), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func fakeSelf(t *testing.T, proc string, pid int, cgroup string) {
	t.Helper()
	fakeProcess(t, proc, pid, "marshal", "S", 1, 0, "/", cgroup)
}

func findProc(list []workerProcess, pid int) (workerProcess, bool) {
	for _, p := range list {
		if p.PID == pid {
			return p, true
		}
	}
	return workerProcess{}, false
}

func TestReaderReadsAnAdoptedLeftover(t *testing.T) {
	proc := fakeProc(t)
	fakeSelf(t, proc, 100, testServiceGroup)
	fakeProcess(t, proc, 200, "flutter_tester", "S", 1, 5000, "/state/work/a1/app (deleted)", testServiceGroup)

	list, read, ok := workerProcessReader(proc, 100)
	if !ok {
		t.Fatal("the reader refused a daemon in a service group")
	}
	for name, got := range map[string]func() (workerProcess, bool){
		"list": func() (workerProcess, bool) { return findProc(list(), 200) },
		"read": func() (workerProcess, bool) { return read(200) },
	} {
		p, found := got()
		if !found {
			t.Fatalf("%s left the adopted leftover out", name)
		}
		if p.Dir != "/state/work/a1/app" {
			t.Errorf("%s read dir %q, want the deleted folder's mark removed", name, p.Dir)
		}
		if p.Under {
			t.Errorf("%s marked an adopted leftover as under the daemon", name)
		}
		if !p.Ours {
			t.Errorf("%s left ours false for the daemon's own service user", name)
		}
		if p.Name != "flutter_tester" {
			t.Errorf("%s read name %q", name, p.Name)
		}
		wantAge := 950 * time.Second
		if d := p.Age - wantAge; d < -time.Second || d > time.Second {
			t.Errorf("%s read age %v, want about %v", name, p.Age, wantAge)
		}
	}
}

// The user's own systemd adopts a leftover, and its working folder cannot be
// read: the chain of parents still passes through it.
func TestReaderFollowsAParentWithNoReadableFolder(t *testing.T) {
	proc := fakeProc(t)
	fakeSelf(t, proc, 100, testServiceGroup)
	fakeProcess(t, proc, 50, "systemd", "S", 1, 10, "", testServiceGroup)
	fakeProcess(t, proc, 200, "flutter_tester", "S", 50, 5000, "/state/work/a1/app", testServiceGroup)

	list, read, ok := workerProcessReader(proc, 100)
	if !ok {
		t.Fatal("the reader refused a daemon in a service group")
	}
	if p, found := findProc(list(), 200); !found || p.Under {
		t.Fatalf("list doubted a leftover the user's systemd adopted: %+v, %v", p, found)
	}
	if p, found := read(200); !found || p.Under {
		t.Fatalf("read doubted a leftover the user's systemd adopted: %+v, %v", p, found)
	}
}

func TestReaderNeverOffersTheDaemonItself(t *testing.T) {
	proc := fakeProc(t)
	fakeProcess(t, proc, 100, "webbridge", "S", 1, 0, "/state/work/a1", testServiceGroup)

	list, read, ok := workerProcessReader(proc, 100)
	if !ok {
		t.Fatal("the reader refused a daemon in a service group")
	}
	if p, found := findProc(list(), 100); !found || !p.Under {
		t.Fatalf("list offered the daemon itself: %+v, %v", p, found)
	}
	if p, found := read(100); !found || !p.Under {
		t.Fatalf("read offered the daemon itself: %+v, %v", p, found)
	}
}

func TestReaderMarksTheDaemonsOwn(t *testing.T) {
	proc := fakeProc(t)
	fakeSelf(t, proc, 100, testServiceGroup)
	fakeProcess(t, proc, 200, "marshal", "S", 100, 100, "/state", testServiceGroup)
	fakeProcess(t, proc, 300, "go", "S", 200, 200, "/state/work/a1/app", testServiceGroup)

	list, read, ok := workerProcessReader(proc, 100)
	if !ok {
		t.Fatal("the reader refused a daemon in a service group")
	}
	if p, found := findProc(list(), 300); !found || !p.Under {
		t.Fatalf("list did not mark a grandchild of self as under: %+v, %v", p, found)
	}
	if p, found := read(300); !found || !p.Under {
		t.Fatalf("read did not mark a grandchild of self as under: %+v, %v", p, found)
	}
}

func TestReaderDoubtsABrokenChain(t *testing.T) {
	proc := fakeProc(t)
	fakeSelf(t, proc, 100, testServiceGroup)
	// 250 is not in the fake proc, so 300's parents cannot be followed.
	fakeProcess(t, proc, 300, "flutter_tester", "S", 250, 5000, "/state/work/a1/app", testServiceGroup)

	list, read, ok := workerProcessReader(proc, 100)
	if !ok {
		t.Fatal("the reader refused a daemon in a service group")
	}
	if p, found := findProc(list(), 300); !found || !p.Under {
		t.Fatalf("list did not doubt a broken chain: %+v, %v", p, found)
	}
	if p, found := read(300); !found || !p.Under {
		t.Fatalf("read did not doubt a broken chain: %+v, %v", p, found)
	}
}

func TestReaderReadsANameWithBrackets(t *testing.T) {
	proc := fakeProc(t)
	fakeSelf(t, proc, 100, testServiceGroup)
	fakeProcess(t, proc, 400, "a) (b", "S", 1, 12345, "/state/work/a1/app", testServiceGroup)

	_, read, ok := workerProcessReader(proc, 100)
	if !ok {
		t.Fatal("the reader refused a daemon in a service group")
	}
	p, found := read(400)
	if !found {
		t.Fatal("the reader left out a program with brackets in its name")
	}
	if p.Name != "a) (b" {
		t.Errorf("read name %q, want %q", p.Name, "a) (b")
	}
	if p.Started != 12345 {
		t.Errorf("read start time %d, want 12345", p.Started)
	}
}

func TestReaderLeavesOutTheUnreadable(t *testing.T) {
	proc := fakeProc(t)
	fakeSelf(t, proc, 100, testServiceGroup)
	fakeProcess(t, proc, 500, "no-cwd", "S", 1, 5000, "", testServiceGroup)
	if err := os.MkdirAll(filepath.Join(proc, "501"), 0o700); err != nil {
		t.Fatal(err)
	}
	fakeProcess(t, proc, 502, "defunct", "Z", 1, 5000, "/state/work/a1/app", testServiceGroup)

	list, read, ok := workerProcessReader(proc, 100)
	if !ok {
		t.Fatal("the reader refused a daemon in a service group")
	}
	procs := list()
	for _, pid := range []int{500, 501, 502} {
		if p, found := findProc(procs, pid); found {
			t.Errorf("list kept unreadable pid %d: %+v", pid, p)
		}
		if p, found := read(pid); found {
			t.Errorf("read kept unreadable pid %d: %+v", pid, p)
		}
	}
}

func TestReaderKeepsAnotherGroupApart(t *testing.T) {
	proc := fakeProc(t)
	fakeSelf(t, proc, 100, testServiceGroup)
	fakeProcess(t, proc, 600, "other", "S", 1, 5000, "/state/work/a1/app", "0::/system.slice/other.service\n")
	fakeProcess(t, proc, 601, "scope", "S", 1, 5000, "/state/work/a1/app", "0::/user.slice/user-1000.slice/session-3.scope\n")

	_, read, ok := workerProcessReader(proc, 100)
	if !ok {
		t.Fatal("the reader refused a daemon in a service group")
	}
	for _, pid := range []int{600, 601} {
		p, found := read(pid)
		if !found {
			t.Fatalf("read left pid %d out instead of marking it not ours", pid)
		}
		if p.Ours {
			t.Errorf("pid %d in another group was marked ours", pid)
		}
	}
}

func TestReaderNeedsAService(t *testing.T) {
	proc := fakeProc(t)
	fakeSelf(t, proc, 100, "0::/user.slice/user-1000.slice/session-3.scope\n")

	list, read, ok := workerProcessReader(proc, 100)
	if ok {
		t.Fatal("the reader accepted a daemon outside a service group")
	}
	if list != nil || read != nil {
		t.Fatal("the reader answered functions when it is not in a service group")
	}
}
