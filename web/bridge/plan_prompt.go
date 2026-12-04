package bridge

// planPreamble is what a planning thread is asked for, before the request it
// was started with. It is content, not a template: it says what the plan must
// contain, because the plan is the only thing the factory will see of the
// thread (external-agents plan 5).
//
// Written with + "`" so the task-heading example can keep its own backticks
// inside a raw string.
const planPreamble = `Plan the work below. Do not change any files and do not run anything that
changes the repository. Read what you need to, and check anything the plan
depends on rather than assuming it.

If a decision is the user's to make and you cannot find the answer, ask before
you write the plan.

When you are ready, reply with the complete plan and nothing else. It will be
carried out by someone who sees only the plan and the repository, so it must
stand by itself: what will be true when the work is done, what is out of scope,
and then numbered tasks under headings of the form ` + "`## Task 1: …`" + `. For each task
name the files, what changes in them, the tests to add, and the command that
shows it worked.

If the user asks for changes to the plan, reply with the whole plan again, not
with the changes alone.

The work:`

// planningPrompt is the first prompt of a planning thread: what a plan must be,
// a blank line, and then what the person asked for.
func planningPrompt(request string) string {
	return planPreamble + "\n\n" + request
}
