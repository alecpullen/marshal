package agentregistry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	// stagingDirName is the one directory an install downloads and unpacks in,
	// beside the installed versions rather than inside one.
	stagingDirName = ".staging"

	// archiveName is the file a download is written to, inside its stage.
	archiveName = "archive"

	// maxRedirects is how many redirects one download follows: the two a
	// release on a code host needs and a few for a mirror, and no more.
	maxRedirects = 5

	// spaceCheckEvery is how much a body that did not say how large it is may
	// grow between free-space checks.
	spaceCheckEvery = 16 << 20

	// readBuffer is how much of a body one read copies.
	readBuffer = 128 << 10

	// progressEvery bounds how often a download reports: at most four times a
	// second, whatever the speed of the connection.
	progressEvery = 250 * time.Millisecond

	// dialTimeout bounds one connection to one address.
	dialTimeout = 30 * time.Second

	// unpackHeadroom is how many times what an archive may unpack to the free
	// space must also hold. The plan's number: while a version is unpacked the
	// archive it came from, the tree being made beside it, and a version being
	// replaced are all on the disk at once.
	unpackHeadroom = 3
)

// downloaded is an archive on the disk: the bytes of the one thing a person
// confirmed, read from the address they were shown and checked against the
// checksum they were shown.
type downloaded struct {
	Path string
	Size int64
}

// download reads req.Archive into stage and hashes it as it arrives.
//
// The file is only answered when both bounds hold and the checksum matches; a
// wrong one deletes the file, so no caller — however careless — can unpack a
// download that is not the one that was confirmed.
func (i *Installer) download(ctx context.Context, req Request, stage string, p *progress) (downloaded, error) {
	if _, ok := archiveURL(req.Archive); !ok {
		return downloaded{}, fmt.Errorf("agent registry: install: %q is not an https address Marshal downloads from", req.Archive)
	}
	if !sha256Pattern.MatchString(req.SHA256) {
		return downloaded{}, fmt.Errorf("agent registry: install: %s carries no checksum to check the download against", req.ID)
	}
	if err := cancelled(ctx); err != nil {
		return downloaded{}, err
	}

	// parent is the caller's context: a download's own deadline is a failure,
	// while the caller ending it is a cancellation.
	parent := ctx
	ctx, cancel := context.WithTimeout(parent, i.limits.Download)
	defer cancel()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, req.Archive, nil)
	if err != nil {
		return downloaded{}, fmt.Errorf("agent registry: download: %w", err)
	}
	request.Header.Set("User-Agent", "marshal")
	client := i.client()
	// The client's transport is built for this download alone; its idle
	// connections go with it instead of outliving the install.
	defer client.CloseIdleConnections()
	resp, err := client.Do(request)
	if err != nil {
		return downloaded{}, downloadError(parent, fmt.Errorf("agent registry: download: %w", err))
	}
	defer resp.Body.Close()
	if code := resp.StatusCode; code != http.StatusOK {
		return downloaded{}, fmt.Errorf("agent registry: download: %s", resp.Status)
	}

	total := resp.ContentLength
	if total > i.limits.Archive {
		return downloaded{}, fmt.Errorf("agent registry: the download is %s, over the %s an install may fetch",
			humanBytes(total), humanBytes(i.limits.Archive))
	}
	// A response that says how large it is can be checked against the disk
	// before a byte of it is read; one that does not is checked against the
	// largest it may be, and again as it arrives.
	expected := total
	if expected < 0 {
		expected = i.limits.Archive
	}
	if err := i.checkSpace(stage, expected); err != nil {
		return downloaded{}, err
	}

	name := filepath.Join(stage, archiveName)
	file, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return downloaded{}, fmt.Errorf("agent registry: write the download: %w", err)
	}
	// Nothing that fails below leaves the bytes of a half-checked download
	// where a later step could pick them up.
	complete := false
	defer func() {
		_ = file.Close()
		if !complete {
			_ = os.Remove(name)
		}
	}()

	p.total = total
	if p.total < 0 {
		p.total = 0
	}
	sum := sha256.New()
	var written, checked int64
	buf := make([]byte, readBuffer)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			written += int64(n)
			if written > i.limits.Archive {
				return downloaded{}, fmt.Errorf("agent registry: the download passed %s, over the %s an install may fetch",
					humanBytes(written), humanBytes(i.limits.Archive))
			}
			if _, werr := file.Write(buf[:n]); werr != nil {
				return downloaded{}, downloadError(parent, fmt.Errorf("agent registry: write the download: %w", werr))
			}
			_, _ = sum.Write(buf[:n]) // a hash never fails
			p.tick(written)
			if total < 0 && written-checked >= spaceCheckEvery {
				checked = written
				if serr := i.checkSpace(stage, i.limits.Archive); serr != nil {
					return downloaded{}, serr
				}
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return downloaded{}, downloadError(parent, fmt.Errorf("agent registry: download: %w", rerr))
		}
	}
	if err := cancelled(parent); err != nil {
		return downloaded{}, err
	}
	// A body shorter than its Content-Length is a different file than the one
	// that was promised, whatever its hash says.
	if total >= 0 && written != total {
		return downloaded{}, fmt.Errorf("agent registry: the download stopped after %s of the %s it promised",
			humanBytes(written), humanBytes(total))
	}
	if err := file.Close(); err != nil {
		return downloaded{}, fmt.Errorf("agent registry: write the download: %w", err)
	}

	p.received, p.total = written, written
	p.send(StateChecking, "")
	if got := hex.EncodeToString(sum.Sum(nil)); !strings.EqualFold(got, req.SHA256) {
		// Neither hash is right or wrong in this sentence: one of them is the
		// one that was confirmed, and the reader can check it where they read
		// it, which is the only place it means anything.
		return downloaded{}, fmt.Errorf("%w: %s %s is not the file that was downloaded", ErrChecksum, req.ID, req.Version)
	}
	complete = true
	return downloaded{Path: name, Size: written}, nil
}

