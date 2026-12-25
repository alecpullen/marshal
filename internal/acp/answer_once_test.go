package acp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"marshal/internal/acp/service"
	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
)

// answerSession builds one settings session whose provider answers one text
// chunk from srv.
func answerSession(t *testing.T, id string) *settingsSession {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		chunk, _ := json.Marshal(map[string]any{
			"choices": []any{map[string]any{
				"index": 0,
				"delta": map[string]any{"content": "short answer"},
			}},
		})
		_, _ = w.Write([]byte("data: " + string(chunk) + "\n\ndata: [DONE]\n\n"))
	}))
	t.Cleanup(srv.Close)
	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{
		"local": {Type: "openai_compatible", BaseURL: srv.URL + "/v1", APIKey: "sk-test"},
	}
	s := &settingsSession{
		id:   id,
		home: t.TempDir(),
		work: t.TempDir(),
		auth: newSettingsAuth(),
	}
	s.user = config.UserConfigPath(s.home)
	s.state = session.New(cfg, s.work, time.Unix(100, 0), session.Persistence{SessionID: id})
	s.host, s.sess = service.New(service.Deps{
		State:          s.state,
		Auth:           s.auth,
		HomeDir:        s.home,
		UserConfigPath: s.user,
	})
	return s
}

func TestAnswerOnceMethodValidatesItsParams(t *testing.T) {
	s := answerSession(t, "s1")
	a := startSettingsAgent(t, true, []*settingsSession{s}, otherHandlers())

	bad := []acpwire.AnswerOnceParams{
		{SessionID: "s1", Provider: "local", Model: "m", Prompt: "p", MaxTokens: 0},
		{SessionID: "s1", Provider: "local", Model: "m", Prompt: "p", MaxTokens: 8193},
		{SessionID: "s1", Provider: "", Model: "m", Prompt: "p", MaxTokens: 10},
		{SessionID: "s1", Provider: "local", Model: "", Prompt: "p", MaxTokens: 10},
		{SessionID: "s1", Provider: "local", Model: "m", Prompt: "  ", MaxTokens: 10},
	}
	for i, p := range bad {
		if err := a.call(acpwire.MethodAnswerOnce, p, nil); err == nil {
			t.Fatalf("bad params %d accepted", i)
		}
	}

	var res acpwire.AnswerOnceResult
	a.mustCall(acpwire.MethodAnswerOnce, acpwire.AnswerOnceParams{
		SessionID: "s1", Provider: "local", Model: "m", System: "sys", Prompt: "p", MaxTokens: 32,
	}, &res)
	if res.Text != "short answer" {
		t.Fatalf("text = %q, want the model's words", res.Text)
	}
}
