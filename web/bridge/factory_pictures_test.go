package bridge

import (
	"bytes"
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// testPNG and testJPEG answer small valid pictures by their magic bytes. The
// seed byte lets a test make two pictures with different digests.
func testPNG(seed byte) []byte {
	return append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), seed, 0, 0, 0, 0, 0, 0)
}

func testJPEG(seed byte) []byte {
	return append([]byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01"), seed, 0, 0, 0)
}

func pictureUpload(name, about string, data []byte) FactoryPictureUpload {
	return FactoryPictureUpload{Name: name, About: about, Data: data}
}

// picturesHandoff is a valid handoff for these tests: a target branch and the
// routing profile the fixture's canned configuration serves.
func picturesHandoff(f *factoryDefaultsFixture, requestID string) FactoryCreate {
	req := f.handoff(requestID, f.root)
	req.Config.TargetBranch = "main"
	routing := factoryDefaultsRouting()
	req.Config.ImplementerRouting = routing
	req.Config.ReviewerRouting = routing
	return req
}

// updateDraftWithPictures runs one replacement through the same MCP order a
// client's edit takes: prepare outside the lock, then authorize the append.
func updateDraftWithPictures(t *testing.T, f *factoryDefaultsFixture, item FactoryItem, requestID string, uploads []FactoryPictureUpload) (FactoryItem, error) {
	t.Helper()
	fa, ok := f.api.(*factoryAPI)
	if !ok {
		t.Fatalf("factory API is %T", f.api)
	}
	req := f.handoff(requestID, f.root)
	req.Title = item.Title
	req.Plan = item.Draft.Plan
	req.Spec = item.Draft.Spec
	req.Config = item.Draft.Config
	req.PictureUploads = uploads
	resolved, err := fa.PrepareDraft(req)
	if err != nil {
		return FactoryItem{}, err
	}
	return fa.ReplaceDraftAuthorized(item.ID, req, resolved, item.Version, nil,
		factoryPrincipal{ClientID: "c1", ProjectID: "proj", Action: factoryCapabilityEditDraft})
}

func TestADraftKeepsItsPictures(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	req := picturesHandoff(f, "create-pictures")
	// An explicitly empty list is written as an empty JSON array, so the draft
	// is created with its pictures and keeps them.
	req.PictureUploads = []FactoryPictureUpload{
		pictureUpload("before.png", "the screen before", testPNG(1)),
		pictureUpload("after.jpg", "the screen after", testJPEG(2)),
	}
	item := f.created(t, req)
	if len(item.Draft.Pictures) != 2 {
		t.Fatalf("stored pictures = %+v, want 2", item.Draft.Pictures)
	}
	if item.Draft.Pictures[0].Name != "before.png" || item.Draft.Pictures[0].About != "the screen before" ||
		item.Draft.Pictures[0].Bytes != len(testPNG(1)) || item.Draft.Pictures[1].Name != "after.jpg" {
		t.Fatalf("stored pictures = %+v", item.Draft.Pictures)
	}
	// The bytes are served from the store by the digest the draft recorded.
	rc, typ, err := f.store.pictures.open(item.Draft.Pictures[0].SHA256)
	if err != nil {
		t.Fatalf("open stored picture: %v", err)
	}
	defer rc.Close()
	got := new(bytes.Buffer)
	if _, err := got.ReadFrom(rc); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Bytes(), testPNG(1)) || typ != "image/png" {
		t.Fatalf("stored picture = %x (%s), want the uploaded PNG", got.Bytes(), typ)
	}
}

func TestAnUpdateWithoutPicturesKeepsThem(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	req := picturesHandoff(f, "create-keep")
	req.PictureUploads = []FactoryPictureUpload{pictureUpload("shot.png", "a shot", testPNG(3))}
	item := f.created(t, req)
	if len(item.Draft.Pictures) != 1 {
		t.Fatalf("created pictures = %+v", item.Draft.Pictures)
	}
	// An update that leaves the field out keeps the draft's pictures.
	saved, err := updateDraftWithPictures(t, f, item, "update-keep", nil)
	if err != nil {
		t.Fatalf("update without pictures: %v", err)
	}
	if len(saved.Draft.Pictures) != 1 || saved.Draft.Pictures[0].SHA256 != item.Draft.Pictures[0].SHA256 {
		t.Fatalf("an update without pictures changed them: %+v", saved.Draft.Pictures)
	}
	// An empty list removes them.
	removed, err := updateDraftWithPictures(t, f, saved, "update-remove", []FactoryPictureUpload{})
	if err != nil {
		t.Fatalf("update with an empty picture list: %v", err)
	}
	if len(removed.Draft.Pictures) != 0 {
		t.Fatalf("an empty picture list did not remove the pictures: %+v", removed.Draft.Pictures)
	}
}

