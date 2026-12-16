//go:build !linux && !darwin && !freebsd && !openbsd && !dragonfly && !netbsd && !illumos

package ocr

import "os"

// leasePlatformSupported is false on platforms without the advisory file
// locks the host capacity lease needs; AcquireLease fails closed with
// unsupported_platform instead of allowing an unguarded run.
func leasePlatformSupported() bool { return false }

func openLeaseFile(string) (*os.File, error) { return nil, errLeaseUnsupported }
func lockLeaseFile(*os.File) error           { return errLeaseUnsupported }
func unlockLeaseFile(*os.File) error         { return errLeaseUnsupported }
func leaseFilePrivate(os.FileInfo) bool      { return false }
func leaseDirPrivate(os.FileInfo) bool       { return false }
