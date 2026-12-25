package bridge

// thread_pulls.go answers a thread's pull request lookups for one of its
// projects. The daemon asks the forge with the project's own connection; the
// thread never sees a credential and cannot name another repository (G3).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"
)

const (
	threadToolPulls = "thread_pulls"
	// threadPullsTimeout bounds one lookup in all: finding the repository, its
	// forge and credential, and asking the forge.
	threadPullsTimeout = 15 * time.Second
)

type threadPullsArgs struct {
	ProjectID string `json:"projectId"`
	Branch    string `json:"branch"`
	Number    *int   `json:"number"`
}

// threadPull is one pull request as a thread reads it.
type threadPull struct {
	Number  int    `json:"number"`
	State   string `json:"state"`
	Draft   bool   `json:"draft"`
	Head    string `json:"head"`
	HeadSHA string `json:"headSha"`
	Base    string `json:"base"`
	URL     string `json:"url"`
}

type threadPullsResult struct {
	RepoID string       `json:"repoId"`
	Pulls  []threadPull `json:"pulls"`
}

func threadPullsToolDefinition() map[string]any {
	return map[string]any{
		"name":        threadToolPulls,
		"description": "Look up a branch's or a number's pull requests in one of this thread's connected projects. Answers each pull request's number, state (open, closed or merged), draft flag, branches, head commit and URL. Give branch or number, not both.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"projectId": map[string]any{"type": "string", "description": "Opaque project id from factory_projects"},
				"branch":    map[string]any{"type": "string", "description": "Branch name to list pull requests for"},
				"number":    map[string]any{"type": "integer", "minimum": 1, "description": "Pull request number to read"},
			},
			"required":             []string{"projectId"},
			"additionalProperties": false,
		},
	}
}

// threadHasProject reports whether projectID is one of the projects a thread
// reaches, as the thread's other project reads judge it.
func (s *Server) threadHasProject(rec threadRecord, projectID string) bool {
	if strings.TrimSpace(projectID) == "" {
		return false
	}
	for _, id := range s.threadProjectsFor(rec) {
		if id == projectID {
			return true
		}
	}
	return false
}

// threadPulls serves one thread_pulls call.
func (s *Server) threadPulls(w http.ResponseWriter, id json.RawMessage, rec threadRecord, rawArgs json.RawMessage) {
	var a threadPullsArgs
	if err := decodeFactoryToolArgs(rawArgs, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "invalid request"})
		return
	}
	if strings.TrimSpace(a.ProjectID) == "" {
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "projectId is required"})
		return
	}
	if !s.threadHasProject(rec, a.ProjectID) {
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeNotFound, Message: "not found"})
		return
	}
	if a.Number != nil && *a.Number < 1 {
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "number must be at least 1"})
		return
	}
	hasBranch := strings.TrimSpace(a.Branch) != ""
	hasNumber := a.Number != nil
	if hasBranch == hasNumber {
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "give exactly one of branch and number"})
		return
	}
	if hasBranch && strings.ContainsAny(a.Branch, "\r\n\x00") {
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "branch is not a branch name"})
		return
	}
	if s.fleet == nil || s.fleet.ws == nil || s.fleet.creds == nil {
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeUnavailable, Message: "factory unavailable"})
		return
	}
	root, ok := s.fleet.ws.ProjectRootByID(a.ProjectID)
	if !ok {
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeNotFound, Message: "not found"})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), threadPullsTimeout)
	defer cancel()

	repo, connected := s.connectedRepo(ctx, root)
	if !connected {
		name := filepath.Base(filepath.Clean(root))
		writeFactoryToolFailure(w, id, factoryToolFailure{
			Code:    factoryCodeUnsupported,
			Message: fmt.Sprintf("%s is not connected to Marshal. A person can connect it under Settings › Connections.", name),
		})
		return
	}

	forge, cred, err := s.fleet.forgeFor(ctx, repo)
	if err != nil {
		writeFactoryToolFailure(w, id, threadPullsForgeFailure(ctx, err))
		return
	}

	var pulls []FactoryPR
	if hasBranch {
		lister, ok := forge.(BranchPRForge)
		if !ok {
			writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeUnsupported, Message: "this forge cannot list a branch's pull requests"})
			return
		}
		pulls, err = lister.BranchPRs(ctx, repo, strings.TrimSpace(a.Branch), cred)
		if err != nil {
			writeFactoryToolFailure(w, id, threadPullsForgeFailure(ctx, err))
			return
		}
	} else {
		reader, ok := forge.(FactoryForge)
		if !ok {
			writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeUnsupported, Message: "this forge cannot read pull requests"})
			return
		}
		pr, readErr := reader.GetFactoryPR(ctx, repo, *a.Number, cred)
		if readErr != nil {
			if isForgeNotFound(readErr) {
				pulls = nil
			} else {
				writeFactoryToolFailure(w, id, threadPullsForgeFailure(ctx, readErr))
				return
			}
		} else {
			pulls = []FactoryPR{pr}
		}
	}

	out := threadPullsResult{RepoID: repo.ID, Pulls: make([]threadPull, 0, len(pulls))}
	for _, pr := range pulls {
		out.Pulls = append(out.Pulls, threadPull{
			Number:  pr.Number,
			State:   threadPullState(pr.State),
			Draft:   pr.Draft,
			Head:    pr.HeadRef,
			HeadSHA: pr.HeadSHA,
			Base:    pr.BaseRef,
			URL:     pr.URL,
		})
	}
	writeFactoryToolResult(w, id, out)
}

func threadPullState(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "merged":
		return "merged"
	case "closed":
		return "closed"
	default:
		return "open"
	}
}

// threadPullsForgeFailure says what went wrong in the daemon's own words. It
// never passes through a forge error's text, which may carry a header, a token
// or a response body.
func threadPullsForgeFailure(ctx context.Context, err error) factoryToolFailure {
	if ctx != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return factoryToolFailure{Code: factoryCodeUnavailable, Message: "the forge did not answer in time"}
	}
	var apiErr *forgeAPIError
	if errors.As(err, &apiErr) {
		return factoryToolFailure{Code: factoryCodeUnavailable, Message: fmt.Sprintf("the forge returned status %d", apiErr.statusCode)}
	}
	switch {
	case errors.Is(err, errForgeCredential):
		return factoryToolFailure{Code: factoryCodeUnavailable, Message: "the repository's credential could not be read"}
	case errors.Is(err, errForgeEntry):
		return factoryToolFailure{Code: factoryCodeUnavailable, Message: "the repository's forge could not be built"}
	case errors.Is(err, errNoForge):
		return factoryToolFailure{Code: factoryCodeUnavailable, Message: "the repository has no usable forge connection"}
	default:
		return factoryToolFailure{Code: factoryCodeUnavailable, Message: "the forge could not be read"}
	}
}
