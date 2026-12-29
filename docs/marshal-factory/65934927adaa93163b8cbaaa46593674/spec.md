# The Marshal page: pick up where you were, and answer from the list

Status: approved 2026-12-29, with its mockups. It replaces T14 of the Marshal threads spec
(`docs/marshal-threads/feature-spec.md`) and adds to its T11 and T12.

The Marshal page opened on Factory watch every time, so going back to a thread took a click. Everything that
waited for an answer had to be opened first. The page now opens on what the person was doing, and the list of
threads answers small questions itself.

## 1. What opens

- **P1. The last thread,** when the person left it, or it last did something, less than 30 minutes ago. A thread
  that works for an hour is therefore still there.
- **P2. Otherwise a new thread,** with its box and its settings. The same goes when the last thread was closed or
  deleted, and on a first visit.
- **P3. Factory watch counts as a thread** when it was the last page open. Only the time the person left it
  counts, because it does something all day.
- **P4. It is decided on coming to the page,** and never while the person is on it. A link to a thread opens that
  thread. Unsent text is kept. Each device remembers its own last page.
- **P5. A phone follows the same rule.** The list is one tap away: the page's *Threads* button, the Marshal tab
  pressed again, or Back.

## 2. The Factory watch box

- **P6. Closed,** it shows what Factory watch is doing, or its latest update in one line, and its question when it
  has one.
- **P7. Open,** it shows the question with its answers, the last three updates with their times, and a message box.
  The answer to a message appears in the box.
- **P8. An arrow opens and closes it,** and it stays as the person left it. Pressing the title opens the
  conversation.
- **P9. The daemon keeps the words** of each update, so the box reads no transcript.

## 3. A thread's row

- **P10. Only a row that needs the person has an arrow.** Every other row stays as it is.
- **P11. A question** opens to its answers and a box for another answer. **A failed message** opens to the message
  and *Send again*. **Finished plans** open to *Read the plans*, which opens the thread: approving stays beside
  the documents.
- **P12. One row is open at a time,** and nothing opens by itself. A row that waits for an answer shows the
  question in its second line.

## 4. Not included

- Answering a request to run a command from the list. The row opens the thread for it.
- Any change to what a thread or Factory watch may do.

## 5. Order of work

| Step | What | Needs |
|---|---|---|
| 1 | The daemon keeps what Factory watch said | |
| 2 | What the page opens on | |
| 3 | The Factory watch box | 1, 2 |
| 4 | A row that can be answered | 3 |
