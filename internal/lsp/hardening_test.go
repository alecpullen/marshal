package lsp

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// awaitNotes waits until the scripted server has recorded at least want
// notifications for method and returns them. The server parses the client's
// stream on its own goroutine, so a notification the client has written is not
// necessarily recorded the instant the call that sent it returns: reading
// notes() straight after that call races the server's read loop.
func awaitNotes(t *testing.T, s *scripted, method string, want int) int {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if got := len(s.notes(method)); got >= want {
			return got
		}
		if time.Now().After(deadline) {
			return len(s.notes(method))
		}
		time.Sleep(time.Millisecond)
	}
}

func TestSymbolQueryRejectsOutOfRootPathAndHover(t *testing.T) {
	q, s, root := newQueryHarness(t, map[string]string{"a.go": "package a\nfunc Parse() {}\n"})

	// A path escaping the root must never be read or sent to the server.
	outside := filepath.Join(filepath.Dir(root), "outside.go")
	if err := os.WriteFile(outside, []byte("package a\nfunc Leak() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(outside) })

	for _, op := range []string{"definition", "hover"} {
		res, err := q.Query(context.Background(), SymbolRequest{Op: op, Name: "Leak", Path: "../outside.go", Line: 2})
		if err != nil {
			t.Fatalf("%s: %v", op, err)
		}
		if res.Summary != "outside workspace" {
			t.Fatalf("%s resolved an out-of-root path: %+v", op, res)
		}
		if got := string(s.lastRequest("textDocument/" + op)); got != "" {
			t.Fatalf("%s sent an out-of-root path to the server: %s", op, got)
		}
	}

	// An absolute path outside the root is refused the same way.
	if res, _ := q.Query(context.Background(), SymbolRequest{Op: "definition", Name: "Leak", Path: outside, Line: 2}); res.Summary != "outside workspace" {
		t.Fatalf("absolute out-of-root path was not refused: %+v", res)
	}

	// A symlink inside the root pointing outside is refused too.
	link := filepath.Join(root, "escape.go")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if res, _ := q.Query(context.Background(), SymbolRequest{Op: "definition", Name: "Leak", Path: "escape.go", Line: 2}); res.Summary != "outside workspace" {
		t.Fatalf("symlink escape was not refused: %+v", res)
	}

	// A path inside the root still resolves (its containment is not refused).
	res, err := q.Query(context.Background(), SymbolRequest{Op: "definition", Name: "Parse", Path: "a.go", Line: 2})
	if err != nil {
		t.Fatal(err)
	}
	if res.Summary == "outside workspace" {
		t.Fatalf("in-root path was refused: %+v", res)
	}
}

func TestHoverRejectsOutOfRootResolvedPath(t *testing.T) {
	q, _, root := newQueryHarness(t, map[string]string{"a.go": "package a\n"})
	r := &symbolResolution{root: root, servers: []languageServer{{lang: "go"}}}
	out := q.hover(context.Background(), SymbolRequest{Name: "X"}, r, resolvedSymbol{path: "../outside.go", line0: 0, col: 0})
	if out.Summary != "outside workspace" {
		t.Fatalf("hover on an out-of-root path = %+v, want a refusal", out)
	}
}

func TestWorkspaceDidWriteSerializesVersions(t *testing.T) {
	w, s, root := newTestWorkspace(t)
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	const writers = 8
	var wg sync.WaitGroup
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := w.DidWrite("a.go"); err != nil {
				t.Errorf("DidWrite: %v", err)
			}
		}()
	}
	wg.Wait()

	opens := s.notes("textDocument/didOpen")
	if n := awaitNotes(t, s, "textDocument/didChange", writers-1); n != len(s.notes("textDocument/didChange")) {
		t.Fatalf("didChange count changed while reading: %d", n)
	}
	changes := s.notes("textDocument/didChange")
	if len(opens) != 1 {
		t.Fatalf("got %d didOpen notifications, want exactly 1", len(opens))
	}
	if len(changes) != writers-1 {
		t.Fatalf("got %d didChange notifications, want %d", len(changes), writers-1)
	}

	// Versions must be strictly increasing and contiguous: 1 for the open,
	// then 2..N for the changes, in the order they were sent.
	type versioned struct {
		uri     string
		version int
	}
	parse := func(raw []byte) versioned {
		var p struct {
			TextDocument struct {
				URI     string `json:"uri"`
				Version int    `json:"version"`
			} `json:"textDocument"`
		}
		if err := jsonUnmarshal(raw, &p); err != nil {
			t.Fatalf("parse notification %s: %v", raw, err)
		}
		return versioned{uri: p.TextDocument.URI, version: p.TextDocument.Version}
	}
	seen := map[int]bool{}
	var versions []int
	for _, raw := range opens {
		v := parse([]byte(raw))
		if v.version != 1 {
			t.Fatalf("didOpen version = %d, want 1", v.version)
		}
		versions = append(versions, v.version)
		seen[v.version] = true
	}
	for _, raw := range changes {
		v := parse([]byte(raw))
		if seen[v.version] {
			t.Fatalf("duplicate version %d: two writers bumped to the same number", v.version)
		}
		seen[v.version] = true
		versions = append(versions, v.version)
	}
	for i, v := range versions {
		if v != i+1 {
			t.Fatalf("versions = %v, want 1..%d in order", versions, writers)
		}
	}
}

