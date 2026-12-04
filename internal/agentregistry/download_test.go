package agentregistry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// testLimits are the bounds a download test runs under: small enough that a
// body over one is written in a moment, and a deadline short enough that a
// guard that failed shows up as a failed test rather than a hanging one.
func testLimits() Limits {
	return Limits{
		Archive:   8 << 20,
		Unpacked:  1 << 20,
		FreeAfter: 1 << 20,
		Files:     100,
		Download:  10 * time.Second,
	}
}

// plentySpace is a disk with room for anything, so a test never depends on how
// full the machine running it happens to be.
func plentySpace(string) (int64, bool) { return 1 << 50, true }

// tlsServer starts the TLS server a download test reads from.
func tlsServer(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	server := httptest.NewTLSServer(h)
	t.Cleanup(server.Close)
	return server
}

// allowOnly is the one address a test's download may reach beyond the public
// rules: the server the test started.
func allowOnly(t *testing.T, raw string) func(net.IP) bool {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}
	host, _, err := net.SplitHostPort(u.Host)
	if err != nil {
		t.Fatalf("the server's host: %v", err)
	}
	allowed := net.ParseIP(host)
	if allowed == nil {
		t.Fatalf("the server's host %q is not an address", host)
	}
	return func(ip net.IP) bool { return ip.Equal(allowed) }
}

// testInstaller is an installer whose client trusts the test server, whose only
// reachable address is that server, and whose disk is never full.
func testInstaller(t *testing.T, server *httptest.Server, limits Limits) (*Installer, string) {
	t.Helper()
	dir := t.TempDir()
	i := NewInstaller(dir, server.Client(), limits, time.Now)
	i.allowed = allowOnly(t, server.URL)
	i.free = plentySpace
	return i, dir
}

// request is the request a person confirmed for an archive of payload.
func request(archive, payload string) Request {
	sum := sha256.Sum256([]byte(payload))
	return Request{
		ID:      "goose",
		Version: "1.2.0",
		Archive: archive,
		SHA256:  hex.EncodeToString(sum[:]),
	}
}

// serving answers every request with payload.
func serving(payload string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, payload)
	}
}

// staged is the entries a directory holds, for the "leaves nothing" tests.
func staged(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func TestADownloadIsHashed(t *testing.T) {
	payload := strings.Repeat("goose, and its archive, ", 4000)
	server := tlsServer(t, serving(payload))
	i, _ := testInstaller(t, server, testLimits())
	stage := t.TempDir()
	req := request(server.URL+"/goose.tar.gz", payload)

	var mu sync.Mutex
	var reports []Progress
	got, err := i.download(context.Background(), req, stage, newProgress(i, req, func(p Progress) {
		mu.Lock()
		defer mu.Unlock()
		reports = append(reports, p)
	}))
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	if got.Size != int64(len(payload)) {
		t.Fatalf("size = %d, want %d", got.Size, len(payload))
	}
	body, err := os.ReadFile(got.Path)
	if err != nil {
		t.Fatalf("read the download: %v", err)
	}
	if string(body) != payload {
		t.Fatalf("the file is not the bytes that were served")
	}
	sum := sha256.Sum256(body)
	if hex.EncodeToString(sum[:]) != req.SHA256 {
		t.Fatalf("the file does not hash to the checksum that was confirmed")
	}
	if len(reports) == 0 {
		t.Fatal("the download reported nothing")
	}
	last := reports[len(reports)-1]
	if last.State != StateChecking {
		t.Fatalf("last state = %q, want %q", last.State, StateChecking)
	}
	if last.Received != int64(len(payload)) || last.Total != int64(len(payload)) {
		t.Fatalf("last report = %d of %d, want %d of %d", last.Received, last.Total, len(payload), len(payload))
	}
	if last.ID != req.ID || last.Version != req.Version {
		t.Fatalf("report names %q %q, want %q %q", last.ID, last.Version, req.ID, req.Version)
	}
}

func TestAWrongChecksumLeavesNothing(t *testing.T) {
	payload := "the bytes that arrived"
	server := tlsServer(t, serving(payload))
	i, _ := testInstaller(t, server, testLimits())
	stage := t.TempDir()

	// What was confirmed is a different file than the one the server has.
	req := request(server.URL+"/goose.tar.gz", "the bytes that were confirmed")
	_, err := i.download(context.Background(), req, stage, newProgress(i, req, nil))
	if !errors.Is(err, ErrChecksum) {
		t.Fatalf("download error = %v, want ErrChecksum", err)
	}
	arrived := sha256.Sum256([]byte(payload))
	for _, sum := range []string{req.SHA256, hex.EncodeToString(arrived[:])} {
		if strings.Contains(err.Error(), sum) {
			t.Fatalf("the refusal names a hash as the right one: %v", err)
		}
	}
	if names := staged(t, stage); len(names) != 0 {
		t.Fatalf("a wrong checksum left %v behind", names)
	}
}

func TestATruncatedDownloadFails(t *testing.T) {
	server := tlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "4096")
		_, _ = io.WriteString(w, "a short body")
	})
	i, _ := testInstaller(t, server, testLimits())
	stage := t.TempDir()
	req := request(server.URL+"/goose.tar.gz", "whatever the checksum was")

	if _, err := i.download(context.Background(), req, stage, newProgress(i, req, nil)); err == nil {
		t.Fatal("a truncated download was accepted")
	}
	if names := staged(t, stage); len(names) != 0 {
		t.Fatalf("a truncated download left %v behind", names)
	}
}

