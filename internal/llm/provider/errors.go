package provider

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ProviderError wraps a non-2xx HTTP response from a provider so callers can
// use errors.As to inspect the status code instead of parsing error strings.
type ProviderError struct {
	Provider   string
	StatusCode int
	Body       string
	// RetryAfter is the wait the response's Retry-After header named, or zero
	// when it named none. It is not part of the rendering: the bridge reads
	// the body's own retry hints from the message.
	RetryAfter time.Duration
}

func (e *ProviderError) Error() string {
	return fmt.Sprintf("provider %q returned HTTP %d: %s", e.Provider, e.StatusCode, e.Body)
}

// RequestError marks a transport-level failure (DNS, refused connection,
// TLS, timeout) as provider-originated, distinct from a provider's HTTP
// error response (ProviderError). The UI classifies with errors.As; Op
// keeps the pre-existing message wording ("chat request failed").
type RequestError struct {
	Provider string
	Op       string
	Err      error
}

func (e *RequestError) Error() string {
	return fmt.Sprintf("provider %q: %s: %v", e.Provider, e.Op, e.Err)
}

func (e *RequestError) Unwrap() error { return e.Err }

// StreamError is a provider's own error reported inside a response that was
// otherwise accepted: an SSE error chunk, or an error object in a 200 body.
// It carries the provider's name and the wire's code and type, so the agent
// can tell a capacity or rate-limit blip from a real failure and the factory
// can recognise it in the turn's failure message. Its rendering is
//
//	provider "<name>" returned stream error (code "<code>", type "<type>"): <message>
//
// with the parenthesised part omitted when the provider sent neither.
type StreamError struct {
	Provider string
	Code     string
	Type     string
	Message  string
	// RetryAfter is a wait the provider named, or zero.
	RetryAfter time.Duration
}

func (e *StreamError) Error() string {
	var parts []string
	if e.Code != "" {
		parts = append(parts, fmt.Sprintf("code %q", e.Code))
	}
	if e.Type != "" {
		parts = append(parts, fmt.Sprintf("type %q", e.Type))
	}
	detail := ""
	if len(parts) > 0 {
		detail = " (" + strings.Join(parts, ", ") + ")"
	}
	return fmt.Sprintf("provider %q returned stream error%s: %s", e.Provider, detail, e.Message)
}

// newStreamError builds a StreamError from a decoded wire error object.
func newStreamError(provider string, e *apiError) *StreamError {
	return &StreamError{Provider: provider, Code: e.codeString(), Type: e.Type, Message: e.Message}
}

// parseRetryAfter reads a Retry-After header: whole or fractional seconds, or
// an HTTP date. It is zero for an absent or unreadable value.
func parseRetryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if secs, err := strconv.ParseFloat(v, 64); err == nil {
		if secs <= 0 {
			return 0
		}
		return time.Duration(secs * float64(time.Second))
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := t.Sub(now); d > 0 {
			return d
		}
	}
	return 0
}
