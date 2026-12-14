package trust

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// ErrReviewChanged reports that a project's configuration changed between the
// revision an operator reviewed and the moment the decision was applied. It
// carries no message detail on purpose: the caller shows the Status it got
// back, which names the new revision and the files that moved.
var ErrReviewChanged = errors.New("trust: the project's configuration changed since it was reviewed")

// File is one file a trust decision covers: the project config, or one repo
// workspace template under .marshal/workspaces.
type File struct {
	// Path is the file as the operator sees it: relative to the project root
	// when it lies under it.
	Path string
	// Kind is "config" for .marshal/config.toml, "workspace" for a
	// .marshal/workspaces/*.toml template, and "plugin" for a repo-scoped
	// plugin file (.marshal/plugins-lock.json or one under .marshal/plugins/).
	Kind string
	// SHA256 is the file's digest, empty when the file is absent.
	SHA256 string
}

// Status is a project's effective trust as the engine decides it, together
// with the revision an operator would be reviewing and the files it covers.
//
// It is the read-only answer the trust prompt, the TUI and a Studio owner
// action all work from: Trusted is the effective decision (a stored record
// whose hash still matches), and Fingerprint is the revision that decision
// was, or would be, bound to. A caller that records a decision must pass this
// Fingerprint back, so the record binds the exact content the operator saw.
type Status struct {
	// Root is the canonical project root the store keys on.
	Root string
	// DataDir is the data directory the store was opened in: the configured
	// one, never an assumed ~/.local/share/marshal.
	DataDir string
	// HasConfig reports whether trust gates anything for this project: a
	// project config or at least one workspace template.
	HasConfig bool
	// Decision is Evaluate's answer: permanent trust, or don't trust.
	Decision Decision
	// Trusted is the effective answer: a permanent record exists and the
	// project's content still hashes to the revision it recorded.
	Trusted bool
	// NeedsPrompt is true when a project config exists but trust is absent or
	// the content changed since it was recorded.
	NeedsPrompt bool
	// Fingerprint is the current revision of everything trust covers. It is
	// empty when the project has no trust-gated content.
	Fingerprint string
	// Reviewed is the revision the stored record granted, empty when no
	// record exists.
	Reviewed string
	// Files are the files Fingerprint covers, in the order ConfigHashFor
	// hashes them.
	Files []File
}

// DataDir returns the directory the store's file lives in. It is the data
// directory the caller configured, so a status read reports the store it
// actually consulted rather than a path this package assumed.
func (s *Store) DataDir() string { return filepath.Dir(s.path) }

// acceptMu serializes Accept's check-then-record, so two decisions cannot
// interleave between the read that validates the reviewed revision and the
// write that records it.
var acceptMu sync.Mutex

// StatusFor reports a project's effective trust without prompting, together
// with the revision an operator would review and the files it covers.
//
// It uses the canonical root as the store's key, the store's own data
// directory, and the same ConfigHashFor and Evaluate the runtime and the
// headless resolver use, so what it reports is what those paths will do. A
// failure to read a file is returned: "no config" and "could not read the
// config" are different answers, and only the first is trustable.
func StatusFor(store *Store, workingDir string) (Status, error) {
	root := Canonicalize(workingDir)
	st := Status{Root: root, DataDir: store.DataDir()}

	files, err := filesFor(workingDir)
	if err != nil {
		return Status{}, err
	}
	st.Files = files
	st.HasConfig = HasProjectConfig(workingDir)

	fingerprint, err := ConfigHashFor(workingDir)
	if err != nil {
		return Status{}, err
	}
	st.Fingerprint = fingerprint

	decision, needsPrompt, err := Evaluate(store, workingDir)
	if err != nil {
		return Status{}, err
	}
	st.Decision, st.NeedsPrompt = decision, needsPrompt
	st.Trusted = decision == DecisionTrustPermanent && !needsPrompt

	reviewed, err := store.StoredConfigHash(root)
	if err != nil {
		return Status{}, err
	}
	st.Reviewed = reviewed
	return st, nil
}

