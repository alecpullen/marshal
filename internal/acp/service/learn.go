package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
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

// learnCanceled is the error a cancelled or timed-out /learn run returns.
// It is checked after the provider call too: a provider that ignores its
// context can still return a successful reply after a Stop or the inference
// deadline, and that reply must not be persisted as a draft.
func learnCanceled(ctxErr error) error {
	if errors.Is(ctxErr, context.DeadlineExceeded) {
		return fmt.Errorf("learning timed out: %w", ctxErr)
	}
	return ctxErr
}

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
			// The provider can ignore its context and return a result after
			// a Stop or the inference deadline: a cancelled or timed-out run
			// must not persist a draft even when the reply looks valid.
			if ctxErr := callCtx.Err(); ctxErr != nil {
				return learnCanceled(ctxErr)
			}
			if len(msg.ToolCalls) > 0 {
				return errors.New("learning rejected: the model returned a tool call")
			}
			drafts, _, err := skilldraft.Validate(msg.Content, ev)
			if err != nil {
				return err
			}
			// Stop wins until the durable commit boundary: re-check after
			// validation so a stop that landed while validating does not
			// persist a draft.
			if ctxErr := runCtx.Err(); ctxErr != nil {
				return learnCanceled(ctxErr)
			}
			if s.closed.Load() {
				return errSessionClosed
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
				result.Drafts = append(result.Drafts, s.learnDraftWire(row, rec))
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
	return s.learnDraftWire(row, rec), nil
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

// sha256Hex returns the hex SHA-256 of s, the hash skilldraft.Gather
// records for a captured excerpt and ML-04 records for a written file.
func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// readLearnExcerpt re-reads a captured excerpt: lines startLine-endLine as
// the adapter captured them, so a hash comparison tells whether the source
// changed.
func (s *Session) readLearnExcerpt(rel string, startLine, endLine int) (string, error) {
	if rel == "" || filepath.IsAbs(rel) || !filepath.IsLocal(filepath.FromSlash(rel)) {
		return "", fmt.Errorf("invalid excerpt path %q", rel)
	}
	raw, err := os.ReadFile(filepath.Join(s.state.WorkingDir, filepath.FromSlash(rel)))
	if err != nil {
		return "", err
	}
	content := strings.TrimSuffix(string(raw), "\n")
	var lines []string
	if content != "" {
		lines = strings.Split(content, "\n")
	}
	start, end := startLine, endLine
	if start <= 0 && end <= 0 {
		start, end = 1, len(lines)
	}
	if start < 1 {
		start = 1
	}
	if end <= 0 || end > len(lines) {
		end = len(lines)
	}
	if start > len(lines) || end < start {
		return "", nil
	}
	return strings.Join(lines[start-1:end], "\n") + "\n", nil
}

// learnCitationState is one record's citations recomputed from the
// workspace and session now: a cited file whose current bytes differ from
// the capture is stale, and a cited turn whose source is gone from the
// session is unavailable.
type learnCitationState struct {
	fileStale        []bool
	turnUnavailable  []bool
	staleFiles       int
	unavailableTurns int
}

func (s *Session) learnCitationState(rec learnDraftRecord) learnCitationState {
	st := learnCitationState{
		fileStale:       make([]bool, len(rec.Files)),
		turnUnavailable: make([]bool, len(rec.Turns)),
	}
	present := make(map[int64]bool)
	for _, m := range s.state.Messages() {
		present[m.ID] = true
	}
	for i, t := range rec.Turns {
		id, err := strconv.ParseInt(t.Ref, 10, 64)
		if err != nil || !present[id] {
			st.turnUnavailable[i] = true
			st.unavailableTurns++
		}
	}
	for i, f := range rec.Files {
		text, err := s.readLearnExcerpt(f.Path, f.StartLine, f.EndLine)
		if err != nil || sha256Hex(text) != f.Hash {
			st.fileStale[i] = true
			st.staleFiles++
		}
	}
	return st
}

// learnDeclaredName is the declared skill name a draft is reviewed under:
// the current content's frontmatter name for a new draft, or the target
// skill's for a refinement.
func learnDeclaredName(rec learnDraftRecord) string {
	if rec.Kind == "refinement" {
		if sk, err := skills.Parse(rec.TargetBody); err == nil && sk.Name != "" {
			return sk.Name
		}
		return rec.TargetRef
	}
	if sk, err := skills.Parse(rec.Content); err == nil && sk.Name != "" {
		return sk.Name
	}
	return rec.Name
}

// learnShadowing describes the copy that currently resolves for the draft's
// declared name when it is not the project copy applying would write.
func (s *Session) learnShadowing(rec learnDraftRecord) string {
	name := learnDeclaredName(rec)
	if name == "" {
		return ""
	}
	prefer := s.state.ConfigSnapshot().Skills.PreferShared
	resolved, err := skills.Resolve(s.stores(), prefer)
	if err != nil {
		return ""
	}
	res, ok := resolved.ByName[name]
	if !ok {
		return ""
	}
	w := res.Winner
	if w.Source == skills.SourceProject && w.SourceName == rec.TargetSource {
		return ""
	}
	return fmt.Sprintf("%s copy %s currently wins", w.Source, w.SourceName)
}

// learnDraftWire renders one persisted draft onto the wire with its
// citations recomputed now, its type label, its shadowing preview and
// whether a revert is available now.
func (s *Session) learnDraftWire(row db.SkillDraftRow, rec learnDraftRecord) acpwire.SkillDraft {
	cites := s.learnCitationState(rec)
	var turns []acpwire.SkillDraftCitation
	for i, t := range rec.Turns {
		text := t.Answer
		if text == "" {
			text = t.User
		}
		turns = append(turns, acpwire.SkillDraftCitation{
			Ref:       t.Ref,
			Text:      text,
			Available: !cites.turnUnavailable[i],
		})
	}
	var files []acpwire.SkillDraftCitation
	var reasons []string
	for i, f := range rec.Files {
		files = append(files, acpwire.SkillDraftCitation{
			Path:      f.Path,
			StartLine: f.StartLine,
			EndLine:   f.EndLine,
			Text:      f.Text,
			Stale:     cites.fileStale[i],
		})
		if cites.fileStale[i] {
			reasons = append(reasons, fmt.Sprintf("%s changed since it was captured", f.Path))
		}
	}
	draft := acpwire.SkillDraft{
		ID:                row.ID,
		Revision:          row.Revision,
		Status:            row.Status,
		Kind:              rec.Kind,
		Type:              rec.Type,
		TypeLabel:         skills.TypeLabel(rec.Type),
		Purpose:           rec.Purpose,
		Rationale:         rec.Rationale,
		Turns:             turns,
		Files:             files,
		Original:          rec.Original,
		Content:           rec.Content,
		TargetScope:       rec.TargetScope,
		TargetSource:      rec.TargetSource,
		TargetPath:        rec.TargetPath,
		Shadowing:         s.learnShadowing(rec),
		Stale:             cites.staleFiles > 0,
		SourceUnavailable: cites.unavailableTurns > 0,
	}
	if len(reasons) > 0 {
		draft.StaleReason = strings.Join(reasons, "; ")
	}
	if row.Status == "applied" && rec.Applied != nil && rec.Applied.Path != "" {
		if current, err := os.ReadFile(rec.Applied.Path); err == nil && sha256Hex(string(current)) == rec.Applied.Hash {
			draft.CanRevert = true
		}
	}
	return draft
}

// loadLearnDraft reads one of the session's draft rows with its body.
func (s *Session) loadLearnDraft(id int64) (db.SkillDraftRow, learnDraftRecord, bool) {
	rows, err := s.state.DB().ListSkillDrafts(s.state.SessionID())
	if err != nil {
		return db.SkillDraftRow{}, learnDraftRecord{}, false
	}
	for _, row := range rows {
		if row.ID != id {
			continue
		}
		var rec learnDraftRecord
		if err := json.Unmarshal([]byte(row.Body), &rec); err != nil {
			return db.SkillDraftRow{}, learnDraftRecord{}, false
		}
		return row, rec, true
	}
	return db.SkillDraftRow{}, learnDraftRecord{}, false
}

// LearnDrafts lists the session's drafts, pending and resolved,
// recomputing each citation now: a cited file whose current bytes differ
// from the capture marks the draft stale, and a cited turn whose source is
// gone marks it source-unavailable.
func (s *Session) LearnDrafts(ctx context.Context) ([]acpwire.SkillDraft, error) {
	if s.closed.Load() {
		return nil, errSessionClosed
	}
	if s.state.DB() == nil || s.state.SessionID() == "" {
		return nil, errLearnNeedsPersistence
	}
	rows, err := s.state.DB().ListSkillDrafts(s.state.SessionID())
	if err != nil {
		return nil, err
	}
	out := make([]acpwire.SkillDraft, 0, len(rows))
	for _, row := range rows {
		var rec learnDraftRecord
		if err := json.Unmarshal([]byte(row.Body), &rec); err != nil {
			return nil, err
		}
		out = append(out, s.learnDraftWire(row, rec))
	}
	return out, nil
}

// EditLearnDraft replaces a pending draft's content or type when its
// revision still matches; the original proposal, rationale and citations
// are immutable.
func (s *Session) EditLearnDraft(ctx context.Context, params acpwire.SkillDraftEditParams) (acpwire.SkillDraft, error) {
	if s.closed.Load() {
		return acpwire.SkillDraft{}, errSessionClosed
	}
	if s.state.DB() == nil || s.state.SessionID() == "" {
		return acpwire.SkillDraft{}, errLearnNeedsPersistence
	}
	row, rec, ok := s.loadLearnDraft(params.ID)
	if !ok {
		return acpwire.SkillDraft{}, fmt.Errorf("no draft with id %d", params.ID)
	}
	if row.Status != "pending" {
		return acpwire.SkillDraft{}, fmt.Errorf("draft %d is already %s", row.ID, row.Status)
	}
	if row.Revision != params.Revision {
		return acpwire.SkillDraft{}, fmt.Errorf("%w: draft %d changed since it was read", db.ErrStaleRevision, row.ID)
	}
	if params.Type != "" {
		typ := skills.NormalizeType(params.Type)
		if typ == "" {
			return acpwire.SkillDraft{}, fmt.Errorf("unrecognized skill type %q", params.Type)
		}
		rec.Type = typ
	}
	if params.Content != "" {
		rec.Content = params.Content
		if rec.Kind == "new" {
			if sk, err := skills.Parse(rec.Content); err == nil {
				rec.Name = sk.Name
				rec.Description = sk.Description
				rec.TargetSource = sk.Name + ".md"
				rec.TargetPath = filepath.Join(s.projectSkillsDir(), sk.Name+".md")
			}
		}
	}
	body, err := json.Marshal(rec)
	if err != nil {
		return acpwire.SkillDraft{}, err
	}
	updated, err := s.state.DB().UpdateSkillDraft(row.ID, params.Revision, row.Status, string(body))
	if err != nil {
		return acpwire.SkillDraft{}, err
	}
	return s.learnDraftWire(updated, rec), nil
}

// learnStoreRel returns path's position inside the project skill store, or
// false when the path escapes the store.
func (s *Session) learnStoreRel(path string) (string, bool) {
	rel, err := filepath.Rel(s.projectSkillsDir(), path)
	if err != nil || rel == "." || filepath.IsAbs(rel) || !filepath.IsLocal(rel) {
		return "", false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return rel, true
}

// validSkillTargetRel reports whether rel inside the project store names one
// skill Markdown file: a flat <name>.md file or a bundle's <name>/SKILL.md.
func validSkillTargetRel(rel string) bool {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	switch len(parts) {
	case 1:
		return parts[0] != "" && strings.HasSuffix(parts[0], ".md") && parts[0] != ".md"
	case 2:
		return parts[0] != "" && parts[0] != "." && parts[1] == skills.BundleFileName
	default:
		return false
	}
}

// learnSourceName is the copy's source name inside the project store for a
// store-relative skill path.
func learnSourceName(rel string) string {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) == 2 && parts[1] == skills.BundleFileName {
		return parts[0]
	}
	return parts[0]
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// writeLearnFile writes data to path through a temp file beside it and a
// rename, creating the parent directory for a new skill and keeping an
// existing file's permissions.
func writeLearnFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	perm := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		perm = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(dir, ".marshal-learn-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(name)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// verifyLearnedSkill checks that the written bytes parse and that the
// ordinary resolver now selects the written copy.
func (s *Session) verifyLearnedSkill(path, body string) error {
	sk, err := skills.Parse(body)
	if err != nil {
		return fmt.Errorf("written skill does not parse: %w", err)
	}
	prefer := s.state.ConfigSnapshot().Skills.PreferShared
	resolved, err := skills.Resolve(s.stores(), prefer)
	if err != nil {
		return err
	}
	res, ok := resolved.ByName[sk.Name]
	if !ok {
		return fmt.Errorf("the resolver does not select the written %q", sk.Name)
	}
	rel, err := filepath.Rel(s.projectSkillsDir(), path)
	if err == nil && res.Winner.Source == skills.SourceProject && res.Winner.SourceName == learnSourceName(rel) {
		return nil
	}
	return fmt.Errorf("the resolver does not select the written %q", sk.Name)
}

// ApplyLearnDraft writes a pending draft's reviewed content into the
// trusted project's .marshal/skills/ store. It refuses an untrusted
// project, a stale revision, a content or destination that differs from
// what the session holds, a stale evidence snapshot without AckStale, a
// draft whose every cited turn is gone, an invalid skill name, a path
// outside the store, an ambiguous target and a target that changed since
// review — writing nothing. It writes one flat Markdown file (or replaces
// one refinement target), validates the bytes with skills.Parse and checks
// that skills.Resolve now selects them.
func (s *Session) ApplyLearnDraft(ctx context.Context, params acpwire.SkillDraftApplyParams) (acpwire.SkillDraft, error) {
	if s.closed.Load() {
		return acpwire.SkillDraft{}, errSessionClosed
	}
	if s.state.DB() == nil || s.state.SessionID() == "" {
		return acpwire.SkillDraft{}, errLearnNeedsPersistence
	}
	row, rec, ok := s.loadLearnDraft(params.ID)
	if !ok {
		return acpwire.SkillDraft{}, fmt.Errorf("no draft with id %d", params.ID)
	}
	if !s.state.Trusted() {
		return acpwire.SkillDraft{}, fmt.Errorf("project scope needs a trusted folder")
	}
	if row.Status != "pending" {
		return acpwire.SkillDraft{}, fmt.Errorf("draft %d is already %s", row.ID, row.Status)
	}
	if row.Revision != params.Revision {
		return acpwire.SkillDraft{}, fmt.Errorf("%w: draft %d changed since it was reviewed", db.ErrStaleRevision, row.ID)
	}
	if params.Content != rec.Content {
		return acpwire.SkillDraft{}, fmt.Errorf("the content differs from the draft the session holds — reopen the draft")
	}
	cites := s.learnCitationState(rec)
	if cites.staleFiles > 0 && !params.AckStale {
		return acpwire.SkillDraft{}, fmt.Errorf("cited evidence changed since it was captured — acknowledge the stale sources before applying")
	}
	if len(rec.Turns) > 0 && cites.unavailableTurns == len(rec.Turns) {
		return acpwire.SkillDraft{}, fmt.Errorf("every cited turn is gone — nothing grounds this draft")
	}
	if params.TargetPath != "" && params.TargetPath != rec.TargetPath {
		return acpwire.SkillDraft{}, fmt.Errorf("the destination differs from the draft the session holds — reopen the draft")
	}

	var (
		path     string
		newBody  string
		previous string
	)
	switch rec.Kind {
	case "new":
		sk, err := skills.Parse(rec.Content)
		if err != nil {
			return acpwire.SkillDraft{}, fmt.Errorf("draft content does not parse: %w", err)
		}
		if !skills.ValidName(sk.Name) {
			return acpwire.SkillDraft{}, fmt.Errorf("invalid skill name %q", sk.Name)
		}
		dir := s.projectSkillsDir()
		path = filepath.Join(dir, sk.Name+".md")
		if _, inside := s.learnStoreRel(path); !inside {
			return acpwire.SkillDraft{}, fmt.Errorf("path %q is outside the project skill store", path)
		}
		if fileExists(path) || fileExists(filepath.Join(dir, sk.Name, skills.BundleFileName)) {
			return acpwire.SkillDraft{}, fmt.Errorf("ambiguous target: a project skill named %q already exists", sk.Name)
		}
		newBody = rec.Content
	case "refinement":
		if rec.TargetScope != skills.SourceProject {
			return acpwire.SkillDraft{}, fmt.Errorf("cannot apply to a %s skill — only Marshal-managed project copies are writable", rec.TargetScope)
		}
		path = rec.TargetPath
		rel, inside := s.learnStoreRel(path)
		if !inside || !validSkillTargetRel(rel) {
			return acpwire.SkillDraft{}, fmt.Errorf("path %q is outside the project skill store", path)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return acpwire.SkillDraft{}, fmt.Errorf("target changed since it was reviewed: %w", err)
		}
		if string(raw) != rec.TargetBody {
			return acpwire.SkillDraft{}, fmt.Errorf("target %s changed since it was reviewed", rel)
		}
		previous = string(raw)
		if rec.Format == "diff" {
			applied, err := skilldraft.ApplyDiff(previous, rec.Content)
			if err != nil {
				return acpwire.SkillDraft{}, fmt.Errorf("draft diff does not apply: %w", err)
			}
			newBody = applied
		} else {
			newBody = rec.Content
		}
	default:
		return acpwire.SkillDraft{}, fmt.Errorf("unknown draft kind %q", rec.Kind)
	}

	if _, err := skills.Parse(newBody); err != nil {
		return acpwire.SkillDraft{}, fmt.Errorf("draft content does not parse: %w", err)
	}

	restore := func() {
		if rec.Kind == "new" {
			_ = os.Remove(path)
			return
		}
		_ = writeLearnFile(path, []byte(previous))
	}
	if err := writeLearnFile(path, []byte(newBody)); err != nil {
		return acpwire.SkillDraft{}, err
	}
	if err := s.verifyLearnedSkill(path, newBody); err != nil {
		restore()
		return acpwire.SkillDraft{}, err
	}

	rec.Applied = &learnDraftApplied{Path: path, Hash: sha256Hex(newBody)}
	if rec.Kind == "refinement" {
		rec.Applied.Previous = previous
	}
	body, err := json.Marshal(rec)
	if err != nil {
		restore()
		return acpwire.SkillDraft{}, err
	}
	updated, err := s.state.DB().UpdateSkillDraft(row.ID, row.Revision, "applied", string(body))
	if err != nil {
		restore()
		return acpwire.SkillDraft{}, err
	}
	return s.learnDraftWire(updated, rec), nil
}

// DismissLearnDraft marks a pending draft dismissed. A resolved draft is
// never reopened.
func (s *Session) DismissLearnDraft(ctx context.Context, params acpwire.SkillDraftResolveParams) (acpwire.SkillDraft, error) {
	if s.closed.Load() {
		return acpwire.SkillDraft{}, errSessionClosed
	}
	if s.state.DB() == nil || s.state.SessionID() == "" {
		return acpwire.SkillDraft{}, errLearnNeedsPersistence
	}
	row, rec, ok := s.loadLearnDraft(params.ID)
	if !ok {
		return acpwire.SkillDraft{}, fmt.Errorf("no draft with id %d", params.ID)
	}
	if row.Status != "pending" {
		return s.learnDraftWire(row, rec), nil
	}
	body, err := json.Marshal(rec)
	if err != nil {
		return acpwire.SkillDraft{}, err
	}
	updated, err := s.state.DB().UpdateSkillDraft(row.ID, row.Revision, "dismissed", string(body))
	if err != nil {
		return acpwire.SkillDraft{}, err
	}
	return s.learnDraftWire(updated, rec), nil
}

// RevertLearnDraft removes the file an applied new-skill draft created, or
// restores the bytes its refinement replaced, only while the target still
// matches what ML-04 wrote.
func (s *Session) RevertLearnDraft(ctx context.Context, params acpwire.SkillDraftResolveParams) (acpwire.SkillDraft, error) {
	if s.closed.Load() {
		return acpwire.SkillDraft{}, errSessionClosed
	}
	if s.state.DB() == nil || s.state.SessionID() == "" {
		return acpwire.SkillDraft{}, errLearnNeedsPersistence
	}
	row, rec, ok := s.loadLearnDraft(params.ID)
	if !ok {
		return acpwire.SkillDraft{}, fmt.Errorf("no draft with id %d", params.ID)
	}
	if row.Status != "applied" || rec.Applied == nil {
		return acpwire.SkillDraft{}, fmt.Errorf("draft %d is not applied", row.ID)
	}
	if !s.state.Trusted() {
		return acpwire.SkillDraft{}, fmt.Errorf("project scope needs a trusted folder")
	}
	current, err := os.ReadFile(rec.Applied.Path)
	if err != nil {
		return acpwire.SkillDraft{}, fmt.Errorf("the target changed since it was applied: %w", err)
	}
	if sha256Hex(string(current)) != rec.Applied.Hash {
		return acpwire.SkillDraft{}, fmt.Errorf("the target changed since it was applied — nothing to revert")
	}
	if rec.Kind == "new" {
		if err := os.Remove(rec.Applied.Path); err != nil {
			return acpwire.SkillDraft{}, err
		}
	} else {
		if err := writeLearnFile(rec.Applied.Path, []byte(rec.Applied.Previous)); err != nil {
			return acpwire.SkillDraft{}, err
		}
	}
	rec.Applied = nil
	body, err := json.Marshal(rec)
	if err != nil {
		return acpwire.SkillDraft{}, err
	}
	updated, err := s.state.DB().UpdateSkillDraft(row.ID, row.Revision, "reverted", string(body))
	if err != nil {
		return acpwire.SkillDraft{}, err
	}
	return s.learnDraftWire(updated, rec), nil
}
