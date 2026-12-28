package contract

import "time"

// ThreadState is where a thread stands. The daemon works it out from records; no
// model writes it.
type ThreadState string

const (
	ThreadAsking     ThreadState = "asking"  // the agent waits for an answer or an approval
	ThreadPlansReady ThreadState = "ready"   // the agent marked plans as ready; a card waits for the person
	ThreadWorking    ThreadState = "working" // a turn runs, or a message waits to be delivered
	ThreadIdle       ThreadState = "idle"    // nothing runs; the next word is the person's
	ThreadFailed     ThreadState = "failed"  // the last message or the agent's start failed
	ThreadClosed     ThreadState = "closed"  // closed for good
)

// Thread is one talk with Marshal about one piece of work.
type Thread struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// ProjectIDs are the projects the thread may read. Empty means every project
	// registered on this daemon.
	ProjectIDs []string `json:"projectIds"`
	// Runner is the external agent that runs the thread; "" is Marshal's own.
	Runner string `json:"runner,omitempty"`
	// SessionID is the agent's session; "" until the agent first started.
	SessionID string      `json:"sessionId,omitempty"`
	State     ThreadState `json:"state"`
	// Line says in one sentence where it stands.
	Line string `json:"line"`
	// Unsent is the person's last message when it failed, so it can be read and sent
	// again. It is nil when the last message did not fail, and for a closed thread.
	Unsent *ThreadUnsent `json:"unsent,omitempty"`
	// Pending is the request the thread's agent is waiting on while State is asking,
	// so a list outside the thread can show the same ask and answer it.
	Pending *PendingRequest `json:"pending,omitempty"`
	// Questions is the set the person has not answered, absent when there is none.
	Questions *ThreadQuestions `json:"questions,omitempty"`
	// RestartedAt is when the agent's session was lost and a new one began, nil when
	// it never was. A screen says so in the thread.
	RestartedAt *time.Time `json:"restartedAt,omitempty"`
	StartedBy   *Actor     `json:"startedBy,omitempty"`
	Host        string     `json:"host,omitempty"`
	Revision    uint64     `json:"revision"`
	CreatedAt   time.Time  `json:"createdAt"`
	// ActiveAt is when a message was last sent or a turn last ended. Lists sort by it.
	ActiveAt time.Time `json:"activeAt"`
	// Documents is how many documents the thread has.
	Documents int `json:"documents,omitempty"`
	// ItemIDs are the drafts this thread made, for display.
	ItemIDs []string `json:"itemIds,omitempty"`
	// Ready is the thread's card of plans, absent for a closed card.
	Ready *ThreadReady `json:"ready,omitempty"`
	// Items are the work items this thread made, oldest first, without discarded ones.
	Items []ThreadItem `json:"items,omitempty"`
	// Done is true when the thread made at least one item and every one has merged or closed.
	Done bool `json:"done,omitempty"`
	// Issue is the issue this thread plans, absent for a thread a person started.
	Issue *FactoryIssueRef `json:"issue,omitempty"`
}

// How a thread's item ended.
const (
	ThreadItemMerged = "merged"
	ThreadItemClosed = "closed"
)

// ThreadItem is one work item a thread made, as it stands now.
type ThreadItem struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// State is the factory's state of the item.
	State string `json:"state"`
	// Outcome is "merged" or "closed" once the item is closed, else "".
	Outcome string `json:"outcome,omitempty"`
	// Line is the newest line of the item's story, "" when it has none.
	Line           string    `json:"line,omitempty"`
	PullRequest    int       `json:"pullRequest,omitempty"`
	PullRequestURL string    `json:"pullRequestUrl,omitempty"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

// ThreadProgress is GET /api/threads/{id}/progress: the story of each of the thread's items,
// oldest item first, whatever its age.
type ThreadProgress struct {
	Stories []MarshalStory `json:"stories"`
}

// ThreadDocumentKind is what a thread document is.
type ThreadDocumentKind string

const (
	ThreadSpec ThreadDocumentKind = "spec"
	ThreadPlan ThreadDocumentKind = "plan"
)

// ThreadDocument is one document of a thread, without its text.
type ThreadDocument struct {
	ID      string             `json:"id"`
	Kind    ThreadDocumentKind `json:"kind"`
	Title   string             `json:"title"`
	Order   int                `json:"order"` // plans, in build order from 1; 0 for the spec
	Version int                `json:"version"`
	Bytes   int                `json:"bytes"`
	SHA256  string             `json:"sha256"` // of the text
	SavedAt time.Time          `json:"savedAt"`
	// ItemID is the item made from this document, when one was.
	ItemID string `json:"itemId,omitempty"`
}

// ThreadDocuments is GET /api/threads/{id}/documents: the spec, then the plans in order.
type ThreadDocuments struct {
	Documents []ThreadDocument  `json:"documents"`
	Ready     *ThreadReadyState `json:"ready,omitempty"`
}

// ThreadDocumentText is GET /api/threads/{id}/documents/{document}, with ?version= for an
// earlier one.
type ThreadDocumentText struct {
	Document ThreadDocument `json:"document"`
	Text     string         `json:"text"`
}

// ThreadList is GET /api/threads, newest ActiveAt first.
type ThreadList struct {
	Threads []Thread `json:"threads"`
	Host    string   `json:"host,omitempty"`
	// Watch is what Factory watch's own conversation is waiting on a person
	// for. Absent when it waits for nothing.
	Watch *WatchAsk `json:"watch,omitempty"`
}

// WatchAsk is a request parked on Factory watch's session.
type WatchAsk struct {
	SessionID string         `json:"sessionId"`
	Pending   PendingRequest `json:"pending"`
}

// ThreadCreateRequest is POST /api/threads: the thread's first message. Message.RequestID
// is required and is the create's idempotency key as well as the message's.
type ThreadCreateRequest struct {
	ProjectID string `json:"projectId,omitempty"` // "" is any project
	Runner    string `json:"runner,omitempty"`
	// Options are the first choices of model and effort: agent option id to value.
	Options map[string]string `json:"options,omitempty"`
	Message PromptRequest     `json:"message"`
}

// ThreadUnsent is a message of a thread that failed.
type ThreadUnsent struct {
	// Text is the message, cut to 4 KiB for display. Sending it again sends all of it.
	Text string `json:"text"`
	// Attachments is how many files it carried.
	Attachments int `json:"attachments,omitempty"`
}

// ThreadResendRequest is POST /api/threads/{id}/resend: sends the failed message again
// under a new request ID.
type ThreadResendRequest struct {
	RequestID string `json:"requestId"`
}

// ThreadPermissionRefusal is the 403 body of a thread's start, message or resend refused
// because external agents may not run in one of its projects. Code is SpawnAgentNotAllowed.
type ThreadPermissionRefusal struct {
	Error string `json:"error"` // a sentence
	Code  string `json:"code"`
	Agent string `json:"agent"` // the agent's title
	// Projects are the roots that are not allowed, in the thread's order; never empty.
	Projects []string `json:"projects"`
}

// ThreadRenameRequest is PATCH /api/threads/{id}.
type ThreadRenameRequest struct {
	Title string `json:"title"`
}

// DeltaThreads is the fleet delta that says a thread changed.
const DeltaThreads DeltaKind = "threads"

// ThreadUpdatePrefix opens the first line of a prompt the daemon sent a thread about its
// items: "[marshal-thread-update <id>]". A client draws that turn as an update, not as the
// person's message.
const ThreadUpdatePrefix = "[marshal-thread-update "

// ThreadsDelta says the threads changed and should be read again.
type ThreadsDelta struct {
	Kind DeltaKind `json:"kind"`
}
