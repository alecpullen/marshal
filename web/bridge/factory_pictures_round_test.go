package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeShotManifest writes .marshal/ui-shots/round.json and the files it names.
func writeShotManifest(t *testing.T, checkout string, entries []map[string]any, files map[string][]byte) {
	t.Helper()
	dir := filepath.Join(checkout, ".marshal", "ui-shots")
	for rel, data := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if entries == nil {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "round.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCollectShots(t *testing.T) {
	t.Run("a manifest", func(t *testing.T) {
		checkout := t.TempDir()
		store := factoryPictureStore{dir: t.TempDir()}
		before, after := testPNG(1), testJPEG(2)
		writeShotManifest(t, checkout, []map[string]any{
			{"screen": "work item", "case": "ready", "width": 390, "theme": "dark", "before": "before/work-item.png", "after": "after/work-item.jpg"},
			{"screen": "handoff", "case": "ready", "width": 1440, "theme": "light", "after": "after/handoff.jpg"},
		}, map[string][]byte{
			"before/work-item.png": before,
			"after/work-item.jpg":  after,
			"after/handoff.jpg":    testJPEG(3),
		})
		shots, err := factoryCollectShots(checkout, &store)
		if err != nil {
			t.Fatal(err)
		}
		if len(shots) != 2 {
			t.Fatalf("shots = %+v, want 2", shots)
		}
		if shots[0].Screen != "work item" || shots[0].Case != "ready" || shots[0].Width != 390 || shots[0].Theme != "dark" ||
			shots[0].Before != factoryDigest(before) || shots[0].After != factoryDigest(after) {
			t.Fatalf("first shot = %+v", shots[0])
		}
		// A screen with no before keeps its before empty.
		if shots[1].Before != "" || shots[1].After != factoryDigest(testJPEG(3)) {
			t.Fatalf("second shot = %+v", shots[1])
		}
		// The pictures were stored by digest.
		rc, typ, err := store.open(shots[0].After)
		if err != nil || typ != "image/jpeg" {
			t.Fatalf("stored after picture: %v, %s", err, typ)
		}
		defer rc.Close()
	})
	t.Run("none", func(t *testing.T) {
		store := factoryPictureStore{dir: t.TempDir()}
		shots, err := factoryCollectShots(t.TempDir(), &store)
		if err != nil || len(shots) != 0 {
			t.Fatalf("no manifest = %+v, %v, want no pictures and no error", shots, err)
		}
	})
	t.Run("a broken one", func(t *testing.T) {
		checkout := t.TempDir()
		dir := filepath.Join(checkout, ".marshal", "ui-shots")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "round.json"), []byte("{not json"), 0o644); err != nil {
			t.Fatal(err)
		}
		store := factoryPictureStore{dir: t.TempDir()}
		if _, err := factoryCollectShots(checkout, &store); err == nil {
			t.Fatal("a broken manifest was accepted")
		}
	})
	t.Run("a path outside the directory", func(t *testing.T) {
		checkout := t.TempDir()
		store := factoryPictureStore{dir: t.TempDir()}
		writeShotManifest(t, checkout, []map[string]any{
			{"screen": "work item", "case": "ready", "width": 390, "theme": "dark", "after": "../escape.png"},
		}, nil)
		if _, err := factoryCollectShots(checkout, &store); err == nil || !strings.Contains(err.Error(), "outside") {
			t.Fatalf("a path outside .marshal/ui-shots = %v, want a refusal", err)
		}
	})
	t.Run("a symbolic link", func(t *testing.T) {
		checkout := t.TempDir()
		store := factoryPictureStore{dir: t.TempDir()}
		real := filepath.Join(checkout, "real.png")
		if err := os.WriteFile(real, testPNG(1), 0o644); err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(checkout, ".marshal", "ui-shots", "after")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(real, filepath.Join(dir, "link.png")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		writeShotManifest(t, checkout, []map[string]any{
			{"screen": "work item", "case": "ready", "width": 390, "theme": "dark", "after": "after/link.png"},
		}, nil)
		if _, err := factoryCollectShots(checkout, &store); err == nil || !strings.Contains(err.Error(), "symbolic link") {
			t.Fatalf("a symbolic link = %v, want a refusal", err)
		}
	})
	t.Run("a symlinked manifest", func(t *testing.T) {
		checkout := t.TempDir()
		store := factoryPictureStore{dir: t.TempDir()}
		dir := filepath.Join(checkout, ".marshal", "ui-shots")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		real := filepath.Join(checkout, "elsewhere.json")
		if err := os.WriteFile(real, []byte("[]"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(real, filepath.Join(dir, "round.json")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		if _, err := factoryCollectShots(checkout, &store); err == nil || !strings.Contains(err.Error(), "symbolic link") {
			t.Fatalf("a symlinked round.json = %v, want a refusal", err)
		}
	})
	t.Run("a manifest past its size limit", func(t *testing.T) {
		checkout := t.TempDir()
		store := factoryPictureStore{dir: t.TempDir()}
		dir := filepath.Join(checkout, ".marshal", "ui-shots")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		big := append([]byte("["), make([]byte, factoryShotManifestMaxBytes+1)...)
		big = append(big, ']')
		if err := os.WriteFile(filepath.Join(dir, "round.json"), big, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := factoryCollectShots(checkout, &store); err == nil || !strings.Contains(err.Error(), "larger than") {
			t.Fatalf("an oversized manifest = %v, want a refusal", err)
		}
	})
	t.Run("one past the count limit", func(t *testing.T) {
		checkout := t.TempDir()
		store := factoryPictureStore{dir: t.TempDir()}
		entries := make([]map[string]any, 0, factoryShotMaxCount+1)
		files := make(map[string][]byte)
		for n := 0; n <= factoryShotMaxCount; n++ {
			name := fmt.Sprintf("after/%d.png", n)
			files[name] = testPNG(byte(n))
			entries = append(entries, map[string]any{
				"screen": "work item", "case": fmt.Sprintf("case-%d", n), "width": 390, "theme": "dark", "after": name,
			})
		}
		writeShotManifest(t, checkout, entries, files)
		shots, err := factoryCollectShots(checkout, &store)
		if err != nil {
			t.Fatal(err)
		}
		if len(shots) != factoryShotMaxCount {
			t.Fatalf("collected %d shots, want %d", len(shots), factoryShotMaxCount)
		}
	})
	t.Run("one past the byte limit", func(t *testing.T) {
		checkout := t.TempDir()
		store := factoryPictureStore{dir: t.TempDir()}
		big := append(testPNG(1), make([]byte, factoryPictureMaxBytes-len(testPNG(1)))...)
		if len(big) != factoryPictureMaxBytes {
			t.Fatalf("big picture = %d bytes", len(big))
		}
		// Ten 2 MiB pictures fill the 20 MiB limit exactly; an eleventh is one
		// past it and is left out.
		entries := make([]map[string]any, 0, 11)
		files := make(map[string][]byte, 11)
		for n := 0; n < 11; n++ {
			name := fmt.Sprintf("after/%d.png", n)
			if n < 10 {
				files[name] = big
			} else {
				files[name] = testPNG(2)
			}
			entries = append(entries, map[string]any{
				"screen": "work item", "case": fmt.Sprintf("case-%d", n), "width": 390, "theme": "dark", "after": name,
			})
		}
		writeShotManifest(t, checkout, entries, files)
		shots, err := factoryCollectShots(checkout, &store)
		if err != nil {
			t.Fatal(err)
		}
		if len(shots) != 10 {
			t.Fatalf("collected %d shots, want 10 before the byte limit", len(shots))
		}
	})
}

func TestALaterRoundReplacesTheShots(t *testing.T) {
	pictures := factoryPictureStore{dir: filepath.Join(t.TempDir(), "pictures")}
	checkout := t.TempDir()
	writeShotManifest(t, checkout, []map[string]any{
		{"screen": "work item", "case": "ready", "width": 390, "theme": "dark", "after": "after/one.png"},
	}, map[string][]byte{"after/one.png": testPNG(1)})
	first, err := factoryCollectShots(checkout, &pictures)
	if err != nil {
		t.Fatal(err)
	}
	if err := factoryWriteShots(&pictures, "item-1", 1, first); err != nil {
		t.Fatal(err)
	}
	writeShotManifest(t, checkout, []map[string]any{
		{"screen": "work item", "case": "ready", "width": 1440, "theme": "light", "after": "after/two.png"},
	}, map[string][]byte{"after/two.png": testPNG(2)})
	second, err := factoryCollectShots(checkout, &pictures)
	if err != nil {
		t.Fatal(err)
	}
	if err := factoryWriteShots(&pictures, "item-1", 2, second); err != nil {
		t.Fatal(err)
	}
	round, shots, err := factoryReadShots(&pictures, "item-1")
	if err != nil {
		t.Fatal(err)
	}
	if round != 2 || len(shots) != 1 || shots[0].After != factoryDigest(testPNG(2)) || shots[0].Width != 1440 {
		t.Fatalf("record = round %d, %+v; want only round 2's shot", round, shots)
	}
}

func TestARoundWithoutPicturesStillCompletes(t *testing.T) {
	g, item, worker, work, _ := factoryGitFixture(t)
	pictures := factoryPictureStore{dir: t.TempDir()}
	g.pictures = &pictures
	h := &factoryLocalHost{fleet: g.fleet, git: g}
	effect := FactoryEffect{ID: "e-1", Kind: "implement", Round: 1, Worker: &worker}

	// No manifest at all: the round completes with no shots.
	h.afterImplementTurn(item, effect)
	if round, shots, err := factoryReadShots(&pictures, item.ID); err != nil || round != 0 || len(shots) != 0 {
		t.Fatalf("no manifest recorded %d/%+v, err %v", round, shots, err)
	}

	// A manifest the capture cannot read is logged and never fails the round:
	// the turn's outcome stands and no record is written.
	dir := filepath.Join(work, ".marshal", "ui-shots")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "round.json"), []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.afterImplementTurn(item, effect)
	if round, shots, err := factoryReadShots(&pictures, item.ID); err != nil || round != 0 || len(shots) != 0 {
		t.Fatalf("a broken manifest recorded %d/%+v, err %v", round, shots, err)
	}
}

func TestAPictureIsServedOnlyForItsItem(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	create := func(requestID string, png []byte) FactoryItem {
		req := picturesHandoff(f, requestID)
		req.PictureUploads = []FactoryPictureUpload{pictureUpload("shot.png", "a shot", png)}
		return f.created(t, req)
	}
	first := create("create-a", testPNG(1))
	second := create("create-b", testPNG(2))
	firstSHA := first.Draft.Pictures[0].SHA256
	secondSHA := second.Draft.Pictures[0].SHA256

	// The item's pictures answer its approved pictures and no shots.
	rec := doReq(t, f.srv, http.MethodGet, "/api/factory/items/"+first.ID+"/pictures", nil, f.headers())
	if rec.Code != 200 {
		t.Fatalf("pictures: status %d, body %s", rec.Code, rec.Body.String())
	}
	var listed FactoryPictures
	decodeBody(t, rec, &listed)
	if len(listed.Approved) != 1 || listed.Approved[0].SHA256 != firstSHA || listed.Shots == nil || len(listed.Shots) != 0 || listed.Round != 0 {
		t.Fatalf("pictures = %+v", listed)
	}

	// The item's own picture is served with its sniffed type and private caching.
	rec = doReq(t, f.srv, http.MethodGet, "/api/factory/items/"+first.ID+"/pictures/"+firstSHA, nil, f.headers())
	if rec.Code != 200 {
		t.Fatalf("picture bytes: status %d, body %s", rec.Code, rec.Body.String())
	}
	if !bytes.Equal(rec.Body.Bytes(), testPNG(1)) {
		t.Fatalf("picture bytes = %x, want the uploaded PNG", rec.Body.Bytes())
	}
	if got := rec.Header().Get("Content-Type"); got != "image/png" {
		t.Fatalf("Content-Type = %q, want image/png", got)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := rec.Header().Get("Cache-Control"); !strings.Contains(got, "private") || !strings.Contains(got, "max-age=31536000") {
		t.Fatalf("Cache-Control = %q, want private, year-long caching", got)
	}

	// Another item's digest is not served through this item.
	rec = doReq(t, f.srv, http.MethodGet, "/api/factory/items/"+first.ID+"/pictures/"+secondSHA, nil, f.headers())
	if rec.Code != 404 {
		t.Fatalf("another item's picture = %d, want 404", rec.Code)
	}

	// A shot the item's round record names is served too, through that item only.
	shotPNG := testPNG(9)
	sha, err := f.store.pictures.put(shotPNG)
	if err != nil {
		t.Fatal(err)
	}
	if err := factoryWriteShots(&f.store.pictures, first.ID, 1, []FactoryShot{
		{Screen: "work item", Case: "ready", Width: 390, Theme: "dark", After: sha},
	}); err != nil {
		t.Fatal(err)
	}
	rec = doReq(t, f.srv, http.MethodGet, "/api/factory/items/"+first.ID+"/pictures/"+sha, nil, f.headers())
	if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), shotPNG) {
		t.Fatalf("round shot = %d, body %x", rec.Code, rec.Body.Bytes())
	}
	rec = doReq(t, f.srv, http.MethodGet, "/api/factory/items/"+second.ID+"/pictures/"+sha, nil, f.headers())
	if rec.Code != 404 {
		t.Fatalf("another item's round shot = %d, want 404", rec.Code)
	}
	// The pictures route now reports the shots and the round they came from.
	rec = doReq(t, f.srv, http.MethodGet, "/api/factory/items/"+first.ID+"/pictures", nil, f.headers())
	decodeBody(t, rec, &listed)
	if len(listed.Shots) != 1 || listed.Round != 1 || listed.Shots[0].After != sha {
		t.Fatalf("pictures with shots = %+v", listed)
	}
}

// TestThePicturesRoutesNameAnUnknownItem: the route answers the words a client
// reads as its own stale list, so a vanished item is a failure with another
// try rather than "no pictures" (pictures P5). Both the list and the bytes
// routes say it.
func TestThePicturesRoutesNameAnUnknownItem(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	for _, path := range []string{
		"/api/factory/items/no-such-item/pictures",
		"/api/factory/items/no-such-item/pictures/" + factoryDigest(testPNG(1)),
	} {
		rec := doReq(t, f.srv, http.MethodGet, path, nil, f.headers())
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: status = %d, want 404", path, rec.Code)
		}
		var body struct {
			Error string `json:"error"`
		}
		decodeBody(t, rec, &body)
		if body.Error != "unknown factory item" {
			t.Fatalf("%s: error = %q, want %q", path, body.Error, "unknown factory item")
		}
	}
}

// TestCollectShotsRefusesALinkedDirectory: a symbolic link at .marshal or
// .marshal/ui-shots escapes the checkout even though every component below is
// checked, so the manifest's directory must be real directories inside it.
func TestCollectShotsRefusesALinkedDirectory(t *testing.T) {
	for _, linked := range []string{".marshal", filepath.Join(".marshal", "ui-shots")} {
		t.Run(linked, func(t *testing.T) {
			checkout := t.TempDir()
			store := factoryPictureStore{dir: t.TempDir()}
			real := t.TempDir()
			if err := os.MkdirAll(filepath.Join(real, "ui-shots"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(real, "ui-shots", "round.json"), []byte("[]"), 0o644); err != nil {
				t.Fatal(err)
			}
			if linked == ".marshal" {
				if err := os.Symlink(real, filepath.Join(checkout, ".marshal")); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
			} else {
				if err := os.MkdirAll(filepath.Join(checkout, ".marshal"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(real, "ui-shots"), filepath.Join(checkout, ".marshal", "ui-shots")); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
			}
			if _, err := factoryCollectShots(checkout, &store); err == nil || !strings.Contains(err.Error(), "symbolic link") {
				t.Fatalf("a linked %s = %v, want a refusal naming the symbolic link", linked, err)
			}
		})
	}
}

// shotsHost is a local host whose git checkout is the fixture's worktree and
// whose picture store is a fresh directory the test can read back.
func shotsHost(t *testing.T) (*factoryLocalHost, FactoryItem, FactoryWorker, string, *factoryPictureStore) {
	t.Helper()
	g, item, worker, work, _ := factoryGitFixture(t)
	pictures := &factoryPictureStore{dir: filepath.Join(t.TempDir(), "pictures")}
	g.pictures = pictures
	h := &factoryLocalHost{fleet: g.fleet, workers: newFactoryWorkers(g.fleet), git: g}
	return h, item, worker, work, pictures
}

// writeOneShot writes a one-entry manifest and its picture into a checkout.
func writeOneShot(t *testing.T, checkout, name string, png []byte) {
	t.Helper()
	writeShotManifest(t, checkout, []map[string]any{
		{"screen": "work item", "case": "ready", "width": 390, "theme": "dark", "after": name},
	}, map[string][]byte{name: png})
}

func TestKeepShotsAfterACompletedTurn(t *testing.T) {
	h, item, worker, work, pictures := shotsHost(t)
	writeOneShot(t, work, "after/one.png", testPNG(1))
	effect := FactoryEffect{ID: "e-1", Kind: "implement", Round: 1, Worker: &worker}
	out := FactoryOutcome{EffectID: "e-1", Confirmed: true, HeadSHA: "head"}

	got, err := h.keepShots(item, effect, out, nil)
	if err != nil {
		t.Fatalf("keepShots: %v", err)
	}
	if got.EffectID != out.EffectID || !got.Confirmed || got.HeadSHA != out.HeadSHA {
		t.Fatalf("keepShots changed the outcome: %+v, want %+v", got, out)
	}
	round, shots, err := factoryReadShots(pictures, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if round != 1 || len(shots) != 1 || shots[0].After != factoryDigest(testPNG(1)) {
		t.Fatalf("record = round %d, %+v; want round 1's shot", round, shots)
	}
}

func TestKeepShotsPassesAnErrorThrough(t *testing.T) {
	h, item, worker, work, pictures := shotsHost(t)
	writeOneShot(t, work, "after/one.png", testPNG(1))
	effect := FactoryEffect{ID: "e-1", Kind: "implement", Round: 1, Worker: &worker}
	out := FactoryOutcome{EffectID: "e-1"}
	cause := errors.New("turn failed")

	got, err := h.keepShots(item, effect, out, cause)
	if err != cause {
		t.Fatalf("keepShots error = %v, want the same value %v", err, cause)
	}
	if got.EffectID != out.EffectID {
		t.Fatalf("keepShots changed the outcome: %+v, want %+v", got, out)
	}
	if round, shots, err := factoryReadShots(pictures, item.ID); err != nil || round != 0 || len(shots) != 0 {
		t.Fatalf("a failed turn recorded %d/%+v, err %v", round, shots, err)
	}
}

func TestKeepShotsOnlyForAnImplementer(t *testing.T) {
	h, item, worker, work, pictures := shotsHost(t)
	writeOneShot(t, work, "after/one.png", testPNG(1))

	for _, kind := range []string{"review", "describe"} {
		effect := FactoryEffect{ID: "e-" + kind, Kind: kind, Round: 1, Worker: &worker}
		if _, err := h.keepShots(item, effect, FactoryOutcome{EffectID: effect.ID}, nil); err != nil {
			t.Fatalf("keepShots(%s): %v", kind, err)
		}
	}
	if round, shots, err := factoryReadShots(pictures, item.ID); err != nil || round != 0 || len(shots) != 0 {
		t.Fatalf("a non-implementer turn recorded %d/%+v, err %v", round, shots, err)
	}
}

func TestARoundWithNoPicturesKeepsTheLast(t *testing.T) {
	h, item, worker, work, pictures := shotsHost(t)
	writeOneShot(t, work, "after/one.png", testPNG(1))
	first := FactoryEffect{ID: "e-1", Kind: "implement", Round: 1, Worker: &worker}
	if _, err := h.keepShots(item, first, FactoryOutcome{EffectID: "e-1"}, nil); err != nil {
		t.Fatal(err)
	}

	// The next round runs in the same checkout with no manifest at all.
	if err := os.RemoveAll(filepath.Join(work, ".marshal", "ui-shots")); err != nil {
		t.Fatal(err)
	}
	second := FactoryEffect{ID: "e-2", Kind: "implement", Round: 2, Worker: &worker}
	if _, err := h.keepShots(item, second, FactoryOutcome{EffectID: "e-2"}, nil); err != nil {
		t.Fatal(err)
	}
	round, shots, err := factoryReadShots(pictures, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if round != 1 || len(shots) != 1 || shots[0].After != factoryDigest(testPNG(1)) {
		t.Fatalf("no manifest recorded %d/%+v; want round 1's shot kept", round, shots)
	}

	// An empty manifest is no pictures either.
	dir := filepath.Join(work, ".marshal", "ui-shots")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "round.json"), []byte("[]"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := h.keepShots(item, second, FactoryOutcome{EffectID: "e-2"}, nil); err != nil {
		t.Fatal(err)
	}
	round, shots, err = factoryReadShots(pictures, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if round != 1 || len(shots) != 1 || shots[0].After != factoryDigest(testPNG(1)) {
		t.Fatalf("an empty manifest recorded %d/%+v; want round 1's shot kept", round, shots)
	}
}

// shotsTurnHost turns the package's turn fixture into a local host that can
// collect its checkout's pictures: the worker's agent is a git checkout of the
// item's branch, the fleet has git, and the pictures live in a fresh store.
func shotsTurnHost(t *testing.T, fx *turnFixture) (*factoryLocalHost, FactoryItem, FactoryWorker, *factoryPictureStore) {
	t.Helper()
	item := fx.item
	item.Branch = "marshal/factory/" + item.ID
	a, ok := fx.fleet.ws.Agent(fx.worker.AgentID)
	if !ok {
		t.Fatalf("turn fixture has no agent %s", fx.worker.AgentID)
	}
	a.SourceKind = "git"
	a.SourceRef = item.RepoID
	if err := fx.fleet.ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}
	rt, err := fx.fleet.runtimeForAgent(fx.worker.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	rt.sourceKind = "git"
	pictures := &factoryPictureStore{dir: filepath.Join(t.TempDir(), "pictures")}
	g := newFactoryGit(fx.fleet)
	g.pictures = pictures
	workers := fx.workers()
	workers.pictures = pictures
	return &factoryLocalHost{fleet: fx.fleet, workers: workers, git: g}, item, fx.worker, pictures
}

// TestEveryTurnMethodKeepsShots drives all three turn methods on a host whose
// workers are the package's turn fixture, a fake control agent. Each method
// completes an implementer turn with a manifest in its checkout and the host's
// record holds the picture afterwards.
func TestEveryTurnMethodKeepsShots(t *testing.T) {
	ctx := context.Background()
	shot := testPNG(1)
	checkRecord := func(t *testing.T, pictures *factoryPictureStore, itemID string) {
		t.Helper()
		round, shots, err := factoryReadShots(pictures, itemID)
		if err != nil {
			t.Fatal(err)
		}
		if round != 1 || len(shots) != 1 || shots[0].After != factoryDigest(shot) {
			t.Fatalf("record = round %d, %+v; want round 1's shot", round, shots)
		}
	}

	t.Run("ExecuteTurn", func(t *testing.T) {
		fx := newTurnFixture(t, "shots-execute")
		fx.item.Approvals = []FactoryApproval{{Plan: "plan", Spec: "spec"}}
		h, item, _, pictures := shotsTurnHost(t, fx)
		writeOneShot(t, fx.root, "after/one.png", shot)
		fx.liveTurn(t, turnStack(t, "turn-0", "the previous turn"), turnStack(t, "turn-1", "the report"))
		out, err := h.ExecuteTurn(ctx, item, fx.effect())
		if err != nil {
			t.Fatalf("ExecuteTurn: %v", err)
		}
		if !out.Confirmed {
			t.Fatalf("the turn did not complete: %+v", out)
		}
		checkRecord(t, pictures, item.ID)
	})

	t.Run("ContinueTurn", func(t *testing.T) {
		fx := newTurnFixture(t, "shots-continue")
		fx.item.Approvals = []FactoryApproval{{Plan: "plan", Spec: "spec"}}
		d := &FactoryDelegatedTurn{
			EffectID: "op1", WorkerID: fx.worker.AgentID, SessionID: fx.worker.SessionID,
			ParentTurnID: "turn:1", ContinuationID: "cont-1", State: factoryDelegatedDispatched,
		}
		fx.item.Effects = []FactoryEffect{{ID: "op1", Kind: "implement", Status: "dispatched", Worker: &fx.worker, Delegated: d}}
		h, item, worker, pictures := shotsTurnHost(t, fx)
		writeOneShot(t, fx.root, "after/one.png", shot)
		fx.liveTurn(t,
			synthTurnStack(t, "turn:1", "do the work", nil, ""),
			synthTurnStack(t, "turn:2", "Continuation ID: cont-1", nil, "done"))
		fx.tr.results["session/status"] = delegatedStatus(t, true)
		effect := FactoryEffect{ID: "op1", Kind: "implement", Round: 1, Worker: &worker, Delegated: d}
		out, err := h.ContinueTurn(ctx, item, effect)
		if err != nil {
			t.Fatalf("ContinueTurn: %v", err)
		}
		if !out.Confirmed {
			t.Fatalf("the continuation did not complete: %+v", out)
		}
		checkRecord(t, pictures, item.ID)
	})

	t.Run("CollectTurn", func(t *testing.T) {
		fx := newTurnFixture(t, "shots-collect")
		h, item, _, pictures := shotsTurnHost(t, fx)
		writeOneShot(t, fx.root, "after/one.png", shot)
		effect := fx.collectEffect(t, "turn-1")
		fx.tr.stackResult = turnStack(t, "turn-1", "the report")
		fx.tr.results["session/turn"] = json.RawMessage(`{"last":{"turnId":"turn-1","stopReason":"end_turn"}}`)
		out, err := h.CollectTurn(ctx, item, effect)
		if err != nil {
			t.Fatalf("CollectTurn: %v", err)
		}
		if !out.Confirmed {
			t.Fatalf("the collected turn did not complete: %+v", out)
		}
		checkRecord(t, pictures, item.ID)
	})
}

var _ = httptest.NewRecorder
