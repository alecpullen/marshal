package agentregistry

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// The states a Progress reports, in the order an install reaches them.
const (
	StateDownloading = "downloading"
	StateChecking    = "checking"
	StateUnpacking   = "unpacking"
	StateDone        = "done"
	StateFailed      = "failed"
	StateCancelled   = "cancelled"
)

// The bounds DefaultLimits answers with.
const (
	defaultArchive   = 1 << 30 // 1 GiB
	defaultUnpacked  = 3 << 30 // 3 GiB
	defaultFreeAfter = 1 << 30 // 1 GiB
	defaultFiles     = 50_000
	defaultDownload  = 30 * time.Minute
)

// Request is the one thing a person confirmed.
type Request struct {
	ID, Version, Archive, SHA256 string
}

// Record is marshal-install.json in an installed version's directory.
type Record struct {
	ID          string    `json:"id"`
	Version     string    `json:"version"`
	Archive     string    `json:"archive"`
	SHA256      string    `json:"sha256"`     // the archive that was confirmed
	Cmd         string    `json:"cmd"`        // relative, slash-separated
	CmdSHA256   string    `json:"cmd_sha256"` // the program as it was unpacked
	InstalledAt time.Time `json:"installed_at"`
}

// Progress is one report of an install in flight. State is one of the State
// constants; Total is 0 when the server did not say how large the archive is,
// and Error carries a person's sentence when State is failed or cancelled.
type Progress struct {
	ID, Version string
	State       string // downloading, checking, unpacking, done, failed, cancelled
	Received    int64
	Total       int64 // 0 when the server did not say
	Error       string
}

// Limits bound a download and what it unpacks to.
type Limits struct {
	Archive, Unpacked, FreeAfter int64
	Files                        int
	Download                     time.Duration
}

// DefaultLimits is what an install allows when nothing says otherwise: a
// gigabyte to download, three to unpack into, a gigabyte left free, fifty
// thousand files, and half an hour.
func DefaultLimits() Limits {
	return Limits{
		Archive:   defaultArchive,
		Unpacked:  defaultUnpacked,
		FreeAfter: defaultFreeAfter,
		Files:     defaultFiles,
		Download:  defaultDownload,
	}
}

// The errors an install answers. ErrChanged, ErrUnsafe and ErrProgram belong to
// the request check and the unpacker; they are declared here so one list says
// what an install can refuse.
var (
	ErrBusy     = errors.New("agent registry: another install is running")
	ErrChanged  = errors.New("agent registry: the registry changed since it was shown")
	ErrChecksum = errors.New("agent registry: the download is not the one that was confirmed")
	ErrUnsafe   = errors.New("agent registry: the archive is not safe to unpack")
	ErrNoSpace  = errors.New("agent registry: not enough free space")
	ErrProgram  = errors.New("agent registry: the archive carries a program this machine's user installs")
)

// Installer installs registry entries under one directory. One directory is one
// host's set of installed agents: <dir>/<id>/<version>, with install.lock and
// .staging beside them.
type Installer struct {
	dir    string
	http   *http.Client
	limits Limits
	now    func() time.Time

	// free is the bytes an unprivileged writer can still use on the filesystem
	// holding a path, and whether this platform can say. It is a field so a
	// test can describe a full disk without filling one.
	free func(path string) (int64, bool)

	// allowed is the address a download may reach beyond the public rules. It
	// is nil in production, and a test names its own server's address with it.
	allowed func(net.IP) bool

	// lookup resolves a name, so a request that goes through a proxy can be
	// checked by the addresses it resolves to.
	lookup func(ctx context.Context, host string) ([]net.IP, error)

	// hash reads a program and answers the sha256 of its bytes. It is a field
	// so a test can count how often a program is read; Changed keeps its answer
	// by the program's size and modification time, so an unchanged program is
	// read once.
	hash func(name string) (string, error)

	// hashed is what Changed answered before, by the path, size and modification
	// time it read. An install and a removal reset it, because they are the
	// moments the files it describes change without being asked.
	hashed *hashCache
}

// NewInstaller installs under dir. client dials no private address: its
// transport is wrapped so that every connection is checked on the address it
// is made to, after the name was resolved.
//
// A zero field of limits takes DefaultLimits' value, so a caller that cares
// about one bound names that one and leaves the rest.
func NewInstaller(dir string, client *http.Client, limits Limits, now func() time.Time) *Installer {
	if client == nil {
		client = &http.Client{}
	}
	if now == nil {
		now = time.Now
	}
	limits = withDefaults(limits)
	return &Installer{
		dir:    dir,
		http:   client,
		limits: limits,
		now:    now,
		free:   freeSpace,
		lookup: lookupIPs,
		hash:   hashFile,
		hashed: newHashCache(),
	}
}

// withDefaults fills the bounds a caller left out.
func withDefaults(l Limits) Limits {
	d := DefaultLimits()
	if l.Archive <= 0 {
		l.Archive = d.Archive
	}
	if l.Unpacked <= 0 {
		l.Unpacked = d.Unpacked
	}
	if l.FreeAfter <= 0 {
		l.FreeAfter = d.FreeAfter
	}
	if l.Files <= 0 {
		l.Files = d.Files
	}
	if l.Download <= 0 {
		l.Download = d.Download
	}
	return l
}

