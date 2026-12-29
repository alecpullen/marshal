package agent

import (
	"strings"
	"time"
)

type TaskStatus string

const (
	TaskStatusPending   TaskStatus = "pending"
	TaskStatusPlanning  TaskStatus = "planning"
	TaskStatusExecuting TaskStatus = "executing"
	TaskStatusCompleted TaskStatus = "completed"
	TaskStatusFailed    TaskStatus = "failed"
	TaskStatusBlocked   TaskStatus = "blocked"
)

type TaskClass string

const (
	ClassQuestion TaskClass = "question"
	ClassEdit     TaskClass = "edit"
	ClassCommand  TaskClass = "command"
)

// Task represents one user-goal turn driven by Runner.Run. Runner mutates
// it as the loop progresses so callers can inspect what the agent decided
// without re-parsing the message transcript.
type Task struct {
	Goal           string
	Class          TaskClass
	Status         TaskStatus
	Plan           []string
	Summary        string
	StartedAt      time.Time
	SalvagedReason string // non-empty when the final answer was forced under budget pressure
	// Warnings carries hook warnings and unmet requests preserved on an
	// accepted answer.
	Warnings []string
}

func NewTask(goal string, startedAt time.Time) *Task {
	return &Task{
		Goal:      goal,
		Status:    TaskStatusPending,
		StartedAt: startedAt,
	}
}

// splitPlanLines turns the model's free-text planning response into
// individual non-blank, trimmed lines for storage on Task.Plan.
func splitPlanLines(text string) []string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}
