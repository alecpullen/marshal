# Issue drafts 4: questions that wait

**Goal:** a thread's agent can leave a short set of questions, end its turn, and go on days later with the person's answers.
**Spec:** `docs/issue-drafts/feature-spec.md`, I8 to I12
**Factory key:** `issue-drafts-4`
**Needs:** `issue-drafts-3`, which adds `FactoryBrief` and its decisions
**Base commit:** `692f2df9c2308d0aa235272e41f26a7789678abe`, with `issue-drafts-3` on top
**Non-goals:** any screen; changing `question.ask`, which a thread with a person in the talk still uses; reminders for unanswered questions.

**Assumptions, verified at the base:**

- `question.ask` holds its turn open. The request lives with the agent's session, so it cannot wait for days.
- A thread's tools are the names in `threadTools`, served by `threadToolCall` on `/mcp`, and defined by `threadMCPToolDefinitions`. The agent side takes every tool of that server, so a new one needs no change in `internal/`.
- `PutPending` keeps one waiting message for a thread. It refuses a second with `errThreadBusy`, takes the same request ID with the same content again, and answers `errThreadConflict` for other content. A message that was already sent is answered from its receipt under the same request ID.
- `threadPass` runs on every supervising pass and visits each open thread.
- `threadState` works out a thread's state from records. `asking` is what puts a thread under *Needs you*, and `Thread.Pending` is set only for a session's own request.
- `ThreadUpdatePrefix` makes the Studio draw a turn as a work item's question, so this message does not use it.

Commit each task with the subject `issue-drafts-4: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```go
// web/bridge/contract/thread_questions.go (new)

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

// Thread (thread.go) gains, after Pending:
	// Questions is the set the person has not answered, absent when there is none.
	Questions *ThreadQuestions `json:"questions,omitempty"`

// web/bridge/thread_questions.go (new)

const (
	threadToolAsk            = "thread_ask"
	threadQuestionsName      = "questions.json"
	threadAnswerIDPrefix     = "thr-ans-"
	threadQuestionsMax       = 5
	threadQuestionChoicesMax = 5
	threadQuestionTextLimit  = 1000 // bytes of one text
)

// threadQuestionsRecord is what questions.json holds.
type threadQuestionsRecord struct {
	Version int                       `json:"version"`
	Open    *contract.ThreadQuestions `json:"open,omitempty"`
	// Outbox is the composed message of an answered set, until it is waiting for
	// the agent.
	Outbox *contract.PromptRequest `json:"outbox,omitempty"`
	// Answered is the last answered set's request, for a repeat.
	AnsweredID     string `json:"answeredId,omitempty"`
	AnsweredDigest string `json:"answeredDigest,omitempty"`
	// Decisions are every answer given in this thread, by question ID.
	Decisions map[string]threadAnswered `json:"decisions,omitempty"`
}

// threadAnswered is one answer as a draft's decision needs it.
type threadAnswered struct {
	Question string    `json:"question"`
	Answer   string    `json:"answer"`
	Options  []string  `json:"options,omitempty"`
	Assumed  bool      `json:"assumed,omitempty"` // the person left it to Marshal
	// Pictures are the answer's pictures, as the picture store holds them.
	Pictures []FactoryPicture `json:"pictures,omitempty"`
	At       time.Time `json:"at"`
}

// Questions reads a thread's record, an empty one when there is none.
func (s *threadStore) Questions(threadID string) (threadQuestionsRecord, error)

// UpdateQuestions applies change and writes the record in one step. change
// returning an error writes nothing.
func (s *threadStore) UpdateQuestions(threadID string, change func(*threadQuestionsRecord) error) error

// threadAsk stores a new set in place of an open one. An empty list withdraws
// the open set.
func (s *Server) threadAsk(rec threadRecord, intro string, questions []contract.ThreadQuestion) (*contract.ThreadQuestions, error)

// threadAnswerSet records the person's answers. The caller holds the thread's lock.
func (s *Server) threadAnswerSet(rec threadRecord, set string, req contract.ThreadAnswersRequest) error

// threadAnswerText is the message the agent gets.
func threadAnswerText(set contract.ThreadQuestions, req contract.ThreadAnswersRequest) string

// threadSendAnswers moves an answered set's message to the waiting message. It
// leaves it in the outbox while another message waits.
func (s *Server) threadSendAnswers(threadID string) error

