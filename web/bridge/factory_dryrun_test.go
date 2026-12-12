package bridge

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// journalBytes is the whole journal file as it stands, so a test can prove that
// a call wrote nothing at all rather than that it wrote nothing it can see
// through the store's own API.
func (fx *factoryMCPFixture) journalBytes(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(fx.dir, "journal.jsonl"))
	if err != nil {
		t.Fatalf("read the journal: %v", err)
	}
	return raw
}

// digestOfTexts is the answer the contract promises: byte counts and SHA-256,
// lower-case hex, over exactly the stored strings.
func digestOfTexts(plan, spec string) (int, string, int, string) {
	planSum := sha256.Sum256([]byte(plan))
	specSum := sha256.Sum256([]byte(spec))
	return len(plan), hex.EncodeToString(planSum[:]), len(spec), hex.EncodeToString(specSum[:])
}

// dryRunItem answers the single item a create's or replacement's dry run
// reported, decoded from the tool result.
func dryRunItem(t *testing.T, value map[string]any) map[string]any {
	t.Helper()
	items, ok := value["items"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("a dry run answered %v, want one item", value)
	}
	item, ok := items[0].(map[string]any)
	if !ok {
		t.Fatalf("a dry run's item is %T, not an object", items[0])
	}
	return item
}

// backlogCount is how many entries a project's backlog holds, or 0 when this
// fixture has no backlog store to count.
func (fx *factoryMCPFixture) backlogCount(t *testing.T) int {
	t.Helper()
	store := fx.fleet.backlogStore()
	if store == nil {
		return 0
	}
	entries, err := store.List(fx.root)
	if err != nil {
		t.Fatalf("list the backlog: %v", err)
	}
	return len(entries)
}

// TestDryRunCreateWritesNothing pins the property the whole feature is for: a
// dry run of a valid create answers the resolved values and writes nothing —
// the journal's bytes are unchanged, no item exists, and the request id it used
// is not recorded.
func TestDryRunCreateWritesNothing(t *testing.T) {
	fx := newMCPFactoryToolFixture(t, fullGrant())
	before := fx.journalBytes(t)
	backlogBefore := fx.backlogCount(t)

	args := fx.proposal("dry-1")
	args["dryRun"] = true
	value := factoryToolOK(t, fx.srv, fx.token, factoryToolCreateDraft, args)

	if after := fx.journalBytes(t); !bytes.Equal(before, after) {
		t.Fatalf("a dry run appended to the journal:\nbefore %s\nafter  %s", before, after)
	}
	if items := fx.store.List(); len(items) != 0 {
		t.Fatalf("a dry run stored %d items, want none: %+v", len(items), items)
	}
	if _, ok := fx.store.ItemForRequest(factoryScopedRequestID(fx.clientID, "dry-1")); ok {
		t.Fatal("a dry run recorded its request id")
	}
	if after := fx.backlogCount(t); after != backlogBefore {
		t.Fatalf("a dry run changed the backlog store: %d entries, want %d", after, backlogBefore)
	}
	// The answer is what the real call would store.
	item := dryRunItem(t, value)
	if item["title"] != "Add the thing" {
		t.Fatalf("dry run title = %v, want the request's", item["title"])
	}
	if _, ok := item["itemId"]; ok {
		t.Fatalf("a dry run answered an item id, which it cannot have: %v", item)
	}
}

// TestDryRunCreateThenRealCreateWithTheSameRequestId pins that a dry run does
// not spend the request id: the same id sent again for real creates the draft.
func TestDryRunCreateThenRealCreateWithTheSameRequestId(t *testing.T) {
	fx := newMCPFactoryToolFixture(t, fullGrant())
	args := fx.proposal("spend-me")
	args["dryRun"] = true
	factoryToolOK(t, fx.srv, fx.token, factoryToolCreateDraft, args)

	args["dryRun"] = false
	created := factoryToolOK(t, fx.srv, fx.token, factoryToolCreateDraft, args)
	id, _ := created["itemId"].(string)
	if id == "" {
		t.Fatalf("the real create after a dry run answered no item: %v", created)
	}
	// And it is exactly one draft: the dry run wrote none.
	if lines := fx.journalLines(t); lines != 1 {
		t.Fatalf("the journal holds %d records, want the one the real create appended", lines)
	}
}

