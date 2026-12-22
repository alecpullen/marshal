package bridge

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strconv"
	"strings"
)

// factoryFormatPatch is a journal record that carries a patch from the item's
// previous version instead of a whole copy of it. It is written when the patch is
// smaller than half the item and the item has had fewer than factoryPatchChain
// patch records since its last full record (design D3).
const factoryFormatPatch = 3

// factoryPatchChain is how many patch records one item may have since its last
// full record. The next record after that is written whole, which bounds the
// replay work a chain costs, and a change that touches most of an item stays
// whole too (design D3).
const factoryPatchChain = 50

// factoryPatchPayload is a format 3 journal record: one request, the item's new
// version, and the patch that turns the item's previous JSON into its new JSON.
// It is wrapped in a factoryRecord and checksummed as a format 1 record is.
type factoryPatchPayload struct {
	Format      uint64          `json:"format"`
	Sequence    uint64          `json:"sequence"`
	RequestID   string          `json:"requestId"`
	ItemID      string          `json:"itemId"`
	CommandHash string          `json:"commandHash"`
	Version     uint64          `json:"version"`
	Patch       json.RawMessage `json:"patch"`
}

// factoryParseJSON decodes one JSON document, keeping numbers as their literal
// text so a diff emits exactly the bytes the document held, and refuses
// trailing data.
func factoryParseJSON(b []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var v any
	if e := d.Decode(&v); e != nil {
		return nil, e
	}
	var extra any
	if e := d.Decode(&extra); e != io.EOF {
		return nil, errors.New("trailing JSON data")
	}
	return v, nil
}

// factoryPatchKey escapes an object key that begins with "$", so a data key can
// never collide with a patch operator (design D2).
func factoryPatchKey(k string) string {
	if strings.HasPrefix(k, "$") {
		return "$" + k
	}
	return k
}

// factoryJSONDiff returns a patch that turns a into b, both JSON documents.
//
// It is an extended JSON merge patch (design D2): objects merge per key and a
// null deletes a key; an array whose old value is a strict prefix of the new one
// appends the new elements; an array of the same length with some elements
// changed patches those elements; any other array change replaces it whole. A value
// that is JSON null where the old value was not is written as {"$null": true},
// and an object key that begins with "$" is escaped by doubling it.
func factoryJSONDiff(a, b []byte) (json.RawMessage, error) {
	x, e := factoryParseJSON(a)
	if e != nil {
		return nil, e
	}
	y, e := factoryParseJSON(b)
	if e != nil {
		return nil, e
	}
	patch, same := factoryJSONDiffValue(x, y)
	if same {
		// An identical non-object pair is replaced whole: an empty object patch
		// would replace a non-object with an object.
		if _, ok := x.(map[string]any); !ok {
			patch = y
		}
	}
	raw, e := json.Marshal(patch)
	if e != nil {
		return nil, e
	}
	return json.RawMessage(raw), nil
}

// factoryJSONDiffValue diffs two decoded JSON values and reports whether they
// are equal. The patch of a changed value is always an operator or a replacement,
// never nil.
func factoryJSONDiffValue(a, b any) (any, bool) {
	if bm, ok := b.(map[string]any); ok {
		am, _ := a.(map[string]any)
		patch := map[string]any{}
		for k, bv := range bm {
			key := factoryPatchKey(k)
			av, had := am[k]
			if bv == nil {
				// JSON null cannot be told apart from a deletion in a merge
				// patch, so a null the old value did not have is an operator.
				if !had || av != nil {
					patch[key] = map[string]any{"$null": true}
				}
				continue
			}
			if !had {
				av = nil
			}
			p, same := factoryJSONDiffValue(av, bv)
			if !same || !had {
				patch[key] = p
			}
		}
		for k := range am {
			if _, ok := bm[k]; !ok {
				patch[factoryPatchKey(k)] = nil
			}
		}
		_, aIsMap := a.(map[string]any)
		return patch, aIsMap && len(patch) == 0
	}
	if ba, ok := b.([]any); ok {
		if aa, aok := a.([]any); aok {
			if len(ba) > len(aa) && reflect.DeepEqual(aa, ba[:len(aa)]) {
				return map[string]any{"$append": ba[len(aa):]}, false
			}
			if len(aa) == len(ba) {
				set := map[string]any{}
				for n := range aa {
					if p, same := factoryJSONDiffValue(aa[n], ba[n]); !same {
						set[strconv.Itoa(n)] = p
					}
				}
				if len(set) == 0 {
					return map[string]any{}, true
				}
				return map[string]any{"$set": set}, false
			}
		}
		return ba, false
	}
	if reflect.DeepEqual(a, b) {
		return nil, true
	}
	return b, false
}

