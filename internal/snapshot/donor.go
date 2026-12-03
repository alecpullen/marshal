package snapshot

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

// Shared objects across the worktrees of one repository.
//
// Every workspace has a store of its own, so a new worktree used to write and
// keep a second copy of nearly every file its repository's main checkout had
// already captured: a store of 29 worktrees was mostly the same few hundred
// megabytes 29 times. A loose Git object is immutable and named by its content,
// so the copy is unnecessary. When a blob is missing from a workspace's own
// store, the writer looks for it in the main checkout's store and, if it is there
// and byte-for-byte what was just read, hard-links it into place instead of
// writing it again.
//
// What stays the same on purpose:
//
//   - The link goes through the ordinary pending-object path, so Git still
//     verifies it, it is published by the same rename, and the ref is still
//     written last. A link is an object that did not need writing, not one that
//     skipped a check.
//   - It is verified against the bytes just read from the workspace, exactly as
//     an object already in the workspace's own store is. A donor object that is
//     missing, unreadable or different is a miss, never an error.
//   - It is charged to the capture's allowance as if it had been written, and
//     measured in full against each workspace that holds a link. The budgets
//     therefore stay conservative; the saving is disk, not budget.
//   - Reclaiming a generation removes its links and nothing else. The data lives
//     until the last link goes, so neither store can take an object away from the
//     other.

// maxDonorGenerations bounds how many of a donor workspace's generations are
// searched, so a miss costs a handful of stats rather than a walk.
const maxDonorGenerations = 4

// donorRootsFor returns the roots whose stores may donate objects to a capture
// of workTree: the repository's main checkout, when workTree is a linked
// worktree of it. A main checkout, a repository without worktrees, and anything
// this cannot read have none.
//
// It reads the worktree's gitdir pointer and commondir file directly rather than
// running Git, because it is on the path of every capture.
func donorRootsFor(workTree string) []string {
	if workTree == "" {
		return nil
	}
	dotGit := filepath.Join(workTree, ".git")
	info, err := os.Lstat(dotGit)
	if err != nil || !info.Mode().IsRegular() {
		// A directory is a main checkout (or a clone); there is nothing to
		// donate from.
		return nil
	}
	raw, err := os.ReadFile(dotGit)
	if err != nil || len(raw) > 4096 {
		return nil
	}
	line := strings.TrimSpace(string(raw))
	gitDir, ok := strings.CutPrefix(line, "gitdir:")
	if !ok {
		return nil
	}
	gitDir = strings.TrimSpace(gitDir)
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(workTree, gitDir)
	}
	common, err := os.ReadFile(filepath.Join(gitDir, "commondir"))
	if err != nil || len(common) > 4096 {
		return nil
	}
	commonDir := strings.TrimSpace(string(common))
	if !filepath.IsAbs(commonDir) {
		commonDir = filepath.Join(gitDir, commonDir)
	}
	commonDir = filepath.Clean(commonDir)
	if filepath.Base(commonDir) != ".git" {
		// A bare repository's worktrees have no main checkout to donate.
		return nil
	}
	main := filepath.Dir(commonDir)
	if st, err := os.Stat(main); err != nil || !st.IsDir() {
		return nil
	}
	return []string{main}
}

// donorObjectDirs resolves donor roots to the loose-object directories of their
// usable generations, active first and then newest first. self is the capturing
// workspace's own identifier: a workspace never donates to itself. A root whose
// store cannot be read is skipped, because a donor is an optimisation.
func (m *Manager) donorObjectDirs(roots []string, self string) []string {
	var dirs []string
	for _, root := range roots {
		cat, err := m.CatalogForRoot(root)
		if err != nil || cat.Workspace() == self {
			continue
		}
		man, err := cat.Load()
		if err != nil || man == nil {
			continue
		}
		var ids []string
		for i := range man.Generations {
			rec := &man.Generations[i]
			if rec.State.Usable() && rec.ID != man.ActiveID {
				ids = append(ids, rec.ID)
			}
		}
		sort.Sort(sort.Reverse(sort.StringSlice(ids)))
		if man.ActiveID != "" {
			ids = append([]string{man.ActiveID}, ids...)
		}
		if len(ids) > maxDonorGenerations {
			ids = ids[:maxDonorGenerations]
		}
		for _, id := range ids {
			dir, err := cat.GenerationDir(id)
			if err != nil || !repositoryLooksInitialised(dir) {
				continue
			}
			dirs = append(dirs, filepath.Join(dir, "objects"))
		}
	}
	return dirs
}

// linkFromDonor installs the blob named hash by hard-linking it from a donor
// store, when one holds exactly these bytes. It reports whether it did; false
// with a nil error means the caller writes the object itself.
//
// The link is made to a temp name inside the store and queued like a written
// object, so Git verification and publication are unchanged. A link that cannot
// be made (another filesystem, a link-count limit, a permission) is a miss.
func (w *objectWriter) linkFromDonor(hash, dst string, header []byte, size int64, data []byte) (bool, error) {
	if len(w.donors) == 0 || !w.deferGit {
		return false, nil
	}
	for _, donorObjects := range w.donors {
		src := filepath.Join(donorObjects, strings.ToLower(hash[:2]), strings.ToLower(hash[2:]))
		if src == dst {
			continue
		}
		match, err := w.storedObjectMatches(src, hash, header, size, data)
		if err != nil || !match {
			// Missing, unreadable or different: not this donor's to give.
			continue
		}
		rawLen, err := addInt64(int64(len(header)), size)
		if err != nil {
			return false, err
		}
		tmp, err := w.newTemp()
		if err != nil {
			return false, err
		}
		tmpName := tmp.Name()
		_ = tmp.Close()
		// newTemp made the name unique by creating the file; the link needs the
		// name free.
		if err := os.Remove(tmpName); err != nil {
			w.forgetTemp(tmpName)
			return false, w.manager.storeError(ReasonUnreadableFile, tmpName, err)
		}
		if err := os.Link(src, tmpName); err != nil {
			w.forgetTemp(tmpName)
			if linkUnavailable(err) {
				// This donor cannot be linked from; another may be able to,
				// and a miss falls back to writing.
				continue
			}
			return false, w.manager.storeError(ReasonUnreadableFile, tmpName, err)
		}
		// Charged as if written, so the allowance still bounds what the
		// store grows by even though a link adds no data.
		if _, err := w.reserveBlobEncoded(rawLen, dst); err != nil {
			_ = os.Remove(tmpName)
			w.forgetTemp(tmpName)
			return false, err
		}
		if err := w.budget.chargeDirOnce(filepath.Dir(dst)); err != nil {
			_ = os.Remove(tmpName)
			w.forgetTemp(tmpName)
			return false, err
		}
		w.queue(pendingObject{
			tmp: tmpName, dst: dst, objType: objTypeBlob,
			header: header, contentLen: size, hash: hash,
		})
		w.linked++
		return true, nil
	}
	return false, nil
}

// linkUnavailable reports whether err means a hard link could not be made from
// this donor, as opposed to the store itself being unwritable.
func linkUnavailable(err error) bool {
	return errors.Is(err, syscall.EXDEV) ||
		errors.Is(err, syscall.EMLINK) ||
		errors.Is(err, syscall.EPERM) ||
		errors.Is(err, syscall.EACCES) ||
		errors.Is(err, syscall.ENOTSUP) ||
		errors.Is(err, os.ErrNotExist)
}
