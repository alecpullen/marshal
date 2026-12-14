# Recorded Gitea 1.26 API shapes

One file per endpoint the factory's Gitea forge reads or writes, in the shape
Gitea 1.26.4 documents in its published API description (`swagger.v1.json`) and
serves from `/api/v1`. The Go tests under `web/bridge` serve these shapes from
an in-memory `httptest` fake (`forge_gitea_factory_test.go`), so a change to the
fields the forge reads shows up as a changed shape here first.

Every value is a placeholder. There is no personal data in these files: the
owner, the repository, the actor and the commit hashes are invented, and the
host is `code.example.com`.

| File | Endpoint | Fields the factory reads |
| --- | --- | --- |
| `pull_request.json` | `GET /repos/{owner}/{repo}/pulls/{index}` | `id` (the forge identity), `number`, `state`, `merged`, `draft`, `mergeable`, `head.ref`/`head.sha`, `base.ref`/`base.sha`, `html_url` |
| `pull_request_list.json` | `GET /repos/{owner}/{repo}/pulls` | the same, one array of pull requests |
| `commit_statuses.json` | `GET /repos/{owner}/{repo}/commits/{ref}/statuses` | `id`, `status`, `context`, `description`, `target_url`, `created_at` |
| `action_workflow_runs.json` | `GET /repos/{owner}/{repo}/actions/runs?head_sha=` | `total_count`, `workflow_runs[].id`/`head_sha`/`status`/`conclusion`/`html_url` |
| `action_workflow_jobs.json` | `GET /repos/{owner}/{repo}/actions/runs/{run}/jobs` | `total_count`, `jobs[].id`/`name`/`head_sha`/`status`/`conclusion`/`html_url` |
| `merge_response.json` | `POST /repos/{owner}/{repo}/pulls/{index}/merge` | `merged`, `message` |

Two Gitea details the shapes do not show, because they are behaviour rather
than fields:

- **Drafts are a title prefix.** There is no writable draft flag; `draft` on the
  pull request is read-only and Gitea derives it from a work-in-progress title
  prefix, `WIP:` and `[WIP]` by default. The fake derives it the same way, and
  the forge reads the pull request back after writing the title.
- **`mergeable` is a boolean, not a tri-state.** A `false` is either "this
  conflicts" or "the server has not computed it yet", and the API cannot say
  which. The factory resolves a `false` with a trial merge in its own checkout
  (`factoryGit.ConfirmsConflict`); the recorded shape therefore carries only
  `true`/`false`.

The commit status **context** form (which names the workflow, the job and the
event) is the one thing here that is provisional: design finding 4 says to
confirm it on a live run before writing it into a fixture, and that run (plan 2
task 6) has not happened, so nothing in this directory should be read as
captured from a live instance. `commit_statuses.json` holds a plausible
`Workflow / job (event)` context rather than a recorded one.

The forge therefore assumes no format: it splits a context on `/`, drops a
trailing parenthetical, and matches a job whose own name equals a whole part of
the context (`giteaJobForStatus`). It does not match a job whose name is merely
a substring of the context, and it does not fall back to a job that succeeded
when the status reports a failure — either would present another job's log as
this failure's evidence. When no failed job matches, the check says in as many
words that the log was unavailable.
