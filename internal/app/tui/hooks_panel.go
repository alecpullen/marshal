package tui

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"marshal/internal/acpwire"
	"marshal/internal/app/tui/chrome"
	"marshal/internal/app/tui/dock"
	"marshal/internal/app/tui/fuzzy"
	"marshal/internal/app/tui/layout"
	"marshal/internal/app/tui/textfield"
	"marshal/internal/app/tui/theme"
	"marshal/internal/strutil"
)

type hooksPage string

const (
	hooksPageList     hooksPage = "list"
	hooksPageDetail   hooksPage = "detail"
	hooksPageReview   hooksPage = "review"
	hooksPageActivity hooksPage = "activity"
	hooksPageForm     hooksPage = "form"
	hooksPageSample   hooksPage = "sample"
)

// hooksRequestMsg asks the model to dispatch one session/hooks call for a
// panel. The panel does not call the session itself: the call runs off the
// Update goroutine through the model's queue.
type hooksRequestMsg struct {
	panel *hooksPanel
	req   acpwire.HooksRequest
}

// hooksClosedMsg asks the model to close the hooks panel. The panel pointer
// keeps a delayed close from closing a panel opened in between.
type hooksClosedMsg struct{ panel *hooksPanel }

// hooksAction is one selectable action on the detail or sample page.
type hooksAction struct {
	label  string
	key    string
	reason string // non-empty when the action is unavailable
}

type hooksFormField struct {
	key     string
	label   string
	kind    string // "text", "toggle", "action"
	options []string
}

type hooksForm struct {
	values map[string]string
	// seeded holds the user-global settings as they were read when the form
	// opened. A save sends a global field only when the user changed it, so
	// saving an entry never rewrites settings the person did not touch.
	seeded map[string]string
	focus  int
	input  textfield.Model
	key    string
	fields []hooksFormField
}

type hooksSample struct {
	target  acpwire.HookInfo
	req     acpwire.HooksRequest
	input   textfield.Model
	action  int
	mode    string // "preview" or "test": the mode of the last request/result
	confirm bool
	result  *acpwire.HookResult
	errCode string
	reason  string
	done    bool
}

// hooksPanel is the TUI management surface for hooks (session/hooks). It
// keeps no policy and computes no consent: every state and identifier comes
// from the agent's reply, and every write sends the revision it was read at.
type hooksPanel struct {
	pages          []hooksPage
	filter         textfield.Model
	listFocus      int // 0 filter, 1 list
	cursor         int
	detail         *acpwire.HookInfo
	detailLoad     bool
	detailAction   int
	detailScroll   int
	actions        []hooksAction
	reviewSel      map[string]bool
	reviewCur      int
	activity       *acpwire.HooksReply
	activityScroll int
	form           *hooksForm
	sample         *hooksSample
	activityFilter *acpwire.HookInfo

	last    *acpwire.HooksReply
	items   []acpwire.HookInfo
	visible []acpwire.HookInfo
	busy    bool
	stale   bool
	err     string
	notice  string

	seq        int // last request serial issued
	pendingSeq int // serial of the request in flight

	width  int
	height int
}

var _ dock.Panel = (*hooksPanel)(nil)

func newHooksPanel() *hooksPanel {
	p := &hooksPanel{
		pages:     []hooksPage{hooksPageList},
		filter:    textfield.New(),
		reviewSel: map[string]bool{},
	}
	p.filter.SetVirtualCursor(true)
	p.filter.Focus()
	return p
}

func (p *hooksPanel) page() hooksPage {
	if len(p.pages) == 0 {
		return hooksPageList
	}
	return p.pages[len(p.pages)-1]
}

func (p *hooksPanel) push(page hooksPage) {
	p.pages = append(p.pages, page)
}

func (p *hooksPanel) pop() bool {
	if len(p.pages) <= 1 {
		return false
	}
	p.pages = p.pages[:len(p.pages)-1]
	return true
}

// start issues one request: it bumps the serial, marks the panel busy and
// returns the command that hands the request to the model. A request while
// another is in flight is refused so a double Enter cannot submit twice.
func (p *hooksPanel) start(req acpwire.HooksRequest) tea.Cmd {
	if p.busy {
		p.err = "A request is still in flight; wait for it to finish."
		return nil
	}
	p.seq++
	p.pendingSeq = p.seq
	p.busy = true
	p.err = ""
	msg := hooksRequestMsg{panel: p, req: req}
	return func() tea.Msg { return msg }
}

func (p *hooksPanel) refreshCmd() tea.Cmd {
	return p.start(acpwire.HooksRequest{Action: "list"})
}

func (p *hooksPanel) listCmd() tea.Cmd {
	return p.start(acpwire.HooksRequest{Action: "list"})
}

func (p *hooksPanel) revision() string {
	if p.last != nil {
		return p.last.Revision
	}
	return ""
}

func hookKey(source, id string) string { return source + "\x00" + id }

func (p *hooksPanel) rebuildVisible() {
	p.visible = nil
	query := strings.TrimSpace(p.filter.Value())
	items := make([]acpwire.HookInfo, 0, len(p.items))
	for _, it := range p.items {
		items = append(items, it)
	}
	// Reviewable states first, then built-in, global, project, stable within
	// each group.
	sort.SliceStable(items, func(i, j int) bool {
		if ri, rj := groupRank(items[i]), groupRank(items[j]); ri != rj {
			return ri < rj
		}
		return false
	})
	if query == "" {
		p.visible = items
	} else {
		hay := make([]string, len(items))
		for i, it := range items {
			hay[i] = it.Source + ":" + it.ID + " " + it.Definition.Name + " " + it.ID
		}
		ranked := fuzzy.Rank(query, hay)
		// Keep the groups contiguous: fuzzy rank orders within each group,
		// while the review/built-in/global/project order holds across them.
		order := make(map[int]int, len(ranked))
		for rank, idx := range ranked {
			order[idx] = rank
		}
		sort.SliceStable(ranked, func(i, j int) bool {
			ri, rj := groupRank(items[ranked[i]]), groupRank(items[ranked[j]])
			if ri != rj {
				return ri < rj
			}
			return order[ranked[i]] < order[ranked[j]]
		})
		for _, idx := range ranked {
			p.visible = append(p.visible, items[idx])
		}
	}
	if p.cursor >= len(p.visible) {
		p.cursor = max(len(p.visible)-1, 0)
	}
}

func groupRank(info acpwire.HookInfo) int {
	switch info.State {
	case "needs_approval", "changed", "unavailable":
		if info.Source != "builtin" {
			return 0
		}
	case "invalid":
		return 4
	}
	switch info.Source {
	case "builtin":
		return 1
	case "global":
		return 2
	case "project":
		return 3
	}
	return 4
}

func groupName(info acpwire.HookInfo) string {
	r := groupRank(info)
	switch r {
	case 0:
		return "Review"
	case 1:
		return "Built-in"
	case 2:
		return "Global"
	case 3:
		return "Project"
	}
	return "Other"
}

