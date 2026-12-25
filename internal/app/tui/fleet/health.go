package fleet

// The factory's own health (Floor design D1, plan 4 task 2): the scheduler's
// state, its last pass, what the factory cannot read, a paused forge and the
// host's lanes, drawn in the right panel with h and warned about in the status
// line.
//
// This is a port of the Studio's health block: `factoryHealthRows` and
// `factoryPassStuckAfter` in `app/lib/src/model/floor_model.dart`, and the
// FloorHealthBar words in `app/lib/src/ui/floor/floor_list.dart`. The words are
// the Studio's, so a person reading either client reads the same sentences.

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"marshal/web/bridge/contract"
)

// floorHealthRow is one thing about the factory that is not working, in the
// Studio's words (floor_model.dart's HealthRow): the part of the factory it is
// about, what is wrong in one sentence, and a short trailing value.
type floorHealthRow struct {
	Name        string
	Description string
	Value       string
}

// floorPassStuckAfter is how long one scheduling pass may run before the panel
// calls the scheduler stuck. It is the Studio's `factoryPassStuckAfter`, which
// is the bridge's own `factoryPassStuckAfter` (web/bridge/factory_health.go), so
// the screen and the bridge's log warn at the same threshold.
const floorPassStuckAfter = 5 * time.Minute

// floorHealthRows is the factory's own troubles, in the Studio's order
// (factoryHealthRows): nothing at all on a healthy factory, and nothing at all
// when the bridge does not say — an absent answer is never drawn as health, and
// never as trouble either.
//
// A "waiting" scheduler adds no row: start-up recovery is short, and the panel's
// own state line already names it.
func floorHealthRows(host string, health *contract.FactoryHealth, now time.Time) []floorHealthRow {
	if health == nil {
		return nil
	}
	var rows []floorHealthRow
	if health.Scheduler == "stopped" {
		rows = append(rows, floorHealthRow{
			Name: "Scheduler",
			Description: "The factory has stopped on " + host + ". " +
				"Nothing moves until the daemon restarts.",
		})
	}
	// A pass that has not returned, far past the time a pass takes: the
	// scheduler is inside one pass, so it is not starting the next one, and the
	// person is told that rather than left with a last good pass that stops
	// moving.
	if health.PassStartedAt != nil && !health.PassStartedAt.IsZero() &&
		now.Sub(*health.PassStartedAt) >= floorPassStuckAfter {
		rows = append(rows, floorHealthRow{
			Name: "Scheduler",
			Description: "The scheduler has been in one pass since " +
				floorClockLabel(*health.PassStartedAt) + ", so no work is being started.",
			Value: floorAgoLabel(*health.PassStartedAt, now),
		})
	}
	if health.Failures > 0 {
		// The bridge's own sentence about the failed pass, not an exception this
		// client caught: it is the daemon's report of what went wrong.
		reported := strings.TrimSpace(health.LastError)
		rows = append(rows, floorHealthRow{
			Name:        "Scheduler",
			Description: fmt.Sprintf("The last %d passes failed: %s", health.Failures, reported),
			Value:       floorAgoLabel(health.LastErrorAt, now),
		})
	}
	if floorForgePaused(health.ForgePausedTil, now) {
		rows = append(rows, floorHealthRow{
			Name: "Forge",
			Description: "The forge asked the factory to slow down. " +
				"Pull requests are read again at " + floorClockLabel(health.ForgePausedTil),
			Value: "paused",
		})
	}
	if health.FailingItems > 0 {
		n := health.FailingItems
		noun := "items"
		if n == 1 {
			noun = "item"
		}
		rows = append(rows, floorHealthRow{
			Name: "Forge",
			Description: fmt.Sprintf("%d work %s can't be read from the forge. ", n, noun) +
				"The factory keeps trying",
		})
	}
	// A paused model provider: its limit holds the turns on it, not the items,
	// so the panel says which provider, until when and in the provider's words.
	// Only a pause still in force is drawn, so the row goes when the pause lifts.
	for _, pause := range health.ProviderPauses {
		if pause.Until.IsZero() || pause.Until.Year() <= 1 || !pause.Until.After(now) {
			continue
		}
		description := "Paused until " + floorLocalClockLabel(pause.Until, now)
		if reason := floorProviderLimitWords(pause.Reason); reason != "" {
			description += " — " + reason
		}
		rows = append(rows, floorHealthRow{
			Name:        floorProviderDisplayName(pause.Provider),
			Description: description,
			Value:       "paused",
		})
	}
	// A new build waiting to load. A build that refuses to start says why;
	// otherwise the person is told what holds it and how to load it now.
	if restart := health.Restart; restart != nil {
		description := ""
		if refused := strings.TrimSpace(restart.Refused); refused != "" {
			description = "The new build failed to start: " + refused
		} else {
			description = "A new build is waiting to load"
			if waitingFor := strings.TrimSpace(restart.WaitingFor); waitingFor != "" {
				description += " (waiting for: " + waitingFor + ")"
			}
			description += ". Run `marshal daemon restart` on " + host + " to load it now."
		}
		rows = append(rows, floorHealthRow{Name: "Daemon", Description: description})
	}
	return rows
}

