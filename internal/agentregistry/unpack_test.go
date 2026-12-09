package agentregistry

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// gooseBzip2 is a tar holding goose/bin/goose, compressed with bzip2. The
// standard library writes no bzip2, so the one archive of that format a test
// needs is here as bytes.
const gooseBzip2 = "QlpoOTFBWSZTWfY1thQAANB7hMKwEABoAv6AIRB65Z5AACAACDAAuaGDTRpphMTJgIGmEeqj0BATRiGJhMAiop6QZNBo0DE0ZPSaTbqzh0JNCAU7BAelBrGDkxajVFoUSDCn3EcrNMRz2NsS2oe7vELsMOCEhg4MGI4KwFBZEYSIfWES57RZ0grj85B48lGjmMQiISb2be2LNJjfLjj4NfjN9jmM3GafEk8hilejMd6GjSPZEP4u5IpwoSHsa2wo"

// testEntryKind is what one entry of a test's archive is. It is separate from
// the unpacker's own kind because a test builds what the unpacker must refuse,
// not only what it keeps.
type testEntryKind int

const (
	testFile testEntryKind = iota
	testDir
	testLink
	testHardLink
	testDevice
	testFIFO
	testSocket
)

// anEntry is one entry of an archive a test builds, in any of the formats an
// install reads.
type anEntry struct {
	name string
	body string
	mode fs.FileMode
	link string
	kind testEntryKind
}

func aFile(name, body string, mode fs.FileMode) anEntry {
	return anEntry{name: name, body: body, mode: mode, kind: testFile}
}

func aDir(name string, mode ...fs.FileMode) anEntry {
	perm := fs.FileMode(0o755)
	if len(mode) > 0 {
		perm = mode[0]
	}
	return anEntry{name: name, mode: perm, kind: testDir}
}

func aLink(name, target string) anEntry {
	return anEntry{name: name, link: target, mode: 0o777, kind: testLink}
}

func aHardLink(name, target string) anEntry {
	return anEntry{name: name, link: target, mode: 0o644, kind: testHardLink}
}

func aDevice(name string) anEntry { return anEntry{name: name, mode: 0o600, kind: testDevice} }

func aFIFO(name string) anEntry { return anEntry{name: name, mode: 0o600, kind: testFIFO} }

func aSocket(name string) anEntry { return anEntry{name: name, mode: 0o600, kind: testSocket} }

