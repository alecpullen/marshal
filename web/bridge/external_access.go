package bridge

// external_access.go limits an ordinary session run on an external agent. A
// person's own agent (Claude, say) has tools of its own; Marshal gives it
// only what it cannot do for itself (external-agent-tools E2), limited to the
// session's project and access (E4). No setting widens it past that list.

import (
	"encoding/json"
	"strings"
)

// externalTools is every tool an external agent's session may call on /mcp. A
// name not here is refused before it reaches the tool, whatever the project's
// settings say.
var externalTools = map[string]bool{
	factoryToolProjects:    true,
	factoryToolDefaults:    true,
	factoryToolList:        true,
	factoryToolGet:         true,
	factoryToolStatus:      true,
	factoryToolHealth:      true,
	factoryToolQueue:       true,
	factoryToolActivity:    true,
	factoryToolTranscript:  true,
	factoryToolTimeline:    true,
	factoryToolCreateDraft: true,
	factoryToolSubmitPlans: true,
	factoryToolUpdateDraft: true,
}

// limitExternalAccess is the last step of resolving an external session's
// access: every decision is off, and editDraft is whatever createDraft came
// to.
func limitExternalAccess(access MarshalFactoryAccess) MarshalFactoryAccess {
	none := factoryAuthorityNone
	access.AnswerQuestion = boolPtr(false)
	access.ApproveAndQueue = boolPtr(false)
	access.ApprovalAuthority = &none
	access.Operate = boolPtr(false)
	access.OperateAuthority = &none
	access.Merge = boolPtr(false)
	access.MergeAuthority = &none
	access.MergeStanding = nil
	access.EditDraft = copyBool(access.CreateDraft)
	return access
}

// admitExternalCall refuses a tool outside externalTools, and a change to a
// draft that this session did not create.
func (s *Server) admitExternalCall(binding MarshalSessionBinding, name string, args json.RawMessage) error {
	if !externalTools[name] {
		return errFactoryDenied
	}
	if name != factoryToolUpdateDraft {
		return nil
	}
	var a struct {
		ItemID string `json:"itemId"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return ErrFactoryNotFound
	}
	if s.factory == nil {
		return ErrFactoryNotFound
	}
	item, err := s.factory.Get(strings.TrimSpace(a.ItemID))
	if err != nil || !externalItemOwnedBy(item, binding) {
		return ErrFactoryNotFound
	}
	return nil
}

// externalItemOwnedBy reports whether the item was made by this external
// session: its first event carries this session's id and the same project, so
// a person's draft, another session's and another project's all answer no.
func externalItemOwnedBy(item FactoryItem, binding MarshalSessionBinding) bool {
	if strings.TrimSpace(binding.SessionID) == "" || len(item.History) == 0 {
		return false
	}
	provenance := item.History[0].Provenance
	if provenance == nil || provenance.SessionID != binding.SessionID {
		return false
	}
	return strings.TrimSpace(provenance.ProjectID) == "" || provenance.ProjectID == binding.ProjectID
}

// externalToolDefinitions returns the tools an external session is offered:
// the tools of externalTools its capabilities allow, and nothing from the
// fleet's or the coordinator's own lists.
func externalToolDefinitions(base []map[string]any) []map[string]any {
	out := make([]map[string]any, 0, len(base))
	for _, definition := range base {
		name, _ := definition["name"].(string)
		if !externalTools[name] {
			continue
		}
		out = append(out, definition)
	}
	return out
}
