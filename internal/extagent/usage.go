package extagent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/llm/schema"
)

// TurnReport is one turn's use of the agent, for the session's metrics.
type TurnReport struct {
	StartedAt time.Time
	Duration  time.Duration
	// Model is the model that used the most tokens, as the agent names it, or
	// the session's model option when the agent named none.
	Model string
	// PromptTokens counts the whole prompt, cached tokens included, as
	// Marshal's own turns count it.
	PromptTokens, CompletionTokens, CacheReadTokens, CacheWriteTokens int
	// Known is false when the agent reported no counts for the turn.
	Known bool
	// Outcome is "answered", "cancelled" or "failed".
	Outcome string
	// Driver is the factory step the turn ran for, zero for a person's turn.
	Driver acpwire.UsageDriver
}

// agentUsage is the usage object a prompt answer carries, as the agent wrote
// it. inputTokens leaves the cached tokens out.
type agentUsage struct {
	InputTokens       int `json:"inputTokens"`
	OutputTokens      int `json:"outputTokens"`
	CachedReadTokens  int `json:"cachedReadTokens"`
	CachedWriteTokens int `json:"cachedWriteTokens"`
}

// modelUsageRow is one row of _meta.quota.model_usage: one model's use of the
// turn, its subagents included.
type modelUsageRow struct {
	Model      string `json:"model"`
	TokenCount struct {
		InputTokens       int `json:"inputTokens"`
		OutputTokens      int `json:"outputTokens"`
		CachedInputTokens int `json:"cachedInputTokens"`
		CachedWriteTokens int `json:"cachedWriteTokens"`
	} `json:"token_count"`
}

// promptUsage is the token counts one prompt answer reported. hasUsage and
// hasModelUsage tell a missing or unreadable part from a reported zero.
type promptUsage struct {
	usage         agentUsage
	hasUsage      bool
	modelUsage    []modelUsageRow
	hasModelUsage bool
}

// decodePromptUsage reads the usage object and the model_usage rows a prompt
// answer carried. A part that is missing or does not decode is treated as not
// reported: nothing here fails a turn.
func decodePromptUsage(rawUsage, rawModelUsage json.RawMessage) promptUsage {
	var out promptUsage
	if usageReported(rawUsage) {
		if err := json.Unmarshal(rawUsage, &out.usage); err == nil {
			out.hasUsage = true
		}
	}
	if len(rawModelUsage) > 0 {
		if err := json.Unmarshal(rawModelUsage, &out.modelUsage); err == nil && len(out.modelUsage) > 0 {
			out.hasModelUsage = true
		}
	}
	return out
}

// usageReported reports whether the answer's usage part is an object carrying
// at least one token count. JSON null — which an adapter writes when it has
// nothing to report — and an empty object are both "not reported": unmarshalling
// null into a struct would otherwise leave a zeroed value and read as a known zero.
func usageReported(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return false
	}
	for _, key := range []string{"inputTokens", "outputTokens", "cachedReadTokens", "cachedWriteTokens"} {
		if v, ok := fields[key]; ok && !bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			return true
		}
	}
	return false
}

// modelUsageOf reads the model_usage rows out of an answer's _meta: nil when
// the part is missing or does not have that shape.
func modelUsageOf(rawMeta json.RawMessage) json.RawMessage {
	if len(rawMeta) == 0 {
		return nil
	}
	var meta struct {
		Quota struct {
			ModelUsage json.RawMessage `json:"model_usage"`
		} `json:"quota"`
	}
	if err := json.Unmarshal(rawMeta, &meta); err != nil {
		return nil
	}
	return meta.Quota.ModelUsage
}

// turnCounts is usage as Marshal's own turns count it, with the model that
// used the most tokens.
type turnCounts struct {
	model                                     string
	prompt, completion, cacheRead, cacheWrite int
	known                                     bool
	bestTotal                                 int
}

