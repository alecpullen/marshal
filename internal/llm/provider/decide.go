package provider

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	_ "golang.org/x/image/webp"

	"marshal/internal/app/config"
)

// DecideQuestion is one yes/no question about a state. True and False describe
// the two answers, and may both be empty.
type DecideQuestion struct {
	Ask   string `json:"ask"`
	True  string `json:"true,omitempty"`
	False string `json:"false,omitempty"`
}

// DecideRequest asks a decision model yes/no questions about a text and,
// optionally, pictures (PNG, JPEG or WebP bytes).
type DecideRequest struct {
	Model     string // the provider's own model name
	State     string
	Images    [][]byte
	Questions map[string]DecideQuestion
}

// The limits of the hosted decision models.
const (
	decideMaxQuestions  = 64
	decideMaxImages     = 4
	decideMaxImageBytes = 4 << 20
	decideMaxAllBytes   = 8 << 20
	decideMaxPixels     = 16_000_000
	decideTimeout       = 60 * time.Second
	decideMaxAnswer     = 1 << 20
)

var (
	// ErrDecideUnsupported is a provider that has no decision models.
	ErrDecideUnsupported = errors.New("this provider has no decision models")
	// ErrDecideTooLarge is a request past the limits. It is never sent.
	ErrDecideTooLarge = errors.New("too large for a decision model")
)

// decideEndpoint is the address pc's decision models answer at.
func decideEndpoint(pc config.ProviderConfig) (string, error) {
	if pc.Type == "ollama" {
		base := strings.TrimRight(strings.TrimSpace(pc.BaseURL), "/")
		if base == "" {
			return "", fmt.Errorf("%w: the provider has no base address", ErrDecideUnsupported)
		}
		return base + "/v1/systemone", nil
	}
	if pollsOpencodeGo(pc) {
		u, err := url.Parse(strings.TrimSpace(pc.BaseURL))
		if err != nil || u.Scheme == "" || u.Host == "" {
			return "", fmt.Errorf("%w: the provider has no base address", ErrDecideUnsupported)
		}
		return u.Scheme + "://" + u.Host + "/inference/go/systemone/v1/systemone", nil
	}
	return "", fmt.Errorf("%w: provider type %q", ErrDecideUnsupported, pc.Type)
}

// decideWireQuestion is one question on the wire.
type decideWireQuestion struct {
	Type         string              `json:"type"`
	Instructions string              `json:"instructions"`
	Criteria     *decideWireCriteria `json:"criteria,omitempty"`
}

type decideWireCriteria struct {
	True  string `json:"true"`
	False string `json:"false"`
}

type decideAnswerWire struct {
	Type string   `json:"type"`
	Noul *float64 `json:"noul"`
}