func TestAPrivateAddressIsNotDialed(t *testing.T) {
	var hits int32
	counted := func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		_, _ = io.WriteString(w, "arrived")
	}

	t.Run("by address", func(t *testing.T) {
		hits = 0
		server := tlsServer(t, counted)
		// No address is allowed here, so the server's own loopback address is
		// one the guard must refuse.
		i := NewInstaller(t.TempDir(), server.Client(), testLimits(), time.Now)
		i.free = plentySpace
		req := request(server.URL+"/goose.tar.gz", "arrived")

		_, err := i.download(context.Background(), req, t.TempDir(), newProgress(i, req, nil))
		if err == nil {
			t.Fatal("a download to a loopback address was made")
		}
		if !strings.Contains(err.Error(), "not a public address") {
			t.Fatalf("error = %v, want a refusal of the address", err)
		}
		if got := atomic.LoadInt32(&hits); got != 0 {
			t.Fatalf("the server was reached %d times", got)
		}
	})

	t.Run("by a name that resolves to one", func(t *testing.T) {
		hits = 0
		server := tlsServer(t, counted)
		u, err := url.Parse(server.URL)
		if err != nil {
			t.Fatalf("parse the server URL: %v", err)
		}
		i := NewInstaller(t.TempDir(), server.Client(), testLimits(), time.Now)
		i.free = plentySpace
		// The name is a public-looking one the resolver points at this machine.
		req := request("https://localhost:"+u.Port()+"/goose.tar.gz", "arrived")

		_, err = i.download(context.Background(), req, t.TempDir(), newProgress(i, req, nil))
		if err == nil {
			t.Fatal("a name resolving to a loopback address was dialed")
		}
		if !strings.Contains(err.Error(), "not a public address") {
			t.Fatalf("error = %v, want a refusal of the resolved address", err)
		}
		if got := atomic.LoadInt32(&hits); got != 0 {
			t.Fatalf("the server was reached %d times", got)
		}
	})

	t.Run("by a redirect to one", func(t *testing.T) {
		server := tlsServer(t, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://10.255.255.1/goose.tar.gz", http.StatusFound)
		})
		i, _ := testInstaller(t, server, testLimits())
		req := request(server.URL+"/goose.tar.gz", "arrived")

		_, err := i.download(context.Background(), req, t.TempDir(), newProgress(i, req, nil))
		if err == nil {
			t.Fatal("a redirect to a private address was followed")
		}
		if !strings.Contains(err.Error(), "10.255.255.1") || !strings.Contains(err.Error(), "not a public address") {
			t.Fatalf("error = %v, want a refusal of the redirect's address", err)
		}
	})
}

