package ocr

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// leaseFileName is the advisory lock file of the first host slot inside the
// private per-user state directory. Every ACP child of the user opens this
// same path; the OS holds the exclusive lock on our behalf.
const leaseFileName = "ocr-host.lock"

// leaseSlotName is the lock file of one slot, counted from 0. Slot 0 keeps the
// name the single slot had, so an agent still running the version before this
// one shares it.
func leaseSlotName(slot int) string {
	if slot <= 0 {
		return leaseFileName
	}
	return fmt.Sprintf("ocr-host-%d.lock", slot+1)
}

// CodeLeaseUnsafe reports a state directory that is not private to the current
// user (group- or world-accessible, not owned by the user, or a symlink),
// which must never be a cross-user writable path.
const CodeLeaseUnsafe Code = "lease_unsafe"

var (
	errLeaseBusy        = errors.New("ocr: host lease busy")
	errLeaseUnsupported = errors.New("ocr: host lease unsupported")
)

// Lease is one OCR run's slot on the host (D3). It is an OS-backed advisory
// lock on a private per-user file shared by every ACP child process of the
// user: a claim while every slot is held reports busy without polling or
// queuing, the kernel releases the lock automatically if the owning process
// exits abruptly (no PID file is written, read or guessed), and the claim is
// held until the caller releases it — through process cleanup when the runner
// holds one.
type Lease struct {
	file *os.File
}

// AcquireLease claims the first free of the host's OCR slots in dir without
// blocking. It returns CodeBusy when all of them are held, CodeCancelled when
// ctx is already done, CodeUnsupportedPlatform on a platform without advisory
// file locks, and CodeLeaseUnsafe for a state directory that is not private to
// the user.
func AcquireLease(ctx context.Context, dir string, slots int) (*Lease, error) {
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
	if slots < 1 {
		slots = 1
	}
	for slot := 0; slot < slots; slot++ {
		lease, err := acquireSlot(dir, slot)
		if err == nil {
			return lease, nil
		}
		if CodeOf(err) != CodeBusy {
			return nil, err
		}
	}
	return nil, errorWith(CodeBusy)
}

// acquireSlot tries to claim one slot's lock file. A held slot answers
// CodeBusy so the caller moves on to the next one.
func acquireSlot(dir string, slot int) (*Lease, error) {
	f, err := openLeaseFile(filepath.Join(dir, leaseSlotName(slot)))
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

// WaitLease is AcquireLease that waits while every slot is held, trying again
// every two seconds until ctx is done or wait has passed. It answers CodeBusy
// after wait, and CodeCancelled when ctx ends first.
func WaitLease(ctx context.Context, dir string, slots int, wait time.Duration) (*Lease, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	deadline := time.Now().Add(wait)
	for {
		if ctx.Err() != nil {
			return nil, errorWith(CodeCancelled)
		}
		lease, err := AcquireLease(ctx, dir, slots)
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