// factoryJSONApply applies patch to a, both JSON documents, and returns the
// result's JSON. It mirrors factoryJSONDiff: a null patch deletes an object key,
// "$null": true sets one to JSON null, "$append" extends an array, "$set"
// patches elements by index, and an object key written as "$$name" unescapes to
// "$name". A malformed operator is an error.
func factoryJSONApply(a []byte, patch json.RawMessage) ([]byte, error) {
	x, e := factoryParseJSON(a)
	if e != nil {
		return nil, e
	}
	y, e := factoryParseJSON(patch)
	if e != nil {
		return nil, e
	}
	out, e := factoryJSONApplyValue(x, y)
	if e != nil {
		return nil, e
	}
	return json.Marshal(out)
}

// factoryJSONApplyValue applies one patch value to one old value. a is nil both
// for a missing object key and for a JSON null, which are the same thing to a
// merge patch; a non-object old value meets an object patch as an empty object.
func factoryJSONApplyValue(a, patch any) (any, error) {
	pm, ok := patch.(map[string]any)
	if !ok {
		return patch, nil
	}
	// A map with an operator key is an operator; a key written as "$$name" is
	// escaped data, not an operator.
	operators := 0
	for k := range pm {
		if strings.HasPrefix(k, "$") && !strings.HasPrefix(k, "$$") {
			operators++
		}
	}
	if operators > 0 {
		if len(pm) != 1 {
			return nil, errors.New("patch operator mixed with other keys")
		}
		for k, v := range pm {
			switch k {
			case "$append":
				arr, ok := a.([]any)
				if !ok {
					return nil, errors.New("$append on a non-array")
				}
				add, ok := v.([]any)
				if !ok {
					return nil, errors.New("$append value is not an array")
				}
				out := make([]any, 0, len(arr)+len(add))
				out = append(out, arr...)
				out = append(out, add...)
				return out, nil
			case "$set":
				arr, ok := a.([]any)
				if !ok {
					return nil, errors.New("$set on a non-array")
				}
				changes, ok := v.(map[string]any)
				if !ok {
					return nil, errors.New("$set value is not an object")
				}
				out := make([]any, len(arr))
				copy(out, arr)
				for idx, sub := range changes {
					n, e := strconv.Atoi(idx)
					if e != nil || strconv.Itoa(n) != idx || n < 0 || n >= len(out) {
						return nil, fmt.Errorf("$set index %q is out of range", idx)
					}
					got, e := factoryJSONApplyValue(out[n], sub)
					if e != nil {
						return nil, e
					}
					out[n] = got
				}
				return out, nil
			case "$null":
				if flag, ok := v.(bool); !ok || !flag {
					return nil, errors.New("malformed $null operator")
				}
				return nil, nil
			default:
				return nil, fmt.Errorf("unknown patch operator %q", k)
			}
		}
	}
	am, _ := a.(map[string]any)
	out := make(map[string]any, len(am)+len(pm))
	for k, v := range am {
		out[k] = v
	}
	for k, v := range pm {
		key := k
		if strings.HasPrefix(k, "$$") {
			key = k[1:]
		} else if strings.HasPrefix(k, "$") {
			return nil, fmt.Errorf("unknown patch operator %q", k)
		}
		if v == nil {
			delete(out, key)
			continue
		}
		got, e := factoryJSONApplyValue(out[key], v)
		if e != nil {
			return nil, e
		}
		out[key] = got
	}
	return out, nil
}
