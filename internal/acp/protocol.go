package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// JSON-RPC error codes.
const (
	parseError     = -32700
	invalidRequest = -32600
	methodNotFound = -32601
	invalidParams  = -32602
	internalError  = -32603
	// commandRefused is a command this session will not run through
	// session/command — an unknown name, a prompt command, or a terminal-only
	// one. It is deliberately not methodNotFound: "this agent has no
	// session/command at all" and "this command cannot run over ACP" are
	// different answers, and a client that reads the second as the first tells
	// the person the feature is missing instead of what the session said.
	commandRefused   = -32004
	requestCancelled = -32800
	serverError      = -32000
)

type Request struct {
	JSONRPC string           `json:"jsonrpc"`
	ID      *json.RawMessage `json:"id,omitempty"`
	Method  string           `json:"method"`
	Params  json.RawMessage  `json:"params,omitempty"`

	// hasMethod is true iff the JSON input contained a "method" key.
	// It is set by UnmarshalJSON and used by handleFrame to distinguish
	// between a response frame (no method key) and a request/notification
	// whose method string happens to be empty.
	hasMethod bool `json:"-"`
}

// UnmarshalJSON implements json.Unmarshaler for Request. It unmarshals
// normally and then probes the raw JSON for a "method" key to set the
// hasMethod flag. This avoids re-unmarshalling the full line in
// handleFrame (F-POL-59).
func (r *Request) UnmarshalJSON(data []byte) error {
	type alias Request
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*r = Request(a)
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(data, &probe); err == nil {
		_, r.hasMethod = probe["method"]
	}
	return nil
}

type Response struct {
	JSONRPC string           `json:"jsonrpc"`
	ID      *json.RawMessage `json:"id,omitempty"`
	Result  any              `json:"result,omitempty"`
	Error   *Error           `json:"error,omitempty"`
}

type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	// Data is the error's structured payload, if any. An *acpwire.Error
	// travels whole here (P3 R2); every other error carries none.
	Data json.RawMessage `json:"data,omitempty"`
}

// jsonRPCError is a typed error that carries a JSON-RPC error code.
// Use errors.As to unwrap it from wrapped errors.
type jsonRPCError struct {
	Code    int
	Message string
	// Data is the error's structured payload, if any. dispatchRequest
	// copies it into the response's Error.
	Data json.RawMessage
	// safeMessage marks a server-authored sentence that wireError may send as
	// it stands instead of the fixed text of its code (F-SEC-37). It is set
	// only where the sentence names nothing beyond the option or value the
	// caller already holds.
	safeMessage bool
}

func (e *jsonRPCError) Error() string { return e.Message }

// codeFor extracts the JSON-RPC error code from an error, unwrapping as
// needed. Returns internalError (-32603) for unrecognised errors and
// requestCancelled (-32800) for context.Canceled.
func codeFor(err error) int {
	var rpcErr *jsonRPCError
	if errors.As(err, &rpcErr) {
		return rpcErr.Code
	}
	if errors.Is(err, context.Canceled) {
		return requestCancelled
	}
	return internalError
}

func invalidParamsError(format string, args ...any) error {
	return &jsonRPCError{Code: invalidParams, Message: fmt.Sprintf(format, args...)}
}

func serverErrorf(format string, args ...any) error {
	return &jsonRPCError{Code: serverError, Message: fmt.Sprintf(format, args...)}
}

// optionRefusedError is the refusal to set a session's external agent option:
// the session is on Marshal's own agent, or an option or value the agent does
// not offer. The code is invalid params, and the server-authored sentence names
// what was refused, so a client can say why (O10). F-SEC-37: the sentence is
// the session's own words, never raw client input.
func optionRefusedError(message string) error {
	return &jsonRPCError{Code: invalidParams, Message: message, safeMessage: true}
}

