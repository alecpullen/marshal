package bridge

import (
	"encoding/json"
	"math"
	"reflect"
	"sort"
	"strconv"
)

// Which settings values a record may carry (who-did-what D8): a field's name is
// recorded with its new value only when the field is on this allowlist, scoped
// by route template. Every other field is named without its value.
//
// The allowlist is code beside the fragments (audit_fragments.go), and
// TestNoAllowlistedFieldLooksLikeASecret asserts that no name on it suggests a
// secret. A secret, a token, a URL that may embed credentials, a destination's
// address, a prompt, a plan and free text are never on it.

// auditValueAllowlist is the fields whose new value a record may carry, by
// route template. A nested field's name is its dotted path from the settings
// document's root ("factoryDefaults.maxRounds").
var auditValueAllowlist = map[string]map[string]bool{
	// The factory's host settings: lanes, checkout grace, disk floor and
	// provider limit percent.
	"PUT /api/factory/host-settings": {
		"lanes":                true,
		"checkoutGrace":        true,
		"diskFloor":            true,
		"providerLimitPercent": true,
	},
	// A project's factory defaults: the implementer's and reviewer's model and
	// thinking, max rounds, CI wait and poll.
	"PUT /api/projects/settings": {
		"factoryDefaults.maxRounds":                   true,
		"factoryDefaults.ciWaitSeconds":               true,
		"factoryDefaults.ciPollSeconds":               true,
		"factoryDefaults.implementerRouting.model":    true,
		"factoryDefaults.implementerRouting.thinking": true,
		"factoryDefaults.reviewerRouting.model":       true,
		"factoryDefaults.reviewerRouting.thinking":    true,
	},
}

// auditFieldValueAllowed reports whether route's field may carry its new value
// in the record.
func auditFieldValueAllowed(route, field string) bool {
	return auditValueAllowlist[route][field]
}

// settingsChanges is the fields two settings documents disagree on (D8): each
// leaf's dotted name and, only when the route's allowlist covers it, its new
// value as one short line of plain text. A field whose value did not change is
// not listed.
func settingsChanges(route string, before, after any) []AuditChange {
	var out []AuditChange
	settingsDiff(settingsObject(before), settingsObject(after), "", route, &out)
	sort.Slice(out, func(i, j int) bool { return out[i].Field < out[j].Field })
	return out
}

// settingsObject is a settings value as its JSON object, so two documents can
// be compared by what they carry rather than by their Go types.
func settingsObject(v any) map[string]any {
	if v == nil {
		return nil
	}
	if m, ok := v.(map[string]any); ok {
		return m
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	return m
}

// settingsDiff walks two JSON objects by key: an object on either side is
// walked further, and every other difference names its dotted path. A member
// only on one side differs from the absent side.
func settingsDiff(before, after map[string]any, prefix, route string, out *[]AuditChange) {
	keys := make([]string, 0, len(before)+len(after))
	seen := map[string]bool{}
	for _, m := range []map[string]any{before, after} {
		for key := range m {
			if !seen[key] {
				seen[key] = true
				keys = append(keys, key)
			}
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		path := key
		if prefix != "" {
			path = prefix + "." + key
		}
		bm, bIsObject := before[key].(map[string]any)
		am, aIsObject := after[key].(map[string]any)
		if bIsObject || aIsObject {
			settingsDiff(bm, am, path, route, out)
			continue
		}
		if reflect.DeepEqual(before[key], after[key]) {
			continue
		}
		change := AuditChange{Field: path}
		if auditFieldValueAllowed(route, path) {
			value := settingsPlainValue(after[key])
			change.Value = &value
		}
		*out = append(*out, change)
	}
}

// settingsPlainValue is a setting's value as one short line of plain text, or
// "" when it is absent. Only an allowlisted field is ever given a value, and an
// allowlisted field is a plain scalar: a count, a duration, a percentage, a
// boolean or a model reference.
func settingsPlainValue(v any) string {
	switch value := v.(type) {
	case nil:
		return ""
	case string:
		return auditOneSentence(value)
	case bool:
		if value {
			return "true"
		}
		return "false"
	case float64:
		if value == math.Trunc(value) {
			return strconv.FormatInt(int64(value), 10)
		}
		return strconv.FormatFloat(value, 'f', -1, 64)
	default:
		return ""
	}
}
