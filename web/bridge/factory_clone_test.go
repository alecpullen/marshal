package bridge

import (
	"encoding/json"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"time"
)

func cloneJSONRoundTrip[T any](v T) T {
	b, _ := json.Marshal(v)
	var c T
	_ = json.Unmarshal(b, &c)
	return c
}

var (
	cloneTimeType = reflect.TypeOf(time.Time{})
	cloneRawType  = reflect.TypeOf(json.RawMessage(nil))
)

// cloneFill populates every exported field reachable from v. mode 0 leaves
// slices/maps/pointers nil, 1 fills them, 2 makes them empty but non-nil.
func cloneFill(v reflect.Value, r *rand.Rand, mode, depth int) {
	switch {
	case v.Type() == cloneTimeType:
		v.Set(reflect.ValueOf(time.Unix(1700000000+int64(r.Intn(1e6)), 0).UTC()))
		return
	case v.Type() == cloneRawType:
		if mode == 1 {
			v.Set(reflect.ValueOf(json.RawMessage(`{"a":[1,2,{"b":"c"}]}`)))
		} else if mode == 2 {
			v.Set(reflect.ValueOf(json.RawMessage(`null`)))
		}
		return
	}
	switch v.Kind() {
	case reflect.String:
		v.SetString(strings.Repeat("x", r.Intn(8)+1))
	case reflect.Bool:
		v.SetBool(r.Intn(2) == 0)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(int64(r.Intn(100) + 1))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(uint64(r.Intn(100) + 1))
	case reflect.Float32, reflect.Float64:
		v.SetFloat(float64(r.Intn(100)) + 0.5)
	case reflect.Ptr:
		if mode == 0 || depth > 6 {
			return
		}
		v.Set(reflect.New(v.Type().Elem()))
		cloneFill(v.Elem(), r, mode, depth+1)
	case reflect.Slice:
		if mode == 0 || depth > 6 {
			return
		}
		n := 0
		if mode == 1 {
			n = 2
		}
		v.Set(reflect.MakeSlice(v.Type(), n, n))
		for i := 0; i < n; i++ {
			cloneFill(v.Index(i), r, mode, depth+1)
		}
	case reflect.Map:
		if mode == 0 || depth > 6 || v.Type().Key().Kind() != reflect.String {
			return
		}
		v.Set(reflect.MakeMap(v.Type()))
		if mode == 1 {
			for i := 0; i < 2; i++ {
				e := reflect.New(v.Type().Elem()).Elem()
				cloneFill(e, r, mode, depth+1)
				v.SetMapIndex(reflect.ValueOf(strings.Repeat("k", i+1)).Convert(v.Type().Key()), e)
			}
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				cloneFill(v.Field(i), r, mode, depth+1)
			}
		}
	case reflect.Array:
		for i := 0; i < v.Len(); i++ {
			cloneFill(v.Index(i), r, mode, depth+1)
		}
	}
}

func cloneItems(t testing.TB) []FactoryItem {
	t.Helper()
	var out []FactoryItem
	for mode := 0; mode < 3; mode++ {
		for seed := int64(1); seed <= 5; seed++ {
			var it FactoryItem
			cloneFill(reflect.ValueOf(&it).Elem(), rand.New(rand.NewSource(seed)), mode, 0)
			out = append(out, it)
		}
	}
	req := factoryReq()
	now := time.Now().UTC()
	cfg := req.Config
	out = append(out, FactoryItem{
		ID: "real", Title: req.Title, State: "checking", Version: 1, Draft: req,
		Approvals: []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, Config: cfg, ApprovedAt: now}},
		Rounds:    []FactoryRound{{Number: 1, HeadSHA: "h", Implementation: &FactoryReport{OperationID: "op", Narration: &FactoryNarration{Excerpts: []FactoryExcerpt{{Path: "a", Code: "b"}}}}}},
		CreatedAt: now, UpdatedAt: now,
	}, FactoryItem{})
	return out
}

