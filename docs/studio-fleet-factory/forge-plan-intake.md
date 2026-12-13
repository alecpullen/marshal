# Import a plan pull request into Factory

A cloud agent can open a draft PR while Studio stays on a private network. Marshal already reads GitHub from inside that network. Use the project's Automations → Bots settings to opt into discovery. An operator sees the source and dependencies, chooses **Import drafts**, reviews the resulting Factory items and decides when to approve them. No incoming connection is required.

## Proposed first release

1. Configure one GitHub repository per participating project, a required label (suggest `marshal-plans`) and an allowed author list. Match open PRs including drafts from the same repository into its default branch. A label signals intent. It grants no execution privileges.
2. Poll through the existing forge integration even if the review bot uses webhooks. Display matching candidates with author, PR link, head commit, plan titles, dependencies, spec path and any blocking error. Recheck the selection on import. Closing a PR removes the candidate and leaves imported work intact.
3. Accept a documentation-only change containing one or more new `docs/**/plans/*-plan.md` files and optionally one shared Markdown spec elsewhere under `docs/`. Include the spec text with each draft so workers can use it before the PR merges. Treat all supplied text as untrusted. Only local project settings determine the target and execution configuration.
4. Derive run order from keys and dependencies. Prose in the PR description helps a person review the order. It cannot override the graph. Keep independent plans independent. Import one immutable submission per selected revision, with separate approval through Factory.

## Example

A draft PR adds a shared design and two plans. The rendering plan appears first alphabetically and starts with

```yaml
---
key: rendering
needs:
  - key: updates
---
```

The other plan declares `key: updates` and `needs: []`. Preview lists updates first. Import produces two drafts with the rendering item depending on the updates item ID. Repeat the import after a lost response and both IDs stay the same. A later push requires a new preview and explicit confirmation of a separate submission.

## Later option · Authenticated HTTPS for MCP

Consider this separately if agents need interactive reads or direct draft creation. A dedicated HTTPS host could route only the exact POST /mcp endpoint through an authenticated gateway to a private bridge. Keep the Studio UI, general API, daemon socket and other routes unreachable. Enabling this must be an explicit deployment choice.

Require an authenticated edge identity and preserve Marshal's own per-client bearer authentication and project grants. Check whether the target cloud client can supply both credentials independently before choosing a gateway. Start with read and createDraft for one project. Keep approval and queue permissions disabled. Restrict the upstream to the gateway, enforce TLS, limit request sizes and rates, and log request IDs and outcomes without credentials or plan bodies.

Before deployment, demonstrate that unauthenticated requests, revoked clients, cross-project submissions, approval attempts and unrelated routes fail. Confirm an authorized client can initialize MCP, list tools and create one draft. Verify disabling the gateway immediately restores private-only access. No gateway installation, DNS change or credential provisioning belongs to the PR import plan.