// Update handles keys and returns commands that ask the model to dispatch
// a management call or close the dock.
func (p *hooksPanel) Update(msg tea.Msg) tea.Cmd {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		if paste, ok := msg.(tea.PasteMsg); ok && p.page() == hooksPageList && p.listFocus == 0 {
			p.filter.Update(paste)
			p.rebuildVisible()
			return nil
		}
		if paste, ok := msg.(tea.PasteMsg); ok {
			switch p.page() {
			case hooksPageForm:
				if p.form != nil && p.form.key != "" {
					p.form.input.Update(paste)
					p.form.values[p.form.key] = p.form.input.Value()
				}
			case hooksPageSample:
				if p.sample != nil {
					p.sample.input.Update(paste)
				}
			}
		}
		return nil
	}
	// A notice survives the follow-up list reply a mutation triggers and is
	// cleared on the next key the user presses.
	p.notice = ""
	switch p.page() {
	case hooksPageList:
		return p.updateList(k)
	case hooksPageDetail:
		return p.updateDetail(k)
	case hooksPageReview:
		return p.updateReview(k)
	case hooksPageActivity:
		return p.updateActivity(k)
	case hooksPageForm:
		return p.updateForm(k)
	case hooksPageSample:
		return p.updateSample(k)
	}
	return nil
}

func (p *hooksPanel) updateList(k tea.KeyPressMsg) tea.Cmd {
	key := k.String()
	if key == "ctrl+r" {
		// Refresh works from either focus area; the search field would
		// otherwise swallow it, while the stale banner names the key.
		return p.refreshCmd()
	}
	if p.listFocus == 0 {
		switch key {
		case "esc":
			return p.closeCmd()
		case "enter":
			p.listFocus = 1
			p.filter.Blur()
			return nil
		case "tab":
			p.listFocus = 1
			p.filter.Blur()
			return nil
		}
		p.filter.Update(k)
		p.rebuildVisible()
		return nil
	}
	switch key {
	case "esc":
		return p.closeCmd()
	case "tab", "/":
		p.listFocus = 0
		p.filter.Focus()
		return nil
	case "up", "k":
		if p.cursor > 0 {
			p.cursor--
		}
	case "down", "j":
		if p.cursor < len(p.visible)-1 {
			p.cursor++
		}
	case "enter":
		if p.cursor >= 0 && p.cursor < len(p.visible) && !p.busy {
			info := p.visible[p.cursor]
			p.openDetail(info)
			p.detailLoad = true
			return p.start(acpwire.HooksRequest{Action: "inspect", Source: info.Source, ID: info.ID})
		}
		if p.busy {
			p.err = "A request is still in flight; wait for it to finish."
		}
	case " ", "space":
		if p.cursor >= 0 && p.cursor < len(p.visible) {
			return p.toggle(p.visible[p.cursor])
		}
	case "n":
		if p.busy {
			p.err = "A request is still in flight; wait for it to finish."
			return nil
		}
		p.openForm(nil)
	case "a":
		if p.busy {
			p.err = "A request is still in flight; wait for it to finish."
			return nil
		}
		p.openActivity(nil)
		return p.start(acpwire.HooksRequest{Action: "activity"})
	case "r":
		if p.hasReviewItems() {
			p.openReview()
		}
	case "v":
		next := nextVisibility(p.visibility())
		return p.start(acpwire.HooksRequest{
			Action: "save", Scope: "global", Revision: p.revision(), Visibility: next,
		})
	}
	return nil
}

func (p *hooksPanel) closeCmd() tea.Cmd {
	panel := p
	return func() tea.Msg { return hooksClosedMsg{panel: panel} }
}

func (p *hooksPanel) visibility() string {
	if p.last != nil && p.last.Visibility != "" {
		return p.last.Visibility
	}
	return "normal"
}

func nextVisibility(cur string) string {
	switch cur {
	case "minimal":
		return "normal"
	case "normal":
		return "detailed"
	default:
		return "minimal"
	}
}

func (p *hooksPanel) hasReviewItems() bool {
	for _, it := range p.items {
		if groupRank(it) == 0 {
			return true
		}
	}
	return false
}

func (p *hooksPanel) toggle(info acpwire.HookInfo) tea.Cmd {
	if info.Fingerprint == "" && info.Source != "builtin" {
		p.err = "hook is unavailable; it cannot be toggled"
		return nil
	}
	enabled := !info.Effective
	req := acpwire.HooksRequest{
		Action: "toggle", Source: info.Source, ID: info.ID,
		Scope: "personal", Enabled: &enabled, Revision: p.revision(),
	}
	return p.start(req)
}

func (p *hooksPanel) openDetail(info acpwire.HookInfo) {
	copyInfo := info
	p.detail = &copyInfo
	p.detailAction = 0
	p.detailScroll = 0
	p.buildActions()
	p.push(hooksPageDetail)
}

func (p *hooksPanel) buildActions() {
	p.actions = nil
	info := p.detail
	if info == nil {
		return
	}
	toggleLabel := "Enable hook"
	if info.Effective {
		toggleLabel = "Disable hook"
	}
	reason := ""
	if info.Fingerprint == "" && info.Source != "builtin" {
		reason = "hook is unavailable or invalid"
	}
	p.actions = append(p.actions, hooksAction{label: toggleLabel, key: "toggle", reason: reason})

	reviewReason := ""
	if info.Fingerprint == "" {
		reviewReason = "no reviewed fingerprint"
	} else if info.Source == "builtin" {
		reviewReason = "native hooks need no approval"
	} else if info.State != "needs_approval" && info.State != "changed" && info.State != "unavailable" {
		reviewReason = "no review is pending"
	}
	p.actions = append(p.actions,
		hooksAction{label: "Approve", key: "approve", reason: reviewReason},
		hooksAction{label: "Decline", key: "decline", reason: reviewReason},
	)
	sampleReason := ""
	if info.Source == "" || info.ID == "" {
		sampleReason = "hook has no identity"
	}
	p.actions = append(p.actions,
		hooksAction{label: "Preview…", key: "preview", reason: sampleReason},
	)
	testReason := ""
	if !info.CanRun {
		testReason = nonEmpty(info.Reason, "hook is not runnable")
	} else if info.State != "enabled" {
		testReason = "hook is not enabled and approved"
	}
	p.actions = append(p.actions, hooksAction{label: "Test…", key: "test", reason: testReason})
	editReason := ""
	if info.Source == "builtin" {
		editReason = "built-in hooks cannot be edited"
	} else if !info.CanWrite {
		editReason = "hook is read-only"
	}
	p.actions = append(p.actions, hooksAction{label: "Edit", key: "edit", reason: editReason})
	p.actions = append(p.actions, hooksAction{label: "Activity", key: "activity"})
	p.actions = append(p.actions, hooksAction{label: "Back", key: "back"})
}

