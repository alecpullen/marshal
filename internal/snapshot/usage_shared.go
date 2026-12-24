package snapshot

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// This file shares the measured size of each workspace store between
// processes. The in-memory cache in usage_cache.go serves one process; every
// new process started with an empty map and walked the whole store, which on a
// machine holding many workspaces is seconds on the pre-write capture path. The
// file beside the snapshots root carries the same measurements, under the same
// fingerprint and the same TTL.
//
// The file only saves work: any fault reading it gives an empty map and the
// caller measures again, and any fault writing it is logged at debug level and
// never returned.

// sharedUsageFileName is the file, in the data directory beside the snapshots
// root, that shares measured workspace store sizes between processes. It is
// outside the root so that it is neither counted nor reported as unknown.
const sharedUsageFileName = "snapshot-usage.json"

// sharedUsageVersion is the file's format. A file with another version is
// ignored and replaced.
const sharedUsageVersion = 1

// sharedIdentity is what the file keeps of one os.FileInfo. A path that did not
// exist has Present false.
type sharedIdentity struct {
	Present bool        `json:"present"`
	Size    int64       `json:"size"`
	ModTime int64       `json:"modTime"` // Unix nanoseconds
	Mode    os.FileMode `json:"mode"`
}

// sharedUsageEntry is one workspace store's measurement.
type sharedUsageEntry struct {
	Unit        int64                 `json:"unit"`
	Root        sharedIdentity        `json:"root"`
	Manifest    sharedIdentity        `json:"manifest"`
	Generations sharedIdentity        `json:"generations"`
	Staging     sharedIdentity        `json:"staging"`
	Usage       Usage                 `json:"usage"`
	Gens        *WorkspaceGenerations `json:"gens"`
	MeasuredAt  time.Time             `json:"measuredAt"`
}

// sharedUsageFile is the on-disk envelope. The version is checked on load so a
// file written by another format is replaced rather than misread.
type sharedUsageFile struct {
	Version int                         `json:"version"`
	Entries map[string]sharedUsageEntry `json:"entries"`
}

// identityFromFileInfo is the shared identity of one optional file identity. A
// nil FileInfo is an absent path.
func identityFromFileInfo(info os.FileInfo) sharedIdentity {
	if info == nil {
		return sharedIdentity{}
	}
	return sharedIdentity{
		Present: true,
		Size:    info.Size(),
		ModTime: info.ModTime().UnixNano(),
		Mode:    info.Mode(),
	}
}

// sharedIdentitiesFor turns a workspace store fingerprint into the four
// identities the file keeps: root, manifest, generations and staging.
func sharedIdentitiesFor(fp workspaceUsageFingerprint) (root, manifest, generations, staging sharedIdentity) {
	return identityFromFileInfo(fp.root), identityFromFileInfo(fp.manifest),
		identityFromFileInfo(fp.generations), identityFromFileInfo(fp.staging)
}

// sharedUsageEntryFor renders one measured store as its file entry.
func sharedUsageEntryFor(fp workspaceUsageFingerprint, unit int64, usage Usage, gens *WorkspaceGenerations, measuredAt time.Time) sharedUsageEntry {
	root, manifest, generations, staging := sharedIdentitiesFor(fp)
	return sharedUsageEntry{
		Unit:        unit,
		Root:        root,
		Manifest:    manifest,
		Generations: generations,
		Staging:     staging,
		Usage:       usage,
		Gens:        copyWorkspaceGenerations(gens),
		MeasuredAt:  measuredAt,
	}
}

// matches reports whether this entry describes the same store as fp, at the
// same allocation unit, and is still young enough to reuse at now. An entry
// measured in the future does not match.
func (e sharedUsageEntry) matches(fp workspaceUsageFingerprint, unit int64, now time.Time) bool {
	if e.Unit != unit {
		return false
	}
	if now.Before(e.MeasuredAt) {
		return false
	}
	if now.Sub(e.MeasuredAt) >= workspaceUsageTTL {
		return false
	}
	root, manifest, generations, staging := sharedIdentitiesFor(fp)
	return e.Root == root && e.Manifest == manifest &&
		e.Generations == generations && e.Staging == staging
}

// sharedUsagePath is the shared usage file's absolute path.
func (m *Manager) sharedUsagePath() string {
	return filepath.Join(m.dataDir, sharedUsageFileName)
}

// loadSharedUsage reads the file. Any fault gives an empty map: the file only
// saves work, so a caller without it measures.
func (m *Manager) loadSharedUsage() map[string]sharedUsageEntry {
	out := make(map[string]sharedUsageEntry)
	if m == nil || m.dataDir == "" {
		return out
	}
	data, err := os.ReadFile(m.sharedUsagePath())
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) && m.logger != nil {
			m.logger.Debug("shared snapshot usage could not be read", "error", err)
		}
		return out
	}
	var file sharedUsageFile
	if err := json.Unmarshal(data, &file); err != nil {
		if m.logger != nil {
			m.logger.Debug("shared snapshot usage is not valid JSON; measuring instead", "error", err)
		}
		return out
	}
	if file.Version != sharedUsageVersion {
		if m.logger != nil {
			m.logger.Debug("shared snapshot usage has another version; measuring instead",
				"version", file.Version)
		}
		return out
	}
	for path, entry := range file.Entries {
		out[path] = entry
	}
	return out
}

// saveSharedUsage replaces the file through a temporary file and a rename, with
// mode 0600. A fault is logged at debug level and is not returned.
func (m *Manager) saveSharedUsage(entries map[string]sharedUsageEntry) {
	if m == nil || m.dataDir == "" {
		return
	}
	if entries == nil {
		entries = make(map[string]sharedUsageEntry)
	}
	data, err := json.Marshal(sharedUsageFile{Version: sharedUsageVersion, Entries: entries})
	if err != nil {
		if m.logger != nil {
			m.logger.Debug("shared snapshot usage could not be encoded", "error", err)
		}
		return
	}
	tmp, err := os.CreateTemp(m.dataDir, "snapshot-usage-*.tmp")
	if err != nil {
		if m.logger != nil {
			m.logger.Debug("shared snapshot usage could not be written", "error", err)
		}
		return
	}
	tmpName := tmp.Name()
	discard := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		discard()
		if m.logger != nil {
			m.logger.Debug("shared snapshot usage could not be made private", "error", err)
		}
		return
	}
	if _, err := tmp.Write(data); err != nil {
		discard()
		if m.logger != nil {
			m.logger.Debug("shared snapshot usage could not be written", "error", err)
		}
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		if m.logger != nil {
			m.logger.Debug("shared snapshot usage could not be written", "error", err)
		}
		return
	}
	if err := os.Rename(tmpName, m.sharedUsagePath()); err != nil {
		_ = os.Remove(tmpName)
		if m.logger != nil {
			m.logger.Debug("shared snapshot usage could not be replaced", "error", err)
		}
	}
}