// checkSpace refuses a download the filesystem cannot hold, before its bytes
// are written.
func (i *Installer) checkSpace(path string, archive int64) error {
	free, ok := i.free(path)
	if !ok {
		// This platform cannot say; the archive's bounds still hold, and a
		// write that fills the disk fails on its own.
		return nil
	}
	need := i.spaceNeeded(archive)
	if free >= need {
		return nil
	}
	return fmt.Errorf("%w: this install needs %s and the disk has %s", ErrNoSpace, humanBytes(need), humanBytes(free))
}

// spaceNeeded is what an install of an archive of this size must leave room
// for: the archive itself, unpackHeadroom times the most it may unpack to, and
// FreeAfter left over.
func (i *Installer) spaceNeeded(archive int64) int64 {
	return archive + unpackHeadroom*i.limits.Unpacked + i.limits.FreeAfter
}

// cancelled answers the error an install reports when the caller stopped it: it
// is named a cancellation, so the state a person sees says cancelled rather
// than failed.
func cancelled(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("agent registry: install cancelled: %w", err)
	}
	return nil
}

// downloadError is the error a failed download reports: an end of the caller's
// context is a cancellation, and the transport's own error is anything else.
func downloadError(parent context.Context, err error) error {
	if cerr := cancelled(parent); cerr != nil {
		return cerr
	}
	return err
}

// client is the HTTP client a download runs on: the caller's client with no
// cookie jar, the redirect rules of step 4, and a transport that checks every
// address it connects to.
func (i *Installer) client() *http.Client {
	clone := *i.http
	clone.Jar = nil
	clone.CheckRedirect = i.checkRedirect
	clone.Transport = i.transport()
	if clone.Timeout == 0 {
		clone.Timeout = i.limits.Download
	}
	return &clone
}

// transport is what a download's requests go through. It is two copies of the
// caller's transport — cloned, so its TLS settings (a test's roots above all)
// are kept: one dials directly and inspects every address it is about to
// connect to, and one goes through the machine's proxy, where the address
// dialed is the proxy's and the target's name is resolved and checked first.
func (i *Installer) transport() http.RoundTripper {
	direct := i.cloneTransport()
	direct.Proxy = nil
	direct.DialContext = (&net.Dialer{Timeout: dialTimeout, Control: i.control}).DialContext

	proxied := i.cloneTransport()
	proxied.Proxy = i.proxy
	return &guardedTransport{installer: i, direct: direct, proxied: proxied}
}

// cloneTransport is the caller's transport as one install uses it: its TLS
// configuration, and no transparent decompression — the bytes Marshal hashes
// are the file's bytes, not a server's re-encoding of them.
func (i *Installer) cloneTransport() *http.Transport {
	switch t := i.http.Transport.(type) {
	case *http.Transport:
		clone := t.Clone()
		clone.DisableCompression = true
		return clone
	case nil:
		clone := http.DefaultTransport.(*http.Transport).Clone()
		clone.DisableCompression = true
		return clone
	}
	return &http.Transport{
		DialContext:        (&net.Dialer{Timeout: dialTimeout}).DialContext,
		DisableCompression: true,
	}
}

// proxy is where a request goes when the machine's proxy settings answer for
// it. A transport the caller gave with a proxy of its own keeps it.
func (i *Installer) proxy(req *http.Request) (*url.URL, error) {
	if t, ok := i.http.Transport.(*http.Transport); ok && t.Proxy != nil {
		return t.Proxy(req)
	}
	return http.ProxyFromEnvironment(req)
}

// guardedTransport sends a request down the path that can check it: directly,
// where the dial guard sees the resolved address, or through the proxy, where
// the target's name is resolved here first.
type guardedTransport struct {
	installer *Installer
	direct    *http.Transport
	proxied   *http.Transport
}

// RoundTrip implements http.RoundTripper.
func (t *guardedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	proxy, err := t.proxied.Proxy(req)
	if err != nil {
		return nil, err
	}
	if proxy == nil {
		return t.direct.RoundTrip(req)
	}
	if err := t.installer.checkTarget(req.Context(), req.URL.Hostname()); err != nil {
		return nil, err
	}
	return t.proxied.RoundTrip(req)
}

