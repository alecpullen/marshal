// Package picturelook asks one model about one picture: whether it shows a
// clear visual defect, and whether a reported defect holds up on a second look.
package picturelook

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"unicode/utf8"

	"marshal/internal/app/config"
	"marshal/internal/jsonextract"
	"marshal/internal/llm/provider"
	"marshal/internal/llm/routing"
	"marshal/internal/llm/schema"
)

// Request is one question about one picture. Before is empty when there is no
// earlier picture. Report is empty for a first look; for a second look it is
// the fault the first one reported.
type Request struct {
	Model  string `json:"model"`
	After  string `json:"after"`            // path of the picture to judge
	Before string `json:"before,omitempty"` // path of the same screen before
	Report string `json:"report,omitempty"`
}

// Answer is what the model said. Fault is true when a first look found a fault
// or a second look confirmed one.
type Answer struct {
	Fault   bool   `json:"fault"`
	Problem string `json:"problem,omitempty"` // one sentence, at most 300 characters
}

// firstLookPrompt is the text sent for a first look.
const firstLookPrompt = `You check screenshots of a web app for clear visual defects a careful person would send back: text spilling out of its container or cut off, elements overlapping, controls cut off by the screen edge, unreadable contrast, broken images. Do not report design taste, empty space, placeholder text, error states shown on purpose, or a component shown on its own. Full-page pictures may be tall. If nothing is clearly broken, say pass.
Answer with JSON only: {"verdict":"pass"|"fail","problem":"one sentence, naming the element"}`

// secondLookBeforePrompt checks a report against the picture from before a
// change. The %s is the report as a JSON string.
const secondLookBeforePrompt = `A reviewer looked at a screenshot of a web app after a change and reported this: %s
The first picture is the same screen before the change. The second is after it. Decide whether the report is a real, visible defect in the second picture that is not in the first. Text shortened with an ellipsis on purpose, and anything that looks the same in both pictures, is not one.
Answer with JSON only: {"confirmed":true|false,"why":"one sentence"}`

// secondLookSoloPrompt checks a report when there is no picture from before.
const secondLookSoloPrompt = `A reviewer looked at this screenshot of a web app and reported this: %s
Decide whether that is a real, visible defect a careful person would send back. Text shortened with an ellipsis on purpose, and controls that are close to an edge but whole, are not.
Answer with JSON only: {"confirmed":true|false,"why":"one sentence"}`

// maxPictureBytes is the largest picture this package sends on.
const maxPictureBytes = 10 << 20

// maxProblemRunes bounds the reported problem.
const maxProblemRunes = 300

// Look sends one request to the model and reads its answer. It makes one call,
// uses the model's own default thinking, and returns an error for an answer it
// cannot read.
func Look(ctx context.Context, cfg config.Config, auth provider.AuthResolver, dataDir string, r Request) (Answer, error) {
	name, model, ok := routing.ParseModelRef(strings.TrimSpace(r.Model))
	if !ok {
		return Answer{}, fmt.Errorf("picturelook: model %q must be a provider/model reference", r.Model)
	}
	pc, found := cfg.Providers[name]
	if !found {
		return Answer{}, fmt.Errorf("picturelook: provider %q is not configured", name)
	}
	router := routing.NewStaticRouter(cfg.RoutingConfig())
	if _, err := router.ResolveExplicitModel(name+"/"+model, routing.RoleImplementer); err != nil && errors.Is(err, routing.ErrRemoteProviderBlocked) {
		return Answer{}, err
	}
	prov, err := provider.NewFromConfigWithAuth(name, pc, dataDir, cfg.Agent.ThinkingBudgetMargin, "marshal-look-"+rand.Text(), auth)
	if err != nil {
		return Answer{}, fmt.Errorf("picturelook: build provider %q: %w", name, err)
	}

	src := &bytesSource{images: map[string]storedImage{}}
	var images []schema.ImageRef
	second := strings.TrimSpace(r.Report) != ""
	if second && strings.TrimSpace(r.Before) != "" {
		ref, err := src.add(r.Before)
		if err != nil {
			return Answer{}, err
		}
		images = append(images, ref)
	}
	if strings.TrimSpace(r.After) == "" {
		return Answer{}, errors.New("picturelook: no picture to look at")
	}
	after, err := src.add(r.After)
	if err != nil {
		return Answer{}, err
	}
	images = append(images, after)

	var prompt string
	switch {
	case !second:
		prompt = firstLookPrompt
	case strings.TrimSpace(r.Before) != "":
		report, _ := json.Marshal(r.Report)
		prompt = fmt.Sprintf(secondLookBeforePrompt, string(report))
	default:
		report, _ := json.Marshal(r.Report)
		prompt = fmt.Sprintf(secondLookSoloPrompt, string(report))
	}

	text, err := provider.ChatText(ctx, prov, schema.ChatRequest{
		Model: model,
		Messages: []schema.ChatMessage{{
			Role:    schema.RoleUser,
			Content: prompt,
			Images:  images,
		}},
		ImageSource: src,
	})
	if err != nil {
		return Answer{}, fmt.Errorf("picturelook: %w", err)
	}
	return readAnswer(text, r.Report)
}