func (p *hooksPanel) updateDetail(k tea.KeyPressMsg) tea.Cmd {
	key := k.String()
	switch key {
	case "esc":
		if p.pop() {
			p.detail = nil
		}
		return nil
	case "ctrl+r":
		return p.refreshCmd()
	case "tab", "shift+tab":
		if len(p.actions) > 0 {
			// Focus alternates between the detail body and the actions.
			if p.detailAction < 0 {
				p.detailAction = 0
			} else {
				p.detailAction = -1
			}
		}
		return nil
	case "up", "k":
		if p.detailAction >= 0 {
			if p.detailAction > 0 {
				p.detailAction--
			}
		} else if p.detailScroll > 0 {
			p.detailScroll--
		}
		return nil
	case "down", "j":
		if p.detailAction >= 0 {
			if p.detailAction < len(p.actions)-1 {
				p.detailAction++
			}
		} else {
			p.detailScroll++
		}
		return nil
	case "pgup":
		p.detailScroll = max(p.detailScroll-p.height/2, 0)
		return nil
	case "pgdown":
		p.detailScroll += max(p.height/2, 1)
		return nil
	case " ", "space":
		if p.detail != nil {
			return p.toggle(*p.detail)
		}
		return nil
	case "enter":
		if p.detailAction < 0 || p.detailAction >= len(p.actions) {
			return nil
		}
		return p.runDetailAction(p.actions[p.detailAction])
	}
	return nil
}

func (p *hooksPanel) runDetailAction(a hooksAction) tea.Cmd {
	info := p.detail
	if info == nil {
		return nil
	}
	if a.key == "back" {
		p.pop()
		p.detail = nil
		return nil
	}
	if a.reason != "" {
		p.err = a.label + " is unavailable: " + a.reason
		return nil
	}
	if a.key != "edit" && p.busy {
		p.err = "A request is still in flight; wait for it to finish."
		return nil
	}
	switch a.key {
	case "toggle":
		return p.toggle(*info)
	case "approve", "decline":
		return p.start(acpwire.HooksRequest{
			Action: "review", Revision: p.revision(),
			HookSelections: []acpwire.HookSelection{{
				Source: info.Source, ID: info.ID, Fingerprint: info.Fingerprint, Decision: a.key,
			}},
		})
	case "preview", "test":
		p.openSample(*info, a.key)
		if a.key == "preview" {
			return p.start(p.sample.previewRequest())
		}
		return nil
	case "edit":
		p.openForm(info)
	case "activity":
		p.openActivity(info)
		return p.start(acpwire.HooksRequest{Action: "activity", Source: info.Source, ID: info.ID})
	}
	return nil
}

func (p *hooksPanel) openReview() {
	p.reviewSel = map[string]bool{}
	p.reviewCur = 0
	p.push(hooksPageReview)
}

func (p *hooksPanel) reviewItems() []acpwire.HookInfo {
	var out []acpwire.HookInfo
	for _, it := range p.items {
		if groupRank(it) == 0 && it.Fingerprint != "" {
			out = append(out, it)
		}
	}
	return out
}

func (p *hooksPanel) updateReview(k tea.KeyPressMsg) tea.Cmd {
	key := k.String()
	items := p.reviewItems()
	switch key {
	case "esc", "q":
		p.pop()
		return nil
	case "ctrl+r":
		return p.refreshCmd()
	case "up", "k":
		if p.reviewCur > 0 {
			p.reviewCur--
		}
	case "down", "j":
		if p.reviewCur < len(items)-1 {
			p.reviewCur++
		}
	case " ", "space":
		if p.reviewCur >= 0 && p.reviewCur < len(items) {
			k := hookKey(items[p.reviewCur].Source, items[p.reviewCur].ID)
			if p.reviewSel[k] {
				delete(p.reviewSel, k)
			} else {
				p.reviewSel[k] = true
			}
		}
	case "a", "d":
		if p.reviewCur >= 0 && p.reviewCur < len(items) {
			decision := "approve"
			if key == "d" {
				decision = "decline"
			}
			it := items[p.reviewCur]
			return p.start(acpwire.HooksRequest{
				Action: "review", Revision: p.revision(),
				HookSelections: []acpwire.HookSelection{{
					Source: it.Source, ID: it.ID, Fingerprint: it.Fingerprint, Decision: decision,
				}},
			})
		}
	case "A", "D":
		decision := "approve"
		if key == "D" {
			decision = "decline"
		}
		anySelected := false
		for _, it := range items {
			if p.reviewSel[hookKey(it.Source, it.ID)] {
				anySelected = true
				break
			}
		}
		var sel []acpwire.HookSelection
		for _, it := range items {
			k := hookKey(it.Source, it.ID)
			if key == "D" || !anySelected || p.reviewSel[k] {
				sel = append(sel, acpwire.HookSelection{
					Source: it.Source, ID: it.ID, Fingerprint: it.Fingerprint, Decision: decision,
				})
			}
		}
		if len(sel) == 0 {
			return nil
		}
		return p.start(acpwire.HooksRequest{Action: "review", Revision: p.revision(), HookSelections: sel})
	}
	return nil
}

func (p *hooksPanel) openActivity(info *acpwire.HookInfo) {
	p.activityFilter = info
	p.activity = nil
	p.activityScroll = 0
	p.push(hooksPageActivity)
}

func (p *hooksPanel) updateActivity(k tea.KeyPressMsg) tea.Cmd {
	switch k.String() {
	case "esc":
		p.pop()
	case "ctrl+r":
		return p.refreshCmd()
	case "up", "k":
		if p.activityScroll > 0 {
			p.activityScroll--
		}
	case "down", "j":
		p.activityScroll++
	case "r":
		req := acpwire.HooksRequest{Action: "activity"}
		if p.activityFilter != nil {
			req.Source, req.ID = p.activityFilter.Source, p.activityFilter.ID
		}
		return p.start(req)
	}
	return nil
}

func (p *hooksPanel) openSample(info acpwire.HookInfo, mode string) {
	s := &hooksSample{target: info, mode: mode}
	s.input = textfield.New()
	s.input.SetVirtualCursor(true)
	s.input.SetValue(defaultSampleEvent(info))
	s.req = acpwire.HooksRequest{
		Action: mode, Source: info.Source, ID: info.ID, Revision: p.revision(),
		EventJSON: s.input.Value(),
	}
	p.sample = s
	p.push(hooksPageSample)
}

func (s *hooksSample) previewRequest() acpwire.HooksRequest {
	req := s.req
	req.Action = "preview"
	req.EventJSON = s.input.Value()
	return req
}

func defaultSampleEvent(info acpwire.HookInfo) string {
	event := info.Definition.Event
	if event == "" {
		event = "turn_end"
	}
	switch event {
	case "pre_tool_use":
		return `{"version":1,"event":"pre_tool_use","tool_name":"file.edit","args":{"path":"internal/example.go"}}`
	case "post_tool_use":
		return `{"version":1,"event":"post_tool_use","tool_name":"file.edit","args":{"path":"internal/example.go"},"result":{"success":true}}`
	case "post_tool_use_failure":
		return `{"version":1,"event":"post_tool_use_failure","tool_name":"shell.run","args":{"command":"go test ./..."},"result":{"success":false,"exit_code":1}}`
	}
	return `{"version":1,"event":"turn_end"}`
}