// TestDryRunCreateWithAUsedRequestIdSaysSo pins decision 3: a dry run does not
// replay, so a request id that already produced an item is a refusal naming
// that item, with the field the caller has to change.
func TestDryRunCreateWithAUsedRequestIdSaysSo(t *testing.T) {
	fx := newMCPFactoryToolFixture(t, fullGrant())
	created := factoryToolOK(t, fx.srv, fx.token, factoryToolCreateDraft, fx.proposal("used"))
	id, _ := created["itemId"].(string)
	before := fx.journalBytes(t)

	args := fx.proposal("used")
	args["dryRun"] = true
	reply, value := runFactoryTool(t, fx.srv, fx.token, factoryToolCreateDraft, args)
	if !reply.IsError {
		t.Fatalf("a dry run on a spent request id succeeded: %v", value)
	}
	if value["code"] != factoryCodeInvalidInput {
		t.Fatalf("a spent request id answered %v, want invalid input", value)
	}
	if value["field"] != "requestId" {
		t.Fatalf("the refusal named field %v, want requestId", value["field"])
	}
	message, _ := value["message"].(string)
	if !strings.Contains(message, "request id already used by item "+id) {
		t.Fatalf("the refusal %q does not name item %s", message, id)
	}
	if after := fx.journalBytes(t); !bytes.Equal(before, after) {
		t.Fatal("a refused dry run appended to the journal")
	}
}

// TestDryRunReportsResolvedConfigAndSources pins what a dry run's answer shows:
// the resolved configuration with the host's project root blanked, each
// inheritable field with the layer that filled it, and the plan and spec
// digests rather than their text.
func TestDryRunReportsResolvedConfigAndSources(t *testing.T) {
	fx := newMCPFactoryToolFixture(t, fullGrant())
	fx.putSettings(t, fx.root, ProjectSettings{FactoryDefaults: &FactoryDefaults{
		TargetBranch: "develop",
		MaxRounds:    9,
	}})
	args := fx.proposal("sources-dry")
	config, ok := args["config"].(map[string]any)
	if !ok {
		t.Fatalf("proposal config is %T", args["config"])
	}
	// The target branch is the project's to fill; the routes are the request's
	// own. One of each is what makes the two sources tellable apart.
	delete(config, "targetBranch")
	args["dryRun"] = true

	value := factoryToolOK(t, fx.srv, fx.token, factoryToolCreateDraft, args)
	item := dryRunItem(t, value)
	resolved, ok := item["config"].(map[string]any)
	if !ok {
		t.Fatalf("the dry run's config is %T", item["config"])
	}
	if resolved["targetBranch"] != "develop" {
		t.Fatalf("targetBranch = %v, want the project default", resolved["targetBranch"])
	}
	if resolved["projectRoot"] != "" {
		t.Fatalf("the dry run leaked the host's project root: %v", resolved["projectRoot"])
	}
	sources, ok := item["sources"].(map[string]any)
	if !ok {
		t.Fatalf("the dry run's sources are %T", item["sources"])
	}
	for field, want := range map[string]string{
		"targetBranch":         factorySourceProjectFactoryDefaults,
		"maxRounds":            factorySourceProjectFactoryDefaults,
		"implementerRouting":   factorySourceRequest,
		"reviewerRouting":      factorySourceRequest,
		"reviewerInstructions": factorySourceUnset,
	} {
		if sources[field] != want {
			t.Fatalf("%s came from %v, want %q (all sources: %v)", field, sources[field], want, sources)
		}
	}
	planBytes, planSha, specBytes, specSha := digestOfTexts("implement the thing", "the specification")
	digest, ok := item["digest"].(map[string]any)
	if !ok {
		t.Fatalf("the dry run's digest is %T", item["digest"])
	}
	if int(digest["planBytes"].(float64)) != planBytes || digest["planSha256"] != planSha {
		t.Fatalf("plan digest = %v, want %d bytes and %s", digest, planBytes, planSha)
	}
	if int(digest["specBytes"].(float64)) != specBytes || digest["specSha256"] != specSha {
		t.Fatalf("spec digest = %v, want %d bytes and %s", digest, specBytes, specSha)
	}
	if _, ok := item["plan"]; ok {
		t.Fatalf("the dry run answered the plan text itself: %v", item)
	}
}

