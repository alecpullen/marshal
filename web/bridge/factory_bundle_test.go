package bridge

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// bundleFixture is one repository in two mirrors: the home's (a mirror clone of
// the forge, which is what the factory fetches into) and a worker host's (a
// second bare repository, which nothing fills but bundles). The tests here run
// the transfer between two directories on one machine, as plan 3 does.
type bundleFixture struct {
	t       *testing.T
	fleet   *Fleet
	git     *gitRunner
	forge   string // the bare repository standing for the forge
	work    string // a checkout of the forge, where commits are made
	home    string // the home's mirror of the repository
	host    string // the host's mirror, absent until a bundle arrives or a test makes it
	homeTmp string // where the home writes its bundle files
	base    string // the first commit of the repository
}

func newBundleFixture(t *testing.T) *bundleFixture {
	t.Helper()
	forge := newBareRepoFixture(t)
	work := filepath.Join(t.TempDir(), "work")
	gitText(t, "", "clone", forge, work)
	gitText(t, work, "config", "user.email", "test@example.com")
	gitText(t, work, "config", "user.name", "Test")
	base := gitText(t, work, "rev-parse", "HEAD")
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if err := ws.PutRepo(Repo{ID: "repo", URL: forge, Branch: "main", OwnerID: DefaultOwnerID}); err != nil {
		t.Fatal(err)
	}
	fleet := NewFleet(ws, "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(func() { fleet.Close() })
	home := fleet.mirrorDirForSource("repo")
	gitText(t, "", "clone", "--mirror", forge, home)
	return &bundleFixture{
		t:       t,
		fleet:   fleet,
		git:     fleet.git,
		forge:   forge,
		work:    work,
		home:    home,
		host:    filepath.Join(t.TempDir(), "hoststate", "repos", "mirror"),
		homeTmp: filepath.Join(t.TempDir(), "hometmp"),
		base:    base,
	}
}

// commit makes one commit on the forge's main branch and answers it. The home's
// mirror is not touched: a test syncs it at the point it wants it current.
func (f *bundleFixture) commit(name, msg string) string {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.work, name), []byte(msg+"\n"), 0o644); err != nil {
		f.t.Fatal(err)
	}
	gitText(f.t, f.work, "add", name)
	gitText(f.t, f.work, "commit", "-m", msg)
	gitText(f.t, f.work, "push", "origin", "main")
	return gitText(f.t, f.work, "rev-parse", "HEAD")
}

// syncHome refreshes the home's mirror from the forge, as EnsureMirror does.
func (f *bundleFixture) syncHome() {
	f.t.Helper()
	gitText(f.t, f.home, "fetch", "--prune")
}

// hostAt gives the host a mirror holding the repository's main branch at sha,
// which is what a host that already received an earlier bundle has.
func (f *bundleFixture) hostAt(sha string) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(f.host), 0o700); err != nil {
		f.t.Fatal(err)
	}
	gitText(f.t, "", "init", "--bare", "--initial-branch=main", f.host)
	gitText(f.t, f.host, "fetch", f.home, "refs/heads/main:refs/heads/main")
	gitText(f.t, f.host, "update-ref", "refs/heads/main", sha)
}

// hostHas reports whether the host's mirror holds a commit.
func (f *bundleFixture) hostHas(sha string) bool {
	f.t.Helper()
	_, err := gitTextErr(f.t, f.host, "cat-file", "-e", sha+"^{commit}")
	return err == nil
}

// tips reads the host's tips, the report the home asks for before it sends.
func (f *bundleFixture) tips() factoryMirrorTips {
	f.t.Helper()
	tips, err := factoryMirrorTipsAt(context.Background(), f.git, "repo", f.host)
	if err != nil {
		f.t.Fatalf("host tips: %v", err)
	}
	return tips
}

// offer is the home's offer for the wanted refs, given the host's tips.
func (f *bundleFixture) offer(wanted map[string]string, limit int64) (factoryBundleOffer, error) {
	return factoryOfferBundle(context.Background(), f.git, f.home, f.tips(), wanted, limit)
}

// send writes the bundle an offer names on the home's side.
func (f *bundleFixture) send(offer factoryBundleOffer) (factoryBundleResult, error) {
	return factoryWriteBundle(context.Background(), f.git, f.home, offer, f.homeTmp)
}

