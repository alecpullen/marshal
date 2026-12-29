package bridge

import (
	"context"
	"net/http"

	"marshal/web/bridge/contract"
)

// trustOwnerPath is the browser owner action that reviews and settles a
// registered project's permanent trust (plan 6 task 1).
const trustOwnerPath = "/api/projects/trust"

// trustReview is what the owner action shows before a decision, and what it
// answers after one: the registered project, the revision the review is of,
// the files that revision covers, and the engine's effective decision.
//
// Project names a registered project. It is the only project identity the
// route accepts: a caller cannot name a filesystem path, and the engine is
// asked through that project's own child, which answers for the directory it
// was started in.
//
// Daemon is the daemon the review belongs to, for a client holding reviews
// from more than one host: a decision that names a different daemon is a stale
// review, not a decision about this project.
type trustReview struct {
	// Project is the registered project root the review is of.
	Project string `json:"project"`
	// Daemon is this daemon's stable identity: the socket it serves.
	Daemon string `json:"daemon,omitempty"`
	// State is "trusted", "untrusted", "na", or "unavailable".
	State string `json:"state"`
	// Root is the canonical root the trust store keys on.
	Root string `json:"root,omitempty"`
	// HasConfig reports whether trust gates anything for the project.
	HasConfig bool `json:"hasConfig"`
	// Fingerprint is the revision a decision binds to.
	Fingerprint string `json:"fingerprint,omitempty"`
	// Reviewed is the revision the stored record granted.
	Reviewed string `json:"reviewed,omitempty"`
	// NeedsReview reports that the project has config the engine has not been
	// asked to trust, or trusted before the content changed.
	NeedsReview bool `json:"needsReview,omitempty"`
	// Files are the files the revision covers.
	Files []trustFile `json:"files,omitempty"`
	// Hooks are the project's executable hooks shown for review and consent
	// on the same trust screen.
	Hooks []contract.HookInfo `json:"hooks,omitempty"`
	// Stale reports that the decision was refused because the project changed
	// since the review: the rest of the answer is the new review.
	Stale bool `json:"stale,omitempty"`
	// Unavailable says why no authoritative answer could be obtained.
	Unavailable string `json:"unavailable,omitempty"`
}

// SetTrustOwnerAction enables the browser owner action on the network
// listener.
//
// It is off by default, and a request that reaches it while off is refused
// with the setting that turns it on (trustOwnerOff). Provisioning enables it
// explicitly for a listener behind an authenticating proxy: the action writes
// the host's trust store, so a listener that cannot name its caller must not
// serve it. The local socket always serves it, because the caller there is
// already the owner.
func (s *Server) SetTrustOwnerAction(on bool) {
	s.trustOwner = on
}

// trustOwnerOff is the refusal a network listener answers while the owner
// action is off: it names how to enable it, so an operator who reached the
// Studio through a proxy knows what to do rather than seeing a bare 403.
func trustOwnerOff(w http.ResponseWriter) {
	writeJSON(w, http.StatusForbidden, map[string]string{
		"error": "settling a project's trust from Studio is disabled on this listener: " +
			"enable it at provisioning with --web-trust-owner on the daemon " +
			"(or [daemon] web_trust_owner = true in the config), which expects a proxy " +
			"that authenticates the browser",
		"setting": "web_trust_owner",
	})
}

// reviewTrustProject asks the engine for a registered project's trust and
// shapes the answer as the review a browser shows.
func (s *Server) reviewTrustProject(ctx context.Context, project string) (trustReview, error) {
	if err := s.fleet.registeredProject(project); err != nil {
		return trustReview{}, err
	}
	review := trustReview{Project: project, Daemon: s.trustOwnerDaemon()}
	status, err := s.fleet.projectTrustStatus(ctx, project)
	if err != nil {
		// The engine did not answer. That is its own state: the operator is
		// not told the project is untrusted when nobody could ask.
		review.State = TrustUnavailable
		review.Unavailable = err.Error()
		return review, nil
	}
	review.State = projectTrustState(status)
	review.Root = status.Root
	review.HasConfig = status.HasConfig
	review.Fingerprint = status.Fingerprint
	review.Reviewed = status.Reviewed
	review.NeedsReview = status.HasConfig && status.NeedsPrompt
	review.Files = status.Files
	review.Hooks = status.Hooks
	return review, nil
}

