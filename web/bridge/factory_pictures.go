package bridge

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Pictures a plan is built from (pictures P1–P4) and the rendered screens a
// round leaves behind. The bytes live content-addressed under the factory's
// state directory, and the journal keeps only a picture's name, description
// and digest: a journal never carries a picture's bytes.
const (
	// factoryPictureMaxBytes is the size limit of one picture: 2 MiB.
	factoryPictureMaxBytes = 2 << 20
	// factoryPictureMaxCount is how many pictures one draft may carry.
	factoryPictureMaxCount = 6
	// factoryShotMaxCount and factoryShotMaxBytes bound what one item keeps of
	// its latest round's rendered screens.
	factoryShotMaxCount = 40
	factoryShotMaxBytes = 20 << 20
	// factoryShotManifestMaxBytes bounds the round.json manifest itself, which
	// names at most factoryShotMaxCount entries.
	factoryShotManifestMaxBytes = 1 << 20
	// factoryPictureAboutLimit bounds a picture's one-line description.
	factoryPictureAboutLimit = 200
	// factoryPictureBodyLimit is what the picture uploads of one draft add to a
	// request body: six pictures at the size limit, base64-encoded, with room
	// for their names and descriptions.
	factoryPictureBodyLimit = factoryPictureMaxCount * (factoryPictureMaxBytes/3*4 + 1024)
	// factoryCreateBodyLimit is the body limit of the routes that create or
	// update a draft: the factory request limit plus the pictures they may carry.
	factoryCreateBodyLimit = factoryRequestLimit + factoryPictureBodyLimit
)

