# Transcripts open fast

An idle conversation shows nothing until its agent has been started again.
Measured on this daemon that took 0.4 to 2.7 seconds, and the messages were on
disk the whole time: reading them takes 0.02 to 0.04 seconds, for transcripts of
38 KB and 232 KB. A running agent's transcript is up to 544 KB and is fetched
twice each time it is opened: once at the start, and again when its event stream
connects.

The approved picture is attached: an idle thread that shows its saved messages
while it reconnects.

## What changes

- **F1** Opening an idle conversation shows its saved messages at once, read
  from disk, while its agent starts. When the agent is ready its own transcript
  takes their place with no jump.
- **F2** While that happens a line above the message box says "Reconnecting…
  You can start typing." and, at the right, how old the messages are. The person
  can type; *Send* is off until it is connected.
- **F3** If the agent cannot be started, the saved messages stay, and the line
  says why, with *Try again*.
- **F4** The daemon can say that a transcript has not changed instead of sending
  it again. The second fetch then costs a few bytes, and so does opening again a
  transcript the Studio still holds.
- **F5** Resting the pointer on a conversation in a list, or pressing it, starts
  reading it, so that it is often there when the page opens.

## Decisions

- **D1** The saved read never starts, resumes or attaches anything. The ordinary
  transcript read can start an idle agent (`Fleet.RuntimeForSession`), so F5
  uses only the saved read, and asks for the live transcript only when the
  daemon has said the conversation is running.
- **D2** The second fetch stays. It is what catches a change made between the
  first fetch and the stream connecting. It becomes cheap instead of going away.
- **D3** A saved transcript carries no revision the live one can be compared
  with, so the first live answer always replaces it whole.
- **D4** The age shown is the conversation's last activity, which the Studio
  already has. The time the file was read would be wrong: it is always now.
- **D5** An older daemon has no saved read. The Studio then behaves as it does
  today.

## What does not change

- When an agent is started, stopped or reopened, and who may do it.
- A factory worker's page, which already reads a parked worker's transcript this
  way.
- A conversation that ran in a container: its history stays inside it, and it
  opens as it does today.
