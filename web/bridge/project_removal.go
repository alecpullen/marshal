package bridge

import (
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	"sort"

	"marshal/web/bridge/contract"
)

// projectRemovalFor says what removing root would do now (remove-project R3,
// R7 to R9).
func (s *Server) projectRemovalFor(root string) (contract.ProjectRemoval, error) {
	stored := s.listedProjectRoot(root)
	root = filepath.Clean(root)
	out := contract.ProjectRemoval{
		Root:      stored,
		OpenItems: []contract.ProjectRemovalItem{},
		Agents:    []string{},
		Repos:     []contract.ProjectRemovalRepo{},
	}
	if s.fleet == nil {
		return out, nil
	}
	ws := s.fleet.ws
	for _, a := range ws.Agents() {
		if filepath.Clean(a.Project) == root {
			out.Agents = append(out.Agents, agentDisplayName(a))
		}
	}
	projectID, _ := ws.ProjectID(stored)
	out.AccessEnds = s.projectAccessEnds(projectID)

	all := s.factoryItemsAll()
	thisRepos := make(map[string]bool)
	for _, item := range all {
		if item.ProjectRoot == "" || filepath.Clean(item.ProjectRoot) != root || !itemOnLocalHost(item) {
			continue
		}
		if item.State == "closed" || item.State == "discarded" {
			out.FinishedItems++
		} else {
			out.OpenItems = append(out.OpenItems, contract.ProjectRemovalItem{
				ID: item.ID, Title: item.Title, State: item.State,
			})
		}
		if item.RepoID != "" {
			thisRepos[item.RepoID] = true
		}
	}
	if id := ws.ProjectSettingsFor(stored).Intake.RepoID; id != "" {
		thisRepos[id] = true
	}

	// A repository counts only when no other listed project uses it either:
	// removing it would take it from work this project does not own.
	otherRepos := make(map[string]bool)
	listed := make(map[string]bool)
	for _, p := range ws.Projects() {
		clean := filepath.Clean(p)
		listed[clean] = true
		if clean == root {
			continue
		}
		if id := ws.ProjectSettingsFor(p).Intake.RepoID; id != "" {
			otherRepos[id] = true
		}
	}
	for _, item := range all {
		if item.ProjectRoot == "" || item.RepoID == "" {
			continue
		}
		if listed[filepath.Clean(item.ProjectRoot)] && filepath.Clean(item.ProjectRoot) != root {
			otherRepos[item.RepoID] = true
		}
	}
	creds := make(map[string]bool)
	for _, c := range ws.Credentials() {
		creds[c.ID] = true
	}
	repoIDs := make([]string, 0, len(thisRepos))
	for id := range thisRepos {
		if !otherRepos[id] {
			repoIDs = append(repoIDs, id)
		}
	}
	sort.Strings(repoIDs)
	for _, id := range repoIDs {
		repo, ok := ws.Repo(id)
		if !ok {
			continue
		}
		out.Repos = append(out.Repos, contract.ProjectRemovalRepo{
			ID:       repo.ID,
			URL:      repo.URL,
			HasToken: repo.CredRef != "" && creds[repo.CredRef],
		})
	}

	if projectID != "" {
		if svc, err := s.threadAvailable(); err == nil {
			for _, rec := range svc.store.List() {
				if s.threadBelongsToProject(rec, projectID) {
					out.Threads++
				}
			}
		}
	}
	sort.Slice(out.OpenItems, func(i, j int) bool { return out.OpenItems[i].ID < out.OpenItems[j].ID })
	return out, nil
}

// projectAccessEnds reports whether an outside app holds a factory grant for
// projectID that removal would revoke.
func (s *Server) projectAccessEnds(projectID string) bool {
	if projectID == "" || s.fleet == nil {
		return false
	}
	for _, c := range s.fleet.ws.Clients() {
		for _, g := range c.FactoryGrants {
			if g.ProjectID == projectID {
				return true
			}
		}
	}
	return false
}