func TestEveryAddressOffThePublicInternetIsRefused(t *testing.T) {
	i := NewInstaller(t.TempDir(), nil, testLimits(), time.Now)
	for _, c := range []struct{ name, address string }{
		{"loopback", "127.0.0.1"},
		{"a private network", "10.1.2.3"},
		{"a link-local address", "169.254.1.1"},
		{"a multicast address", "239.1.2.3"},
		{"the unspecified address", "0.0.0.0"},
		{"the \"this network\" block", "0.1.2.3"},
		{"carrier-grade NAT", "100.64.0.1"},
		{"carrier-grade NAT, the far end", "100.127.255.254"},
		{"the limited broadcast address", "255.255.255.255"},
		{"the benchmark block", "198.18.0.1"},
		{"the benchmark block's upper half", "198.19.255.254"},
		{"IPv6 loopback", "::1"},
		{"the IPv6 discard-only prefix", "100::1"},
		{"the IPv6 benchmark block", "2001:2::1"},
	} {
		c := c
		t.Run(c.name, func(t *testing.T) {
			ip := net.ParseIP(c.address)
			if ip == nil {
				t.Fatalf("%q is not an address", c.address)
			}
			err := i.checkAddress(ip)
			if err == nil {
				t.Fatalf("%s was allowed", c.address)
			}
			if !strings.Contains(err.Error(), "not a public address") {
				t.Fatalf("error = %v, want a refusal of the address", err)
			}
		})
	}
	for _, address := range []string{"93.184.216.34", "1.1.1.1", "2606:4700:4700::1111", "2001:4860:4860::8888"} {
		ip := net.ParseIP(address)
		if ip == nil {
			t.Fatalf("%q is not an address", address)
		}
		if err := i.checkAddress(ip); err != nil {
			t.Errorf("%s is a public address, and was refused: %v", address, err)
		}
	}
}

func TestABadRequestDoesNoWork(t *testing.T) {
	for _, c := range []struct {
		name    string
		id      string
		version string
	}{
		{"an id that is not one", "Goose!", "1.2.0"},
		{"a version that is not one", "goose", "1.2 0"},
	} {
		c := c
		t.Run(c.name, func(t *testing.T) {
			server := tlsServer(t, serving("arrived"))
			i, dir := testInstaller(t, server, testLimits())
			// The dial guard's own hook is the tripwire: it is asked about an
			// address only when a connection is about to be made.
			var dials int32
			i.allowed = func(net.IP) bool {
				atomic.AddInt32(&dials, 1)
				return true
			}
			req := request(server.URL+"/goose.tar.gz", "arrived")
			req.ID, req.Version = c.id, c.version

			_, _, err := i.Install(context.Background(), req, Target{Cmd: "goose"}, nil)
			if err == nil {
				t.Fatal("a request Marshal does not keep was installed")
			}
			if !strings.Contains(err.Error(), "not an id and a version Marshal keeps") {
				t.Fatalf("error = %v, want the request refused", err)
			}
			if got := atomic.LoadInt32(&dials); got != 0 {
				t.Fatalf("the request was downloaded; the guard saw %d dials", got)
			}
			if names := staged(t, dir); len(names) != 0 {
				t.Fatalf("a refused request left %v behind", names)
			}
		})
	}
}

func TestARedirectToHTTPIsRefused(t *testing.T) {
	server := tlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://example.com/goose.tar.gz", http.StatusFound)
	})
	i, _ := testInstaller(t, server, testLimits())
	stage := t.TempDir()
	req := request(server.URL+"/goose.tar.gz", "the bytes")

	_, err := i.download(context.Background(), req, stage, newProgress(i, req, nil))
	if err == nil {
		t.Fatal("a redirect to http was followed")
	}
	if !strings.Contains(err.Error(), "https") {
		t.Fatalf("error = %v, want it to refuse a redirect that is not https", err)
	}
	if names := staged(t, stage); len(names) != 0 {
		t.Fatalf("a refused redirect left %v behind", names)
	}
}

