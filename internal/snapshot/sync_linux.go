//go:build linux

package snapshot

import (
	"errors"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// On Linux, os.File.Sync is fsync(2), and on a copy-on-write filesystem each
// call is a journal or transaction commit: about 3 ms per file on btrfs. A
// capture of a worktree's first thousand objects spent several seconds in it,
// which is longer than the pre-write bound, so such a workspace could not be
// captured at all.
//
// Batched durability follows Git's core.fsyncMethod=batch and the macOS
// implementation (sync_darwin.go): each object only has its writeback STARTED
// (sync_file_range with SYNC_FILE_RANGE_WRITE, which does not wait), and a single
// syncfs(2) before anything depends on the objects makes all of them durable,
// their directory entries included. Measured on a btrfs volume, 1,100 files took
// 3.4 s with one fsync each and 0.03 s this way.
//
// syncfs also flushes whatever else is dirty on the filesystem, so the barrier
// can take longer than the writes it covers on a busy machine; that is the same
// writeback the kernel would be doing anyway, and it is paid once per capture
// window rather than once per object.

// writeoutSync starts writeback of f's data. It is a hint, not a promise: the
// data is durable only after a later fullBarrier returns. A filesystem or kernel
// that does not support the call is not an error, because the barrier alone
// provides the guarantee.
func writeoutSync(f *os.File) error {
	raw, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var rangeErr error
	if ctrlErr := raw.Control(func(fd uintptr) {
		for {
			rangeErr = unix.SyncFileRange(int(fd), 0, 0, unix.SYNC_FILE_RANGE_WRITE)
			if !errors.Is(rangeErr, syscall.EINTR) {
				return
			}
		}
	}); ctrlErr != nil {
		return ctrlErr
	}
	if errors.Is(rangeErr, syscall.ENOSYS) || errors.Is(rangeErr, syscall.EINVAL) {
		return nil
	}
	return rangeErr
}

// writeoutSyncDir does nothing: the directory entries of the objects just
// published are made durable by the fullBarrier that follows, exactly as their
// data is. Syncing each object directory first would cost a transaction commit
// per directory, up to 256 of them in a capture, for nothing the barrier does
// not already give.
func writeoutSyncDir(string) error { return nil }

// fullBarrier makes every object written back above durable, with one syncfs on
// the filesystem holding path. Unlike the per-file hint, its failure is
// returned: nothing may be reported durable without it.
func fullBarrier(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	var syncErr error
	for {
		syncErr = unix.Syncfs(int(f.Fd()))
		if !errors.Is(syncErr, syscall.EINTR) {
			break
		}
	}
	closeErr := f.Close()
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}