func TestAPictureThatIsNotOneIsRefused(t *testing.T) {
	tooBig := append(testPNG(9), make([]byte, factoryPictureMaxBytes)...)
	cases := []struct {
		name    string
		uploads []FactoryPictureUpload
	}{
		{"text named .png", []FactoryPictureUpload{pictureUpload("fake.png", "", []byte("not a picture at all"))}},
		{"one over the limit", []FactoryPictureUpload{pictureUpload("big.png", "", tooBig)}},
		{"a seventh", func() []FactoryPictureUpload {
			out := make([]FactoryPictureUpload, 0, factoryPictureMaxCount+1)
			for n := 0; n <= factoryPictureMaxCount; n++ {
				out = append(out, pictureUpload(string(rune('a'+n))+".png", "", testPNG(byte(n))))
			}
			return out
		}()},
		{"a repeated name", []FactoryPictureUpload{
			pictureUpload("same.png", "", testPNG(1)),
			pictureUpload("same.png", "", testPNG(2)),
		}},
		{"a name with a slash", []FactoryPictureUpload{pictureUpload("dir/a.png", "", testPNG(1))}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFactoryDefaultsFixture(t)
			req := picturesHandoff(f, "create-bad-picture")
			req.PictureUploads = tc.uploads
			rec := f.create(t, req)
			if rec.Code != 400 {
				t.Fatalf("status = %d, body %s, want 400", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), "picture") {
				t.Fatalf("refusal = %s, want it to name the picture field", rec.Body.String())
			}
		})
	}
}

func TestApprovalHashWithoutPicturesIsUnchanged(t *testing.T) {
	snap := &EditSnapshot{BaseCommit: "base", SHA256: "abc"}
	for _, criteria := range []string{"", "sha256:criteria"} {
		got := factoryApprovalHashFor("plan", "spec", snap, criteria, nil)
		want := factoryApprovalHashWithCriteria("plan", "spec", snap, criteria)
		if got != want {
			t.Fatalf("criteria %q: hash without pictures changed: %s, want %s", criteria, got, want)
		}
		if empty := factoryApprovalHashFor("plan", "spec", snap, criteria, []FactoryPicture{}); empty != want {
			t.Fatalf("criteria %q: an empty picture list changed the hash: %s, want %s", criteria, empty, want)
		}
		// The two older entry points are unchanged.
		if criteria == "" && want != factoryApprovalHash("plan", "spec", snap) {
			t.Fatalf("factoryApprovalHashWithCriteria changed its no-criteria answer")
		}
	}
	if got := factoryApprovalHashFor("plan", "spec", nil, "", nil); got != FactoryPlanHash("plan", "spec") {
		t.Fatalf("a bare approval's hash changed: %s", got)
	}
}

