# Factory authoring 2: refusals that say why, and dry runs — feature specification

Date: 2026-12-12
Status: specification. Plans to follow.
Authored against `main` at `64aeb565`.

One of four factory-authoring specifications. [Spec 1](factory-authoring-1-discard-spec.md)
explains the set and the 2026-12-12 session that prompted it.

## 1. Why

**A refusal that hides its reason.**

- The first `factory_submit_plans` of 2026-12-12 came back as
  `configuration unsupported`, and nothing more.
- The bridge knew the reason: "explicit implementer model required"
  (`factoryValidateRoutes`). The HTTP route returns it in `error`, but the MCP
  tool replaces every configuration refusal with that one fixed message
  (`factoryFailureOf`).
- Finding the reason meant reading `factory_routing.go`.
- Invalid input is flattened the same way, to `invalid request`. That hides,
  for example, "plan/spec exceed 1 MiB" and "requestId, title, plan and
  repository required".

**No way to try a call before it writes.**

- The only way to learn whether a draft would be accepted was to create it.
- When the call was wrong in a way the bridge could not see, as both botched
  submissions were (a placeholder in place of the spec), a draft was written
  anyway. Because of spec 1's gap, that draft could not be removed.

**The flattening had a reason.** The comment on `factoryFailureOf` says refusal
text "may name fields or state", so it is not passed through. Conflicts already
solved this safely: `factoryConflictReason` passes through text the journal
composed itself. This spec does the same for configuration and input refusals.

## 2. Outcome and scope

**The outcome:**

- Every refusal a factory tool or route gives names its reason and, where there
  is one, the field at fault, in words the bridge itself wrote.
- A create, update or submission can be run as a dry run. It checks everything
  the real call would check, answers what the real call would store, and
  writes nothing.
- A submission can state how many plans it holds, and is refused when the
  count is wrong.

**Not in scope:**

- Changing which configurations are accepted.
- Retrying or repairing a refused call on the caller's behalf.
- Batch validation of items that already exist.

## 3. Decisions

### D1. Typed refusals with bridge-composed reasons

- Two error types join the existing sentinels:
  - a configuration refusal, which wraps `errFactoryConfig`;
  - an input refusal, which wraps the input sentinel.
- Each carries a `field` (a JSON path into the request, such as
  `config.implementerRouting`, `plans[2].spec` or `plan`) and a `reason`
  composed only from bridge-owned words and values the caller sent.
- **Underlying errors stay out of the reason.** An error from git, from the
  workspace resolver or from the credential store is logged with the item's
  request id, and the reason says only what failed: "workspace image
  unavailable". The plain `%v` of such an error never reaches a client, because
  it can carry paths, remote output or credential names.
- **Every refusal the factory's create path can give gets a reason:**
  - normalisation (`factoryNormalize`);
  - default resolution (`factoryResolveDefaults`);
  - preflight (`factoryAPI.preflight`);
  - route validation (`factoryValidateRoutes`);
  - the submission shape check (`factoryCheckSubmissionShape`);
  - edge checks.
- The existing messages are kept as the reasons wherever they are already
  bridge-composed, which most are. Messages that wrap an underlying error get a
  fixed reason in its place.
- A refusal with no typed reason keeps today's fixed message. That is the safe
  default for an error nobody classified.

### D2. Both surfaces carry the reason and field

- **HTTP:**
  - the error body gains `reason` and `field` for the 400 and 422 answers, as
    the 409 answer already carries `reason`;
  - `error` stays as it is, for older clients.
- **MCP:**
  - the failure keeps its `code`;
  - its `message` becomes "configuration unsupported: {reason}" or "invalid
    request: {reason}";
  - the failure gains a `field` member.
  - Conflicts already work this way.
- **The Studio:** its create and handoff sheets show the reason under the field
  it names, where the sheet has that field, and in the sheet's `Notice`
  otherwise.

### D3. `dryRun` on create, update and submit

- `factory_create_draft`, `factory_update_draft` and `factory_submit_plans`
  gain `dryRun: true`, as does `POST /api/factory/items` (and the replace route
  behind update) through the query `?dryRun=1`.
- **What a dry run does:**
  - it runs the whole path up to, and not including, the journal append:
    capability and authority checks, normalisation, default resolution,
    preflight, edge resolution against the journal, the submission's shape,
    and the import limit;
  - it answers what would be stored: the resolved configuration of each item,
    each field with its source (§D4), and the edges as ids, with a key edge as
    `key:<key>` (new in this call).
- **What a dry run does not do:**
  - it writes nothing;
  - it does not record its request id, so the same id can be sent again for
    real;
  - it does not start a backlog entry;
  - it does not replay. A dry run whose request id already created something
    says so ("request id already used by item {id}") instead of returning the
    item.
- **A dry run of a submission checks every plan.** It answers each plan's
  refusal, not just the first, so one dry run lists everything to fix. Shape
  errors that make the plan list unreadable are still answered alone.
- **Capabilities:** a dry run needs the same capability as the real call. It
  can reveal whether a repository, workspace or model is usable, and that is
  the same information the real call reveals.

### D4. What a dry run's answer shows

For each item, the answer gives:

- the title, and the plan and spec as their **byte counts and SHA-256
  digests**, not their text. The caller sent the text, and the digest lets it
  check that the text it meant is the text that arrived;
- the resolved configuration, each inheritable field with its source:
  `request`, `projectFactoryDefaults`, `projectAgentDefaults`, or `unset`;
- the edges, as above;
- the refusal, if any, as in D1.

The real (not dry-run) create and submit answers gain the same per-item byte
counts and digests, so a client can check what it stored without a second read.

### D5. `expectedPlans` on a submission

- `factory_submit_plans` takes an optional `expectedPlans`, a count.
- When it is given and the call's `plans` has a different length, the call is
  refused before anything else: "the submission names {n} plans and expected
  {m}". Nothing is written.
- The tool's description recommends it.

**Why a count is enough.** The 2026-12-12 failures were cut down to one plan,
and both would have been refused. A placeholder in place of a long spec is
caught by D4's byte counts, and avoided entirely by
[spec 4](factory-authoring-4-sources-and-submissions-spec.md)'s references.

## 4. Contract changes

- The factory error body gains optional `reason` and `field`.
- `FactoryDryRunResult` holds, per item: the key (for a submission), the title,
  `planBytes`, `planSha256`, `specBytes`, `specSha256`, the resolved
  configuration with a `sources` map from field to source, the edges and an
  optional refusal.
- `FactoryCreate` and the submission arguments gain nothing stored: `dryRun`
  and `expectedPlans` are request options. They are kept out of the replay
  identity, so a repeat of a real call with or without them matches.

## 5. Acceptance

**Error classification.**

- A table test runs each refusal the create path can give, through both HTTP
  and MCP.
- It asserts the code, the reason and the field, and that no reason contains
  a path from the test's temporary directory, a credential reference or a
  subprocess's output.
- A mutation check: reverting one refusal to the bare sentinel fails the test.

**Dry runs.**

- A dry run of a valid create, update and submission answers the resolved
  values and writes nothing: the journal's bytes are unchanged, and the
  backlog store is untouched.
- Its request id can then be used for real.
- A dry run of a submission with three bad plans names all three.

**Sources.** A field filled from project factory defaults, one filled from
project agent defaults, and one the request set are each reported with the
right source.

**`expectedPlans`.** A mismatch writes nothing; a match behaves exactly as
today.

**Digests.** The digests in a real create's answer equal the SHA-256 of the
stored plan and spec.

**The Studio.** The create sheet shows a field's reason under that field.
