package agentregistry

// What is installed under dir, and what became of it. An installed version is
// <dir>/<id>/<version>, and every question a caller has about one is answered
// from the record beside its files: which command belongs to which version,
// whether that command is still the one that was unpacked, what may be kept
// beside it, and how to remove it without reaching outside.
//
// Nothing here lists a directory it was not asked about, and nothing here
// trusts a name from a record, a caller or a link: the id and the version must
// be the shapes the registry publishes, and the filesystem calls go through one
// os.Root on dir.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Installed answers the record a command belongs to: the record of
// <dir>/<id>/<version>, when that directory has one whose Cmd names this file.
// ok is false for a command that is not in one of those directories, for one
// whose directory has no record, and for one whose record names another file.
//
// Paths are compared cleaned, and dir is resolved through its links first, so a
// command written with the path the filesystem gave — /private/tmp/… on a
// machine whose /tmp is a link — is the same install as one written with the
// path Marshal was told. The version directory answered is under dir as this
// Installer names it, so a command built from it is one Install would have
// answered with.
func (i *Installer) Installed(command string) (Record, string, bool) {
	if command == "" || !filepath.IsAbs(command) {
		return Record{}, "", false
	}
	want := filepath.Clean(command)
	for _, base := range i.installRoots() {
		rel, err := filepath.Rel(base, want)
		if err != nil {
			continue
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		// <id>/<version>/<the command's path inside the version>
		if len(parts) < 3 {
			continue
		}
		id, version := parts[0], parts[1]
		if !idPattern.MatchString(id) || !versionPattern.MatchString(version) {
			continue
		}
		cmd := path.Clean(strings.Join(parts[2:], "/"))
		rec, ok := i.readInstalled(base, id, version)
		if !ok {
			continue
		}
		if named, err := commandPath(rec.Cmd); err != nil || named != cmd {
			continue
		}
		return rec, filepath.Join(i.dir, id, version), true
	}
	return Record{}, "", false
}

// installRoots is dir as a command may name it: the path Marshal was given, and
// the path its links resolve to. A machine whose temporary directory is a link
// writes one and answers the other, and both name the same version.
func (i *Installer) installRoots() []string {
	dir, err := filepath.Abs(i.dir)
	if err != nil {
		return nil
	}
	dir = filepath.Clean(dir)
	out := []string{dir}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil && resolved != dir {
		out = append(out, resolved)
	}
	return out
}

// readInstalled is the record of <dir>/<id>/<version>, when it is one of that
// directory: a record is only a version of the id it names, in the version it
// says it is.
func (i *Installer) readInstalled(base, id, version string) (Record, bool) {
	root, err := os.OpenRoot(base)
	if err != nil {
		return Record{}, false
	}
	defer root.Close()
	rec, ok := readVersion(root, path.Join(id, version))
	if !ok || rec.ID != id || rec.Version != version {
		return Record{}, false
	}
	return rec, true
}

// Versions are the installed versions of id, newest install first, and by
// version order when two were installed at the same moment. A directory of id
// without a record that names it is not a version and is left out, and an id
// with nothing installed answers none.
func (i *Installer) Versions(id string) ([]Record, error) {
	if !idPattern.MatchString(id) {
		return nil, fmt.Errorf("agent registry: versions: %q is not an id Marshal keeps", id)
	}
	root, err := os.OpenRoot(i.dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("agent registry: versions: %w", err)
	}
	defer root.Close()
	d, err := root.Open(id)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("agent registry: versions: %w", err)
	}
	defer d.Close()
	entries, err := d.ReadDir(-1)
	if err != nil {
		return nil, fmt.Errorf("agent registry: versions: %w", err)
	}
	out := make([]Record, 0, len(entries))
	for _, entry := range entries {
		version := entry.Name()
		if !versionPattern.MatchString(version) {
			continue
		}
		if rec, ok := readVersion(root, path.Join(id, version)); ok && rec.ID == id && rec.Version == version {
			out = append(out, rec)
		}
	}
	sort.SliceStable(out, func(a, b int) bool {
		if !out[a].InstalledAt.Equal(out[b].InstalledAt) {
			return out[a].InstalledAt.After(out[b].InstalledAt)
		}
		return compareVersions(out[a].Version, out[b].Version) > 0
	})
	return out, nil
}

// Changed reports whether an installed program is no longer what was unpacked. A
// program that is missing, or is no longer a regular file, has changed: it is
// not the one that was installed.
//
// The answer is kept by the program's path, size and modification time, so a
// list that asks about every installed entry reads each program once rather than
// once per question. An install and a removal forget what was kept, because they
// are the moments the files it describes change without being asked.
func (i *Installer) Changed(rec Record) (bool, error) {
	name := i.programPath(rec)
	if name == "" {
		return true, nil
	}
	fi, err := os.Stat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return true, nil
	case err != nil:
		return false, fmt.Errorf("agent registry: versions: read %s: %w", rec.Cmd, err)
	case !fi.Mode().IsRegular():
		return true, nil
	}
	if sum, ok := i.hashed.lookup(name, fi); ok {
		return !strings.EqualFold(sum, rec.CmdSHA256), nil
	}
	hash := i.hash
	if hash == nil {
		hash = hashFile
	}
	sum, err := hash(name)
	if err != nil {
		return false, fmt.Errorf("agent registry: versions: hash %s: %w", rec.Cmd, err)
	}
	i.hashed.remember(name, fi, sum)
	return !strings.EqualFold(sum, rec.CmdSHA256), nil
}

