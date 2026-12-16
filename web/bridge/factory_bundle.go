package bridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// The bundles that feed a worker host's mirror and bring a worker's result
// back (multi-host factory design H3). A host never holds a forge credential:
// the home's own mirror is the only place repository objects come from, and
// every bundle is bounded, checksummed and verified at the receiving end
// before it changes anything.
//
// A bundle is streamed, never buffered: Marshal's own repository is about
// 330 MB, so a first full bundle is hundreds of megabytes, and a transfer that
// held one in memory would fail on the small host the factory is meant to offload.

// factoryBundleLimitDefault is the largest bundle a host accepts from the home
// in one transfer: 2 GiB. A host that needs a different bound sets bundleLimit
// in its host settings.
const factoryBundleLimitDefault = int64(2) << 30

// factoryBundleLimitFor answers the limit a host's settings set, or the
// default when the host never wrote one (multi-host factory design H3).
func factoryBundleLimitFor(settings FactoryHostSettings) int64 {
	if settings.BundleLimit > 0 {
		return settings.BundleLimit
	}
	return factoryBundleLimitDefault
}

// factoryBundleLimit answers the largest bundle this host accepts, from its
// stored settings.
func (c *FactoryController) factoryBundleLimit() int64 {
	settings := factoryDefaultHostSettings
	if c != nil && c.store != nil {
		if stored, _, err := c.store.HostSettings(); err == nil {
			settings = stored
		}
	}
	return factoryBundleLimitFor(settings)
}

// factoryBundleLimit answers this daemon's own bundle limit as a host: the
// home is a host too and holds the bundles it receives to the same rule.
func (f *Fleet) factoryBundleLimit() int64 {
	if f != nil && f.factory != nil {
		return f.factory.factoryBundleLimit()
	}
	return factoryBundleLimitDefault
}

// factoryMirrorTips is what a host reports of its mirror of one repository:
// whether it has one, and the commit each ref it holds points at. The home
// sends only the commits these tips do not already cover, and a host with no
// mirror — or an empty one — gets a full bundle (design H3, decision 1).
type factoryMirrorTips struct {
	RepoID string            `json:"repoId"`
	Exists bool              `json:"exists"`
	Refs   map[string]string `json:"refs,omitempty"`
}

// factoryMirrorTipsAt reads the tips a mirror holds. Only refs that point at
// commits are reported: a tag object or any other ref is not a commit a host
// can hand a checkout, and the home's own bundle only ever carries commits.
func factoryMirrorTipsAt(ctx context.Context, g *gitRunner, repoID, mirror string) (factoryMirrorTips, error) {
	tips := factoryMirrorTips{RepoID: repoID, Refs: map[string]string{}}
	if _, err := os.Stat(filepath.Join(mirror, "HEAD")); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return tips, nil
		}
		return tips, fmt.Errorf("factory: stat mirror: %w", err)
	}
	out, err := g.runCtx(ctx, mirror, Credential{}, "for-each-ref", "--format=%(objectname)%09%(objecttype)%09%(refname)")
	if err != nil {
		return tips, fmt.Errorf("factory: read mirror tips: %w", err)
	}
	tips.Exists = true
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) != 3 || fields[1] != "commit" {
			continue
		}
		tips.Refs[fields[2]] = fields[0]
	}
	return tips, nil
}

// factoryBundleOffer is what the home offers to send a host for one operation:
// the ref each wanted commit must end up on in the host's mirror, the host's
// own tips the bundle excludes as prerequisites, whether the host is getting a
// full bundle, and the size limit the transfer is held to. An offer with no
// Refs has nothing to send: the host already holds every commit the operation
// needs (design H3, decision 1).
type factoryBundleOffer struct {
	RepoID string `json:"repoId,omitempty"`
	// Refs maps the ref a commit must end up on in the receiving mirror to the
	// commit itself.
	Refs map[string]string `json:"refs,omitempty"`
	// Prereqs are the tips the bundle excludes: the host already holds them,
	// and git refuses the bundle at the host if it does not.
	Prereqs []string `json:"prereqs,omitempty"`
	// Full is set when the bundle has no prerequisites at all — the first
	// bundle a host receives for the repository.
	Full  bool  `json:"full,omitempty"`
	Limit int64 `json:"limit,omitempty"`
}