// tarOf builds a tar of these entries.
func tarOf(t *testing.T, entries ...anEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, e := range entries {
		hdr := &tar.Header{Name: e.name, Mode: int64(e.mode & 0o7777), Linkname: e.link}
		switch e.kind {
		case testFile:
			hdr.Typeflag = tar.TypeReg
			hdr.Size = int64(len(e.body))
		case testDir:
			hdr.Typeflag = tar.TypeDir
		case testLink:
			hdr.Typeflag = tar.TypeSymlink
		case testHardLink:
			hdr.Typeflag = tar.TypeLink
		case testDevice:
			hdr.Typeflag = tar.TypeChar
			hdr.Devmajor, hdr.Devminor = 1, 1
		case testFIFO:
			hdr.Typeflag = tar.TypeFifo
		case testSocket:
			t.Fatalf("%q: a tar holds no socket", e.name)
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write the tar header of %q: %v", e.name, err)
		}
		if e.kind == testFile && e.body != "" {
			if _, err := io.WriteString(tw, e.body); err != nil {
				t.Fatalf("write the tar body of %q: %v", e.name, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close the tar: %v", err)
	}
	return buf.Bytes()
}

// gzOf compresses bytes, so a test can build an archive the standard library
// does not write itself.
func gzOf(t *testing.T, payload []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(payload); err != nil {
		t.Fatalf("compress: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close the gzip: %v", err)
	}
	return buf.Bytes()
}

// tgzOf builds a gzip of a tar of these entries, which is what most of the
// registry's archives are.
func tgzOf(t *testing.T, entries ...anEntry) []byte {
	t.Helper()
	return gzOf(t, tarOf(t, entries...))
}

// zipOf builds a zip of these entries.
func zipOf(t *testing.T, entries ...anEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		hdr := &zip.FileHeader{Name: e.name}
		mode := e.mode
		switch e.kind {
		case testFile:
			hdr.Method = zip.Store
		case testDir:
			mode = fs.ModeDir | 0o755
			if !strings.HasSuffix(hdr.Name, "/") {
				hdr.Name += "/"
			}
		case testLink:
			mode = fs.ModeSymlink | 0o777
		case testHardLink:
			t.Fatalf("%q: a zip holds no hard link", e.name)
		case testDevice:
			mode = fs.ModeDevice | fs.ModeCharDevice | 0o600
		case testFIFO:
			mode = fs.ModeNamedPipe | 0o600
		case testSocket:
			mode = fs.ModeSocket | 0o600
		}
		hdr.SetMode(mode)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatalf("write the zip header of %q: %v", e.name, err)
		}
		body := e.body
		if e.kind == testLink {
			body = e.link
		}
		if body != "" {
			if _, err := io.WriteString(w, body); err != nil {
				t.Fatalf("write the zip body of %q: %v", e.name, err)
			}
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close the zip: %v", err)
	}
	return buf.Bytes()
}

// unpackLimits are the bounds an unpack test runs under: room for the handful
// of small files a test builds, and more than any of them writes.
func unpackLimits() Limits {
	return Limits{
		Archive:   8 << 20,
		Unpacked:  1 << 20,
		FreeAfter: 1 << 20,
		Files:     20,
		Download:  10 * time.Second,
	}
}

// unpackRequest is the request an archive in a test was downloaded for.
func unpackRequest() Request {
	return Request{
		ID:      "goose",
		Version: "1.2.0",
		Archive: "https://example.com/goose.tar.gz",
		SHA256:  strings.Repeat("a", 64),
	}
}

// unpacked is what an unpack answered: the record, where its tree is, and the
// error. The stage is left in place so a test can see what was and was not
// written.
type unpacked struct {
	rec  Record
	tree string
	err  error
}

// unpackGo unpacks payload as an install of req would, without a download.
func unpackGo(t *testing.T, limits Limits, payload []byte, req Request, tgt Target) unpacked {
	t.Helper()
	i := NewInstaller(t.TempDir(), nil, limits, time.Now)
	stage := t.TempDir()
	name := filepath.Join(stage, archiveName)
	if err := os.WriteFile(name, payload, 0o600); err != nil {
		t.Fatalf("write the archive: %v", err)
	}
	rec, err := i.unpack(context.Background(), req, tgt, name, stage)
	return unpacked{rec: rec, tree: filepath.Join(stage, treeDirName), err: err}
}

// refusedInBoth unpacks entries as a tar and as a zip, and checks that each is
// refused as unsafe, naming the entry that was the reason.
func refusedInBoth(t *testing.T, named string, entries ...anEntry) {
	t.Helper()
	for _, format := range []struct {
		name  string
		build func(*testing.T, ...anEntry) []byte
	}{
		{"tar", tgzOf},
		{"zip", zipOf},
	} {
		format := format
		t.Run(format.name, func(t *testing.T) {
			got := unpackGo(t, unpackLimits(), format.build(t, entries...), unpackRequest(), Target{Cmd: "goose/bin/goose"})
			if !errors.Is(got.err, ErrUnsafe) {
				t.Fatalf("unpack error = %v, want ErrUnsafe", got.err)
			}
			if !strings.Contains(got.err.Error(), strconv.Quote(named)) {
				t.Fatalf("the refusal does not name %q: %v", named, got.err)
			}
		})
	}
}

// aGoose is the tree most tests install: a command, and something beside it.
func aGoose() []anEntry {
	return []anEntry{
		aDir("goose"),
		aDir("goose/bin"),
		aFile("goose/bin/goose", "#!/bin/sh\necho goose\n", 0o755),
	}
}

func TestAnAbsolutePathIsRefused(t *testing.T) {
	refusedInBoth(t, "/etc/marshal", append(aGoose(), aFile("/etc/marshal", "x", 0o644))...)
}

func TestAPathThatLeavesTheTreeIsRefused(t *testing.T) {
	refusedInBoth(t, "goose/../../escape", append(aGoose(), aFile("goose/../../escape", "x", 0o644))...)
}

func TestAPathWithANULOrABackslashIsRefused(t *testing.T) {
	t.Run("nul", func(t *testing.T) {
		// A tar's name cannot hold a NUL — the field is NUL-terminated — so a
		// NUL is something only a zip can ask for.
		payload := zipOf(t, append(aGoose(), aFile("goose/go\x00ose", "x", 0o644))...)
		got := unpackGo(t, unpackLimits(), payload, unpackRequest(), Target{Cmd: "goose/bin/goose"})
		if !errors.Is(got.err, ErrUnsafe) {
			t.Fatalf("unpack error = %v, want ErrUnsafe", got.err)
		}
		if !strings.Contains(got.err.Error(), strconv.Quote("goose/go\x00ose")) {
			t.Fatalf("the refusal does not name the entry: %v", got.err)
		}
	})
	t.Run("backslash", func(t *testing.T) {
		refusedInBoth(t, `goose\goose`, append(aGoose(), aFile(`goose\goose`, "x", 0o644))...)
	})
}

func TestADeviceSocketOrFIFOIsRefused(t *testing.T) {
	t.Run("tar device", func(t *testing.T) {
		refusedInBoth(t, "goose/tty", append(aGoose(), aDevice("goose/tty"))...)
	})
	t.Run("fifo", func(t *testing.T) {
		refusedInBoth(t, "goose/pipe", append(aGoose(), aFIFO("goose/pipe"))...)
	})
	t.Run("socket", func(t *testing.T) {
		// A tar holds no socket, so this one is a zip.
		payload := zipOf(t, append(aGoose(), aSocket("goose/sock"))...)
		got := unpackGo(t, unpackLimits(), payload, unpackRequest(), Target{Cmd: "goose/bin/goose"})
		if !errors.Is(got.err, ErrUnsafe) {
			t.Fatalf("unpack error = %v, want ErrUnsafe", got.err)
		}
		if !strings.Contains(got.err.Error(), "goose/sock") {
			t.Fatalf("the refusal does not name the socket: %v", got.err)
		}
	})
}

func TestAHardLinkIsRefused(t *testing.T) {
	// A zip holds no hard link, so a tar is the only archive that can ask.
	got := unpackGo(t, unpackLimits(), tgzOf(t, append(aGoose(), aHardLink("goose/goose2", "goose/bin/goose"))...),
		unpackRequest(), Target{Cmd: "goose/bin/goose"})
	if !errors.Is(got.err, ErrUnsafe) {
		t.Fatalf("unpack error = %v, want ErrUnsafe", got.err)
	}
	if !strings.Contains(got.err.Error(), "goose/goose2") {
		t.Fatalf("the refusal does not name the hard link: %v", got.err)
	}
}

func TestALinkOutOfTheTreeIsRefused(t *testing.T) {
	t.Run("absolute", func(t *testing.T) {
		refusedInBoth(t, "goose/outside", append(aGoose(), aLink("goose/outside", "/etc"))...)
	})
	t.Run("leaves the tree", func(t *testing.T) {
		refusedInBoth(t, "goose/outside", append(aGoose(), aLink("goose/outside", "../../outside"))...)
	})
}

func TestARepeatedPathIsRefused(t *testing.T) {
	t.Run("same name", func(t *testing.T) {
		refusedInBoth(t, "goose/bin/goose", append(aGoose(), aFile("goose/bin/goose", "other", 0o755))...)
	})
	t.Run("case folded", func(t *testing.T) {
		refusedInBoth(t, "goose/bin/Goose", append(aGoose(), aFile("goose/bin/Goose", "other", 0o755))...)
	})
}

func TestAnEntryUnderALinkIsRefused(t *testing.T) {
	refusedInBoth(t, "goose/link/goose2",
		append(aGoose(), aLink("goose/link", "bin"), aFile("goose/link/goose2", "other", 0o755))...)
}

func TestALinkInsideTheTreeIsKept(t *testing.T) {
	// A macOS .app is a directory of links: the framework's version, and the
	// name the loader looks for.
	entries := []anEntry{
		aDir("Goose.app"),
		aDir("Goose.app/Contents"),
		aDir("Goose.app/Contents/MacOS"),
		aDir("Goose.app/Contents/Frameworks"),
		aDir("Goose.app/Contents/Frameworks/Goat.framework"),
		aDir("Goose.app/Contents/Frameworks/Goat.framework/Versions"),
		aDir("Goose.app/Contents/Frameworks/Goat.framework/Versions/A"),
		aFile("Goose.app/Contents/frameworks-goose", "words", 0o644),
		aLink("Goose.app/Contents/Frameworks/Goat.framework/Versions/Current", "A"),
		aLink("Goose.app/Contents/MacOS/goose", "goose-real"),
		aFile("Goose.app/Contents/MacOS/goose-real", "#!/bin/sh\necho goose\n", 0o755),
	}
	got := unpackGo(t, unpackLimits(), tgzOf(t, entries...), unpackRequest(),
		Target{Cmd: "Goose.app/Contents/MacOS/goose"})
	if got.err != nil {
		t.Fatalf("unpack: %v", got.err)
	}
	for name, want := range map[string]string{
		"Goose.app/Contents/Frameworks/Goat.framework/Versions/Current": "A",
		"Goose.app/Contents/MacOS/goose":                                "goose-real",
	} {
		target, err := os.Readlink(filepath.Join(got.tree, name))
		if err != nil {
			t.Fatalf("read the link %q: %v", name, err)
		}
		if target != want {
			t.Fatalf("link %q -> %q, want %q", name, target, want)
		}
	}
	if got.rec.Cmd != "Goose.app/Contents/MacOS/goose" {
		t.Fatalf("recorded command = %q", got.rec.Cmd)
	}
	// The command was reached through a link that stays inside the tree, and
	// it is the program it points at that was hashed.
	body, err := os.ReadFile(filepath.Join(got.tree, "Goose.app/Contents/MacOS/goose-real"))
	if err != nil {
		t.Fatalf("read the program: %v", err)
	}
	sum := sha256.Sum256(body)
	if got.rec.CmdSHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("recorded hash is not the program's")
	}
}

func TestAFileIsNotWrittenThroughALink(t *testing.T) {
	// The archive names a link, then a file under it. Written in archive order
	// the file would land somewhere the archive did not name, so it is refused
	// and nothing is written at the link's target.
	payload := tgzOf(t, append(aGoose(), aLink("goose/link", "bin"), aFile("goose/link/goose2", "other", 0o755))...)
	got := unpackGo(t, unpackLimits(), payload, unpackRequest(), Target{Cmd: "goose/bin/goose"})
	if !errors.Is(got.err, ErrUnsafe) {
		t.Fatalf("unpack error = %v, want ErrUnsafe", got.err)
	}
	if _, err := os.Lstat(filepath.Join(got.tree, "goose/bin/goose2")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a file was written through a link: %v", err)
	}
}

func TestModesAreReduced(t *testing.T) {
	entries := append(aGoose(),
		aFile("goose/bin/setuid", "#!/bin/sh\n", 0o4755),
		aFile("goose/bin/setgid", "#!/bin/sh\n", 0o2755),
		aFile("goose/README", "words", 0o664),
		aFile("goose/sticky", "#!/bin/sh\n", 0o1755),
		aDir("goose/tmp", 0o1777),
	)
	got := unpackGo(t, unpackLimits(), tgzOf(t, entries...), unpackRequest(), Target{Cmd: "goose/bin/goose"})
	if got.err != nil {
		t.Fatalf("unpack: %v", got.err)
	}
	for name, want := range map[string]fs.FileMode{
		"goose/bin/goose":  0o755,
		"goose/bin/setuid": 0o755,
		"goose/bin/setgid": 0o755,
		"goose/README":     0o644,
		"goose/sticky":     0o755,
		"goose/tmp":        0o755,
	} {
		fi, err := os.Stat(filepath.Join(got.tree, name))
		if err != nil {
			t.Fatalf("stat %q: %v", name, err)
		}
		if fi.Mode().Perm() != want {
			t.Fatalf("%q mode = %#o, want %#o", name, fi.Mode().Perm(), want)
		}
		if extra := fi.Mode() & (fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky); extra != 0 {
			t.Fatalf("%q kept %v", name, extra)
		}
	}
}

// lyingTar is a tar whose file header claims more bytes than the archive holds:
// a header is the archive's claim, and a bomb's header is worth nothing.
func lyingTar(t *testing.T, name string, claimed int64, body string) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	hdr := &tar.Header{Name: name, Mode: 0o755, Size: claimed, Typeflag: tar.TypeReg}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatalf("write the header: %v", err)
	}
	if _, err := io.WriteString(tw, body); err != nil {
		t.Fatalf("write the body: %v", err)
	}
	// Not closed: closing would pad the body to the size the header claims,
	// which is exactly what a bomb does not have.
	return buf.Bytes()
}

