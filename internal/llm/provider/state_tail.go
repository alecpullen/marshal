package provider

import (
	"os"
	"strings"

	"marshal/internal/llm/schema"
)

// stateTailEnv restores the pre-fold layout: when it is "messages", the
// working-state tail rides the wire as its own messages again.
const stateTailEnv = "MARSHAL_STATE_TAIL"

// wireMessages returns the messages to encode. By default the trailing
// volatile working-state messages are folded into the tool result they follow
// (schema.FoldVolatileTail), so no agent-made user message ends a request.
// MARSHAL_STATE_TAIL=messages keeps today's layout, sending the tail as
// messages. The variable is read on every call so a test can set it.
func wireMessages(msgs []schema.ChatMessage) []schema.ChatMessage {
	if os.Getenv(stateTailEnv) == "messages" {
		return msgs
	}
	return schema.FoldVolatileTail(msgs)
}

// developerStateMessages returns msgs with the trailing volatile working-state
// messages joined into one system message at the end, which the ChatGPT endpoint
// receives as a developer message. ChatGPT saves its cache at the end of the
// latest user message or tool result, and a later developer message does not
// move that point. The state changes on every request, so folded into the tool
// result it would make every saved prefix one no later request repeats.
//
// A tail that carries images, and MARSHAL_STATE_TAIL=messages, keep the layout
// wireMessages gives.
func developerStateMessages(msgs []schema.ChatMessage) []schema.ChatMessage {
	if os.Getenv(stateTailEnv) == "messages" {
		return msgs
	}
	start := len(msgs)
	for start > 0 && msgs[start-1].Volatile {
		start--
		if len(msgs[start].Images) > 0 {
			return wireMessages(msgs)
		}
	}
	if start == len(msgs) || start == 0 {
		return msgs
	}
	parts := make([]string, 0, len(msgs)-start)
	for _, m := range msgs[start:] {
		parts = append(parts, m.Content)
	}
	out := make([]schema.ChatMessage, start, start+1)
	copy(out, msgs[:start])
	return append(out, schema.ChatMessage{
		Role:     schema.RoleSystem,
		Content:  "<session-state>\n" + strings.Join(parts, "\n\n") + "\n</session-state>",
		Volatile: true,
	})
}

// codexInstructions is all the ChatGPT endpoint is sent as instructions. The
// field may not be left out.
const codexInstructions = "Follow the developer message."

// codexCachedInstructions moves the harness prompt out of the instructions
// field and into the first input item, a developer message. ChatGPT never
// counts the instructions field as cached, although it is the same on every
// request of a session; the same text as an input item is cached with the rest
// of the prefix.
func codexCachedInstructions(instructions string, input []responsesInputItem) (string, []responsesInputItem) {
	if instructions == "" {
		return instructions, input
	}
	first := responsesInputItem{
		Type:    "message",
		Role:    codexSystemRole,
		Content: []any{responsesContentPart{Type: "input_text", Text: instructions}},
	}
	return codexInstructions, append([]responsesInputItem{first}, input...)
}
