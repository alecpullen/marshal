# Factory authoring 4: plans and specs by reference, and growing a submission — feature specification

Date: 2026-12-12
Status: specification. Plans to follow.
Authored against `main` at `64aeb565`.

One of four factory-authoring specifications. [Spec 1](factory-authoring-1-discard-spec.md)
explains the set. This is the largest of the four: it changes what a draft
stores and how a submission is shaped.

## 1. Why

**The spec is copied into every draft.**

- Every draft carries its plan and its spec inline (`FactoryCreate.Plan`,
  `Spec`), and `factory_submit_plans` requires both on every plan.
- A feature's plans share one design document. On 2026-12-12, five plans meant
  sending a 16 KB design document five times, about 140 KB in one call.
- The two botched submissions that day were the client cutting that payload
  down to one plan, and putting placeholders where the spec belonged. The
  factory accepted both as given.

**The text cannot be read from the repository.**

- The design document was in the repository, on a pushed branch, and the
  factory could not read it from there.
- That morning's stall had the same cause: a reviewer stopped to ask where the
  design document was, because it was not on the branch it had checked out.
  The worker's prompt carried the approved spec text inline
  (`buildFactoryPrompt`) but did not say where the text came from.

**A submission cannot be extended.**

- A submission (`FactorySubmissionRef`) is fixed by the one call that made it:
  its id is a digest of the client, the project and that call's request id,
  and each member stores its position and the call's size.
- A plan that was left out, or written after the others, cannot join it. Nor
  can a draft made with `factory_create_draft`.
- So the 2026-12-12 plans ended up as three groups, and the Floor's Programme
  grouping (floor-attention D4) shows them as three programmes.

## 2. Outcome and scope

**The outcome:**

- A plan or a spec can be given as a file in the item's repository at a branch
  or commit, instead of as text. The bridge reads the file and stores its text
  in the draft exactly as if it had been sent, with a record of where it came
  from.
- A submission can state one spec, which every plan in it inherits unless the
  plan states its own.
- A submission can be added to after it is made, by a later submission call or
  a single create. A draft can be moved into a submission, or out of one,
  while it is still a draft.
- The worker's prompt says where its plan and spec came from.

**Not in scope:**

- Storing a spec once and sharing it between items in the journal. Each draft
  still stores its own text, so approval keeps binding exact bytes. Sharing
  storage is a later optimisation if journal size matters.
- Reading from a repository other than the item's own, or from a branch that
  is not pushed to its forge.
- Following a file as it changes. A draft holds the text read when it was
  created or updated (§D2).
- Renaming a submission, or reordering its plans after the fact (the queue's
  `rank` already orders items).

## 3. Decisions

### D1. A source is a file at a ref, read once, stored as text

- Wherever a request takes `plan` or `spec` text, it may take `planSource` or
  `specSource` instead: `{ref, path}`.
  - `ref` is a branch or a full commit SHA on the item's repository.
  - `path` is relative to the repository root.
  - Giving both the text and the source for the same field is refused.
- **The bridge reads the file:**
  1. It fetches the ref into the repository's mirror, holding the mirror's
     lock (`factoryFetchBase` already does this for bases).
  2. It resolves the ref to a commit.
  3. It refuses a path that is absolute or contains `..`, as the seed already
     does (`factoryInsideCheckout`).
  4. It reads the blob at that commit.
  5. It checks the import limit on the text it read.
  6. It stores the text in `Plan` or `Spec`.
- **It records the source** beside the text, as `planFrom` or `specFrom`:
  `{ref, path, commit, blob}`.
- **Approval is unchanged.** It still binds the stored text
  (`factoryApprovalHash`), and the record is information, not part of the
  approved identity.
- **Refusals name the field and say what failed** (spec 2):
  - "specSource: the branch docs/x is not on the forge";
  - "specSource: docs/a.md is not in commit 1a2b3c4";
  - "specSource: the file is not UTF-8 text";
  - "specSource: plan and spec together exceed 1 MiB".
- **No forge.** A source on a repository with no forge credential is refused,
  as preflight already refuses that repository.

### D2. A draft holds what it read; a person refreshes it on purpose

- A draft's text never changes because the file moved on its branch.
- `factory_update_draft` and the replace route take sources too.
  `refreshSources: true` re-reads every recorded source at its recorded `ref`
  (the branch, not the commit), and replaces the text where it changed.
- The update's answer says which fields changed, with their old and new
  commits.
- **The Studio:**
  - the plan and spec tabs of a draft with a source show "From {path} at
    {short commit} on {ref}";
  - they offer *Refresh from {ref}* when the branch has moved past the recorded
    commit;
  - they show "{n} commits behind {ref}" when the bridge knows. It knows only
    from its last fetch, and it never fetches just to render the page.

### D3. A request's replay identity is what was sent

- A create or submission that uses sources is replayed by its request id and
  its request as sent, sources and all, as today.
- A replay whose branch has since moved returns the item the first call made.
  It does not re-read.
- That is the existing replay rule, applied unchanged: the request is the
  identity, and the bridge's reading of it happened once.

### D4. A submission's own spec

