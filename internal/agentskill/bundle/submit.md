# Submitting plans

A submission stores drafts. Nothing runs until a person approves them in the Studio.

1. **Commit the spec and the plans on a branch.** Tell the person the branch's name and that you will push it. Push it
   when they agree. Do not put them on the default branch.
2. **Call `factory_defaults`** for the project. State only the fields it lists as required. Leave models to the
   project's defaults unless the person named one. Use only repository ids and models it lists. Native is
   `config.native: true`, never a workspace name in `config.workspace`.
3. **Call `factory_submit_plans` with `dryRun: true`.** Send:
   - `specSource` once for the submission, and a `planSource` for each plan, each with the full commit id as `ref`;
   - `expectedPlans`, the number of plans you mean to send;
   - each plan's `key`, `title`, `needs` and `notAlongside`. Another plan of this call is `key:<key>`; an existing
     item is its id;
   - each plan's `brief`: the problem, what changes, what the person will notice, what is left out and the main risk,
     in plain words and without file names. List as decisions what you chose without asking.
4. **Gate 3: show the dry run as one list.** For each plan give its title, what it needs, its models, and the file it
   was read from. Show every refusal and what it is about. Ask for a yes.
5. **Submit the same call without `dryRun`,** with a new `requestId`. If the answer is lost, send the same id again:
   it answers what was stored and does not submit twice.
6. **Report** each draft's title and link, any refusal, and that they are waiting for approval in the Studio.

A plan you missed joins the same submission through its `submissionId`. Change a draft that is not yet approved with
`factory_update_draft`. Do not submit it again.

Send a plan's text in the call only when the factory cannot read a branch of the repository. Never shorten a plan to
make it fit.

Submitting is where you stop. Do not approve, and do not offer to watch the work.