func TestRedirectsAreBounded(t *testing.T) {
	var hits int32
	server := tlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		http.Redirect(w, r, "/again", http.StatusFound)
	})
	i, _ := testInstaller(t, server, testLimits())
	req := request(server.URL+"/goose.tar.gz", "the bytes")

	_, err := i.download(context.Background(), req, t.TempDir(), newProgress(i, req, nil))
	if err == nil {
		t.Fatal("an endless redirect was followed")
	}
	if !strings.Contains(err.Error(), "redirects") {
		t.Fatalf("error = %v, want it to name the redirect bound", err)
	}
	if got := atomic.LoadInt32(&hits); got > maxRedirects+1 {
		t.Fatalf("%d requests were made, want at most %d", got, maxRedirects+1)
	}
}

func TestALargeLengthIsRefusedEarly(t *testing.T) {
	var written int32
	server := tlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000000")
		n, _ := io.WriteString(w, "the start of a large file")
		atomic.AddInt32(&written, int32(n))
	})
	limits := testLimits()
	limits.Archive = 1 << 10
	i, _ := testInstaller(t, server, limits)
	stage := t.TempDir()
	req := request(server.URL+"/goose.tar.gz", "the start of a large file")

	_, err := i.download(context.Background(), req, stage, newProgress(i, req, nil))
	if err == nil {
		t.Fatal("a download larger than the archive bound was accepted")
	}
	if !strings.Contains(err.Error(), "over the") {
		t.Fatalf("error = %v, want it to refuse the announced length", err)
	}
	if names := staged(t, stage); len(names) != 0 {
		t.Fatalf("a refused length left %v behind", names)
	}
}

func TestALyingLengthIsStillBounded(t *testing.T) {
	server := tlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		// No Content-Length: the response is chunked, so the only bound left
		// is the one the reader keeps as the body arrives.
		flusher := w.(http.Flusher)
		chunk := make([]byte, 16<<10)
		for range 8 {
			if _, err := w.Write(chunk); err != nil {
				return
			}
			flusher.Flush()
		}
	})
	limits := testLimits()
	limits.Archive = 32 << 10
	i, _ := testInstaller(t, server, limits)
	stage := t.TempDir()
	req := request(server.URL+"/goose.tar.gz", "whatever it hashes to")

	_, err := i.download(context.Background(), req, stage, newProgress(i, req, nil))
	if err == nil {
		t.Fatal("a body without a length was not bounded")
	}
	if !strings.Contains(err.Error(), "over the") {
		t.Fatalf("error = %v, want it to refuse the size", err)
	}
	if names := staged(t, stage); len(names) != 0 {
		t.Fatalf("a bounded body left %v behind", names)
	}
}

func TestNoSpaceIsRefusedEarly(t *testing.T) {
	server := tlsServer(t, serving("the bytes"))
	i, _ := testInstaller(t, server, testLimits())
	i.free = func(string) (int64, bool) { return 1 << 20, true } // 1 MB free
	stage := t.TempDir()
	req := request(server.URL+"/goose.tar.gz", "the bytes")

	_, err := i.download(context.Background(), req, stage, newProgress(i, req, nil))
	if !errors.Is(err, ErrNoSpace) {
		t.Fatalf("download error = %v, want ErrNoSpace", err)
	}
	if !strings.Contains(err.Error(), "needs") || !strings.Contains(err.Error(), "has") {
		t.Fatalf("the refusal does not say how much is needed and how much there is: %v", err)
	}
	if names := staged(t, stage); len(names) != 0 {
		t.Fatalf("a refused download left %v behind", names)
	}
}