func (p *hooksPanel) updateSample(k tea.KeyPressMsg) tea.Cmd {
	s := p.sample
	if s == nil {
		p.pop()
		return nil
	}
	switch k.String() {
	case "esc":
		s.confirm = false
		p.pop()
		return nil
	case "ctrl+r":
		return p.refreshCmd()
	case "tab", "shift+tab":
		s.action = (s.action + 1) % 3
		return nil
	case "up", "k":
		if s.action > 0 {
			s.action--
		}
		return nil
	case "down", "j":
		if s.action < 2 {
			s.action++
		}
		return nil
	case "enter":
		if s.action == 0 {
			// Editing the sample: switch into the text field.
			s.input.Focus()
			return nil
		}
		if s.action == 1 {
			s.confirm = false
			return p.start(s.previewRequest())
		}
		if s.action == 2 {
			if !s.confirm {
				s.confirm = true
				return nil
			}
			s.confirm = false
			if p.busy {
				p.err = "A request is still in flight; wait for it to finish."
				return nil
			}
			req := s.req
			req.Action = "test"
			req.EventJSON = s.input.Value()
			return p.start(req)
		}
		return nil
	}
	// Any other key edits the sample text.
	s.input.Focus()
	s.input.Update(k)
	s.confirm = false
	return nil
}

// Form layout and values.

func newHooksForm(info *acpwire.HookInfo, scope string, last *acpwire.HooksReply) *hooksForm {
	f := &hooksForm{values: map[string]string{}, input: textfield.New()}
	f.input.SetVirtualCursor(true)
	if info != nil {
		d := info.Definition
		f.values["id"] = info.ID
		f.values["name"] = d.Name
		f.values["description"] = d.Description
		f.values["event"] = nonEmpty(d.Event, "turn_end")
		f.values["matcher"] = d.Matcher
		f.values["paths"] = strings.Join(d.Paths, ",")
		f.values["exclude"] = strings.Join(d.Exclude, ",")
		f.values["command"] = d.Command
		timeout := 5000
		if d.TimeoutMS != nil && *d.TimeoutMS > 0 {
			timeout = *d.TimeoutMS
		}
		f.values["timeout"] = strconv.Itoa(timeout)
		f.values["onError"] = nonEmpty(d.OnError, "warn")
		f.values["dataAccess"] = nonEmpty(d.DataAccess, "summary")
		f.values["enabled"] = strconv.FormatBool(d.Enabled == nil || *d.Enabled)
		if info.Source == "global" {
			scope = "global"
		} else if info.Source == "project" {
			scope = "project"
		}
	} else {
		f.values["id"] = ""
		f.values["name"] = ""
		f.values["description"] = ""
		f.values["event"] = "turn_end"
		f.values["matcher"] = ""
		f.values["paths"] = ""
		f.values["exclude"] = ""
		f.values["command"] = ""
		f.values["timeout"] = "5000"
		f.values["onError"] = "warn"
		f.values["dataAccess"] = "summary"
		f.values["enabled"] = "true"
	}
	if scope == "" {
		scope = "project"
	}
	f.values["scope"] = scope
	// Seed the user-global settings from the panel's last reply: saving a
	// global entry writes all three to the user layer, so showing defaults as
	// if they were current would silently re-enable a disabled master switch
	// or reset the user's visibility and continuation limit.
	master, visibility, maxCont := "true", "normal", "1"
	if last != nil {
		master = strconv.FormatBool(last.Enabled)
		if last.Visibility != "" {
			visibility = last.Visibility
		}
		if last.MaxContinuations > 0 {
			maxCont = strconv.Itoa(last.MaxContinuations)
		}
	}
	f.values["masterEnabled"] = master
	f.values["visibility"] = visibility
	f.values["maxContinuations"] = maxCont
	f.seeded = map[string]string{
		"masterEnabled":    master,
		"visibility":       visibility,
		"maxContinuations": maxCont,
	}
	f.rebuild()
	f.focus = 0
	f.syncInput()
	return f
}

func (f *hooksForm) rebuild() {
	text := func(key, label string) hooksFormField {
		return hooksFormField{key: key, label: label, kind: "text"}
	}
	toggle := func(key, label string, options ...string) hooksFormField {
		return hooksFormField{key: key, label: label, kind: "toggle", options: options}
	}
	fields := []hooksFormField{
		toggle("scope", "Scope", "project", "global"),
		text("id", "ID"),
		text("name", "Name"),
		text("description", "Description"),
		toggle("event", "Event", "pre_tool_use", "post_tool_use", "post_tool_use_failure", "turn_end"),
		text("matcher", "Tools (matcher)"),
		text("paths", "Paths"),
		text("exclude", "Exclude"),
		text("command", "Command"),
		text("timeout", "Timeout (ms)"),
		toggle("onError", "Failure policy", "warn", "block"),
		toggle("dataAccess", "Access", "summary", "full"),
		toggle("enabled", "Enabled", "false", "true"),
	}
	if f.values["scope"] == "global" {
		fields = append(fields,
			toggle("masterEnabled", "Hooks master switch", "false", "true"),
			toggle("visibility", "Visibility", "minimal", "normal", "detailed"),
			text("maxContinuations", "Max continuations (1–5)"),
		)
	}
	fields = append(fields,
		hooksFormField{key: "validate", label: "Validate", kind: "action"},
		hooksFormField{key: "save", label: "Save (still needs approval)", kind: "action"},
		hooksFormField{key: "cancel", label: "Cancel", kind: "action"},
	)
	f.fields = fields
	if f.focus >= len(f.fields) {
		f.focus = len(f.fields) - 1
	}
}

func (f *hooksForm) syncInput() {
	if f.focus < 0 || f.focus >= len(f.fields) {
		f.key = ""
		f.input.Blur()
		return
	}
	fld := f.fields[f.focus]
	if fld.kind == "text" {
		f.key = fld.key
		f.input.SetValue(f.values[fld.key])
		f.input.Focus()
	} else {
		f.key = ""
		f.input.Blur()
	}
}

func (p *hooksPanel) openForm(info *acpwire.HookInfo) {
	scope := "project"
	if info != nil {
		scope = info.Source
	}
	p.form = newHooksForm(info, scope, p.last)
	p.push(hooksPageForm)
}

