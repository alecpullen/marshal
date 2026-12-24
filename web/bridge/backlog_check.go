package bridge

// The background check's vocabulary (docs/backlog-care/feature-spec.md B6,
// B10). The answer and judgment words are wire values.
const (
	backlogCheckAnswerFixed     = "fixed"
	backlogCheckAnswerOutdated  = "outdated"
	backlogCheckAnswerDuplicate = "duplicate"
	backlogCheckAnswerNotWorth  = "not_worth"
	backlogCheckAnswerStill     = "still"
	backlogCheckAnswerUnsure    = "unsure"

	backlogCheckJudgedAgreed  = "agreed"
	backlogCheckJudgedRefused = "refused"
)
