# The factory looks at the pictures Argos took

## Why

Argos photographs every screen of a pull request and shows what changed. A person then looks through all of it. Most
clear faults, such as text running out of its box or a button cut off, could go straight back to the implementer before a
person looks. Marshal's own code reviewer does not see these pictures at all.

## What was tried

30 phone and desktop screens from NearArc, 10 of them broken on purpose, went to DeepSeek 1214 one picture at a time.

- First look: it found all 10 faults and reported 2 good screens. It took 39 seconds, five at a time.
- Second look at what it reported, run twice: it confirmed all 10 faults and dropped both false reports. It took 18 seconds.
- Asked "is this change intended?" it was much less reliable, so the factory does not ask that.
- 30 pictures in one request mixed up which was which, so each picture gets its own request.

Comparing pictures also found a fault that no single picture shows: seven stories had started to render the same thing.

## Decisions

- **P1. A project turns it on.** It is off by default. The settings are the Argos project's address, a read-only project
  token, and the model that looks.
- **P2. Marshal only reads Argos.** It never approves, rejects or comments there. Approval stays with the person.
- **P3. Only what changed.** The factory looks at changed and added screens of the finished build for the item's head. A
  build with no reference build is not looked at, because everything in it counts as added.
- **P4. Two looks.** Each picture is looked at alone. A reported fault is then checked again, beside the picture from before
  the change when there is one. Only a confirmed fault counts.
- **P5. Clear faults only.** Text cut off or outside its box, overlap, controls cut off by the edge, unreadable contrast,
  broken images. Never taste, and never whether a change was wanted.
- **P6. Stories that became the same.** Two or more stories whose pictures differed before and are identical now are a fault.
  This needs no model.
- **P7. It appears as a check named *Picture review*.** While it looks, the check is running and the item waits. A confirmed
  fault fails it, and the ordinary repair round sends it back with the story, the fault, and links to both pictures.
- **P8. It cannot go round in circles.** The same picture is sent back once. An item is sent back for pictures at most twice.
  What is left after that is listed on the check for the person, and the check passes.
- **P9. It never blocks by failing.** If Argos, the token or the model does not answer, or 15 minutes pass, the check ends as
  neutral and says why. The item goes on to the person as it does today.
- **P10. The person's word wins.** Once Argos reports the build as approved, there is no picture review.
- **P11. A limit.** At most 60 pictures a build, those that changed most first. The check says how many it looked at.
- **P12. The privacy setting holds.** A model on a remote provider is refused when remote providers are not allowed.

## Not now

Comments in Argos, services other than Argos, choosing between several models, and judging whether a change was intended.

## Acceptance

- A build with a cut-off button sends the item back, and the implementer's prompt names the story and the fault.
- A build with no clear fault reaches *Waiting for you* with no round spent.
- A repair that leaves the reported picture unchanged is not sent back again for it.
- With a wrong token, the item still reaches the person, and the check says that Argos refused the token.
