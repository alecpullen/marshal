package agentregistry

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"marshal/internal/extagent"
)

const (
	// treeDirName is the directory an archive unpacks into, inside its stage.
	// It is what becomes <dir>/<id>/<version>.
	treeDirName = "tree"

	// recordName is the record of what was installed, in an installed
	// version's directory.
	recordName = "marshal-install.json"

	// linkTargetMax is the longest target Marshal reads from a symbolic link an
	// archive holds. A target is a path, and no path is this long.
	linkTargetMax = 4096
)

// The modes an unpack keeps: a directory, a file, and a file that was
// executable. Set-user, set-group and sticky bits, owners, times and extended
// attributes are not kept.
const (
	dirMode  fs.FileMode = 0o755
	fileMode fs.FileMode = 0o644
	execMode fs.FileMode = 0o755
)

// The bytes a format is recognized by. An archive's address does not always
// name a file — one address in the registry is a query string — so what Marshal
// unpacks by is what the bytes are, and never what a name says.
var (
	gzipMagic   = []byte{0x1f, 0x8b}
	bzip2Magic  = []byte("BZh")
	zipMagics   = [][]byte{[]byte("PK\x03\x04"), []byte("PK\x05\x06"), []byte("PK\x07\x08")}
	elfMagic    = []byte("\x7fELF")
	machoMagics = [][]byte{
		{0xfe, 0xed, 0xfa, 0xce}, // a Mach-O program, thirty-two bit
		{0xfe, 0xed, 0xfa, 0xcf}, // a Mach-O program, sixty-four bit
		{0xce, 0xfa, 0xed, 0xfe}, // the same, little-endian
		{0xcf, 0xfa, 0xed, 0xfe},
		{0xca, 0xfe, 0xba, 0xbe}, // a universal binary
		{0xbe, 0xba, 0xfe, 0xca},
	}
)

// archiveKind is the format an archive's own bytes name.
type archiveKind int

const (
	notAnArchive archiveKind = iota
	tarGzip                  // gzip holding a tar
	tarBzip2                 // bzip2 holding a tar
	zipArchive               // zip
	rawProgram               // the program itself
)

// unpackAndRecord turns the archive this install downloaded into a version
// directory and the record that says what it is. The version directory is made
// by renaming the unpacked tree into place, so nothing that fails here leaves a
// directory of a version behind.
func (i *Installer) unpackAndRecord(ctx context.Context, req Request, t Target, stage string, archive downloaded, p *progress) (Record, string, error) {
	p.send(StateUnpacking, "")
	if err := cancelled(ctx); err != nil {
		return Record{}, "", err
	}
	rec, err := i.unpack(ctx, req, t, archive.Path, stage)
	if err != nil {
		return Record{}, "", err
	}
	return i.place(req, stage, rec)
}

// unpack writes the archive at archivePath into the stage's tree, and answers
// the record of what it holds. Every file, directory and link is made through
// one os.Root on that tree, so a path or a link an archive names that reaches
// out of the tree is refused by the filesystem as well as by the checks here.
func (i *Installer) unpack(ctx context.Context, req Request, t Target, archivePath, stage string) (Record, error) {
	tree := filepath.Join(stage, treeDirName)
	if err := os.MkdirAll(tree, dirMode); err != nil {
		return Record{}, fmt.Errorf("agent registry: unpack: %w", err)
	}
	// A directory's mode is a directory's, whatever this machine's umask is.
	if err := os.Chmod(tree, dirMode); err != nil {
		return Record{}, fmt.Errorf("agent registry: unpack: %w", err)
	}
	root, err := os.OpenRoot(tree)
	if err != nil {
		return Record{}, fmt.Errorf("agent registry: unpack: %w", err)
	}
	defer root.Close()

	kind, err := archiveKindOf(archivePath)
	if err != nil {
		return Record{}, err
	}
	u := &unpacker{
		root:   root,
		limits: i.limits,
		seen:   make(map[string]entryKind),
		links:  make(map[string]bool),
	}
	if err := u.write(ctx, kind, archivePath, t); err != nil {
		return Record{}, err
	}
	cmd, sum, err := u.command(t.Cmd)
	if err != nil {
		return Record{}, err
	}
	if err := refuseOwnProgram(tree); err != nil {
		return Record{}, err
	}
	rec := Record{
		ID:          req.ID,
		Version:     req.Version,
		Archive:     req.Archive,
		SHA256:      req.SHA256,
		Cmd:         cmd,
		CmdSHA256:   sum,
		InstalledAt: i.now(),
	}
	if err := writeRecord(root, rec); err != nil {
		return Record{}, err
	}
	return rec, nil
}