// counts turns the reported usage into the counts a metrics row holds. The
// model_usage rows are the fuller total when there are any (they include
// subagents), and the answer's usage object is used otherwise.
func (u promptUsage) counts() turnCounts {
	var c turnCounts
	if u.hasModelUsage {
		for _, row := range u.modelUsage {
			input, output := row.TokenCount.InputTokens, row.TokenCount.OutputTokens
			cachedRead, cachedWrite := row.TokenCount.CachedInputTokens, row.TokenCount.CachedWriteTokens
			total := input + output + cachedRead + cachedWrite
			if !c.known || total > c.bestTotal {
				c.model, c.bestTotal = row.Model, total
			}
			c.prompt += input + cachedRead + cachedWrite
			c.completion += output
			c.cacheRead += cachedRead
			c.cacheWrite += cachedWrite
			c.known = true
		}
		return c
	}
	if u.hasUsage {
		c.prompt = u.usage.InputTokens + u.usage.CachedReadTokens + u.usage.CachedWriteTokens
		c.completion = u.usage.OutputTokens
		c.cacheRead = u.usage.CachedReadTokens
		c.cacheWrite = u.usage.CachedWriteTokens
		c.known = true
	}
	return c
}

// outcomeWord is the turn outcome as the metrics row names it.
func outcomeWord(o turnOutcome) string {
	switch o {
	case turnEnded:
		return "answered"
	case turnCancelled:
		return "cancelled"
	}
	return "failed"
}

// ErrUsage is an agent whose program did not report plan usage in a form
// Marshal knows.
var ErrUsage = errors.New("external agent: plan usage was not reported")

// claudeUsageMaxBytes is the most a usage answer may be read: one MiB.
const claudeUsageMaxBytes = 1 << 20

// claudeUsageArgs are the arguments that make Claude Code answer control
// requests without starting a turn.
var claudeUsageArgs = []string{
	"-p",
	"--input-format", "stream-json",
	"--output-format", "stream-json",
	"--verbose",
	"--setting-sources", "",
	"--no-session-persistence",
}

// claudeUsageRequests are the two control requests sent to the program: an
// initialize, then the usage ask. The second's id is the one its answer
// carries.
const (
	claudeInitializeRequest = `{"type":"control_request","request_id":"1","request":{"subtype":"initialize"}}`
	claudeGetUsageRequest   = `{"type":"control_request","request_id":"2","request":{"subtype":"get_usage","skip_behaviors":true}}`
	claudeUsageRequestID    = "2"
)

// usageKillGrace is how long a program the context ended may take before its
// group is killed.
const usageKillGrace = 200 * time.Millisecond

// ReadUsage asks the agent's own program for its account's plan usage. It
// sends no message, runs in dir and ends the program before it returns. It
// answers nil and no error for an agent that reports none and for an account
// without plan limits.
func ReadUsage(ctx context.Context, name string, cfg config.ExternalAgentConfig, dir string) (*schema.UsageReading, error) {
	known, ok := CatalogFor(cfg.Command)
	if !ok || known.Usage == "" {
		return nil, nil
	}
	switch known.Usage {
	case "claude":
		return readClaudeUsage(ctx, name, known, cfg, dir)
	case "antigravity":
		return readAntigravityUsage(ctx, name, known, cfg, dir)
	default:
		return nil, nil
	}
}