// MarshalJSON ensures a success response always includes "result"
// (even when nil) and an error response never includes "result".
func (r Response) MarshalJSON() ([]byte, error) {
	if r.Error != nil {
		return json.Marshal(struct {
			JSONRPC string           `json:"jsonrpc"`
			ID      *json.RawMessage `json:"id,omitempty"`
			Error   *Error           `json:"error"`
		}{
			JSONRPC: r.JSONRPC,
			ID:      r.ID,
			Error:   r.Error,
		})
	}
	return json.Marshal(struct {
		JSONRPC string           `json:"jsonrpc"`
		ID      *json.RawMessage `json:"id,omitempty"`
		Result  any              `json:"result"`
	}{
		JSONRPC: r.JSONRPC,
		ID:      r.ID,
		Result:  r.Result,
	})
}

// ContentBlock is an ACP v1 content block. Supported types are "text" and
// "resource_link". The ACP layer never dereferences a resource-link URI.
type ContentBlock struct {
	Type        string `json:"type"`
	Text        string `json:"text,omitempty"`
	URI         string `json:"uri,omitempty"`
	Name        string `json:"name,omitempty"`
	MIMEType    string `json:"mimeType,omitempty"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	Size        int64  `json:"size,omitempty"`
}

// SessionUpdateParams is the envelope for session/update notifications.
type SessionUpdateParams struct {
	SessionID string         `json:"sessionId"`
	Update    map[string]any `json:"update"`
}

// normalizePrompt converts ACP content blocks into a flat prompt string.
// Only "text" and "resource_link" blocks are accepted; unsupported types,
// empty content, nil blocks, and missing required resource_link fields
// return an invalidParamsError.
func normalizePrompt(blocks []ContentBlock) (string, error) {
	if len(blocks) == 0 {
		return "", invalidParamsError("prompt must contain at least one block")
	}
	var parts []string
	for i, block := range blocks {
		switch block.Type {
		case "text":
			if strings.TrimSpace(block.Text) == "" {
				return "", invalidParamsError("text block %d has empty text", i)
			}
			parts = append(parts, block.Text)
		case "resource_link":
			if strings.TrimSpace(block.Name) == "" {
				return "", invalidParamsError("resource_link block %d is missing name", i)
			}
			if strings.TrimSpace(block.URI) == "" {
				return "", invalidParamsError("resource_link block %d is missing uri", i)
			}
			if err := validateResourceLinkScheme(block.URI); err != nil {
				return "", err
			}
			parts = append(parts, fmt.Sprintf("Resource link: %s (%s)", block.Name, block.URI))
		default:
			return "", invalidParamsError("unsupported block type: %s", block.Type)
		}
	}
	if len(parts) == 0 {
		return "", invalidParamsError("prompt must contain at least one valid block")
	}
	return strings.Join(parts, "\n\n"), nil
}

// validateResourceLinkScheme returns an error if uri is not one of the
// safe schemes. F-SEC-34. Accepts "https:" and "file:" (with a path
// that does not contain ".."). Rejects everything else.
func validateResourceLinkScheme(uri string) error {
	if uri == "" {
		return invalidParamsError("resource_link URI must not be empty")
	}
	// Find the first ":".
	idx := strings.Index(uri, ":")
	if idx < 0 {
		return invalidParamsError("resource_link URI has no scheme: %q", uri)
	}
	scheme := strings.ToLower(uri[:idx])
	switch scheme {
	case "https":
		return nil
	case "file":
		// Reject path traversal.
		if strings.Contains(uri[idx+1:], "..") {
			return invalidParamsError("resource_link file: URI contains '..': %q", uri)
		}
		return nil
	case "http":
		// http: is allowed only if the entire URI is the same-host
		// non-redirect target. For the prompt context, this is too
		// dangerous — reject.
		return invalidParamsError("resource_link http: URI not allowed; use https: instead")
	default:
		return invalidParamsError("resource_link URI scheme %q not allowed", scheme)
	}
}
