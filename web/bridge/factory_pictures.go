package bridge

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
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

// factoryStoredPictures turns validated uploads into the descriptions the
// journal stores, putting each picture's bytes in the store by digest. It is
// the one place a draft's uploads become its stored pictures, so a create and
// an update cannot disagree.
func (a *factoryAPI) factoryStorePictures(resolved *FactoryCreate) error {
	if resolved.PictureUploads == nil {
		return nil
	}
	if a.store == nil {
		return fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable)
	}
	if err := factoryNormalizePictureUploads(resolved.PictureUploads); err != nil {
		return err
	}
	pictures := make([]FactoryPicture, 0, len(resolved.PictureUploads))
	for _, up := range resolved.PictureUploads {
		sha, err := a.store.pictures.put(up.Data)
		if err != nil {
			return factoryPictureUploadRefusal(-1, err.Error())
		}
		name, _ := factoryValidatePictureName(up.Name)
		about, _ := factoryValidatePictureAbout(up.About)
		pictures = append(pictures, FactoryPicture{Name: name, About: about, SHA256: sha, Bytes: len(up.Data)})
	}
	resolved.Pictures = pictures
	return nil
}