func TestAChangedPictureChangesTheApproval(t *testing.T) {
	first := []FactoryPicture{{Name: "shot.png", About: "a shot", SHA256: factoryDigest(testPNG(1)), Bytes: len(testPNG(1))}}
	second := []FactoryPicture{{Name: "shot.png", About: "a shot", SHA256: factoryDigest(testPNG(2)), Bytes: len(testPNG(2))}}
	one := factoryApprovalHashFor("plan", "spec", nil, "", first)
	two := factoryApprovalHashFor("plan", "spec", nil, "", second)
	if one == two {
		t.Fatalf("a changed picture did not change the approval hash")
	}
	// Approving a draft copies its pictures onto the approval and binds them.
	f := newFactoryDefaultsFixture(t)
	req := picturesHandoff(f, "create-approve")
	req.PictureUploads = []FactoryPictureUpload{pictureUpload("shot.png", "a shot", testPNG(1))}
	item := f.created(t, req)
	approved := doReq(t, f.srv, "POST", "/api/factory/items/"+item.ID+"/commands",
		FactoryCommand{RequestID: "approve-pictures", Kind: "approve", ExpectedVersion: item.Version}, f.headers())
	if approved.Code != 200 {
		t.Fatalf("approve: status %d, body %s", approved.Code, approved.Body.String())
	}
	var body struct {
		Item FactoryItem `json:"item"`
	}
	decodeBody(t, approved, &body)
	if len(body.Item.Approvals) != 1 || len(body.Item.Approvals[0].Pictures) != 1 ||
		body.Item.Approvals[0].Pictures[0].SHA256 != item.Draft.Pictures[0].SHA256 {
		t.Fatalf("approval pictures = %+v, want the draft's", body.Item.Approvals)
	}
	ap := body.Item.Approvals[0]
	if ap.PlanHash != factoryApprovalHashFor(ap.Plan, ap.Spec, ap.EditSnapshot, ap.AcceptanceCriteriaDigest, ap.Pictures) {
		t.Fatalf("approval hash does not bind its pictures")
	}
	if ap.PlanHash == factoryApprovalHashFor(ap.Plan, ap.Spec, ap.EditSnapshot, ap.AcceptanceCriteriaDigest, nil) {
		t.Fatalf("approval hash ignores its pictures")
	}
}