- `factory_submit_plans` takes an optional `spec` or `specSource` at the top
  level, beside `title` and `defaults`.
- A plan that states neither `spec` nor `specSource` inherits it.
- A plan that states one uses its own.
- Each draft stores the text it ended up with, so a draft read alone is
  complete.
- **The per-plan spec stops being required.** A submission with no top-level
  spec and a plan without one still writes that plan with an empty spec, as
  `factory_create_draft` allows today.
- **The description warns** that a plan with no spec gives its worker only the
  plan.

### D5. Growing a submission

**Appending plans.**

- `factory_submit_plans` takes an optional `submissionId`. With it, the call's
  plans join that existing submission instead of starting one:
  - their positions follow the submission's last member;
  - their key edges may name the call's own earlier plans, and the existing
    members by item id;
  - the call's `title` is ignored, and the submission keeps its own;
  - the call still has its own request id, its own all-or-nothing write and its
    own replay.
- The submission must be in the same project.
- The caller needs `createDraft`, as for any submission. A submission is not
  owned by the client that made it: any client with `createDraft` on the
  project's repositories may add to it, as any of them may create a draft
  beside it today.

**Joining or leaving as a draft.**

- `factory_create_draft` takes an optional `submissionId`, and joins it as its
  last member.
- `factory_update_draft` takes an optional `submissionId`:
  - with an id, the draft joins that submission as its last member;
  - with `""`, it leaves its submission.
- Only a draft moves this way. An approved item stays where it was approved.
- **The Studio** shows a submission's members (the approve-together sheet and
  the Floor's Programme group) and gains no way to move them in this spec.

### D6. A submission's size is counted, not stored

- A member's stored `Size` was the call's length, so it cannot stay true once a
  submission grows, or once spec 1 discards a member.
- The size is now counted when an item is read: the members that are not
  discarded.
- Position stays as stored, and a gap left by a discarded member is kept,
  because positions are order, not a count.
- **The stored field remains, and replays keep their bytes:**
  - new writes still store it, as the size at write time;
  - every reader uses the counted value: the item view, `factory_get`,
    `factory_list` and the Floor.
- The existing check that a repeated submission's drafts match
  (`factory_submission.go`, the `ref.Size != size` comparison) compares the
  call's own plans, not the grown submission.

### D7. The worker's prompt names the source

- When an approved plan or spec has a source record, the prompt gives the
  record after the text: "Approved spec: from {path} at commit {commit} (branch
  {ref}). It may not be on your branch; the text above is the approved
  version."
- This tells a reviewer, without a question, why the file is missing from its
  checkout and that the inline text is the one to judge against.

## 4. Contract changes

- `FactorySource`, holding `ref`, `path`, `commit` and `blob`.
- `FactoryCreate` and `FactoryItem.Draft` gain optional `planFrom` and
  `specFrom`. They are optional, so a journal written before them replays with
  its bytes.
- `FactoryApproval` gains the same two, copied from the draft when it is
  approved.
- The request side gains `planSource` and `specSource` (`{ref, path}`) on
  create, update and each submission plan, and `spec` and `specSource` at the
  submission level. They are request options that the bridge turns into text
  and `…From` records, and they are not stored as sent.
- `submissionId` on create, update and submit.
- `refreshSources` on update.
- `FactorySubmissionRef.Size` is documented as derived on read.
- `contract.g.dart` is regenerated.

## 5. Acceptance

**Reading sources.** A local bare repository that the test owns stands in for
the forge remote, and holds a plan and a spec on a branch:

- a create with sources stores the same text and digests as one that sends the
  text;
- each refusal in D1 is reached and worded;
- a path escaping the repository is refused before git is run;
- the mirror's lock is held during the fetch.

**Replay and refresh.**

- After the branch moves, a replay returns the original item, unchanged.
- `refreshSources` reads the new text, reports old and new commits, and leaves
  an unchanged field alone.

**Submission spec.**

- A plan without a spec inherits the submission's.
- A plan with its own keeps it.
- Every stored draft is complete when it is read alone.

**Growing.**

- Appending to a submission continues its positions and resolves edges to
  existing members by id.
- A create with `submissionId` joins it.
- An update moves a draft in, and moves it out.
- An approved item cannot move.
- Each member's counted size includes the new members and excludes discarded
  ones.
- A repeat of the original submission call still matches its own drafts.

**The prompt.** An approval with a source record produces the source sentence,
and one without produces today's prompt byte for byte.

**The Studio.** The source line and *Refresh* appear on a draft with a source,
and not on one without. The fixtures cover both, and the enforcement suite
passes at 390, 800 and 1440 wide.

## 6. Order against the other three

- **Spec 1 (discard)** depends on D6 for the counted size. Spec 1's plan can
  land first by leaving the size stored, and this plan then makes it counted;
  or this plan's D6 can land first as a small plan of its own. The planning
  step decides.
- **Spec 2's refusals** carry D1's source refusals. Whichever lands second uses
  the other's types.
- **Spec 2's dry run** reports the text a source would store, as byte counts
  and digests, so a source can be checked before anything is written.