// factoryItemsAll is the factory's full list: every item the journal holds,
// discarded and archived ones included.
func (s *Server) factoryItemsAll() []FactoryItem {
	if s == nil || s.factory == nil {
		return nil
	}
	items := s.factory.List()
	if reader, ok := s.factory.(factoryListAllReader); ok {
		items = reader.ListAll()
	}
	return items
}

// itemOnLocalHost reports whether an item belongs to this host. An item with
// no host id reads as the local host, as every item journalled before
// placement existed does.
func itemOnLocalHost(item FactoryItem) bool {
	return item.HostID == "" || item.HostID == factoryHostLocal
}

// listedProjectRoot returns the workspace's own spelling of root when it is a
// listed project, cleaning to compare, and the cleaned root otherwise. The
// workspace keys its maps by the exact string it was given, so a removal must
// run on the spelling the project was registered with.
func (s *Server) listedProjectRoot(root string) string {
	clean := filepath.Clean(root)
	if s.fleet != nil {
		for _, p := range s.fleet.ws.Projects() {
			if filepath.Clean(p) == clean {
				return p
			}
		}
	}
	return clean
}

// listedRoot reports whether root is one of the workspace's listed projects.
func (s *Server) listedRoot(root string) bool {
	if s.fleet == nil {
		return false
	}
	root = filepath.Clean(root)
	for _, p := range s.fleet.ws.Projects() {
		if filepath.Clean(p) == root {
			return true
		}
	}
	return false
}

// filterListedItems drops the items whose project is not listed, keeping any
// unlisted item a listed one needs so the edge still resolves.
func (s *Server) filterListedItems(items []FactoryItem) []FactoryItem {
	if len(items) == 0 {
		return items
	}
	all := make(map[string]FactoryItem, len(items))
	keep := make(map[string]bool, len(items))
	for _, item := range items {
		all[item.ID] = item
		if s.itemListed(item) {
			keep[item.ID] = true
		}
	}
	for changed := true; changed; {
		changed = false
		for id := range keep {
			for _, need := range all[id].Needs {
				if _, exists := all[need]; exists && !keep[need] {
					keep[need] = true
					changed = true
				}
			}
		}
	}
	out := make([]FactoryItem, 0, len(keep))
	for _, item := range items {
		if keep[item.ID] {
			out = append(out, item)
		}
	}
	return out
}

// projectListsChanged tells clients to read the project-scoped lists again
// after a project is removed or added back: the threads and the factory
// list, which show and hide work with it.
func (s *Server) projectListsChanged() {
	s.threadUpdated()
	if s.fleet != nil {
		s.fleet.emit(contract.FactoryItemDelta{Kind: contract.DeltaFactoryItem, Resync: true})
	}
}

// itemListed reports whether a list shows the item: it is unfinished, it
// belongs to another host, or its project is listed here (remove-project R4).
func (s *Server) itemListed(item FactoryItem) bool {
	if item.State != "closed" && item.State != "discarded" {
		return true
	}
	if !itemOnLocalHost(item) {
		return true
	}
	if item.ProjectRoot == "" || s.fleet == nil {
		return true
	}
	return s.listedRoot(item.ProjectRoot)
}

// threadListed reports whether a list shows the thread: it names no project,
// or at least one it names is listed here (remove-project R4).
func (s *Server) threadListed(rec threadRecord) bool {
	if len(rec.ProjectIDs) == 0 {
		return true
	}
	if s.fleet == nil {
		return true
	}
	for _, id := range rec.ProjectIDs {
		if _, ok := s.fleet.ws.ProjectRootByID(id); ok {
			return true
		}
	}
	return false
}

