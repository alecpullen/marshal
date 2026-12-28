package bridge

// thread_ready_crew.go is who builds and reviews a plan on a thread's card: a
// person chooses it before pressing the card, and the card keeps that choice
// (issue-drafts I4).

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// threadReadyCrew is what a person chose for one plan of a card.
type threadReadyCrew struct {
	Crew FactoryCrewCommand `json:"crew"`
	By   *contract.Actor    `json:"by,omitempty"`
	At   time.Time          `json:"at"`
}

// threadReadySetCrew applies a person's choice to one plan of an open card and
// stores the card with its new digest and fingerprint. The caller holds the
// thread's lock. A card that moved answers errThreadReadyChanged, a pressed one
// errThreadReadyPressed, and an unknown card or key errThreadReadyUnknown.
func (s *Server) threadReadySetCrew(ctx context.Context, rec threadRecord, card string, req contract.ThreadCrewRequest, by *contract.Actor) error {
	svc, err := s.threadAvailable()
	if err != nil {
		return err
	}
	stored, ok, rerr := svc.store.Ready(rec.ID)
	if rerr != nil {
		return rerr
	}
	if !ok || stored.Card.ID != card {
		return errThreadReadyUnknown
	}
	if stored.Closed || rec.Closed {
		return errThreadClosed
	}
	if stored.Card.Press != "" {
		return errThreadReadyPressed
	}
	if req.Fingerprint != stored.Card.Fingerprint || threadReadyFingerprint(stored) != stored.Card.Fingerprint {
		return errThreadReadyChanged
	}
	if changed := s.threadReadyChanged(rec, stored); len(changed) > 0 {
		return errThreadReadyChanged
	}
	key := strings.TrimSpace(req.Key)
	at := -1
	for i := range stored.Card.Plans {
		if stored.Card.Plans[i].Key == key {
			at = i
			break
		}
	}
	if at < 0 {
		return errThreadReadyUnknown
	}
	api, ok := s.factory.(*factoryAPI)
	if !ok || api == nil {
		return ErrFactoryUnavailable
	}
	plan := stored.Card.Plans[at]
	merged := factoryCrewMerge(stored.Crew[key].Crew, req.Crew)
	conf, cerr := api.factoryCrewConfig(ctx, plan.Config, &merged, by)
	if cerr != nil {
		return cerr
	}
	plan.Config = *conf
	stored.Card.Plans[at] = plan
	if stored.Crew == nil {
		stored.Crew = map[string]threadReadyCrew{}
	}
	stored.Crew[key] = threadReadyCrew{Crew: merged, By: by, At: svc.now().UTC()}

	digest, derr := s.threadResolvedDigest(ctx, plan.ProjectID, threadReadyDigestSubmissions(stored))
	if derr != nil {
		return derr
	}
	if stored.Resolved == nil {
		stored.Resolved = map[string]string{}
	}
	stored.Resolved[plan.ProjectID] = digest
	stored.Card.Fingerprint = threadReadyFingerprint(stored)
	if perr := svc.store.PutReady(rec.ID, stored); perr != nil {
		return perr
	}
	s.threadUpdated()
	return nil
}

// threadReadyCrewRoute is POST /api/threads/{id}/ready/{card}/crew.
func (s *Server) threadReadyCrewRoute(w http.ResponseWriter, r *http.Request) {
	if s.threadReadyRefusesAgent(w, r) {
		return
	}
	svc, err := s.threadAvailable()
	if err != nil {
		writeThreadError(w, err)
		return
	}
	var body contract.ThreadCrewRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	noteRequestDetail(r, body.Key, "")
	id := r.PathValue("id")
	release := svc.lockThread(id)
	defer release()
	rec, err := svc.store.Get(id)
	if err != nil {
		writeThreadError(w, err)
		return
	}
	by := requestActor(r.Context())
	if err := s.threadReadySetCrew(r.Context(), rec, r.PathValue("card"), body, by); err != nil {
		if errors.Is(err, errThreadReadyChanged) {
			fresh, gerr := svc.store.Get(id)
			if gerr != nil {
				writeThreadError(w, gerr)
				return
			}
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":  "changed",
				"thread": s.threadView(fresh),
			})
			return
		}
		if refusal, ok := factoryRefusalOf(err); ok {
			writeJSON(w, http.StatusBadRequest, map[string]string{
				"error":   "invalid_crew",
				"message": refusal.Reason,
				"field":   refusal.Field,
			})
			return
		}
		writeThreadError(w, err)
		return
	}
	rec, err = svc.store.Get(id)
	if err != nil {
		writeThreadError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.threadView(rec))
}

// threadReadyCrewChoiceOf answers the record a card's stored choice leaves on a
// draft or a view: a role the person named, and a role they gave back to the
// project's default. factoryCrewChoiceOf drops the all-defaults choice, and on a
// card that choice must still be kept when the card or the draft is rewritten.
func threadReadyCrewChoiceOf(chosen threadReadyCrew) *FactoryCrewChoice {
	implementer := chosen.Crew.Implementer != nil
	reviewer := chosen.Crew.Reviewer != nil || chosen.Crew.FollowUpReviewer != nil
	if !implementer && !reviewer {
		return nil
	}
	return &FactoryCrewChoice{Implementer: implementer, Reviewer: reviewer, By: chosen.By, At: chosen.At}
}

// threadReadyCrewView answers who builds and reviews one plan, nil when the
// factory cannot say. It reads the host's pools and calls no model or agent.
func (s *Server) threadReadyCrewView(plan contract.ThreadReadyPlan, chosen threadReadyCrew, open bool) *contract.FactoryOverviewCrew {
	api, ok := s.factory.(*factoryAPI)
	if !ok || api == nil || api.store == nil {
		return nil
	}
	item := FactoryItem{State: "queued"}
	if open {
		item.State = "draft"
	}
	if choice := threadReadyCrewChoiceOf(chosen); choice != nil {
		item.CrewChoice = choice
	}
	var pools []FactoryProviderPool
	if settings, _, err := api.store.HostSettings(); err == nil {
		pools = settings.ProviderPools
	}
	return factoryOverviewCrew(item, plan.Config, nil, pools)
}
