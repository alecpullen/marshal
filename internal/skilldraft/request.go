package skilldraft

import (
	"encoding/json"

	"marshal/internal/llm/schema"
)

// draftPayload is the serialized second message: the evidence the drafting
// pass receives and the optional type preference. The evidence budget applies
// to the marshalled payload.
type draftPayload struct {
	Evidence Evidence `json:"evidence"`
	TypeHint string   `json:"typeHint,omitempty"`
}

// Request is one drafting pass's input. TypeHint is the optional invocation
// preference and is never a constraint on the model.
type Request struct {
	Evidence Evidence
	TypeHint string
	Manual   bool
}

// BuildRequest builds the one tool-free chat request: Instruction first, the
// serialized evidence second, Tools nil and ToolChoice empty.
func BuildRequest(model string, req Request) schema.ChatRequest {
	payload := draftPayload{Evidence: req.Evidence, TypeHint: req.TypeHint}
	content, err := json.Marshal(payload)
	if err != nil {
		content = []byte("{}")
	}
	maxTokens := MaxOutputTokens
	return schema.ChatRequest{
		Model: model,
		Messages: []schema.ChatMessage{
			{Role: schema.RoleSystem, Content: Instruction},
			{Role: schema.RoleUser, Content: string(content)},
		},
		Stream:     false,
		MaxTokens:  &maxTokens,
		Tools:      nil,
		ToolChoice: "",
	}
}
