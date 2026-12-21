package reflection

import (
	"fmt"
	"strings"

	"marshal/internal/app/session"
)

// Render builds the bounded display body: the server-generated heading with the
// actual turn range, a clipping notice when Clipped or Omitted, each lesson and
// any enabled preference candidate with its rationale and cited turns, or the
// no-candidate sentence, and the advisory line. The model never supplies the
// heading or range metadata.
func Render(ev Evidence, lessons []session.ReflectionLesson, prefs []session.ReflectionPreference) string {
	lines := []string{renderHeading(ev)}
	if ev.Clipped || ev.Omitted {
		lines = append(lines, renderClippingNotice(ev))
	}
	for _, l := range lessons {
		lines = append(lines, fmt.Sprintf("Candidate: %s %s %s", l.Lesson, l.Rationale, renderCitations(l.Turns)))
	}
	for _, p := range prefs {
		lines = append(lines, fmt.Sprintf("Possible preference: %s %s %s", p.Preference, p.Rationale, renderCitations(p.Turns)))
	}
	if len(lessons) == 0 && len(prefs) == 0 {
		lines = append(lines, "No project lessons or preference candidates found")
	}
	lines = append(lines, "Advisory only. No knowledge changed.")
	return strings.Join(lines, "\n")
}

func renderHeading(ev Evidence) string {
	switch {
	case ev.FirstTurn != "" && ev.FirstTurn == ev.LastTurn:
		return "Reflection · Turn " + ev.FirstTurn
	case ev.FirstTurn != "" || ev.LastTurn != "":
		return "Reflection · Turns " + ev.FirstTurn + "–" + ev.LastTurn
	default:
		return "Reflection"
	}
}

func renderClippingNotice(ev Evidence) string {
	switch {
	case ev.Clipped && ev.Omitted:
		return "Evidence clipped and older turns omitted to fit the evidence budget."
	case ev.Clipped:
		return "Evidence clipped to fit the evidence budget."
	default:
		return "Older turns omitted to fit the evidence budget."
	}
}

func renderCitations(turns []string) string {
	return "[Turns " + strings.Join(turns, ", ") + "]"
}