func TestDocumentSymbolsDoesNotCloseWorkspaceOpenDoc(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "a.go")
	if err := os.WriteFile(path, []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, s := newScripted(t)
	s.handle("textDocument/documentSymbol", `[{"name":"Foo","kind":12,"range":{"start":{"line":3,"character":0},"end":{"line":5,"character":1}}}]`)

	m := NewManager(root, map[string]ServerSpec{"go": {}}, nil)
	h := NewHandle(m, nil, nil)
	m.setState("go", c, true, "")
	ws := m.Workspace()
	if err := ws.DidWrite(path); err != nil {
		t.Fatalf("DidWrite: %v", err)
	}
	// The workspace's own didOpen (version 1) is the baseline; wait for the
	// server to record it so the count below is about DocumentSymbols alone.
	if got := awaitNotes(t, s, "textDocument/didOpen", 1); got != 1 {
		t.Fatalf("workspace didOpen not recorded: %d", got)
	}

	syms, ok := NewSymbolAdapter(h).DocumentSymbols(context.Background(), "go", path, []byte("package a\n"))
	if !ok || len(syms) != 1 {
		t.Fatalf("DocumentSymbols = %v %v", syms, ok)
	}
	if closes := s.notes("textDocument/didClose"); len(closes) != 0 {
		t.Fatalf("DocumentSymbols closed a document the workspace holds open: %d didClose", len(closes))
	}
	// The workspace already announced this document: a second didOpen is both a
	// protocol violation and a version reset. Anything sent before the
	// documentSymbol round trip is recorded by the time it returns, so this
	// check does not race the server.
	if opens := len(s.notes("textDocument/didOpen")); opens != 1 {
		t.Fatalf("DocumentSymbols re-opened a document the workspace holds open: %d didOpen, want the workspace's single one", opens)
	}
}

func TestDocumentSymbolsClosesDocTheWorkspaceDoesNotHold(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "a.go")
	if err := os.WriteFile(path, []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, s := newScripted(t)
	s.handle("textDocument/documentSymbol", `[{"name":"Foo","kind":12,"range":{"start":{"line":3,"character":0},"end":{"line":5,"character":1}}}]`)
	m := NewManager(root, map[string]ServerSpec{"go": {}}, nil)
	m.setState("go", c, true, "")

	if _, ok := NewSymbolAdapter(NewHandle(m, nil, nil)).DocumentSymbols(context.Background(), "go", path, []byte("package a\n")); !ok {
		t.Fatal("DocumentSymbols did not return symbols")
	}
	if closes := awaitNotes(t, s, "textDocument/didClose", 1); closes != 1 {
		t.Fatalf("got %d didClose notifications, want 1", closes)
	}
}