func (p *hooksPanel) updateForm(k tea.KeyPressMsg) tea.Cmd {
	f := p.form
	if f == nil {
		p.pop()
		return nil
	}
	key := k.String()
	if key == "ctrl+r" {
		return p.refreshCmd()
	}
	switch key {
	case "esc":
		p.form = nil
		p.pop()
		return nil
	case "tab":
		f.focus = (f.focus + 1) % len(f.fields)
		f.syncInput()
		return nil
	case "shift+tab":
		f.focus = (f.focus - 1 + len(f.fields)) % len(f.fields)
		f.syncInput()
		return nil
	}
	fld := f.fields[f.focus]
	switch fld.kind {
	case "text":
		f.input.Update(k)
		f.values[fld.key] = f.input.Value()
	case "toggle":
		switch key {
		case " ", "space", "enter", "right", "left":
			cur := f.values[fld.key]
			next := cur
			for i, opt := range fld.options {
				if opt == cur {
					if key == "left" {
						next = fld.options[(i-1+len(fld.options))%len(fld.options)]
					} else {
						next = fld.options[(i+1)%len(fld.options)]
					}
					break
				}
			}
			if next == cur && len(fld.options) > 0 {
				next = fld.options[0]
			}
			f.values[fld.key] = next
			if fld.key == "scope" {
				f.rebuild()
				f.syncInput()
			}
		}
	case "action":
		if key == "enter" || key == " " || key == "space" {
			return p.runFormAction(fld.key)
		}
	}
	return nil
}

func (p *hooksPanel) runFormAction(action string) tea.Cmd {
	f := p.form
	if f == nil {
		return nil
	}
	switch action {
	case "cancel":
		p.form = nil
		p.pop()
		return nil
	case "validate":
		req := f.request(p.revision(), "validate")
		if req == nil {
			return nil
		}
		return p.start(*req)
	case "save":
		req := f.request(p.revision(), "save")
		if req == nil {
			return nil
		}
		return p.start(*req)
	}
	return nil
}

