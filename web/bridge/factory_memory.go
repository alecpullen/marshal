package bridge

import (
	"bufio"
	"os"
	"runtime"
	"strconv"
	"strings"
)

// factoryMemoryAvailable reads how much memory the host has available for new
// factory work (multi-host factory design H5, finding 4): MemAvailable from
// Linux's /proc/meminfo. A platform that cannot say answers false, which the
// capacity report carries as unknown rather than zero — the memory floor then
// holds nothing back, exactly as the disk floor does when its room is unknown.
func factoryMemoryAvailable() (int64, bool) {
	if runtime.GOOS != "linux" {
		return 0, false
	}
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, false
	}
	defer func() { _ = f.Close() }()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "MemAvailable:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return 0, false
		}
		kb, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil || kb < 0 {
			return 0, false
		}
		return kb << 10, true
	}
	return 0, false
}
