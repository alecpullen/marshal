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

// The Ollama Cloud balance endpoint (subscription usage design findings 5, 7
// and 10). It takes the provider's own key and no parameters, allows 10
// requests a minute per user across every key and device, and suggests about
// one poll a minute. A 429 carries Retry-After in seconds.
const (
	// ollamaCloudHost is the only host a polled reading is read from: a local
	// Ollama daemon publishes no plan, and this endpoint is not part of its API.
	ollamaCloudHost = "ollama.com"
	// ollamaBalancePath is the endpoint's path, appended to the base URL.
	ollamaBalancePath = "/api/balance"
)

// The labels a reading's windows and balances carry. A label names what the
// provider reported, never a Marshal invention.
const (
	usageLabelIncluded  = "included"
	usageLabelPurchased = "purchased"
	usageLabelMonth     = "month"
	usageLabelSession   = "5 hours"
	usageLabelWeek      = "week"
)

// ollamaCloudReader is the polled reader for an Ollama Cloud provider: its
// base URL is ollama.com's, and its reading is the balance endpoint's.
var ollamaCloudReader = usageReader{polls: pollsOllamaCloud, path: ollamaBalancePath, read: ollamaReading}

// pollsOllamaCloud reports whether pc is an ollama-type provider served by
// ollama.com itself: a local Ollama daemon publishes no plan, and the
// balance endpoint is not part of its API.
func pollsOllamaCloud(pc config.ProviderConfig) bool {
	if pc.Type != "ollama" {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(pc.BaseURL))
	if err != nil {
		return false
	}
	return u.Hostname() == ollamaCloudHost
}

// ollamaReading turns one /api/balance body into a reading. Each part is read
// on its own: a field that is absent, of the wrong type, or in a shape this
// build does not know makes that part absent, never the whole answer an error.
func ollamaReading(name string, body io.Reader, observedAt time.Time) (*schema.UsageReading, error) {
	var root map[string]json.RawMessage
	if err := json.NewDecoder(body).Decode(&root); err != nil {
		return nil, fmt.Errorf("balance answer: %w", err)
	}

	reading := &schema.UsageReading{
		Provider:   name,
		ObservedAt: observedAt,
		Source:     schema.UsageSourcePoll,
	}

	if included := objectField(root, "included"); included != nil {
		// The current shape: a monthly allowance with what is left of it.
		if balance, ok := numberField(included, "balance_usd"); ok {
			reading.Balances = append(reading.Balances, schema.UsageBalance{
				Label:     usageLabelIncluded,
				Remaining: balance,
				Allowance: optionalNumber(included, "allowance_usd"),
				Currency:  usageCurrency,
			})
			if allowance, ok := numberField(included, "allowance_usd"); ok && allowance > 0 {
				// A monthly allowance with a balance is also a window, so
				// anything reasoning about limits reads windows alone.
				window := schema.UsageWindow{
					Label: usageLabelMonth,
					Used:  clampUsed(1 - balance/allowance),
				}
				if period := objectField(included, "period"); period != nil {
					if until, ok := timeField(period, "until"); ok {
						window.ResetsAt = &until
					}
				}
				reading.Windows = append(reading.Windows, window)
			}
		}
		// The legacy shape: a session and a weekly percentage still remaining.
		legacy := []struct{ field, label string }{
			{"session", usageLabelSession},
			{"weekly", usageLabelWeek},
		}
		for _, l := range legacy {
			limits := objectField(included, l.field)
			if limits == nil {
				continue
			}
			remaining, ok := numberField(limits, "remaining_percent")
			if !ok {
				continue
			}
			window := schema.UsageWindow{
				Label: l.label,
				Used:  clampUsed(1 - remaining/100),
			}
			if at, ok := timeField(limits, "resets_at"); ok {
				window.ResetsAt = &at
			}
			reading.Windows = append(reading.Windows, window)
		}
	}

	if purchased := objectField(root, "purchased"); purchased != nil {
		if balance, ok := numberField(purchased, "balance_usd"); ok {
			reading.Balances = append(reading.Balances, schema.UsageBalance{
				Label:     usageLabelPurchased,
				Remaining: balance,
				Currency:  usageCurrency,
			})
		}
	}

	if len(reading.Windows) == 0 && len(reading.Balances) == 0 {
		return nil, nil
	}
	return reading, nil
}

// objectField decodes one field as an object, or nil when it is absent or not
// one.
func objectField(m map[string]json.RawMessage, key string) map[string]json.RawMessage {
	raw, ok := m[key]
	if !ok {
		return nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return nil
	}
	return obj
}

// numberField decodes one field as a number, reporting whether it was one.
func numberField(m map[string]json.RawMessage, key string) (float64, bool) {
	raw, ok := m[key]
	if !ok {
		return 0, false
	}
	var n float64
	if err := json.Unmarshal(raw, &n); err != nil {
		return 0, false
	}
	return n, true
}

// optionalNumber is numberField as a pointer, for a value whose absence is
// meaningful.
func optionalNumber(m map[string]json.RawMessage, key string) *float64 {
	n, ok := numberField(m, key)
	if !ok {
		return nil
	}
	return &n
}

// timeField decodes one field as an RFC 3339 time, reporting whether it was
// one.
func timeField(m map[string]json.RawMessage, key string) (time.Time, bool) {
	raw, ok := m[key]
	if !ok {
		return time.Time{}, false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}