// TestDryRunRefusalCarriesFieldAndReason pins that a dry run refuses with the
// same code, field and reason the real call would: the refusal travels, and the
// underlying cause does not.
//
// The refusal is preflight's, which runs after the capability check the dry run
// shares with the real call: a repository this client may not target is refused
// as unavailable information, exactly as the real call refuses it, so a field
// the caller can fix is the one this test uses.
func TestDryRunRefusalCarriesFieldAndReason(t *testing.T) {
	fx := newMCPFactoryToolFixture(t, fullGrant())
	args := fx.proposal("refuse-me")
	config := args["config"].(map[string]any)
	delete(config, "targetBranch")
	args["dryRun"] = true

	reply, value := runFactoryTool(t, fx.srv, fx.token, factoryToolCreateDraft, args)
	if !reply.IsError {
		t.Fatalf("a dry run with no target branch succeeded: %v", value)
	}
	if value["code"] != factoryCodeUnsupported {
		t.Fatalf("the refusal code is %v, want %q", value["code"], factoryCodeUnsupported)
	}
	if value["field"] != "config.targetBranch" {
		t.Fatalf("the refusal names field %v, want config.targetBranch", value["field"])
	}
	if value["message"] != "configuration unsupported: target branch required" {
		t.Fatalf("the refusal reason is %q, want the bridge's own sentence", value["message"])
	}
	if _, ok := value["items"]; ok {
		t.Fatal("a refused dry run answered items")
	}
}

// TestRealCreateAnswersDigests pins the other half of decision 5: a real
// create's answer carries the byte counts and digests of what it stored, equal
// to the SHA-256 of the stored plan and specification, so a client checks what
// arrived without reading it back.
func TestRealCreateAnswersDigests(t *testing.T) {
	fx := newMCPFactoryToolFixture(t, fullGrant())
	created := factoryToolOK(t, fx.srv, fx.token, factoryToolCreateDraft, fx.proposal("digest-create"))
	id, _ := created["itemId"].(string)
	stored, err := fx.store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	planBytes, planSha, specBytes, specSha := digestOfTexts(stored.Draft.Plan, stored.Draft.Spec)
	if int(created["planBytes"].(float64)) != planBytes || created["planSha256"] != planSha {
		t.Fatalf("answer plan digest = %v/%v, want %d/%s", created["planBytes"], created["planSha256"], planBytes, planSha)
	}
	if int(created["specBytes"].(float64)) != specBytes || created["specSha256"] != specSha {
		t.Fatalf("answer spec digest = %v/%v, want %d/%s", created["specBytes"], created["specSha256"], specBytes, specSha)
	}
	// A replacement answers the same four members over the content it stored.
	updated := factoryToolOK(t, fx.srv, fx.token, factoryToolUpdateDraft,
		fx.update(id, "digest-update", stored.Version, "Add the other thing"))
	stored, err = fx.store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	_, planSha, _, specSha = digestOfTexts(stored.Draft.Plan, stored.Draft.Spec)
	if updated["planSha256"] != planSha || updated["specSha256"] != specSha {
		t.Fatalf("the replacement's answer digest = %v/%v, want %s/%s", updated["planSha256"], updated["specSha256"], planSha, specSha)
	}
}

