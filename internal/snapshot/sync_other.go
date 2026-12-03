//go:build !darwin && !linux

package snapshot

import "os"

// Outside macOS and Linux, os.File.Sync is already the strongest flush the
// platform offers per file, so batched durability changes nothing: each writeout
// sync is a full sync and the barrier has nothing left to flush. See
// sync_darwin.go and sync_linux.go for the platforms where it does.

func writeoutSync(f *os.File) error { return f.Sync() }

func writeoutSyncDir(dir string) error { return syncDir(dir) }

func fullBarrier(string) error { return nil }
