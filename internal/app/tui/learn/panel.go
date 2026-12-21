// Package learn is the TUI drafts panel for /learn: it lists each draft with
// its kind, type label, purpose, rationale, cited turns and files with their
// availability and staleness, its content or diff, destination and shadowing
// preview, and lets the person edit, apply (confirming the displayed content
// and destination and acknowledging stale sources), dismiss or revert it.
package learn

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"marshal/internal/acpwire"
	"marshal/internal/app/tui/chrome"
	"marshal/internal/app/tui/dock"
	"marshal/internal/app/tui/layout"
	"marshal/internal/app/tui/settings"
	"marshal/internal/app/tui/theme"
)

// Service is what the drafts panel asks the session for. acpclient.Session
// satisfies it.
type Service interface {
	LearnManual(ctx context.Context, params acpwire.LearnManualParams) (acpwire.SkillDraft, error)
	EditLearnDraft(ctx context.Context, params acpwire.SkillDraftEditParams) (acpwire.SkillDraft, error)
	ApplyLearnDraft(ctx context.Context, params acpwire.SkillDraftApplyParams) (acpwire.SkillDraft, error)
	DismissLearnDraft(ctx context.Context, params acpwire.SkillDraftResolveParams) (acpwire.SkillDraft, error)
	RevertLearnDraft(ctx context.Context, params acpwire.SkillDraftResolveParams) (acpwire.SkillDraft, error)
}

// skillTypes is the recognized type vocabulary offered by the edit picker.
var skillTypes = []string{
	"", "workflow", "checklist", "template",
	"troubleshooting", "technical-reference", "command-tool-recipe",
}

// Panel is the drafts panel one /learn run opens.
type Panel struct {
	svc   Service
	res   acpwire.LearnResult
	list  *settings.FieldList
	stack []*settings.Frame

	status string
	errMsg string

	armedApply  map[int64]bool
	armedRevert map[int64]bool

	editID      int64
	editContent string
	editType    string

	manualTemplate string
	manualTarget   string
}

var _ dock.Panel = (*Panel)(nil)

// NewPanel builds the drafts panel over svc for one /learn run's result.
func NewPanel(svc Service, res acpwire.LearnResult) *Panel {
	p := &Panel{
		svc:         svc,
		res:         res,
		armedApply:  make(map[int64]bool),
		armedRevert: make(map[int64]bool),
	}
	p.list = settings.NewFieldList(p.buildFields)
	return p
}

// ActiveList returns the FieldList for the current stack depth.
func (p *Panel) ActiveList() *settings.FieldList {
	if len(p.stack) > 0 {
		return settings.FrameList(p.stack[len(p.stack)-1])
	}
	return p.list
}

// setDraft replaces the draft with the same id in the result.
func (p *Panel) setDraft(d acpwire.SkillDraft) {
	for i := range p.res.Drafts {
		if p.res.Drafts[i].ID == d.ID {
			p.res.Drafts[i] = d
			return
		}
	}
	p.res.Drafts = append(p.res.Drafts, d)
}