func TestABombIsBounded(t *testing.T) {
	t.Run("a header that lies", func(t *testing.T) {
		payload := gzOf(t, lyingTar(t, "goose", 1<<30, "not a gigabyte"))
		got := unpackGo(t, unpackLimits(), payload, unpackRequest(), Target{Cmd: "goose"})
		if got.err == nil {
			t.Fatal("an archive that ends early was accepted")
		}
		if errors.Is(got.err, ErrUnsafe) {
			t.Fatalf("the bound was read from the header, not from what was written: %v", got.err)
		}
		fi, err := os.Stat(filepath.Join(got.tree, "goose"))
		if err != nil {
			t.Fatalf("stat the file: %v", err)
		}
		if fi.Size() > 1<<10 {
			t.Fatalf("a lying header wrote %d bytes", fi.Size())
		}
	})
	t.Run("a body over the bound", func(t *testing.T) {
		limits := unpackLimits()
		limits.Unpacked = 1 << 10
		body := strings.Repeat("x", 4096)
		got := unpackGo(t, limits, tgzOf(t, aFile("goose", body, 0o755)), unpackRequest(), Target{Cmd: "goose"})
		if !errors.Is(got.err, ErrUnsafe) {
			t.Fatalf("unpack error = %v, want ErrUnsafe", got.err)
		}
		fi, err := os.Stat(filepath.Join(got.tree, "goose"))
		if err != nil {
			t.Fatalf("stat the file: %v", err)
		}
		if fi.Size() > int64(limits.Unpacked) {
			t.Fatalf("an over-large file was written to %d bytes, over the %d an install accepts", fi.Size(), limits.Unpacked)
		}
	})
}