func TestCancellingLeavesNothing(t *testing.T) {
	started := make(chan struct{}, 4)
	server := tlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, strings.Repeat("x", 1024))
		w.(http.Flusher).Flush()
		started <- struct{}{}
		<-r.Context().Done()
	})
	i, dir := testInstaller(t, server, testLimits())
	req := request(server.URL+"/goose.tar.gz", "the bytes that never all arrived")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	var states []string
	done := make(chan error, 1)
	go func() {
		_, _, err := i.Install(ctx, req, Target{}, func(p Progress) {
			mu.Lock()
			defer mu.Unlock()
			states = append(states, p.State)
		})
		done <- err
	}()

	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the download never started")
	}
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("install error = %v, want a cancellation", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the install did not end when its context did")
	}

	if names := staged(t, filepath.Join(dir, stagingDirName)); len(names) != 0 {
		t.Fatalf("a cancelled install left %v staged", names)
	}
	if _, err := os.Stat(filepath.Join(dir, req.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a cancelled install left a version directory: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(states) == 0 || states[len(states)-1] != StateCancelled {
		t.Fatalf("reported states = %v, want the last one cancelled", states)
	}
}

func TestTwoInstallsDoNotRun(t *testing.T) {
	payload := "the whole archive"
	release := make(chan struct{})
	started := make(chan struct{}, 4)
	server := tlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_, _ = io.WriteString(w, payload)
	})
	i, _ := testInstaller(t, server, testLimits())
	req := request(server.URL+"/goose.tar.gz", payload)

	first := make(chan error, 1)
	go func() {
		_, _, err := i.Install(context.Background(), req, Target{}, nil)
		first <- err
	}()
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the first install never started")
	}

	begin := time.Now()
	_, _, err := i.Install(context.Background(), req, Target{}, nil)
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("second install error = %v, want ErrBusy", err)
	}
	if waited := time.Since(begin); waited > time.Second {
		t.Fatalf("the second install waited %s, want an answer at once", waited)
	}

	close(release)
	select {
	case err := <-first:
		// The download finished and the install stopped at the step this task
		// does not implement; what matters is that it did not fail on the lock.
		if errors.Is(err, ErrBusy) {
			t.Fatalf("the first install reported ErrBusy: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the first install never finished")
	}

	// The lock is free again: a later install is not refused.
	_, _, err = i.Install(context.Background(), req, Target{}, nil)
	if errors.Is(err, ErrBusy) {
		t.Fatalf("an install after the first one finished was refused: %v", err)
	}
}

func TestAnAbandonedStageIsCleared(t *testing.T) {
	payload := "the bytes of this install"
	dir := t.TempDir()

	var mu sync.Mutex
	var seen []string
	server := tlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = staged(t, filepath.Join(dir, stagingDirName))
		mu.Unlock()
		_, _ = io.WriteString(w, payload)
	})
	i := NewInstaller(dir, server.Client(), testLimits(), time.Now)
	i.allowed = allowOnly(t, server.URL)
	i.free = plentySpace

	// What an install that was killed leaves behind.
	abandoned := filepath.Join(dir, stagingDirName, "install-abandoned")
	if err := os.MkdirAll(filepath.Join(abandoned, "tree"), 0o700); err != nil {
		t.Fatalf("plant an abandoned stage: %v", err)
	}
	if err := os.WriteFile(filepath.Join(abandoned, archiveName), []byte("half a download"), 0o600); err != nil {
		t.Fatalf("plant an abandoned download: %v", err)
	}

	req := request(server.URL+"/goose.tar.gz", payload)
	if _, _, err := i.Install(context.Background(), req, Target{}, nil); err == nil {
		t.Fatal("the install went past the step this task does not implement")
	}

	mu.Lock()
	during := append([]string(nil), seen...)
	mu.Unlock()
	if len(during) != 1 || strings.Contains(during[0], "abandoned") {
		t.Fatalf("the staging directory held %v during the download, want this install's own stage alone", during)
	}
	if names := staged(t, filepath.Join(dir, stagingDirName)); len(names) != 0 {
		t.Fatalf("the staging directory holds %v afterwards, want nothing", names)
	}
}
