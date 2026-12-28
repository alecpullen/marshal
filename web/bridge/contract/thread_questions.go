package contract

import "time"

// ThreadQuestions is a set of questions a thread's agent left for the person.
// It holds no turn open.
type ThreadQuestions struct {
	ID        string           `json:"id"`
	Intro     string           `json:"intro,omitempty"` // one or two sentences on why
	Questions []ThreadQuestion `json:"questions"`
	AskedAt   time.Time        `json:"askedAt"`
}

// ThreadQuestion is one question of a set.
type ThreadQuestion struct {
	// ID is the id the draft's decision gets.
	ID       string `json:"id"`
	Question string `json:"question"`
	// Why says what depends on the answer.
	Why     string                 `json:"why,omitempty"`
	Choices []ThreadQuestionChoice `json:"choices"`
	// Recommended is the index of the choice the agent would take.
	Recommended int `json:"recommended"`
	// Look says the question is about how something looks, so the person may
	// answer with a picture.
	Look bool `json:"look,omitempty"`
}

// ThreadQuestionChoice is one answer, with what it leads to.
type ThreadQuestionChoice struct {
	Label  string `json:"label"`
	Effect string `json:"effect,omitempty"`
}

// ThreadQuestionAnswer answers one question. At most one of Choice, Text and
// Decide is set. Pictures may stand alone, or beside Choice or Text.
type ThreadQuestionAnswer struct {
	ID     string `json:"id"`
	Choice *int   `json:"choice,omitempty"`
	Text   string `json:"text,omitempty"`
	// Decide leaves it to Marshal, which takes the recommended choice.
	Decide bool `json:"decide,omitempty"`
	// Pictures show what the person means. The plan's drafts carry them.
	Pictures []FactoryPictureUpload `json:"pictures,omitempty"`
}

// ThreadAnswersRequest is POST /api/threads/{id}/questions/{set}/answers. It
// answers every question of the set.
type ThreadAnswersRequest struct {
	Answers []ThreadQuestionAnswer `json:"answers"`
}