// archiveKindOf answers the format a file is in, read from its first bytes.
func archiveKindOf(name string) (archiveKind, error) {
	f, err := os.Open(name)
	if err != nil {
		return notAnArchive, fmt.Errorf("agent registry: unpack: %w", err)
	}
	defer f.Close()
	head := make([]byte, 4)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return notAnArchive, fmt.Errorf("agent registry: unpack: %w", err)
	}
	head = head[:n]
	switch {
	case bytes.HasPrefix(head, gzipMagic):
		return tarGzip, nil
	case bytes.HasPrefix(head, bzip2Magic):
		return tarBzip2, nil
	}
	for _, magic := range zipMagics {
		if bytes.HasPrefix(head, magic) {
			return zipArchive, nil
		}
	}
	if bytes.HasPrefix(head, elfMagic) {
		return rawProgram, nil
	}
	for _, magic := range machoMagics {
		if bytes.HasPrefix(head, magic) {
			return rawProgram, nil
		}
	}
	return notAnArchive, fmt.Errorf("%w: not an archive Marshal can read", ErrUnsafe)
}

// entryKind is what an archive's entry is, as far as an install cares: a
// directory, or something written with a name.
type entryKind int

const (
	entryDir entryKind = iota
	entryFile
)

// unpacker writes one tree, and remembers what it has written so that an
// archive cannot write a path twice or reach through a link it made.
type unpacker struct {
	root   *os.Root
	limits Limits

	seen    map[string]entryKind // by case-folded path
	links   map[string]bool      // the links this archive holds, by case-folded path
	pending []linkEntry

	// entries is how many files, directories and links have been written,
	// against Limits.Files: every one of them is a syscall, so every one is
	// charged, and a tree of empty directories cannot be unpacked for free.
	entries int
	used    int64
}

// linkEntry is a symbolic link an archive holds. None is made until every
// entry of the archive has been read, so that no file can be written through
// one.
type linkEntry struct {
	name   string // inside the tree, slash-separated
	target string // the archive's own text
}

// write reads the archive and writes every entry it holds.
func (u *unpacker) write(ctx context.Context, kind archiveKind, archivePath string, t Target) error {
	switch kind {
	case rawProgram:
		return u.program(ctx, archivePath, t.Cmd)
	case tarGzip, tarBzip2:
		return u.tarball(ctx, kind, archivePath)
	case zipArchive:
		return u.zipball(ctx, archivePath)
	}
	return fmt.Errorf("%w: not an archive Marshal can read", ErrUnsafe)
}

// program is an archive that is a program itself, named for the base name of
// the command the entry wants: there is nothing to unpack, only to write.
func (u *unpacker) program(ctx context.Context, archivePath, cmd string) error {
	rel, err := commandPath(cmd)
	if err != nil {
		return err
	}
	f, err := os.Open(archivePath)
	if err != nil {
		return fmt.Errorf("agent registry: unpack: %w", err)
	}
	defer f.Close()
	if err := cancelled(ctx); err != nil {
		return err
	}
	return u.file(rel, execMode, f)
}

// tarball reads a tar, compressed with gzip or bzip2.
func (u *unpacker) tarball(ctx context.Context, kind archiveKind, archivePath string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return fmt.Errorf("agent registry: unpack: %w", err)
	}
	defer f.Close()

	var body io.Reader = f
	switch kind {
	case tarGzip:
		zr, err := gzip.NewReader(f)
		if err != nil {
			return u.readError("", err)
		}
		defer zr.Close()
		body = zr
	case tarBzip2:
		body = bzip2.NewReader(f)
	}

	tr := tar.NewReader(body)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return u.readError("", err)
		}
		if err := cancelled(ctx); err != nil {
			return err
		}
		rel, err := u.entryPath(hdr.Name)
		if err != nil {
			return err
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			err = u.dir(rel)
		case tar.TypeReg, tar.TypeRegA:
			err = u.file(rel, fs.FileMode(hdr.Mode).Perm(), tr)
		case tar.TypeSymlink:
			err = u.link(rel, hdr.Linkname)
		case tar.TypeLink:
			return u.unsafe(hdr.Name, "is a hard link")
		case tar.TypeChar, tar.TypeBlock:
			return u.unsafe(hdr.Name, "is a device")
		case tar.TypeFifo:
			return u.unsafe(hdr.Name, "is a FIFO")
		case tar.TypeXHeader, tar.TypeXGlobalHeader:
			// The tar reader has already read these, and they name no path.
			continue
		default:
			return u.unsafe(hdr.Name, "is not a kind of entry a program's archive holds")
		}
		if err != nil {
			return err
		}
	}
	return u.makeLinks()
}

