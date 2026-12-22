package provider

import (
	"os"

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