// floorProviderDisplayName is a provider's name as a person reads it: "Ollama
// Cloud" for "ollama-cloud", and the provider's own string when it names no
// words (provider_words.dart's providerDisplayName). An external agent's
// pause name, "agent:<name>" or "agent:<name>/<model>", reads as "Claude
// agent" or "Claude agent (opus)"; an account "agent:<agent>@<account>" reads
// as "Claude agent (sam)", as the Studio reads it.
func floorProviderDisplayName(provider string) string {
	const agentPrefix = "agent:"
	if rest, ok := strings.CutPrefix(provider, agentPrefix); ok {
		agent, model, hasModel := strings.Cut(rest, "/")
		account := ""
		if name, acc, hasAccount := strings.Cut(agent, "@"); hasAccount {
			agent, account = name, acc
		}
		name := floorProviderDisplayName(agent)
		if name == "" {
			return provider
		}
		base := name + " agent"
		var detail []string
		if account != "" {
			detail = append(detail, account)
		}
		if hasModel && model != "" {
			detail = append(detail, model)
		}
		if len(detail) > 0 {
			return base + " (" + strings.Join(detail, ", ") + ")"
		}
		return base
	}
	words := strings.FieldsFunc(provider, func(r rune) bool {
		return r == '-' || r == '_' || unicode.IsSpace(r)
	})
	if len(words) == 0 {
		return provider
	}
	for i, word := range words {
		runes := []rune(word)
		words[i] = strings.ToUpper(string(runes[0])) + string(runes[1:])
	}
	return strings.Join(words, " ")
}

// floorProviderLimitWords is a provider's limit in one line, as the bridge
// carries it — `HTTP 429: {"error":"you have reached your weekly usage limit"}`:
// the status prefix is dropped, a JSON body is read down to its message, and the
// rest is clipped to a line. A body that is not JSON is shown as it came
// (provider_words.dart's providerLimitWords).
func floorProviderLimitWords(reason string) string {
	const limit = 90
	text := floorHTTPStatusPrefix.ReplaceAllString(strings.TrimSpace(reason), "")
	if strings.HasPrefix(text, "{") {
		var body map[string]json.RawMessage
		if err := json.Unmarshal([]byte(text), &body); err == nil {
			if message := floorProviderMessage(body); message != "" {
				text = message
			}
		}
	}
	text = strings.TrimSpace(strings.SplitN(text, "\n", 2)[0])
	if runes := []rune(text); len(runes) > limit {
		text = strings.TrimRight(string(runes[:limit-1]), " ") + "…"
	}
	return text
}

// floorProviderMessage is a provider's own sentence for a limit: its error's
// message, its error as a string, or its message, whichever the body carries.
func floorProviderMessage(body map[string]json.RawMessage) string {
	if raw, ok := body["error"]; ok {
		var object map[string]json.RawMessage
		if err := json.Unmarshal(raw, &object); err == nil {
			if message := floorJSONString(object["message"]); message != "" {
				return message
			}
		}
		if message := floorJSONString(raw); message != "" {
			return message
		}
	}
	return floorJSONString(body["message"])
}

// floorJSONString is a JSON string member, trimmed, or empty when it is not one.
func floorJSONString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return ""
	}
	return strings.TrimSpace(s)
}

// floorHTTPStatusPrefix is the status a provider's refusal opens with, which a
// person does not need to read twice.
var floorHTTPStatusPrefix = regexp.MustCompile(`^HTTP \d{3}:?\s*`)

// floorLocalClockLabel is when it happens on the clock of the person reading:
// "01:10" on now's own local day, with the date when it is another
// (provider_words.dart's localClockLabel).
func floorLocalClockLabel(at, now time.Time) string {
	local := at.Local()
	today := now.Local()
	clock := local.Format("15:04")
	if local.Year() == today.Year() && local.YearDay() == today.YearDay() {
		return clock
	}
	return local.Format("2006-01-02") + " " + clock
}

// floorForgePaused reports whether the forge's limit is still in force: a pause
// that has lifted is drawn as no pause at all.
func floorForgePaused(until, now time.Time) bool {
	if until.IsZero() || until.Year() <= 1 {
		return false
	}
	return until.After(now)
}

// floorSchedulerWord is the scheduler's state in the Studio's words: "Running",
// "Waiting" (start-up recovery), "Stopped", or "Unknown" for a bridge that said
// nothing — never "Running" for an answer nobody gave.
func floorSchedulerWord(health *contract.FactoryHealth) string {
	if health == nil {
		return "Unknown"
	}
	switch health.Scheduler {
	case "running":
		return "Running"
	case "waiting":
		return "Waiting"
	case "stopped":
		return "Stopped"
	}
	return "Unknown"
}

// floorLastPassWords is when the scheduler last completed a pass that did not
// fail, and how long ago that was: "no pass yet" when none has, because a
// factory that has not finished a pass is not a factory that just passed.
func floorLastPassWords(health *contract.FactoryHealth, now time.Time) string {
	if health == nil || health.LastPassAt.IsZero() || health.LastPassAt.Year() <= 1 {
		return "no pass yet"
	}
	at := health.LastPassAt
	return floorClockLabel(at) + " · " + floorAgoLabel(at, now)
}

// floorLanesWords is the host's lane setting and how many orders hold a lane
// now: "2 of 8", or "–" when the queue has not been read.
func floorLanesWords(queue *contract.FactoryQueueStatus) string {
	if queue == nil || queue.Lanes <= 0 {
		return "–"
	}
	return fmt.Sprintf("%d of %d", queue.Held, queue.Lanes)
}

// floorAgoLabel is when at was, as an age: "8m ago", "just now", or empty when
// the bridge never said.
func floorAgoLabel(at, now time.Time) string {
	if at.IsZero() || at.Year() <= 1 {
		return ""
	}
	if now.Sub(at) < time.Minute {
		return "just now"
	}
	return floorDurationLabel(now.Sub(at)) + " ago"
}
