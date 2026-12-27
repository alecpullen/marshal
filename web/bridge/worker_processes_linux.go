//go:build linux

package bridge

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// procEntry is one program read from /proc, with the parent it names so a
// chain of parents can be followed.
type procEntry struct {
	p    workerProcess
	ppid int
}

// procFS reads programs from a /proc-like folder as the daemon's user, self.
type procFS struct {
	proc      string
	self      int
	selfUID   int
	selfGroup string
}

// workerProcessReader reads programs from proc, "/proc" in the daemon, as this
// process, self. It answers false when self is not in a systemd service group,
// or when proc cannot say.
func workerProcessReader(proc string, self int) (list func() []workerProcess, read func(int) (workerProcess, bool), ok bool) {
	if proc == "" || self <= 0 {
		return nil, nil, false
	}
	cgroup, err := os.ReadFile(filepath.Join(proc, strconv.Itoa(self), "cgroup"))
	if err != nil {
		return nil, nil, false
	}
	group, ok := workerServiceGroup(string(cgroup))
	if !ok {
		return nil, nil, false
	}
	r := procFS{proc: proc, self: self, selfUID: os.Getuid(), selfGroup: group}
	return r.list, r.read, true
}

// workerServiceGroup is the control group named in a /proc/<pid>/cgroup file,
// and false when it is not a service's: its last part must end in ".service".
func workerServiceGroup(cgroup string) (string, bool) {
	for _, line := range strings.Split(cgroup, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || !strings.HasPrefix(line, "0::") {
			continue
		}
		path := strings.TrimPrefix(line, "0::")
		if !strings.HasPrefix(path, "/") {
			return "", false
		}
		last := path
		if i := strings.LastIndexByte(path, '/'); i >= 0 {
			last = path[i+1:]
		}
		if !strings.HasSuffix(last, ".service") || last == ".service" {
			return "", false
		}
		return path, true
	}
	return "", false
}

// signalWorkerProcess sends SIGTERM, or SIGKILL with force, to pid alone. A
// program that has already gone is no error.
func signalWorkerProcess(pid int, force bool) error {
	if pid <= 0 {
		return errors.New("bridge: refusing to signal a non-positive pid")
	}
	sig := syscall.SIGTERM
	if force {
		sig = syscall.SIGKILL
	}
	err := syscall.Kill(pid, sig)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

// uptime is the first number of <proc>/uptime, in seconds since boot.
func (r procFS) uptime() (float64, bool) {
	b, err := os.ReadFile(filepath.Join(r.proc, "uptime"))
	if err != nil {
		return 0, false
	}
	fields := strings.Fields(string(b))
	if len(fields) == 0 {
		return 0, false
	}
	v, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

// parseProcStat reads the name, state, parent and start time out of a
// /proc/<pid>/stat file. The name sits between the first "(" and the last ")",
// since a name can hold spaces and brackets; after that the state is the first
// field, the parent the second, and the start time the twentieth.
func parseProcStat(s string) (name, state string, ppid int, started uint64, ok bool) {
	open := strings.IndexByte(s, '(')
	closing := strings.LastIndexByte(s, ')')
	if open < 0 || closing < open {
		return "", "", 0, 0, false
	}
	name = s[open+1 : closing]
	fields := strings.Fields(s[closing+1:])
	if len(fields) < 20 {
		return "", "", 0, 0, false
	}
	state = fields[0]
	ppid, err := strconv.Atoi(fields[1])
	if err != nil {
		return "", "", 0, 0, false
	}
	started, err = strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return "", "", 0, 0, false
	}
	return name, state, ppid, started, true
}

// readEntry reads one program from proc at the uptime up. An error reading
// stat, cwd, cgroup or the folder's owner leaves the program out.
func (r procFS) readEntry(pid int, up float64) (procEntry, bool) {
	dir := filepath.Join(r.proc, strconv.Itoa(pid))
	stat, err := os.ReadFile(filepath.Join(dir, "stat"))
	if err != nil {
		return procEntry{}, false
	}
	name, state, ppid, started, ok := parseProcStat(string(stat))
	if !ok || state == "Z" {
		return procEntry{}, false
	}
	cwd, err := os.Readlink(filepath.Join(dir, "cwd"))
	if err != nil {
		return procEntry{}, false
	}
	cwd = strings.TrimSuffix(cwd, " (deleted)")
	cgroup, err := os.ReadFile(filepath.Join(dir, "cgroup"))
	if err != nil {
		return procEntry{}, false
	}
	group, groupOK := workerServiceGroup(string(cgroup))
	fi, err := os.Lstat(dir)
	if err != nil {
		return procEntry{}, false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return procEntry{}, false
	}
	ours := int(st.Uid) == r.selfUID && groupOK && group == r.selfGroup
	age := time.Duration((up - float64(started)/100) * float64(time.Second))
	return procEntry{
		p: workerProcess{
			PID:     pid,
			Started: started,
			Name:    name,
			Dir:     cwd,
			Age:     age,
			Ours:    ours,
		},
		ppid: ppid,
	}, true
}

// underFrom follows the parents from pid using parent. self itself and any
// program under it are true, reaching 1 or 0 is false, and a parent that cannot
// be read or a chain longer than 256 is true, so a doubt leaves the program
// alone.
func (r procFS) underFrom(pid int, parent func(int) (int, bool)) bool {
	if pid == r.self {
		return true
	}
	cur := pid
	for i := 0; i < 256; i++ {
		ppid, ok := parent(cur)
		if !ok {
			return true
		}
		if ppid == r.self {
			return true
		}
		if ppid <= 1 {
			return false
		}
		cur = ppid
	}
	return true
}

// read reads one program again, following its parents afresh.
func (r procFS) read(pid int) (workerProcess, bool) {
	up, ok := r.uptime()
	if !ok {
		return workerProcess{}, false
	}
	entry, ok := r.readEntry(pid, up)
	if !ok {
		return workerProcess{}, false
	}
	parent := func(p int) (int, bool) {
		b, err := os.ReadFile(filepath.Join(r.proc, strconv.Itoa(p), "stat"))
		if err != nil {
			return 0, false
		}
		_, _, ppid, _, ok := parseProcStat(string(b))
		if !ok {
			return 0, false
		}
		return ppid, true
	}
	entry.p.Under = r.underFrom(pid, parent)
	return entry.p, true
}

// list reads every program once and shares their parents.
func (r procFS) list() []workerProcess {
	entries, err := os.ReadDir(r.proc)
	if err != nil {
		return nil
	}
	up, ok := r.uptime()
	if !ok {
		return nil
	}
	// The parents come from stat alone, which every user may read. The working
	// folder of the user's own systemd, which adopts a leftover, is not readable,
	// so parents taken from readEntry would end every chain in a doubt.
	parents := map[int]int{}
	byPID := map[int]procEntry{}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		if raw, err := os.ReadFile(filepath.Join(r.proc, entry.Name(), "stat")); err == nil {
			if _, _, ppid, _, ok := parseProcStat(string(raw)); ok {
				parents[pid] = ppid
			}
		}
		pe, ok := r.readEntry(pid, up)
		if !ok {
			continue
		}
		byPID[pid] = pe
	}
	parent := func(p int) (int, bool) {
		ppid, ok := parents[p]
		return ppid, ok
	}
	var out []workerProcess
	for pid, pe := range byPID {
		pe.p.Under = r.underFrom(pid, parent)
		out = append(out, pe.p)
	}
	return out
}