func (p *Panel) buildFields() []*settings.Field {
	header := settings.NewField("learn.header", "Project skill drafts", settings.KindHeader)
	settings.SetFieldDesc(header, "one /learn run's proposals from this session's evidence — review each draft independently")
	fields := []*settings.Field{header}
	if p.res.RetrievalFailed != "" {
		failed := settings.NewField("learn.retrieval", "Retrieval failed", settings.KindHeader)
		settings.SetFieldDesc(failed, "Retrieval failed: "+p.res.RetrievalFailed)
		fields = append(fields, failed)
	}
	if p.res.Searches > 0 || p.res.Files > 0 || p.res.Bytes > 0 {
		counts := fmt.Sprintf("repository evidence: %d searches · %d files · %d bytes", p.res.Searches, p.res.Files, p.res.Bytes)
		evidence := settings.NewField("learn.counts", counts, settings.KindHeader)
		settings.SetFieldDesc(evidence, "the bounded repository evidence this run gathered, within the fixed caps")
		fields = append(fields, evidence)
	}
	if p.errMsg != "" {
		failed := settings.NewField("learn.error", "error: "+p.errMsg, settings.KindHeader)
		settings.SetFieldDesc(failed, "the run refused and why")
		fields = append(fields, failed)
	}
	if len(p.res.Drafts) == 0 {
		text := "No project skill drafts proposed."
		if p.res.Manual {
			text = "No reusable evidence to draft from — create a skill from a template or edit one below."
		}
		none := settings.NewField("learn.empty", "(none)", settings.KindHeader)
		settings.SetFieldDesc(none, text)
		fields = append(fields, none)
	}

	for _, d := range p.res.Drafts {
		d := d
		title := d.Kind + " · " + d.TypeLabel
		if d.TypeLabel == "" {
			title = d.Kind + " · Uncategorized"
		}
		f := settings.NewField(fmt.Sprintf("draft.%d", d.ID), title, settings.KindDrill)
		settings.SetFieldDesc(f, d.Purpose)
		settings.SetFieldSummary(f, func() string {
			parts := []string{d.Status}
			if d.Stale {
				parts = append(parts, "stale")
			}
			if d.SourceUnavailable {
				parts = append(parts, "source unavailable")
			}
			if d.Shadowing != "" {
				parts = append(parts, "shadows: "+d.Shadowing)
			}
			return strings.Join(parts, " · ")
		})
		settings.SetFieldBuild(f, func() *settings.Frame { return p.detailFrame(d) })
		fields = append(fields, f)
	}

	if p.res.Manual {
		fromTemplate := settings.NewField("manual.template", "Create from template", settings.KindAction)
		settings.SetFieldDesc(fromTemplate, "a new project skill from a named template, with no model call")
		settings.SetFieldAct(fromTemplate, func() tea.Cmd {
			p.manualTemplate = ""
			p.manualTarget = ""
			p.stack = append(p.stack, p.manualFrame())
			return nil
		})
		fields = append(fields, fromTemplate)

		editExisting := settings.NewField("manual.target", "Edit an existing skill", settings.KindAction)
		settings.SetFieldDesc(editExisting, "a refinement of one refinable project skill, with no model call")
		settings.SetFieldAct(editExisting, func() tea.Cmd {
			p.manualTemplate = ""
			p.manualTarget = ""
			p.stack = append(p.stack, p.targetFrame())
			return nil
		})
		fields = append(fields, editExisting)
	}
	return fields
}

