## Findings

**Marshal's factory access**

1. **Marshal's factory authority cannot be seen or set.** *(read)* The bridge
   stores, per project, a default of what Marshal's built-in session may do in
   the factory: read, create a draft, edit a draft, answer a question, approve
   and queue, and an approval authority of `none`, `user_directed` or
   `standing`. It also stores a per-session override (`web/bridge/client.go`,
   `MarshalFactoryAccess`). The default is read only. The Studio has no route
   call and no screen. A person who wants Marshal to hand plans to the factory
   has no way to allow it.
2. **The view is not in the contract.** *(read)* `MarshalAccessView` and
   `MarshalAccessLayer` are declared in `web/bridge/http.go`, so the Dart client
   has no type for them.
3. **The Studio does not know a project's id.** *(read)* The access routes are
   keyed by the daemon's opaque project id (`Workspace.ProjectID`), never a
   path. `ProjectStatus`, which `GET /api/projects` lists, carries only the
   root.
4. **A write names the version it read.** *(read)* `PUT
   /api/marshal/access/default` takes `{projectId, access, version}` and answers
   409 when the version is stale. Every field is a pointer: unset inherits, and
   an explicit false denies.

**One host, one project**

5. **The Overview's activity and spend read the first host.** *(read)*
   `main.dart` passes `readAudit` and `readUsage` as
   `hosts.hosts.first.client…`, whatever the switcher's scope. With two hosts,
   the activity feed and the spend rail describe one of them, and the screen
   does not say which.
6. **Library's Memory shows the first project.** *(read)* `_projectFor(host)`
   answers `projects.first.root`. The tab has no way to choose another project,
   and does not name the one it shows.