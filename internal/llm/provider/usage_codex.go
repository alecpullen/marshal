package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/llm/schema"
	"marshal/internal/oauth"
)

// The ChatGPT plan usage endpoint (docs/chatgpt-usage/feature-spec.md). It is
// not a published API: the path and the answer's fields were taken from
// OpenAI's own Codex client. Only chatgpt.com is asked, and only an
// openai_codex provider over https.
const (
	// codexUsageHost is the only host the sign-in is sent to.
	codexUsageHost = "chatgpt.com"
	// codexUsagePath is the endpoint's path, appended to the base URL.
	codexUsagePath = "/wham/usage"
)

// codexUsageReader is the polled reader for the ChatGPT subscription. It uses
// the stored sign-in instead of an API key and sends the same identifying
// headers the Codex client sends.
var codexUsageReader = usageReader{
	polls:      pollsCodex,
	path:       codexUsagePath,
	read:       codexUsageReading,
	credential: codexUsageCredential,
	prepare:    prepareCodexUsage,
}

// pollsCodex reports whether pc is an openai_codex provider whose base URL is
// ChatGPT over https. Any other scheme, host, subdomain or provider type has
// no reader, so the sign-in cannot travel to it.
func pollsCodex(pc config.ProviderConfig) bool {
	if pc.Type != "openai_codex" {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(pc.BaseURL))
	if err != nil {
		return false
	}
	return u.Scheme == "https" && u.Hostname() == codexUsageHost
}

// codexUsageCredential resolves the bearer for ChatGPT from the stored
// sign-in. It uses the engine's normal token source, which renews an expired
// token; the caller's cancellation is not carried into the renewal, because
// cancelling one half way can lose a refresh token the server has already
// replaced. It never forces a renewal and never removes the sign-in.
func codexUsageCredential(ctx context.Context, name string, auth AuthResolver) (string, error) {
	if auth == nil {
		return "", errors.New("no sign-in resolver for its usage")
	}
	engine, err := auth.CodexOAuthEngine(name)
	if err != nil {
		return "", err
	}
	token, err := engine.TokenSource(context.WithoutCancel(ctx))
	if err != nil {
		var required *oauth.ErrAuthRequired
		if errors.As(err, &required) {
			return "", errors.New("sign in again to read its usage")
		}
		return "", err
	}
	return token, nil
}

// prepareCodexUsage adds the headers ChatGPT needs beyond the bearer: the
// originator, and the account id the access token carries when it has one.
func prepareCodexUsage(req *http.Request, credential string) {
	req.Header.Set(codexOriginatorHeader, codexOriginator)
	if acct := accountIDFromAccessToken(credential); acct != "" {
		req.Header.Set(codexAccountIDHeader, acct)
	}
}

// codexUsageReading turns one /wham/usage body into a reading. Each window is
// read on its own: a field that is absent, of the wrong type, or in a shape
// this build does not know makes that window absent, never the whole answer an
// error. An answer with no window at all is nil, which the poller reports.
func codexUsageReading(name string, body io.Reader, observedAt time.Time) (*schema.UsageReading, error) {
	var root map[string]json.RawMessage
	if err := json.NewDecoder(body).Decode(&root); err != nil {
		return nil, fmt.Errorf("usage answer: %w", err)
	}

	reading := &schema.UsageReading{
		Provider:   name,
		ObservedAt: observedAt,
		Source:     schema.UsageSourcePoll,
	}
	if raw, ok := root["plan_type"]; ok {
		var plan string
		if err := json.Unmarshal(raw, &plan); err == nil {
			reading.Plan = plan
		}
	}

	if limit := objectField(root, "rate_limit"); limit != nil {
		for _, field := range []string{"primary_window", "secondary_window"} {
			part := objectField(limit, field)
			if part == nil {
				continue
			}
			percent, ok := numberField(part, "used_percent")
			if !ok {
				continue
			}
			seconds, ok := numberField(part, "limit_window_seconds")
			if !ok || seconds <= 0 {
				continue
			}
			minutes := int(math.Ceil(seconds / 60))
			window := schema.UsageWindow{
				Label: usageWindowLabel(minutes),
				Used:  clampUsed(percent / 100),
			}
			if at, ok := numberField(part, "reset_at"); ok && at > 0 {
				reset := time.Unix(int64(at), 0).UTC()
				window.ResetsAt = &reset
			} else if after, ok := numberField(part, "reset_after_seconds"); ok && after > 0 {
				reset := observedAt.Add(time.Duration(after) * time.Second)
				window.ResetsAt = &reset
			}
			reading.Windows = append(reading.Windows, window)
		}
	}
	if len(reading.Windows) == 0 {
		return nil, nil
	}
	return reading, nil
}
