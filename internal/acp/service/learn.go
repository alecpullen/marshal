package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"marshal/internal/acpwire"
	"marshal/internal/db"
	"marshal/internal/reflection"
	"marshal/internal/skilldraft"
	"marshal/internal/skills"
)

var (
	errLearnNeedsPersistence = &acpwire.Error{Code: acpwire.CodeNoDatabase, Message: "learning needs a persistent session"}
)

// learnDraftRecord is the opaque body stored in one skill_drafts row: the
// proposal as generated and its current final content or diff, with its
// citations, refinement target and the applied record for a safe revert.
type learnDraftRecord struct {
	Kind         string                    `json:"kind"`
	Type         string                    `json:"type"`
	Purpose      string                    `json:"purpose,omitempty"`
	Rationale    string                    `json:"rationale,omitempty"`
	Turns        []skilldraft.TurnCitation `json:"turns,omitempty"`
	Files        []skilldraft.FileCitation `json:"files,omitempty"`
	Original     string                    `json:"original,omitempty"`
	Content      string                    `json:"content,omitempty"`
	Name         string                    `json:"name,omitempty"`
	Description  string                    `json:"description,omitempty"`
	TargetRef    string                    `json:"targetRef,omitempty"`
	TargetScope  string                    `json:"targetScope,omitempty"`
	TargetSource string                    `json:"targetSource,omitempty"`
	TargetPath   string                    `json:"targetPath,omitempty"`
	TargetBody   string                    `json:"targetBody,omitempty"`
	Format       string                    `json:"format,omitempty"`
	Manual       bool                      `json:"manual,omitempty"`
	Generation   string                    `json:"generation,omitempty"`
	FirstTurn    string                    `json:"firstTurn,omitempty"`
	LastTurn     string                    `json:"lastTurn,omitempty"`
	Clipped      bool                      `json:"clipped,omitempty"`
	Applied      *learnDraftApplied        `json:"applied,omitempty"`
}

// learnDraftApplied records what an applied draft wrote, for a safe revert:
// the file's path, the bytes it replaced for a refinement, and the hash of
// the bytes ML-04 wrote.
type learnDraftApplied struct {
	Path     string `json:"path"`
	Previous string `json:"previous,omitempty"`
	Hash     string `json:"hash,omitempty"`
}

// learnTemplate is one named manual-path template: a skeleton of one
// recognized skill type.
type learnTemplate struct {
	Type        string
	Name        string
	Description string
	Purpose     string
	Body        string
}

// learnTemplates are the manual path's named templates, keyed by the
// recognized type value.
var learnTemplates = map[string]learnTemplate{
	skills.TypeWorkflow: {
		Type: skills.TypeWorkflow, Name: "manual-workflow",
		Description: "Describe the workflow", Purpose: "Manual workflow skill",
		Body: "# Manual workflow\n\n## Steps\n\n1. \n",
	},
	skills.TypeChecklist: {
		Type: skills.TypeChecklist, Name: "manual-checklist",
		Description: "Describe the checklist", Purpose: "Manual checklist skill",
		Body: "# Manual checklist\n\n- [ ] \n",
	},
	skills.TypeTemplate: {
		Type: skills.TypeTemplate, Name: "manual-template",
		Description: "Describe the template", Purpose: "Manual template skill",
		Body: "# Manual template\n\n## Sections\n\n- \n",
	},
	skills.TypeTroubleshooting: {
		Type: skills.TypeTroubleshooting, Name: "manual-troubleshooting",
		Description: "Describe the problem", Purpose: "Manual troubleshooting skill",
		Body: "# Manual troubleshooting\n\n## Symptom\n\n## Fix\n\n",
	},
	skills.TypeTechnicalReference: {
		Type: skills.TypeTechnicalReference, Name: "manual-reference",
		Description: "Describe the reference", Purpose: "Manual technical reference skill",
		Body: "# Manual reference\n\n## Notes\n\n- \n",
	},
	skills.TypeCommandToolRecipe: {
		Type: skills.TypeCommandToolRecipe, Name: "manual-recipe",
		Description: "Describe the recipe", Purpose: "Manual command or tool recipe skill",
		Body: "# Manual recipe\n\n## Commands\n\n```sh\n\n```\n",
	},
}

