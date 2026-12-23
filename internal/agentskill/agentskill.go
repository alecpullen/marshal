// Package agentskill holds the skill an outside agent follows to submit work
// to the factory. Nothing in Marshal loads it: it is installed for others.
package agentskill

import (
	"embed"
)

// Name is the skill's name and the folder it is installed as.
const Name = "marshal-factory"

//go:embed bundle/*.md
var bundle embed.FS

// Files answers the skill's files by slash-separated path relative to its
// folder: "SKILL.md", "connect.md", "shape.md", "plan.md" and "submit.md".
// The map and its contents are the caller's own copies.
func Files() map[string][]byte {
	entries, err := bundle.ReadDir("bundle")
	if err != nil {
		panic(err)
	}
	out := make(map[string][]byte, len(entries))
	for _, entry := range entries {
		data, err := bundle.ReadFile("bundle/" + entry.Name())
		if err != nil {
			panic(err)
		}
		out[entry.Name()] = data
	}
	return out
}