// zipball reads a zip.
func (u *unpacker) zipball(ctx context.Context, archivePath string) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return u.readError("", err)
	}
	defer zr.Close()

	for _, f := range zr.File {
		if err := cancelled(ctx); err != nil {
			return err
		}
		rel, err := u.entryPath(f.Name)
		if err != nil {
			return err
		}
		mode := f.Mode()
		switch {
		case mode&fs.ModeSymlink != 0:
			target, err := u.linkTarget(f)
			if err != nil {
				return err
			}
			if err := u.link(rel, target); err != nil {
				return err
			}
		case mode.IsDir():
			if err := u.dir(rel); err != nil {
				return err
			}
		case mode&fs.ModeDevice != 0:
			return u.unsafe(f.Name, "is a device")
		case mode&fs.ModeNamedPipe != 0:
			return u.unsafe(f.Name, "is a FIFO")
		case mode&fs.ModeSocket != 0:
			return u.unsafe(f.Name, "is a socket")
		default:
			rc, err := f.Open()
			if err != nil {
				return u.readError(f.Name, err)
			}
			err = u.file(rel, mode.Perm(), rc)
			_ = rc.Close()
			if err != nil {
				return err
			}
		}
	}
	return u.makeLinks()
}

// linkTarget is a zip's symbolic link target: the body of its entry.
func (u *unpacker) linkTarget(f *zip.File) (string, error) {
	rc, err := f.Open()
	if err != nil {
		return "", u.readError(f.Name, err)
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, linkTargetMax+1))
	if err != nil {
		return "", u.readError(f.Name, err)
	}
	if len(data) > linkTargetMax {
		return "", u.unsafe(f.Name, "holds a link target longer than Marshal reads")
	}
	return string(data), nil
}

// entryPath is an entry's name as a path inside the tree, or the refusal of a
// name Marshal will not write: absolute, out of the tree once cleaned, or
// carrying a character a path on this machine cannot hold.
func (u *unpacker) entryPath(name string) (string, error) {
	switch {
	case name == "":
		return "", u.unsafe(name, "names no path")
	case strings.ContainsRune(name, 0):
		return "", u.unsafe(name, "holds a NUL")
	case strings.ContainsRune(name, '\\'):
		return "", u.unsafe(name, "holds a backslash")
	case path.IsAbs(name):
		return "", u.unsafe(name, "is an absolute path")
	}
	clean := path.Clean(name)
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", u.unsafe(name, "leaves the tree")
	}
	return clean, nil
}

// dir writes a directory.
func (u *unpacker) dir(rel string) error {
	if rel == "." {
		// The tree itself, which is already there.
		return nil
	}
	if err := u.admit(rel, entryDir); err != nil {
		return err
	}
	if err := u.mkdirs(rel); err != nil {
		return err
	}
	u.seen[foldPath(rel)] = entryDir
	return nil
}

// file writes a file, counting what is written rather than what a header
// claims, and gives it the one mode an unpack keeps: executable when the
// archive had any execute bit, and 0644 when it had none.
func (u *unpacker) file(rel string, perm fs.FileMode, r io.Reader) error {
	if rel == "." {
		return u.unsafe(rel, "names the tree itself")
	}
	if err := u.admit(rel, entryFile); err != nil {
		return err
	}
	if err := u.count(rel); err != nil {
		return err
	}
	if parent := path.Dir(rel); parent != "." {
		if err := u.mkdirs(parent); err != nil {
			return err
		}
	}
	f, err := u.root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fileMode)
	if err != nil {
		return u.writeError(rel, err)
	}
	written, err := u.copy(f, r, rel)
	if cerr := f.Close(); err == nil && cerr != nil {
		err = u.writeError(rel, cerr)
	}
	if err != nil {
		return err
	}
	u.used += written
	if err := u.root.Chmod(rel, modeFor(perm)); err != nil {
		return u.writeError(rel, err)
	}
	u.seen[foldPath(rel)] = entryFile
	return nil
}

