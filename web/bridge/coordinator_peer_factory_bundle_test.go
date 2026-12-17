package bridge

// The factory family's streamed bundle transfers (multi-host factory design H4,
// decision 3), against two real bridges and a real git repository.
//
// A bundle is uploaded to the host's mirror and a worker's result downloaded
// from it over the family's streamed routes. A partial transfer leaves nothing
// applied at the receiver, and a retry starts the transfer again from the
// start. A result is verified at the home: a head that does not descend from
// the base the home named is refused and pushes nothing.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// factoryRawReq issues one request with a raw body against the daemon's own
// socket handler, which is where the streamed bundle routes are served.
func factoryRawReq(t *testing.T, s *Server, method, path string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.Host = "localhost"
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	s.SocketHandler().ServeHTTP(rec, req)
	return rec
}

// factoryPeerStreamBytes is one bundle transfer's body: the header as one line
// of JSON, then the bundle's bytes.
func factoryPeerStreamBytes(t *testing.T, header contract.CoordinatorPeerFactoryBundle, bundle []byte) []byte {
	t.Helper()
	line, err := json.Marshal(header)
	if err != nil {
		t.Fatal(err)
	}
	out := append(append([]byte(nil), line...), '\n')
	return append(out, bundle...)
}

// factoryPeerBundle is one bundle a test uploaded or downloaded: its header
// and its bytes.
type factoryPeerBundle struct {
	header contract.CoordinatorPeerFactoryBundle
	bytes  []byte
}

// factoryPeerRepo is one bare repository in two daemons' registries: the
// repository id both fixtures share, and the base its main branch starts at.
type factoryPeerRepo struct {
	bare string
	base string
}

// sharedRepo registers one repository in both fixtures, at the same id and the
// same bare repository, and answers the mirror the home's clone fills.
func sharedRepo(t *testing.T, home, host *factoryPeerFixture) factoryPeerRepo {
	t.Helper()
	bare := newBareRepoFixture(t)
	for _, fx := range []*factoryPeerFixture{home, host} {
		if err := fx.ws.PutRepo(Repo{ID: "shared", URL: bare, Branch: "main", OwnerID: DefaultOwnerID}); err != nil {
			t.Fatalf("register repo: %v", err)
		}
	}
	return factoryPeerRepo{bare: bare, base: gitText(t, bare, "rev-parse", "main")}
}

// TestBundleUploadPartialLeavesNothing pins the upload half of decision 3: a
// bundle that stops short is refused, the host's mirror is untouched, and the
// retry from the start applies it.
func TestBundleUploadPartialLeavesNothing(t *testing.T) {
	ctx := context.Background()
	home, host := newFactoryPeerFixture(t), newFactoryPeerFixture(t)
	home.reach(t, "box", host.coordinatorPeerFixture)
	repo := sharedRepo(t, home, host)
	_, token := host.issueGrant(t, home.instanceID(), host.projectA, contract.CoordinatorPeerGrantRequest{FactoryWorker: true})

	// The home's mirror of the repository, holding its main branch.
	homeMirror := home.f.mirrorDirForSource("shared")
	gitText(t, "", "clone", "--mirror", repo.bare, homeMirror)
	head := gitText(t, homeMirror, "rev-parse", "refs/heads/main")

	// The host's mirror of the repository, which does not exist yet.
	res := factoryBundleTransfer(t, ctx, home, homeMirror, "shared", head)
	header := res.header
	header.Origin, header.Host, header.ProjectID = home.instanceID(), host.instanceID(), host.projectA
	header.ItemID, header.EffectID, header.Operation = "item-1", "spawn-1", "receive-bundle"
	full := factoryPeerStreamBytes(t, header, res.bytes)
	hostHeaders := map[string]string{
		"Content-Type":                      "application/x-marshal-factory-bundle",
		contract.CoordinatorPeerTokenHeader: token,
	}
	hostMirror := host.f.mirrorDirForSource("shared")

	// A partial transfer: the header arrives whole and the bundle stops short,
	// as a connection cut mid-transfer does.
	cut := append([]byte(nil), full[:len(full)-len(res.bytes)/2]...)
	rec := factoryRawReq(t, host.srv, http.MethodPost, contract.CoordinatorPeerFactoryPrefix+"receive-bundle", cut, hostHeaders)
	if rec.Code != http.StatusOK {
		t.Fatalf("the partial upload = %d %s", rec.Code, rec.Body)
	}
	var refused contract.CoordinatorPeerFactoryReceipt
	decodeBody(t, rec, &refused)
	if refused.State != contract.CoordinatorPeerFactoryRefused {
		t.Fatalf("the partial upload's receipt = %s (%s), want refused", refused.State, refused.Failure)
	}
	if _, err := os.Stat(filepath.Join(hostMirror, "HEAD")); !os.IsNotExist(err) {
		t.Fatalf("a partial upload left a mirror behind: %v", err)
	}

	// The retry starts the transfer again from the start, and this time the
	// host's mirror holds the commit the home sent.
	rec = factoryRawReq(t, host.srv, http.MethodPost, contract.CoordinatorPeerFactoryPrefix+"receive-bundle", full, hostHeaders)
	if rec.Code != http.StatusOK {
		t.Fatalf("the retried upload = %d %s", rec.Code, rec.Body)
	}
	var done contract.CoordinatorPeerFactoryReceipt
	decodeBody(t, rec, &done)
	if done.State != contract.CoordinatorPeerFactoryDone {
		t.Fatalf("the retried upload's receipt = %s (%s), want done", done.State, done.Failure)
	}
	if got := gitText(t, hostMirror, "rev-parse", "refs/heads/main"); got != head {
		t.Fatalf("the host's mirror holds main at %s, want %s", got, head)
	}
}

