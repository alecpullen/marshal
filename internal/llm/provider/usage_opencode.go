package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/llm/schema"
)

// The OpenCode Go usage endpoint (opencode-go usage design §2). The same body
// answers on /zen/go/v1/usage and /inference/go/v1/usage, so the reader
// appends its path to whatever base URL the provider was configured with.
const (
	// opencodeHost is the only host a Go reading is read from. Plain Zen
	// shares the host and openscale.so shares model IDs, but neither answers
	// this endpoint.
	opencodeHost = "opencode.ai"
	// opencodeGoUsagePath is the endpoint's path, appended to the base URL.
	opencodeGoUsagePath = "/usage"
	// opencodeGoPathMarker is what the base URL's path must hold: the
	// template's /zen/go/ and the documented /inference/go/ both do, and
	// plain Zen's /zen/v1 does not.
	opencodeGoPathMarker = "/go/"
)

// The statuses an opencode-go window reports (design §3). No other provider
// reports one.
const (
	opencodeStatusOK          = "ok"
	opencodeStatusRateLimited = "rate-limited"
)

// opencodeGoReader is the polled reader for an OpenCode Go provider.
var opencodeGoReader = usageReader{polls: pollsOpencodeGo, path: opencodeGoUsagePath, read: opencodeGoReading}

// pollsOpencodeGo reports whether pc is an openai_compatible provider
// pointed at OpenCode Go: the host is opencode.ai's (or a subdomain) and the
// path holds /go/. Recognition is by base URL and never by provider name,
// because the connect flow lets a person rename a provider and point it
// anywhere.
func pollsOpencodeGo(pc config.ProviderConfig) bool {
	if kind := strings.TrimSpace(pc.Type); kind != "" && kind != "openai_compatible" {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(pc.BaseURL))
	if err != nil {
		return false
	}
	host := u.Hostname()
	if host != opencodeHost && !strings.HasSuffix(host, "."+opencodeHost) {
		return false
	}
	return strings.Contains(u.Path, opencodeGoPathMarker)
}

// opencodeGoReading turns one /usage body into a reading: rolling, weekly
// and monthly, in that order, each read on its own. A window that is absent,
// not an object, or carries a field of the wrong type is that window absent,
// never the whole answer an error. An answer with no window at all is nil,
// which the poller reports as an answer that carried no window.
func opencodeGoReading(name string, body io.Reader, observedAt time.Time) (*schema.UsageReading, error) {
	var root map[string]json.RawMessage
	if err := json.NewDecoder(body).Decode(&root); err != nil {
		return nil, fmt.Errorf("usage answer: %w", err)
	}
	usage := objectField(root, "usage")
	if usage == nil {
		return nil, nil
	}

	reading := &schema.UsageReading{
		Provider:   name,
		ObservedAt: observedAt,
		Source:     schema.UsageSourcePoll,
	}
	windows := []struct{ field, label string }{
		{"rolling", usageLabelSession},
		{"weekly", usageLabelWeek},
		{"monthly", usageLabelMonth},
	}
	for _, w := range windows {
		part := objectField(usage, w.field)
		if part == nil {
			continue
		}
		percent, ok := numberField(part, "percent")
		if !ok {
			continue
		}
		window := schema.UsageWindow{
			Label:   w.label,
			Used:    clampUsed(percent / 100),
			Limited: opencodeLimited(part),
		}
		if at, ok := timeField(part, "resetsAt"); ok {
			window.ResetsAt = &at
		}
		reading.Windows = append(reading.Windows, window)
	}
	if len(reading.Windows) == 0 {
		return nil, nil
	}
	return reading, nil
}

// opencodeLimited reads a window's status as the provider's own answer: true
// for its rate-limited, false for its ok, and nil for an absent status or one
// this build does not know. No window's Limited is derived from Used.
func opencodeLimited(part map[string]json.RawMessage) *bool {
	raw, ok := part["status"]
	if !ok {
		return nil
	}
	var status string
	if err := json.Unmarshal(raw, &status); err != nil {
		return nil
	}
	switch strings.TrimSpace(status) {
	case opencodeStatusOK:
		notLimited := false
		return &notLimited
	case opencodeStatusRateLimited:
		limited := true
		return &limited
	}
	return nil
}
