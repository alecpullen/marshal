package service

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"

	"marshal/internal/acpwire"
	"marshal/internal/llm/provider"
	"marshal/internal/llm/schema"
)

// AnswerOnce sends one question to a configured model and returns its words. It
// stores nothing and logs neither the question nor the answer. A provider that
// is not configured is an error, and there is no fallback to another model.
func (h *Host) AnswerOnce(ctx context.Context, p acpwire.AnswerOnceParams) (string, error) {
	st := h.currentState()
	if st == nil {
		return "", errors.New("answer once: the session has no state")
	}
	pc, ok := st.ConfigSnapshot().Providers[p.Provider]
	if !ok {
		return "", fmt.Errorf("unknown provider: %s", p.Provider)
	}
	// Like synthesis, a one-shot chat call still needs a conversation
	// identifier: OpenCode Zen rejects a chat request without one (HTTP 400
	// MissingSessionID). Each call gets a fresh identifier, since nothing is
	// shared between two calls.
	client, err := h.clientWithSession(p.Provider, pc, "marshal-answer-"+rand.Text())
	if err != nil {
		return "", err
	}
	maxTokens := p.MaxTokens
	req := schema.ChatRequest{
		Model: p.Model,
		Messages: []schema.ChatMessage{
			{Role: schema.RoleSystem, Content: p.System},
			{Role: schema.RoleUser, Content: p.Prompt},
		},
		Stream:    true,
		MaxTokens: &maxTokens,
		Thinking:  p.Thinking,
	}
	text, err := provider.ChatText(ctx, client, req)
	if err != nil {
		return "", err
	}
	return text, nil
}