// learnTemplateMarkdown renders one manual template as flat Markdown with
// TOML frontmatter that skills.Parse accepts.
func learnTemplateMarkdown(tpl learnTemplate) string {
	return fmt.Sprintf("+++\nname = %q\ndescription = %q\ntype = %q\n+++\n\n%s",
		tpl.Name, tpl.Description, tpl.Type, tpl.Body)
}

// Learn runs one explicit /learn on the session: it claims the session's one
// run slot through runTurn (a turn, a reflection or another /learn refuses
// with CodeBusy and nothing is queued), selects the session evidence with
// reflection.Snapshot, gathers at most MaxSearches searches, MaxFiles files
// and MaxExcerptBytes of excerpts through the session's SkillLearner, and —
// only when there is any evidence and a configured model — makes one
// tool-free drafting call. Each validated proposal is persisted as its own
// pending draft. It never writes skill content and never writes the global
// store.
//
// With no evidence it makes no model call and returns Manual true. With no
// LearnDraft it returns Manual true and the evidence it gathered, with no
// call. A cancelled or timed-out call persists no draft. A retrieval step
// that failed is named in RetrievalFailed and drafting proceeds from what
// remains.
func (s *Session) Learn(ctx context.Context, params acpwire.LearnParams) (acpwire.LearnResult, error) {
	if s.closed.Load() {
		return acpwire.LearnResult{}, errSessionClosed
	}
	if s.state.DB() == nil || s.state.SessionID() == "" {
		return acpwire.LearnResult{}, errLearnNeedsPersistence
	}
	var result acpwire.LearnResult
	_, _, err := s.runTurn(ctx, runSpec{
		kind:   acpwire.RunLearn,
		detach: true,
		work: func(runCtx context.Context) error {
			dbConn := s.state.DB()
			if dbConn == nil || s.state.SessionID() == "" {
				return errLearnNeedsPersistence
			}
			messages := s.state.Messages()
			gen := s.state.Generation()
			outcomes, err := reflectionOutcomes(dbConn, s.state.SessionID(), messages)
			if err != nil {
				return err
			}
			fromReflection := reflection.Snapshot(messages, gen.ID, outcomes)
			turns := make([]skilldraft.TurnCitation, 0, len(fromReflection.Turns))
			for _, t := range fromReflection.Turns {
				turns = append(turns, skilldraft.TurnCitation{Ref: t.Ref, User: t.User, Answer: t.Answer})
			}
			targets := s.learnTargets()
			seeds := skilldraft.Seeds(params.Topic, turns)

			var gathered skilldraft.GatherResult
			if s.learnLearner != nil {
				s.skillsWriteMu.Lock()
				learner := s.learnLearner()
				s.skillsWriteMu.Unlock()
				if learner != nil {
					gathered = skilldraft.Gather(learner, seeds)
				}
			}
			result.Searches = gathered.Searches
			result.Files = len(gathered.Files)
			result.Bytes = gathered.Bytes
			result.RetrievalFailed = gathered.Failed

			ev := skilldraft.Evidence{
				Generation: fromReflection.Generation,
				FirstTurn:  fromReflection.FirstTurn,
				LastTurn:   fromReflection.LastTurn,
				Clipped:    fromReflection.Clipped,
				Turns:      turns,
				Files:      gathered.Files,
				Targets:    targets,
			}
			if len(ev.Turns) == 0 && len(ev.Files) == 0 {
				result.Manual = true
				return nil
			}
			if s.learnDraft == nil {
				result.Manual = true
				return nil
			}

			route := s.state.ActiveRoute()
			if r, ok := s.state.TurnRoute(); ok {
				route = r
			}
			req := skilldraft.BuildRequest(route.Model, skilldraft.Request{
				Evidence: ev,
				TypeHint: params.TypeHint,
			})
			callCtx, cancel := context.WithTimeout(runCtx, skilldraft.Deadline)
			defer cancel()
			msg, err := s.learnDraft(callCtx, req)
			if err != nil {
				if callCtx.Err() == context.DeadlineExceeded || errors.Is(err, context.DeadlineExceeded) {
					return fmt.Errorf("learning timed out: %w", err)
				}
				return err
			}
			if len(msg.ToolCalls) > 0 {
				return errors.New("learning rejected: the model returned a tool call")
			}
			drafts, _, err := skilldraft.Validate(msg.Content, ev)
			if err != nil {
				return err
			}
			for _, d := range drafts {
				rec := learnDraftRecord{
					Kind:       d.Kind,
					Type:       d.Type,
					Purpose:    d.Purpose,
					Rationale:  d.Rationale,
					Original:   draftOriginal(d),
					Content:    draftOriginal(d),
					Generation: ev.Generation,
					FirstTurn:  ev.FirstTurn,
					LastTurn:   ev.LastTurn,
					Clipped:    ev.Clipped,
				}
				for _, t := range turns {
					for _, ref := range d.Turns {
						if ref == t.Ref {
							rec.Turns = append(rec.Turns, t)
						}
					}
				}
				rec.Files = append(rec.Files, d.Files...)
				switch d.Kind {
				case "new":
					rec.Name = d.Name
					rec.Description = d.Description
					rec.Format = "markdown"
					rec.TargetScope = skills.SourceProject
					rec.TargetSource = d.Name + ".md"
					rec.TargetPath = filepath.Join(s.projectSkillsDir(), d.Name+".md")
				case "refinement":
					target := learnTargetByRef(targets, d.Target)
					rec.TargetRef = d.Target
					rec.TargetScope = target.Scope
					rec.TargetSource = target.Source
					rec.TargetPath = target.Path
					rec.TargetBody = target.Body
					rec.Format = "diff"
				}
				body, err := json.Marshal(rec)
				if err != nil {
					return err
				}
				row, err := dbConn.SaveSkillDraft(s.state.SessionID(), "pending", string(body))
				if err != nil {
					return err
				}
				result.Drafts = append(result.Drafts, skillDraftOf(row, rec))
			}
			return nil
		},
	})
	if err != nil {
		return acpwire.LearnResult{}, err
	}
	return result, nil
}