// buildRequest validates the form values and builds a save or validate
// request. An invalid value returns nil and records the error, so a save
// never sends a definition the user could see is wrong.
func (f *hooksForm) request(revision, action string) *acpwire.HooksRequest {
	scope := f.values["scope"]
	id := strings.TrimSpace(f.values["id"])
	event := f.values["event"]
	command := strings.TrimSpace(f.values["command"])
	if id == "" {
		setFormErr(f, "ID is required: new hook entries need an explicit id")
		return nil
	}
	for _, r := range id {
		ok := r == '.' || r == '_' || r == '-' ||
			(r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if !ok {
			setFormErr(f, fmt.Sprintf("ID %q may only use ASCII letters, digits, dots, underscores or hyphens", id))
			return nil
		}
	}
	if event == "" {
		setFormErr(f, "event is required")
		return nil
	}
	if command == "" {
		setFormErr(f, "command is required")
		return nil
	}
	timeout, err := strconv.Atoi(strings.TrimSpace(f.values["timeout"]))
	if err != nil || timeout <= 0 {
		setFormErr(f, "timeout must be a positive integer number of milliseconds")
		return nil
	}
	onError := f.values["onError"]
	if onError == "block" && (event == "post_tool_use" || event == "post_tool_use_failure") {
		setFormErr(f, "failure policy block is not valid on post events")
		return nil
	}
	enabled, _ := strconv.ParseBool(f.values["enabled"])
	def := &acpwire.HookDefinition{
		ID: id, Name: strings.TrimSpace(f.values["name"]), Description: strings.TrimSpace(f.values["description"]),
		Event: event, Matcher: strings.TrimSpace(f.values["matcher"]), Command: command,
		DataAccess: f.values["dataAccess"], OnError: onError, TimeoutMS: &timeout, Enabled: &enabled,
	}
	if paths := splitList(f.values["paths"]); len(paths) > 0 {
		def.Paths = paths
	}
	if excl := splitList(f.values["exclude"]); len(excl) > 0 {
		def.Exclude = excl
	}
	req := &acpwire.HooksRequest{Action: action, Scope: scope, Source: scope, Revision: revision, Definition: def}
	if action == "save" {
		req.Action = "save"
	}
	if scope == "global" {
		// Send only what the user changed: the reply's Enabled is the
		// effective switch (which a trusted project may influence), so
		// writing it back unchanged could turn a project preference global.
		if f.values["masterEnabled"] != f.seeded["masterEnabled"] {
			if v, ok := parseBool(f.values["masterEnabled"]); ok {
				req.Enabled = &v
			}
		}
		if f.values["visibility"] != f.seeded["visibility"] {
			req.Visibility = f.values["visibility"]
		}
		if f.values["maxContinuations"] != f.seeded["maxContinuations"] {
			if mc, err := strconv.Atoi(strings.TrimSpace(f.values["maxContinuations"])); err == nil {
				req.MaxContinuations = &mc
			}
		}
	}
	f.values["formError"] = ""
	return req
}

func setFormErr(f *hooksForm, msg string) {
	f.values["formError"] = msg
}

func splitList(v string) []string {
	var out []string
	for _, part := range strings.Split(v, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func parseBool(v string) (bool, bool) {
	b, err := strconv.ParseBool(v)
	return b, err == nil
}

// applyReply folds one management answer into the panel. It is called only
// when the reply belongs to this panel, the same session and the latest
// request serial. A failure answer (ErrorCode) keeps the edits and never
// replays a write; the Result is retained for execution errors.
func (p *hooksPanel) applyReply(serial int, req acpwire.HooksRequest, reply acpwire.HooksReply, err error) tea.Cmd {
	if serial != p.pendingSeq {
		return nil
	}
	p.busy = false
	p.detailLoad = false
	if err != nil {
		p.err = safeText(err.Error())
		return nil
	}
	if req.Action == "preview" || req.Action == "test" {
		if p.sample != nil {
			p.sample.mode = req.Action
			p.sample.result = reply.Result
			p.sample.errCode = reply.ErrorCode
			p.sample.reason = safeText(reply.Reason)
			p.sample.done = reply.ErrorCode == ""
		}
	}
	if req.Action == "validate" {
		if reply.ErrorCode != "" {
			p.err = safeText(reply.Reason)
			return nil
		}
		p.notice = "Valid: no problems found. Saving still needs approval before the hook can run."
		return nil
	}
	if reply.ErrorCode != "" {
		// A failure answer never overwrites the last good revision or
		// visibility; the next write still sends the revision we read at.
		p.stale = reply.ErrorCode == "changed"
		msg := safeText(reply.Reason)
		if msg == "" {
			msg = reply.ErrorCode
		}
		if len(reply.Diagnostics) > 0 {
			msg += " (" + safeText(strings.Join(reply.Diagnostics, "; ")) + ")"
		}
		p.err = msg
		return nil
	}
	p.last = &reply
	p.err = ""
	p.stale = false
	if len(reply.Items) > 0 || req.Action == "list" || req.Action == "save" || req.Action == "toggle" || req.Action == "review" {
		p.items = append([]acpwire.HookInfo(nil), reply.Items...)
		p.rebuildVisible()
	}
	if req.Action == "inspect" && len(reply.Items) > 0 {
		info := reply.Items[0]
		if p.page() == hooksPageList {
			p.openDetail(info)
			return nil
		}
		if p.detail != nil && p.detail.Source == info.Source && p.detail.ID == info.ID {
			p.detail = &info
			p.buildActions()
		}
	}
	if req.Action == "activity" {
		p.activity = &reply
	}
	if req.Action == "list" && p.detail != nil {
		// A refresh while the detail page is open keeps it current.
		for _, it := range reply.Items {
			if it.Source == p.detail.Source && it.ID == p.detail.ID {
				c := it
				p.detail = &c
				p.buildActions()
				break
			}
		}
	}
	switch req.Action {
	case "save":
		p.notice = "Saved. A new or changed definition is not approved by saving; review it to run it."
		if p.page() == hooksPageForm {
			p.form = nil
			p.pop()
		}
		return p.listCmd()
	case "toggle":
		p.notice = "Toggled. Approval is separate from enabling."
		if p.page() == hooksPageDetail && p.detail != nil {
			for _, it := range reply.Items {
				if it.Source == p.detail.Source && it.ID == p.detail.ID {
					c := it
					p.detail = &c
					p.buildActions()
				}
			}
		}
		return p.listCmd()
	case "review":
		p.notice = "Review recorded."
		if p.page() == hooksPageReview {
			p.pop()
		}
		if p.page() == hooksPageDetail && p.detail != nil {
			for _, it := range reply.Items {
				if it.Source == p.detail.Source && it.ID == p.detail.ID {
					c := it
					p.detail = &c
					p.buildActions()
				}
			}
		}
		return p.listCmd()
	case "retry":
		if reply.BlockedCompletion == nil || reply.BlockedCompletion.TurnID == "" {
			p.notice = "Completion accepted."
		} else {
			p.notice = "Still blocked: " + nonEmpty(safeText(reply.BlockedCompletion.Cause), "completion not accepted")
		}
		return nil
	}
	return nil
}

func safeText(s string) string {
	return strings.TrimSpace(strutil.ScrubText(s))
}

// Sizing reports the docked height budget.
func (p *hooksPanel) Sizing() dock.Sizing { return dock.Docked }

// View renders the active page. Every page builds a flat list of lines and
// the index of its focused row, so clipping keeps the focus and the actions
// visible in a short dock and marks the cut with more indicators.
func (p *hooksPanel) View(width, maxHeight int) string {
	p.width, p.height = width, maxHeight
	innerW := max(layout.PanelWidth(width)-4, 20)
	var lines []string
	var focus int
	var hints string
	switch p.page() {
	case hooksPageList:
		lines, focus, hints = p.viewList(innerW)
	case hooksPageDetail:
		lines, focus, hints = p.viewDetail(innerW)
	case hooksPageReview:
		lines, focus, hints = p.viewReview(innerW)
	case hooksPageActivity:
		lines, focus, hints = p.viewActivity(innerW)
	case hooksPageForm:
		lines, focus, hints = p.viewForm(innerW)
	case hooksPageSample:
		lines, focus, hints = p.viewSample(innerW)
	}
	if p.stale {
		lines = append([]string{"Configuration changed since it was read · ctrl+r refresh"}, lines...)
		focus++
	}
	if p.notice != "" && p.page() != hooksPageForm {
		lines = append([]string{safeText(p.notice)}, lines...)
		focus++
	}
	title := "Hooks"
	if p.page() != hooksPageList {
		title = "Hooks · " + string(p.page())
	}
	th := theme.Current()
	budget := max(maxHeight-1, 1)
	content := chrome.ClipLines(lines, focus, budget, th)
	return chrome.PanelWithHints(title, hints, content, layout.PanelWidth(width), maxHeight, true, th)
}

func appendWrapped(dst []string, prefix, s string, width int) []string {
	for _, row := range strings.Split(wrapText(s, width), "\n") {
		dst = append(dst, prefix+row)
	}
	return dst
}

func (p *hooksPanel) viewList(width int) ([]string, int, string) {
	var lines []string
	filter := safeText(p.filter.View())
	header := fmt.Sprintf("Search: %s    n New   a Activity   Visibility: %s", filter, p.visibility())
	style := lipgloss.NewStyle().Foreground(theme.Current().FGDefault)
	if p.listFocus == 0 {
		style = style.Bold(true)
	}
	lines = append(lines, style.Render(strutil.Truncate(header, width, true)))
	if p.err != "" {
		lines = appendWrapped(lines, "Error: ", p.err, width)
	}
	if p.busy && len(p.items) == 0 {
		lines = append(lines, "Loading hooks…")
		return lines, 0, "esc close"
	}
	if len(p.visible) == 0 {
		if len(p.items) == 0 {
			lines = append(lines, "No hooks configured. Press n to add one.")
		} else {
			lines = append(lines, "No hooks match this search.")
		}
		return lines, 0, "esc close"
	}
	focus := 0
	lastGroup := ""
	for i, it := range p.visible {
		group := groupName(it)
		if group != lastGroup {
			lines = append(lines, "["+group+"]")
			lastGroup = group
		}
		text := fmt.Sprintf("  %s:%s · %s", it.Source, nonEmpty(it.ID, "(unavailable)"), hookStateWord(it))
		if it.Definition.Name != "" && it.Definition.Name != it.ID {
			text += " · " + it.Definition.Name
		}
		if it.Reason != "" {
			text += " — " + it.Reason
		}
		rows := strings.Split(wrapText(text, width), "\n")
		if p.listFocus == 1 && i == p.cursor {
			focus = len(lines)
		}
		for r, row := range rows {
			if p.listFocus == 1 && i == p.cursor && r == 0 {
				row = "▸" + strings.TrimPrefix(row, " ")
				row = lipgloss.NewStyle().Bold(true).Render(row)
			}
			lines = append(lines, row)
		}
		for _, extra := range strings.Split(hookListFootnote(it), "\n") {
			if extra != "" {
				lines = appendWrapped(lines, "      ", extra, max(width-6, 10))
			}
		}
	}
	return lines, focus, "tab search/list · n new · a activity · ↵ detail · space toggle · ctrl+r refresh"
}

func hookStateWord(it acpwire.HookInfo) string {
	switch it.State {
	case "enabled":
		if it.Source == "builtin" {
			return "enabled (native)"
		}
		return "enabled"
	case "disabled":
		return "off"
	case "needs_approval":
		return "off pending approval"
	case "changed":
		return "changed pending approval"
	case "unavailable":
		return "unavailable"
	case "invalid":
		return "invalid"
	}
	return nonEmpty(it.State, "unknown")
}

func hookListFootnote(it acpwire.HookInfo) string {
	var parts []string
	if it.Approval != "" {
		parts = append(parts, "approval: "+it.Approval)
	}
	if it.PreferenceSource != "" {
		parts = append(parts, "preference: "+it.PreferenceSource)
	}
	if it.Behaviour != "" {
		parts = append(parts, "behaviour: "+it.Behaviour)
	}
	return strings.Join(parts, " · ")
}

func (p *hooksPanel) viewDetail(width int) ([]string, int, string) {
	info := p.detail
	if info == nil {
		return []string{"No hook selected."}, 0, "esc back"
	}
	var lines []string
	add := func(s string) {
		lines = appendWrapped(lines, "", s, width)
	}
	add(fmt.Sprintf("%s:%s — %s", info.Source, nonEmpty(info.ID, "(unavailable)"), hookStateWord(*info)))
	if info.Reason != "" {
		add("Reason: " + info.Reason)
	}
	add(fmt.Sprintf("Configured: %v · Effective: %v · Default: %v", info.Configured, info.Effective, info.Default))
	if info.PreferenceSource != "" {
		add("Preference source: " + info.PreferenceSource)
	}
	if info.Approval != "" {
		add("Approval: " + info.Approval)
	}
	if info.Fingerprint != "" {
		add("Fingerprint: " + info.Fingerprint)
	}
	if info.SourceFile != "" {
		add("Source file: " + info.SourceFile)
	}
	if info.WorkingDirectory != "" {
		add("Working directory: " + info.WorkingDirectory)
	}
	if info.Compatibility != "" {
		add("Compatibility: " + info.Compatibility)
	}
	if info.Behaviour != "" {
		add("Behaviour: " + info.Behaviour + " · category: " + nonEmpty(info.Category, "custom"))
	}
	if info.Trigger != "" {
		add("Activation: " + info.Trigger)
	}
	if info.Silence != "" {
		add("Silence: " + info.Silence)
	}
	if info.Limit > 0 {
		add(fmt.Sprintf("Intervention limit: %d", info.Limit))
	}
	if info.SideEffects != "" {
		add("Side effects: " + info.SideEffects)
	}
	add(fmt.Sprintf("Capabilities: run=%v write=%v", info.CanRun, info.CanWrite))
	if len(info.Settings) > 0 {
		add("Settings: " + strings.Join(info.Settings, ", "))
	}
	d := info.Definition
	add("Definition: id=" + nonEmpty(d.ID, info.ID) + " name=" + nonEmpty(d.Name, d.ID))
	add("  event=" + nonEmpty(d.Event, "(any)") + " tools=" + nonEmpty(d.Matcher, "*"))
	if len(d.Paths) > 0 {
		add("  paths=" + strings.Join(d.Paths, ",") + " exclude=" + strings.Join(d.Exclude, ","))
	}
	if d.Command != "" {
		add("  command: " + d.Command)
	}
	if info.ScriptPath != "" {
		add("  script: " + info.ScriptPath + " digest=" + nonEmpty(info.ScriptDigest, "unknown"))
	}
	if info.ScriptDiff != "" {
		add("  script diff: " + info.ScriptDiff)
	}
	if info.Previous != nil {
		add("  previous: event=" + info.Previous.Event + " command=" + info.Previous.Command + " policy=" + info.Previous.OnError)
	}
	access := nonEmpty(d.DataAccess, "summary")
	if info.Compatibility == "legacy" && d.DataAccess == "" {
		access = "full (legacy mode)"
	}
	timeout := 5000
	if d.TimeoutMS != nil && *d.TimeoutMS > 0 {
		timeout = *d.TimeoutMS
	}
	add(fmt.Sprintf("  access=%s timeout=%dms policy=%s enabled=%v", access, timeout, nonEmpty(d.OnError, "warn"), d.Enabled == nil || *d.Enabled))
	if info.ScriptText != "" {
		add("  script text:")
		for _, row := range strings.Split(strutil.ScrubBlock(info.ScriptText), "\n") {
			add("    " + row)
		}
	}
	if info.LastResult != nil {
		add("Last result: " + formatHookResult(info.LastResult, false))
	}
	if p.detailLoad {
		add("Loading details…")
	}
	if p.err != "" {
		add("Error: " + p.err)
	}

	// Body scrolls under the actions; the actions stay reachable and the
	// focused action is kept in view by the frame's line clipping.
	start := p.detailScroll
	if start > len(lines) {
		start = len(lines)
	}
	body := lines[start:]
	focus := 0
	if p.detailAction >= 0 {
		focus = len(body) + p.detailAction
	}
	for i, a := range p.actions {
		marker := "  "
		style := lipgloss.NewStyle().Foreground(theme.Current().FGDefault)
		if p.detailAction == i {
			marker = "▸ "
			style = style.Bold(true)
		}
		label := a.label
		if a.reason != "" {
			label += " (unavailable: " + a.reason + ")"
		}
		rows := strings.Split(wrapText(label, max(width-2, 10)), "\n")
		for r, row := range rows {
			if r == 0 {
				body = append(body, marker+style.Render(row))
			} else {
				body = append(body, "  "+row)
			}
		}
	}
	if focus >= len(body) {
		focus = max(len(body)-1, 0)
	}
	return body, focus, "tab body/actions · ↑↓ move · space toggle · ctrl+r refresh · esc back"
}

func formatHookResult(r *acpwire.HookResult, test bool) string {
	if r == nil {
		return "none"
	}
	var parts []string
	if test {
		if !r.Matched {
			parts = append(parts, "not matched")
		} else {
			parts = append(parts, "matched")
		}
		if r.DurationMS != nil {
			parts = append(parts, fmt.Sprintf("%dms", *r.DurationMS))
		}
		if r.ExitCode != nil {
			parts = append(parts, fmt.Sprintf("exit %d", *r.ExitCode))
		}
		if r.Parsing != "" {
			parts = append(parts, "parse: "+r.Parsing)
		}
	} else {
		if r.Matched {
			parts = append(parts, "matched")
		} else {
			parts = append(parts, "not matched")
		}
	}
	if len(r.Filters) > 0 {
		parts = append(parts, "filters: "+strings.Join(r.Filters, ", "))
	}
	if r.Category != "" {
		parts = append(parts, "category: "+r.Category)
	}
	if r.Decision != "" {
		parts = append(parts, "decision: "+r.Decision)
	}
	if r.Reason != "" {
		parts = append(parts, r.Reason)
	}
	if r.Feedback != "" {
		parts = append(parts, "feedback: "+r.Feedback)
	}
	return strings.Join(parts, " · ")
}

func (p *hooksPanel) viewReview(width int) ([]string, int, string) {
	items := p.reviewItems()
	var lines []string
	lines = appendWrapped(lines, "", "Review executable hooks. Approve or decline the displayed definition and revision.", width)
	lines = append(lines, "")
	if p.err != "" {
		lines = appendWrapped(lines, "Error: ", p.err, width)
	}
	if len(items) == 0 {
		lines = append(lines, "Nothing needs review.")
		return lines, 0, "ctrl+r refresh · esc back"
	}
	focus := 0
	for i, it := range items {
		before := len(lines)
		marker := "  "
		style := lipgloss.NewStyle().Foreground(theme.Current().FGDefault)
		if i == p.reviewCur {
			marker = "▸ "
			style = style.Bold(true)
			focus = before
		}
		box := "[ ]"
		if p.reviewSel[hookKey(it.Source, it.ID)] {
			box = "[x]"
		}
		line := fmt.Sprintf("%s %s %s:%s · %s · fingerprint %s", box, marker, it.Source, it.ID, hookStateWord(it), nonEmpty(it.Fingerprint, "missing"))
		for _, row := range strings.Split(wrapText(line, width), "\n") {
			lines = append(lines, style.Render(row))
		}
		if it.Definition.Command != "" {
			lines = appendWrapped(lines, "      command: ", it.Definition.Command, max(width-14, 10))
		}
		if it.ScriptDiff != "" {
			lines = appendWrapped(lines, "      ", it.ScriptDiff, max(width-6, 10))
		} else if it.ScriptDigest != "" {
			lines = appendWrapped(lines, "      digest: ", it.ScriptDigest, max(width-14, 10))
		}
		if it.Previous != nil {
			lines = appendWrapped(lines, "      revision: ", definitionSummary(*it.Previous), max(width-16, 10))
		}
	}
	return lines, focus, "space select · a/d approve/decline · A/D all · ctrl+r refresh · esc back"
}

func definitionSummary(d acpwire.HookDefinition) string {
	timeout := 0
	if d.TimeoutMS != nil {
		timeout = *d.TimeoutMS
	}
	return fmt.Sprintf("event=%s command=%s timeout=%dms access=%s policy=%s", d.Event, d.Command, timeout, nonEmpty(d.DataAccess, "summary"), nonEmpty(d.OnError, "warn"))
}

func (p *hooksPanel) viewActivity(width int) ([]string, int, string) {
	var lines []string
	if p.busy && p.activity == nil {
		lines = append(lines, "Loading activity…")
		return lines, 0, "esc back"
	}
	if p.activity == nil {
		lines = append(lines, "No activity loaded.")
		return lines, 0, "r refresh · ctrl+r reload list · esc back"
	}
	if p.err != "" {
		lines = appendWrapped(lines, "Error: ", p.err, width)
	}
	var feed []string
	if t := p.activity.Totals; t != nil {
		lines = appendWrapped(lines, "", fmt.Sprintf("Count: %d · failures: %d · timeouts: %d · subsequently verified: %d", t.Count, t.Failures, t.Timeouts, t.SubsequentlyVerified), width)
		lines = append(lines, "")
	}
	if len(p.activity.Activity) == 0 {
		lines = append(lines, "No retained hook activity yet.")
		return lines, 0, "r refresh · ctrl+r reload list · esc back"
	}
	for _, a := range p.activity.Activity {
		line := fmt.Sprintf("%s · %s:%s · %s · step %d · %dms · %s", a.Time, a.Source, a.ID, a.Event, a.Step, a.DurationMS, nonEmpty(a.Category, "ok"))
		if a.Intervention {
			line += " · intervention"
		}
		if a.Limit > 0 {
			line += fmt.Sprintf(" · budget %d/%d", a.Used, a.Limit)
		}
		if a.Reason != "" {
			line += " · " + a.Reason
		}
		feed = appendWrapped(feed, "", line, width)
	}
	start := p.activityScroll
	if start > len(feed) {
		start = len(feed)
	}
	lines = append(lines, feed[start:]...)
	return lines, len(lines) - 1, "↑↓ scroll · r refresh · ctrl+r reload list · esc back"
}

func (p *hooksPanel) viewForm(width int) ([]string, int, string) {
	f := p.form
	if f == nil {
		return nil, 0, "esc back"
	}
	var lines []string
	lines = appendWrapped(lines, "", "New or edit hook definition. Saving does not approve it.", width)
	if e := f.values["formError"]; e != "" {
		lines = appendWrapped(lines, "Error: ", e, width)
	}
	if p.err != "" {
		lines = appendWrapped(lines, "Error: ", p.err, width)
	}
	if p.notice != "" {
		lines = appendWrapped(lines, "", p.notice, width)
	}
	focus := 0
	for i, fld := range f.fields {
		before := len(lines)
		marker := "  "
		style := lipgloss.NewStyle().Foreground(theme.Current().FGDefault)
		if i == f.focus {
			marker = "▸ "
			style = style.Bold(true)
			focus = before
		}
		var value string
		switch fld.kind {
		case "text":
			if f.key == fld.key {
				value = f.input.View()
			} else {
				value = f.values[fld.key]
			}
		case "toggle":
			value = "[" + f.values[fld.key] + "]"
		case "action":
			value = "↵"
		}
		line := fmt.Sprintf("%s%s: %s", marker, fld.label, value)
		rows := strings.Split(wrapText(line, width), "\n")
		for r, row := range rows {
			if r == 0 {
				lines = append(lines, style.Render(row))
			} else {
				lines = append(lines, "  "+row)
			}
		}
	}
	return lines, focus, "tab field · space/←→ toggle · ↵ action · ctrl+r refresh · esc cancel"
}

func (p *hooksPanel) viewSample(width int) ([]string, int, string) {
	s := p.sample
	if s == nil {
		return nil, 0, "esc back"
	}
	var lines []string
	lines = appendWrapped(lines, "", fmt.Sprintf("Sample event for %s:%s — editing the JSON below runs nothing.", s.target.Source, s.target.ID), width)
	lines = append(lines, "Event JSON:")
	lines = appendWrapped(lines, "  ", s.input.Value(), width)
	actions := []string{"Edit JSON", "Preview (no execution)", "Test… (runs the real command)"}
	focus := 0
	for i, label := range actions {
		if i == s.action {
			focus = len(lines)
		}
		marker := "  "
		style := lipgloss.NewStyle().Foreground(theme.Current().FGDefault)
		if s.action == i {
			marker = "▸ "
			style = style.Bold(true)
		}
		lines = append(lines, marker+style.Render(label))
	}
	if s.confirm {
		lines = appendWrapped(lines, "", "Test runs the real command with possible side effects. Press Enter again to confirm, Esc to cancel.", width)
	}
	if p.err != "" {
		lines = appendWrapped(lines, "Error: ", p.err, width)
	}
	if s.result != nil || s.errCode != "" {
		kind := "Preview"
		if s.mode == "test" {
			kind = "Test"
		}
		lines = appendWrapped(lines, kind+": ", formatHookResult(s.result, true), width)
		if s.errCode != "" {
			if s.errCode == "execution" {
				lines = appendWrapped(lines, "", "Execution error", width)
			} else {
				lines = appendWrapped(lines, "", "Not executed ("+s.errCode+")", width)
			}
			if s.reason != "" {
				lines = appendWrapped(lines, "  ", s.reason, width)
			}
		} else if s.done {
			lines = append(lines, "Completed.")
		}
	}
	return lines, focus, "tab action · ↑↓ choose · ↵ run · ctrl+r refresh · esc back"
}

func wrapText(s string, width int) string {
	if width < 8 {
		width = 8
	}
	return ansi.Wrap(strutil.ScrubBlock(s), width, WrapBreakpoints)
}