func TestTooManyFilesAreRefused(t *testing.T) {
	limits := unpackLimits()
	limits.Files = 3
	entries := []anEntry{aFile("goose", "#!/bin/sh\n", 0o755)}
	for i := 0; i < 5; i++ {
		entries = append(entries, aFile("goose"+string(rune('a'+i)), "x", 0o644))
	}
	got := unpackGo(t, limits, tgzOf(t, entries...), unpackRequest(), Target{Cmd: "goose"})
	if !errors.Is(got.err, ErrUnsafe) {
		t.Fatalf("unpack error = %v, want ErrUnsafe", got.err)
	}
	written := 0
	_ = filepath.WalkDir(got.tree, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			written++
		}
		return nil
	})
	if written > limits.Files {
		t.Fatalf("%d files were written, over the %d an install accepts", written, limits.Files)
	}
}

func TestTooManyDirectoriesAreRefused(t *testing.T) {
	limits := unpackLimits()
	limits.Files = 4
	// A zip is where a tree of empty directories is free to build: each one is
	// an entry with no bytes at all, and each one still costs a syscall.
	entries := []anEntry{aFile("goose", "#!/bin/sh\n", 0o755)}
	for i := 0; i < 20; i++ {
		entries = append(entries, aDir("empty"+strconv.Itoa(i)))
	}
	got := unpackGo(t, limits, zipOf(t, entries...), unpackRequest(), Target{Cmd: "goose"})
	if !errors.Is(got.err, ErrUnsafe) {
		t.Fatalf("unpack error = %v, want ErrUnsafe", got.err)
	}
	written := 0
	_ = filepath.WalkDir(got.tree, func(name string, d fs.DirEntry, err error) error {
		if err == nil && name != got.tree {
			written++
		}
		return nil
	})
	if written > limits.Files {
		t.Fatalf("%d entries were written, over the %d an install accepts", written, limits.Files)
	}
}

