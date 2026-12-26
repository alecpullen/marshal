package picturelook

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"marshal/internal/app/config"
	"marshal/internal/llm/provider"
	"marshal/internal/llm/routing"
)

// FirstRequest asks a decision model for a first look at one picture.
type FirstRequest struct {
	Models []string `json:"models"` // provider/model, in the order to try them
	After  string   `json:"after"`  // path of the picture
}

// FirstAnswer is the probability of yes for each of the four questions, and
// the model that answered.
type FirstAnswer struct {
	Model  string             `json:"model"`
	Scores map[string]float64 `json:"scores"` // fault, cutoff, overlap, contrast
}

// firstState is the text the decision model judges the picture against.
const firstState = "A screenshot of one screen of an app."

// firstQuestions are the four yes/no questions the first look asks. They are
// the ones that were tried (spec Q4).
var firstQuestions = map[string]provider.DecideQuestion{
	"fault": {
		Ask:   "Does this screenshot of a web app have a clear visual defect a careful person would send back?",
		True:  "Text spills out of its container or is cut off by an edge, elements overlap, a control is cut off by the screen edge, text is unreadable against its background, or an image is broken.",
		False: "Nothing is clearly broken. Text shortened with an ellipsis on purpose, empty space, placeholder text, error states and a component shown on its own are fine.",
	},
	"cutoff": {
		Ask:   "Is any text or control cut off by an edge or spilling out of its box?",
		True:  "Letters or part of a control are missing at an edge, or text runs outside its box.",
		False: "Everything is whole. An ellipsis is fine.",
	},
	"overlap":  {Ask: "Do two elements overlap so that one covers or collides with the other's text?"},
	"contrast": {Ask: "Is any text almost the same colour as its background, so it is hard to read?"},
}

// First asks the models in order and answers with the first that does. The
// error of the last one is returned when none does.
func First(ctx context.Context, cfg config.Config, r FirstRequest) (FirstAnswer, error) {
	if strings.TrimSpace(r.After) == "" {
		return FirstAnswer{}, errors.New("picturelook: no picture to look at")
	}
	data, err := os.Open(r.After)
	if err != nil {
		return FirstAnswer{}, fmt.Errorf("picturelook: open %s: %w", r.After, err)
	}
	defer data.Close()
	info, err := data.Stat()
	if err != nil {
		return FirstAnswer{}, fmt.Errorf("picturelook: stat %s: %w", r.After, err)
	}
	if info.Size() > maxPictureBytes {
		return FirstAnswer{}, fmt.Errorf("picturelook: %s is larger than %d bytes", r.After, maxPictureBytes)
	}
	img, err := io.ReadAll(io.LimitReader(data, maxPictureBytes+1))
	if err != nil {
		return FirstAnswer{}, fmt.Errorf("picturelook: read %s: %w", r.After, err)
	}
	if len(img) > maxPictureBytes {
		return FirstAnswer{}, fmt.Errorf("picturelook: %s is larger than %d bytes", r.After, maxPictureBytes)
	}
	if detectMime(img) == "" {
		return FirstAnswer{}, fmt.Errorf("picturelook: %s is not a PNG, JPEG or WebP picture", r.After)
	}

	var lastErr error
	for _, ref := range r.Models {
		if ctx.Err() != nil {
			return FirstAnswer{}, ctx.Err()
		}
		ref = strings.TrimSpace(ref)
		name, model, ok := routing.ParseModelRef(ref)
		if !ok {
			lastErr = fmt.Errorf("picturelook: model %q must be a provider/model reference", ref)
			continue
		}
		pc, found := cfg.Providers[name]
		if !found {
			lastErr = fmt.Errorf("picturelook: provider %q is not configured", name)
			continue
		}
		router := routing.NewStaticRouter(cfg.RoutingConfig())
		if _, err := router.ResolveExplicitModel(name+"/"+model, routing.RoleImplementer); err != nil && errors.Is(err, routing.ErrRemoteProviderBlocked) {
			return FirstAnswer{}, err
		}
		scores, err := provider.Decide(ctx, name, pc, provider.DecideRequest{
			Model:     model,
			State:     firstState,
			Images:    [][]byte{img},
			Questions: firstQuestions,
		})
		if err != nil {
			if ctx.Err() != nil {
				return FirstAnswer{}, ctx.Err()
			}
			lastErr = err
			continue
		}
		return FirstAnswer{Model: ref, Scores: scores}, nil
	}
	if lastErr == nil {
		lastErr = errors.New("picturelook: no model to ask")
	}
	return FirstAnswer{}, lastErr
}