// threadBriefWithAnswers answers brief with the thread's own answers among its
// decisions, which replace the agent's words for the same id.
func threadBriefWithAnswers(brief *FactoryBrief, decisions map[string]threadAnswered) *FactoryBrief

// web/bridge/contract/factory.go: FactoryCreate gains
	// BriefAnswered are the ids of Brief's decisions a person answered. The
	// daemon sets it from a thread's answers. It is never read from a request.
	BriefAnswered []string `json:"-"`

// web/bridge/thread_questions.go

// threadAnswersRoute is POST /api/threads/{id}/questions/{set}/answers.
func (s *Server) threadAnswersRoute(w http.ResponseWriter, r *http.Request)
```

In Dart, `BridgeClient` gains `Future<Thread> answerThreadQuestions(String id, String set, ThreadAnswersRequest request)`.

## Task 1: The contract and the client

**Goal:** the wire types and the client method exist.
**Files:** `web/bridge/contract/thread_questions.go`, `web/bridge/contract/thread.go`, `app/lib/src/client/contract.g.dart`, `app/lib/src/client/bridge_client.dart`, `app/test/client/client_calls.dart`, `web/bridge/testdata/studio_requests.json`.

**Steps:** add the types; regenerate with `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`; add the client method; add its entry in `client_calls.dart` with one choice, one text and one *decide*; write the requests file with the command `requests_test.dart` prints. The route itself comes in Task 3.

**Verify:** `go test ./web/bridge/contract/... && cd app && flutter test test/client/requests_test.dart && flutter analyze`

## Task 2: Asking

**Goal:** `thread_ask` stores a set and the thread says it is asking.
**Files:** `web/bridge/thread_questions.go`, `web/bridge/thread_questions_test.go`, `web/bridge/thread_access.go`, `web/bridge/threads.go`.

**Steps:**

1. `threadAsk` checks: at most five questions; two to five choices each; a recommended index that exists; ids unique and in the form a brief's decision id takes; every text present where needed and under the limit. A refusal names the question. It writes a new random set id.
2. Add `thread_ask` to `threadTools`, `threadToolCall` and the definitions. The tool answers `{"asked": <count>, "message": "Saved. End your turn now. The answers start your next turn."}`, or `{"withdrawn": true}` for an empty list. Its description reads: `Leave the person up to five questions, normally three at most, and end your turn. Use it when nobody is in the talk. Each question has choices, the one you recommend, and what each leads to. An empty list takes back what you asked.`
3. In `threadView`, set `Questions` from the open set, for a thread that is not closed.
4. In `threadState`, after the check for a session's pending request and before the failure check, answer `asking` for an open set, with the line `1 question for you` or `N questions for you`.
5. `thread_ready` is refused while a set is open: `Your questions are not answered yet. Wait for the answers, or take the questions back with an empty thread_ask.`

**Tests:**

- `TestThreadAskStoresASet`: the thread is `asking` with the count, also after the store is opened again and with no session.
- `TestThreadAskRefusals`, with a table for each check in step 1.
- `TestThreadAskReplacesAndWithdraws`.
- `TestThreadReadyWaitsForAnswers`.

**Verify:** `go test ./web/bridge/ -run 'TestThreadAsk|TestThreadReady|TestThreadState|TestThreadTool'`

## Task 3: Answering

**Goal:** the answers reach the agent exactly once.
**Files:** `web/bridge/thread_questions.go`, `web/bridge/threads.go`, `web/bridge/audit_fragments.go`, `web/bridge/thread_questions_test.go`.

**Steps:**

1. `threadAnswerSet` requires one valid answer for each question. In one `UpdateQuestions` it moves the set out of `Open`, records `AnsweredID` and a digest of the request, adds each answer to `Decisions`, and puts the composed message in `Outbox`. The message's request ID is `threadAnswerIDPrefix` and the set's id. Writing all four together is what survives a crash.
2. The same set answered again with the same content is a success that changes nothing. Other content answers `errThreadConflict`. A set that is neither open nor the last one answered is `errThreadNotFound`.
3. `threadSendAnswers` calls `PutPending` with the outbox, then clears it. `errThreadBusy` leaves it. A crash between the two sends the same request ID again, and the receipt answers that.
4. The route takes the thread's lock and refuses an agent's credential, a closed thread, and a sender `checkThreadSender` refuses, as `threadMessage` does. It then answers, sends, resets the retry and wakes delivery. Add its audit fragment `answered a thread's questions`.
5. In `threadPass`, call `threadSendAnswers` for each open thread before its waiting message is looked at. Also call it at the end of `threadTurnEnded`.
6. `threadAnswerText` begins `Here are my answers.` and then has one line for each question: `- <question> → <answer>`. A question left to Marshal reads `- <question> → you decide; take your recommendation: <label>`. Nothing in it marks it as the daemon's, because it is the person's own message.
7. Pictures are checked and stored as a draft's are, through `factoryStorePictures` and the picture store. The agent cannot open a picture, so the message names each one and says `The builder will see it. Refer to it by its name in the plan.` A request holds four at most.
8. When a person closes the thread, its open set goes with it: `threadView` already leaves it out.

