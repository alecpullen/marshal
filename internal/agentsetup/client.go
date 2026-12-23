package agentsetup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"marshal/internal/daemon"
	"marshal/web/bridge/contract"
)

// projectEntry is one entry of GET /api/projects, limited to what setup needs.
type projectEntry struct {
	ID           string `json:"id"`
	Root         string `json:"root"`
	MCPProjectID string `json:"mcpProjectId"`
}

// factoryID is the opaque factory project ID a grant is keyed by.
func (p projectEntry) factoryID() string {
	if strings.TrimSpace(p.MCPProjectID) != "" {
		return p.MCPProjectID
	}
	return p.ID
}

// clientRecord is saved beside the credential, so a later run knows which
// client it belongs to. It holds no secret.
type clientRecord struct {
	ClientID string `json:"clientId"`
	Name     string `json:"name"`
}

// credentialPaths answers the credential and record files for the agent.
func credentialPaths(o Options) (credentialPath, recordPath string) {
	dir := filepath.Join(o.ConfigDir, "mcp")
	return filepath.Join(dir, string(o.Agent)+".credential"),
		filepath.Join(dir, string(o.Agent)+".client.json")
}

// findProject finds the registered project whose root is projectRoot.
func findProject(ctx context.Context, d Daemon, projectRoot string) (projectEntry, error) {
	var projects []projectEntry
	if err := d.OwnerJSON(ctx, http.MethodGet, "/api/projects", nil, &projects); err != nil {
		return projectEntry{}, fmt.Errorf("find this project on the daemon: %w", err)
	}
	want := filepath.Clean(projectRoot)
	for _, p := range projects {
		if filepath.Clean(p.Root) == want && p.factoryID() != "" {
			return p, nil
		}
	}
	return projectEntry{}, fmt.Errorf("this project (%s) is not known to the daemon yet: open it in Marshal once, then run the command again", projectRoot)
}

// readCredential reads the saved credential. A missing file answers false; a
// file another user can read is refused rather than used.
func readCredential(path string) (string, bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("read credential %s: %w", path, err)
	}
	if mode := info.Mode().Perm(); mode&0o077 != 0 {
		return "", false, fmt.Errorf("%s is mode %04o; a credential file must be 0600", path, mode)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", false, fmt.Errorf("read credential %s: %w", path, err)
	}
	credential := strings.TrimSpace(string(raw))
	if credential == "" {
		return "", false, fmt.Errorf("%s is empty; it must hold this MCP client's credential", path)
	}
	return credential, true, nil
}

// readClientRecord reads the record saved beside a credential. A missing file
// answers false.
func readClientRecord(path string) (clientRecord, bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return clientRecord{}, false, nil
		}
		return clientRecord{}, false, fmt.Errorf("read client record %s: %w", path, err)
	}
	var record clientRecord
	if err := json.Unmarshal(raw, &record); err != nil {
		return clientRecord{}, false, fmt.Errorf("decode client record %s: %w", path, err)
	}
	if strings.TrimSpace(record.ClientID) == "" {
		return clientRecord{}, false, fmt.Errorf("client record %s names no client id", path)
	}
	return record, true, nil
}

// createClientStep is the one step that makes a client and its credential. The
// token the daemon answers is written straight to the file and never appears
// in the step's words.
func createClientStep(d Daemon, o Options, project projectEntry, credPath, recordPath string) Step {
	projectID := project.factoryID()
	words := fmt.Sprintf("Create an MCP client for %s and save its credential to %s", o.Agent, credPath)
	return Step{
		Words: words,
		Apply: func(ctx context.Context) error {
			if err := os.MkdirAll(filepath.Dir(credPath), 0o700); err != nil {
				return fmt.Errorf("create %s: %w", filepath.Dir(credPath), err)
			}
			name := clientName(o.Agent)
			var created contract.CreateClientResult
			if err := d.OwnerJSON(ctx, http.MethodPost, "/api/clients",
				contract.CreateClientRequest{Name: name}, &created); err != nil {
				return fmt.Errorf("create MCP client: %w", err)
			}
			if strings.TrimSpace(created.ID) == "" || strings.TrimSpace(created.Token) == "" {
				return errors.New("the daemon created a client without an id or a token")
			}
			if err := saveClient(ctx, d, o, created, credPath, recordPath); err != nil {
				// The token is answered once and nothing can use a client whose
				// credential was not saved, so remove it again.
				_ = d.OwnerJSON(ctx, http.MethodDelete, "/api/clients/"+url.PathEscape(created.ID), nil, nil)
				return err
			}
			return grantNewClient(ctx, d, created.ID, projectID)
		},
	}
}