// factoryBundleUpload is one bundle the home made for its repository.
type factoryBundleUpload struct {
	header contract.CoordinatorPeerFactoryBundle
	bytes  []byte
}

// factoryBundleTransfer offers the host the commits it lacks for one head,
// makes the bundle, and answers what the home would upload.
func factoryBundleTransfer(t *testing.T, ctx context.Context, home *factoryPeerFixture, homeMirror, repoID, head string) factoryBundleUpload {
	t.Helper()
	hostMirror := filepath.Join(t.TempDir(), "absent")
	tips, err := factoryMirrorTipsAt(ctx, home.f.git, repoID, hostMirror)
	if err != nil {
		t.Fatalf("read the host's tips: %v", err)
	}
	offer, err := factoryOfferBundle(ctx, home.f.git, homeMirror, tips, map[string]string{"refs/heads/main": head}, home.f.factoryBundleLimit())
	if err != nil || offer.empty() {
		t.Fatalf("offer the bundle: %v, empty=%v", err, offer.empty())
	}
	res, err := factoryWriteBundle(ctx, home.f.git, homeMirror, offer, home.f.stateDir)
	if err != nil {
		t.Fatalf("write the bundle: %v", err)
	}
	body, err := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if err != nil {
		t.Fatalf("read the bundle: %v", err)
	}
	offerJSON, err := coordinatorPeerFactoryStreamOffer(offer)
	if err != nil {
		t.Fatal(err)
	}
	header := contract.CoordinatorPeerFactoryBundle{
		Offer: offerJSON, Size: res.Size, SHA256: res.SHA256,
	}
	return factoryBundleUpload{header: header, bytes: body}
}

