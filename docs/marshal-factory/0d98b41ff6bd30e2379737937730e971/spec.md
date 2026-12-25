# Checks can be read with a fine-grained GitHub token

## The problem

GitHub's fine-grained tokens can be limited to one repository, which makes them the
safer choice for a project. They have no permission for check results, though. On a
private repository GitHub answers "403 Resource not accessible by personal access
token" when Marshal asks for a commit's checks, and the work item stops. The only way
round it today is a classic token, which can reach every repository its owner can.

Most projects run their checks on GitHub Actions. A fine-grained token with read
access to Actions can read the same results as workflow jobs. A job has the same name,
number, state and link as the check GitHub makes for it.

## What changes

**R1. Actions is the second source.** When GitHub refuses the checks of a commit to a
personal access token, Marshal reads the commit's workflow runs and their jobs, and
uses those as its checks.

**R2. The same checks.** An item approved with checks named one way is satisfied by
either source. Nothing has to be approved again when a token changes.

**R3. Everywhere checks are read.** This covers a work item's checks, a check on the
target branch, the pull requests page, an agent's failed checks and what the project
setup proposes as required checks.

**R4. A check Actions cannot show stops the item.** If an item requires a check that
another app reports, and the token may not read checks, the item stops with GitHub's
own refusal. It never waits for a result it cannot see.

**R5. A token that can read neither is told so.** When Actions is refused too, the
item stops with a reason that names both: checks, and read access to Actions.

## What stays the same

- A token that can read checks is used as it is today, with no extra requests.
- Commit statuses are read as today, and need read access to commit statuses.
- Rate limits, outages and a missing repository are handled as today.
- GitHub Enterprise Server keeps its present behaviour, because its Actions app has a
  number of its own.

## Not included

- Any change to Forgejo or Gitea.
- Changing which token a project uses.