// link remembers a symbolic link. Nothing is made until every entry has been
// read: see makeLinks.
func (u *unpacker) link(rel, target string) error {
	if rel == "." {
		return u.unsafe(rel, "names the tree itself")
	}
	if err := u.admit(rel, entryFile); err != nil {
		return err
	}
	if why := linkProblem(rel, target); why != "" {
		return u.unsafe(rel, "is a link that "+why)
	}
	if err := u.count(rel); err != nil {
		return err
	}
	u.seen[foldPath(rel)] = entryFile
	u.links[foldPath(rel)] = true
	u.pending = append(u.pending, linkEntry{name: rel, target: target})
	return nil
}

// makeLinks makes every symbolic link the archive holds, after every file, so
// that no file was written through one.
func (u *unpacker) makeLinks() error {
	for _, l := range u.pending {
		if parent := path.Dir(l.name); parent != "." {
			if err := u.mkdirs(parent); err != nil {
				return err
			}
		}
		if err := u.root.Symlink(l.target, l.name); err != nil {
			return u.writeError(l.name, err)
		}
	}
	u.pending = nil
	return nil
}

// count charges one entry of the tree — a file, a directory or a link —
// against the install's bound, and refuses the one that would be too many.
// Every entry costs the syscalls that write it, whatever kind it is, so a
// directory or a link is charged like a file and an archive of empty
// directories cannot be unpacked for free.
func (u *unpacker) count(rel string) error {
	if u.entries >= u.limits.Files {
		return u.unsafe(rel, "is one of more entries than an install accepts")
	}
	u.entries++
	return nil
}

// admit refuses a path an archive may not write: one that repeats what it
// already wrote — compared case folded, because a machine's filesystem may
// fold case too — or one under a link, which is how a file would be written
// somewhere the archive did not name.
func (u *unpacker) admit(rel string, kind entryKind) error {
	key := foldPath(rel)
	if prev, ok := u.seen[key]; ok && !(prev == entryDir && kind == entryDir) {
		return u.unsafe(rel, "repeats a path the archive already wrote")
	}
	for _, ancestor := range ancestorsOf(rel) {
		if u.links[foldPath(ancestor)] {
			return u.unsafe(rel, "is under a link")
		}
	}
	return nil
}

// mkdirs makes every directory of a path that is not there.
func (u *unpacker) mkdirs(rel string) error {
	if rel == "." {
		return nil
	}
	parts := strings.Split(rel, "/")
	for i := range parts {
		if err := u.mkdir(strings.Join(parts[:i+1], "/")); err != nil {
			return err
		}
	}
	return nil
}

// mkdir makes one directory, at the mode an unpack keeps, when it is not
// already there. A directory that is made is charged before it is made, so a
// tree of empty directories is bounded like a tree of files; one that is
// already there costs nothing and is not charged again.
func (u *unpacker) mkdir(rel string) error {
	if fi, err := u.root.Stat(rel); err == nil && fi.IsDir() {
		return nil
	}
	if err := u.count(rel); err != nil {
		return err
	}
	if err := u.root.Mkdir(rel, dirMode); err != nil {
		if errors.Is(err, fs.ErrExist) {
			if fi, serr := u.root.Stat(rel); serr == nil && fi.IsDir() {
				return nil
			}
		}
		return u.writeError(rel, err)
	}
	if err := u.root.Chmod(rel, dirMode); err != nil {
		return u.writeError(rel, err)
	}
	return nil
}

// copy writes a file's body, bounded by what an install may unpack to. The
// bound is on the bytes written, not on what the entry's header says its size
// is: a header is the archive's claim, and the archive is a stranger's.
func (u *unpacker) copy(dst io.Writer, src io.Reader, rel string) (int64, error) {
	room := u.limits.Unpacked - u.used
	if room < 0 {
		room = 0
	}
	written, err := io.Copy(dst, io.LimitReader(src, room))
	if err != nil {
		return written, u.readError(rel, err)
	}
	if written < room {
		return written, nil
	}
	// The bound was reached. One byte more than the bound is one byte too
	// many, and it is not written: what is counted is what is written.
	var probe [1]byte
	switch n, perr := src.Read(probe[:]); {
	case n > 0:
		return written, u.unsafe(rel, "unpacks to more than an install accepts")
	case perr != nil && !errors.Is(perr, io.EOF):
		return written, u.readError(rel, perr)
	}
	return written, nil
}