// receive hands a bundle to the host, which verifies and fetches it.
func (f *bundleFixture) receive(res factoryBundleResult, limit int64) error {
	return factoryReceiveBundle(context.Background(), f.git, f.host, res, limit)
}

// copyBundle saves a bundle's bytes to a file git can read and answers a result
// reading the same bytes again: a body is a stream and can be read once. The
// original stream is closed, as the home closes it after a transfer.
func (f *bundleFixture) copyBundle(res factoryBundleResult) (factoryBundleResult, string) {
	f.t.Helper()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := res.Body.Close(); err != nil {
		f.t.Fatal(err)
	}
	path := filepath.Join(f.t.TempDir(), "copy.bundle")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		f.t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = file.Close() })
	res.Body = file
	return res, path
}

// bundleRefs reads what a bundle carries and what it requires from git's own
// verify output, run in a repository that holds the prerequisites.
func bundleRefs(t *testing.T, dir, path string) (contains, requires []string) {
	t.Helper()
	out := gitText(t, dir, "bundle", "verify", path)
	section := ""
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		switch line {
		case "The bundle contains this ref:":
			section = "contains"
			continue
		case "The bundle requires this ref:":
			section = "requires"
			continue
		case "":
			section = ""
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 || !factoryCommitPattern.MatchString(fields[0]) {
			continue
		}
		switch section {
		case "contains":
			contains = append(contains, fields[0])
		case "requires":
			requires = append(requires, fields[0])
		}
	}
	return contains, requires
}

