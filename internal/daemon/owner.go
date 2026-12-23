package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// ownerAnswerLimit bounds an owner route's answer: one of these is a settings
// record or a list of projects, and 1 MiB is far more than any of them holds.
const ownerAnswerLimit = 1 << 20

// OwnerError is a refusal: its status and the daemon's own words.
type OwnerError struct {
	Status int
	Detail string
}

func (e *OwnerError) Error() string {
	if e.Detail == "" {
		return fmt.Sprintf("the daemon answered %d: %s", e.Status, http.StatusText(e.Status))
	}
	return fmt.Sprintf("the daemon answered %d: %s", e.Status, e.Detail)
}

// OwnerJSON issues one of the daemon owner's requests and decodes a 2xx answer
// into out, which may be nil. Any other status is an *OwnerError.
//
// The routes it serves are the owner's own on the daemon's socket, so the
// request carries no credential. in is encoded as JSON when it is not nil.
func (c *Client) OwnerJSON(ctx context.Context, method, path string, in, out any) error {
	var payload io.Reader
	if in != nil {
		body, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("encode request: %w", err)
		}
		payload = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://"+c.host+path, payload)
	if err != nil {
		return fmt.Errorf("daemon request: %w", err)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("daemon at %s: %w", c.socket, err)
	}
	defer resp.Body.Close()

	answer, err := io.ReadAll(io.LimitReader(resp.Body, ownerAnswerLimit))
	if err != nil {
		return fmt.Errorf("read daemon answer: %w", err)
	}

	if resp.StatusCode/100 != 2 {
		return &OwnerError{Status: resp.StatusCode, Detail: ownerDetail(answer)}
	}
	if out == nil {
		return nil
	}
	if len(bytes.TrimSpace(answer)) == 0 {
		return nil
	}
	if err := json.Unmarshal(answer, out); err != nil {
		return fmt.Errorf("decode daemon answer: %w", err)
	}
	return nil
}

// ownerDetail is the daemon's own error sentence when its body carried one,
// the trimmed body otherwise, and the status text when there is neither.
func ownerDetail(body []byte) string {
	var refused struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &refused) == nil {
		if detail := strings.TrimSpace(refused.Error); detail != "" {
			return detail
		}
	}
	if detail := strings.TrimSpace(string(body)); detail != "" {
		return detail
	}
	return ""
}
