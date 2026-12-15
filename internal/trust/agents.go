package trust

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// agentProjectsFile is the file AgentProjects keeps in the data directory.
const agentProjectsFile = "agent-projects.json"

// AgentProjects is the set of projects external agents may run in (D5).
//
// It is keyed by the canonical directory of each project, so a checkout
// reached through a symlink is the project that was allowed, and it holds when
// each project was allowed. Callers pass the project's root: resolving a
// directory to its repository's root is theirs, as it is for project state
// generally. The file is written the way Store.Save writes the trust store: a
// private data directory and a 0600 file. A missing file allows nothing. A
// file that does not decode is an error from every method, and Allow never
// writes over it.
type AgentProjects struct {
	path string
}

// NewAgentProjects returns the allow-list kept in dataDir.
func NewAgentProjects(dataDir string) *AgentProjects {
	return &AgentProjects{path: filepath.Join(dataDir, agentProjectsFile)}
}

// load reads the file as a map from canonical directory to when it was
// allowed. A missing file is an empty list.
func (p *AgentProjects) load() (map[string]time.Time, error) {
	data, err := os.ReadFile(p.path)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]time.Time{}, nil
		}
		return nil, fmt.Errorf("read allowed agent projects: %w", err)
	}
	projects := map[string]time.Time{}
	if err := json.Unmarshal(data, &projects); err != nil {
		return nil, fmt.Errorf("parse allowed agent projects: %w", err)
	}
	// A file holding "null" decodes to no entries rather than an error, and
	// leaves the map nil; normalise it so callers can write to the map.
	if projects == nil {
		projects = map[string]time.Time{}
	}
	return projects, nil
}

// save writes the allow-list the way Store.Save writes the trust store: the
// data directory is created 0700 (and tightened if it already existed), the
// file is 0600, and the bytes go through a temp file in the same directory so
// a crash or a concurrent reader never sees a half-written list.
func (p *AgentProjects) save(projects map[string]time.Time) error {
	dir := filepath.Dir(p.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(projects, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(p.path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("create agent project allow-list temp file: %w", err)
	}
	tmpName := tmp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, p.path); err != nil {
		return err
	}
	committed = true
	return nil
}

// Allowed reports whether external agents may run in dir. It is an error, not
// a silent "no", when the file cannot be read or decoded: a user who allowed a
// project must not lose that answer to a corrupt file unnoticed.
func (p *AgentProjects) Allowed(dir string) (bool, error) {
	projects, err := p.load()
	if err != nil {
		return false, err
	}
	_, ok := projects[Canonicalize(dir)]
	return ok, nil
}

// Allow records that external agents may run in dir. It is idempotent: a
// project already allowed keeps the time it was first allowed. A file that
// cannot be decoded stops the write, so Allow never replaces it.
func (p *AgentProjects) Allow(dir string) error {
	projects, err := p.load()
	if err != nil {
		return err
	}
	key := Canonicalize(dir)
	if _, ok := projects[key]; !ok {
		projects[key] = time.Now()
	}
	return p.save(projects)
}

// Revoke takes dir off the allow-list. It is idempotent: a project that is not
// listed stays unlisted, and the file is written all the same.
func (p *AgentProjects) Revoke(dir string) error {
	projects, err := p.load()
	if err != nil {
		return err
	}
	delete(projects, Canonicalize(dir))
	return p.save(projects)
}

// List returns the projects external agents may run in, sorted.
func (p *AgentProjects) List() ([]string, error) {
	projects, err := p.load()
	if err != nil {
		return nil, err
	}
	dirs := make([]string, 0, len(projects))
	for dir := range projects {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	return dirs, nil
}
