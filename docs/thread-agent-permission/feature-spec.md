# Threads ask before an external agent runs in a project

Status: approved 2026-12-25.

## Why

A person started a thread on Claude Agent in a project where external agents were not allowed. The thread was made, its
first message failed, and the page showed "jsonrpc error -32000: server error: turn failed: Claude Agent may not run in
/home/u/project yet. Allow it with: marshal agents allow /home/u/project" over an empty transcript. The message was in
neither the transcript nor the box, and nothing offered to allow the project or to send the message again.

A conversation started from the Agents page already asks for this permission in place. A thread should too.

## What changes

- **P1. A thread asks first.** Starting a thread on an external agent, or sending it a later message, is refused before
  anything is stored when external agents may not run in one of the thread's projects. A thread on *Any project* reads
  every project of the host, so each of them counts. The refusal names every project that is not allowed.
- **P2. The Studio asks in place.** The refusal is a question above the box: "Allow external agents in NearArc?", with the
  same explanation the Agents page gives, *Allow and send*, and *Not now*. *Allow and send* allows each project named and
  sends the same message. *Not now* leaves the draft as it was.
- **P3. Only a person allows a project.** Nothing is allowed without the press. The daemon never allows one by itself.
- **P4. A message that failed is kept.** When a thread's last message fails, for any reason, the thread shows the reason,
  the message and *Send again*. Send again sends the same message with its links and attachments as a new one. The next
  message that is delivered takes its place.
- **P5. Plain reasons.** A thread's failure is shown without "jsonrpc error -32000:", "server error:" and "turn failed:".

## Not included

- Changing the check the agent itself makes at the start of a turn. It stays as the last guard.
- Other screens that show a failure from a session.
- Threads that failed before this change: their message was not kept in a form that can be sent again.