// grantNewClient reads the freshly created pair's grant state and writes the
// setup's grant at the version the daemon answered. A PUT needs a non-empty
// expected version, and a pair with nothing stored still has a stable one.
func grantNewClient(ctx context.Context, d Daemon, clientID, projectID string) error {
	var state contract.FactoryGrantState
	if err := d.OwnerJSON(ctx, http.MethodGet, grantPath(clientID, projectID), nil, &state); err != nil {
		return fmt.Errorf("read the new client's grant on this project: %w", err)
	}
	if grantHasAnyCapability(state.Grant) {
		return nil
	}
	return putDesiredGrant(ctx, d, clientID, projectID, state.Version)
}

// clientName is the client's display name: the agent and this host.
func clientName(agent Agent) string {
	host, err := os.Hostname()
	if err != nil || strings.TrimSpace(host) == "" {
		return string(agent)
	}
	return fmt.Sprintf("%s on %s", agent, host)
}

// saveClient writes the credential and its record, each private and atomic. A
// failure removes whatever it wrote.
func saveClient(ctx context.Context, d Daemon, o Options, created contract.CreateClientResult, credPath, recordPath string) error {
	if err := writePrivateFile(credPath, []byte(strings.TrimSpace(created.Token)+"\n"), 0o600); err != nil {
		return fmt.Errorf("save credential to %s: %w", credPath, err)
	}
	record := clientRecord{ClientID: created.ID, Name: created.Name}
	raw, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		_ = os.Remove(credPath)
		return fmt.Errorf("encode client record: %w", err)
	}
	if err := writePrivateFile(recordPath, append(raw, '\n'), 0o600); err != nil {
		_ = os.Remove(credPath)
		return fmt.Errorf("save client record to %s: %w", recordPath, err)
	}
	return nil
}

// writePrivateFile writes data to a temporary file in path's folder and
// renames it into place, so a reader never sees half a credential.
func writePrivateFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpPath) }
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		cleanup()
		return err
	}
	return nil
}

// grantPath is the management route for one (client, project) pair's grant.
func grantPath(clientID, projectID string) string {
	return "/api/clients/" + url.PathEscape(clientID) + "/factory-grants/" + url.PathEscape(projectID)
}

// desiredGrant is what setup gives a project: read, create drafts and edit
// drafts, with no approval authority.
func desiredGrant(projectID string) contract.MCPFactoryProjectGrant {
	return contract.MCPFactoryProjectGrant{
		ProjectID:         projectID,
		Read:              true,
		CreateDraft:       true,
		EditDraft:         true,
		ApprovalAuthority: contract.ApprovalAuthorityNone,
	}
}

// grantHasAnyCapability reports whether a grant holds any authority at all.
func grantHasAnyCapability(g contract.MCPFactoryProjectGrant) bool {
	return g.Read || g.CreateDraft || g.EditDraft || g.AnswerQuestion || g.ApproveAndQueue ||
		g.AssessPlanChanges || g.ApproveRoutineRevision || g.Backlog || g.Operate || g.Merge
}

// missingSetupCapabilities names the setup's three capabilities the grant lacks.
func missingSetupCapabilities(g contract.MCPFactoryProjectGrant) []string {
	var missing []string
	if !g.Read {
		missing = append(missing, "read")
	}
	if !g.CreateDraft {
		missing = append(missing, "createDraft")
	}
	if !g.EditDraft {
		missing = append(missing, "editDraft")
	}
	return missing
}

