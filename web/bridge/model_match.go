package bridge

import (
	"sort"
	"strings"

	"marshal/web/bridge/contract"
)

// modelNameParts is a model's name taken apart: "deepseek/DeepSeek-V4.1-Flash:1214"
// is the base "deepseek v4.1 flash" and the build "1214".
type modelNameParts struct {
	Base    []string
	Build   string   // a release written as four or six to eight digits
	Variant []string // fast, free, abliterated and the like, in the name's order
}

// modelVariantWords are the words that name a variant of a model: a speed,
// price or packaging difference rather than another model.
var modelVariantWords = map[string]bool{
	"fast":        true,
	"free":        true,
	"turbo":       true,
	"abliterated": true,
	"uncensored":  true,
	"preview":     true,
	"thinking":    true,
	"fp8":         true,
	"fp16":        true,
	"q4":          true,
	"q8":          true,
}

// readModelName takes a model id or a provider's build word apart. Everything
// up to the last "/" is dropped, the rest lower-cased and split at -, _, : and
// spaces. A release written as digits (four, or six to eight) is the build;
// the variant words are separated; the rest is the base.
func readModelName(id string) modelNameParts {
	if i := strings.LastIndex(id, "/"); i >= 0 {
		id = id[i+1:]
	}
	id = strings.ToLower(id)
	fields := strings.FieldsFunc(id, func(r rune) bool {
		return r == '-' || r == '_' || r == ':' || r == ' ' || r == '\t'
	})
	var parts modelNameParts
	for _, f := range fields {
		f = normalizeModelPart(f)
		if f == "" {
			continue
		}
		if modelVariantWords[f] {
			parts.Variant = append(parts.Variant, f)
			continue
		}
		if isBuildNumber(f) {
			// A later release number replaces an earlier one.
			parts.Build = f
			continue
		}
		parts.Base = append(parts.Base, f)
	}
	return parts
}

// normalizeModelPart makes "v4p1" and "v4.1" the same part.
func normalizeModelPart(part string) string {
	b := []byte(part)
	for i := 1; i+1 < len(b); i++ {
		if b[i] == 'p' && isDigit(b[i-1]) && isDigit(b[i+1]) {
			b[i] = '.'
		}
	}
	return string(b)
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

// isBuildNumber reports whether part is a release written as four, or six to
// eight, digits.
func isBuildNumber(part string) bool {
	n := len(part)
	if n != 4 && (n < 6 || n > 8) {
		return false
	}
	for i := 0; i < n; i++ {
		if !isDigit(part[i]) {
			return false
		}
	}
	return true
}

// matchRank orders the ways a match can resemble the model asked for.
func matchRank(kind string) int {
	switch kind {
	case contract.ModelMatchBuild:
		return 0
	case contract.ModelMatchVariant:
		return 1
	case contract.ModelMatchOther:
		return 2
	case contract.ModelMatchName:
		return 3
	default:
		return 4
	}
}

// similarModels are the models of the other providers that may be model, best
// first, then by reference. At most two for each provider.
func similarModels(model string, discovered map[string][]contract.DiscoveredModel) []contract.ModelMatch {
	provider, id, ok := splitModelRef(model)
	if !ok {
		return nil
	}
	target := discoveredParts(id, discoveredBuild(discovered, provider, id))

	type candidate struct {
		match contract.ModelMatch
		rank  int
	}
	var perProvider = map[string][]candidate{}
	for name, list := range discovered {
		if name == provider {
			continue
		}
		for _, m := range list {
			parts := discoveredParts(m.ID, m.Build)
			kind, differs := compareModelParts(target, parts)
			if kind == "" {
				continue
			}
			perProvider[name] = append(perProvider[name], candidate{
				match: contract.ModelMatch{
					Model:   name + "/" + m.ID,
					Name:    m.Name,
					Build:   m.Build,
					Match:   kind,
					Differs: differs,
				},
				rank: matchRank(kind),
			})
		}
	}
	var all []contract.ModelMatch
	for _, list := range perProvider {
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].rank != list[j].rank {
				return list[i].rank < list[j].rank
			}
			return list[i].match.Model < list[j].match.Model
		})
		if len(list) > 2 {
			list = list[:2]
		}
		for _, c := range list {
			all = append(all, c.match)
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		ri, rj := matchRank(all[i].Match), matchRank(all[j].Match)
		if ri != rj {
			return ri < rj
		}
		return all[i].Model < all[j].Model
	})
	return all
}

// splitModelRef splits a canonical "<provider>/<model>" reference. A model id
// may itself hold slashes, so the provider ends at the first one.
func splitModelRef(ref string) (provider, id string, ok bool) {
	i := strings.Index(ref, "/")
	if i <= 0 || i == len(ref)-1 {
		return "", "", false
	}
	return ref[:i], ref[i+1:], true
}

func discoveredBuild(discovered map[string][]contract.DiscoveredModel, provider, id string) string {
	for _, m := range discovered[provider] {
		if m.ID == id {
			return m.Build
		}
	}
	return ""
}

// discoveredParts reads a model's name, taking the provider's own build word
// when it named one.
func discoveredParts(id, build string) modelNameParts {
	parts := readModelName(id)
	if build != "" {
		if b := readModelName(build); b.Build != "" {
			parts.Build = b.Build
		}
	}
	return parts
}

// compareModelParts reports how candidate resembles target, "" when it does
// not, with the parts that only one of them has.
func compareModelParts(target, cand modelNameParts) (string, []string) {
	sameBase := sameParts(target.Base, cand.Base)
	sameVariant := sameParts(target.Variant, cand.Variant)
	buildsAgree := target.Build != "" && cand.Build != "" && target.Build == cand.Build
	if sameBase {
		if buildsAgree {
			if sameVariant {
				return contract.ModelMatchBuild, nil
			}
			return contract.ModelMatchVariant, differsParts(target, cand)
		}
		if !sameVariant {
			return contract.ModelMatchVariant, differsParts(target, cand)
		}
		if target.Build != cand.Build {
			return contract.ModelMatchOther, differsParts(target, cand)
		}
		return contract.ModelMatchName, nil
	}
	if nearModelBase(target.Base, cand.Base) {
		return contract.ModelMatchNear, differsParts(target, cand)
	}
	return "", nil
}

func sameParts(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// nearModelBase reports whether at least two thirds of the parts of both bases
// are shared, and the first part is.
func nearModelBase(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 || a[0] != b[0] {
		return false
	}
	inA := map[string]bool{}
	for _, p := range a {
		inA[p] = true
	}
	shared := 0
	seen := map[string]bool{}
	for _, p := range b {
		if inA[p] && !seen[p] {
			shared++
			seen[p] = true
		}
	}
	longest := len(a)
	if len(b) > longest {
		longest = len(b)
	}
	return shared*3 >= longest*2
}

func differsParts(target, cand modelNameParts) []string {
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		out = append(out, s)
	}
	inTarget := map[string]bool{}
	for _, v := range target.Variant {
		inTarget[v] = true
	}
	inCand := map[string]bool{}
	for _, v := range cand.Variant {
		inCand[v] = true
		if !inTarget[v] {
			add(v)
		}
	}
	for _, v := range target.Variant {
		if !inCand[v] {
			add(v)
		}
	}
	if target.Build != cand.Build {
		add(target.Build)
		add(cand.Build)
	}
	return out
}