// empty reports whether the offer has nothing to send.
func (o factoryBundleOffer) empty() bool { return len(o.Refs) == 0 }

// factoryOfferBundle computes what the home must send so a host's mirror holds
// every wanted commit (design H3, decision 1). A wanted commit the host's tips
// already reach needs nothing; if none is missing, the offer is empty. A tip
// the home's own mirror does not hold is not used as a prerequisite — git
// refuses to exclude a commit it does not have — so a host whose mirror came
// from somewhere the home does not know still gets the commits it lacks.
func factoryOfferBundle(ctx context.Context, g *gitRunner, mirror string, tips factoryMirrorTips, wanted map[string]string, limit int64) (factoryBundleOffer, error) {
	offer := factoryBundleOffer{RepoID: tips.RepoID, Limit: limit}
	if offer.Limit <= 0 {
		offer.Limit = factoryBundleLimitDefault
	}
	prereqs := make([]string, 0, len(tips.Refs))
	seen := map[string]bool{}
	for _, sha := range tips.Refs {
		if !factoryCommitPattern.MatchString(sha) || seen[sha] {
			continue
		}
		if _, err := g.runCtx(ctx, mirror, Credential{}, "cat-file", "-e", sha+"^{commit}"); err != nil {
			continue
		}
		seen[sha] = true
		prereqs = append(prereqs, sha)
	}
	sort.Strings(prereqs)

	missing := map[string]string{}
	for ref, sha := range wanted {
		if sha == "" {
			continue
		}
		if err := factoryBundleRefName(ref); err != nil {
			return offer, err
		}
		if !factoryCommitPattern.MatchString(sha) {
			return offer, fmt.Errorf("factory: bundle wants %q for %s, not a full commit", sha, ref)
		}
		if _, err := g.runCtx(ctx, mirror, Credential{}, "cat-file", "-e", sha+"^{commit}"); err != nil {
			return offer, fmt.Errorf("factory: %s is not in the home's mirror", sha)
		}
		// Which commits does the host's tips not already reach? rev-list with
		// the tips excluded is git's own answer to exactly that question, so a
		// commit the host has through any ref costs nothing the second time.
		if len(prereqs) > 0 {
			args := append([]string{"rev-list", "-n", "1", sha, "--not"}, prereqs...)
			out, err := g.runCtx(ctx, mirror, Credential{}, args...)
			if err != nil {
				return offer, fmt.Errorf("factory: compute what %s lacks: %w", tips.RepoID, err)
			}
			if strings.TrimSpace(string(out)) == "" {
				continue
			}
		}
		missing[ref] = sha
	}
	if len(missing) == 0 {
		return offer, nil
	}
	offer.Refs = missing
	if len(prereqs) == 0 {
		offer.Full = true
	} else {
		offer.Prereqs = prereqs
	}
	return offer, nil
}

// factoryBundleResult is one bundle made for a host: the offer it answers, the
// length and checksum of its bytes, and the stream the receiving side reads it
// from. The bytes are a file on the sender's side and are never held in
// memory; the sender closes Body when the transfer is done, which also removes
// the file.
type factoryBundleResult struct {
	Offer  factoryBundleOffer `json:"offer"`
	Size   int64              `json:"size"`
	SHA256 string             `json:"sha256"`
	Body   io.ReadCloser      `json:"-"`
}

// factoryBundleRefPattern is a ref name a bundle may be fetched into: under
// refs/, and nothing git would read as a revision expression or a path.
var factoryBundleRefPattern = regexp.MustCompile(`^refs/[A-Za-z0-9][A-Za-z0-9._/-]*$`)

// factoryBundleRefName refuses a ref a receiving mirror would not take. The
// name comes with the offer, so it is checked before anything is fetched.
func factoryBundleRefName(ref string) error {
	if !factoryBundleRefPattern.MatchString(ref) || strings.Contains(ref, "..") ||
		strings.Contains(ref, "//") || strings.HasSuffix(ref, "/") || strings.HasSuffix(ref, ".lock") {
		return fmt.Errorf("factory: %q is not a ref a bundle can be fetched into", ref)
	}
	return nil
}