// command is the program the archive was installed for: it must be a regular
// file inside the tree, reached through no link that leaves it. It is given the
// owner's execute bit, and hashed as it was unpacked.
func (u *unpacker) command(name string) (string, string, error) {
	rel, err := commandPath(name)
	if err != nil {
		return "", "", err
	}
	fi, err := u.root.Stat(rel)
	if err != nil {
		return "", "", fmt.Errorf("agent registry: unpack: the archive holds no command %q: %w", name, err)
	}
	if !fi.Mode().IsRegular() {
		return "", "", fmt.Errorf("agent registry: unpack: the command %q is not a regular file", name)
	}
	if err := u.root.Chmod(rel, fi.Mode().Perm()|0o100); err != nil {
		return "", "", u.writeError(rel, err)
	}
	f, err := u.root.Open(rel)
	if err != nil {
		return "", "", u.readError(rel, err)
	}
	defer f.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, f); err != nil {
		return "", "", u.readError(rel, err)
	}
	return rel, hex.EncodeToString(sum.Sum(nil)), nil
}

// commandPath is the target's command as a path inside the tree.
func commandPath(name string) (string, error) {
	bad := func() error {
		return fmt.Errorf("agent registry: unpack: the command %q is not a path inside the archive", name)
	}
	if name == "" || path.IsAbs(name) || strings.ContainsAny(name, "\x00\\") {
		return "", bad()
	}
	rel := path.Clean(name)
	if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", bad()
	}
	return rel, nil
}

// modeFor is the mode a file is written with: an execute bit stays one, and
// nothing else about the archive's mode is kept.
func modeFor(perm fs.FileMode) fs.FileMode {
	if perm&0o111 != 0 {
		return execMode
	}
	return fileMode
}

// linkProblem is why a link's target cannot be kept. A target that is absolute
// or that leaves the tree from where the link is would let the tree reach out
// of itself, and nothing an archive says is taken on trust to stay inside it.
func linkProblem(rel, target string) string {
	switch {
	case target == "":
		return "points nowhere"
	case strings.ContainsRune(target, 0):
		return "holds a NUL"
	case path.IsAbs(target):
		return "points at an absolute path"
	}
	to := path.Clean(path.Join(path.Dir(rel), target))
	if to == ".." || strings.HasPrefix(to, "../") {
		return "leaves the tree"
	}
	return ""
}

// foldPath is how two paths of one archive are compared: a machine's
// filesystem may keep one file where the archive named two.
func foldPath(rel string) string {
	return strings.ToLower(rel)
}

// ancestorsOf is every directory of a path, outermost first.
func ancestorsOf(rel string) []string {
	var out []string
	for i := 0; i < len(rel); i++ {
		if rel[i] == '/' {
			out = append(out, rel[:i])
		}
	}
	return out
}

// unsafe is the refusal of something an archive asks for, naming it. An archive
// that asks for it is not partly unpacked: the stage is thrown away and the
// person reads what was wrong.
func (u *unpacker) unsafe(name, why string) error {
	return fmt.Errorf("%w: %q %s", ErrUnsafe, name, why)
}

// readError is a failure to read an archive: bytes that do not hold what the
// format says are bytes Marshal cannot read.
func (u *unpacker) readError(rel string, err error) error {
	if rel == "" {
		return fmt.Errorf("agent registry: unpack: %w", err)
	}
	return fmt.Errorf("agent registry: unpack %q: %w", rel, err)
}

// writeError is a failure to write one entry of an archive.
func (u *unpacker) writeError(rel string, err error) error {
	return fmt.Errorf("agent registry: unpack %q: %w", rel, err)
}

// refuseOwnProgram answers ErrProgram when an archive carries a program some
// agent signs in with by itself. Marshal runs the copy the user installed and
// signed in to, and installs none of its own — and the rule is checked on the
// files, not on the entry's name, so a renamed release is refused too.
func refuseOwnProgram(tree string) error {
	programs := ownPrograms()
	if len(programs) == 0 {
		return nil
	}
	return filepath.WalkDir(tree, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("agent registry: unpack: %w", err)
		}
		if d.IsDir() {
			return nil
		}
		program, ok := programs[strings.ToLower(d.Name())]
		if !ok {
			return nil
		}
		return fmt.Errorf("%w: %s", ErrProgram, ownProgramSentence(program))
	})
}

