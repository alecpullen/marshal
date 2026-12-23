package acp

import (
	"marshal/internal/app/session"
	"marshal/internal/db"
	"marshal/internal/strutil"
)

// todoCurrentRunes bounds the in-progress todo's text on the wire: it is one
// line beside a progress count, not the todo's whole body.
const todoCurrentRunes = 160

// todoSummary is the session's todo list reduced to what a fleet row shows: how
// many are done, how many there are, and what the first one in progress says.
type todoSummary struct {
	done, total int
	current     string
}

// summarizeTodos reduces a todo list. A status other than "completed" or
// "in_progress" is waiting, as the transcript's plan line reads it.
func summarizeTodos(todos []db.TodoItem) todoSummary {
	s := todoSummary{total: len(todos)}
	for _, t := range todos {
		switch t.Status {
		case "completed":
			s.done++
		case "in_progress":
			if s.current == "" {
				s.current = strutil.Truncate(strutil.ScrubText(t.Content), todoCurrentRunes, true)
			}
		}
	}
	return s
}

// wire is the summary as a session/update body or a telemetry section. The
// counts are always present — a list that was cleared reports zero, which is
// what lets a client drop a progress row it showed — and the current todo only
// when there is one.
func (s todoSummary) wire() map[string]any {
	out := map[string]any{"done": s.done, "total": s.total}
	if s.current != "" {
		out["current"] = s.current
	}
	return out
}

// todosUpdate is the "todos" session/update: the list's summary, sent when it
// changes while a turn runs so a fleet row follows the work mid-turn instead of
// at the turn's end.
func todosUpdate(s todoSummary) map[string]any {
	update := s.wire()
	update["kind"] = "todos"
	return update
}

// routeSummary is the route a session answers on, as a fleet row names it: the
// preset it resolved, and the provider and model behind it, plus the effort an
// external agent answers at.
type routeSummary struct{ preset, provider, model, effort string }

// routeOf reads the route the session is using. A route that names no model is
// no route — the session has not resolved one — and reports as empty rather
// than a guess. An external agent's session names the agent's model and effort,
// never Marshal's own route.
func routeOf(st *session.State) routeSummary {
	info, ok := st.DisplayRoute()
	if !ok {
		return routeSummary{}
	}
	summary := routeSummary{preset: info.Preset, provider: info.Provider, model: info.Model}
	if st.IsExternalRoute() {
		summary.effort = info.Thinking
	}
	return summary
}

// wire is the route as a session/update body or a telemetry section.
func (r routeSummary) wire() map[string]any {
	out := map[string]any{"model": r.model}
	if r.provider != "" {
		out["provider"] = r.provider
	}
	if r.preset != "" {
		out["preset"] = r.preset
	}
	if r.effort != "" {
		out["effort"] = r.effort
	}
	return out
}
