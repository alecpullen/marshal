package tui

import "marshal/internal/acpwire"

// restoreSkillDraft puts a prompt refused for an unloadable :<skill> token
// back in the composer verbatim, tokens included, and notes the refusal's
// own message. It arms nothing: a name this session does not have has no
// send-anyway. It is restoreVisionDraft without the arming.
func (m *Model) restoreSkillDraft(err error) {
	d := m.visionDraft
	if d == nil {
		m.note(err.Error())
		return
	}
	m.input.SetValue(d.line)
	m.images = append([]acpwire.PromptImage(nil), d.images...)
	m.note(err.Error())
}
