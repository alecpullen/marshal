package config

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// marshalIgnoreEntry is the line written into .gitignore.
const marshalIgnoreEntry = ".marshal/"

// gitIgnoreProbeTimeout bounds the check-ignore probe so a hung git can never
// stall the session start that calls it.
const gitIgnoreProbeTimeout = 2 * time.Second

// gitAlreadyIgnores reports whether git itself says .marshal/config.toml is
// ignored in workingDir. It answers false for every other outcome — not
// ignored, a repository git refuses to read, or no git binary at all — so the
// caller falls back to its own line scan.
//
// --no-index makes git answer from its exclusion patterns (including
// .git/info/exclude and a parent directory's .gitignore) rather than from the
// index, and the probe asks about config.toml because the nested
// .marshal/.gitignore a session writes does not cover it: a session's own file
// can never answer for the repository.
func gitAlreadyIgnores(workingDir string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), gitIgnoreProbeTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "git", "check-ignore", "-q", "--no-index", ".marshal/config.toml")
	cmd.Dir = workingDir
	cmd.Stdin = nil
	return cmd.Run() == nil
}

// EnsureMarshalIgnored appends .marshal/ to the repository's .gitignore
// when it is not already covered AND no project config exists yet.
//
// Once .marshal/config.toml exists it is a shared, often-committed file by
// design: it travels with the clone so a project's commands, diagnostics,
// and sandbox policy reproduce on other machines, and the trust system
// gates it by content hash. Machine-local state (database, logs, spill
// files, pipeline scratch) is kept out of git by the nested
// .marshal/.gitignore written by EnsureMarshalDirIgnored.
//
// Not a git repository is not an error: there is nothing to ignore.
func EnsureMarshalIgnored(workingDir string) error {
	if _, err := os.Stat(filepath.Join(workingDir, ".git")); err != nil {
		return nil
	}
	if _, err := os.Stat(filepath.Join(workingDir, ".marshal", "config.toml")); err == nil {
		return nil
	}
	// The repository may already ignore Marshal's config by some pattern of its
	// own (.marshal/*, an .git/info/exclude entry, a parent directory's file).
	// Marshal edits a tracked .gitignore only when git says it must.
	if gitAlreadyIgnores(workingDir) {
		return nil
	}

	path := filepath.Join(workingDir, ".gitignore")
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read .gitignore: %w", err)
	}

	for _, line := range strings.Split(string(data), "\n") {
		switch strings.TrimSpace(line) {
		case ".marshal", ".marshal/", "/.marshal", "/.marshal/":
			return nil
		}
	}

	out := string(data)
	if out != "" && !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	out += marshalIgnoreEntry + "\n"

	// Preserve the original file's permissions across the atomic rename so a
	// pre-existing .gitignore with non-default mode (e.g. 0600) is not reset
	// to 0644. New files default to 0644.
	mode := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), ".gitignore.tmp-*")
	if err != nil {
		return fmt.Errorf("create temp .gitignore: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after successful rename
	if _, err := tmp.WriteString(out); err != nil {
		tmp.Close()
		return fmt.Errorf("write temp .gitignore: %w", err)
	}
	// Flush to disk before the rename so a crash cannot leave a zero-length
	// or partially-written .gitignore in place of the original.
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("sync temp .gitignore: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp .gitignore: %w", err)
	}
	if err := os.Chmod(tmpName, mode); err != nil {
		return fmt.Errorf("chmod temp .gitignore: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("rename .gitignore: %w", err)
	}
	return nil
}