// trustOwnerDaemon is this daemon's stable identity for a review: the socket
// it serves. A server that is not a daemon names none, and a decision that
// names none binds to this server alone.
func (s *Server) trustOwnerDaemon() string {
	if s.daemonInfo == nil {
		return ""
	}
	return s.daemonInfo.Socket
}

// reviewProjectTrust answers GET /api/projects/trust?project=<registered root>:
// the review an owner action shows before a decision.
//
// It is read-only, and an engine that cannot answer is reported as
// unavailable rather than as untrusted.
func (s *Server) reviewProjectTrust(w http.ResponseWriter, r *http.Request) {
	if s.fleet == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not a daemon"})
		return
	}
	project := r.URL.Query().Get("project")
	if project == "" {
		// Browser input identifies a registered project. A review names one,
		// and an empty name is not one.
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "project is required"})
		return
	}
	review, err := s.reviewTrustProject(r.Context(), project)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, review)
}

// settleProjectTrust answers POST /api/projects/trust: the owner's decision,
// bound to the daemon, the registered project and the revision reviewed.
//
// A decision that names the wrong daemon, or a project this bridge does not
// register, is refused. A project whose content changed since the review
// records nothing and answers 409 with the new review, so the client opens it
// instead of claiming a trust that does not hold.
func (s *Server) settleProjectTrust(w http.ResponseWriter, r *http.Request) {
	if s.fleet == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not a daemon"})
		return
	}
	var body contract.HookTrustDecision
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Project == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "project is required"})
		return
	}
	if body.Daemon != "" && body.Daemon != s.trustOwnerDaemon() {
		// A review from another daemon: the project may share a path but not
		// its trust, so the decision belongs to the daemon that issued it.
		writeJSON(w, http.StatusConflict, map[string]string{
			"error": "this review belongs to another daemon: open the project there",
		})
		return
	}
	switch body.Decision {
	case "trust_permanent", "dont_trust":
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "decision must be trust_permanent or dont_trust",
		})
		return
	}

	result, err := s.fleet.projectTrustAccept(r.Context(), body.Project, body.Fingerprint, body.Decision, body.HookSelections)
	if err != nil {
		writeErr(w, err)
		return
	}
	review := trustReview{
		Project:     body.Project,
		Daemon:      s.trustOwnerDaemon(),
		State:       projectTrustState(result.Status),
		Root:        result.Status.Root,
		HasConfig:   result.Status.HasConfig,
		Fingerprint: result.Status.Fingerprint,
		Reviewed:    result.Status.Reviewed,
		NeedsReview: result.Status.HasConfig && result.Status.NeedsPrompt,
		Files:       result.Status.Files,
		Hooks:       result.Status.Hooks,
		Stale:       result.Changed,
	}
	if result.Changed {
		writeJSON(w, http.StatusConflict, review)
		return
	}
	writeJSON(w, http.StatusOK, review)
}

// trustOwnerRoute serves the owner action on the socket: the caller is the
// owner, so it is always on.
func (s *Server) trustOwnerRoute(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		s.reviewProjectTrust(w, r)
		return
	}
	s.settleProjectTrust(w, r)
}

// gatedTrustOwner is the network listener's arm of the owner action: it
// answers the refusal that names the setting while provisioning has not
// enabled it (trustOwnerOff), and otherwise serves it as the socket does.
func (s *Server) gatedTrustOwner(w http.ResponseWriter, r *http.Request) {
	if !s.trustOwner {
		trustOwnerOff(w)
		return
	}
	s.trustOwnerRoute(w, r)
}
