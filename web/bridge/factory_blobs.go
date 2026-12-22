package bridge

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// factoryLogExcerpt is how much of a check's log a stored item keeps: the
// last factoryLogExcerpt bytes, as valid UTF-8. A longer log is written once
// to the blob store, and the check's LogRef names it.
const factoryLogExcerpt = 4 << 10

// factoryBlobGCMinAge is how long an unreferenced blob is kept: a blob is
// written before the append that references it is journalled, so a blob is
// never deleted while its append is in flight.
const factoryBlobGCMinAge = time.Hour

// factoryBlobRefPrefix names a blob by its contents' sha256 digest.
const factoryBlobRefPrefix = "sha256:"

// factoryBlobs is the content-addressed store of the full CI logs that no
// longer fit inline in a stored item (factory CI log blobs, design D1). Each
// log is one file, <sha256>.log, written once and never changed in place.
type factoryBlobs struct{ dir string }

// put writes text once and returns the ref "sha256:<hex>" naming it. A blob
// that is already stored costs nothing: the same text has the same digest and
// therefore the same file. The file is written to a temporary name, synced and
// renamed into place, so a reader never sees a partial log.
func (b factoryBlobs) put(text string) (ref string, err error) {
	sum := sha256.Sum256([]byte(text))
	hexSum := hex.EncodeToString(sum[:])
	ref = factoryBlobRefPrefix + hexSum
	p := filepath.Join(b.dir, hexSum+".log")
	if _, err := os.Stat(p); err == nil {
		return ref, nil
	}
	if err := os.MkdirAll(b.dir, 0o700); err != nil {
		return "", err
	}
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return "", err
	}
	tmp := filepath.Join(b.dir, ".tmp-"+hexSum+"-"+hex.EncodeToString(suffix))
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	_, err = io.WriteString(f, text)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(tmp)
		return "", err
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return ref, nil
}

// get answers the text a ref names: false for a ref that is not one this
// store writes, a missing file, or a file whose contents no longer hash to
// the ref.
func (b factoryBlobs) get(ref string) (string, bool) {
	hexSum, ok := strings.CutPrefix(ref, factoryBlobRefPrefix)
	if !ok || len(hexSum) != sha256.Size*2 || strings.Trim(hexSum, "0123456789abcdef") != "" {
		return "", false
	}
	data, err := os.ReadFile(filepath.Join(b.dir, hexSum+".log"))
	if err != nil {
		return "", false
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != hexSum {
		return "", false
	}
	return string(data), true
}

// gc removes every blob no item references (named by ref in referenced) once
// it is older than factoryBlobGCMinAge, and every stray temporary file left
// by a failed put once it is an hour old. It returns how many files it
// removed.
func (b factoryBlobs) gc(referenced map[string]bool, now time.Time) (removed int, err error) {
	entries, err := os.ReadDir(b.dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() {
			continue
		}
		tmp := strings.HasPrefix(name, ".tmp-")
		var minAge time.Duration
		switch {
		case tmp:
			minAge = time.Hour
		case strings.HasSuffix(name, ".log"):
			if referenced[factoryBlobRefPrefix+strings.TrimSuffix(name, ".log")] {
				continue
			}
			minAge = factoryBlobGCMinAge
		default:
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if now.Sub(info.ModTime()) < minAge {
			continue
		}
		if err := os.Remove(filepath.Join(b.dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return removed, err
		}
		removed++
	}
	return removed, nil
}
