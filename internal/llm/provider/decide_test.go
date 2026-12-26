package provider

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"marshal/internal/app/config"
)

func decidePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{1, 2, 3, 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDecideAsksAndReads(t *testing.T) {
	var got map[string]any
	var auth string
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		path = r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		_, _ = w.Write([]byte(`{"answers":{"fault":{"type":"noul","noul":0.87},"cutoff":{"type":"noul","noul":0.1}}}`))
	}))
	defer srv.Close()

	img := decidePNG(t, 4, 4)
	scores, err := Decide(context.Background(), "ollama", config.ProviderConfig{
		Type:    "ollama",
		BaseURL: srv.URL,
		APIKey:  "secret-key",
	}, DecideRequest{
		Model:  "clef-2",
		State:  "A screenshot.",
		Images: [][]byte{img},
		Questions: map[string]DecideQuestion{
			"fault":  {Ask: "Is it broken?", True: "yes it is", False: "no it is not"},
			"cutoff": {Ask: "Is it cut off?"},
		},
	})
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if scores["fault"] != 0.87 || scores["cutoff"] != 0.1 {
		t.Fatalf("scores = %v", scores)
	}
	if auth != "Bearer secret-key" {
		t.Fatalf("Authorization = %q", auth)
	}
	if path != "/v1/systemone" {
		t.Fatalf("path = %q", path)
	}
	if got["model"] != "clef-2" || got["state"] != "A screenshot." {
		t.Fatalf("body = %v", got)
	}
	images, _ := got["images"].([]any)
	if len(images) != 1 || images[0] != base64.StdEncoding.EncodeToString(img) {
		t.Fatalf("images = %v", got["images"])
	}
	questions, _ := got["questions"].(map[string]any)
	fault, _ := questions["fault"].(map[string]any)
	if fault["type"] != "noul" || fault["instructions"] != "Is it broken?" {
		t.Fatalf("fault question = %v", fault)
	}
	criteria, _ := fault["criteria"].(map[string]any)
	if criteria["true"] != "yes it is" || criteria["false"] != "no it is not" {
		t.Fatalf("criteria = %v", criteria)
	}
	cutoff, _ := questions["cutoff"].(map[string]any)
	if _, ok := cutoff["criteria"]; ok {
		t.Fatalf("criteria present for an empty question: %v", cutoff)
	}
}

func TestDecideEndpoint(t *testing.T) {
	cases := []struct {
		name string
		pc   config.ProviderConfig
		want string
		bad  bool
	}{
		{"local ollama", config.ProviderConfig{Type: "ollama", BaseURL: "http://localhost:11434"}, "http://localhost:11434/v1/systemone", false},
		{"ollama cloud", config.ProviderConfig{Type: "ollama", BaseURL: "https://ollama.com/"}, "https://ollama.com/v1/systemone", false},
		{"opencode go zen path", config.ProviderConfig{Type: "openai_compatible", BaseURL: "https://opencode.ai/zen/go/v1"}, "https://opencode.ai/inference/go/systemone/v1/systemone", false},
		{"opencode go inference path", config.ProviderConfig{Type: "openai_compatible", BaseURL: "https://opencode.ai/inference/go/v1"}, "https://opencode.ai/inference/go/systemone/v1/systemone", false},
		{"plain opencode zen", config.ProviderConfig{Type: "openai_compatible", BaseURL: "https://opencode.ai/zen/v1"}, "", true},
		{"anthropic", config.ProviderConfig{Type: "anthropic", BaseURL: "https://api.anthropic.com"}, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := decideEndpoint(tc.pc)
			if tc.bad {
				if !errors.Is(err, ErrDecideUnsupported) {
					t.Fatalf("err = %v, want ErrDecideUnsupported", err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("endpoint = %q, %v, want %q", got, err, tc.want)
			}
		})
	}
}

func TestDecideLimits(t *testing.T) {
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
	}))
	defer srv.Close()
	pc := config.ProviderConfig{Type: "ollama", BaseURL: srv.URL}
	small := decidePNG(t, 2, 2)

	tooManyQuestions := map[string]DecideQuestion{}
	for i := 0; i < decideMaxQuestions+1; i++ {
		tooManyQuestions[string(rune('a'+i%26))+string(rune('A'+i/26))] = DecideQuestion{Ask: "?"}
	}
	cases := []struct {
		name string
		r    DecideRequest
	}{
		{"questions", DecideRequest{Model: "m", Questions: tooManyQuestions}},
		{"images", DecideRequest{Model: "m", Images: [][]byte{small, small, small, small, small}}},
		{"one image bytes", DecideRequest{Model: "m", Images: [][]byte{make([]byte, decideMaxImageBytes+1)}}},
		{"pixels", DecideRequest{Model: "m", Images: [][]byte{decidePNG(t, 5000, 4000)}}},
		{"unreadable", DecideRequest{Model: "m", Images: [][]byte{[]byte("not a picture")}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Decide(context.Background(), "ollama", pc, tc.r); !errors.Is(err, ErrDecideTooLarge) {
				t.Fatalf("err = %v, want ErrDecideTooLarge", err)
			}
		})
	}
	if requests != 0 {
		t.Fatalf("made %d requests, want none", requests)
	}
}

func TestDecideRefusesAMissingAnswer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"answers":{"fault":{"type":"noul","noul":0.5}}}`))
	}))
	defer srv.Close()
	_, err := Decide(context.Background(), "ollama", config.ProviderConfig{Type: "ollama", BaseURL: srv.URL}, DecideRequest{
		Model: "m",
		Questions: map[string]DecideQuestion{
			"fault":  {Ask: "?"},
			"cutoff": {Ask: "?"},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "cutoff") {
		t.Fatalf("err = %v, want a missing answer error", err)
	}
}

func TestDecideRefusesAValueOutOfRange(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"answers":{"fault":{"type":"noul","noul":1.5}}}`))
	}))
	defer srv.Close()
	_, err := Decide(context.Background(), "ollama", config.ProviderConfig{Type: "ollama", BaseURL: srv.URL}, DecideRequest{
		Model:     "m",
		Questions: map[string]DecideQuestion{"fault": {Ask: "?"}},
	})
	if err == nil {
		t.Fatal("want an error for a value above 1")
	}
}

func TestDecideErrorHasNoKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "3")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte("limit hit for key top-secret-key"))
	}))
	defer srv.Close()
	_, err := Decide(context.Background(), "ollama", config.ProviderConfig{
		Type:    "ollama",
		BaseURL: srv.URL,
		APIKey:  "top-secret-key",
	}, DecideRequest{Model: "m", Questions: map[string]DecideQuestion{"fault": {Ask: "?"}}})
	if err == nil {
		t.Fatal("want an error")
	}
	if strings.Contains(err.Error(), "top-secret-key") {
		t.Fatalf("error carries the key: %v", err)
	}
	var pe *ProviderError
	if !errors.As(err, &pe) {
		t.Fatalf("err = %T, want *ProviderError", err)
	}
	if pe.StatusCode != http.StatusTooManyRequests || pe.RetryAfter != 3e9 {
		t.Fatalf("ProviderError = %+v", pe)
	}
}
