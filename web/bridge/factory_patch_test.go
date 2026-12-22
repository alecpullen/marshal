package bridge

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"
)

// canonicalJSON decodes one JSON document, keeping numbers as their literal
// text, and encodes it deterministically: Go sorts map keys.
func canonicalJSON(t *testing.T, raw []byte) []byte {
	t.Helper()
	v, e := factoryParseJSON(raw)
	if e != nil {
		t.Fatalf("parsing %s: %v", raw, e)
	}
	out, e := json.Marshal(v)
	if e != nil {
		t.Fatalf("encoding %s: %v", raw, e)
	}
	return out
}

func TestJSONDiffApplyRoundTrip(t *testing.T) {
	for _, c := range []struct{ name, a, b string }{
		{"unchanged", `{"a":1,"x":[1,2]}`, `{"a":1,"x":[1,2]}`},
		{"object add", `{"a":1}`, `{"a":1,"b":2}`},
		{"object change", `{"a":1,"b":2}`, `{"a":1,"b":3}`},
		{"object delete", `{"a":1,"b":2}`, `{"a":1}`},
		{"null value", `{"a":1}`, `{"a":null}`},
		{"absent to null", `{}`, `{"a":null}`},
		{"null to value", `{"a":null}`, `{"a":1}`},
		{"null to object", `{"a":null}`, `{"a":{"b":1}}`},
		{"array append", `{"x":[1,2]}`, `{"x":[1,2,3]}`},
		{"array append two", `{"x":[1]}`, `{"x":[1,2,3]}`},
		{"array element set", `{"x":[1,2,3]}`, `{"x":[1,4,3]}`},
		{"array replace", `{"x":[1,2]}`, `{"x":[2,1]}`},
		{"array shrink", `{"x":[1,2,3]}`, `{"x":[1,2]}`},
		{"array to empty", `{"x":[1,2]}`, `{"x":[]}`},
		{"nested arrays", `{"x":[[1],[2]]}`, `{"x":[[1],[2,3]]}`},
		{"nested array element", `{"x":[{"a":1}]}`, `{"x":[{"a":2}]}`},
		{"nested object null", `{"x":{"a":1}}`, `{"x":{"a":null}}`},
		{"object to array", `{"x":{"a":1}}`, `{"x":[1]}`},
		{"array to object", `{"x":[1]}`, `{"x":{"a":1}}`},
		{"dollar keys", `{"$append":1,"$set":2}`, `{"$append":2,"$set":2}`},
		{"new dollar key", `{"a":1}`, `{"a":1,"$null":2}`},
		{"dollar key null", `{"$null":1}`, `{"$null":null}`},
		{"empty object to keys", `{}`, `{"a":{"b":[1,2]},"c":null}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			patch, e := factoryJSONDiff([]byte(c.a), []byte(c.b))
			if e != nil {
				t.Fatalf("diff(%s, %s): %v", c.a, c.b, e)
			}
			if len(patch) == 0 || patch[0] != '{' {
				t.Fatalf("diff(%s, %s) = %s, want a patch object", c.a, c.b, patch)
			}
			got, e := factoryJSONApply([]byte(c.a), patch)
			if e != nil {
				t.Fatalf("apply(%s, %s): %v", c.a, patch, e)
			}
			want := canonicalJSON(t, []byte(c.b))
			if !bytes.Equal(canonicalJSON(t, got), want) {
				t.Fatalf("apply(%s, diff(%s, %s)) = %s, want %s", c.a, c.a, c.b, got, want)
			}
		})
	}
}

// TestJSONDiffNullOperator pins that a JSON null the old value did not have is
// written as an operator, not as a bare null a merge patch would read as a
// deletion.
func TestJSONDiffNullOperator(t *testing.T) {
	patch, e := factoryJSONDiff([]byte(`{"a":1}`), []byte(`{"a":null}`))
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.Contains(patch, []byte(`"$null":true`)) {
		t.Fatalf("diff = %s, want a $null operator", patch)
	}
}

// TestJSONDiffApplyMalformedOperator pins that a malformed patch operator is an
// error, never a silent value.
func TestJSONDiffApplyMalformedOperator(t *testing.T) {
	for _, patch := range []string{
		`{"$append":[1]}`,
		`{"$set":{"0":1}}`,
		`{"$null":false}`,
		`{"$append":[],"a":1}`,
		`{"$unknown":true}`,
	} {
		t.Run(patch, func(t *testing.T) {
			if out, e := factoryJSONApply([]byte(`{"x":[1]}`), json.RawMessage(patch)); e == nil {
				t.Fatalf("apply(%s) = %s, want an error", patch, out)
			}
		})
	}
}

// TestJSONDiffItemsFixture diffs consecutive versions of every item a scripted
// journal writes, and checks each patch turns the earlier version into the
// later one (design D2). Both sides pass through a FactoryItem decode/encode
// round trip, exactly as the store does.
func TestJSONDiffItemsFixture(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	s, e := OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	versions := map[string][][]byte{}
	record := func(i FactoryItem, e error) FactoryItem {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
		raw, e := json.Marshal(i)
		if e != nil {
			t.Fatal(e)
		}
		versions[i.ID] = append(versions[i.ID], raw)
		return i
	}
	a := record(s.Create(factoryReqNamed("create-a", "a"), now))
	b := record(s.Create(factoryReqNamed("create-b", "b"), now))
	record(s.Update(a.ID, "a-title", 1, json.RawMessage(`{"kind":"title"}`), func(i *FactoryItem) error {
		i.Title = "a changed"
		return nil
	}, now))
	record(s.Update(a.ID, "a-note", 2, json.RawMessage(`{"kind":"note"}`), func(i *FactoryItem) error {
		i.History = append(i.History, FactoryEvent{Sequence: 2, At: now, Kind: "note", Message: "a note"})
		return nil
	}, now))
	record(s.Update(a.ID, "a-decision", 3, json.RawMessage(`{"kind":"decision"}`), func(i *FactoryItem) error {
		i.Decision = &FactoryDecision{Kind: "proceed", Reason: "shipped"}
		return nil
	}, now))
	record(s.Update(a.ID, "a-null", 4, json.RawMessage(`{"kind":"null"}`), func(i *FactoryItem) error {
		i.Decision = nil
		return nil
	}, now))
	record(s.Update(b.ID, "b-large", 1, json.RawMessage(`{"kind":"large"}`), func(i *FactoryItem) error {
		i.History = append(i.History, FactoryEvent{Sequence: 2, At: now, Kind: "note", Message: string(bytes.Repeat([]byte("x"), 6000))})
		return nil
	}, now))
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	// Compact and append one more version, so a patch applies after a format 2
	// preamble too.
	t.Setenv("MARSHAL_FACTORY_COMPACT", "always")
	s, e = OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	record(s.Update(a.ID, "a-after-compact", 5, json.RawMessage(`{"kind":"after"}`), func(i *FactoryItem) error {
		i.Title = "a after compaction"
		return nil
	}, now))
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	seen := 0
	for id, list := range versions {
		for n := 1; n < len(list); n++ {
			prev, next := list[n-1], list[n]
			patch, e := factoryJSONDiff(prev, next)
			if e != nil {
				t.Fatalf("%s v%d: diff: %v", id, n+1, e)
			}
			got, e := factoryJSONApply(prev, patch)
			if e != nil {
				t.Fatalf("%s v%d: apply: %v", id, n+1, e)
			}
			var a, b FactoryItem
			if e := json.Unmarshal(got, &a); e != nil {
				t.Fatalf("%s v%d: decoding the applied item: %v", id, n+1, e)
			}
			if e := json.Unmarshal(next, &b); e != nil {
				t.Fatalf("%s v%d: decoding the next item: %v", id, n+1, e)
			}
			x, _ := json.Marshal(a)
			y, _ := json.Marshal(b)
			if !bytes.Equal(x, y) {
				t.Fatalf("%s v%d: applied item differs:\ngot  %s\nwant %s", id, n+1, x, y)
			}
			seen++
		}
	}
	if seen < 4 {
		t.Fatalf("checked %d version pairs, want at least 4", seen)
	}
}

func FuzzJSONDiffApply(f *testing.F) {
	for _, c := range [][2]string{
		{`{"a":1}`, `{"a":2}`},
		{`{"a":1,"b":2}`, `{"a":1,"b":2,"c":3}`},
		{`{"x":[1,2]}`, `{"x":[1,2,3]}`},
		{`{"x":[{"a":1}]}`, `{"x":[{"a":2}]}`},
		{`{"a":{"b":1}}`, `{"a":null}`},
		{`{}`, `{"x":null}`},
		{`{"$append":1}`, `{"$append":2}`},
	} {
		f.Add([]byte(c[0]), []byte(c[1]))
	}
	f.Fuzz(func(t *testing.T, a, b []byte) {
		if _, e := factoryParseJSON(a); e != nil {
			t.Skip()
		}
		if _, e := factoryParseJSON(b); e != nil {
			t.Skip()
		}
		patch, e := factoryJSONDiff(a, b)
		if e != nil {
			t.Fatalf("diff(%s, %s): %v", a, b, e)
		}
		got, e := factoryJSONApply(a, patch)
		if e != nil {
			t.Fatalf("apply(%s, %s): %v", a, patch, e)
		}
		want := canonicalJSON(t, b)
		if !bytes.Equal(canonicalJSON(t, got), want) {
			t.Fatalf("apply(%s, diff(%s, %s)) = %s, want %s", a, a, b, got, want)
		}
	})
}
