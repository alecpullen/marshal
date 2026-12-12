# Factory manager 5: Author — Marshal's authoring flow

Factory: `key: factory-manager-5`, `needs: [factory-manager-4, factory-authoring-3, factory-authoring-5, factory-authoring-6]`, `notAlongside: []`.
The factory authoring items on strix are:
- plan 3 (dry runs): `2edba80488403fd999cf91ac885aad4a`;
- plan 5 (sources): `eee4f40c82987b0e292074260a965068`;
- plan 6 (submissions): `7c730c81a8949e7f8b186e4f68d7cf1a`.

Teach Marshal to author factory work without carrying the text: commit the
plans, dry-run a submission by reference, show the dry run, and submit only
after the person confirms. The flow is a built-in skill. The bridge also gets
one guard, so that a large inline submission from a built-in session is
pointed at the flow.

- **Design:** [factory-manager.md](../factory-manager.md), D7.
- **Authored against:** `main` at `60ed74a3`, plus authoring plans 3, 5 and 6
  (draft PR #306) and manager plan 4.
- **Executed as:** one commit per task, `factory-manager-5: task N — <title>`.

## Findings

1. **Built-in skills.**
   - They are Markdown files in `internal/skills/builtin/`, for example
     `marshal-writing-plans.md` and `marshal-sdd-plan-authoring.md`.
   - They load by name, and some autoload (`autoloadSkills`,
     `internal/app/runtime.go:2709`).
2. **Where a plan can be committed.**
   - A project conversation has the repository, and can commit and push a
     branch through its shell tools, under the session's approvals.
   - Marshal's coordinator conversation is host-local and has no checkout.
     It carries work into a project by the existing handoff
     (`coordinatorHandoffToolDefinitions`, `marshal_studio_tools.go`).
3. **Authoring tools after plans 3, 5 and 6.**
   - `factory_submit_plans` takes `dryRun`, `expectedPlans`, a per-plan
     `planSource` and `specSource`, a submission-level `specSource`, and
     `submissionId`.
   - Its dry run answers each plan's digest, resolved configuration, sources
     and refusal.
4. **Creating a draft is not user-direction gated.** `createDraft` is a plain
   capability. Only approval, acceptance, answering and (after plan 2) run
   controls take receipts.

## Decisions

1. **The skill.** `internal/skills/builtin/factory-authoring.md` states the
   flow, in this order:
   1. Write each plan, and the spec, as files under `docs/` in the project's
      checkout.
   2. Commit them on a branch, and push it.
   3. Call `factory_defaults` (authoring plan 4) when the configuration is
      unknown.
   4. Call `factory_submit_plans` with `dryRun: true`, `expectedPlans`, each
      plan as a `planSource`, and the spec as the submission's `specSource`.
   5. Show the person the dry run as one list: each plan's title, its needs by
      title, its implementer and reviewer models, its sources with short
      commits, and any refusal with its field.
   6. Wait for the person's yes.
   7. Submit the same call without `dryRun`, under a new request id.
   8. To add a missed plan, submit it with `submissionId`, never as a new
      submission.
   - Never send a plan or spec inline when a source is possible.
2. **Marshal's coordinator conversation hands authoring off.** The skill
   tells a coordinator conversation to hand the authoring to the project's
   agent, through the existing handoff, naming the plans to write and the
   needs. A coordinator session has no checkout to commit from.
3. **The skill loads where it is needed.** It is listed for loading by name,
   and its description says when to load it: "submitting plans to the
   factory". It does not autoload, which keeps every session's prompt
   unchanged.
4. **The bridge's guard.** A built-in session's `factory_submit_plans` with no
   sources, whose inline plans and specs together exceed 64 KiB, is refused
   as input: field `plans`, reason "submit plans by reference
   (planSource/specSource) from a pushed branch; inline text this large is
   refused for built-in sessions".
   - External clients are not affected.
   - Nothing else about the call changes.
5. **The person's confirmation.** The person's yes is conversational. Creating
   drafts is reversible (discard), and nothing runs until approval, which keeps
   its receipt. The skill must not call `factory_approve_and_queue` in the same
   step as the submission unless the person asked for both.

## Non-goals

- A new confirmation mechanism for drafts.
- Approving as part of authoring.

## Contracts

```go
// web/bridge/mcp_factory_tools.go
const factoryBuiltinInlineLimit = 64 << 10
```

```text
internal/skills/builtin/factory-authoring.md   (new; front matter in the style of its neighbours)
```

## Task 1: The skill

**Files:**
- `internal/skills/builtin/factory-authoring.md`
- the builtin skill index test, if one lists them

**Steps:** write decisions 1–3 and 5 as the skill, in the voice of
`marshal-writing-plans.md`.

**Tests:**
- The skills package's test that every builtin skill parses and has a
  description passes.
- Add `TestFactoryAuthoringSkillNamesTheFlow`, which checks that the skill
  names `dryRun`, `expectedPlans`, `planSource`, `specSource` and
  `submissionId`.

**Verify:** `go test ./internal/skills/...` passes.

## Task 2: The bridge's guard

**Files:**
- `web/bridge/mcp_factory_tools.go`
- tests

**Steps:** apply decision 4.

**Tests:**
- `TestBuiltinLargeInlineSubmissionIsRefused`.
- `TestBuiltinSubmissionBySourceIsAccepted`.
- `TestExternalLargeInlineSubmissionIsUnchanged`.

**Verify:** `go test ./web/bridge -run Submission` passes.

## Final verification

- `go vet ./...` is clean.
- `scripts/test.sh` passes for the touched packages.
- **By hand on a development daemon:** in a project conversation, ask Marshal
  to submit two small plans with a need between them. Check that it commits,
  dry-runs, shows the list, waits, and submits by reference.

**Needs a Mac:** nothing.