// factoryBundleTempPrefix names the temporary file a bundle is written to on
// either side, so one found after a crash is recognisable as a bundle.
const factoryBundleTempPrefix = "marshal-factory-bundle-"

// factoryWriteBundle makes the bundle an offer names in source (the home's
// mirror, or a host's checkout for a result) and streams it into a temporary
// file in dir, hashing and counting the bytes as they arrive. The stream is
// bounded by the offer's limit: a bundle that grows past it is stopped
// mid-write, the partial file removed, and the offer refused (design H3,
// decision 1). The result's Body removes the file when it is closed.
func factoryWriteBundle(ctx context.Context, g *gitRunner, source string, offer factoryBundleOffer, dir string) (factoryBundleResult, error) {
	res := factoryBundleResult{Offer: offer}
	if offer.empty() {
		return res, fmt.Errorf("factory: a bundle offer with no refs has nothing to send")
	}
	limit := offer.Limit
	if limit <= 0 {
		limit = factoryBundleLimitDefault
		res.Offer.Limit = limit
	}
	shas := make([]string, 0, len(offer.Refs))
	names := make([]string, 0, len(offer.Refs))
	seen := map[string]bool{}
	for ref, sha := range offer.Refs {
		if err := factoryBundleRefName(ref); err != nil {
			return res, err
		}
		if !factoryCommitPattern.MatchString(sha) {
			return res, fmt.Errorf("factory: bundle ref %s names %q, not a full commit", ref, sha)
		}
		if seen[sha] {
			continue
		}
		seen[sha] = true
		shas = append(shas, sha)
	}
	sort.Strings(shas)
	// git's bundle names a head only by a ref it can resolve, so each commit
	// gets a temporary ref in the source. The names live only for the length of
	// this call and never reach the receiving side.
	for _, sha := range shas {
		name := factoryBundleHeadRef(sha)
		if _, err := g.runCtx(ctx, source, Credential{}, "update-ref", name, sha); err != nil {
			return res, fmt.Errorf("factory: name %s for bundling: %w", sha, err)
		}
		names = append(names, name)
	}
	defer func() {
		clean := context.WithoutCancel(ctx)
		for _, name := range names {
			_, _ = g.runCtx(clean, source, Credential{}, "update-ref", "-d", name)
		}
	}()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return res, fmt.Errorf("factory: create bundle directory: %w", err)
	}
	file, err := os.CreateTemp(dir, factoryBundleTempPrefix+"*.bundle")
	if err != nil {
		return res, fmt.Errorf("factory: create bundle file: %w", err)
	}
	fail := func(e error) (factoryBundleResult, error) {
		_ = file.Close()
		_ = os.Remove(file.Name())
		return res, e
	}
	writer := &factoryBundleWriter{w: file, limit: limit, sum: sha256.New()}
	args := append([]string{"bundle", "create", "-"}, names...)
	for _, pre := range offer.Prereqs {
		if !factoryCommitPattern.MatchString(pre) {
			return fail(fmt.Errorf("factory: bundle prerequisite %q is not a full commit", pre))
		}
		args = append(args, "^"+pre)
	}
	if err := g.runCtxStream(ctx, source, Credential{}, writer, args...); err != nil {
		return fail(err)
	}
	if writer.err != nil {
		return fail(writer.err)
	}
	if writer.n == 0 {
		return fail(fmt.Errorf("factory: git made an empty bundle"))
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return fail(fmt.Errorf("factory: rewind bundle file: %w", err))
	}
	res.Size = writer.n
	res.SHA256 = hex.EncodeToString(writer.sum.Sum(nil))
	res.Body = &factoryBundleStream{File: file}
	return res, nil
}

// factoryBundleHeadRef is the ref a bundle names one commit under. The commit
// is in the name, so a receiving side can fetch the head it wants without
// having to guess a branch, and two bundles of one commit name it the same.
func factoryBundleHeadRef(sha string) string { return "refs/marshal/bundle/" + sha }

// factoryBundleStream is a bundle written to a file on the sender's side. Its
// Close removes the file, so one transfer costs one temporary file and leaves
// nothing behind whether it was read or not.
type factoryBundleStream struct {
	*os.File
}