// LearnManual creates one pending draft with no model call: from the named
// template, or as a refinement of one refinable project skill whose content
// starts as that skill's current body. It refuses an unknown template, a
// target that is not a refinable project skill of this session and an
// untrusted project.
func (s *Session) LearnManual(ctx context.Context, params acpwire.LearnManualParams) (acpwire.SkillDraft, error) {
	if s.closed.Load() {
		return acpwire.SkillDraft{}, errSessionClosed
	}
	if s.state.DB() == nil || s.state.SessionID() == "" {
		return acpwire.SkillDraft{}, errLearnNeedsPersistence
	}
	if !s.state.Trusted() {
		return acpwire.SkillDraft{}, fmt.Errorf("project scope needs a trusted folder")
	}

	var rec learnDraftRecord
	rec.Manual = true
	rec.Purpose = "Manual project skill"
	rec.Rationale = "Created without a model call"

	if targetName := strings.TrimSpace(params.Target); targetName != "" {
		var target skilldraft.Target
		found := false
		for _, t := range s.learnTargets() {
			if t.Ref == targetName || t.Source == targetName {
				target = t
				found = true
				break
			}
		}
		if !found {
			return acpwire.SkillDraft{}, fmt.Errorf("%q is not a refinable project skill of this session", params.Target)
		}
		sk, err := skills.Parse(target.Body)
		if err != nil {
			return acpwire.SkillDraft{}, err
		}
		rec.Kind = "refinement"
		rec.Type = sk.Type
		rec.Original = target.Body
		rec.Content = target.Body
		rec.Format = "markdown"
		rec.TargetRef = target.Ref
		rec.TargetScope = target.Scope
		rec.TargetSource = target.Source
		rec.TargetPath = target.Path
		rec.TargetBody = target.Body
	} else {
		tpl, ok := learnTemplates[strings.TrimSpace(params.Template)]
		if !ok {
			return acpwire.SkillDraft{}, fmt.Errorf("unknown template %q", params.Template)
		}
		markdown := learnTemplateMarkdown(tpl)
		rec.Kind = "new"
		rec.Type = tpl.Type
		rec.Purpose = tpl.Purpose
		rec.Original = markdown
		rec.Content = markdown
		rec.Name = tpl.Name
		rec.Description = tpl.Description
		rec.Format = "markdown"
		rec.TargetScope = skills.SourceProject
		rec.TargetSource = tpl.Name + ".md"
		rec.TargetPath = filepath.Join(s.projectSkillsDir(), tpl.Name+".md")
	}

	body, err := json.Marshal(rec)
	if err != nil {
		return acpwire.SkillDraft{}, err
	}
	row, err := s.state.DB().SaveSkillDraft(s.state.SessionID(), "pending", string(body))
	if err != nil {
		return acpwire.SkillDraft{}, err
	}
	return skillDraftOf(row, rec), nil
}

