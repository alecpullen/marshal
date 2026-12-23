# Studio R6: Triage and notifications

Date: 2026-12-23. Status: the decisions are D19 to D21 of the Studio redesign
(branch `studio-redesign-spec`, `docs/studio-redesign/design.md` §8.3, §8.4 and
§12), brought up to date with what has merged since: R4, R5, R7 and the hold
screens. Where this file and the design differ, this file wins.

## Why

On a phone, Now is a list. Clearing it means opening each row, answering, going
back and finding the next. A notification opens a thread or a list, not the
question it is about. A person with a few minutes should be able to go through
everything that needs them one card at a time, and answer a simple question
from the notification itself.

## Decisions

- **T1. The deck.** It holds Now's *Needs you* group, then its *Stopped* group,
  in the list's order. A held item is in neither group, so it is never in the
  deck. The host and project filters of the list do not apply to it.
- **T2. It is Now, not a new place.** The deck is `/now?show=triage`, and
  `/now/<host>/<id>?show=triage` opens it at one ask. It is phone-only: at or
  above `Layout.narrow` the link shows Now with that row selected.
- **T3. Ways in.** *Go through N* at the head of the phone's *Needs you* group,
  and a notification tap. Now also has a *List* / *Triage* switch on a phone,
  kept on the device, which draws the first card inside Now.
- **T4. The card.** Its kind and age, the item and project, the question or
  cause at 20/600, the text, and a command or evidence of at most six lines.
  The answers are at the bottom of the screen: the primary 52 high, the others
  50, then *Answer in words* and *Skip for now* side by side at 44.
- **T5. One answer path.** A card's actions are the ones the list, the pane and
  the palette already use (`NowAskDesk`), with the same confirmations, forms
  and refusals. The deck posts nothing of its own.
- **T6. Moving.** A swipe left is the next card and right the previous. Neither
  answers or dismisses anything. *Skip for now* moves the card to the end.
- **T7. Live.** An answered card stays, sending, until the stream drops it. A
  refusal keeps the card and says the bridge's reason. A card answered somewhere
  else leaves with "That was answered elsewhere." The bridge does not report
  which device answered, so the design's "Answered on desktop" is not said.
- **T8. The end.** "All clear", one line of running and ready work, and *Back to
  Now*.
- **T9. A tap opens the ask.** A notification about an approval, a question or a
  factory item opens the deck at it. If the item is not in the deck (it is held,
  or was answered), its own page opens. Every other notification opens what it
  opens today.
- **T10. Buttons on a notification.** A single question with one or two choices
  offers them as buttons. Nothing else has buttons. The design also wanted
  *Approve once* and *Deny* except where the rule is *always ask*; the bridge
  is not told a request's rule, so it cannot make that exception, and approvals
  have no buttons until it can.
- **T11. A button opens the app.** Android then asks for the unlock. The answer
  is sent by the app, through the Inbox's own path, and the deck shows it
  sending. No link can carry an answer: opening a URL never answers anything.
- **T12. Notifications are grouped by host.**

## Not in this change

Triage on a desktop, answering without opening the app, iOS notifications (the
Studio has no iOS push), and approval buttons (T10).
