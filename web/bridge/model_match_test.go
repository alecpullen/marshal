package bridge

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"marshal/web/bridge/contract"
)

func TestReadModelName(t *testing.T) {
	cases := []struct {
		id   string
		want modelNameParts
	}{
		{
			id:   "deepseek/DeepSeek-V4.1-Flash:1214",
			want: modelNameParts{Base: []string{"deepseek", "v4.1", "flash"}, Build: "1214"},
		},
		{
			id:   "deepseek-v4.1-flash:1017",
			want: modelNameParts{Base: []string{"deepseek", "v4.1", "flash"}, Build: "1017"},
		},
		{
			id:   "deepseek-v4.1-flash",
			want: modelNameParts{Base: []string{"deepseek", "v4.1", "flash"}},
		},
		{
			id:   "deepseek-v4.1-flash-fast",
			want: modelNameParts{Base: []string{"deepseek", "v4.1", "flash"}, Variant: []string{"fast"}},
		},
		{
			id:   "deepseek/deepseek-v4.1-flash-0910:fast",
			want: modelNameParts{Base: []string{"deepseek", "v4.1", "flash"}, Build: "0910", Variant: []string{"fast"}},
		},
		{
			id:   "deepseek-v4-pro",
			want: modelNameParts{Base: []string{"deepseek", "v4", "pro"}},
		},
		{
			id:   "glm-5.3-flash",
			want: modelNameParts{Base: []string{"glm", "5.3", "flash"}},
		},
		{
			id:   "model-V4P1-x",
			want: modelNameParts{Base: []string{"model", "v4.1", "x"}},
		},
	}
	for _, tc := range cases {
		got := readModelName(tc.id)
		if !reflect.DeepEqual(got.Base, tc.want.Base) || got.Build != tc.want.Build || !reflect.DeepEqual(got.Variant, tc.want.Variant) {
			t.Errorf("readModelName(%q) = %+v, want %+v", tc.id, got, tc.want)
		}
	}
}

func TestSimilarModels(t *testing.T) {
	discovered := map[string][]contract.DiscoveredModel{
		"opencode": {
			{ID: "deepseek-v4.1-flash-1214", Name: "DeepSeek V4.1 Flash 1214", Build: "deepseek/deepseek-v4.1-flash-1214"},
			{ID: "deepseek-v4.1-flash-1017", Build: "deepseek/deepseek-v4.1-flash-1017"},
			{ID: "deepseek-v4.1-flash"},
			{ID: "deepseek-v4.1-flash-fast"},
			{ID: "deepseek-v4-pro"},
			{ID: "glm-5.3-flash"},
		},
		"other": {
			{ID: "deepseek/deepseek-v4.1-flash-0910:fast"},
			{ID: "glm-5.3"},
		},
	}

	got := similarModels("openai/deepseek-v4.1-flash:1214", discovered)
	// At most two per provider: opencode's best are its build and its variant.
	want := []contract.ModelMatch{
		{Model: "opencode/deepseek-v4.1-flash-1214", Name: "DeepSeek V4.1 Flash 1214",
			Build: "deepseek/deepseek-v4.1-flash-1214", Match: contract.ModelMatchBuild},
		{Model: "opencode/deepseek-v4.1-flash-fast", Match: contract.ModelMatchVariant, Differs: []string{"fast", "1214"}},
		{Model: "other/deepseek/deepseek-v4.1-flash-0910:fast", Match: contract.ModelMatchVariant,
			Differs: []string{"fast", "1214", "0910"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("similarModels = %+v, want %+v", got, want)
	}

	// A model with no build matches the same base without one by name, and the
	// same base with a build as another release.
	got = similarModels("openai/deepseek-v4.1-flash", map[string][]contract.DiscoveredModel{
		"p": {
			{ID: "deepseek-v4.1-flash"},
			{ID: "deepseek-v4.1-flash-1017"},
		},
	})
	want = []contract.ModelMatch{
		{Model: "p/deepseek-v4.1-flash-1017", Match: contract.ModelMatchOther, Differs: []string{"1017"}},
		{Model: "p/deepseek-v4.1-flash", Match: contract.ModelMatchName},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("similarModels without a build = %+v, want %+v", got, want)
	}

	// The same build by the provider's own word agrees even when the ID has no
	// build in it.
	got = similarModels("openai/deepseek-v4.1-flash:1214", map[string][]contract.DiscoveredModel{
		"p": {{ID: "deepseek-v4.1-flash", Build: "deepseek/deepseek-v4.1-flash-1214"}},
	})
	if len(got) != 1 || got[0].Match != contract.ModelMatchBuild {
		t.Errorf("similarModels by build word = %+v, want one build match", got)
	}

	// flash is part of the name, so glm-5.3-flash and glm-5.3 are a similar
	// name, not a variant.
	got = similarModels("openai/glm-5.3-flash", map[string][]contract.DiscoveredModel{
		"p": {{ID: "glm-5.3"}},
	})
	if len(got) != 1 || got[0].Match != contract.ModelMatchNear {
		t.Errorf("glm-5.3-flash vs glm-5.3 = %+v, want near", got)
	}

	got = similarModels("openai/deepseek-v4.1", map[string][]contract.DiscoveredModel{
		"p": {{ID: "deepseek-v4.1-flash"}},
	})
	if len(got) != 1 || got[0].Match != contract.ModelMatchNear {
		t.Errorf("deepseek-v4.1 vs deepseek-v4.1-flash = %+v, want near", got)
	}
}

func TestSimilarModelsRoute(t *testing.T) {
	s, _, agent := libraryServer(t)
	agent.results["config/get"] = map[string]any{
		"providers": map[string]any{},
		"discovered": map[string]any{
			"opencode": []map[string]any{
				{"id": "deepseek-v4.1-flash-1214", "name": "DeepSeek V4.1 Flash 1214", "build": "deepseek/deepseek-v4.1-flash-1214"},
			},
		},
	}

	rec := doReq(t, s, http.MethodGet, "/api/models/similar?model=openai/deepseek-v4.1-flash:1214", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	var got contract.ModelMatches
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Model != "openai/deepseek-v4.1-flash:1214" || len(got.Matches) != 1 ||
		got.Matches[0].Model != "opencode/deepseek-v4.1-flash-1214" || got.Matches[0].Match != contract.ModelMatchBuild {
		t.Fatalf("answer = %+v", got)
	}

	rec = doReq(t, s, http.MethodGet, "/api/models/similar?model=noslash", nil, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad reference status = %d body = %s", rec.Code, rec.Body.String())
	}

	agent.results["config/get"] = map[string]any{"providers": map[string]any{}, "discovered": map[string]any{}}
	rec = doReq(t, s, http.MethodGet, "/api/models/similar?model=nobody/deepseek-v4.1-flash", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("provider without a list status = %d body = %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Matches == nil || len(got.Matches) != 0 {
		t.Fatalf("matches for a provider without a list = %+v, want empty", got.Matches)
	}
}