// Accept records a permanent trust for workingDir, bound to reviewed: the
// revision the operator was shown. It refuses with ErrReviewChanged (and the
// new Status) when the project's content no longer hashes to reviewed, so a
// decision can only be recorded against exactly what was reviewed.
//
// The revision is rechecked twice: once before anything is written, and once
// after the record is persisted. The second check is what catches a project
// that changed while the decision was being recorded — the record is then
// rewritten to the revision actually accepted, or, when the content moved
// again, reported as changed so the caller opens the new review instead of
// claiming a trust that does not hold.
func Accept(store *Store, workingDir, reviewed string) (Status, error) {
	if reviewed == "" {
		return Status{}, fmt.Errorf("trust: a permanent trust needs the revision that was reviewed")
	}

	acceptMu.Lock()
	defer acceptMu.Unlock()

	current, err := StatusFor(store, workingDir)
	if err != nil {
		return Status{}, err
	}
	if !current.HasConfig {
		return current, fmt.Errorf("trust: %s has no project config or workspace template to trust", current.Root)
	}
	if current.Fingerprint != reviewed {
		return current, ErrReviewChanged
	}

	if err := store.SetTrust(current.Root, true, reviewed); err != nil {
		return current, fmt.Errorf("trust: record the trust: %w", err)
	}

	// Recheck after persistence: the record must name what is on disk now. A
	// project that changed between the check above and the write leaves a
	// record for content nobody reviewed, so the decision is refused and the
	// caller reviews the new revision.
	after, err := StatusFor(store, workingDir)
	if err != nil {
		return after, err
	}
	if after.Fingerprint != reviewed || !after.Trusted {
		return after, ErrReviewChanged
	}
	return after, nil
}

// filesFor lists the files a trust decision covers, with each file's own
// digest. The order is ConfigHashFor's: the project config first, then the
// workspace templates by name, then the repo-scoped plugin files. A file that
// is absent is listed with no digest rather than omitted, so the operator sees
// what trust would start covering.
func filesFor(workingDir string) ([]File, error) {
	config := filepath.Join(workingDir, ".marshal", "config.toml")
	workspaces, err := workspaceFiles(workingDir)
	if err != nil {
		return nil, err
	}
	plugFiles, err := pluginFiles(workingDir)
	if err != nil {
		return nil, err
	}

	files := make([]File, 0, len(workspaces)+len(plugFiles)+1)
	// The project config is listed even when absent: with no template either,
	// trust covers nothing, and an empty list says that more plainly than a
	// missing entry would.
	if cfg, err := fileDigest(workingDir, config, "config"); err != nil {
		return nil, err
	} else if cfg.Path != "" {
		files = append(files, cfg)
	}
	for _, path := range workspaces {
		f, err := fileDigest(workingDir, path, "workspace")
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	for _, path := range plugFiles {
		f, err := fileDigest(workingDir, path, "plugin")
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	return files, nil
}

// fileDigest returns one file's entry: its path relative to root when it lies
// under it, and its SHA-256 digest. Path is empty when the file does not
// exist, which the caller skips.
func fileDigest(root, path, kind string) (File, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return File{}, nil
		}
		return File{}, fmt.Errorf("read %s for trust status: %w", filepath.Base(path), err)
	}
	display := path
	if rel, relErr := filepath.Rel(root, path); relErr == nil && !startsWithDotDot(rel) {
		display = rel
	}
	sum := sha256.Sum256(data)
	return File{Path: display, Kind: kind, SHA256: hex.EncodeToString(sum[:])}, nil
}

// startsWithDotDot reports whether rel climbs out of root.
func startsWithDotDot(rel string) bool {
	return rel == ".." || (len(rel) > 2 && rel[0] == '.' && rel[1] == '.' && os.IsPathSeparator(rel[2]))
}