// planGrant reads the pair's grant and answers the step that gives it the
// setup's capabilities when it has none. A grant that exists is never narrowed
// or widened; when it lacks one of the three, a note says so.
func planGrant(ctx context.Context, d Daemon, clientID, projectID string) ([]Step, []string, error) {
	var state contract.FactoryGrantState
	if err := d.OwnerJSON(ctx, http.MethodGet, grantPath(clientID, projectID), nil, &state); err != nil {
		return nil, nil, fmt.Errorf("read the client's grant on this project: %w", err)
	}
	if grantHasAnyCapability(state.Grant) {
		var notes []string
		if missing := missingSetupCapabilities(state.Grant); len(missing) > 0 {
			notes = append(notes, fmt.Sprintf(
				"The client's existing grant on this project lacks %s and was left as it is; change it in the Studio under Settings, Access if needed.",
				strings.Join(missing, ", ")))
		}
		return nil, notes, nil
	}
	version := state.Version
	step := Step{
		Words: "Grant the MCP client read, create draft and edit draft access to this project",
		Apply: func(ctx context.Context) error {
			return putDesiredGrant(ctx, d, clientID, projectID, version)
		},
	}
	return []Step{step}, nil, nil
}

// putDesiredGrant writes the setup's grant at version. A 409 is read again
// once: the grant moved, and it is only overwritten if it still holds nothing.
func putDesiredGrant(ctx context.Context, d Daemon, clientID, projectID, version string) error {
	grant := desiredGrant(projectID)
	for attempt := 0; attempt < 2; attempt++ {
		err := d.OwnerJSON(ctx, http.MethodPut, grantPath(clientID, projectID),
			contract.PutGrantRequest{Grant: grant, Version: version}, nil)
		if err == nil {
			return nil
		}
		var refusal *daemon.OwnerError
		if attempt == 0 && errors.As(err, &refusal) && refusal.Status == http.StatusConflict {
			var state contract.FactoryGrantState
			if readErr := d.OwnerJSON(ctx, http.MethodGet, grantPath(clientID, projectID), nil, &state); readErr != nil {
				return fmt.Errorf("read the client's grant again after a conflict: %w", readErr)
			}
			if grantHasAnyCapability(state.Grant) {
				return nil
			}
			version = state.Version
			continue
		}
		return fmt.Errorf("grant the client this project: %w", err)
	}
	return fmt.Errorf("grant the client this project: the grant kept changing")
}

// factoryListsProject asks the daemon over MCP whether the client this
// credential belongs to can see projectID. It sends initialize first, as an
// MCP client does, and reads factory_projects.
func factoryListsProject(ctx context.Context, d Daemon, credential, projectID string) (bool, error) {
	initReq := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": "2025-06-18",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "marshal", "version": "1"},
		},
	}
	if _, err := mcpCall(ctx, d, credential, initReq); err != nil {
		return false, nil
	}
	callReq := map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/call",
		"params":  map[string]any{"name": "factory_projects", "arguments": map[string]any{}},
	}
	answer, err := mcpCall(ctx, d, credential, callReq)
	if err != nil {
		return false, nil
	}
	if answer.Error != nil || answer.Result.IsError {
		return false, nil
	}
	if len(answer.Result.Content) == 0 {
		return false, nil
	}
	var listing struct {
		Projects []struct {
			ProjectID string `json:"projectId"`
		} `json:"projects"`
	}
	if err := json.Unmarshal([]byte(answer.Result.Content[0].Text), &listing); err != nil {
		return false, nil
	}
	for _, p := range listing.Projects {
		if p.ProjectID == projectID {
			return true, nil
		}
	}
	return false, nil
}

// mcpAnswer is one JSON-RPC answer from /mcp.
type mcpAnswer struct {
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	Result struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	} `json:"result"`
}

// mcpCall posts one JSON-RPC message with credential and decodes the answer.
func mcpCall(ctx context.Context, d Daemon, credential string, message any) (mcpAnswer, error) {
	body, err := json.Marshal(message)
	if err != nil {
		return mcpAnswer{}, fmt.Errorf("encode MCP request: %w", err)
	}
	status, raw, err := d.PostMCP(ctx, credential, body)
	if err != nil {
		return mcpAnswer{}, err
	}
	if status != http.StatusOK {
		return mcpAnswer{}, fmt.Errorf("the daemon answered %d", status)
	}
	var answer mcpAnswer
	if err := json.Unmarshal(raw, &answer); err != nil {
		return mcpAnswer{}, fmt.Errorf("decode MCP answer: %w", err)
	}
	return answer, nil
}