func (s *factoryBundleStream) Close() error {
	name := s.Name()
	err := s.File.Close()
	_ = os.Remove(name)
	return err
}

// factoryBundleWriter counts and hashes the bundle a create streams to it and
// refuses bytes past the limit. A bundle larger than a host accepts is stopped
// while it is written rather than after it is on a disk.
type factoryBundleWriter struct {
	w     io.Writer
	limit int64
	n     int64
	sum   hash.Hash
	err   error
}

func (w *factoryBundleWriter) Write(p []byte) (int, error) {
	if w.n+int64(len(p)) > w.limit {
		w.err = fmt.Errorf("factory: bundle exceeds the %d byte limit", w.limit)
		return 0, w.err
	}
	n, err := w.w.Write(p)
	if err != nil {
		return n, err
	}
	w.n += int64(n)
	_, _ = w.sum.Write(p[:n])
	return n, nil
}

// factoryReceiveBundle is the receiving half of the transfer: it streams a
// bundle into a temporary file, holds it to the host's own limit and to the
// size and checksum it claims, verifies it, and only then fetches its refs
// into the mirror (design H3, decision 1).
//
// Nothing is changed when any check fails: the temporary file is removed, and
// a host that had no mirror is left without one. A host that does have a
// mirror keeps exactly the refs it had.
func factoryReceiveBundle(ctx context.Context, g *gitRunner, mirror string, res factoryBundleResult, limit int64) error {
	if res.Body == nil {
		return fmt.Errorf("factory: bundle has no bytes")
	}
	if limit <= 0 {
		limit = factoryBundleLimitDefault
	}
	if res.Size > limit {
		return fmt.Errorf("factory: bundle of %d bytes exceeds the %d byte limit", res.Size, limit)
	}
	if res.Offer.empty() {
		return fmt.Errorf("factory: bundle offer names no ref")
	}
	if res.SHA256 == "" {
		return fmt.Errorf("factory: bundle carries no checksum")
	}
	for ref, sha := range res.Offer.Refs {
		if err := factoryBundleRefName(ref); err != nil {
			return err
		}
		if !factoryCommitPattern.MatchString(sha) {
			return fmt.Errorf("factory: bundle ref %s names %q, not a full commit", ref, sha)
		}
	}
	if err := os.MkdirAll(filepath.Dir(mirror), 0o700); err != nil {
		return fmt.Errorf("factory: create mirror directory: %w", err)
	}
	file, err := os.CreateTemp(filepath.Dir(mirror), factoryBundleTempPrefix+"*.bundle")
	if err != nil {
		return fmt.Errorf("factory: create bundle file: %w", err)
	}
	name := file.Name()
	defer os.Remove(name)
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(file, sum), io.LimitReader(res.Body, limit+1))
	if cerr := file.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("factory: receive bundle: %w", err)
	}
	if n > limit {
		return fmt.Errorf("factory: bundle exceeds the %d byte limit", limit)
	}
	if n != res.Size {
		return fmt.Errorf("factory: bundle is %d bytes, not the %d it claimed", n, res.Size)
	}
	if got := hex.EncodeToString(sum.Sum(nil)); !strings.EqualFold(got, res.SHA256) {
		return fmt.Errorf("factory: bundle checksum %s does not match the %s it claimed", got, res.SHA256)
	}
	return factoryVerifyAndFetchBundle(ctx, g, mirror, name, res.Offer)
}