func (p *Panel) detailFrame(d acpwire.SkillDraft) *settings.Frame {
	return settings.NewFrame("Draft "+fmt.Sprintf("%d", d.ID), func() []*settings.Field {
		var fields []*settings.Field

		kind := settings.NewField("draft.kind", "Kind", settings.KindScalar)
		settings.SetFieldGetStr(kind, func() string { return d.Kind + " · " + d.TypeLabel })
		fields = append(fields, kind)

		purpose := settings.NewField("draft.purpose", "Purpose", settings.KindScalar)
		settings.SetFieldGetStr(purpose, func() string { return d.Purpose })
		fields = append(fields, purpose)

		rationale := settings.NewField("draft.rationale", "Rationale", settings.KindScalar)
		settings.SetFieldGetStr(rationale, func() string { return d.Rationale })
		fields = append(fields, rationale)

		for i, t := range d.Turns {
			t := t
			c := settings.NewField(fmt.Sprintf("draft.turn.%d", i), "Turn "+t.Ref, settings.KindScalar)
			settings.SetFieldGetStr(c, func() string {
				if !t.Available {
					return "source unavailable"
				}
				return t.Text
			})
			fields = append(fields, c)
		}
		for i, f := range d.Files {
			f := f
			c := settings.NewField(fmt.Sprintf("draft.file.%d", i), f.Path, settings.KindScalar)
			settings.SetFieldGetStr(c, func() string {
				span := fmt.Sprintf("lines %d-%d", f.StartLine, f.EndLine)
				if f.Stale {
					span += " · stale — the source changed since it was captured"
				}
				return span
			})
			fields = append(fields, c)
		}

		if d.Stale || d.SourceUnavailable || d.StaleReason != "" {
			warn := settings.NewField("draft.stale", "Evidence", settings.KindScalar)
			settings.SetFieldGetStr(warn, func() string {
				var parts []string
				if d.Stale {
					parts = append(parts, "stale: "+d.StaleReason)
				}
				if d.SourceUnavailable {
					parts = append(parts, "a cited source is no longer available")
				}
				return strings.Join(parts, " · ")
			})
			fields = append(fields, warn)
		}

		content := settings.NewField("draft.content", "Content", settings.KindScalar)
		settings.SetFieldGetStr(content, func() string { return d.Content })
		fields = append(fields, content)

		dest := settings.NewField("draft.destination", "Destination", settings.KindScalar)
		settings.SetFieldGetStr(dest, func() string {
			if d.TargetPath != "" {
				return d.TargetPath
			}
			return d.TargetScope + " · " + d.TargetSource
		})
		fields = append(fields, dest)

		if d.Shadowing != "" {
			shadow := settings.NewField("draft.shadowing", "Shadowing", settings.KindScalar)
			settings.SetFieldGetStr(shadow, func() string { return d.Shadowing })
			fields = append(fields, shadow)
		}

		life := settings.NewField("draft.lifecycle", "Status", settings.KindScalar)
		settings.SetFieldGetStr(life, func() string {
			return fmt.Sprintf("%s · revision %d", d.Status, d.Revision)
		})
		fields = append(fields, life)

		if d.Error != "" {
			rejected := settings.NewField("draft.error", "Error", settings.KindScalar)
			settings.SetFieldDesc(rejected, "the proposal was rejected alone and why")
			settings.SetFieldGetStr(rejected, func() string { return d.Error })
			fields = append(fields, rejected)
		}

		if d.Status == "pending" {
			edit := settings.NewField("action.edit", "Edit", settings.KindAction)
			settings.SetFieldDesc(edit, "edit the draft's content or type — the original proposal, rationale and citations stay immutable")
			settings.SetFieldAct(edit, func() tea.Cmd {
				p.editID = d.ID
				p.editContent = d.Content
				p.editType = d.Type
				p.stack = append(p.stack, p.editFrame(d))
				return nil
			})
			fields = append(fields, edit)

			id := d.ID
			apply := settings.NewField("action.apply", "Apply", settings.KindAction)
			settings.SetFieldDesc(apply, "write the displayed content and destination into the trusted project's skill store")
			settings.SetFieldActLabel(apply, func() string {
				if p.armedApply[id] {
					return "↵ confirm apply"
				}
				return "↵ apply"
			})
			settings.SetFieldDisarm(apply, func() { delete(p.armedApply, id) })
			settings.SetFieldAct(apply, func() tea.Cmd {
				if !p.armedApply[id] {
					p.armedApply[id] = true
					return nil
				}
				delete(p.armedApply, id)
				return applyCmd(p.svc, d)
			})
			fields = append(fields, apply)

			dismiss := settings.NewField("action.dismiss", "Dismiss", settings.KindAction)
			settings.SetFieldDesc(dismiss, "mark the draft dismissed — a resolved draft is never reopened")
			settings.SetFieldAct(dismiss, func() tea.Cmd {
				return func() tea.Msg {
					updated, err := p.svc.DismissLearnDraft(context.Background(), acpwire.SkillDraftResolveParams{ID: id})
					return draftResultMsg{draft: updated, err: err}
				}
			})
			fields = append(fields, dismiss)
		}
		if d.Status == "applied" && d.CanRevert {
			id := d.ID
			revert := settings.NewField("action.revert", "Revert", settings.KindAction)
			settings.SetFieldDesc(revert, "remove the applied file or restore the bytes it replaced, while the target still matches what ML-04 wrote")
			settings.SetFieldActLabel(revert, func() string {
				if p.armedRevert[id] {
					return "↵ confirm revert"
				}
				return "↵ revert"
			})
			settings.SetFieldDisarm(revert, func() { delete(p.armedRevert, id) })
			settings.SetFieldAct(revert, func() tea.Cmd {
				if !p.armedRevert[id] {
					p.armedRevert[id] = true
					return nil
				}
				delete(p.armedRevert, id)
				return func() tea.Msg {
					updated, err := p.svc.RevertLearnDraft(context.Background(), acpwire.SkillDraftResolveParams{ID: id})
					return draftResultMsg{draft: updated, err: err}
				}
			})
			fields = append(fields, revert)
		}
		return fields
	})
}