// Decide sends one request and answers the probability of yes for each
// question, by name. It makes one attempt. An answer that lacks a question, or
// holds a value outside 0 to 1, is an error.
func Decide(ctx context.Context, name string, pc config.ProviderConfig, r DecideRequest) (map[string]float64, error) {
	if err := decideCheckLimits(r); err != nil {
		return nil, err
	}
	endpoint, err := decideEndpoint(pc)
	if err != nil {
		return nil, err
	}
	apiKey, err := ResolveAPIKey(pc)
	if err != nil {
		return nil, fmt.Errorf("provider %q: %w", name, err)
	}

	questions := make(map[string]decideWireQuestion, len(r.Questions))
	for qname, q := range r.Questions {
		wire := decideWireQuestion{Type: "noul", Instructions: q.Ask}
		if q.True != "" || q.False != "" {
			wire.Criteria = &decideWireCriteria{True: q.True, False: q.False}
		}
		questions[qname] = wire
	}
	body := struct {
		Model     string                        `json:"model"`
		State     string                        `json:"state"`
		Images    []string                      `json:"images,omitempty"`
		Questions map[string]decideWireQuestion `json:"questions"`
	}{Model: r.Model, State: r.State, Questions: questions}
	for _, img := range r.Images {
		body.Images = append(body.Images, base64.StdEncoding.EncodeToString(img))
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("provider %q: decide request: %v", name, err)
	}

	ctx, cancel := context.WithTimeout(ctx, decideTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("provider %q: decide request: %w", name, scrubKeyErr(err, apiKey))
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	client := withStaticHeaders(defaultHTTPClient(), pc.BaseURL, pc.Headers)
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("provider %q: decide: %w", name, scrubKeyErr(err, apiKey))
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, decideMaxAnswer+1))
	if err != nil {
		return nil, fmt.Errorf("provider %q: decide: %w", name, scrubKeyErr(err, apiKey))
	}
	if len(answer) > decideMaxAnswer {
		return nil, fmt.Errorf("provider %q: decide answer is too large", name)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &ProviderError{
			Provider:   name,
			StatusCode: resp.StatusCode,
			Body:       scrubKey(string(answer), apiKey),
			RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), time.Now()),
		}
	}

	var parsed struct {
		Answers map[string]decideAnswerWire `json:"answers"`
	}
	if err := json.Unmarshal(answer, &parsed); err != nil {
		return nil, fmt.Errorf("provider %q: unreadable decide answer: %v", name, err)
	}
	scores := make(map[string]float64, len(r.Questions))
	for qname := range r.Questions {
		ans, ok := parsed.Answers[qname]
		if !ok || ans.Noul == nil {
			return nil, fmt.Errorf("provider %q: decide answer is missing %q", name, qname)
		}
		if ans.Type != "noul" {
			return nil, fmt.Errorf("provider %q: decide answer for %q has type %q, want noul", name, qname, ans.Type)
		}
		v := *ans.Noul
		if math.IsNaN(v) || v < 0 || v > 1 {
			return nil, fmt.Errorf("provider %q: decide answer for %q is %v, want 0 to 1", name, qname, v)
		}
		scores[qname] = v
	}
	return scores, nil
}

// decideCheckLimits refuses a request past the hosted limits before anything
// is sent.
func decideCheckLimits(r DecideRequest) error {
	if len(r.Questions) > decideMaxQuestions {
		return fmt.Errorf("%w: %d questions", ErrDecideTooLarge, len(r.Questions))
	}
	if len(r.Images) > decideMaxImages {
		return fmt.Errorf("%w: %d pictures", ErrDecideTooLarge, len(r.Images))
	}
	total := 0
	for _, img := range r.Images {
		if len(img) > decideMaxImageBytes {
			return fmt.Errorf("%w: a picture of %d bytes", ErrDecideTooLarge, len(img))
		}
		total += len(img)
		if total > decideMaxAllBytes {
			return fmt.Errorf("%w: pictures of %d bytes", ErrDecideTooLarge, total)
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(img))
		if err != nil {
			return fmt.Errorf("%w: a picture could not be read: %v", ErrDecideTooLarge, err)
		}
		if int64(cfg.Width)*int64(cfg.Height) > decideMaxPixels {
			return fmt.Errorf("%w: a picture of %dx%d pixels", ErrDecideTooLarge, cfg.Width, cfg.Height)
		}
	}
	return nil
}

// scrubKey removes a secret from a message so an error never carries it.
func scrubKey(s, key string) string {
	if key == "" {
		return s
	}
	return strings.ReplaceAll(s, key, "***")
}

// scrubbedError keeps the wrapped error's chain while scrubbing the key from
// its message.
type scrubbedError struct {
	msg string
	err error
}

func (e *scrubbedError) Error() string { return e.msg }
func (e *scrubbedError) Unwrap() error { return e.err }

// scrubKeyErr scrubs the key from err while keeping errors.Is and errors.As
// working on the chain.
func scrubKeyErr(err error, key string) error {
	if err == nil {
		return nil
	}
	return &scrubbedError{msg: scrubKey(err.Error(), key), err: err}
}
