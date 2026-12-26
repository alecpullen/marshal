# Quick decisions: a cheap model takes the first look at pictures

## Why

A decision model reads text or pictures with typed questions and answers with probabilities. It writes no text, so it is fast
and cheap. The picture review (`docs/factory-picture-review/`) asks a chat model about every changed screen, and nearly all of
them are fine. A decision model can take that first look, and the chat model can check only what it flags.

## What was tried

Cloudflare's Clef 2 on Ollama, with the four questions of Q4.

- 30 NearArc screens, 10 broken on purpose: every broken one scored higher than every good one. It took 8.5 seconds, five at
  a time. The chat model's first look took 39 seconds and reported 2 good screens.
- 220 other real NearArc screens: 5 were flagged at 35%, in 30 seconds. By eye 2 were real faults. The other 3 were two
  scrolled lists and an open pop-up, so the second look is still needed.
- 96 screens of Marshal's own: 1 was flagged.
- One picture and four questions is about 1,300 tokens.

The 35% was chosen after seeing the first set's scores. It is tested on fresh screens before a project turns this on.

## Decisions

- **Q1. One model for the machine.** The factory's host settings name the quick decisions model, and may name a fallback. Both
  are empty until a person chooses. Nothing suggests or fills one in.
- **Q2. A project chooses how it is used** in its picture review settings: *Off*, *Record only* or *On*. It starts *Off*.
- **Q3. One request format.** Ollama and OpenCode Go both document it. A model on any other provider is refused in words. The
  provider's own stored key and address are used, and the setting that blocks remote providers holds.
- **Q4. Four yes/no questions about each picture:** any clear fault, anything cut off, anything overlapping, any unreadable
  text. A picture is flagged when any answer is 35% or more.
- **Q5. Off** is the picture review exactly as it was approved.
- **Q6. Record only** is the same, and the decision model also answers for each picture. Its answers are kept and change
  nothing. The check says how often the two agreed.
- **Q7. On:** the decision model takes the first look. A flagged picture goes to the chat model's second look, and only a fault
  that look confirms counts. The rules of the picture review hold from there.
- **Q8. It can only fail towards the chat model.** When the model and its fallback do not answer, or the picture is too large
  for them, the chat model takes the first look at that picture.
- **Q9. It says how sure it was.** A confirmed fault it flagged reads, for example, "cut off: 96%".
- **Q10. It never approves, rejects, merges or grants anything.**

## Not now

Other uses of the model, more than one picture in a request, changing the 35% in the Studio, and suggesting a model.

## Acceptance

- With no model chosen, or *Off*, the picture review's requests, records and check are what they were.
- *On*, a clean build of 60 pictures asks the chat model nothing.
- *Record only* gives the same result as *Off*, and says how often the two agreed.
- With the decision model down, the build is still reviewed.