func TestARawProgram(t *testing.T) {
	for _, c := range []struct {
		name string
		head []byte
	}{
		{"elf", []byte("\x7fELF\x02\x01\x01\x00")},
		{"macho", []byte{0xcf, 0xfa, 0xed, 0xfe, 0x07, 0x00, 0x00, 0x01}},
	} {
		c := c
		t.Run(c.name, func(t *testing.T) {
			payload := append(append([]byte{}, c.head...), bytes.Repeat([]byte("program"), 100)...)
			got := unpackGo(t, unpackLimits(), payload, unpackRequest(), Target{Cmd: "goose"})
			if got.err != nil {
				t.Fatalf("unpack: %v", got.err)
			}
			name := filepath.Join(got.tree, "goose")
			body, err := os.ReadFile(name)
			if err != nil {
				t.Fatalf("read the program: %v", err)
			}
			if !bytes.Equal(body, payload) {
				t.Fatal("the file is not the bytes that were downloaded")
			}
			fi, err := os.Stat(name)
			if err != nil {
				t.Fatalf("stat the program: %v", err)
			}
			if fi.Mode().Perm()&0o100 == 0 {
				t.Fatalf("the program is not executable: %#o", fi.Mode().Perm())
			}
			sum := sha256.Sum256(payload)
			if got.rec.Cmd != "goose" || got.rec.CmdSHA256 != hex.EncodeToString(sum[:]) {
				t.Fatalf("record = %q %q", got.rec.Cmd, got.rec.CmdSHA256)
			}
		})
	}
}