// TestResultDownloadIsVerifiedAtHome pins the result half of decision 3: the
// host streams a result bundle, the home downloads it, and the home verifies
// it before anything is pushed. A result that does not descend from the base
// the home named is refused there, and the home's mirror keeps the refs it
// had.
func TestResultDownloadIsVerifiedAtHome(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	home, host := newFactoryPeerFixture(t), newFactoryPeerFixture(t)
	home.reach(t, "box", host.coordinatorPeerFixture)
	repo := sharedRepo(t, home, host)
	_, token := host.issueGrant(t, home.instanceID(), host.projectA, contract.CoordinatorPeerGrantRequest{FactoryWorker: true})

	// The home's mirror of the repository, holding its main branch at base,
	// and an unrelated commit it holds as well: the orphan is a commit the
	// home has that no result descends from.
	orphanWork := filepath.Join(t.TempDir(), "orphan")
	gitText(t, "", "clone", repo.bare, orphanWork)
	gitText(t, orphanWork, "config", "user.email", "t@example.com")
	gitText(t, orphanWork, "config", "user.name", "T")
	gitText(t, orphanWork, "checkout", "--orphan", "other")
	if err := os.WriteFile(filepath.Join(orphanWork, "other.txt"), []byte("other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, orphanWork, "add", "other.txt")
	gitText(t, orphanWork, "commit", "-m", "another root")
	gitText(t, orphanWork, "push", "origin", "other")
	orphan := gitText(t, orphanWork, "rev-parse", "HEAD")
	homeMirror := home.f.mirrorDirForSource("shared")
	gitText(t, "", "clone", "--mirror", repo.bare, homeMirror)

	// The host's worker: a checkout on the item's branch, one commit ahead of
	// the base, and a live runtime with a saved session, as a spawn leaves it.
	item := factoryPeerItem(host, "item-1")
	item.RepoID = "shared"
	checkout := filepath.Join(t.TempDir(), "checkout")
	gitText(t, "", "clone", repo.bare, checkout)
	gitText(t, checkout, "config", "user.email", "t@example.com")
	gitText(t, checkout, "config", "user.name", "T")
	gitText(t, checkout, "checkout", "-B", item.Branch, repo.base)
	if err := os.WriteFile(filepath.Join(checkout, "work.txt"), []byte("the work\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, checkout, "add", "work.txt")
	gitText(t, checkout, "commit", "-m", "implement the work")
	head := gitText(t, checkout, "rev-parse", "HEAD")
	tree := gitText(t, checkout, "rev-parse", "HEAD^{tree}")
	agentID, err := host.f.spawn(ctx, checkout, SpawnOptions{Name: "Factory implementer " + item.ID, Mode: "act"}, nil)
	if err != nil {
		t.Fatalf("spawn the worker's runtime: %v", err)
	}
	agent, ok := host.ws.Agent(agentID)
	if !ok || agent.SessionID == "" {
		t.Fatalf("the worker's agent = %+v, want a saved session", agent)
	}
	agent.FactoryItemID, agent.FactoryRole, agent.FactorySpawnEffectID = item.ID, "implementer", "spawn-1"
	agent.FactoryOrigin, agent.SourceKind, agent.SourceRef = home.instanceID(), "git", "shared"
	if err := host.ws.PutAgent(agent); err != nil {
		t.Fatal(err)
	}
	worker := FactoryWorker{AgentID: agentID, SessionID: agent.SessionID, Role: "implementer", SpawnEffectID: "spawn-1", Host: "peer-a"}

	itemJSON, err := json.Marshal(item)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(struct {
		Worker FactoryWorker `json:"worker"`
		Base   string        `json:"base"`
	}{worker, repo.base})
	if err != nil {
		t.Fatal(err)
	}
	req := contract.CoordinatorPeerFactoryRequest{
		Origin: home.instanceID(), Host: host.instanceID(), ProjectID: host.projectA,
		ItemID: item.ID, EffectID: "publish-1", Operation: "produce-result",
		Item: itemJSON, Payload: payload,
	}

	// The home downloads the worker's result over the streamed route.
	downloaded, err := home.srv.coordinatorPeerFactoryDownloadResult(ctx,
		coordinatorPeerEndpoint{Host: "box", Socket: host.socket}, token, req, home.f.factoryBundleLimit())
	if err != nil {
		t.Fatalf("download the result: %v", err)
	}
	if downloaded.HeadSHA != head || downloaded.TreeSHA != tree {
		t.Fatalf("the result = %s/%s, want %s/%s", downloaded.HeadSHA, downloaded.TreeSHA, head, tree)
	}
	if downloaded.Bundle == nil {
		t.Fatal("the downloaded result carried no bundle")
	}

	// The home verifies the result before anything is pushed, and records it in
	// its own mirror on the item's branch.
	mirror, err := newFactoryGit(home.f).receiveResult(ctx, item, downloaded, repo.base)
	if err != nil {
		t.Fatalf("verify the result at the home: %v", err)
	}
	if mirror != homeMirror {
		t.Fatalf("the result was received into %s, want the home's mirror %s", mirror, homeMirror)
	}
	if got := gitText(t, homeMirror, "rev-parse", "refs/heads/"+item.Branch); got != head {
		t.Fatalf("the home's mirror holds the item's branch at %s, want %s", got, head)
	}

	// A result whose bundle was made from another base — one the home holds
	// but no result descends from — is refused at the home, and the item's
	// branch stays where it was.
	foreign := downloaded
	offer := downloaded.Bundle.Offer
	offer.Prereqs = []string{orphan}
	bundle := *downloaded.Bundle
	bundle.Offer = offer
	foreign.Bundle = &bundle
	if _, err := newFactoryGit(home.f).receiveResult(ctx, item, foreign, orphan); err == nil {
		t.Fatal("the home accepted a result that does not descend from the base it named")
	}
	if got := gitText(t, homeMirror, "rev-parse", "refs/heads/"+item.Branch); got != head {
		t.Fatalf("a refused result moved the item's branch to %s, want %s", got, head)
	}

	// A download whose connection breaks partway still closes the bundle the
	// host made: its Close removes the temporary file, so none is left in the
	// host's state directory.
	reqBody, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	broken := httptest.NewRequest(http.MethodPost, contract.CoordinatorPeerFactoryPrefix+"produce-result", bytes.NewReader(reqBody))
	broken.Host = "localhost"
	broken.Header.Set("Content-Type", "application/json")
	broken.Header.Set(contract.CoordinatorPeerTokenHeader, token)
	host.srv.SocketHandler().ServeHTTP(&factoryBrokenResponse{}, broken)
	if left, _ := filepath.Glob(filepath.Join(host.f.stateDir, factoryBundleTempPrefix+"*")); len(left) != 0 {
		t.Fatalf("an aborted download left %d temporary bundles: %v", len(left), left)
	}
}

// factoryBrokenResponse is a download whose connection breaks after its first
// write: a transfer cut short, as a broken pipe or an aborted download is.
type factoryBrokenResponse struct {
	header http.Header
	wrote  int
}

func (w *factoryBrokenResponse) Header() http.Header {
	if w.header == nil {
		w.header = http.Header{}
	}
	return w.header
}

func (w *factoryBrokenResponse) WriteHeader(int) {}

func (w *factoryBrokenResponse) Write(p []byte) (int, error) {
	if w.wrote > 0 {
		return 0, errors.New("the connection broke")
	}
	w.wrote += len(p)
	return len(p), nil
}
