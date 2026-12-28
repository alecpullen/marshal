# A finding nobody mentioned is not a finding left unfixed

## What went wrong

On 28 December pull request #897 ("Threads: always say what is happening") passed its sixth review: every check green, no blocking or should-fix finding. The factory still sent it back for repair, found the round allowance spent and stopped it for a person.

The review's report said "not fixed" about six findings from rounds 1 to 3. All six were fixed in the code. The reviewer had not mentioned them. Three rules disagreed:

1. The review prompt asks for an answer about findings "of the review before".
2. The report must answer every blocking or should-fix finding of *any* earlier review that no review has answered fixed. The prompt lists only the newest 40 earlier findings, nits included, so an older one that must be answered may not even be shown.
3. The step that turns the reviewer's words into the report may only say fixed true or fixed false. For a finding the reviewer did not mention it wrote false, with the reason "the reviewer does not report it as fixed".

Rounds 4 and 5 of the same item carry the same invented answers, so the builder was also told to repair things already repaired.

## What changes

- **D1. The reviewer is asked about exactly what the report must answer.** The prompt lists those findings first, in their own section, all of them, each with its id. The other earlier findings follow as context, still capped at 40.
- **D2. "Not mentioned" is its own answer.** The report step records an earlier finding the reviewer did not mention as `unanswered`. It never turns silence into "not fixed".
- **D3. An unanswered finding is asked about again, once.** When the only thing that would send a complete review back is unanswered findings, the same reviewer is asked again on the same head. No builder is sent and no round is spent.
- **D4. Silence never passes a finding.** If the second review leaves it unanswered too, the item goes back for repair as it does today. An unanswered finding never makes an item ready.

## What stays

- A finding the reviewer says is not fixed sends the item back at once.
- A blocking or should-fix finding in the same review sends the item back at once, whatever is unanswered.
- Recorded reports keep their meaning. Items already stopped are not changed.
- No setting, screen or new contract field.