func TestSomethingElseIsNotAnArchive(t *testing.T) {
	got := unpackGo(t, unpackLimits(), []byte("just words, and not a program"), unpackRequest(), Target{Cmd: "goose"})
	if !errors.Is(got.err, ErrUnsafe) {
		t.Fatalf("unpack error = %v, want ErrUnsafe", got.err)
	}
	if !strings.Contains(got.err.Error(), "not an archive Marshal can read") {
		t.Fatalf("the refusal does not say what it is: %v", got.err)
	}
}

func TestABzip2ArchiveIsUnpacked(t *testing.T) {
	payload, err := base64.StdEncoding.DecodeString(gooseBzip2)
	if err != nil {
		t.Fatalf("decode the fixture: %v", err)
	}
	got := unpackGo(t, unpackLimits(), payload, unpackRequest(), Target{Cmd: "goose/bin/goose"})
	if got.err != nil {
		t.Fatalf("unpack: %v", got.err)
	}
	body, err := os.ReadFile(filepath.Join(got.tree, "goose/bin/goose"))
	if err != nil {
		t.Fatalf("read the program: %v", err)
	}
	if string(body) != "#!/bin/sh\necho goose\n" {
		t.Fatalf("the program is %q", body)
	}
	if got.rec.Cmd != "goose/bin/goose" {
		t.Fatalf("recorded command = %q", got.rec.Cmd)
	}
}

func TestTheCommandMustExist(t *testing.T) {
	t.Run("missing", func(t *testing.T) {
		got := unpackGo(t, unpackLimits(), tgzOf(t, aFile("README", "words", 0o644)), unpackRequest(),
			Target{Cmd: "goose"})
		if got.err == nil {
			t.Fatal("an archive without the command was installed")
		}
		if !strings.Contains(got.err.Error(), `"goose"`) {
			t.Fatalf("the error does not name the command: %v", got.err)
		}
	})
	t.Run("a directory", func(t *testing.T) {
		got := unpackGo(t, unpackLimits(), tgzOf(t, aDir("goose")), unpackRequest(), Target{Cmd: "goose"})
		if got.err == nil {
			t.Fatal("a directory was installed as the command")
		}
		if !strings.Contains(got.err.Error(), "not a regular file") {
			t.Fatalf("the error does not say why: %v", got.err)
		}
	})
	t.Run("out of the tree", func(t *testing.T) {
		got := unpackGo(t, unpackLimits(), tgzOf(t, aFile("goose", "x", 0o755)), unpackRequest(),
			Target{Cmd: "../goose"})
		if got.err == nil {
			t.Fatal("a command out of the tree was installed")
		}
	})
}