// factoryPictureNamePattern is a picture's file name: letters, digits, dots
// and dashes, ending in .png, .jpg or .jpeg. It forbids a slash by construction,
// so a name can never be a path.
var factoryPictureNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*\.(png|jpg|jpeg)$`)

// factoryPictureStore keeps pictures by digest under the factory's state
// directory. The journal holds their descriptions and never their bytes.
type factoryPictureStore struct{ dir string }

// factoryPictureType sniffs the bytes of a picture and answers its content
// type. It refuses anything that is not a PNG or a JPEG by its content, not by
// its name (P1).
func factoryPictureType(data []byte) (string, error) {
	if len(data) == 0 {
		return "", fmt.Errorf("the picture is empty")
	}
	if len(data) > factoryPictureMaxBytes {
		return "", fmt.Errorf("the picture is larger than 2 MiB")
	}
	typ := http.DetectContentType(data)
	switch typ {
	case "image/png", "image/jpeg":
		return typ, nil
	default:
		return "", fmt.Errorf("the picture is not a PNG or a JPEG image")
	}
}

// put checks that data is a PNG or a JPEG within the size limit, by its content
// and not its name, and stores it. Storing it again changes nothing.
func (s *factoryPictureStore) put(data []byte) (sha string, err error) {
	if _, err := factoryPictureType(data); err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	sha = hex.EncodeToString(sum[:])
	p := filepath.Join(s.dir, sha)
	if _, err := os.Stat(p); err == nil {
		return sha, nil
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(s.dir, ".tmp-*")
	if err != nil {
		return "", err
	}
	name := tmp.Name()
	fail := func(cause error) (string, error) {
		_ = tmp.Close()
		_ = os.Remove(name)
		return "", cause
	}
	if _, err := tmp.Write(data); err != nil {
		return fail(err)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	if err := os.Rename(name, p); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return sha, nil
}

// open answers one stored picture's bytes and its sniffed content type. A digest
// that is not a digest, a missing file, or a file whose bytes no longer hash to
// the digest is refused.
func (s *factoryPictureStore) open(sha string) (io.ReadCloser, string, error) {
	if !factoryDigestPattern.MatchString(sha) {
		return nil, "", fmt.Errorf("not a picture digest")
	}
	data, err := os.ReadFile(filepath.Join(s.dir, sha))
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != sha {
		return nil, "", fmt.Errorf("the stored picture does not match its digest")
	}
	typ, err := factoryPictureType(data)
	if err != nil {
		return nil, "", err
	}
	return io.NopCloser(bytes.NewReader(data)), typ, nil
}

// factoryClonePictures copies a picture list so a draft, an approval and a
// request never share a backing array.
func factoryClonePictures(in []FactoryPicture) []FactoryPicture {
	if in == nil {
		return nil
	}
	out := make([]FactoryPicture, len(in))
	copy(out, in)
	return out
}

// factoryPictureUploadRefusal refuses one upload on the field a client has to
// change. index is the upload's position, or -1 when the refusal is about the
// list as a whole.
func factoryPictureUploadRefusal(index int, reason string) error {
	field := "pictureUploads"
	if index >= 0 {
		field = fmt.Sprintf("pictureUploads[%d]", index)
	}
	return factoryInputRefusal(field, reason)
}

// factoryValidatePictureName checks one picture's file name and answers the
// trimmed name.
func factoryValidatePictureName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", fmt.Errorf("a picture needs a name")
	}
	if len(name) > 128 {
		return "", fmt.Errorf("the picture name is too long")
	}
	if !factoryPictureNamePattern.MatchString(name) {
		return "", fmt.Errorf("a picture name is letters, digits, dots and dashes ending in .png, .jpg or .jpeg")
	}
	return name, nil
}

// factoryValidatePictureAbout checks a picture's one-line description and
// answers the trimmed text.
func factoryValidatePictureAbout(raw string) (string, error) {
	about := strings.TrimSpace(raw)
	if strings.ContainsAny(about, "\r\n") {
		return "", fmt.Errorf("a picture's description is one line")
	}
	if len([]rune(about)) > factoryPictureAboutLimit {
		return "", fmt.Errorf("a picture's description is longer than %d characters", factoryPictureAboutLimit)
	}
	return about, nil
}

// factoryNormalizePictureUploads validates the pictures a request sends with a
// draft: up to six, each a PNG or JPEG within the size limit, with a valid
// unique name and a one-line description (pictures P1). A nil list is a request
// that said nothing about pictures.
func factoryNormalizePictureUploads(uploads []FactoryPictureUpload) error {
	if uploads == nil {
		return nil
	}
	if len(uploads) > factoryPictureMaxCount {
		return factoryPictureUploadRefusal(-1,
			fmt.Sprintf("a draft carries at most %d pictures", factoryPictureMaxCount))
	}
	seen := make(map[string]bool, len(uploads))
	for n, up := range uploads {
		name, err := factoryValidatePictureName(up.Name)
		if err != nil {
			return factoryPictureUploadRefusal(n, err.Error())
		}
		if seen[name] {
			return factoryPictureUploadRefusal(n, fmt.Sprintf("the picture name %s is repeated", name))
		}
		seen[name] = true
		if _, err := factoryValidatePictureAbout(up.About); err != nil {
			return factoryPictureUploadRefusal(n, err.Error())
		}
		if _, err := factoryPictureType(up.Data); err != nil {
			return factoryPictureUploadRefusal(n, err.Error())
		}
	}
	return nil
}

// factoryNormalizeStoredPictures validates the pictures a stored draft carries:
// their names, descriptions, digests and sizes. It is the same rule an upload
// is held to, applied to what the journal replays.
func factoryNormalizeStoredPictures(pictures []FactoryPicture) error {
	seen := make(map[string]bool, len(pictures))
	for n, p := range pictures {
		field := fmt.Sprintf("pictures[%d]", n)
		name, err := factoryValidatePictureName(p.Name)
		if err != nil {
			return factoryInputRefusal(field, err.Error())
		}
		if seen[name] {
			return factoryInputRefusal(field, fmt.Sprintf("the picture name %s is repeated", name))
		}
		seen[name] = true
		if _, err := factoryValidatePictureAbout(p.About); err != nil {
			return factoryInputRefusal(field, err.Error())
		}
		if !factoryDigestPattern.MatchString(p.SHA256) {
			return factoryInputRefusal(field, "the picture digest is not a sha256 digest")
		}
		if p.Bytes <= 0 || p.Bytes > factoryPictureMaxBytes {
			return factoryInputRefusal(field, "the picture size is out of range")
		}
	}
	if len(pictures) > factoryPictureMaxCount {
		return factoryInputRefusal("pictures",
			fmt.Sprintf("a draft carries at most %d pictures", factoryPictureMaxCount))
	}
	return nil
}

// factoryStorePictureUploads turns validated uploads into the descriptions the
// journal stores, putting each picture's bytes in the store by digest. It is
// the one place a draft's uploads become its stored pictures, so a create and
// an update cannot disagree.
func factoryStorePictureUploads(pictures *factoryPictureStore, resolved *FactoryCreate) error {
	if resolved.PictureUploads == nil {
		return nil
	}
	if pictures == nil || pictures.dir == "" {
		return fmt.Errorf("%w: picture store unavailable", ErrFactoryUnavailable)
	}
	if err := factoryNormalizePictureUploads(resolved.PictureUploads); err != nil {
		return err
	}
	stored := make([]FactoryPicture, 0, len(resolved.PictureUploads))
	for _, up := range resolved.PictureUploads {
		sha, err := pictures.put(up.Data)
		if err != nil {
			return factoryPictureUploadRefusal(-1, err.Error())
		}
		name, _ := factoryValidatePictureName(up.Name)
		about, _ := factoryValidatePictureAbout(up.About)
		stored = append(stored, FactoryPicture{Name: name, About: about, SHA256: sha, Bytes: len(up.Data)})
	}
	resolved.Pictures = stored
	return nil
}

// factoryStorePictures stores the uploads a request sent with a draft.
func (a *factoryAPI) factoryStorePictures(resolved *FactoryCreate) error {
	if resolved.PictureUploads == nil {
		return nil
	}
	if a.store == nil {
		return fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable)
	}
	return factoryStorePictureUploads(&a.store.pictures, resolved)
}

// factoryVerifyStoredPictures holds a draft's stored pictures to the bytes the
// store actually holds: a client that quotes a digest the store does not hold,
// or states a size that is not the picture's, is refused rather than journalled
// (pictures P1). A draft with no pictures says nothing and is never refused.
func factoryVerifyStoredPictures(pictures *factoryPictureStore, list []FactoryPicture) error {
	for n, p := range list {
		field := fmt.Sprintf("pictures[%d]", n)
		if pictures == nil || pictures.dir == "" {
			return factoryInputRefusal(field, "the picture store is unavailable")
		}
		rc, _, err := pictures.open(p.SHA256)
		if err != nil {
			return factoryInputRefusal(field, "the picture is not one the bridge holds")
		}
		info, err := os.Stat(filepath.Join(pictures.dir, p.SHA256))
		_ = rc.Close()
		if err != nil || info.Size() != int64(p.Bytes) {
			return factoryInputRefusal(field, "the picture size does not match the stored picture")
		}
	}
	return nil
}

// factoryItemPictures answers the pictures an item shows: the latest approval's
// when the item is approved, otherwise the draft's own (pictures P5).
func factoryItemPictures(item FactoryItem) []FactoryPicture {
	if n := len(item.Approvals); n > 0 {
		return factoryClonePictures(item.Approvals[n-1].Pictures)
	}
	return factoryClonePictures(item.Draft.Pictures)
}

// factoryItemNamesPicture reports whether the item names sha: in its draft, in
// any approval, or in its round record's shots (pictures P5). A picture an item
// does not name is never served through it.
func factoryItemNamesPicture(pictures *factoryPictureStore, item FactoryItem, sha string) bool {
	if !factoryDigestPattern.MatchString(sha) {
		return false
	}
	named := func(list []FactoryPicture) bool {
		for _, p := range list {
			if p.SHA256 == sha {
				return true
			}
		}
		return false
	}
	if named(item.Draft.Pictures) {
		return true
	}
	for _, ap := range item.Approvals {
		if named(ap.Pictures) {
			return true
		}
	}
	if pictures != nil {
		if _, shots, err := factoryReadShots(pictures, item.ID); err == nil {
			for _, shot := range shots {
				if shot.Before == sha || shot.After == sha {
					return true
				}
			}
		}
	}
	return false
}

// factoryShotManifestEntry is one entry of .marshal/ui-shots/round.json, the
// manifest `scripts/ui-shots.sh --compare` writes beside the pictures it
// rendered: the fields of FactoryShot, with file paths relative to
// .marshal/ui-shots in place of the digests (pictures P3).
type factoryShotManifestEntry struct {
	Screen string `json:"screen"`
	Case   string `json:"case"`
	Width  int    `json:"width"`
	Theme  string `json:"theme"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

