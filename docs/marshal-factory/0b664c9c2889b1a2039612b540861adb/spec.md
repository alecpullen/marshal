# Studio: pages keep their shape while they load

Opening an agent draws its title, then takes the title away, then shows four
grey bars and nothing else until the transcript arrives. The message box, the
buttons and the inspector all appear at once at the end. Over a phone's
connection that is one to two seconds of an almost empty page that jumps three
times. Other pages keep their titles and draw the same few grey lines whatever
they are about to show.

The approved pictures are attached: 1 is an agent on a wide window, 3 is a
phone (its middle panel, with one correction in L5), 4 is the other pages.
Picture 2 belongs to the follow-on, `docs/transcript-opens-fast/`.

## What changes

- **L1** An agent's page draws its bar, its buttons, its inspector and its
  message box from the first frame, and none of them moves when the transcript
  arrives. Only the transcript's own area shows placeholders.
- **L2** The placeholder has the shape of what is coming: a worker's transcript
  is a task card and its first steps, a conversation is a heading and lines, a
  list is rows, a diff is files with lines, settings are names with controls.
- **L3** While the page is still connecting a person can type, and *Send* (or
  *Steer*) is off. Pressing Enter keeps the text. *Stop* is not drawn yet.
- **L4** A worker its work item records as working is opened as a running worker
  straight away, rather than after a first question to the daemon. If the daemon
  then says it is parked, the page shows its saved transcript, as today.
- **L5** On a phone a worker's page has one way back. The accent row naming the
  work item goes, and Back in the bar returns to the page the person came from.
  The title gets the room: on a conversation's page the bar has no search icon
  and no *New*, and the inference gauge is its icon alone, still coloured when a
  provider is near its limit.
- **L6** An agent whose transcript could not be read, was closed or is not
  available keeps its bar too, with the message where the transcript would be.

## What does not change

- Placeholders do not move or shimmer: only running work moves in the Studio.
- A page that already has something to show never goes back to placeholders.
- A wide window keeps the accent row with the work item's name.
- What is asked of the daemon. Making the transcript arrive sooner is the
  follow-on.
- The Order page and the rest of *Inference*, which other work is changing now.