func TestAReleaseWithClaudeInItIsRefused(t *testing.T) {
	// The rule is checked on the files, not on the entry's name: a release with
	// a different name that carries the program is refused too.
	payload := tgzOf(t, append(aGoose(), aFile("goose/libexec/claude", "#!/bin/sh\n", 0o755))...)
	got := unpackGo(t, unpackLimits(), payload, unpackRequest(), Target{Cmd: "goose/bin/goose"})
	if !errors.Is(got.err, ErrProgram) {
		t.Fatalf("unpack error = %v, want ErrProgram", got.err)
	}
	want := "This release carries its own copy of claude. Install it yourself, and Marshal will run the claude you have."
	if !strings.Contains(got.err.Error(), want) {
		t.Fatalf("the refusal does not say %q: %v", want, got.err)
	}
	if _, err := os.Stat(filepath.Join(got.tree, recordName)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a refused release was recorded: %v", err)
	}
}

func TestAnInstallIsAllOrNothing(t *testing.T) {
	target := Target{Cmd: "goose/bin/goose"}
	for _, c := range []struct {
		name    string
		payload func(*testing.T) []byte
		before  func(*testing.T, string)
	}{
		{
			name: "a refused entry",
			payload: func(t *testing.T) []byte {
				return tgzOf(t, aFile("goose/bin/goose", "x", 0o755), aDir("../escape"))
			},
		},
		{
			name: "a command the archive does not hold",
			payload: func(t *testing.T) []byte {
				return tgzOf(t, aFile("README", "words", 0o644))
			},
		},
		{
			name: "a place that cannot be made",
			payload: func(t *testing.T) []byte {
				return tgzOf(t, aFile("goose/bin/goose", "x", 0o755))
			},
			before: func(t *testing.T, dir string) {
				// <dir>/<id> is a file, so the version's directory cannot be
				// made where it belongs.
				if err := os.WriteFile(filepath.Join(dir, "goose"), []byte("in the way"), 0o600); err != nil {
					t.Fatalf("put a file in the way: %v", err)
				}
			},
		},
	} {
		c := c
		t.Run(c.name, func(t *testing.T) {
			payload := c.payload(t)
			server := tlsServer(t, serving(string(payload)))
			i, dir := testInstaller(t, server, testLimits())
			if c.before != nil {
				c.before(t, dir)
			}
			req := request(server.URL+"/goose.tar.gz", string(payload))
			if _, _, err := i.Install(context.Background(), req, target, nil); err == nil {
				t.Fatal("a failed install answered no error")
			}
			if fi, err := os.Stat(filepath.Join(dir, req.ID, req.Version)); err == nil && fi.IsDir() {
				t.Fatal("a failed install left a version directory")
			}
			if names := staged(t, filepath.Join(dir, stagingDirName)); len(names) != 0 {
				t.Fatalf("a failed install left %v in the staging directory", names)
			}
		})
	}
}

func TestInstallingTheSameAgainChangesNothing(t *testing.T) {
	payload := tgzOf(t, aGoose()...)
	server := tlsServer(t, serving(string(payload)))
	i, _ := testInstaller(t, server, testLimits())
	req := request(server.URL+"/goose.tar.gz", string(payload))
	target := Target{Cmd: "goose/bin/goose"}

	first, where, err := i.Install(context.Background(), req, target, nil)
	if err != nil {
		t.Fatalf("the first install: %v", err)
	}
	program := filepath.Join(where, "goose/bin/goose")
	before, err := os.Stat(program)
	if err != nil {
		t.Fatalf("stat the program: %v", err)
	}

	second, again, err := i.Install(context.Background(), req, target, nil)
	if err != nil {
		t.Fatalf("the second install: %v", err)
	}
	if again != where {
		t.Fatalf("the second install answered %s, want %s", again, where)
	}
	after, err := os.Stat(program)
	if err != nil {
		t.Fatalf("stat the program again: %v", err)
	}
	if !os.SameFile(before, after) {
		t.Fatal("the second install replaced the program")
	}
	if !second.InstalledAt.Equal(first.InstalledAt) {
		t.Fatalf("the record was rewritten: %v then %v", first.InstalledAt, second.InstalledAt)
	}
	if second.CmdSHA256 != first.CmdSHA256 || second.SHA256 != req.SHA256 {
		t.Fatalf("the record changed: %+v", second)
	}
}