// factoryShotPath resolves one path the manifest names under dir (.marshal/ui-shots)
// and refuses a path that leaves it or traverses a symbolic link. Empty answers
// empty: a shot has no picture on that side.
func factoryShotPath(dir, raw string) (string, error) {
	rel := strings.TrimSpace(raw)
	if rel == "" {
		return "", nil
	}
	if filepath.IsAbs(rel) || strings.ContainsRune(rel, 0) {
		return "", fmt.Errorf("shot path %q is outside .marshal/ui-shots", rel)
	}
	clean := filepath.Clean(filepath.FromSlash(rel))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("shot path %q is outside .marshal/ui-shots", rel)
	}
	cur := dir
	for _, part := range strings.Split(clean, string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("shot path %q is a symbolic link", rel)
		}
	}
	abs := filepath.Join(dir, clean)
	if abs != dir && !strings.HasPrefix(abs, dir+string(filepath.Separator)) {
		return "", fmt.Errorf("shot path %q is outside .marshal/ui-shots", rel)
	}
	return abs, nil
}

// factoryCollectShots reads .marshal/ui-shots/round.json and the pictures it
// names from a finished worker's checkout. It refuses a path outside that
// directory and a symbolic link, and stops at the limits. No manifest is no
// pictures, and an error is logged and never fails the round (P6).
func factoryCollectShots(checkout string, store *factoryPictureStore) ([]FactoryShot, error) {
	if store == nil || store.dir == "" {
		return nil, fmt.Errorf("factory: picture store unavailable")
	}
	// The manifest's directory must be real directories inside the checkout: a
	// symbolic link at .marshal or ui-shots would let the manifest name any file
	// the daemon can read. factoryShotPath checks the components below it.
	parent := filepath.Join(checkout, ".marshal")
	dir := filepath.Join(parent, "ui-shots")
	for _, d := range []string{parent, dir} {
		info, err := os.Lstat(d)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, nil
			}
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%s is a symbolic link", d)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("%s is not a directory", d)
		}
	}
	// The manifest itself is checked like every picture it names: it must be a
	// regular file inside that directory and not a symbolic link, and it is
	// bounded before it is read so a FIFO or a huge file cannot block or flood
	// the daemon.
	manifest := filepath.Join(dir, "round.json")
	minfo, err := os.Lstat(manifest)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if minfo.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("round.json is a symbolic link")
	}
	if !minfo.Mode().IsRegular() {
		return nil, fmt.Errorf("round.json is not a regular file")
	}
	if minfo.Size() > factoryShotManifestMaxBytes {
		return nil, fmt.Errorf("round.json is larger than %d bytes", factoryShotManifestMaxBytes)
	}
	raw, err := os.ReadFile(manifest)
	if err != nil {
		return nil, err
	}
	var entries []factoryShotManifestEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, fmt.Errorf("reading round.json: %w", err)
	}
	shots := make([]FactoryShot, 0, len(entries))
	totalBytes := 0
	for _, entry := range entries {
		if len(shots) >= factoryShotMaxCount {
			break
		}
		shot := FactoryShot{Screen: entry.Screen, Case: entry.Case, Width: entry.Width, Theme: entry.Theme}
		stop := false
		for _, side := range []struct {
			raw  string
			dest *string
		}{{entry.Before, &shot.Before}, {entry.After, &shot.After}} {
			abs, err := factoryShotPath(dir, side.raw)
			if err != nil {
				return nil, err
			}
			if abs == "" {
				continue
			}
			info, err := os.Lstat(abs)
			if err != nil {
				return nil, err
			}
			if !info.Mode().IsRegular() {
				return nil, fmt.Errorf("shot path %q is not a regular file", side.raw)
			}
			if totalBytes+int(info.Size()) > factoryShotMaxBytes {
				stop = true
				break
			}
			data, err := os.ReadFile(abs)
			if err != nil {
				return nil, err
			}
			sha, err := store.put(data)
			if err != nil {
				return nil, err
			}
			totalBytes += len(data)
			*side.dest = sha
		}
		if stop {
			break
		}
		shots = append(shots, shot)
	}
	return shots, nil
}

