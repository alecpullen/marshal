package picturelook

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"marshal/internal/app/config"
	"marshal/internal/llm/provider"
	"marshal/internal/llm/routing"
)

// lookServer is an OpenAI-compatible endpoint that answers one text and records
// the request bodies it was sent.
type lookServer struct {
	*httptest.Server
	answer string
	bodies []string
}

func newLookServer(t *testing.T, answer string) *lookServer {
	t.Helper()
	s := &lookServer{answer: answer}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		s.bodies = append(s.bodies, string(raw))
		w.Header().Set("Content-Type", "application/json")
		body, _ := json.Marshal(map[string]any{
			"choices": []map[string]any{{
				"message": map[string]any{"role": "assistant", "content": s.answer},
			}},
		})
		_, _ = w.Write(body)
	}))
	t.Cleanup(s.Close)
	return s
}

func lookConfig(baseURL string) config.Config {
	cfg := config.Default()
	if cfg.Providers == nil {
		cfg.Providers = map[string]config.ProviderConfig{}
	}
	cfg.Providers["test"] = config.ProviderConfig{BaseURL: baseURL, APIKey: "x"}
	cfg.Privacy.RemoteProvidersAllowed = true
	return cfg
}

const pngSignature = "\x89PNG\r\n\x1a\n"

// pictureB64 is the base64 of the bytes writePicture writes for content.
func pictureB64(content string) string {
	return base64.StdEncoding.EncodeToString([]byte(pngSignature + content))
}

