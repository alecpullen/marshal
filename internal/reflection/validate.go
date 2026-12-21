package reflection

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"marshal/internal/app/session"
)

type lessonReply struct {
	Lesson    string   `json:"lesson"`
	Rationale string   `json:"rationale"`
	Turns     []string `json:"turns"`
}

type preferenceReply struct {
	Preference string   `json:"preference"`
	Rationale  string   `json:"rationale"`
	Turns      []string `json:"turns"`
}

type replyEnvelope struct {
	Lessons             json.RawMessage `json:"lessons"`
	PossiblePreferences json.RawMessage `json:"possible_preferences"`
}

// Validate parses the reviewer's reply and validates it against ev: one JSON
// object with a lessons array (and possible_preferences only when
// preferences is true), each item carrying the required fields and one or more
// distinct citations that all name supplied turn refs. Malformed JSON, excess
// items, uncited or foreign citations, and any non-JSON reply are one error and
// the whole response is rejected.
func Validate(reply string, ev Evidence, preferences bool) ([]session.ReflectionLesson, []session.ReflectionPreference, error) {
	if len(reply) > MaxResponseBytes {
		return nil, nil, fmt.Errorf("reflection reply exceeds %d bytes", MaxResponseBytes)
	}
	text := stripWholeReplyFence(strings.TrimSpace(reply))
	dec := json.NewDecoder(strings.NewReader(text))
	var raw json.RawMessage
	if err := dec.Decode(&raw); err != nil {
		return nil, nil, fmt.Errorf("invalid reflection reply: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, nil, fmt.Errorf("reflection reply has trailing content")
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, nil, fmt.Errorf("reflection reply must be one JSON object")
	}
	var payload replyEnvelope
	if err := json.Unmarshal(trimmed, &payload); err != nil {
		return nil, nil, fmt.Errorf("invalid reflection reply: %w", err)
	}
	lessonsRaw := bytes.TrimSpace(payload.Lessons)
	if len(lessonsRaw) == 0 || bytes.Equal(lessonsRaw, []byte("null")) {
		return nil, nil, fmt.Errorf("reflection reply is missing a lessons array")
	}
	var lessonItems []lessonReply
	if err := json.Unmarshal(lessonsRaw, &lessonItems); err != nil {
		return nil, nil, fmt.Errorf("invalid lessons array: %w", err)
	}
	if len(lessonItems) > MaxLessons {
		return nil, nil, fmt.Errorf("reflection reply has %d lessons; at most %d are accepted", len(lessonItems), MaxLessons)
	}
	supplied := make(map[string]bool, len(ev.Turns))
	for _, t := range ev.Turns {
		supplied[t.Ref] = true
	}

	lessons := make([]session.ReflectionLesson, 0, len(lessonItems))
	for _, item := range lessonItems {
		if strings.TrimSpace(item.Lesson) == "" {
			return nil, nil, fmt.Errorf("reflection lesson is empty")
		}
		if strings.TrimSpace(item.Rationale) == "" {
			return nil, nil, fmt.Errorf("reflection lesson rationale is empty")
		}
		turns, err := validateCitations(item.Turns, supplied)
		if err != nil {
			return nil, nil, err
		}
		lessons = append(lessons, session.ReflectionLesson{
			Lesson:    item.Lesson,
			Rationale: item.Rationale,
			Turns:     turns,
		})
	}

	prefsRaw := bytes.TrimSpace(payload.PossiblePreferences)
	if len(prefsRaw) == 0 || bytes.Equal(prefsRaw, []byte("null")) {
		return lessons, nil, nil
	}
	var prefItems []preferenceReply
	if err := json.Unmarshal(prefsRaw, &prefItems); err != nil {
		return nil, nil, fmt.Errorf("invalid possible_preferences array: %w", err)
	}
	if len(prefItems) > 1 {
		return nil, nil, fmt.Errorf("reflection reply has %d preference candidates; at most one is accepted", len(prefItems))
	}
	if len(prefItems) > 0 && !preferences {
		return nil, nil, fmt.Errorf("reflection reply carries a preference candidate while preference inference is disabled")
	}
	prefs := make([]session.ReflectionPreference, 0, len(prefItems))
	for _, item := range prefItems {
		if strings.TrimSpace(item.Preference) == "" {
			return nil, nil, fmt.Errorf("reflection preference is empty")
		}
		if strings.TrimSpace(item.Rationale) == "" {
			return nil, nil, fmt.Errorf("reflection preference rationale is empty")
		}
		turns, err := validateCitations(item.Turns, supplied)
		if err != nil {
			return nil, nil, err
		}
		prefs = append(prefs, session.ReflectionPreference{
			Preference: item.Preference,
			Rationale:  item.Rationale,
			Turns:      turns,
		})
	}
	return lessons, prefs, nil
}

func validateCitations(turns []string, supplied map[string]bool) ([]string, error) {
	if len(turns) == 0 {
		return nil, fmt.Errorf("reflection candidate is uncited")
	}
	seen := make(map[string]bool, len(turns))
	out := make([]string, 0, len(turns))
	for _, ref := range turns {
		if ref == "" {
			return nil, fmt.Errorf("reflection candidate has an empty citation")
		}
		if seen[ref] {
			return nil, fmt.Errorf("reflection candidate cites %q more than once", ref)
		}
		if !supplied[ref] {
			return nil, fmt.Errorf("reflection candidate cites unsupplied turn %q", ref)
		}
		seen[ref] = true
		out = append(out, ref)
	}
	return out, nil
}

func stripWholeReplyFence(text string) string {
	if !strings.HasPrefix(text, "```") || !strings.HasSuffix(text, "```") {
		return text
	}
	if strings.Count(text, "```") != 2 {
		return text
	}
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		return strings.TrimSpace(text[i+1 : len(text)-3])
	}
	return strings.TrimSpace(text[3 : len(text)-3])
}
