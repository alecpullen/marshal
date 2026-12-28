# A thread keeps what is being typed

## Problem

Text typed in a thread's message box disappears when the Studio's window is
hidden and shown again.

Two faults meet:

1. On return the Studio reconnects to its hosts. While a host is not live the
   shell draws a stale mark above the place, and it does so by putting the
   place inside a new `Column`. Flutter sees a different widget there and
   builds the whole place again, twice: once as the mark comes and once as it
   goes. Any short connection drop does the same, on every place.
2. A thread's message box keeps its text in a `ThreadViewState` that the page
   makes and throws away. Nothing else holds it, so a page built again starts
   empty. Agent sessions and the *New thread* box do not have this fault.

## What must be true

- **D1.** The stale mark, and the one-line notice above a place, come and go
  without rebuilding the place under them. Text, scroll and open rows stay.
- **D2.** Each thread keeps its unsent text on this device: through the page
  being rebuilt, another thread being opened, the window crossing the phone
  width, and the Studio being reloaded.
- **D3.** The text is forgotten only when the message is accepted or the person
  clears it. A failed send keeps it.
- **D4.** A message whose send is under way when its page is rebuilt is still
  drawn as sending, and settles there. If it failed, *Send again* works from
  the new page and repeats the same request ID.
- **D5.** The device keeps unsent text for the 50 threads typed in last.

## Not in this work

Sharing a thread's unsent text with the person's other devices; keeping
attachments and mentioned files through a reload; how sending, working and
thinking look (separate plans).