func TestFactoryDeepCopyMatchesJSONRoundTrip(t *testing.T) {
	for i, it := range cloneItems(t) {
		got, _ := json.Marshal(factoryDeepCopy(it))
		want, _ := json.Marshal(cloneJSONRoundTrip(it))
		if string(got) != string(want) {
			t.Fatalf("item %d: deep copy differs from JSON round trip\n got: %.400s\nwant: %.400s", i, got, want)
		}
		if !reflect.DeepEqual(factoryDeepCopy(it), cloneJSONRoundTrip(it)) {
			t.Fatalf("item %d: deep copy is not DeepEqual to the JSON round trip", i)
		}
	}
}

func TestFactoryDeepCopyIsIndependent(t *testing.T) {
	var it FactoryItem
	cloneFill(reflect.ValueOf(&it).Elem(), rand.New(rand.NewSource(9)), 1, 0)
	before, _ := json.Marshal(it)
	c := factoryDeepCopy(it)
	// Mutate every reachable string, slice element and map value of the copy.
	cloneScribble(reflect.ValueOf(&c).Elem(), 0)
	after, _ := json.Marshal(it)
	if string(before) != string(after) {
		t.Fatal("mutating the copy changed the original")
	}
	if changed, _ := json.Marshal(c); string(changed) == string(before) {
		t.Fatal("scribble changed nothing; the test is vacuous")
	}
}

func cloneScribble(v reflect.Value, depth int) {
	if depth > 8 || v.Type() == cloneTimeType {
		return
	}
	switch v.Kind() {
	case reflect.String:
		v.SetString("MUTATED")
	case reflect.Ptr:
		if !v.IsNil() {
			cloneScribble(v.Elem(), depth+1)
		}
	case reflect.Slice:
		if v.Type() == cloneRawType {
			if v.Len() > 0 {
				v.Index(0).SetUint('[')
			}
			return
		}
		for i := 0; i < v.Len(); i++ {
			cloneScribble(v.Index(i), depth+1)
		}
	case reflect.Map:
		for _, k := range v.MapKeys() {
			e := reflect.New(v.Type().Elem()).Elem()
			e.Set(v.MapIndex(k))
			cloneScribble(e, depth+1)
			v.SetMapIndex(k, e)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				cloneScribble(v.Field(i), depth+1)
			}
		}
	}
}

func cloneLargeItem() FactoryItem {
	var it FactoryItem
	cloneFill(reflect.ValueOf(&it).Elem(), rand.New(rand.NewSource(3)), 1, 0)
	log := strings.Repeat("log line\n", 4000)
	for i := 0; i < 60; i++ {
		var r FactoryRound
		cloneFill(reflect.ValueOf(&r).Elem(), rand.New(rand.NewSource(int64(i))), 1, 0)
		r.Number = i
		it.Rounds = append(it.Rounds, r)
		it.Approvals = append(it.Approvals, FactoryApproval{Revision: uint64(i), Plan: log, Spec: log})
	}
	return it
}

func TestFactoryDeepCopyIsMuchFaster(t *testing.T) {
	if testing.Short() {
		t.Skip("timing test")
	}
	it := cloneLargeItem()
	if b, _ := json.Marshal(it); len(b) < 1<<20 {
		t.Fatalf("item is only %d bytes of JSON", len(b))
	}
	best := func(f func()) time.Duration {
		m := time.Duration(1 << 62)
		for i := 0; i < 5; i++ {
			s := time.Now()
			f()
			if d := time.Since(s); d < m {
				m = d
			}
		}
		return m
	}
	slow := best(func() { cloneJSONRoundTrip(it) })
	fast := best(func() { factoryDeepCopy(it) })
	t.Logf("json round trip %v, deep copy %v, speed-up %.1fx", slow, fast, float64(slow)/float64(fast))
	if slow < 10*fast {
		t.Fatalf("deep copy %v is not 10x faster than the round trip %v", fast, slow)
	}
}

func BenchmarkFactoryCopy(b *testing.B) {
	it := cloneLargeItem()
	b.Run("deep", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			factoryDeepCopy(it)
		}
	})
	b.Run("json", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			cloneJSONRoundTrip(it)
		}
	})
}