func (p *Panel) editFrame(d acpwire.SkillDraft) *settings.Frame {
	return settings.NewFrame("Edit draft", func() []*settings.Field {
		var fields []*settings.Field

		content := settings.NewField("edit.content", "Content or diff", settings.KindScalar)
		settings.SetFieldGetStr(content, func() string { return p.editContent })
		settings.SetFieldSetStr(content, func(v string) error {
			p.editContent = v
			return nil
		})
		fields = append(fields, content)

		typ := settings.NewField("edit.type", "Type", settings.KindEnum)
		settings.SetFieldDesc(typ, "one recognized type, or Uncategorized")
		settings.SetFieldOptions(typ, func() []string { return skillTypes })
		settings.SetFieldGetStr(typ, func() string { return p.editType })
		settings.SetFieldSetStr(typ, func(v string) error {
			p.editType = v
			return nil
		})
		fields = append(fields, typ)

		save := settings.NewField("edit.save", "Save edit", settings.KindAction)
		settings.SetFieldDesc(save, "replace the pending draft's content or type when its revision still matches")
		settings.SetFieldAct(save, func() tea.Cmd {
			id, revision := p.editID, d.Revision
			content, typ := p.editContent, p.editType
			return func() tea.Msg {
				updated, err := p.svc.EditLearnDraft(context.Background(), acpwire.SkillDraftEditParams{
					ID: id, Revision: revision, Content: content, Type: typ,
				})
				return editResultMsg{draft: updated, err: err}
			}
		})
		fields = append(fields, save)
		return fields
	})
}

func (p *Panel) manualFrame() *settings.Frame {
	return settings.NewFrame("Create from template", func() []*settings.Field {
		var fields []*settings.Field

		tpl := settings.NewField("manual.template", "Template", settings.KindEnum)
		settings.SetFieldDesc(tpl, "one named template, for a new project skill")
		settings.SetFieldOptions(tpl, func() []string { return skillTypes })
		settings.SetFieldGetStr(tpl, func() string { return p.manualTemplate })
		settings.SetFieldSetStr(tpl, func(v string) error {
			p.manualTemplate = v
			return nil
		})
		fields = append(fields, tpl)

		create := settings.NewField("manual.create", "Create", settings.KindAction)
		settings.SetFieldDesc(create, "one pending draft with no model call")
		settings.SetFieldAct(create, func() tea.Cmd {
			template := p.manualTemplate
			return func() tea.Msg {
				updated, err := p.svc.LearnManual(context.Background(), acpwire.LearnManualParams{Template: template})
				return manualResultMsg{draft: updated, err: err}
			}
		})
		fields = append(fields, create)
		return fields
	})
}

func (p *Panel) targetFrame() *settings.Frame {
	return settings.NewFrame("Edit an existing skill", func() []*settings.Field {
		var fields []*settings.Field

		target := settings.NewField("manual.target", "Skill", settings.KindScalar)
		settings.SetFieldDesc(target, "a refinable project skill of this session")
		settings.SetFieldGetStr(target, func() string { return p.manualTarget })
		settings.SetFieldSetStr(target, func(v string) error {
			p.manualTarget = v
			return nil
		})
		fields = append(fields, target)

		edit := settings.NewField("manual.edit", "Edit", settings.KindAction)
		settings.SetFieldDesc(edit, "one pending refinement draft whose content starts at the skill's current body")
		settings.SetFieldAct(edit, func() tea.Cmd {
			targetName := p.manualTarget
			return func() tea.Msg {
				updated, err := p.svc.LearnManual(context.Background(), acpwire.LearnManualParams{Target: targetName})
				return manualResultMsg{draft: updated, err: err}
			}
		})
		fields = append(fields, edit)
		return fields
	})
}

func applyCmd(svc Service, d acpwire.SkillDraft) tea.Cmd {
	return func() tea.Msg {
		// Confirm the displayed content and destination, and acknowledge a
		// stale evidence snapshot.
		updated, err := svc.ApplyLearnDraft(context.Background(), acpwire.SkillDraftApplyParams{
			ID:         d.ID,
			Revision:   d.Revision,
			Content:    d.Content,
			TargetPath: d.TargetPath,
			AckStale:   d.Stale,
		})
		return draftResultMsg{draft: updated, err: err}
	}
}

