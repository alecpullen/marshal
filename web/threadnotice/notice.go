// Package threadnotice holds the text put in front of a thread's first message
// after its session was lost. Both the daemon's thread store and the agent's
// external engine write it, so a restarted thread says the same thing whether
// Marshal or an external agent runs it.
package threadnotice

import "strings"

// Restart is the line that opens the first message after a lost session.
const Restart = "This conversation was started again and its earlier turns are gone. The person's last messages were:"

// DocumentsHint says the thread's documents can be read with its tools.
const DocumentsHint = "Its documents are saved. Read them with thread_documents and thread_read_document."

// Compose builds the body of the first message after a session restart: the
// notice, the person's recent messages and the message itself.
func Compose(recent []string, text string, hasDocuments bool) string {
	var b strings.Builder
	b.WriteString(Restart)
	for _, line := range recent {
		b.WriteString("\n- ")
		b.WriteString(line)
	}
	if hasDocuments {
		b.WriteString("\n")
		b.WriteString(DocumentsHint)
	}
	b.WriteString("\n\n")
	b.WriteString(text)
	return b.String()
}
