package extagent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/llm/schema"
)

// antigravityUsageArgs are the arguments that ask Antigravity's program for its
// account's plan usage, as JSON, without starting a turn.
var antigravityUsageArgs = []string{"usage", "--output-format", "json"}

// antigravityUsagePayload is the part of `agy usage --output-format json` that
// Marshal reads.
type antigravityUsagePayload struct {
	Status  string `json:"status"`
	Command struct {
		Name string `json:"name"`
		Data struct {
			Groups []antigravityUsageGroup `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

type antigravityUsageGroup struct {
	Name    string                   `json:"name"`
	Buckets []antigravityUsageBucket `json:"buckets"`
}

type antigravityUsageBucket struct {
	ID                string   `json:"id"`
	Window            string   `json:"window"`
	RemainingFraction *float64 `json:"remaining_fraction"`
	ResetTime         string   `json:"reset_time"`
}

// antigravityUsageGroups are the quota groups Marshal reads, in the order their
// windows are reported, with the bucket-id prefix that belongs to each.
var antigravityUsageGroups = []struct {
	name   string
	prefix string
}{
	{name: "Gemini Models", prefix: "gemini-"},
	{name: "Claude and GPT models", prefix: "3p-"},
}

// antigravityUsageWindows are the windows Marshal reads within a group, in
// order, with the word each adds to the group's label.
var antigravityUsageWindows = []struct {
	window string
	label  string
}{
	{window: "5h", label: "5 hours"},
	{window: "weekly", label: "week"},
}

// antigravityUsage reads the answer of `agy usage --output-format json`. It is
// pure.
func antigravityUsage(payload []byte, now time.Time) (*schema.UsageReading, error) {
	if len(payload) == 0 {
		return nil, fmt.Errorf("%w: the answer carried no usage", ErrUsage)
	}
	var body antigravityUsagePayload
	if err := json.Unmarshal(payload, &body); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUsage, err)
	}
	if body.Status != "SUCCESS" {
		return nil, fmt.Errorf("%w: the answer reported status %q", ErrUsage, body.Status)
	}
	reading := &schema.UsageReading{
		ObservedAt: now,
		Source:     schema.UsageSourcePoll,
	}
	for _, known := range antigravityUsageGroups {
		labelSuffix := ""
		if known.prefix == "3p-" {
			labelSuffix = ", Claude and GPT"
		}
		var group *antigravityUsageGroup
		for i := range body.Command.Data.Groups {
			if body.Command.Data.Groups[i].Name == known.name {
				group = &body.Command.Data.Groups[i]
				break
			}
		}
		if group == nil {
			continue
		}
		knownWindow := make(map[string]bool, len(antigravityUsageWindows))
		for _, window := range antigravityUsageWindows {
			knownWindow[window.window] = true
		}
		byWindow := make(map[string]*antigravityUsageBucket, len(antigravityUsageWindows))
		for i := range group.Buckets {
			candidate := &group.Buckets[i]
			if !strings.HasPrefix(candidate.ID, known.prefix) {
				slog.Default().Debug("extagent: Antigravity usage bucket belongs to no known group",
					"group", group.Name, "id", candidate.ID)
				continue
			}
			if !knownWindow[candidate.Window] {
				slog.Default().Debug("extagent: Antigravity usage bucket has an unknown window",
					"group", group.Name, "id", candidate.ID, "window", candidate.Window)
				continue
			}
			if _, seen := byWindow[candidate.Window]; !seen {
				byWindow[candidate.Window] = candidate
			}
		}
		for _, window := range antigravityUsageWindows {
			bucket := byWindow[window.window]
			if bucket == nil || bucket.RemainingFraction == nil {
				continue
			}
			used := 1 - *bucket.RemainingFraction
			if used < 0 {
				used = 0
			}
			if used > 1 {
				used = 1
			}
			entry := schema.UsageWindow{
				Label: window.label + labelSuffix,
				Used:  used,
			}
			if *bucket.RemainingFraction == 0 {
				limited := true
				entry.Limited = &limited
			}
			if bucket.ResetTime != "" {
				reset, err := time.Parse(time.RFC3339, bucket.ResetTime)
				if err != nil {
					return nil, fmt.Errorf("%w: %s reset time: %v", ErrUsage, entry.Label, err)
				}
				entry.ResetsAt = &reset
			}
			reading.Windows = append(reading.Windows, entry)
		}
	}
	// Log unknown groups, which none of the known groups matched.
	for _, group := range body.Command.Data.Groups {
		knownGroup := false
		for _, known := range antigravityUsageGroups {
			if group.Name == known.name {
				knownGroup = true
				break
			}
		}
		if !knownGroup {
			slog.Default().Debug("extagent: Antigravity usage group is not known", "group", group.Name)
		}
	}
	if len(reading.Windows) == 0 {
		return nil, fmt.Errorf("%w: no window was reported", ErrUsage)
	}
	return reading, nil
}

// readAntigravityUsage runs `agy usage --output-format json` in the agent's own
// folder and reads the answer.
func readAntigravityUsage(ctx context.Context, name string, known Known, cfg config.ExternalAgentConfig, dir string) (*schema.UsageReading, error) {
	title := cfg.Title(name)
	if err := PrepareFolder(cfg); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUsage, err)
	}
	program := cfg.Command
	if program == "" {
		program = known.Command
	}
	env := usageEnvironment(cfg)
	// The agent keeps its sign-in under its own folder: HOME is the folder the
	// entry gave it, which is the parent of .gemini.
	if cfg.Dir != "" {
		filtered := make([]string, 0, len(env)+1)
		for _, entry := range env {
			variable, _, _ := strings.Cut(entry, "=")
			if variable == "HOME" {
				continue
			}
			filtered = append(filtered, entry)
		}
		env = append(filtered, "HOME="+cfg.Dir)
	}
	if dir == "" {
		dir = "."
	}
	cmd, stdinW, stdoutR, exited, err := startUsageProgram(program, antigravityUsageArgs, env, dir, title)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUsage, err)
	}
	// The usage ask reads no input: closing it tells the program to do its
	// work and end.
	_ = stdinW.Close()

	type readResult struct {
		payload []byte
		err     error
	}
	read := make(chan readResult, 1)
	go func() {
		data, err := io.ReadAll(io.LimitReader(stdoutR, claudeUsageMaxBytes))
		read <- readResult{payload: data, err: err}
	}()

	select {
	case got := <-read:
		endUsageProgram(cmd, stdinW, stdoutR, exited, false)
		if got.err != nil {
			return nil, fmt.Errorf("%w: %v", ErrUsage, got.err)
		}
		reading, err := antigravityUsage(got.payload, time.Now())
		if err != nil {
			slog.Default().Debug("extagent: plan usage answer was not understood", "agent", title, "error", err)
			return nil, err
		}
		if reading != nil {
			reading.Provider = "agent:" + name
		}
		return reading, nil
	case <-ctx.Done():
		slog.Default().Debug("extagent: plan usage ask ended with its context", "agent", title, "error", ctx.Err())
		endUsageProgram(cmd, stdinW, stdoutR, exited, true)
		return nil, fmt.Errorf("%w: %w", ErrUsage, ctx.Err())
	}
}