func writePicture(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	// Every picture carries the PNG signature so the bytes alone name it; a
	// file is never trusted by its extension.
	if !strings.HasPrefix(content, pngSignature) {
		content = pngSignature + content
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLookFirst(t *testing.T) {
	dir := t.TempDir()
	after := writePicture(t, dir, "after.png", "\x89PNG-after")

	s := newLookServer(t, `{"verdict":"pass"}`)
	ans, err := Look(context.Background(), lookConfig(s.URL), provider.DefaultAuthResolver(), t.TempDir(), Request{
		Model: "test/vision", After: after,
	})
	if err != nil {
		t.Fatalf("pass look: %v", err)
	}
	if ans.Fault || ans.Problem != "" {
		t.Fatalf("pass answer = %+v, want no fault", ans)
	}

	s.answer = `{"verdict":"fail","problem":"the Save button is cut off at the right edge"}`
	ans, err = Look(context.Background(), lookConfig(s.URL), provider.DefaultAuthResolver(), t.TempDir(), Request{
		Model: "test/vision", After: after,
	})
	if err != nil {
		t.Fatalf("fail look: %v", err)
	}
	if !ans.Fault || ans.Problem != "the Save button is cut off at the right edge" {
		t.Fatalf("fail answer = %+v", ans)
	}
	if len(s.bodies) != 2 {
		t.Fatalf("requests = %d, want 2", len(s.bodies))
	}
	if !strings.Contains(s.bodies[0], "verdict") || strings.Contains(s.bodies[0], "confirmed") {
		t.Fatalf("first look did not send the first prompt: %s", s.bodies[0])
	}
	if strings.Contains(s.bodies[0], pictureB64("\x89PNG-after")) == false {
		t.Fatalf("first look did not send the picture: %s", s.bodies[0])
	}
}

func TestLookSecond(t *testing.T) {
	dir := t.TempDir()
	before := writePicture(t, dir, "before.png", "\x89PNG-before")
	after := writePicture(t, dir, "after.png", "\x89PNG-after")
	beforeB64 := pictureB64("\x89PNG-before")
	afterB64 := pictureB64("\x89PNG-after")

	s := newLookServer(t, `{"confirmed":true,"why":"the button is cut off"}`)
	ans, err := Look(context.Background(), lookConfig(s.URL), provider.DefaultAuthResolver(), t.TempDir(), Request{
		Model: "test/vision", After: after, Before: before, Report: "the Save button is cut off",
	})
	if err != nil {
		t.Fatalf("second look with before: %v", err)
	}
	if !ans.Fault || ans.Problem != "the Save button is cut off" {
		t.Fatalf("answer = %+v, want the report confirmed", ans)
	}
	body := s.bodies[0]
	if strings.Index(body, beforeB64) < 0 || strings.Index(body, afterB64) < 0 || strings.Index(body, beforeB64) > strings.Index(body, afterB64) {
		t.Fatalf("pictures not sent before then after: %s", body)
	}
	if !strings.Contains(body, "The first picture is the same screen before the change") {
		t.Fatalf("prompt is not the second look with a before: %s", body)
	}

	s.answer = `{"confirmed":true,"why":"still broken"}`
	ans, err = Look(context.Background(), lookConfig(s.URL), provider.DefaultAuthResolver(), t.TempDir(), Request{
		Model: "test/vision", After: after, Report: "the Save button is cut off",
	})
	if err != nil {
		t.Fatalf("second look without before: %v", err)
	}
	if !ans.Fault || ans.Problem != "the Save button is cut off" {
		t.Fatalf("answer = %+v", ans)
	}
	body = s.bodies[1]
	if strings.Contains(body, beforeB64) || !strings.Contains(body, afterB64) {
		t.Fatalf("solo second look sent the wrong pictures: %s", body)
	}
	if !strings.Contains(body, "Decide whether that is a real, visible defect") {
		t.Fatalf("prompt is not the solo second look: %s", body)
	}

	s.answer = `{"confirmed":false,"why":"it looks the same before"}`
	ans, err = Look(context.Background(), lookConfig(s.URL), provider.DefaultAuthResolver(), t.TempDir(), Request{
		Model: "test/vision", After: after, Before: before, Report: "the Save button is cut off",
	})
	if err != nil {
		t.Fatalf("dropped second look: %v", err)
	}
	if ans.Fault {
		t.Fatalf("unconfirmed answer = %+v, want no fault", ans)
	}
}

func TestLookReadsAnswerInsideProse(t *testing.T) {
	dir := t.TempDir()
	after := writePicture(t, dir, "after.png", "\x89PNG-after")
	s := newLookServer(t, "Here is what I see:\n```json\n{\"verdict\":\"fail\",\"problem\":\"overlapping text\"}\n```\n")
	ans, err := Look(context.Background(), lookConfig(s.URL), provider.DefaultAuthResolver(), t.TempDir(), Request{
		Model: "test/vision", After: after,
	})
	if err != nil {
		t.Fatalf("prose answer: %v", err)
	}
	if !ans.Fault || ans.Problem != "overlapping text" {
		t.Fatalf("answer = %+v", ans)
	}
}

func TestLookRefusesUnreadableAnswer(t *testing.T) {
	dir := t.TempDir()
	after := writePicture(t, dir, "after.png", "\x89PNG-after")
	for _, answer := range []string{
		"no JSON here",
		`{"verdict":"maybe"}`,
		`{"verdict":"fail"}`,
		`{"why":"no confirmed field"}`,
	} {
		s := newLookServer(t, answer)
		report := ""
		if strings.Contains(answer, "confirmed") {
			report = "something was wrong"
		}
		if _, err := Look(context.Background(), lookConfig(s.URL), provider.DefaultAuthResolver(), t.TempDir(), Request{
			Model: "test/vision", After: after, Report: report,
		}); err == nil {
			t.Errorf("answer %q: no error, want refusal", answer)
		}
	}
}

func TestLookRefusesRemoteWhenBlocked(t *testing.T) {
	dir := t.TempDir()
	after := writePicture(t, dir, "after.png", "\x89PNG-after")
	cfg := lookConfig("https://api.example.com/v1")
	cfg.Privacy.RemoteProvidersAllowed = false
	_, err := Look(context.Background(), cfg, provider.DefaultAuthResolver(), t.TempDir(), Request{
		Model: "test/vision", After: after,
	})
	if !errors.Is(err, routing.ErrRemoteProviderBlocked) {
		t.Fatalf("err = %v, want ErrRemoteProviderBlocked", err)
	}
}

func TestLookUnknownProvider(t *testing.T) {
	dir := t.TempDir()
	after := writePicture(t, dir, "after.png", "\x89PNG-after")
	_, err := Look(context.Background(), lookConfig("http://127.0.0.1:1"), provider.DefaultAuthResolver(), t.TempDir(), Request{
		Model: "nope/vision", After: after,
	})
	if err == nil {
		t.Fatal("unknown provider: no error")
	}
}

func TestLookRefusesBigPicture(t *testing.T) {
	dir := t.TempDir()
	big := writePicture(t, dir, "big.png", strings.Repeat("x", maxPictureBytes+1))
	s := newLookServer(t, `{"verdict":"pass"}`)
	_, err := Look(context.Background(), lookConfig(s.URL), provider.DefaultAuthResolver(), t.TempDir(), Request{
		Model: "test/vision", After: big,
	})
	if err == nil {
		t.Fatal("big picture: no error")
	}
	if len(s.bodies) != 0 {
		t.Fatalf("sent %d requests, want 0", len(s.bodies))
	}
}

func TestLookRefusesNonPicture(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "page.png")
	if err := os.WriteFile(path, []byte("<html>not a picture</html>"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newLookServer(t, `{"verdict":"pass"}`)
	_, err := Look(context.Background(), lookConfig(s.URL), provider.DefaultAuthResolver(), t.TempDir(), Request{
		Model: "test/vision", After: path,
	})
	if err == nil {
		t.Fatal("non-picture: no error")
	}
	if len(s.bodies) != 0 {
		t.Fatalf("sent %d requests, want 0", len(s.bodies))
	}
}

func TestLookClampsProblem(t *testing.T) {
	dir := t.TempDir()
	after := writePicture(t, dir, "after.png", "\x89PNG-after")
	long := strings.Repeat("a", 400)
	s := newLookServer(t, fmt.Sprintf(`{"verdict":"fail","problem":%q}`, long))
	ans, err := Look(context.Background(), lookConfig(s.URL), provider.DefaultAuthResolver(), t.TempDir(), Request{
		Model: "test/vision", After: after,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len([]rune(ans.Problem)) != maxProblemRunes {
		t.Fatalf("problem length = %d, want %d", len([]rune(ans.Problem)), maxProblemRunes)
	}
}
