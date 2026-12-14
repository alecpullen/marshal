---
name: factory-authoring
description: Submit plans and a spec to the factory by reference from a pushed branch, dry-running the call, showing the person, then submitting on their yes. Load it when submitting plans to the factory.
risk: workspace_write
---

# Factory Authoring

Use this skill when the person wants plans to become factory work: "submit
these plans to the factory", "add this one to that submission", "get this
feature into the factory".

The factory takes a submission as one call naming every plan in the order they
run. The plans and the spec travel as **references to files in a branch**, not
as text in the call. A plan pasted into a tool argument is the failure this
flow exists to prevent: it does not fit, it is truncated or cut down to
placeholders, and nobody sees what was actually stored until it is running.

## Where the flow runs

- **A project conversation has the checkout.** It writes the files, commits
  them, pushes the branch, and submits. That is the whole flow below.
- **A coordinator (host-local) conversation has no checkout.** It cannot
  commit and must not carry the text. It hands the authoring to the project's
  agent with the existing handoff, naming the plans to write, what each one
  needs, and the project they belong to. Then this flow runs in that project's
  conversation, by the steps below.

## Required workflow

1. **Write the plans, and the spec, as files.** Every plan is a file under
   `docs/` in the project's checkout, and so is the specification the plans
   implement. They are ordinary files the repository reviews, exactly as
   `marshal-writing-plans` writes them. Do not hold them in the call.
2. **Commit them on a branch, and push it.** A source is read from a ref the
   factory can fetch, so an uncommitted or unpushed file is not a source.
   Every source ref is a `ref` and a `path` (`planSource.ref`,
   `planSource.path`, and the same on `specSource`), and the `ref` is the
   branch — or, better, the commit the branch points at, since a branch that
   moves between the dry run and the submission is not the same plan.
3. **Ask `factory_defaults` when the configuration is unknown.** A draft that
   states nothing inherits the project's defaults; the read says which fields
   the project fills, which ones the call must state, and which repositories
   and models may be named. Never guess a routing model or a repository id.
4. **Dry-run one submission.** Call `factory_submit_plans` with `dryRun:
   true`, `expectedPlans` set to the number of plans you are sending, each
   plan's `planSource`, and the specification as the submission's
   `specSource`. The spec goes once, at the submission level; a plan that
   needs a different one states its own.
   - `expectedPlans` is a check on yourself: a call that names a different
     number of plans than you meant is refused before anything is read.
   - Needs are written against the other plans of the same call by key
     (`key:api`), or against an item the factory already holds by its id.
5. **Show the person the dry run as one list.** For each plan, its title, its
   needs by title, its implementer and reviewer models, and where its plan and
   spec were read from; then the plan and spec digests the dry run answered,
   and any refusal with the field it belongs to. One message, one
   confirmation — not one message per plan, and not a summary that omits a
   refusal.
6. **Wait for the person's yes.** The yes is conversational. A dry run writes
   nothing, but the call after it does. Do not submit because the dry run came
   back clean.
7. **Submit the same call, without `dryRun`, under a new request id.** The
   request id is the submission's identity: a repeat of the same id replays
   the answer instead of writing the plans again, and a new id is a new
   submission. Send the sources, the needs and `expectedPlans` again, exactly
   as the dry run showed them, so what was confirmed is what is stored.
8. **Add a missed plan to the submission it belongs to.** Submit it with that
   submission's `submissionId`: the call's plans join the existing submission
   after its last member, and they keep the submission's own title and order.
   Never start a second submission for one feature.

Never send a plan or a spec inline when a source is possible. The inline
fields (`plans[].plan`, `plans[].spec`, the submission's `spec`) exist for
small text and for clients without a checkout; from a project conversation
they are the wrong tool, and a large inline submission is refused.

## What a submission does not do

Submitting writes drafts. Nothing runs until the drafts are approved:

- Do not approve as part of the submission. That is two things: a separate
  `factory_approve_and_queue` call, and `factory_submit_plans`' own
  `approve: {authority}` argument, which approves and queues every plan of the
  submission in the same call. Neither runs unless the person asked for the
  submission and the approval in one instruction. Authoring and approving are
  two decisions, and approval carries its own confirmation.
- A draft is reversible — it can be discarded — so the person's yes to
  authoring is enough for the draft, and it is not enough for the approval.

## Report the result

After the submission, tell the person what was stored: each plan's title and
its item id, the submission id, and any plan the call refused with the field
it names. A submission that was partially refused is not a success; say which
plans are missing.

## Red flags

- A plan body pasted into the call instead of a `planSource`.
- Submitting without a dry run, or submitting after a dry run the person never
  saw.
- "The dry run passed, so I submitted" — the dry run asks, the person
  answers.
- One call per plan instead of one submission for the set.
- A second submission for a plan that belongs to an existing one.
- Approving, or queueing, as part of the authoring.
- Reporting success for a submission whose refusals were not read.
