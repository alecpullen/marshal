//go:build !windows

package sandbox

import (
	"errors"
	"log/slog"
	"math"
	"runtime"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

var (
	errEmptyCommand = errors.New("sandbox: command is required")
	errEmptyDir     = errors.New("sandbox: working directory is required")
)

// restrictedResourceLimitsSupported reports whether the platform supports
// the ulimit-based caps (cpu/file-size/max-procs). darwin cannot limit
// address space (ulimit -v) but the other caps still apply, so this is true
// on all unix; memory caps simply report as 0 on darwin (see metaFor).
//
// This file is unix-only (see the build constraint), so the answer is always
// true here; the windows build supplies its own version returning false.
func restrictedResourceLimitsSupported() bool {
	return true
}

// ulimitSupportsMem reports whether address-space limits (ulimit -v) work on
// this unix. Disabled on darwin, where the flag is unsupported.
func ulimitSupportsMem() bool {
	return runtime.GOOS != "darwin"
}

// ulimitBlockSize reports the byte size of a single `ulimit -f` block on
// the current unix. Linux uses 1024-byte blocks; BSD/darwin uses 512-byte
// blocks. See setrlimit(2) RLIMIT_FSIZE.
func ulimitBlockSize() int {
	if runtime.GOOS == "linux" {
		return 1024
	}
	return 512
}

// rlimitUnlimited is the threshold above which a resource's hard limit is
// treated as unlimited. It covers both RLIM_INFINITY (^uint64(0) on Linux,
// MaxInt64 on darwin) and the "enormous but finite" values some systems
// report, without assuming a single representation of infinity.
const rlimitUnlimited = uint64(1) << 50

// rlimitNproc is the RLIMIT_* resource that caps the number of processes a
// user may have. It is a named helper so a platform whose syscall package
// names it differently — or lacks it — can supply its own definition without
// touching the ulimit wrapping logic.
func rlimitNproc() int { return unix.RLIMIT_NPROC }

// clampUlimit clamps a ulimit value to at least 1 and at most the hard limit
// of the resource that ulimit flag actually governs. Values outside this
// range are clamped and a warning is logged (TOOLS-MIN-F20).
//
// The resource matters: an earlier version clamped every limit against
// RLIMIT_NOFILE, so a memory cap expressed in KiB (524288 for 512 MiB) or a
// file-size cap expressed in blocks was compared against a typical
// NOFILE hard limit of 1024 and silently cut down to it, capping memory at
// 1 MiB and file writes at 1 MiB respectively. Each limit is now judged
// against its own RLIMIT_* resource.
func clampUlimit(resource int, val int, name string) int {
	if val < 1 {
		slog.Warn("ulimit value clamped to minimum of 1",
			"name", name, "original", val)
		return 1
	}
	max, ok := resourceHardLimit(resource)
	if !ok || val <= max {
		return val
	}
	slog.Warn("ulimit value clamped to system hard limit",
		"name", name, "original", val, "clamped", max)
	return max
}

// resourceHardLimit reports the hard limit of an RLIMIT_* resource in the
// unit the corresponding `ulimit` flag takes: raw for -t (CPU seconds) and
// -u (process count), KiB for -v (RLIMIT_AS reports bytes) and
// ulimitBlockSize blocks for -f (RLIMIT_FSIZE reports bytes). ok is false
// when the limit cannot be read or is effectively unlimited.
func resourceHardLimit(resource int) (int, bool) {
	var rlimit unix.Rlimit
	if err := unix.Getrlimit(resource, &rlimit); err != nil {
		return 0, false
	}
	raw := uint64(rlimit.Max)
	if raw == 0 || raw >= rlimitUnlimited {
		return 0, false
	}
	limit := raw
	switch resource {
	case unix.RLIMIT_AS:
		limit = raw / 1024
	case unix.RLIMIT_FSIZE:
		limit = raw / uint64(ulimitBlockSize())
	}
	if limit == 0 || limit > uint64(math.MaxInt32) {
		return 0, false
	}
	return int(limit), true
}

// restrictedWrapCommand wraps a command in ulimit caps the restricted config
// requested. Only positive limits are applied; zero means "unset". The
// resulting script is `/bin/sh -lc`-runnable.
//
//	cpu_seconds      -> ulimit -t <s>
//	file_size_limit  -> ulimit -f <blocks>  (blocks = bytes / ulimitBlockSize)
//	max_processes    -> ulimit -u <n>
//	memory_limit_mb  -> ulimit -v <kb>      (darwin: unsupported, skipped)
//
// The command is appended as-is, with no `exec` prefix. An earlier version
// emitted `exec <command>` to save the wrapper shell process, but `exec`
// binds tighter than the shell's list operators, so it silently truncated
// every compound command: `exec a; b` ran only `a` and still exited 0, and
// `exec cd x && y` failed outright with "exec: cd: not found" because exec
// cannot run a builtin. Dropping it costs one shell process, which
// terminateProcessTree already reaps via the process group.
//
// Everything is written to the same strings.Builder to avoid heap-escape
// and post-concat allocations.
func restrictedWrapCommand(command string, cfg Config) string {
	if cfg.CPUSeconds == 0 && cfg.MaxProcesses == 0 && cfg.FileSizeLimitMB == 0 &&
		!(cfg.MemoryLimitMB > 0 && ulimitSupportsMem()) {
		return command
	}
	var pre strings.Builder
	if cfg.CPUSeconds > 0 {
		pre.WriteString("ulimit -t ")
		pre.WriteString(strconv.Itoa(clampUlimit(unix.RLIMIT_CPU, cfg.CPUSeconds, "cpu_seconds")))
		pre.WriteString("; ")
	}
	if cfg.FileSizeLimitMB > 0 {
		blockSize := ulimitBlockSize()
		blocks := int((int64(cfg.FileSizeLimitMB) * 1024 * 1024) / int64(blockSize))
		pre.WriteString("ulimit -f ")
		pre.WriteString(strconv.Itoa(clampUlimit(unix.RLIMIT_FSIZE, blocks, "file_size_limit")))
		pre.WriteString("; ")
	}
	if cfg.MaxProcesses > 0 {
		pre.WriteString("ulimit -u ")
		pre.WriteString(strconv.Itoa(clampUlimit(rlimitNproc(), cfg.MaxProcesses, "max_processes")))
		pre.WriteString("; ")
	}
	if cfg.MemoryLimitMB > 0 && ulimitSupportsMem() {
		pre.WriteString("ulimit -v ")
		pre.WriteString(strconv.Itoa(clampUlimit(unix.RLIMIT_AS, cfg.MemoryLimitMB*1024, "memory_limit_mb")))
		pre.WriteString("; ")
	}
	pre.WriteString(command)
	return pre.String()
}
