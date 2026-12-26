package bridge

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"sort"
	"strings"
)

// How quick decisions take part in the picture review (spec Q2).
const (
	factoryFirstLookRecord  = "record"
	factoryFirstLookDecide  = "decide"
	factoryFirstLookFlagged = 0.35 // spec Q4
)

// factoryFirstLook is one kept answer.
type factoryFirstLook struct {
	Model  string             `json:"model"`
	Scores map[string]float64 `json:"scores"`
}

// firstLookQuestions is the fixed order the answers are named in when two
// scores are equal.
var firstLookQuestions = []string{"fault", "cutoff", "overlap", "contrast"}

var firstLookNames = map[string]string{
	"fault":    "broken",
	"cutoff":   "cut off",
	"overlap":  "overlapping",
	"contrast": "unreadable",
}

var firstLookSentences = map[string]string{
	"fault":    "Something on this screen looks clearly broken.",
	"cutoff":   "Text or a control is cut off by an edge or runs out of its box.",
	"overlap":  "Two elements overlap, so one covers the other's text.",
	"contrast": "Some text is almost the same colour as its background.",
}

// flagged answers are the questions at or past the cut-off, highest first.
func (l factoryFirstLook) flaggedKeys() []string {
	var keys []string
	for _, name := range firstLookQuestions {
		if score, ok := l.Scores[name]; ok && score >= factoryFirstLookFlagged {
			keys = append(keys, name)
		}
	}
	sort.SliceStable(keys, func(i, j int) bool {
		return l.Scores[keys[i]] > l.Scores[keys[j]]
	})
	return keys
}

// flagged reports whether any answer reaches the cut-off.
func (l factoryFirstLook) flagged() bool {
	return len(l.flaggedKeys()) > 0
}

// words names the answers at or past the cut-off, highest first, such as
// "cut off: 96%, overlapping: 41%". It is empty when none is.
func (l factoryFirstLook) words() string {
	keys := l.flaggedKeys()
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		name := firstLookNames[key]
		if name == "" {
			name = key
		}
		percent := int(math.Round(l.Scores[key] * 100))
		parts = append(parts, fmt.Sprintf("%s: %d%%", name, percent))
	}
	return strings.Join(parts, ", ")
}

// report is what the second look is asked to confirm: the sentence for each
// answer at or past the cut-off, highest first, joined with a space. The
// fault sentence is left out when another answer is there.
func (l factoryFirstLook) report() string {
	keys := l.flaggedKeys()
	if len(keys) > 1 {
		filtered := keys[:0]
		for _, key := range keys {
			if key != "fault" {
				filtered = append(filtered, key)
			}
		}
		keys = filtered
	}
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		if sentence := firstLookSentences[key]; sentence != "" {
			parts = append(parts, sentence)
		}
	}
	return strings.Join(parts, " ")
}

// firstLookKey is the hash of the question version, the models in order and
// the picture's SHA-256.
func firstLookKey(models []string, sha string) string {
	h := sha256.New()
	h.Write([]byte("quick-decisions-v1"))
	h.Write([]byte{0})
	for _, m := range models {
		h.Write([]byte(m))
		h.Write([]byte{0})
	}
	h.Write([]byte(sha))
	return hex.EncodeToString(h.Sum(nil))
}