// ownPrograms is the program of every known agent that signs in with the user's
// own copy of it, by case-folded base name.
func ownPrograms() map[string]string {
	out := make(map[string]string)
	for _, known := range extagent.Catalog() {
		if known.OwnSignIn && known.Program != "" {
			out[strings.ToLower(known.Program)] = known.Program
		}
	}
	return out
}

// ownProgramSentence is what a person reads when a release carries a program
// they install themselves.
func ownProgramSentence(program string) string {
	return fmt.Sprintf("This release carries its own copy of %s. Install it yourself, and Marshal will run the %s you have.", program, program)
}

// writeRecord writes what was installed into the tree that is about to become
// the version's directory.
func writeRecord(root *os.Root, rec Record) error {
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return fmt.Errorf("agent registry: write the record: %w", err)
	}
	data = append(data, '\n')
	if err := root.WriteFile(recordName, data, fileMode); err != nil {
		return fmt.Errorf("agent registry: write the record: %w", err)
	}
	return nil
}

// place moves the tree an install unpacked to <dir>/<id>/<version>, and answers
// the record of that directory and where it is.
//
// A version that is already there is never replaced. The same release — the
// same archive, id, version and command — is the answer as it stands. Anything
// else is a different release published under a version that is installed,
// which is ErrChanged: the install that is there is what an agent runs, and it
// is kept.
func (i *Installer) place(req Request, stage string, rec Record) (Record, string, error) {
	if err := requestError(req); err != nil {
		return Record{}, "", err
	}
	root, err := os.OpenRoot(i.dir)
	if err != nil {
		return Record{}, "", fmt.Errorf("agent registry: install: %w", err)
	}
	defer root.Close()

	tree, err := underDir(i.dir, filepath.Join(stage, treeDirName))
	if err != nil {
		return Record{}, "", err
	}
	version := path.Join(req.ID, req.Version)
	where := filepath.Join(i.dir, req.ID, req.Version)

	if _, err := root.Lstat(version); err == nil {
		existing, ok := readVersion(root, version)
		if !ok {
			return Record{}, "", fmt.Errorf("%w: %s %s is installed, and its record cannot be read", ErrChanged, req.ID, req.Version)
		}
		if !sameRecord(existing, rec) {
			return Record{}, "", fmt.Errorf("%w: %s %s is installed, and this is a different release", ErrChanged, req.ID, req.Version)
		}
		return existing, where, nil
	}
	if err := root.MkdirAll(req.ID, 0o700); err != nil {
		return Record{}, "", fmt.Errorf("agent registry: install: %w", err)
	}
	if err := root.Rename(tree, version); err != nil {
		return Record{}, "", fmt.Errorf("agent registry: install: %w", err)
	}
	return rec, where, nil
}

// sameRecord reports whether an installed record is the release this install
// was asked for: the same archive, under the same id and version, running the
// same command inside its tree. A record that says anything else describes a
// different release, whatever the version directory it sits in is called.
func sameRecord(existing, want Record) bool {
	if existing.ID != want.ID || existing.Version != want.Version || existing.Cmd != want.Cmd {
		return false
	}
	if _, err := commandPath(existing.Cmd); err != nil {
		return false
	}
	return strings.EqualFold(existing.SHA256, want.SHA256)
}

// readVersion is an installed version's record, when it has one.
func readVersion(root *os.Root, version string) (Record, bool) {
	data, err := root.ReadFile(path.Join(version, recordName))
	if err != nil {
		return Record{}, false
	}
	var rec Record
	if err := json.Unmarshal(data, &rec); err != nil {
		return Record{}, false
	}
	return rec, true
}

// underDir is a path under dir as one os.Root operation on dir names it.
func underDir(dir, name string) (string, error) {
	rel, err := filepath.Rel(dir, name)
	if err != nil {
		return "", fmt.Errorf("agent registry: install: %w", err)
	}
	rel = filepath.ToSlash(rel)
	if rel == ".." || strings.HasPrefix(rel, "../") {
		return "", fmt.Errorf("agent registry: install: %s is not under %s", name, dir)
	}
	return rel, nil
}
