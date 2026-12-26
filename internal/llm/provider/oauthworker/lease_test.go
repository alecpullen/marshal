package oauthworker

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"marshal/internal/credentials"
	"marshal/internal/oauth"
)

// missingDataDir returns a data dir path that does not exist yet, so each
// test also exercises the dir creation a first run needs.
func missingDataDir(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "data")
}

func TestTheLeaseExcludesASecondHolderUntilReleased(t *testing.T) {
	dir := missingDataDir(t)
	release, held, err := TryLease(dir)
	if err != nil || !held || release == nil {
		t.Fatalf("first TryLease = held %v, release %v, err %v; want held", held, release != nil, err)
	}

	// flock belongs to the open file description, so a second open in this
	// process stands in for a second process.
	again, held, err := TryLease(dir)
	if err != nil || held || again != nil {
		t.Fatalf("second TryLease while held = held %v, release %v, err %v; want not held, no error", held, again != nil, err)
	}

	release()
	release() // a second release is a no-op

	after, held, err := TryLease(dir)
	if err != nil || !held || after == nil {
		t.Fatalf("TryLease after release = held %v, release %v, err %v; want held", held, after != nil, err)
	}
	after()
}

func TestTheLeaseFileIsPrivate(t *testing.T) {
	dir := missingDataDir(t)
	release, held, err := TryLease(dir)
	if err != nil || !held {
		t.Fatalf("TryLease = held %v, err %v; want held", held, err)
	}
	defer release()

	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat data dir: %v", err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o700 {
		t.Errorf("data dir mode = %#o; want 0700", perm)
	}

	fileInfo, err := os.Stat(filepath.Join(dir, LeaseFile))
	if err != nil {
		t.Fatalf("stat lease file: %v", err)
	}
	if perm := fileInfo.Mode().Perm(); perm != 0o600 {
		t.Errorf("lease file mode = %#o; want 0600", perm)
	}
}