// factoryShotsRecord is what the daemon keeps of one item's latest rendered
// screens: a small record beside the pictures, keyed by item and round. It is
// evidence and not state, so it never enters the journal (pictures P4).
type factoryShotsRecord struct {
	Round int           `json:"round"`
	Shots []FactoryShot `json:"shots,omitempty"`
}

// factoryShotsPath is the record's path: beside the pictures, one file per item.
func factoryShotsPath(pictures *factoryPictureStore, itemID string) string {
	return filepath.Join(filepath.Dir(pictures.dir), "shots", itemID+".json")
}

// factoryWriteShots stores the shots a round left behind, replacing any earlier
// record: a later round replaces an earlier one's (pictures P4).
func factoryWriteShots(pictures *factoryPictureStore, itemID string, round int, shots []FactoryShot) error {
	if pictures == nil || pictures.dir == "" {
		return fmt.Errorf("factory: picture store unavailable")
	}
	path := factoryShotsPath(pictures, itemID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(factoryShotsRecord{Round: round, Shots: shots})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	fail := func(cause error) error {
		_ = tmp.Close()
		_ = os.Remove(name)
		return cause
	}
	if _, err := tmp.Write(raw); err != nil {
		return fail(err)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

// factoryReadShots answers the round and shots the record holds, or 0 and nil
// when there are none. Round is 0 whenever there are no shots, as the wire says.
func factoryReadShots(pictures *factoryPictureStore, itemID string) (int, []FactoryShot, error) {
	if pictures == nil || pictures.dir == "" {
		return 0, nil, nil
	}
	raw, err := os.ReadFile(factoryShotsPath(pictures, itemID))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil, nil
		}
		return 0, nil, err
	}
	var rec factoryShotsRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return 0, nil, err
	}
	if len(rec.Shots) == 0 {
		return 0, nil, nil
	}
	return rec.Round, rec.Shots, nil
}

// gc removes every stored picture no draft, approval or round record names any
// more, once it is older than factoryBlobGCMinAge: a picture is written before
// the append that names it is journalled, so one is never removed while that
// append is in flight. Stray temporary files are collected at the same age.
func (s *factoryPictureStore) gc(referenced map[string]bool, now time.Time) (removed int, err error) {
	if s == nil || s.dir == "" {
		return 0, nil
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		tmp := strings.HasPrefix(name, ".tmp-")
		if !tmp && (!factoryDigestPattern.MatchString(name) || referenced[name]) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if now.Sub(info.ModTime()) < factoryBlobGCMinAge {
			continue
		}
		if err := os.Remove(filepath.Join(s.dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return removed, err
		}
		removed++
	}
	return removed, nil
}
