package contract

// FactoryWorkerProgress is how far a work item's implementer has got through
// the plan's tasks, as its retained checkout's own commits say.
//
// The factory asks an implementer to commit once per task, titled
// "...: task <n> — <title>", so the task numbers named by the commits since the
// item's base are the tasks it has finished. The read is local and read-only:
// it starts no runtime and asks no forge.
type FactoryWorkerProgress struct {
	ItemID string `json:"itemId"`
	// Known is false when the commits could not be read — no implementer, no
	// retained checkout, or git could not answer — and a client then says the
	// plan's progress is unknown rather than showing zero.
	Known bool `json:"known"`
	// TasksDone is the task numbers the commits name, ascending and distinct.
	TasksDone []int `json:"tasksDone,omitempty"`
	// Reason says why Known is false, in the bridge's words.
	Reason string `json:"reason,omitempty"`
}