// Install runs one install to its end, reporting to progress. It answers the
// record, and the directory it is in.
//
// One install runs at a time on a machine: the lock is the directory's, so a
// second caller — in this process or another — is answered ErrBusy at once
// rather than waiting behind a download. Holding it, whatever a previous
// install left staged is deleted before a fresh stage is made, so an install
// that was killed loses only its download.
//
// An install that fails leaves nothing of its own behind: the stage is deleted,
// and the version directory is only ever written by the step that renames the
// finished tree into place.
func (i *Installer) Install(ctx context.Context, req Request, t Target, progress func(Progress)) (Record, string, error) {
	p := newProgress(i, req, progress)
	// The request is checked before anything is made or fetched: an id or a
	// version Marshal does not keep is answered without a download, a stage or
	// a lock.
	if err := requestError(req); err != nil {
		return Record{}, "", p.failed(err)
	}
	if err := cancelled(ctx); err != nil {
		return Record{}, "", p.failed(err)
	}
	if err := i.prepare(); err != nil {
		return Record{}, "", p.failed(err)
	}
	lock, err := lockInstall(i.dir)
	if err != nil {
		return Record{}, "", p.failed(err)
	}
	defer lock.release()

	stage, err := i.freshStage()
	if err != nil {
		return Record{}, "", p.failed(err)
	}
	defer func() {
		// The stage holds this install's download and the tree it unpacked;
		// once the tree is in place as a version, none of it is needed. A
		// stage that is not removed here is cleared by the next install.
		_ = os.RemoveAll(stage)
	}()

	p.send(StateDownloading, "")
	archive, err := i.download(ctx, req, stage, p)
	if err != nil {
		return Record{}, "", p.failed(err)
	}
	rec, root, err := i.unpackAndRecord(ctx, req, t, stage, archive, p)
	if err != nil {
		return Record{}, "", p.failed(err)
	}
	// What was hashed before does not describe what is under dir now: a
	// program was written, or one was replaced.
	i.hashed.forget()
	p.received, p.total = archive.Size, archive.Size
	p.send(StateDone, "")
	return rec, root, nil
}

// requestError is why a request is not one Marshal keeps: an id and a version
// in the registry's own shapes. It is checked at the top of Install, so a bad
// request does no work, and again where the version is placed, so no other
// caller of place can skip it.
func requestError(req Request) error {
	if !idPattern.MatchString(req.ID) || !versionPattern.MatchString(req.Version) {
		return fmt.Errorf("agent registry: install: %q %q is not an id and a version Marshal keeps", req.ID, req.Version)
	}
	return nil
}

// prepare makes the install directory, private, when it is not there.
func (i *Installer) prepare() error {
	if err := os.MkdirAll(i.dir, 0o700); err != nil {
		return fmt.Errorf("agent registry: make the install directory: %w", err)
	}
	return nil
}

// freshStage deletes whatever a previous install left in dir/.staging — a
// download that was killed, a tree that was never renamed — and makes a new,
// private directory for this install's files.
func (i *Installer) freshStage() (string, error) {
	staging := filepath.Join(i.dir, stagingDirName)
	if err := os.MkdirAll(staging, 0o700); err != nil {
		return "", fmt.Errorf("agent registry: make the staging directory: %w", err)
	}
	entries, err := os.ReadDir(staging)
	if err != nil {
		return "", fmt.Errorf("agent registry: read the staging directory: %w", err)
	}
	for _, entry := range entries {
		// A name from ReadDir is one path element, and RemoveAll removes a
		// symbolic link rather than what it points at, so nothing here can be
		// made to reach outside the staging directory.
		if err := os.RemoveAll(filepath.Join(staging, entry.Name())); err != nil {
			return "", fmt.Errorf("agent registry: clear the staging directory: %w", err)
		}
	}
	stage, err := os.MkdirTemp(staging, "install-")
	if err != nil {
		return "", fmt.Errorf("agent registry: make a staging directory: %w", err)
	}
	return stage, nil
}

// unpackAndRecord lives in unpack.go: it turns the archive this install
// downloaded into a version directory and the record that says what it is.

// progress is one install's reports to the person who asked for it. It keeps
// what has arrived so a report the unpacker sends carries the same figures.
type progress struct {
	report  func(Progress)
	id      string
	version string
	now     func() time.Time
	last    time.Time

	received int64
	total    int64
}

// newProgress is the reporter for one install; a nil report is a person who
// asked to be told nothing.
func newProgress(i *Installer, req Request, report func(Progress)) *progress {
	return &progress{report: report, id: req.ID, version: req.Version, now: i.now}
}

// send reports a state. It is unconditional: the end of an install is always
// reported, whatever the throttle allowed before it.
func (p *progress) send(state, message string) {
	p.last = p.now()
	if p.report == nil {
		return
	}
	p.report(Progress{
		ID:       p.id,
		Version:  p.version,
		State:    state,
		Received: p.received,
		Total:    p.total,
		Error:    message,
	})
}

// tick reports how much has arrived, at most four times a second: a person
// needs to know a download is moving, not every read of it.
func (p *progress) tick(received int64) {
	p.received = received
	if now := p.now(); now.Sub(p.last) < progressEvery {
		return
	}
	p.send(StateDownloading, "")
}

// failed reports the end of an install that did not finish, in the state the
// error means: an end of ctx is cancelled, and anything else is failed. It
// answers the error unchanged, so a caller writes "return p.failed(err)".
func (p *progress) failed(err error) error {
	state := StateFailed
	if errors.Is(err, context.Canceled) {
		state = StateCancelled
	}
	p.send(state, err.Error())
	return err
}

// humanBytes is a byte count as a person reads it.
func humanBytes(n int64) string {
	const unit = 1000
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.3g %cB", float64(n)/float64(div), "kMGTPE"[exp])
}