// draftOriginal is the proposal as generated: the Markdown for a new draft and
// the unified diff for a refinement.
func draftOriginal(d skilldraft.Draft) string {
	if d.Kind == "new" {
		return d.Markdown
	}
	return d.Diff
}

func learnTargetByRef(targets []skilldraft.Target, ref string) skilldraft.Target {
	for _, t := range targets {
		if t.Ref == ref || t.Source == ref {
			return t
		}
	}
	return skilldraft.Target{}
}

// learnTargets lists the session's refinable project skill files: every active
// skill of this session whose resolved winner comes from the project store.
func (s *Session) learnTargets() []skilldraft.Target {
	names := s.state.ActiveSkills()
	if len(names) == 0 {
		return nil
	}
	prefer := s.state.ConfigSnapshot().Skills.PreferShared
	resolved, err := skills.Resolve(s.stores(), prefer)
	if err != nil {
		return nil
	}
	var out []skilldraft.Target
	for _, name := range names {
		res, ok := resolved.ByName[name]
		if !ok || res.Winner.Source != skills.SourceProject {
			continue
		}
		winner := res.Winner
		path := filepath.Join(s.projectSkillsDir(), winner.SourceName)
		if winner.SourceInfo != nil && winner.SourceInfo.IsDir() {
			path = filepath.Join(path, skills.BundleFileName)
		}
		body, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		out = append(out, skilldraft.Target{
			Ref:    name,
			Name:   winner.Skill.Name,
			Scope:  skills.SourceProject,
			Source: winner.SourceName,
			Path:   path,
			Body:   string(body),
		})
	}
	return out
}

// skillDraftOf renders one persisted draft onto the wire with its citations,
// type label and whether a revert is available now.
func skillDraftOf(row db.SkillDraftRow, rec learnDraftRecord) acpwire.SkillDraft {
	var turns []acpwire.SkillDraftCitation
	for _, t := range rec.Turns {
		text := t.Answer
		if text == "" {
			text = t.User
		}
		turns = append(turns, acpwire.SkillDraftCitation{Ref: t.Ref, Text: text, Available: true})
	}
	var files []acpwire.SkillDraftCitation
	for _, f := range rec.Files {
		files = append(files, acpwire.SkillDraftCitation{
			Path:      f.Path,
			StartLine: f.StartLine,
			EndLine:   f.EndLine,
			Text:      f.Text,
		})
	}
	return acpwire.SkillDraft{
		ID:          row.ID,
		Revision:    row.Revision,
		Status:      row.Status,
		Kind:        rec.Kind,
		Type:        rec.Type,
		TypeLabel:   skills.TypeLabel(rec.Type),
		Purpose:     rec.Purpose,
		Rationale:   rec.Rationale,
		Turns:       turns,
		Files:       files,
		Original:    rec.Original,
		Content:     rec.Content,
		TargetScope: rec.TargetScope,
		TargetSource: rec.TargetSource,
		TargetPath:  rec.TargetPath,
		CanRevert:   rec.Applied != nil && row.Status == "applied",
	}
}