// threadBelongsToProject reports whether a thread would be hidden with
// projectID: the thread names projectID and every other project it names is
// already unlisted.
func (s *Server) threadBelongsToProject(rec threadRecord, projectID string) bool {
	if projectID == "" || s.fleet == nil {
		return false
	}
	found := false
	for _, id := range rec.ProjectIDs {
		if id == projectID {
			found = true
			continue
		}
		if _, listed := s.fleet.ws.ProjectRootByID(id); listed {
			return false
		}
	}
	return found
}

// removedProjectViews lists the removed projects newest first with what comes
// back with each: its work items and its threads.
func (s *Server) removedProjectViews() []contract.RemovedProject {
	out := []contract.RemovedProject{}
	if s.fleet == nil {
		return out
	}
	removed := s.fleet.ws.RemovedProjects()
	if len(removed) == 0 {
		return out
	}
	items := s.factoryItemsAll()
	var threads []threadRecord
	if svc, err := s.threadAvailable(); err == nil {
		threads = svc.store.List()
	}
	for _, rp := range removed {
		clean := filepath.Clean(rp.Root)
		count := 0
		for _, item := range items {
			if item.ProjectRoot != "" && filepath.Clean(item.ProjectRoot) == clean && itemOnLocalHost(item) {
				count++
			}
		}
		threadCount := 0
		for _, rec := range threads {
			if s.threadBelongsToProject(rec, rp.ID) {
				threadCount++
			}
		}
		out = append(out, contract.RemovedProject{
			Root: rp.Root, RemovedAt: rp.RemovedAt, Items: count, Threads: threadCount,
		})
	}
	return out
}

// projectRemoval serves GET /api/projects/removal?root=…: what removing root
// would do now, and 404 for a root that is not listed.
func (s *Server) projectRemoval(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	root := r.URL.Query().Get("root")
	if root == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "root is required"})
		return
	}
	if !s.listedRoot(root) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown project"})
		return
	}
	removal, err := s.projectRemovalFor(root)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, removal)
}

// projectDisconnectAfterRemoval removes the repositories the removal offered
// and deletes their saved tokens, unless another repository names the same
// token. A failure is logged and never undoes the removal.
func (s *Server) projectDisconnectAfterRemoval(removal contract.ProjectRemoval) {
	if s.fleet == nil {
		return
	}
	doomed := make(map[string]bool, len(removal.Repos))
	for _, r := range removal.Repos {
		doomed[r.ID] = true
	}
	for _, r := range removal.Repos {
		repo, ok := s.fleet.ws.Repo(r.ID)
		if !ok {
			continue
		}
		if err := s.fleet.ws.RemoveRepo(r.ID); err != nil {
			if !errors.Is(err, ErrUnknownRepo) {
				slog.Default().Warn("webbridge: remove a removed project's repository", "repo", r.ID, "err", err)
				continue
			}
		} else {
			s.fleet.auditf(AuditEvent{Event: AuditRepoRemoved, OwnerID: DefaultOwnerID, RepoID: r.ID})
		}
		// The removed project's settings must not point at a repository the
		// disconnect deleted: adding it back would refuse every draft on it.
		if err := s.fleet.ws.ClearRemovedProjectRepo(r.ID); err != nil {
			slog.Default().Warn("webbridge: clear a disconnected repository from the removed project", "repo", r.ID, "err", err)
		}
		if repo.CredRef == "" {
			continue
		}
		// Another repository naming the same token keeps it alive.
		shared := false
		for _, other := range s.fleet.ws.Repos() {
			if !doomed[other.ID] && other.CredRef == repo.CredRef {
				shared = true
				break
			}
		}
		if shared {
			continue
		}
		if err := s.fleet.ws.RemoveCredential(repo.CredRef); err != nil {
			if !errors.Is(err, ErrUnknownCredential) {
				slog.Default().Warn("webbridge: remove a removed project's credential", "cred", repo.CredRef, "err", err)
			}
			continue
		}
		if s.fleet.creds != nil {
			s.fleet.creds.Remove(repo.CredRef)
		}
	}
}
