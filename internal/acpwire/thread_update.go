package acpwire

import (
	"fmt"
	"regexp"
	"strings"
)

// ThreadUpdatePrefix opens a prompt the daemon sent a thread's agent. It is
// contract.ThreadUpdatePrefix, repeated because internal/ does not import web/.
const ThreadUpdatePrefix = "[marshal-thread-update "

// threadUpdateItemLine is the shape of one item line threadUpdatePrompt writes:
// "- <title> (item <id>, decision <id>, kind <kind>)". The Studio reads the
// same shape (app/lib/src/model/thread_wake.dart).
var threadUpdateItemLine = regexp.MustCompile(`^- (.*) \(item [^,()]*, decision [^,()]*, kind [^()]*\)\s*$`)

// ThreadUpdateWords is the one line such a prompt is drawn as, and false for
// any other prompt. It counts the item lines and quotes nothing.
func ThreadUpdateWords(prompt string) (string, bool) {
	if !strings.HasPrefix(prompt, ThreadUpdatePrefix) {
		return "", false
	}
	first, _, _ := strings.Cut(prompt, "\n")
	first = strings.TrimRight(first, "\r")
	if !strings.HasPrefix(first, ThreadUpdatePrefix) || !strings.HasSuffix(first, "]") {
		return "", false
	}
	count := 0
	for _, line := range strings.Split(prompt, "\n") {
		if threadUpdateItemLine.MatchString(line) {
			count++
		}
	}
	if count == 0 {
		return "", false
	}
	if count == 1 {
		return "1 work item asked something", true
	}
	return fmt.Sprintf("%d work items asked something", count), true
}
