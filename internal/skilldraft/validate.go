package skilldraft

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"marshal/internal/skills"
)

type draftEnvelope struct {
	Drafts json.RawMessage `json:"drafts"`
}

// citedFile is one file citation in a drafting reply: a path, with an
// optional line range. A plain path string is accepted too.
type citedFile struct {
	Path      string `json:"path"`
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine"`
}

func (c *citedFile) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) > 0 && trimmed[0] == '"' {
		var p string
		if err := json.Unmarshal(trimmed, &p); err != nil {
			return err
		}
		*c = citedFile{Path: p}
		return nil
	}
	type plain citedFile
	var p plain
	if err := json.Unmarshal(trimmed, &p); err != nil {
		return err
	}
	*c = citedFile(p)
	return nil
}

type draftReply struct {
	Kind        string      `json:"kind"`
	Type        string      `json:"type"`
	Purpose     string      `json:"purpose"`
	Rationale   string      `json:"rationale"`
	Turns       []string    `json:"turns"`
	Files       []citedFile `json:"files"`
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Markdown    string      `json:"markdown"`
	Target      string      `json:"target"`
	Diff        string      `json:"diff"`
}

// Draft is one validated proposal. Kind is "new" or "refinement". A new draft
// carries Name, Description and Markdown; a refinement carries Target (a
// Target's Ref) and Diff against that target's Body.
type Draft struct {
	Kind        string
	Type        string
	Purpose     string
	Rationale   string
	Turns       []string
	Files       []FileCitation
	Name        string
	Description string
	Markdown    string
	Target      string
	Diff        string
}

// Rejection is one proposal the run refused and why. A rejected proposal
// never discards the run's other proposals.
type Rejection struct {
	Index  int
	Reason string
}

