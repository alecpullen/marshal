package bridge

import "strings"

// factoryAwaitsPhrases are the words, in lower case, that say a commit status waits for a
// person (spec W2).
var factoryAwaitsPhrases = []string{
	"waiting for your decision",
	"waiting for your approval",
	"waiting for approval",
	"awaiting approval",
}

// factoryStatusAwaits answers the trimmed description of a commit status that waits for a
// person, cut to 512 bytes on a rune boundary, and "" for one that does not. state is the
// forge's own word; "success" and "warning" never wait.
func factoryStatusAwaits(state, description string) string {
	switch state {
	case "success", "warning":
		return ""
	}
	text := strings.TrimSpace(description)
	if text == "" {
		return ""
	}
	lower := strings.ToLower(text)
	for _, phrase := range factoryAwaitsPhrases {
		if strings.Contains(lower, phrase) {
			return backlogCutBytes(text, 512)
		}
	}
	return ""
}
