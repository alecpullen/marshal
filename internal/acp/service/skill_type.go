package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"marshal/internal/acpwire"
	"marshal/internal/skills"
)

// skillTypeUndo is the session's memory of one managed copy's type change:
// the prior normalized type ("" for none) and the value ML-04 set. It is not
// persisted across restart.
type skillTypeUndo struct {
	prior string
	set   string
}

// skillTypeStore validates scope for a type edit and returns the store root the
// listed entry lives in. Built-in and shared copies are read-only through
// Marshal, and a project copy needs a trusted project.
func (s *Session) skillTypeStore(scope string) (string, error) {
	switch scope {
	case skills.SourceGlobal:
		return s.globalSkillsDir(), nil
	case skills.SourceProject:
		if !s.state.Trusted() {
			return "", fmt.Errorf("project scope needs a trusted folder")
		}
		return s.projectSkillsDir(), nil
	case skills.SourceBuiltin:
		return "", fmt.Errorf("built-in skills are read-only through Marshal — their type cannot be changed")
	case skills.SourceShared:
		return "", fmt.Errorf("shared skills are read-only through Marshal — change their type where they were installed")
	default:
		return "", fmt.Errorf("cannot set skill type: unknown skill scope %q", scope)
	}
}

// skillTypeFile resolves a listed entry to the skill file inside root: a
// bundle's SKILL.md for a directory entry, the flat file otherwise. The
// source name is revalidated so a hand-built listing cannot escape the
// store.
func skillTypeFile(root string, listed skills.ScopedSkill) (string, error) {
	name := listed.SourceName
	if name == "" || name == "." || name == ".." || filepath.IsAbs(name) ||
		filepath.Base(name) != name || !filepath.IsLocal(name) {
		return "", fmt.Errorf("invalid skill source name %q", name)
	}
	if listed.SourceInfo != nil && listed.SourceInfo.IsDir() {
		return filepath.Join(root, name, skills.BundleFileName), nil
	}
	return filepath.Join(root, name), nil
}

// writeSkillFileAtomic writes data to path through a temp file beside it and
// a rename, keeping the file's existing permissions. A failure leaves the
// original file untouched and removes the temp file.
func writeSkillFileAtomic(path string, data []byte) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".marshal-skill-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(name)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(info.Mode().Perm()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// SetSkillType writes a Marshal-managed copy's optional type into its skill
// file. It refuses a built-in or shared copy and a project copy of an
// untrusted project, records the prior type for undo and returns the result.
func (s *Session) SetSkillType(ctx context.Context, params acpwire.SkillTypeParams) (acpwire.SkillTypeResult, error) {
	if s.closed.Load() {
		return acpwire.SkillTypeResult{}, errSessionClosed
	}
	root, err := s.skillTypeStore(params.Scope)
	if err != nil {
		return acpwire.SkillTypeResult{}, err
	}
	listed, ok := s.listed(params.Scope, params.Source)
	if !ok {
		return acpwire.SkillTypeResult{}, fmt.Errorf("%s is no longer in the %s store — reopen the panel", params.Source, params.Scope)
	}
	path, err := skillTypeFile(root, listed)
	if err != nil {
		return acpwire.SkillTypeResult{}, err
	}

	s.skillsWriteMu.Lock()
	defer s.skillsWriteMu.Unlock()

	raw, err := os.ReadFile(path)
	if err != nil {
		return acpwire.SkillTypeResult{}, err
	}
	prior, err := skills.Parse(string(raw))
	if err != nil {
		return acpwire.SkillTypeResult{}, err
	}
	updated, err := skills.SetType(string(raw), params.Type)
	if err != nil {
		return acpwire.SkillTypeResult{}, err
	}
	if err := writeSkillFileAtomic(path, []byte(updated)); err != nil {
		return acpwire.SkillTypeResult{}, err
	}

	written := skills.NormalizeType(params.Type)
	s.mu.Lock()
	if s.skillTypeUndo == nil {
		s.skillTypeUndo = make(map[string]skillTypeUndo)
	}
	s.skillTypeUndo[skillListingKey(params.Scope, params.Source)] = skillTypeUndo{prior: prior.Type, set: written}
	s.mu.Unlock()

	return acpwire.SkillTypeResult{
		Scope:     params.Scope,
		Source:    params.Source,
		Type:      written,
		TypeLabel: skills.TypeLabel(written),
		CanUndo:   true,
	}, nil
}

// UndoSkillType restores the type ML-04 replaced, only while the file's
// stored type still equals the value ML-04 set; an unrelated content edit is
// preserved and the type is still restored. Otherwise it refuses.
func (s *Session) UndoSkillType(ctx context.Context, params acpwire.SkillTypeParams) (acpwire.SkillTypeResult, error) {
	if s.closed.Load() {
		return acpwire.SkillTypeResult{}, errSessionClosed
	}
	root, err := s.skillTypeStore(params.Scope)
	if err != nil {
		return acpwire.SkillTypeResult{}, err
	}
	listed, ok := s.listed(params.Scope, params.Source)
	if !ok {
		return acpwire.SkillTypeResult{}, fmt.Errorf("%s is no longer in the %s store — reopen the panel", params.Source, params.Scope)
	}
	path, err := skillTypeFile(root, listed)
	if err != nil {
		return acpwire.SkillTypeResult{}, err
	}

	s.skillsWriteMu.Lock()
	defer s.skillsWriteMu.Unlock()

	key := skillListingKey(params.Scope, params.Source)
	s.mu.Lock()
	record, ok := s.skillTypeUndo[key]
	s.mu.Unlock()
	if !ok {
		return acpwire.SkillTypeResult{}, fmt.Errorf("nothing to undo for %s", params.Source)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return acpwire.SkillTypeResult{}, err
	}
	current, err := skills.Parse(string(raw))
	if err != nil {
		return acpwire.SkillTypeResult{}, err
	}
	if current.Type != record.set {
		return acpwire.SkillTypeResult{}, fmt.Errorf("the type of %s changed since — nothing to undo", params.Source)
	}
	restored, err := skills.SetType(string(raw), record.prior)
	if err != nil {
		return acpwire.SkillTypeResult{}, err
	}
	if err := writeSkillFileAtomic(path, []byte(restored)); err != nil {
		return acpwire.SkillTypeResult{}, err
	}

	s.mu.Lock()
	delete(s.skillTypeUndo, key)
	s.mu.Unlock()

	return acpwire.SkillTypeResult{
		Scope:     params.Scope,
		Source:    params.Source,
		Type:      record.prior,
		TypeLabel: skills.TypeLabel(record.prior),
	}, nil
}