// TestHostMirrorGetsOnlyWhatItLacks is design H3 decision 1: a host that
// already holds some of the repository reports its tips, the home sends a
// bounded, checksummed bundle of what those tips do not reach, and the host
// verifies and fetches it into its mirror.
func TestHostMirrorGetsOnlyWhatItLacks(t *testing.T) {
	f := newBundleFixture(t)
	c2 := f.commit("two.txt", "two")
	f.syncHome()
	f.hostAt(c2)
	tips := f.tips()
	if tips.Refs["refs/heads/main"] != c2 {
		t.Fatalf("host tips = %v, want main at %s", tips.Refs, c2)
	}
	c3 := f.commit("three.txt", "three")
	f.syncHome()

	offer, err := f.offer(map[string]string{"refs/heads/main": c3}, factoryBundleLimitDefault)
	if err != nil {
		t.Fatalf("offer: %v", err)
	}
	if offer.Full {
		t.Fatalf("the second bundle was offered full: %+v", offer)
	}
	if len(offer.Prereqs) != 1 || offer.Prereqs[0] != c2 {
		t.Fatalf("offer prerequisites = %v, want the host's tip %s only", offer.Prereqs, c2)
	}
	if len(offer.Refs) != 1 || offer.Refs["refs/heads/main"] != c3 {
		t.Fatalf("offer refs = %v, want main at %s", offer.Refs, c3)
	}

	res, err := f.send(offer)
	if err != nil {
		t.Fatalf("write bundle: %v", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.Size <= 0 || res.SHA256 == "" {
		t.Fatalf("bundle size=%d checksum=%q, want both", res.Size, res.SHA256)
	}
	res, path := f.copyBundle(res)
	contains, requires := bundleRefs(t, f.host, path)
	if len(contains) != 1 || contains[0] != c3 {
		t.Fatalf("bundle carries %v, want only %s", contains, c3)
	}
	if len(requires) != 1 || requires[0] != c2 {
		t.Fatalf("bundle requires %v, want the host's tip %s only", requires, c2)
	}

	if err := f.receive(res, factoryBundleLimitDefault); err != nil {
		t.Fatalf("receive bundle: %v", err)
	}
	if !f.hostHas(c3) {
		t.Fatalf("the host's mirror still lacks %s", c3)
	}
	if got := gitText(t, f.host, "rev-parse", "refs/heads/main"); got != c3 {
		t.Fatalf("host main = %s, want %s", got, c3)
	}
	// A second offer of the same commit is empty: the host now holds it.
	again, err := f.offer(map[string]string{"refs/heads/main": c3}, factoryBundleLimitDefault)
	if err != nil {
		t.Fatalf("second offer: %v", err)
	}
	if !again.empty() {
		t.Fatalf("a host that holds the commit was offered %+v", again)
	}
	// The home left no bundle file behind.
	if entries, err := os.ReadDir(f.homeTmp); err != nil || len(entries) != 0 {
		t.Fatalf("bundle files left in %s: %v (%v)", f.homeTmp, entries, err)
	}
}

// TestFirstBundleIsFull is design H3 decision 1 for a host that has nothing: its
// mirror is created by the bundle, which carries the whole history and has no
// prerequisites.
func TestFirstBundleIsFull(t *testing.T) {
	f := newBundleFixture(t)
	c2 := f.commit("two.txt", "two")
	f.syncHome()

	tips := f.tips()
	if tips.Exists || len(tips.Refs) != 0 {
		t.Fatalf("a host with no mirror reported %+v", tips)
	}
	offer, err := f.offer(map[string]string{"refs/heads/main": c2}, factoryBundleLimitDefault)
	if err != nil {
		t.Fatalf("offer: %v", err)
	}
	if !offer.Full {
		t.Fatalf("the first bundle was not full: %+v", offer)
	}
	if len(offer.Prereqs) != 0 {
		t.Fatalf("a full bundle named prerequisites %v", offer.Prereqs)
	}
	if len(offer.Refs) != 1 || offer.Refs["refs/heads/main"] != c2 {
		t.Fatalf("offer refs = %v, want main at %s", offer.Refs, c2)
	}
	res, err := f.send(offer)
	if err != nil {
		t.Fatalf("write bundle: %v", err)
	}
	defer func() { _ = res.Body.Close() }()
	res, path := f.copyBundle(res)
	contains, requires := bundleRefs(t, f.home, path)
	if len(requires) != 0 {
		t.Fatalf("a full bundle required %v", requires)
	}
	if len(contains) != 1 || contains[0] != c2 {
		t.Fatalf("bundle carries %v, want %s", contains, c2)
	}

	if err := f.receive(res, factoryBundleLimitDefault); err != nil {
		t.Fatalf("receive the first bundle: %v", err)
	}
	if got := gitText(t, f.host, "rev-parse", "refs/heads/main"); got != c2 {
		t.Fatalf("host main = %s, want %s", got, c2)
	}
	// The whole history came with it, not just the tip.
	if !f.hostHas(f.base) {
		t.Fatalf("the host's mirror lacks the history %s", f.base)
	}
}

// TestOversizeBundleIsRefused is design H3 decision 1's bound: a bundle past
// the limit is stopped while it is written, the home leaves no file behind, and
// a host holds a bundle to its own limit whatever the home claimed.
func TestOversizeBundleIsRefused(t *testing.T) {
	f := newBundleFixture(t)
	c2 := f.commit("two.txt", "two")
	f.syncHome()
	f.hostAt(c2)
	c3 := f.commit("three.txt", "three")
	f.syncHome()

	offer, err := f.offer(map[string]string{"refs/heads/main": c3}, 64)
	if err != nil {
		t.Fatalf("offer: %v", err)
	}
	if _, err := f.send(offer); err == nil || !strings.Contains(err.Error(), "64 byte limit") {
		t.Fatalf("an oversize bundle was not refused: %v", err)
	}
	if entries, rerr := os.ReadDir(f.homeTmp); rerr != nil || len(entries) != 0 {
		t.Fatalf("bundle files left behind after a refusal: %v (%v)", entries, rerr)
	}
	if f.hostHas(c3) {
		t.Fatalf("the host received a refused bundle")
	}

	// The same bundle, made to the home's limit, is refused by a host whose own
	// limit is smaller: the host does not trust the size the sender claimed.
	offer, err = f.offer(map[string]string{"refs/heads/main": c3}, factoryBundleLimitDefault)
	if err != nil {
		t.Fatalf("offer at the default limit: %v", err)
	}
	res, err := f.send(offer)
	if err != nil {
		t.Fatalf("write bundle: %v", err)
	}
	defer func() { _ = res.Body.Close() }()
	if err := f.receive(res, 64); err == nil || !strings.Contains(err.Error(), "64 byte limit") {
		t.Fatalf("a host accepted a bundle past its own limit: %v", err)
	}
	if got := gitText(t, f.host, "rev-parse", "refs/heads/main"); got != c2 {
		t.Fatalf("a refused bundle moved the host's main to %s, want %s", got, c2)
	}
	if f.hostHas(c3) {
		t.Fatalf("a refused bundle fetched %s into the host's mirror", c3)
	}
}
