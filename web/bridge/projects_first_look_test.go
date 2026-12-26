package bridge

import (
	"net/http"
	"testing"
)

func TestPictureReviewFirstLookSetting(t *testing.T) {
	e, s, root := projectEnv(t)
	base := PictureReview{
		Enabled:    true,
		ProjectURL: "https://app.argos-ci.com/team/site",
		TokenRef:   "vault:argos/team-site",
		Model:      "ollama-cloud/glm-5.4",
	}
	// Record only and On are accepted even when the host names no model.
	for _, mode := range []string{"", "record", "decide"} {
		pr := base
		pr.FirstLook = mode
		if code := putSettings(t, s, root, ProjectSettings{PictureReview: &pr}); code != http.StatusOK {
			t.Fatalf("firstLook %q put = %d, want 200", mode, code)
		}
		if got := e.f.ws.ProjectSettingsFor(root).PictureReview; got == nil || got.FirstLook != mode {
			t.Fatalf("stored firstLook = %+v, want %q", got, mode)
		}
	}
	// Anything else is refused.
	for _, bad := range []string{"on", "Record", "off"} {
		pr := base
		pr.FirstLook = bad
		rec := doReq(t, s, http.MethodPut, "/api/projects/settings?root="+root, ProjectSettings{PictureReview: &pr}, nil)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("firstLook %q put = %d, want 400", bad, rec.Code)
		}
	}
}