// readClaudeUsage starts Claude Code, asks for its usage, and ends it.
func readClaudeUsage(ctx context.Context, name string, known Known, cfg config.ExternalAgentConfig, dir string) (*schema.UsageReading, error) {
	title := cfg.Title(name)
	if cfg.Program == "" && known.Program != "" {
		cfg.Program = known.Program
	}
	program, err := ResolveProgram(cfg, title)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUsage, err)
	}

	env := usageEnvironment(cfg)
	if dir == "" {
		dir = "."
	}
	cmd, stdinW, stdoutR, exited, err := startUsageProgram(program, claudeUsageArgs, env, dir, title)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUsage, err)
	}

	// The program answers two control requests; the second is the usage ask.
	// Other messages are ignored.
	type usageReply struct {
		payload json.RawMessage
		err     error
	}
	replies := make(chan usageReply, 1)
	go func() {
		scanner := bufio.NewScanner(io.LimitReader(stdoutR, claudeUsageMaxBytes))
		scanner.Buffer(make([]byte, 64*1024), claudeUsageMaxBytes)
		for scanner.Scan() {
			var message struct {
				Type     string `json:"type"`
				Response struct {
					Subtype   string          `json:"subtype"`
					RequestID string          `json:"request_id"`
					Response  json.RawMessage `json:"response"`
					Error     string          `json:"error"`
				} `json:"response"`
			}
			if err := json.Unmarshal(scanner.Bytes(), &message); err != nil {
				continue
			}
			if message.Type != "control_response" || message.Response.RequestID != claudeUsageRequestID {
				continue
			}
			switch message.Response.Subtype {
			case "success":
				replies <- usageReply{payload: message.Response.Response}
			case "error":
				cause := message.Response.Error
				if cause == "" {
					cause = "the program refused the ask"
				}
				slog.Default().Debug("extagent: plan usage was refused", "agent", title, "cause", cause)
				replies <- usageReply{err: fmt.Errorf("%w: %s", ErrUsage, cause)}
			default:
				slog.Default().Debug("extagent: plan usage answer had an unknown subtype",
					"agent", title, "subtype", message.Response.Subtype)
				replies <- usageReply{err: fmt.Errorf("%w: unknown answer subtype", ErrUsage)}
			}
			return
		}
		if err := scanner.Err(); err != nil {
			slog.Default().Debug("extagent: plan usage answer could not be read", "agent", title, "error", err)
			replies <- usageReply{err: fmt.Errorf("%w: %v", ErrUsage, err)}
			return
		}
		slog.Default().Debug("extagent: plan usage program ended before answering", "agent", title)
		replies <- usageReply{err: fmt.Errorf("%w: the program ended before answering", ErrUsage)}
	}()

	requests := claudeInitializeRequest + "\n" + claudeGetUsageRequest + "\n"
	if _, err := io.WriteString(stdinW, requests); err != nil {
		slog.Default().Debug("extagent: plan usage requests could not be sent", "agent", title, "error", err)
		endUsageProgram(cmd, stdinW, stdoutR, exited, true)
		return nil, fmt.Errorf("%w: %v", ErrUsage, err)
	}

	var reply usageReply
	select {
	case reply = <-replies:
	case <-ctx.Done():
		slog.Default().Debug("extagent: plan usage ask ended with its context", "agent", title, "error", ctx.Err())
		endUsageProgram(cmd, stdinW, stdoutR, exited, true)
		return nil, fmt.Errorf("%w: %w", ErrUsage, ctx.Err())
	}

	endUsageProgram(cmd, stdinW, stdoutR, exited, false)
	if reply.err != nil {
		return nil, reply.err
	}
	reading, err := claudeUsage(reply.payload, time.Now())
	if err != nil {
		slog.Default().Debug("extagent: plan usage answer was not understood", "agent", title, "error", err)
		return nil, err
	}
	if reading != nil {
		reading.Provider = "agent:" + name
	}
	return reading, nil
}

// usageEnvironment is the program's environment: Environment's, without the
// variables Claude Code sets for itself unless the entry sets them.
func usageEnvironment(cfg config.ExternalAgentConfig) []string {
	env := Environment(cfg, os.LookupEnv)
	filtered := make([]string, 0, len(env))
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(name, "CLAUDE_CODE_") {
			if _, set := cfg.Env[name]; !set {
				continue
			}
		}
		filtered = append(filtered, entry)
	}
	return filtered
}

// startUsageProgram starts program in dir in a process group of its own, with
// pipes this process holds. exited is closed when the program has been reaped.
func startUsageProgram(program string, args, env []string, dir, title string) (*exec.Cmd, *os.File, *os.File, chan struct{}, error) {
	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("%s could not be started: %w", title, err)
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		closeAll(stdinR, stdinW)
		return nil, nil, nil, nil, fmt.Errorf("%s could not be started: %w", title, err)
	}

	cmd := exec.Command(program, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdin = stdinR
	cmd.Stdout = stdoutW
	cmd.Stderr = io.Discard
	setProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		closeAll(stdinR, stdinW, stdoutR, stdoutW)
		return nil, nil, nil, nil, fmt.Errorf("%s could not be started: %w", title, err)
	}
	closeAll(stdinR, stdoutW)

	exited := make(chan struct{})
	go func() {
		defer close(exited)
		_ = cmd.Wait()
	}()
	return cmd, stdinW, stdoutR, exited, nil
}

