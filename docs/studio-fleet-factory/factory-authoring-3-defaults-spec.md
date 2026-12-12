# Factory authoring 3: what a draft inherits, `factory_defaults` — feature specification

Date: 2026-12-12
Status: specification. Plans to follow.
Authored against `main` at `64aeb565`.

One of four factory-authoring specifications. [Spec 1](factory-authoring-1-discard-spec.md)
explains the set.

## 1. Why

**A client cannot see what a draft will inherit.** A draft's configuration is
the request's values laid over two layers of the project's defaults
(`factoryResolveDefaults`, and the
[project factory defaults spec](project-factory-defaults-spec.md)):

1. the project's factory defaults;
2. the project's agent defaults, which supply only the workspace and the two
   routes.

An MCP client can read none of this:

- `factory_projects` lists project ids and capabilities.
- `factory_get` shows one item's stored configuration.
- Nothing shows the defaults, or which fields have no default and so must be
  sent.

**On 2026-12-12 that cost a refused call and a workaround.**

- The strix project had no default route for either role, so every create
  needed an explicit model. The bridge said only "configuration unsupported"
  (spec 2).
- The workaround was to copy the models from another item, but older items
  store their routes in the preset era's `profile`/`overrides` shape. That is
  not the `{model, thinking}` shape the tools take now, so the copy had to be
  translated by hand.

**And nothing lists the models a draft may name.** A client could only guess.
The bridge validates a route against the model configuration it reads from the
control session (`config/get`): providers with keys, and their discovered
models and thinking levels.

## 2. Outcome and scope

**The outcome:**

- A new MCP tool, `factory_defaults`, and the HTTP route behind it answer, for
  one project:
  - each inheritable field's effective value and where it comes from;
  - the fields with no default, which a draft must state;
  - the repositories this client may target;
  - the models a route may name;
  - the settings version an approval checks against.
- `factory_get` also answers each route in the current shape, so a route read
  from an older item can be sent again as it is.

**Not in scope:**

- Writing defaults from MCP. The Studio's project settings edit them, as today.
- A model catalogue beyond what the bridge already validates against.
- Prices or limits per model.

## 3. Decisions

### D1. One function answers both surfaces

- The tool and the route call one bridge function.
- It reads one snapshot of the project's settings, as
  `factoryResolveDefaults` does, and returns:

| Member | Meaning |
|---|---|
| `fields` | Every inheritable factory field: targetBranch, workspace, hostId, the two routes, reviewerInstructions, expectedChecks, maxRounds, ciPollSeconds, ciWaitSeconds and the two subagent overrides. Each has its effective `value` and its `source` (`projectFactoryDefaults`, `projectAgentDefaults` or `unset`), the same vocabulary as spec 2's dry run. |
| `required` | The fields a draft must state because nothing fills them. Each comes with the sentence a refusal would give, such as "no default implementer model; name one in config.implementerRouting". |
| `repositories` | The repositories the project's intake names and this client's grant allows (`repoId`, the forge, the default target branch), and the project's intake repository, if it has one. |
| `models` | Each provider that has a key, with its discovered models and each model's thinking levels: the same data `factoryValidateRoutes` checks a route against. Each entry is written as the canonical `<provider>/<model>` reference a route takes. |
| `settingsVersion` | The value `GET /api/factory/settings-version` answers, so a client that later approves with it is checked against the same defaults it read. |

- **Defaults that fail validation.** A stored default that does not validate
  (the case `factoryResolveDefaults` already guards against) is answered with
  its `source` and a `problem` sentence. It is not given as a value a draft can
  rely on.

### D2. The surfaces

- **MCP:** `factory_defaults`, with input `projectId`. It needs the `read`
  capability, the same as `factory_get`.
- **HTTP:** `GET /api/factory/defaults?projectRoot=`.
- **The Studio:** the create sheet and the handoff sheet already show inherited
  values. Each reads the route in place of its own composition where it
  composes one now, so the Studio and MCP cannot disagree. Where a sheet
  already reads the same data correctly, the plan may leave it as it is.

### D3. `factory_get` answers routes in the current shape

- `factory_get` and `GET /api/factory/items/{id}` gain `effectiveRouting`.
- It holds the implementer's and the reviewer's route in the
  `{model, thinking}` shape, resolved from whatever shape the item stored. The
  preset era stored `{"profile": "single", "overrides": {"implementer":
  "<provider>/<model>"}}`, keyed by role (seen on strix's older items), or a
  bare `{"profile": …}`:
  - **a route with a model:** returned as it is;
  - **a preset-era route whose `overrides` names this role:** that model;
  - **a preset-era route with no override for this role:** the configuration's
    current default model, which is what `factoryValidateRoutes` checks such a
    route against. An approval froze only the route, not the model it resolved
    to, so nothing better is on record.
  - Either preset-era case is marked `resolvedFrom: "profile"`.
- The stored `config` keeps its bytes. Approvals and replays are untouched.

### D4. The tool descriptions point at it

- The descriptions of `factory_create_draft` and `factory_submit_plans` gain one
  sentence: "Call factory_defaults first to see which fields this project
  fills and which you must send."
- `factory_projects` keeps its answer, and its description names
  `factory_defaults` for the rest.

## 4. Contract changes

- `FactoryDefaultsView`, holding `fields`, `required`, `repositories`, `models`
  and `settingsVersion`. Its field and source vocabulary is shared with spec 2's
  dry-run result. Whichever plan lands first defines the vocabulary, and the
  other reuses it.
- `effectiveRouting` on the item view, which is optional and added on read,
  never journalled.
- `contract.g.dart` is regenerated.

## 5. Acceptance

**Defaults.**

- A project with factory defaults, one with only agent defaults, and one with
  neither each answer the right values, sources and required fields.
- A field the request would have had to send is listed in `required`, and the
  dry run (spec 2) refuses a create that omits it with the same sentence.

**Models.**

- `models` lists only providers with keys.
- A route named from the list passes `factoryValidateRoutes`, and one not in
  the list is refused.
- A test owns its control session's `config/get` answer. No real provider
  is read.

**`effectiveRouting`.**

- A preset-era item, and a current one, each answer `effectiveRouting` in the
  current shape.
- Sending that route back on a new create passes preflight.
- The stored item's bytes are unchanged.

**Authorisation.** A client without `read` on the project is refused, and the
repositories listed are exactly those its grant allows.

**The Studio.** Where a sheet moves to the route, its fixtures in
`app/test/support/screens.dart` are updated and the enforcement suite passes.
