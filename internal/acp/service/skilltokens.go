package service

import (
	"fmt"
	"strings"

	"marshal/internal/acpwire"
	"marshal/internal/skills"
)

// skillUnavailable is the refusal of a :<skill> token that cannot be
// activated. It carries its own code so a client can tell a refused token
// from a failed run, and its message names the cause and the fix.
func skillUnavailable(format string, args ...any) *acpwire.Error {
	return &acpwire.Error{
		Code:    acpwire.CodeSkillUnavailable,
		Message: fmt.Sprintf(format, args...),
	}
}

// resolveSkillTokens parses text for :<skill> tokens and activates each one.
// It validates every candidate before the first load, so a refusal activates
// nothing, then loads each name with skills.LoadSkillIntoSession — the same
// entry point the panel's "Load now" and skill.load use, so the load gate is
// never consulted and an already-active skill is a success. It returns the
// text the turn carries; when nothing remains of it, the text becomes
// "Follow the loaded skill: <name>." (plural for several), because an empty
// user message is rejected by some providers.
func (s *Session) resolveSkillTokens(text string) (string, []string, error) {
	if !strings.Contains(text, ":") {
		return text, nil, nil
	}
	candidates := skills.ScanSkillTokens(text)
	index := s.index()
	var drop []skills.SkillToken
	var names []string
	seen := make(map[string]bool, len(candidates))
	for _, c := range candidates {
		if index == nil {
			if skills.LooksLikeSkillName(c.Name) {
				return "", nil, skillUnavailable("this session has no skill index — restart Marshal to build one")
			}
			continue
		}
		if _, ok := index.Load(c.Name); ok {
			drop = append(drop, c)
			if !seen[c.Name] {
				seen[c.Name] = true
				names = append(names, c.Name)
			}
			continue
		}
		if skills.LooksLikeSkillName(c.Name) {
			return "", nil, skillUnavailable(
				"unknown skill :%s — this session has no such skill; write \\:%s to send the text literally",
				c.Name, c.Name)
		}
	}
	for _, name := range names {
		if err := skills.LoadSkillIntoSession(index, s.state, name); err != nil {
			return "", nil, err
		}
	}
	out := skills.CutSkillTokens(text, drop)
	if out == "" && len(names) > 0 {
		if len(names) == 1 {
			out = "Follow the loaded skill: " + names[0] + "."
		} else {
			out = "Follow the loaded skills: " + strings.Join(names, ", ") + "."
		}
	}
	return out, names, nil
}