// endUsageProgram closes the program's input and ends it, with everything it
// started. force skips the wait for a clean end; it is for a caller that has
// already run out of time.
func endUsageProgram(cmd *exec.Cmd, stdin *os.File, stdout *os.File, exited <-chan struct{}, force bool) {
	_ = stdin.Close()
	waited := func(d time.Duration) bool {
		select {
		case <-exited:
			return true
		case <-time.After(d):
			return false
		}
	}
	select {
	case <-exited:
	default:
		if force {
			_ = terminateGroup(cmd)
			if !waited(usageKillGrace) {
				_ = killGroup(cmd)
				<-exited
			}
		} else if !waited(grace) {
			_ = terminateGroup(cmd)
			if !waited(grace) {
				_ = killGroup(cmd)
				<-exited
			}
		}
	}
	_ = stdout.Close()
}

// claudeUsagePayload is the shape of a get_usage answer's payload.
type claudeUsagePayload struct {
	SubscriptionType    string `json:"subscription_type"`
	RateLimitsAvailable *bool  `json:"rate_limits_available"`
	RateLimits          *struct {
		FiveHour       *claudeUsageWindow `json:"five_hour"`
		SevenDay       *claudeUsageWindow `json:"seven_day"`
		SevenDayOpus   *claudeUsageWindow `json:"seven_day_opus"`
		SevenDaySonnet *claudeUsageWindow `json:"seven_day_sonnet"`
	} `json:"rate_limits"`
}

// claudeUsageWindow is one rate-limit window as Claude Code reports it.
type claudeUsageWindow struct {
	Utilization        *float64 `json:"utilization"`
	UtilizationPrecise *float64 `json:"utilization_precise"`
	ResetsAt           string   `json:"resets_at"`
}

// claudeUsage reads the payload of a get_usage answer. It is pure.
func claudeUsage(payload json.RawMessage, now time.Time) (*schema.UsageReading, error) {
	if len(payload) == 0 || string(payload) == "null" {
		return nil, fmt.Errorf("%w: the answer carried no usage", ErrUsage)
	}
	var body claudeUsagePayload
	if err := json.Unmarshal(payload, &body); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUsage, err)
	}
	if body.RateLimitsAvailable == nil {
		return nil, fmt.Errorf("%w: the answer did not say whether limits are available", ErrUsage)
	}
	if !*body.RateLimitsAvailable {
		return nil, nil
	}
	if body.RateLimits == nil {
		return nil, fmt.Errorf("%w: limits are available but none were reported", ErrUsage)
	}
	reading := &schema.UsageReading{
		Plan:       body.SubscriptionType,
		ObservedAt: now,
		Source:     schema.UsageSourcePoll,
	}
	for _, entry := range []struct {
		label  string
		window *claudeUsageWindow
	}{
		{"5 hours", body.RateLimits.FiveHour},
		{"week", body.RateLimits.SevenDay},
		{"week, Opus", body.RateLimits.SevenDayOpus},
		{"week, Sonnet", body.RateLimits.SevenDaySonnet},
	} {
		if entry.window == nil || (entry.window.Utilization == nil && entry.window.UtilizationPrecise == nil) {
			continue
		}
		used := entry.window.UtilizationPrecise
		if used == nil {
			used = entry.window.Utilization
		}
		window := schema.UsageWindow{Label: entry.label, Used: *used / 100}
		if entry.window.Utilization != nil && *entry.window.Utilization >= 100 {
			limited := true
			window.Limited = &limited
		}
		if entry.window.ResetsAt != "" {
			resets, err := time.Parse(time.RFC3339, entry.window.ResetsAt)
			if err != nil {
				return nil, fmt.Errorf("%w: %s reset time: %v", ErrUsage, entry.label, err)
			}
			window.ResetsAt = &resets
		}
		reading.Windows = append(reading.Windows, window)
	}
	if len(reading.Windows) == 0 {
		return nil, fmt.Errorf("%w: limits are available but no window was reported", ErrUsage)
	}
	return reading, nil
}