func TestTheLeaseReportsAnUnopenableFile(t *testing.T) {
	// A regular file where the data dir belongs: the lease file cannot be
	// created inside it. That is an error, not "someone else holds it".
	dir := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(dir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	release, held, err := TryLease(dir)
	if err == nil || held || release != nil {
		t.Fatalf("TryLease(regular file) = held %v, release %v, err %v; want an error", held, release != nil, err)
	}
}

// TestAHolderExitingLetsAnotherTakeOver is W9: a holder that dies without
// cleaning up must not strand the lease.
func TestAHolderExitingLetsAnotherTakeOver(t *testing.T) {
	dir := missingDataDir(t)

	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), leaseHolderEnv+"="+dir)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start lease holder: %v", err)
	}
	defer func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	firstLine := make(chan string, 1)
	go func() {
		line, err := bufio.NewReader(stdout).ReadString('\n')
		if err != nil {
			firstLine <- ""
			return
		}
		firstLine <- line
	}()
	select {
	case line := <-firstLine:
		if line != "held\n" {
			t.Fatalf("holder said %q; want %q", line, "held\n")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("timed out waiting for the lease holder to report it holds the lease")
	}

	if release, held, err := TryLease(dir); err != nil || held || release != nil {
		t.Fatalf("TryLease while another process holds it = held %v, release %v, err %v; want not held, no error", held, release != nil, err)
	}

	// Kill it so no deferred release runs; only the kernel dropping the
	// process's descriptors can free the lease.
	if err := cmd.Process.Kill(); err != nil {
		t.Fatalf("kill lease holder: %v", err)
	}
	_ = cmd.Wait()

	deadline := time.Now().Add(5 * time.Second)
	for {
		release, held, err := TryLease(dir)
		if err != nil {
			t.Fatalf("TryLease after holder died: %v", err)
		}
		if held {
			release()
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("lease was still held 5s after the holder was killed")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestHoldRenewalWaitsForTheHolder(t *testing.T) {
	dir := missingDataDir(t)
	release1, err := HoldRenewal(context.Background(), dir, "marshal:provider:codex")
	if err != nil || release1 == nil {
		t.Fatalf("first HoldRenewal = release %v, err %v; want held", release1 != nil, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	got := make(chan func(), 1)
	failed := make(chan error, 1)
	go func() {
		release, err := HoldRenewal(ctx, dir, "marshal:provider:codex")
		if err != nil {
			failed <- err
			return
		}
		got <- release
	}()

	select {
	case <-got:
		t.Fatal("HoldRenewal returned while the lock was held")
	case err := <-failed:
		t.Fatalf("HoldRenewal while held: %v", err)
	case <-time.After(150 * time.Millisecond):
	}

	release1()
	release1() // a second release is a no-op
	select {
	case release := <-got:
		release()
		release() // a second release is a no-op
	case err := <-failed:
		t.Fatalf("HoldRenewal after release: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("HoldRenewal did not acquire the lock after the holder released it")
	}
}

func TestHoldRenewalEndsWithItsContext(t *testing.T) {
	dir := missingDataDir(t)
	release, err := HoldRenewal(context.Background(), dir, "marshal:provider:codex")
	if err != nil {
		t.Fatalf("HoldRenewal: %v", err)
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = HoldRenewal(ctx, dir, "marshal:provider:codex")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("HoldRenewal = %v, want context deadline exceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("HoldRenewal took %v after its context ended", elapsed)
	}
}

func TestHoldRenewalIsPerSignIn(t *testing.T) {
	dir := missingDataDir(t)
	release, err := HoldRenewal(context.Background(), dir, "marshal:provider:one")
	if err != nil {
		t.Fatalf("HoldRenewal(one): %v", err)
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	other, err := HoldRenewal(ctx, dir, "marshal:provider:two")
	if err != nil {
		t.Fatalf("HoldRenewal(two) while one is held = %v, want it not to block", err)
	}
	other()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range entries {
		if filepath.Ext(e.Name()) != ".lock" {
			continue
		}
		found = true
		info, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Errorf("renewal lock %s mode = %#o; want 0600", e.Name(), perm)
		}
		if len(e.Name()) < len("oauth-renew-") || e.Name()[:len("oauth-renew-")] != "oauth-renew-" {
			t.Errorf("renewal lock name = %q, want the oauth-renew- prefix", e.Name())
		}
	}
	if !found {
		t.Fatal("no renewal lock file was written")
	}
}

// Two processes sharing one store and one renewal lock renew a sign-in once.
// The server refuses a refresh token spent twice, as ChatGPT does.
func TestTwoEnginesRenewOnce(t *testing.T) {
	var mu sync.Mutex
	used := map[string]bool{}
	tokenCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/token" {
			http.NotFound(w, r)
			return
		}
		_ = r.ParseForm()
		refresh := r.PostForm.Get("refresh_token")
		mu.Lock()
		defer mu.Unlock()
		tokenCalls++
		if used[refresh] || refresh != "refresh-R1" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
			return
		}
		used[refresh] = true
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "access-A2",
			"refresh_token": "refresh-R2",
			"expires_in":    3600,
			"token_type":    "Bearer",
		})
	}))
	defer srv.Close()

	store := credentials.NewMemStore()
	key := "marshal:provider:codex"
	raw, err := json.Marshal(oauth.StoredTokens{
		AccessToken:  "access-old",
		RefreshToken: "refresh-R1",
		ClientID:     "client",
		ExpiresAt:    time.Now().Add(-time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Set(key, raw); err != nil {
		t.Fatal(err)
	}
	dir := missingDataDir(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	newEngine := func() *oauth.Engine {
		return &oauth.Engine{
			ServerURL:  srv.URL,
			ClientName: "marshal",
			Store:      store,
			StorageKey: key,
			HTTPClient: srv.Client(),
			Logger:     logger,
			Flow: oauth.FlowConfig{
				Issuer:       srv.URL,
				AuthorizeURL: srv.URL + "/authorize",
				TokenURL:     srv.URL + "/token",
				ClientID:     "client",
			},
			Renewing: func(ctx context.Context) (func(), error) {
				return HoldRenewal(ctx, dir, key)
			},
		}
	}

	type result struct {
		token string
		err   error
	}
	ch := make(chan result, 2)
	for _, e := range []*oauth.Engine{newEngine(), newEngine()} {
		go func(e *oauth.Engine) {
			token, err := e.TokenSource(context.Background())
			ch <- result{token, err}
		}(e)
	}
	for i := 0; i < 2; i++ {
		r := <-ch
		if r.err != nil || r.token != "access-A2" {
			t.Fatalf("TokenSource = %q, %v; want access-A2", r.token, r.err)
		}
	}
	mu.Lock()
	calls := tokenCalls
	mu.Unlock()
	if calls != 1 {
		t.Fatalf("token endpoint called %d times, want 1", calls)
	}
}
