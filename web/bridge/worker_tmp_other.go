//go:build !linux

package bridge

// procReferencedPaths reports nothing on a platform with no /proc: whether a
// process is using a directory is not something this file can check, so the
// go-build part of the sweep is skipped (R3) rather than guessed at.
func procReferencedPaths() func(path string) bool { return nil }

// workerTmpFreeText names no free space on a platform this file cannot read a
// filesystem's with (R4).
func workerTmpFreeText() string { return "" }

// isEnospc reports whether err wraps the full-filesystem errno: only Linux
// checks it through syscall, so elsewhere the cause is matched from its text.
func isEnospc(error) bool { return false }