// readAnswer reads the first JSON object in the model's answer. A first look
// answers verdict and problem; a second look answers confirmed and why.
func readAnswer(text, report string) (Answer, error) {
	raw, err := jsonextract.Extract(text)
	if err != nil {
		return Answer{}, fmt.Errorf("picturelook: unreadable answer: %w", err)
	}
	if strings.TrimSpace(report) == "" {
		var v struct {
			Verdict string `json:"verdict"`
			Problem string `json:"problem"`
		}
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return Answer{}, fmt.Errorf("picturelook: unreadable answer: %w", err)
		}
		switch strings.ToLower(strings.TrimSpace(v.Verdict)) {
		case "pass":
			return Answer{}, nil
		case "fail":
			problem := clampProblem(v.Problem)
			if problem == "" {
				return Answer{}, errors.New("picturelook: unreadable answer: a fault names no problem")
			}
			return Answer{Fault: true, Problem: problem}, nil
		default:
			return Answer{}, fmt.Errorf("picturelook: unreadable answer: verdict %q", v.Verdict)
		}
	}
	var v struct {
		Confirmed *bool  `json:"confirmed"`
		Why       string `json:"why"`
	}
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return Answer{}, fmt.Errorf("picturelook: unreadable answer: %w", err)
	}
	if v.Confirmed == nil {
		return Answer{}, errors.New("picturelook: unreadable answer: no confirmed field")
	}
	if !*v.Confirmed {
		return Answer{}, nil
	}
	return Answer{Fault: true, Problem: clampProblem(report)}, nil
}

// clampProblem trims and clamps a problem sentence to its bound.
func clampProblem(s string) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= maxProblemRunes {
		return s
	}
	runes := []rune(s)
	return strings.TrimSpace(string(runes[:maxProblemRunes]))
}

type storedImage struct {
	data []byte
	mime string
}

// bytesSource is the image source of one look: the bytes already read from
// the picture files, keyed by their content hash.
type bytesSource struct {
	images map[string]storedImage
}

func (s *bytesSource) Image(_ context.Context, hash string) ([]byte, string, error) {
	img, ok := s.images[hash]
	if !ok {
		return nil, "", fmt.Errorf("picturelook: unknown picture %q", hash)
	}
	return img.data, img.mime, nil
}

// add reads one picture as it is and registers it for the request.
func (s *bytesSource) add(path string) (schema.ImageRef, error) {
	f, err := os.Open(path)
	if err != nil {
		return schema.ImageRef{}, fmt.Errorf("picturelook: open %s: %w", path, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return schema.ImageRef{}, fmt.Errorf("picturelook: stat %s: %w", path, err)
	}
	if info.Size() > maxPictureBytes {
		return schema.ImageRef{}, fmt.Errorf("picturelook: %s is larger than %d bytes", path, maxPictureBytes)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxPictureBytes+1))
	if err != nil {
		return schema.ImageRef{}, fmt.Errorf("picturelook: read %s: %w", path, err)
	}
	if len(data) > maxPictureBytes {
		return schema.ImageRef{}, fmt.Errorf("picturelook: %s is larger than %d bytes", path, maxPictureBytes)
	}
	mime := detectMime(data, path)
	if mime == "" {
		return schema.ImageRef{}, fmt.Errorf("picturelook: %s is not a PNG, JPEG or WebP picture", path)
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	s.images[hash] = storedImage{data: data, mime: mime}
	return schema.ImageRef{Hash: hash, MIME: mime, Bytes: len(data)}, nil
}

// detectMime names the picture's type from its bytes, falling back to its
// extension.
func detectMime(data []byte, path string) string {
	switch m := http.DetectContentType(data); {
	case m == "image/png", m == "image/jpeg", m == "image/webp":
		return m
	}
	lower := strings.ToLower(path)
	switch {
	case strings.HasSuffix(lower, ".png"):
		return "image/png"
	case strings.HasSuffix(lower, ".jpg"), strings.HasSuffix(lower, ".jpeg"):
		return "image/jpeg"
	case strings.HasSuffix(lower, ".webp"):
		return "image/webp"
	}
	return ""
}
