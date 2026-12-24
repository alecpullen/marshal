package ocr

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// leaseFileName is the advisory lock file inside the private per-user state
// directory. Every ACP child of the user opens this same path; the OS holds
// the exclusive lock on our behalf.
const leaseFileName = "ocr-host.lock"

// CodeLeaseUnsafe reports a state directory that is not private to the current
// user (group- or world-accessible, not owned by the user, or a symlink),
// which must never be a cross-user writable path.
const CodeLeaseUnsafe Code = "lease_unsafe"

var (
	errLeaseBusy        = errors.New("ocr: host lease busy")
	errLeaseUnsupported = errors.New("ocr: host lease unsupported")
)

// Lease is the pilot's one active OCR run per host (D3). It is an OS-backed
// advisory lock on a private per-user file shared by every ACP child process
// of the user: a second claim while one is held reports busy without polling
// or queuing, the kernel releases the lock automatically if the owning process
// exits abruptly (no PID file is written, read or guessed), and the claim is
// held until the caller releases it — through process cleanup when the runner
// holds one.
type Lease struct {
	file *os.File
}

// AcquireLease claims the host's OCR slot in dir without blocking. It returns
// CodeBusy when another claim holds it, CodeCancelled when ctx is already
// done, CodeUnsupportedPlatform on a platform without advisory file locks,
// and CodeLeaseUnsafe for a state directory that is not private to the user.
func AcquireLease(ctx context.Context, dir string) (*Lease, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, errorWith(CodeCancelled)
	}
	if !leasePlatformSupported() {
		return nil, errorWith(CodeUnsupportedPlatform)
	}
	if dir == "" || !filepath.IsAbs(dir) {
		return nil, errorWith(CodeLeaseUnsafe)
	}
	if err := ensureLeaseDir(dir); err != nil {
		return nil, err
	}
	f, err := openLeaseFile(filepath.Join(dir, leaseFileName))
	if err != nil {
		return nil, errorWith(CodeSetupFailed)
	}
	if st, err := f.Stat(); err != nil || !leaseFilePrivate(st) {
		_ = f.Close()
		return nil, errorWith(CodeLeaseUnsafe)
	}
	if err := lockLeaseFile(f); err != nil {
		_ = f.Close()
		switch {
		case errors.Is(err, errLeaseBusy):
			return nil, errorWith(CodeBusy)
		case errors.Is(err, errLeaseUnsupported):
			return nil, errorWith(CodeUnsupportedPlatform)
		default:
			return nil, errorWith(CodeSetupFailed)
		}
	}
	return &Lease{file: f}, nil
}

// leaseRetryInterval is how often WaitLease tries the slot again.
const leaseRetryInterval = 2 * time.Second

// WaitLease is AcquireLease that waits while another run holds the slot, trying
// again every two seconds until ctx is done or wait has passed. It answers
// CodeBusy after wait, and CodeCancelled when ctx ends first.
func WaitLease(ctx context.Context, dir string, wait time.Duration) (*Lease, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	deadline := time.Now().Add(wait)
	for {
		if ctx.Err() != nil {
			return nil, errorWith(CodeCancelled)
		}
		lease, err := AcquireLease(ctx, dir)
		if err == nil {
			return lease, nil
		}
		if CodeOf(err) != CodeBusy {
			return nil, err
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			if ctx.Err() != nil {
				return nil, errorWith(CodeCancelled)
			}
			return nil, errorWith(CodeBusy)
		}
		delay := leaseRetryInterval
		if remaining < delay {
			delay = remaining
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, errorWith(CodeCancelled)
		case <-timer.C:
		}
	}
}

// Release lets the host slot go. It is safe to call on a nil lease.
func (l *Lease) Release() error {
	if l == nil || l.file == nil {
		return nil
	}
	f := l.file
	l.file = nil
	uerr := unlockLeaseFile(f)
	cerr := f.Close()
	if uerr != nil && !errors.Is(uerr, errLeaseUnsupported) {
		return uerr
	}
	return cerr
}

// ensureLeaseDir makes sure dir is a directory private to the current user:
// created 0700 when missing, and refused when it already exists with group or
// other access, is not owned by the user, or is a symlink. This is what keeps
// the host lock off a cross-user writable path.
func ensureLeaseDir(dir string) error {
	if st, err := os.Lstat(dir); err == nil {
		if !leaseDirPrivate(st) {
			return errorWith(CodeLeaseUnsafe)
		}
		return nil
	} else if !os.IsNotExist(err) {
		return errorWith(CodeSetupFailed)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return errorWith(CodeSetupFailed)
	}
	// MkdirAll leaves an existing directory's mode alone; tighten only the
	// leaf we just created, and re-check it.
	if err := os.Chmod(dir, 0o700); err != nil {
		return errorWith(CodeSetupFailed)
	}
	st, err := os.Lstat(dir)
	if err != nil || !leaseDirPrivate(st) {
		return errorWith(CodeLeaseUnsafe)
	}
	return nil
}
