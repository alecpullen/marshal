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
	"fmt"
	"strings"
	"time"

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
	return rows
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