// control is the dial guard. It is handed the address the connection is about
// to be made to — after the name was resolved, which is the address that
// matters, because a name proves nothing about where it points — and refuses
// the connection before it is made.
func (i *Installer) control(network, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err == nil {
		if ip := net.ParseIP(host); ip != nil {
			return i.checkAddress(ip)
		}
	}
	return refused(address, "it is not an address Marshal can read")
}

// checkTarget refuses a request whose name resolves to an address Marshal will
// not connect to. It is the proxy's half of the guard: the connection goes to
// the proxy, so the address the target is served from is never dialed here, and
// the name is resolved and checked instead.
func (i *Installer) checkTarget(ctx context.Context, host string) error {
	if ip := net.ParseIP(host); ip != nil {
		return i.checkAddress(ip)
	}
	addrs, err := i.lookup(ctx, host)
	if err != nil {
		return fmt.Errorf("agent registry: download: %s: %w", host, err)
	}
	if len(addrs) == 0 {
		return fmt.Errorf("agent registry: download: %s has no address", host)
	}
	for _, ip := range addrs {
		if err := i.checkAddress(ip); err != nil {
			return err
		}
	}
	return nil
}

// notPublic are the blocks a download may not reach that net's own predicates
// do not name: the "this network" block, carrier-grade NAT, the benchmarking
// block, and the limited broadcast address, with the IPv6 counterparts that
// exist. An address in one of them is not one a publisher serves a release
// from, and dialing it reaches something the machine shares with its neighbors.
var notPublic = parseBlocks(
	"0.0.0.0/8",          // "this network" (RFC 1122)
	"100.64.0.0/10",      // carrier-grade NAT (RFC 6598)
	"198.18.0.0/15",      // benchmarking (RFC 2544)
	"255.255.255.255/32", // limited broadcast
	"100::/64",           // the discard-only prefix (RFC 6666)
	"2001:2::/48",        // benchmarking, IPv6 (RFC 5180)
)

// parseBlocks reads a list of CIDRs written here: each one is a constant, so a
// bad one is a mistake in this file rather than something a caller can cause.
func parseBlocks(cidrs ...string) []*net.IPNet {
	blocks := make([]*net.IPNet, 0, len(cidrs))
	for _, cidr := range cidrs {
		_, block, err := net.ParseCIDR(cidr)
		if err != nil {
			panic("agent registry: parse " + cidr + ": " + err.Error())
		}
		blocks = append(blocks, block)
	}
	return blocks
}

// checkAddress refuses an address that is not one on the public internet:
// loopback, private, link-local, multicast and unspecified addresses are the
// machine itself or the networks beside it, and a download has no business
// there. So are carrier-grade NAT, the benchmark, "this network" and broadcast
// blocks, which net does not name but which reach the same kind of network.
func (i *Installer) checkAddress(ip net.IP) error {
	if i.allowed != nil && i.allowed(ip) {
		return nil
	}
	switch {
	case ip.IsUnspecified(), ip.IsLoopback(), ip.IsPrivate():
	case ip.IsLinkLocalUnicast(), ip.IsLinkLocalMulticast(), ip.IsMulticast(), ip.IsInterfaceLocalMulticast():
	case inNotPublic(ip):
	default:
		return nil
	}
	return refused(ip.String(), "it is not a public address")
}

// inNotPublic reports whether an address is in one of the blocks checkAddress
// refuses beyond the ones net has a predicate for.
func inNotPublic(ip net.IP) bool {
	for _, block := range notPublic {
		if block.Contains(ip) {
			return true
		}
	}
	return false
}

// refused is what a person reads when a download is stopped before it is made.
func refused(address, why string) error {
	return fmt.Errorf("agent registry: download: refusing to connect to %s: %s", address, why)
}

// lookupIPs resolves a name to the addresses a connection could be made to.
func lookupIPs(ctx context.Context, host string) ([]net.IP, error) {
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	out := make([]net.IP, 0, len(addrs))
	for _, addr := range addrs {
		out = append(out, addr.IP)
	}
	return out, nil
}

// checkRedirect holds a download to the rules: at most maxRedirects hops, each
// to https with no user information in it, and no header carried from one host
// to another.
func (i *Installer) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > maxRedirects {
		return fmt.Errorf("agent registry: download: more than %d redirects", maxRedirects)
	}
	if req.URL.User != nil {
		return errors.New("agent registry: download: refused a redirect that carries a user name or password")
	}
	if req.URL.Scheme != "https" {
		return fmt.Errorf("agent registry: download: refused a redirect to %s: a download is https or it is not made", req.URL.Redacted())
	}
	if req.URL.Host == "" {
		return errors.New("agent registry: download: refused a redirect to no address")
	}
	if last := via[len(via)-1]; !strings.EqualFold(last.URL.Host, req.URL.Host) {
		// Nothing typed for one host may be read by another.
		req.Header = make(http.Header)
	}
	return nil
}