// programPath is where a record's program is, or "" when the record does not
// name something this package keeps: an id, a version and a command that are all
// inside <dir>/<id>/<version>.
func (i *Installer) programPath(rec Record) string {
	if !idPattern.MatchString(rec.ID) || !versionPattern.MatchString(rec.Version) {
		return ""
	}
	rel, err := commandPath(rec.Cmd)
	if err != nil {
		return ""
	}
	return filepath.Join(i.dir, rec.ID, rec.Version, filepath.FromSlash(rel))
}

// Remove deletes one installed version. The id and the version must be the
// shapes the registry uses, so neither can name a path, and the directory is
// deleted through os.Root, so a link left inside it cannot reach out of it.
// When it was the id's last version, the id's directory goes too.
//
// A version that is not there is already removed.
func (i *Installer) Remove(id, version string) error {
	if !idPattern.MatchString(id) || !versionPattern.MatchString(version) {
		return fmt.Errorf("agent registry: remove: %q %q is not an id and a version Marshal keeps", id, version)
	}
	root, err := os.OpenRoot(i.dir)
	if err != nil {
		return fmt.Errorf("agent registry: remove: %w", err)
	}
	defer root.Close()
	if err := root.RemoveAll(path.Join(id, version)); err != nil {
		return fmt.Errorf("agent registry: remove: %w", err)
	}
	i.hashed.forget()
	// The id's directory holds nothing now, or holds another version: Remove
	// refuses rather than deleting a directory with anything in it.
	_ = root.Remove(id)
	return nil
}

// Prune keeps keep and the newest other version of id, and removes the rest:
// the version an update went to and the one to go back to, and nothing older.
// Nothing is removed when there is one version, or when keep is the only one.
func (i *Installer) Prune(id, keep string) error {
	if !idPattern.MatchString(id) || !versionPattern.MatchString(keep) {
		return fmt.Errorf("agent registry: prune: %q %q is not an id and a version Marshal keeps", id, keep)
	}
	versions, err := i.Versions(id)
	if err != nil {
		return err
	}
	kept := map[string]bool{keep: true}
	for _, rec := range versions {
		if rec.Version != keep {
			kept[rec.Version] = true
			break
		}
	}
	for _, rec := range versions {
		if kept[rec.Version] {
			continue
		}
		if err := i.Remove(id, rec.Version); err != nil {
			return err
		}
	}
	return nil
}

// compareVersions orders two versions of an id: a segment that is a number
// compares as a number, and anything else as text, so 1.10.0 is newer than
// 1.9.0, and a release sorts after its own prerelease.
func compareVersions(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for k := 0; k < len(as) || k < len(bs); k++ {
		var x, y string
		if k < len(as) {
			x = as[k]
		}
		if k < len(bs) {
			y = bs[k]
		}
		if c := compareSegment(x, y); c != 0 {
			return c
		}
	}
	return strings.Compare(a, b)
}

// compareSegment compares one segment of two versions, as a number when both
// are numbers and as text otherwise.
func compareSegment(x, y string) int {
	if isNumber(x) && isNumber(y) {
		x, y = strings.TrimLeft(x, "0"), strings.TrimLeft(y, "0")
		if len(x) != len(y) {
			if len(x) < len(y) {
				return -1
			}
			return 1
		}
	}
	return strings.Compare(x, y)
}

// isNumber reports whether a version segment is a number.
func isNumber(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// hashedFile is what one program's bytes hashed to, and the size and
// modification time they had when they were read.
type hashedFile struct {
	size int64
	mod  time.Time
	sum  string
}

// hashCache is what Changed answered, by the path, size and modification time
// of the program it was asked about. A program that has been written since has
// another size or another time, so its old answer is not used; one that has not
// is read once however many questions are asked about it.
type hashCache struct {
	mu      sync.Mutex
	entries map[string]hashedFile
}

// newHashCache is an empty cache.
func newHashCache() *hashCache {
	return &hashCache{entries: make(map[string]hashedFile)}
}

// lookup is what a program hashed to when it had this size and time, if it has
// been read before.
func (c *hashCache) lookup(name string, fi fs.FileInfo) (string, bool) {
	if c == nil {
		return "", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[name]
	if !ok || entry.size != fi.Size() || !entry.mod.Equal(fi.ModTime()) {
		return "", false
	}
	return entry.sum, true
}

// remember keeps what a program hashed to.
func (c *hashCache) remember(name string, fi fs.FileInfo, sum string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[name] = hashedFile{size: fi.Size(), mod: fi.ModTime(), sum: sum}
}

// forget drops every answer, for a moment the files under dir changed without
// this cache being told: an install, or a removal.
func (c *hashCache) forget() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = make(map[string]hashedFile)
}

// hashFile is the sha256 of a file's bytes, in the lower-case hex a record
// carries, as the unpacker hashed the program it wrote.
func hashFile(name string) (string, error) {
	f, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}
