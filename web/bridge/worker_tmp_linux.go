//go:build linux

package bridge

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// procReferencedPaths reads every process's working directory and open files
// once and returns a predicate that reports whether any of them is path or under
// it: a go-build directory one of them holds is in use and is kept. Links that
// cannot be read — a process this user may not inspect, a process that exited
// mid-read — are skipped. Reading once is what keeps the sweep cheap: /proc is
// walked once per run rather than once per candidate directory.
func procReferencedPaths() func(path string) bool {
	proc, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var links []string
	for _, entry := range proc {
		pid := entry.Name()
		if _, err := strconv.Atoi(pid); err != nil {
			continue
		}
		base := "/proc/" + pid
		if link, err := os.Readlink(base + "/cwd"); err == nil && link != "" && strings.HasPrefix(link, "/") {
			links = append(links, link)
		}
		fds, err := os.ReadDir(base + "/fd")
		if err != nil {
			continue
		}
		for _, fd := range fds {
			if link, err := os.Readlink(base + "/fd/" + fd.Name()); err == nil && link != "" && strings.HasPrefix(link, "/") {
				links = append(links, link)
			}
		}
	}
	return func(path string) bool {
		if path == "" {
			return false
		}
		prefix := path + "/"
		for _, link := range links {
			if link == path || strings.HasPrefix(link, prefix) {
				return true
			}
		}
		return false
	}
}

// workerTmpFreeText names the free space of the filesystem holding the system
// temp dir, for the reason a worker failure on a full disk carries: ", 12.3 GiB
// free on /tmp". It is empty where the filesystem cannot be read.
func workerTmpFreeText() string {
	dir := os.TempDir()
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return ""
	}
	if st.Bsize <= 0 {
		return ""
	}
	free := float64(uint64(st.Bavail) * uint64(st.Bsize))
	return fmt.Sprintf(", %.1f GiB free on %s", free/(1<<30), dir)
}

// errnoEnospc is the errno a write past a full filesystem returns.
var errnoEnospc = syscall.ENOSPC

// isEnospc reports whether err wraps the full-filesystem errno.
func isEnospc(err error) bool {
	return errors.Is(err, errnoEnospc)
}