func TestTheSeedCommitsThePictures(t *testing.T) {
	g, item, worker, work, _ := factoryGitFixture(t)
	pictures := factoryPictureStore{dir: t.TempDir()}
	png := testPNG(7)
	sha, err := pictures.put(png)
	if err != nil {
		t.Fatal(err)
	}
	g.pictures = &pictures
	item.Approvals[0].Pictures = []FactoryPicture{{Name: "work-item.png", About: "the work item", SHA256: sha, Bytes: len(png)}}
	head, _, err := g.Seed(context.Background(), item, worker)
	if err != nil {
		t.Fatal(err)
	}
	const rel = "docs/marshal-factory/item-1/pictures/work-item.png"
	data, err := os.ReadFile(filepath.Join(work, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("the seed did not write the picture at %s: %v", rel, err)
	}
	if !bytes.Equal(data, png) {
		t.Fatalf("the seed wrote %x, want the approved picture %x", data, png)
	}
	committed, err := os.ReadFile(filepath.Join(work, filepath.FromSlash(rel)))
	if err != nil || !bytes.Equal(committed, png) {
		t.Fatalf("the picture is not in the checkout")
	}
	// It is in the seed's commit, not merely in the worktree.
	out, err := g.raw(context.Background(), work, "show", head+":"+rel)
	if err != nil || !bytes.Equal(out, png) {
		t.Fatalf("committed picture = %x, err %v", out, err)
	}
}

func TestBothPromptsListThePictures(t *testing.T) {
	i := loopItem()
	i.Approvals[0].Pictures = []FactoryPicture{
		{Name: "work-item.png", About: "the work item at 390px", SHA256: factoryDigest(testPNG(1)), Bytes: 10},
		{Name: "handoff.jpg", About: "the handoff", SHA256: factoryDigest(testJPEG(2)), Bytes: 10},
	}
	wantPath := "docs/marshal-factory/item/pictures/work-item.png"
	for _, role := range []struct{ kind, worker, instruction string }{
		{"implement", "implementer", "Build what these pictures show."},
		{"review", "reviewer", "image.view"},
	} {
		e := factoryNext(&i, role.kind, role.worker, 1, time.Now())
		prompt, err := BuildFactoryPrompt(i, *e)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(prompt, "Approved pictures:") {
			t.Fatalf("%s prompt has no pictures section:\n%s", role.kind, prompt)
		}
		if !strings.Contains(prompt, wantPath) || !strings.Contains(prompt, "the work item at 390px") ||
			!strings.Contains(prompt, "docs/marshal-factory/item/pictures/handoff.jpg") {
			t.Fatalf("%s prompt does not list the pictures:\n%s", role.kind, prompt)
		}
		if !strings.Contains(prompt, role.instruction) {
			t.Fatalf("%s prompt lacks the instruction %q:\n%s", role.kind, role.instruction, prompt)
		}
	}
}

// TestThePromptOmitsPicturesTheSeedDidNotCommit: a host whose seed wrote no
// pictures — a peer host with no picture store — must not send either worker
// to read files that are not on the branch (pictures P2, P6). The prompt lists
// pictures only when the seed that ran beside it could have committed them.
func TestThePromptOmitsPicturesTheSeedDidNotCommit(t *testing.T) {
	i := loopItem()
	i.Approvals[0].Pictures = []FactoryPicture{
		{Name: "work-item.png", About: "the work item at 390px", SHA256: factoryDigest(testPNG(1)), Bytes: 10},
	}
	for _, kind := range []struct{ kind, worker string }{
		{"implement", "implementer"}, {"review", "reviewer"},
	} {
		e := factoryNext(&i, kind.kind, kind.worker, 1, time.Now())
		prompt, err := buildFactoryPromptWithCheckout(i, *e, nil, nil, false, "", "", "", "", false, nil, "")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(prompt, "Approved pictures:") || strings.Contains(prompt, "pictures/work-item.png") {
			t.Fatalf("%s prompt names pictures the seed did not commit:\n%s", kind.kind, prompt)
		}
	}
}

func TestTheJournalHoldsNoPictureBytes(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	marker := []byte("PICTURE-MARKER-BYTES")
	png := append(testPNG(5), marker...)
	req := picturesHandoff(f, "create-journal")
	req.PictureUploads = []FactoryPictureUpload{pictureUpload("marked.png", "a marked screen", png)}
	item := f.created(t, req)
	if len(item.Draft.Pictures) != 1 {
		t.Fatalf("stored pictures = %+v", item.Draft.Pictures)
	}
	journal, err := os.ReadFile(filepath.Join(filepath.Dir(f.store.file.Name()), "journal.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(journal, marker) {
		t.Fatalf("the journal holds the picture's raw bytes")
	}
	if bytes.Contains(journal, []byte(base64.StdEncoding.EncodeToString(png))) {
		t.Fatalf("the journal holds the picture's base64 bytes")
	}
	if !bytes.Contains(journal, []byte(item.Draft.Pictures[0].SHA256)) ||
		!bytes.Contains(journal, []byte("marked.png")) {
		t.Fatalf("the journal does not hold the picture's description and digest")
	}
}

// TestAStoredPictureTheStoreDoesNotHoldIsRefused: a client that lists pictures
// without uploading them, quoting a digest the bridge never stored, is refused
// rather than journalled; the seed and the picture route would otherwise trust
// it (pictures P1).
func TestAStoredPictureTheStoreDoesNotHoldIsRefused(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	req := picturesHandoff(f, "create-quoted")
	req.Pictures = []FactoryPicture{{
		Name:   "ghost.png",
		About:  "a picture nobody uploaded",
		SHA256: factoryDigest(testPNG(1)),
		Bytes:  len(testPNG(1)),
	}}
	rec := doReq(t, f.srv, "POST", "/api/factory/items", req, f.headers())
	if rec.Code == 200 {
		t.Fatalf("a draft naming a picture the store does not hold was accepted: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "pictures[0]") {
		t.Fatalf("refusal = %s, want it to name the pictures field", rec.Body.String())
	}
	if items := f.store.List(); len(items) != 0 {
		t.Fatalf("the refused draft was journalled: %+v", items)
	}
}

// TestTheSeedSkipsPicturesWithoutAStore: a host without the home's picture
// store (a peer host running an item whose approval carries pictures) seeds
// without them rather than refusing, because a missing picture never stops an
// item (pictures P6).
func TestTheSeedSkipsPicturesWithoutAStore(t *testing.T) {
	g, item, worker, work, _ := factoryGitFixture(t)
	g.pictures = nil
	item.Approvals[0].Pictures = []FactoryPicture{{
		Name:   "work-item.png",
		About:  "the work item",
		SHA256: factoryDigest(testPNG(7)),
		Bytes:  len(testPNG(7)),
	}}
	if _, _, err := g.Seed(context.Background(), item, worker); err != nil {
		t.Fatalf("the seed refused an item whose host holds no picture store: %v", err)
	}
	if _, err := os.Stat(filepath.Join(work, ".git")); err != nil {
		t.Fatalf("the seed did not commit: %v", err)
	}
}