**Tests:**

- `TestThreadAnswersStartATurn`: the message, its request ID and the state `working`.
- `TestThreadAnswersWaitBehindAMessage`: with another message waiting, the answers are kept and sent on a later pass.
- `TestThreadAnswersSurviveACrash`: a store opened again with a full outbox sends it once.
- `TestThreadAnswersRepeat`: the same body twice makes one turn; another body is a conflict.
- `TestThreadAnswersRefusals`, with a table: a missing question, two forms for one, an unknown choice, an agent, a closed thread, a set that was replaced.

**Verify:** `go test ./web/bridge/ -run 'TestThreadAnswers|TestThreadAsk|TestThreadDeliver|TestEveryRecordedRoute|TestStudioRequests'`

## Task 4: Answers become decisions

**Goal:** the drafts show what the person answered, in the daemon's words.
**Files:** `web/bridge/contract/factory.go`, `web/bridge/contract/factory_tags_test.go`, `web/bridge/thread_questions.go`, `web/bridge/thread_ready.go`, `web/bridge/factory_store.go`, `web/bridge/factory_sources.go`, `web/bridge/thread_questions_test.go`.

**Steps:**

1. `threadBriefWithAnswers` puts every answer in front of the agent's own decisions, in the order the questions were asked. It takes the question, the answer and the other choices from the record, and `Why` from the agent's entry with the same id when it has one. An answer with `Assumed` has the source `assumed`; every other has `answered`.
2. `threadReadyMake` applies it to each plan after normalising the brief. Normalising sets each source to `assumed`, so this has to come after it. A card with several plans carries the answers on each.
3. The path from the card to the stored draft normalises again in `factoryNormalize`. Add `FactoryCreate.BriefAnswered` and pin its tag as `-`. `threadReadySubmissions` fills it with the ids the card's plan has as `answered`. After normalising the brief, `factoryNormalize` sets those decisions back to `answered`. `factoryStoredDraft` clears the field.
4. `threadReadySubmissions` sets each draft's `Pictures` from the answers' stored pictures, in the order the questions were asked and without repeats.

**Tests:**

- `TestAnswersAreTheDaemonsWords`: an agent that writes another answer under the same id is overruled.
- `TestDecideIsAnAssumption`.
- `TestAnsweredSurvivesThePress`: the item's decision says `answered`, also after the store is opened again.
- `TestAnswerPictureReachesTheDraft`.

**Verify:** `go test ./web/bridge/ -run 'TestAnswer|TestDecide|TestThreadCard|TestBrief' && go test ./web/bridge/contract/...`

## Task 5: The planning role uses it

**Goal:** an agent working without a person asks this way.
**Files:** `internal/app/planning.go`, `internal/app/planning_test.go`.

**Steps:** in `planningRoleText`, after the first paragraph that explains `question.ask`, add:

`When the first message says nobody is in the talk, never use question.ask. Sort what is open into three groups. Look up what the code or the issue answers. Take the usual choice where it is safe and easy to change, and list it as a decision in the brief. Leave the rest to the person with thread_ask, all together, and end your turn. Always ask about how something new looks or behaves, removing a feature or data, security and access, a new cost or dependency, requests that conflict, and work much larger than was asked for. Never invent a look: offer what the page already has, a picture from the person, or their description.`

**Tests:** extend `TestPlanningPrompt` with `thread_ask`.

**Verify:** `go test ./internal/app/ -run TestPlanning`

## Final verification

```bash
gofmt -l web/bridge internal
go vet ./...
go test ./web/... ./internal/app/...
cd app && flutter analyze && flutter test test/client test/model
```

**Integration note:** until the screens exist, the Studio shows such a thread under *Needs you* with its line, and a person can answer by writing to it: the agent then takes its questions back.