// TestDryRunUpdateWritesNothing pins that a replacement's dry run checks the
// item and the candidate and leaves both exactly as they were.
func TestDryRunUpdateWritesNothing(t *testing.T) {
	fx := newMCPFactoryToolFixture(t, fullGrant())
	created := factoryToolOK(t, fx.srv, fx.token, factoryToolCreateDraft, fx.proposal("update-real"))
	id, _ := created["itemId"].(string)
	before := fx.journalBytes(t)
	stored, err := fx.store.Get(id)
	if err != nil {
		t.Fatal(err)
	}

	args := fx.update(id, "update-dry", stored.Version, "A dry run title")
	args["dryRun"] = true
	value := factoryToolOK(t, fx.srv, fx.token, factoryToolUpdateDraft, args)

	if after := fx.journalBytes(t); !bytes.Equal(before, after) {
		t.Fatalf("a dry run of a replacement appended to the journal:\nbefore %s\nafter  %s", before, after)
	}
	after, err := fx.store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if after.Version != stored.Version || after.Title != stored.Title {
		t.Fatalf("the item moved: version %d title %q, want version %d title %q", after.Version, after.Title, stored.Version, stored.Title)
	}
	if item := dryRunItem(t, value); item["title"] != "A dry run title" {
		t.Fatalf("the dry run answered title %v, want the candidate's", item["title"])
	}
}

// TestDryRunUpdateRefusesAStaleVersion pins that a replacement's dry run checks
// what the store checks: a version the item has moved past is the conflict the
// real call would answer, not a value it would store.
func TestDryRunUpdateRefusesAStaleVersion(t *testing.T) {
	fx := newMCPFactoryToolFixture(t, fullGrant())
	created := factoryToolOK(t, fx.srv, fx.token, factoryToolCreateDraft, fx.proposal("stale-real"))
	id, _ := created["itemId"].(string)
	before := fx.journalBytes(t)

	args := fx.update(id, "stale-dry", 7, "A stale title")
	args["dryRun"] = true
	code := factoryToolErrorCode(t, fx.srv, fx.token, factoryToolUpdateDraft, args)
	if code != factoryCodeConflict {
		t.Fatalf("a stale dry run answered %q, want %q", code, factoryCodeConflict)
	}
	if after := fx.journalBytes(t); !bytes.Equal(before, after) {
		t.Fatal("a refused dry run appended to the journal")
	}
}

// TestHTTPDryRunCreateAnswersWithoutWriting pins the HTTP surface's half of
// decision 3 and 5: `?dryRun=1` on the create route answers the resolved item
// and writes nothing, the same request id then creates for real, and the real
// answer carries the digests beside the item it stored.
func TestHTTPDryRunCreateAnswersWithoutWriting(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	req := f.handoff("http-dry", f.root)
	// The fields a handoff states itself when the project supplies no
	// defaults: a target branch and both routes, which preflight resolves
	// against the fixture's canned model configuration.
	req.Config.TargetBranch = "main"
	req.Config.ImplementerRouting = factoryDefaultsRouting()
	req.Config.ReviewerRouting = factoryDefaultsRouting()

	rec := doReq(t, f.srv, http.MethodPost, "/api/factory/items?dryRun=1", factoryHandoffBody(t, req), f.headers())
	if rec.Code != http.StatusOK {
		t.Fatalf("dry run: status %d, body %s", rec.Code, rec.Body.String())
	}
	var dry FactoryDryRunResult
	decodeBody(t, rec, &dry)
	if len(dry.Items) != 1 {
		t.Fatalf("the dry run answered %d items, want one", len(dry.Items))
	}
	if dry.Items[0].Config.ProjectRoot != "" {
		t.Fatalf("the dry run leaked the host's project root: %q", dry.Items[0].Config.ProjectRoot)
	}
	if items := f.store.List(); len(items) != 0 {
		t.Fatalf("a dry run stored %d items, want none", len(items))
	}

	// The same request id, for real, answers the item and its digests.
	rec = f.create(t, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create after a dry run: status %d, body %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Item    FactoryItem          `json:"item"`
		Digests FactoryContentDigest `json:"digests"`
	}
	decodeBody(t, rec, &body)
	planBytes, planSha, specBytes, specSha := digestOfTexts(body.Item.Draft.Plan, body.Item.Draft.Spec)
	if body.Digests.PlanBytes != planBytes || body.Digests.PlanSha256 != planSha {
		t.Fatalf("answer plan digest = %+v, want %d bytes and %s", body.Digests, planBytes, planSha)
	}
	if body.Digests.SpecBytes != specBytes || body.Digests.SpecSha256 != specSha {
		t.Fatalf("answer spec digest = %+v, want %d bytes and %s", body.Digests, specBytes, specSha)
	}
}