func TestAnInstalledVersionIsNeverReplaced(t *testing.T) {
	// installed is one install of a goose, and what the caller checks it
	// against afterwards: the archive that was requested, the record that was
	// written, and where the version lives.
	installed := func(t *testing.T) (*Installer, Request, Target, Record, string) {
		t.Helper()
		payload := tgzOf(t, aGoose()...)
		server := tlsServer(t, serving(string(payload)))
		i, _ := testInstaller(t, server, testLimits())
		req := request(server.URL+"/goose.tar.gz", string(payload))
		target := Target{Cmd: "goose/bin/goose"}
		rec, where, err := i.Install(context.Background(), req, target, nil)
		if err != nil {
			t.Fatalf("install: %v", err)
		}
		return i, req, target, rec, where
	}

	t.Run("a re-published version is refused", func(t *testing.T) {
		_, req, target, first, where := installed(t)
		program := filepath.Join(where, "goose/bin/goose")
		before, err := os.Stat(program)
		if err != nil {
			t.Fatalf("stat the program: %v", err)
		}

		// The same version is published again with different bytes. That is a
		// changed release, not a new one: it is refused, and the install that
		// an agent runs is kept.
		changed := tgzOf(t, aDir("goose"), aDir("goose/bin"), aFile("goose/bin/goose", "#!/bin/sh\necho another goose\n", 0o755))
		other := tlsServer(t, serving(string(changed)))
		second := NewInstaller(filepath.Dir(filepath.Dir(where)), other.Client(), testLimits(), time.Now)
		second.allowed = allowOnly(t, other.URL)
		second.free = plentySpace
		again := request(other.URL+"/goose.tar.gz", string(changed))
		again.ID, again.Version = req.ID, req.Version

		if _, _, err := second.Install(context.Background(), again, target, nil); !errors.Is(err, ErrChanged) {
			t.Fatalf("a re-published version: error = %v, want ErrChanged", err)
		}
		after, err := os.Stat(program)
		if err != nil {
			t.Fatalf("stat the program after the refusal: %v", err)
		}
		if !os.SameFile(before, after) {
			t.Fatal("a refused install replaced the program")
		}
		body, err := os.ReadFile(program)
		if err != nil || string(body) != "#!/bin/sh\necho goose\n" {
			t.Fatalf("the program is not the one that was installed: %q, %v", body, err)
		}
		if kept := readRecordFile(t, where); kept.SHA256 != first.SHA256 {
			t.Fatalf("the record was rewritten: %+v", kept)
		}
	})

	t.Run("a record that describes another release is refused", func(t *testing.T) {
		for _, c := range []struct {
			name string
			edit func(*Record)
		}{
			{"another command", func(rec *Record) { rec.Cmd = "goose/bin/other" }},
			{"another version", func(rec *Record) { rec.Version = "9.9.9" }},
			{"another id", func(rec *Record) { rec.ID = "duck" }},
		} {
			c := c
			t.Run(c.name, func(t *testing.T) {
				i, req, target, _, where := installed(t)
				// The checksum still matches the archive the request names; it
				// is the rest of the record that is not the release that was
				// installed, and a record is what a version says it is.
				rec := readRecordFile(t, where)
				c.edit(&rec)
				data, err := json.Marshal(rec)
				if err != nil {
					t.Fatalf("write the record: %v", err)
				}
				if err := os.WriteFile(filepath.Join(where, recordName), data, 0o600); err != nil {
					t.Fatalf("write the record: %v", err)
				}

				if _, _, err := i.Install(context.Background(), req, target, nil); !errors.Is(err, ErrChanged) {
					t.Fatalf("error = %v, want ErrChanged", err)
				}
				if kept := readRecordFile(t, where); kept != rec {
					t.Fatalf("the record was replaced: %+v, want %+v", kept, rec)
				}
			})
		}
	})
}

// readRecordFile is the record an installed version's directory holds.
func readRecordFile(t *testing.T, version string) Record {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(version, recordName))
	if err != nil {
		t.Fatalf("read the record: %v", err)
	}
	var rec Record
	if err := json.Unmarshal(data, &rec); err != nil {
		t.Fatalf("read the record: %v", err)
	}
	return rec
}