type draftResultMsg struct {
	draft acpwire.SkillDraft
	err   error
}

type editResultMsg struct {
	draft acpwire.SkillDraft
	err   error
}

type manualResultMsg struct {
	draft acpwire.SkillDraft
	err   error
}

// OwnsMsg claims this panel's async result messages so the dock host
// delivers them.
func (p *Panel) OwnsMsg(msg tea.Msg) bool {
	switch msg.(type) {
	case draftResultMsg, editResultMsg, manualResultMsg:
		return true
	}
	return false
}

func (p *Panel) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case draftResultMsg:
		if msg.err != nil {
			p.errMsg = msg.err.Error()
			return nil
		}
		p.errMsg = ""
		p.setDraft(msg.draft)
		switch msg.draft.Status {
		case "applied":
			p.status = fmt.Sprintf("applied %s — the resolver selects it in a later session", msg.draft.TargetSource)
		case "reverted":
			p.status = fmt.Sprintf("reverted %s", msg.draft.TargetSource)
		case "dismissed":
			p.status = fmt.Sprintf("dismissed %s", msg.draft.TargetSource)
		}
		p.ActiveList().Refresh()
		p.list.Refresh()
		return nil
	case editResultMsg:
		if msg.err != nil {
			p.errMsg = msg.err.Error()
			return nil
		}
		p.errMsg = ""
		p.setDraft(msg.draft)
		p.status = fmt.Sprintf("edited draft %d", msg.draft.ID)
		if len(p.stack) > 0 {
			p.stack = p.stack[:len(p.stack)-1]
		}
		p.ActiveList().Refresh()
		p.list.Refresh()
		return nil
	case manualResultMsg:
		if msg.err != nil {
			p.errMsg = msg.err.Error()
			return nil
		}
		p.errMsg = ""
		p.res.Drafts = append(p.res.Drafts, msg.draft)
		p.status = fmt.Sprintf("created draft %d — review it below", msg.draft.ID)
		if len(p.stack) > 0 {
			p.stack = p.stack[:len(p.stack)-1]
		}
		p.ActiveList().Refresh()
		p.list.Refresh()
		return nil
	case tea.KeyPressMsg:
		if msg.Code == tea.KeyEscape {
			if l := p.ActiveList(); l.Editing() {
				return settings.FieldListUpdate(l, msg)
			}
			p.ActiveList().DisarmCurrent()
			if len(p.stack) > 0 {
				p.stack = p.stack[:len(p.stack)-1]
				return nil
			}
			return func() tea.Msg { return settings.BrowserClosedMsg{} }
		}
		l := p.ActiveList()
		switch msg.String() {
		case "up", "down":
			return settings.FieldListUpdate(l, msg)
		case "enter":
			cmd := settings.FieldListUpdate(l, msg)
			if f := settings.FieldListTakePushRequest(l); f != nil {
				p.stack = append(p.stack, f)
			}
			return cmd
		default:
			return settings.FieldListUpdate(l, msg)
		}
	}
	return nil
}

func (p *Panel) View(width, maxHeight int) string {
	if maxHeight < 4 {
		return ""
	}
	pw := layout.PanelWidth(width)
	l := p.ActiveList()
	settings.FieldListSetSize(l, pw-3, maxHeight-4)
	header := "/learn · drafts"
	if len(p.stack) > 0 {
		header = settings.FrameTitle(p.stack[len(p.stack)-1])
	}
	body := header + "\n" + l.View()
	footer := fmt.Sprintf("%d draft(s)", len(p.res.Drafts))
	if p.status != "" {
		footer += " · " + p.status
	}
	content := body + "\n" + chrome.TertiaryStyle().Render(footer)
	return chrome.PanelWithHints("Learn", "", content, pw, min(lipgloss.Height(content)+1, maxHeight), true, theme.Current())
}

// Sizing reports the panel's height-budget hint.
func (p *Panel) Sizing() dock.Sizing { return dock.Docked }
