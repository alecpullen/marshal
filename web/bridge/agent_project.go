package bridge

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// The bridge records which project it cut each factory worker's checkout for,
// beside the checkout in its own state directory: <stateDir>/work/<agentID>
// is the checkout and <stateDir>/work/<agentID>.project is the record. The
// record sits outside the tree the agent works in, so the agent cannot write
// the answer that decides whether it may run, and internal/app honors a
// session's externalAgentProject only for the pairing recorded here (D5): a
// client naming an arbitrary directory cannot borrow a trusted or allow-listed
// project's permission for it.
const projectNoteSuffix = ".project"

// agentProjectNotePath is the record's path for one worker checkout.
func agentProjectNotePath(stateDir, agentID string) string {
	return filepath.Join(stateDir, "work", agentID+projectNoteSuffix)
}

// agentProjectNote is the record's body: the checkout the bridge cut and the
// project root it works for.
type agentProjectNote struct {
	Checkout string `json:"checkout"`
	Project  string `json:"project"`
}

// recordAgentProject writes the pairing of one worker checkout with the
// project it was cut for, atomically and privately (0600 in a 0700 directory).
// The caller refuses the start when it cannot be written: a session whose
// checkout is not paired would be refused its agent's turns.
func recordAgentProject(stateDir, agentID, checkout, project string) error {
	if stateDir == "" || agentID == "" || checkout == "" || project == "" {
		return fmt.Errorf("factory: an agent project record needs a state directory, an agent, a checkout and a project")
	}
	path := agentProjectNotePath(stateDir, agentID)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("factory: create the agent project record directory: %w", err)
	}
	data, err := json.Marshal(agentProjectNote{
		Checkout: filepath.Clean(checkout),
		Project:  filepath.Clean(project),
	})
	if err != nil {
		return fmt.Errorf("factory: encode the agent project record: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".project-*")
	if err != nil {
		return fmt.Errorf("factory: create the agent project record: %w", err)
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("factory: restrict the agent project record: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("factory: write the agent project record: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("factory: write the agent project record: %w", err)
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("factory: install the agent project record: %w", err)
	}
	return nil
}

// forgetAgentProject removes a checkout's record when the checkout is removed,
// so a stale pairing cannot outlive the tree it describes. A record that is
// already gone is not an error.
func forgetAgentProject(stateDir, agentID string) {
	if stateDir == "" || agentID == "" {
		return
	}
	_ = os.Remove(agentProjectNotePath(stateDir, agentID))
}