// factoryVerifyAndFetchBundle is the receiving side's git work, once the bytes
// are on disk: verify the bundle against the mirror's prerequisites, check
// every head it carries is one the offer named, fetch those heads, and confirm
// each landed where the offer said.
//
// The mirror is created empty if the host has none: a full bundle carries no
// prerequisites, so it verifies and fetches into a bare repository with
// nothing in it. An empty mirror is not left behind when the bundle is refused.
func factoryVerifyAndFetchBundle(ctx context.Context, g *gitRunner, mirror, file string, offer factoryBundleOffer) error {
	created := false
	if _, err := os.Stat(filepath.Join(mirror, "HEAD")); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("factory: stat mirror: %w", err)
		}
		if err := os.MkdirAll(mirror, 0o700); err != nil {
			return fmt.Errorf("factory: create mirror: %w", err)
		}
		if _, err := g.runCtx(ctx, "", Credential{}, "init", "--bare", "--quiet", mirror); err != nil {
			_ = os.RemoveAll(mirror)
			return fmt.Errorf("factory: create mirror: %w", err)
		}
		created = true
	}
	refuse := func(e error) error {
		if created {
			_ = os.RemoveAll(mirror)
		}
		return e
	}
	// verify checks that every prerequisite the bundle needs is a commit this
	// mirror already holds, and that the bundle is not corrupt.
	out, _, err := g.runCtxLimited(ctx, mirror, Credential{}, 4096, "bundle", "verify", file)
	if err != nil {
		if detail := strings.TrimSpace(string(out)); detail != "" {
			return refuse(fmt.Errorf("factory: bundle verification failed: %s", detail))
		}
		return refuse(fmt.Errorf("factory: bundle verification failed: %w", err))
	}
	heads, err := factoryBundleHeads(ctx, g, mirror, file)
	if err != nil {
		return refuse(err)
	}
	// Every head the bundle carries must be one the offer named, and every ref
	// the offer names must be in the bundle: a bundle carrying a commit nobody
	// asked for is not the transfer the home offered.
	bySHA := map[string]string{}
	for _, h := range heads {
		bySHA[h.sha] = h.ref
	}
	if len(heads) != len(offer.Refs) && len(bySHA) != len(distinctSHAs(offer.Refs)) {
		return refuse(fmt.Errorf("factory: bundle carries %d heads, the offer named %d", len(heads), len(distinctSHAs(offer.Refs))))
	}
	for ref, sha := range offer.Refs {
		if _, ok := bySHA[sha]; !ok {
			return refuse(fmt.Errorf("factory: bundle does not carry %s (%s)", sha, ref))
		}
	}
	for _, h := range heads {
		if !factoryOfferNamesSHA(offer, h.sha) {
			return refuse(fmt.Errorf("factory: bundle carries %s, which the offer did not name", h.sha))
		}
	}
	for ref, sha := range offer.Refs {
		spec := "+" + factoryBundleHeadRef(sha) + ":" + ref
		if _, err := g.runCtx(ctx, mirror, Credential{}, "fetch", "--quiet", "--no-tags", file, spec); err != nil {
			return refuse(fmt.Errorf("factory: fetch %s from bundle: %w", ref, err))
		}
		got, err := g.runCtx(ctx, mirror, Credential{}, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
		if err != nil || strings.TrimSpace(string(got)) != sha {
			return refuse(fmt.Errorf("factory: bundle did not put %s on %s", sha, ref))
		}
	}
	return nil
}

// factoryBundleHead is one head a bundle carries: the ref and the commit.
type factoryBundleHead struct {
	sha string
	ref string
}

// factoryBundleHeads lists the heads a bundle carries, read from the mirror it
// is being received into.
func factoryBundleHeads(ctx context.Context, g *gitRunner, mirror, file string) ([]factoryBundleHead, error) {
	out, err := g.runCtx(ctx, mirror, Credential{}, "bundle", "list-heads", file)
	if err != nil {
		return nil, fmt.Errorf("factory: list bundle heads: %w", err)
	}
	var heads []factoryBundleHead
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		if !factoryCommitPattern.MatchString(fields[0]) {
			return nil, fmt.Errorf("factory: bundle head %q is not a full commit", fields[0])
		}
		heads = append(heads, factoryBundleHead{sha: fields[0], ref: fields[1]})
	}
	return heads, nil
}

// distinctSHAs is the set of commits an offer names, one ref or many.
func distinctSHAs(refs map[string]string) map[string]bool {
	set := make(map[string]bool, len(refs))
	for _, sha := range refs {
		set[sha] = true
	}
	return set
}

// factoryOfferNamesSHA reports whether an offer names this commit at all.
func factoryOfferNamesSHA(offer factoryBundleOffer, sha string) bool {
	for _, named := range offer.Refs {
		if named == sha {
			return true
		}
	}
	return false
}