// Validate parses the drafting reply and validates every proposal
// independently: purpose, rationale, a recognized type through
// skills.NormalizeType, and at least one citation naming a supplied turn or a
// supplied file path; a new draft needs skills.ValidName(Name), a non-empty
// Description and frontmatter that skills.Parse accepts; a refinement needs a
// Target that is one of ev.Targets and a Diff that ApplyDiff applies to that
// target's Body. A reply over MaxResponseBytes, that is not one JSON object,
// or that holds more than MaxDrafts proposals is one error and yields no draft.
func Validate(reply string, ev Evidence) ([]Draft, []Rejection, error) {
	if len(reply) > MaxResponseBytes {
		return nil, nil, fmt.Errorf("drafting reply exceeds %d bytes", MaxResponseBytes)
	}
	text := stripWholeReplyFence(strings.TrimSpace(reply))
	dec := json.NewDecoder(strings.NewReader(text))
	var raw json.RawMessage
	if err := dec.Decode(&raw); err != nil {
		return nil, nil, fmt.Errorf("invalid drafting reply: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, nil, fmt.Errorf("drafting reply has trailing content")
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, nil, fmt.Errorf("drafting reply must be one JSON object")
	}
	var payload draftEnvelope
	if err := json.Unmarshal(trimmed, &payload); err != nil {
		return nil, nil, fmt.Errorf("invalid drafting reply: %w", err)
	}
	draftsRaw := bytes.TrimSpace(payload.Drafts)
	if len(draftsRaw) == 0 || bytes.Equal(draftsRaw, []byte("null")) {
		return nil, nil, fmt.Errorf("drafting reply is missing a drafts array")
	}
	var items []json.RawMessage
	if err := json.Unmarshal(draftsRaw, &items); err != nil {
		return nil, nil, fmt.Errorf("invalid drafts array: %w", err)
	}
	if len(items) > MaxDrafts {
		return nil, nil, fmt.Errorf("drafting reply has %d proposals; at most %d are accepted", len(items), MaxDrafts)
	}

	suppliedTurns := make(map[string]bool, len(ev.Turns))
	for _, t := range ev.Turns {
		suppliedTurns[t.Ref] = true
	}
	suppliedFiles := make(map[string][]FileCitation, len(ev.Files))
	for _, f := range ev.Files {
		suppliedFiles[f.Path] = append(suppliedFiles[f.Path], f)
	}
	targets := make(map[string]Target, len(ev.Targets))
	for _, t := range ev.Targets {
		targets[t.Ref] = t
	}

	var drafts []Draft
	var rejections []Rejection
	for i, item := range items {
		d, err := validateDraft(item, suppliedTurns, suppliedFiles, targets)
		if err != nil {
			rejections = append(rejections, Rejection{Index: i, Reason: err.Error()})
			continue
		}
		drafts = append(drafts, d)
	}
	return drafts, rejections, nil
}

func validateDraft(raw json.RawMessage, suppliedTurns map[string]bool, suppliedFiles map[string][]FileCitation, targets map[string]Target) (Draft, error) {
	var p draftReply
	if err := json.Unmarshal(raw, &p); err != nil {
		return Draft{}, fmt.Errorf("invalid proposal: %w", err)
	}
	kind := strings.TrimSpace(p.Kind)
	if kind != "new" && kind != "refinement" {
		return Draft{}, fmt.Errorf("proposal kind %q must be new or refinement", p.Kind)
	}
	if strings.TrimSpace(p.Purpose) == "" {
		return Draft{}, fmt.Errorf("proposal purpose is empty")
	}
	if strings.TrimSpace(p.Rationale) == "" {
		return Draft{}, fmt.Errorf("proposal rationale is empty")
	}
	typ := skills.NormalizeType(strings.TrimSpace(p.Type))
	if typ == "" {
		return Draft{}, fmt.Errorf("proposal type %q is not recognized", p.Type)
	}

	citedTurns := make([]string, 0, len(p.Turns))
	seenTurn := make(map[string]bool, len(p.Turns))
	for _, ref := range p.Turns {
		if ref == "" {
			return Draft{}, fmt.Errorf("proposal has an empty turn citation")
		}
		if !suppliedTurns[ref] {
			return Draft{}, fmt.Errorf("proposal cites unsupplied turn %q", ref)
		}
		if seenTurn[ref] {
			continue
		}
		seenTurn[ref] = true
		citedTurns = append(citedTurns, ref)
	}

	citedFiles := make([]FileCitation, 0, len(p.Files))
	seenFile := make(map[string]bool, len(p.Files))
	for _, cf := range p.Files {
		path := strings.TrimSpace(cf.Path)
		if path == "" {
			return Draft{}, fmt.Errorf("proposal has an empty file citation")
		}
		entries, ok := suppliedFiles[path]
		if !ok {
			return Draft{}, fmt.Errorf("proposal cites unsupplied file %q", path)
		}
		var matched *FileCitation
		for j := range entries {
			e := entries[j]
			if cf.StartLine > 0 || cf.EndLine > 0 {
				if cf.StartLine >= e.StartLine && cf.EndLine <= e.EndLine && cf.EndLine >= cf.StartLine && e.StartLine <= e.EndLine {
					matched = &entries[j]
					break
				}
			} else {
				matched = &entries[j]
				break
			}
		}
		if matched == nil {
			return Draft{}, fmt.Errorf("proposal cites a range outside the supplied excerpt of %q", path)
		}
		key := fmt.Sprintf("%s\x00%d\x00%d", matched.Path, matched.StartLine, matched.EndLine)
		if seenFile[key] {
			continue
		}
		seenFile[key] = true
		citedFiles = append(citedFiles, *matched)
	}
	if len(citedTurns) == 0 && len(citedFiles) == 0 {
		return Draft{}, fmt.Errorf("proposal is uncited")
	}

	d := Draft{
		Kind:      kind,
		Type:      typ,
		Purpose:   p.Purpose,
		Rationale: p.Rationale,
		Turns:     citedTurns,
		Files:     citedFiles,
	}
	switch kind {
	case "new":
		if !skills.ValidName(p.Name) {
			return Draft{}, fmt.Errorf("proposal name %q is not a valid skill name", p.Name)
		}
		if strings.TrimSpace(p.Description) == "" {
			return Draft{}, fmt.Errorf("proposal description is empty")
		}
		if _, err := skills.Parse(p.Markdown); err != nil {
			return Draft{}, fmt.Errorf("proposal markdown does not parse: %w", err)
		}
		d.Name = p.Name
		d.Description = p.Description
		d.Markdown = p.Markdown
	case "refinement":
		target, ok := targets[strings.TrimSpace(p.Target)]
		if !ok {
			return Draft{}, fmt.Errorf("refinement target %q is not a supplied target", p.Target)
		}
		if strings.TrimSpace(p.Diff) == "" {
			return Draft{}, fmt.Errorf("refinement diff is empty")
		}
		if _, err := ApplyDiff(target.Body, p.Diff); err != nil {
			return Draft{}, fmt.Errorf("refinement diff does not apply: %w", err)
		}
		d.Target = target.Ref
		d.Diff = p.Diff
	}
	return d, nil
}

// stripWholeReplyFence removes a single code fence wrapping the whole reply,
// the same shape reflection's reply handling accepts.
func stripWholeReplyFence(text string) string {
	if !strings.HasPrefix(text, "```") || !strings.HasSuffix(text, "```") {
		return text
	}
	if strings.Count(text, "```") != 2 {
		return text
	}
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		return strings.TrimSpace(text[i+1 : len(text)-3])
	}
	return strings.TrimSpace(text[3 : len(text)-3])
}
