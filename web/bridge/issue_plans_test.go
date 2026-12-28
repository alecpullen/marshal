package bridge

import (
	"net/http"
	"strings"
	"testing"
)

// TestIssuePlanSettings checks that the issue-planning settings accept a
// complete value and the documented defaults, and refuse a model that is not
// a provider/model reference, a thinking effort without a model, and a draft
// limit outside 0..50.
func TestIssuePlanSettings(t *testing.T) {
	e, s, root := projectEnv(t)
	_ = e

	accepted := map[string]struct {
		in   *IssuePlans
		want IssuePlans
	}{
		"nil": {in: nil, want: IssuePlans{}},
		"empty": {
			in:   &IssuePlans{},
			want: IssuePlans{},
		},
		"model and effort": {
			in:   &IssuePlans{Model: "ollama-cloud/glm-5.4", Thinking: "high", NoComments: true, MaxDrafts: 5},
			want: IssuePlans{Model: "ollama-cloud/glm-5.4", Thinking: "high", NoComments: true, MaxDrafts: 5},
		},
		"trimmed": {
			in:   &IssuePlans{Model: "  ollama-cloud/glm-5.4  ", Thinking: "  low  "},
			want: IssuePlans{Model: "ollama-cloud/glm-5.4", Thinking: "low"},
		},
		"max drafts bounds": {
			in:   &IssuePlans{MaxDrafts: 50},
			want: IssuePlans{MaxDrafts: 50},
		},
	}
	for name, tc := range accepted {
		var ps ProjectSettings
		if tc.in != nil {
			ps.IssuePlans = tc.in
		}
		rec := doReq(t, s, http.MethodPut, "/api/projects/settings?root="+root, ps, nil)
		if rec.Code != http.StatusOK {
			t.Errorf("%s: put = %d %s, want 200", name, rec.Code, rec.Body.String())
			continue
		}
		got := e.f.ws.ProjectSettingsFor(root).IssuePlans
		if tc.in == nil {
			if got != nil {
				t.Errorf("%s: stored = %+v, want nil", name, got)
			}
			continue
		}
		if got == nil || *got != tc.want {
			t.Errorf("%s: stored = %+v, want %+v", name, got, tc.want)
		}
	}

	refused := map[string]*IssuePlans{
		"bad model":         {Model: "glm-5.4"},
		"thinking no model": {Thinking: "high"},
		"negative drafts":   {MaxDrafts: -1},
		"too many drafts":   {MaxDrafts: 51},
	}
	for name, ip := range refused {
		rec := doReq(t, s, http.MethodPut, "/api/projects/settings?root="+root, ProjectSettings{IssuePlans: ip}, nil)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: put = %d %s, want 400", name, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "issuePlans") {
			t.Errorf("%s: refusal does not name the setting: %s", name, rec.Body.String())
		}
	}
}
