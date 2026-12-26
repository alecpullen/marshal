package quickdecide

import (
	"context"
	"encoding/json"
	"unicode/utf8"

	"marshal/internal/app/config"
	"marshal/internal/llm/provider"
)

// maxNitBodyBytes bounds the finding text sent to the decision model.
const maxNitBodyBytes = 6000

// NitRequest asks whether one finding must be fixed before its change merges.
type NitRequest struct {
	Models []string `json:"models"`
	Title  string   `json:"title"`
	Body   string   `json:"body"` // cut to 6,000 bytes at a character
}

// NitAnswer is the probability that it must.
type NitAnswer struct {
	Model   string  `json:"model"`
	Serious float64 `json:"serious"`
}

// nitQuestion is the one question Nit asks. Its wording is fixed so the
// answers compare across reviews.
var nitQuestion = map[string]provider.DecideQuestion{
	"sendback": {
		Ask:   "Must this code review finding be fixed before the change merges?",
		True:  "It describes wrong behaviour, lost data, a broken contract, a missing required part, or a test that does not test what it claims.",
		False: "It is a small matter of style, naming, wording, a comment, or an optional improvement.",
	},
}

// Nit asks the quick decisions models whether one finding must be fixed before
// its change merges, and answers with the first that replies.
func Nit(ctx context.Context, cfg config.Config, r NitRequest) (NitAnswer, error) {
	state, err := json.Marshal(struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}{Title: r.Title, Body: cutNitBody(r.Body)})
	if err != nil {
		return NitAnswer{}, err
	}
	model, answers, err := Ask(ctx, cfg, r.Models, provider.DecideRequest{
		State:     string(state),
		Questions: nitQuestion,
	})
	if err != nil {
		return NitAnswer{}, err
	}
	return NitAnswer{Model: model, Serious: answers["sendback"]}, nil
}

// cutNitBody keeps at most maxNitBodyBytes of the body without cutting a
// character in two.
func cutNitBody(body string) string {
	if len(body) <= maxNitBodyBytes {
		return body
	}
	cut := body[:maxNitBodyBytes]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut
}
