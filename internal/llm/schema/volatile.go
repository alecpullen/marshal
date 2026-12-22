package schema

import "strings"

// FoldVolatileTail returns msgs with its trailing Volatile messages moved into the
// tool result they follow, inside one <session-state> block. When the last stable message
// is not a tool result, or there is no tail, it returns msgs unchanged. It never
// modifies its input.
func FoldVolatileTail(msgs []ChatMessage) []ChatMessage {
	start := len(msgs)
	for start > 0 && msgs[start-1].Volatile {
		start--
	}
	// No tail, or no stable message before it to carry the state.
	if start == len(msgs) || start == 0 {
		return msgs
	}
	tool := msgs[start-1]
	if tool.Role != RoleTool {
		return msgs
	}
	// A tail message that carries images is not folded: the block is text only.
	for i := start; i < len(msgs); i++ {
		if len(msgs[i].Images) > 0 {
			return msgs
		}
	}
	var b strings.Builder
	b.WriteString(tool.Content)
	b.WriteString("\n\n<session-state>\n")
	for i := start; i < len(msgs); i++ {
		if i > start {
			b.WriteString("\n\n")
		}
		b.WriteString(msgs[i].Content)
	}
	b.WriteString("\n</session-state>")

	out := make([]ChatMessage, start)
	copy(out, msgs[:start])
	folded := tool
	folded.Content = b.String()
	out[start-1] = folded
	return out
}
