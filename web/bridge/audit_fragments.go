package bridge

// The fragments a record's summary is made of (who-did-what D7): the record's
// verb and what it acts on, as a sentence that follows the actor
// ("changed the factory's host settings").
//
// One table, beside the routes, keyed by route template. The factory command
// route names one fragment per command kind — the words the Studio's table
// already has, so the screen does not change for them — and /mcp names one per
// state-changing tool. A route added without an entry here fails
// TestEveryRecordedRouteHasAFragment.

// auditFragment is one route's wording: the fragment for the route itself, and,
// for the factory command route and /mcp, one per kind and one per tool.
type auditFragment struct {
	// Fragment is the words for the route itself.
	Fragment string
	// ByKind is the fragment per factory command kind, for the command route.
	ByKind map[string]string
	// ByTool is the fragment per state-changing MCP tool, for /mcp.
	ByTool map[string]string
}

// auditFragments is the one table of fragments. Every pattern this package
// registers whose method is recorded (auditRecordsMethod) has an entry, keyed by
// the route template the record carries ("POST /api/clients").
var auditFragments = map[string]auditFragment{
	// Factory commands: the Studio's own words, one per command kind.
	"POST /api/factory/items/{id}/commands": {
		Fragment: "changed",
		ByKind: map[string]string{
			"approve":                    "approved",
			"answer":                     "answered an ask on",
			"accept":                     "accepted",
			"merge_pr":                   "merged",
			"merge_and_complete":         "merged and completed",
			"complete":                   "completed",
			"reopen":                     "reopened",
			"discard":                    "discarded",
			"stop":                       "stopped work on",
			"resume":                     "resumed work on",
			"close":                      "closed",
			"retry":                      "retried",
			"reconcile":                  "reconciled",
			"drop_need":                  "dropped a need from",
			"adopt_head":                 "adopted a new head for",
			"soft_start":                 "started on the current head of",
			"delivery_choice":            "chose a delivery for",
			"recover":                    "recovered",
			"stop_worker":                "stopped a worker on",
			"set_route":                  "changed the route of",
			"hold":                       "held",
			"extend_hold":                "extended the hold on",
			"release_hold":               "released",
			"take_over":                  "took over",
			"move":                       "moved",
			"rank":                       "reordered",
			"set_priority":               "changed the priority of",
			"set_review":                 "changed the review choice of",
			"change_decision":            "changed a decision of",
			"set_crew":                   "changed who works on",
			"set_edges":                  "changed the dependencies of",
			"link_pr":                    "linked a pull request to",
			"refresh_pr_evidence":        "refreshed the pull request evidence of",
			"revision_propose":           "proposed a revision of",
			"revision_supersede":         "superseded a revision of",
			"revision_reject":            "rejected a revision of",
			"revision_assess_request":    "asked for an assessment of",
			"revision_assess_claim":      "claimed an assessment of",
			"revision_assess_result":     "recorded an assessment of",
			"revision_assess_retry":      "retried an assessment of",
			"revision_authorize":         "authorized a revision of",
			"revision_delivery_choice":   "chose a delivery for",
			"revision_follow_up_confirm": "confirmed the follow-up of",
		},
	},
	// The MCP endpoint: one fragment per state-changing tool (D7). A
	// read-only tool and a dry run record nothing, so they name none.
	"POST /mcp": {
		ByTool: map[string]string{
			"spawn":                     "submitted a task to the fleet",
			"send":                      "sent a message to an agent",
			"cancel":                    "cancelled an agent",
			"coordinator_assign":        "dispatched a coordinated task",
			"marshal_handoff":           "handed work to Marshal",
			"marshal_commit":            "recorded what Marshal is watching",
			"marshal_decide":            "asked the person a question",
			"factory_create_draft":      "created a draft",
			"factory_update_draft":      "edited a draft",
			"factory_approve_and_queue": "approved and queued work",
			"factory_answer_question":   "answered an ask on",
			"factory_accept":            "accepted a plan",
			"factory_submit_plans":      "submitted plans",
			"factory_revision_claim":    "claimed a revision",
			"factory_revision_assess":   "assessed a revision",
			"factory_backlog_add":       "filed a finding",
			"factory_backlog_update":    "changed a finding",
			"factory_rank":              "reordered work",
			"factory_set_edges":         "changed the dependencies of work",
			"factory_set_priority":      "changed the priority of work",
			"factory_discard":           "discarded work",
			"factory_act":               "acted on an item",
			"factory_merge":             "merged work",
			"factory_complete":          "completed work",
		},
	},

	// The factory.
	"POST /api/factory/discard":                     {Fragment: "discarded work on"},
	"POST /api/factory/items":                       {Fragment: "added a work item"},
	"POST /api/factory/items/{id}/sources/refresh":  {Fragment: "refreshed the sources of a work item"},
	"POST /api/factory/backlog":                     {Fragment: "filed a finding"},
	"PUT /api/factory/backlog/{id}":                 {Fragment: "changed a finding"},
	"DELETE /api/factory/backlog/{id}":              {Fragment: "removed a finding"},
	"POST /api/factory/backlog/{id}/start":          {Fragment: "started work from a finding"},
	"POST /api/factory/backlog/notes/close":         {Fragment: "closed findings"},
	"POST /api/factory/backlog/notes/keep":          {Fragment: "kept review notes"},
	"POST /api/factory/working-drafts":              {Fragment: "saved a working draft"},
	"PUT /api/factory/working-drafts/{id}":          {Fragment: "edited a working draft"},
	"DELETE /api/factory/working-drafts/{id}":       {Fragment: "removed a working draft"},
	"POST /api/factory/working-drafts/{id}/convert": {Fragment: "started work from a working draft"},
	"POST /api/factory/merge-stack":                 {Fragment: "merged a stack of work items"},
	"POST /api/factory/merge-stack/{id}/stop":       {Fragment: "stopped a stack merge"},
	"POST /api/factory/priority":                    {Fragment: "changed the priority of a work item"},
	"PUT /api/factory/host-settings":                {Fragment: "changed the factory's host settings"},
	"POST /api/factory/routes":                      {Fragment: "changed the model routes of work in flight"},
	"POST /api/factory/pause":                       {Fragment: "paused the factory"},
	"POST /api/factory/resume":                      {Fragment: "resumed the factory"},

	// Models: a person's choice about today's share of a provider's plan.
	"POST /api/models/usage/share": {Fragment: "changed today's share of a provider"},

	// Hosts and the daemon.
	"POST /api/hosts":                  {Fragment: "added a host"},
	"DELETE /api/hosts/{name}":         {Fragment: "removed a host"},
	"POST /api/hosts/{name}/rebind":    {Fragment: "rebound a host"},
	"POST /api/work/resolve":           {Fragment: "resolved a work reference"},
	"POST /api/daemon/update/start":    {Fragment: "started a daemon update"},
	"POST /api/daemon/update/withdraw": {Fragment: "withdrew a daemon update"},
	"POST /api/daemon/update/yield":    {Fragment: "yielded a drain"},
	"POST /api/prune":                  {Fragment: "pruned the disk"},
	// Threads (threads.go, plan 1).
	"POST /api/threads":                              {Fragment: "started a thread"},
	"POST /api/threads/{id}/messages":                {Fragment: "sent a message to a thread"},
	"POST /api/threads/{id}/questions/{set}/answers": {Fragment: "answered a thread's questions"},
	"POST /api/threads/{id}/resend":                  {Fragment: "sent a thread's failed message again"},
	"PATCH /api/threads/{id}":                        {Fragment: "renamed a thread"},
	"POST /api/threads/{id}/open":                    {Fragment: "opened a thread"},
	"POST /api/threads/{id}/close":                   {Fragment: "closed a thread"},
	"DELETE /api/threads/{id}":                       {Fragment: "deleted a thread"},
	"POST /api/threads/{id}/ready/{card}/press": {
		Fragment: "started a thread's plans",
		ByKind: map[string]string{
			"start":  "started a thread's plans",
			"drafts": "submitted a thread's plans as drafts",
		},
	},
	"POST /api/threads/{id}/ready/{card}/crew":  {Fragment: "chose who works on a thread's plan"},
	"POST /api/threads/{id}/ready/{card}/close": {Fragment: "closed a thread's card"},
	"POST /api/issue-plans":                     {Fragment: "asked for a plan of an issue"},
	"POST /api/issue-plans/drop":                {Fragment: "dropped an issue's plan"},
	// The host forward route is one subtree pattern with no method: a
	// forwarded request is recorded under the method it arrived with.
	"POST /api/hosts/":   {Fragment: "forwarded a change to a host"},
	"PUT /api/hosts/":    {Fragment: "forwarded a change to a host"},
	"PATCH /api/hosts/":  {Fragment: "forwarded a change to a host"},
	"DELETE /api/hosts/": {Fragment: "forwarded a change to a host"},

	// Projects, sessions and agents.
	"POST /api/projects":                                        {Fragment: "added a project"},
	"DELETE /api/projects":                                      {Fragment: "removed a project"},
	"POST /api/projects/new":                                    {Fragment: "created a project"},
	"POST /api/projects/trust":                                  {Fragment: "trusted a project"},
	"POST /api/projects/images":                                 {Fragment: "uploaded an image to a project"},
	"POST /api/projects/recall":                                 {Fragment: "searched a project's past conversations"},
	"POST /api/projects/recall/context":                         {Fragment: "inspected an earlier turn in a project"},
	"POST /api/projects/friction":                               {Fragment: "reviewed a project's harness friction"},
	"POST /api/projects/friction/example":                       {Fragment: "inspected a project's friction example"},
	"PUT /api/projects/settings":                                {Fragment: "changed a project's settings"},
	"POST /api/sessions":                                        {Fragment: "started a session"},
	"POST /api/sessions/{id}/prompt":                            {Fragment: "sent a prompt to a session"},
	"POST /api/sessions/{id}/cancel":                            {Fragment: "cancelled a session"},
	"POST /api/sessions/{id}/steer":                             {Fragment: "steered a session"},
	"POST /api/sessions/{id}/mode":                              {Fragment: "changed the mode of a session"},
	"POST /api/sessions/{id}/agent-options":                     {Fragment: "changed an agent option of a session"},
	"DELETE /api/sessions/{id}":                                 {Fragment: "deleted a session"},
	"POST /api/sessions/{id}/load":                              {Fragment: "loaded a session"},
	"POST /api/sessions/{id}/commands/{name}":                   {Fragment: "ran a command in a session"},
	"PATCH /api/sessions/{id}/access":                           {Fragment: "changed who may use a session"},
	"POST /api/sessions/{id}/subagents/{subagentId}/steer":      {Fragment: "steered a subagent"},
	"POST /api/sessions/{id}/subagents/{subagentId}/cancel":     {Fragment: "cancelled a subagent"},
	"POST /api/sessions/{id}/recall/context":                    {Fragment: "inspected an earlier turn in a session"},
	"POST /api/sessions/{id}/recall/quote":                      {Fragment: "quoted earlier turns into a session's draft"},
	"POST /api/agents":                                          {Fragment: "started an agent"},
	"POST /api/agents/{id}/merge":                               {Fragment: "merged an agent"},
	"POST /api/agents/{id}/discard":                             {Fragment: "discarded an agent"},
	"POST /api/agents/{id}/pause":                               {Fragment: "paused an agent"},
	"POST /api/agents/{id}/resume":                              {Fragment: "resumed an agent"},
	"POST /api/agents/{id}/hold":                                {Fragment: "held an agent"},
	"POST /api/agents/{id}/exit":                                {Fragment: "exited an agent"},
	"POST /api/agents/{id}/verify":                              {Fragment: "verified an agent"},
	"POST /api/agents/{id}/hooks":                               {Fragment: "managed agent hooks"},
	"POST /api/agents/{id}/budget/override":                     {Fragment: "overrode a budget"},
	"POST /api/agents/{id}/plan/snapshots":                      {Fragment: "froze a plan for an agent"},
	"POST /api/agents/{id}/plan/snapshots/{snapshotId}/handoff": {Fragment: "handed a plan to the factory"},
	"POST /api/agents/{id}/preview/{port}":                      {Fragment: "opened a preview for an agent"},
	"POST /api/agents/{id}/review/comments":                     {Fragment: "added a review comment to an agent"},
	"POST /api/agents/{id}/review/comments/{cid}/resolve":       {Fragment: "resolved a review comment on an agent"},
	"POST /api/agents/{id}/terminal":                            {Fragment: "opened a terminal for an agent"},
	"POST /api/agents/{id}/terminal/{tid}/input":                {Fragment: "wrote to a terminal"},
	"POST /api/agents/{id}/terminal/{tid}/resize":               {Fragment: "resized a terminal"},
	"POST /api/agents/{id}/terminal/{tid}/release":              {Fragment: "released a terminal"},
	"DELETE /api/agents/{id}/terminal/{tid}":                    {Fragment: "closed a terminal"},
	"POST /api/pulls/{id}/fix":                                  {Fragment: "started fixing a pull request"},
	"POST /api/pulls/{id}/fix/stop":                             {Fragment: "stopped fixing a pull request"},

	// What a person answers, and what a client is allowed to do.
	"POST /api/permissions/{toolCallId}":                     {Fragment: "answered a permission request"},
	"POST /api/questions/{questionId}":                       {Fragment: "answered a question"},
	"POST /api/pending/{id}/approve":                         {Fragment: "approved intake"},
	"POST /api/pending/{id}/deny":                            {Fragment: "denied intake"},
	"POST /api/clients":                                      {Fragment: "added an MCP client"},
	"DELETE /api/clients/{id}":                               {Fragment: "removed an MCP client"},
	"PUT /api/clients/{clientId}/factory-grants/{projectId}": {Fragment: "changed what an MCP client may do on a project"},
	"PUT /api/marshal/access/default":                        {Fragment: "changed the default access"},
	"PUT /api/marshal/access/override":                       {Fragment: "changed a project's access"},
	"PUT /api/marshal/access/selection":                      {Fragment: "changed a selection's access"},

	// What a person configures.
	"POST /api/credentials":                       {Fragment: "stored a credential"},
	"DELETE /api/credentials/{id}":                {Fragment: "removed a credential"},
	"PUT /api/secrets/{ref...}":                   {Fragment: "wrote a secret"},
	"DELETE /api/secrets/{ref...}":                {Fragment: "removed a secret"},
	"POST /api/repos":                             {Fragment: "added a repository"},
	"DELETE /api/repos/{id}":                      {Fragment: "removed a repository"},
	"POST /api/repos/{id}/discover":               {Fragment: "discovered a repository's capabilities"},
	"POST /api/repos/{id}/issues/{number}/spawn":  {Fragment: "started work from an issue"},
	"POST /api/repos/{id}/webhook-secret":         {Fragment: "set a repository's webhook secret"},
	"POST /api/network/decisions":                 {Fragment: "answered a network request"},
	"PUT /api/notifications":                      {Fragment: "changed where Marshal reaches you"},
	"POST /api/notifications/test":                {Fragment: "tested where Marshal reaches you"},
	"POST /api/schedules":                         {Fragment: "added a schedule"},
	"PUT /api/schedules/{id}":                     {Fragment: "changed a schedule"},
	"DELETE /api/schedules/{id}":                  {Fragment: "removed a schedule"},
	"POST /api/schedules/{id}/run":                {Fragment: "ran a schedule"},
	"PUT /api/recipes/{name}":                     {Fragment: "changed a recipe"},
	"DELETE /api/recipes/{name}":                  {Fragment: "removed a recipe"},
	"POST /api/recipes/{name}/copy":               {Fragment: "copied a recipe"},
	"POST /api/recipes/{name}/run":                {Fragment: "ran a recipe"},
	"POST /api/watches":                           {Fragment: "started a watch"},
	"DELETE /api/watches/{owner}/{id}":            {Fragment: "stopped a watch"},
	"POST /api/reroutes/{id}/undo":                {Fragment: "undid a reroute"},
	"POST /api/status-links":                      {Fragment: "made a status link"},
	"DELETE /api/status-links/{id}":               {Fragment: "revoked a status link"},
	"PUT /api/budgets":                            {Fragment: "changed the budgets"},
	"PUT /api/models/overrides":                   {Fragment: "changed the model overrides"},
	"POST /api/models/providers":                  {Fragment: "added a model provider"},
	"PUT /api/models/providers":                   {Fragment: "changed a model provider"},
	"PUT /api/models/providers/{name}/key":        {Fragment: "set a model provider's key"},
	"PUT /api/models/routing":                     {Fragment: "changed the model routing"},
	"POST /api/models/probe":                      {Fragment: "probed a model"},
	"POST /api/models/providers/{name}/sign-in":   {Fragment: "started a provider sign-in"},
	"DELETE /api/models/providers/{name}/sign-in": {Fragment: "signed a provider out"},
	"POST /api/push/key/rotate":                   {Fragment: "rotated the push key"},
	"POST /api/push/subscriptions":                {Fragment: "added a push subscription"},
	"PUT /api/push/subscriptions/{id}":            {Fragment: "changed a push subscription"},
	"DELETE /api/push/subscriptions/{id}":         {Fragment: "removed a push subscription"},
	"POST /api/push/subscriptions/{id}/test":      {Fragment: "tested a push subscription"},

	// The operator's own state.
	"PUT /api/operator/drafts":       {Fragment: "saved a draft"},
	"DELETE /api/operator/drafts":    {Fragment: "cleared a draft"},
	"PUT /api/operator/dismissals":   {Fragment: "dismissed an ask"},
	"PUT /api/operator/destinations": {Fragment: "remembered a destination"},

	// The library.
	"DELETE /api/library/memory/{id}":            {Fragment: "removed a memory"},
	"POST /api/library/preferences":              {Fragment: "created a preference"},
	"PATCH /api/library/preferences/{id}":        {Fragment: "edited a preference"},
	"POST /api/library/preferences/{id}/approve": {Fragment: "approved a preference"},
	"POST /api/library/preferences/{id}/dismiss": {Fragment: "dismissed a preference"},
	"POST /api/library/preferences/{id}/forget":  {Fragment: "forgot a preference"},
	"POST /api/library/preferences/convert":      {Fragment: "converted a suggestion into a preference"},
	"POST /api/library/memory/{id}/promote":      {Fragment: "promoted a memory"},
	"POST /api/library/memory/{id}/confidence":   {Fragment: "set a memory's confidence"},
	"PATCH /api/library/suggestions/{id}":        {Fragment: "edited a suggestion"},
	"POST /api/library/suggestions/{id}/approve": {Fragment: "approved a suggestion"},
	"POST /api/library/suggestions/{id}/dismiss": {Fragment: "dismissed a suggestion"},
	"POST /api/library/suggestions/{id}/undo":    {Fragment: "undid a suggestion"},
	"POST /api/library/skills/preview":           {Fragment: "previewed a skill install"},
	"POST /api/library/skills/confirm":           {Fragment: "installed a skill"},
	"POST /api/library/skills/discard":           {Fragment: "discarded a skill install"},
	"DELETE /api/library/skills/{name}":          {Fragment: "removed a skill"},
	"POST /api/library/skills/drafts/manual":     {Fragment: "created a manual skill draft"},
	"POST /api/library/skills/drafts/edit":       {Fragment: "edited a skill draft"},
	"POST /api/library/skills/drafts/apply":      {Fragment: "applied a skill draft"},
	"POST /api/library/skills/drafts/dismiss":    {Fragment: "dismissed a skill draft"},
	"POST /api/library/skills/drafts/revert":     {Fragment: "reverted a skill draft"},
	"POST /api/library/skills/type":              {Fragment: "set a skill's type"},
	"POST /api/library/skills/type/undo":         {Fragment: "undid a skill's type"},
	"POST /api/library/plugins/scan":             {Fragment: "scanned a plugin install"},
	"POST /api/library/plugins/confirm":          {Fragment: "installed a plugin"},
	"POST /api/library/plugins/discard":          {Fragment: "discarded a plugin install"},
	"DELETE /api/library/plugins/{name}":         {Fragment: "removed a plugin"},

	// External agents and the registry.
	"PUT /api/external-agents":                              {Fragment: "changed the external agents settings"},
	"PUT /api/external-agents/projects":                     {Fragment: "changed where external agents may run"},
	"PUT /api/external-agents/{name}/secrets/{variable}":    {Fragment: "wrote an external agent's secret"},
	"DELETE /api/external-agents/{name}/secrets/{variable}": {Fragment: "removed an external agent's secret"},
	"PUT /api/external-agents/{name}/accounts/{account}":    {Fragment: "changed an external agent's account"},
	"PUT /api/external-agents/{name}/owner":                 {Fragment: "changed whose sign-in an external agent uses"},
	"DELETE /api/external-agents/{name}/accounts/{account}": {Fragment: "removed an external agent's account"},
	"POST /api/external-agents/probe":                       {Fragment: "probed an external agent"},
	"POST /api/external-agents/registry/fetch":              {Fragment: "fetched the agent registry"},
	"POST /api/external-agents/registry/install":            {Fragment: "installed an external agent"},
	"DELETE /api/external-agents/registry/install":          {Fragment: "cancelled an agent install"},
	"POST /api/external-agents/registry/rollback":           {Fragment: "rolled back an external agent"},

	// The coordinator and its peers.
	"POST /api/coordinator/tasks":                                     {Fragment: "created a coordinated task"},
	"POST /api/coordinator/tasks/{id}/stop":                           {Fragment: "stopped a coordinated task"},
	"POST /api/coordinator/tasks/{id}/assignments/{assignment}/retry": {Fragment: "retried a coordinated assignment"},
	// Marshal's page asks for these as the person's own acts
	// (marshal_routes.go): answering a decision, pausing the watch and
	// stopping a commitment. MA-2 made the answer and the drop real, and
	// MA-3 the pause.
	"POST /api/marshal/decisions/{id}/answer":                          {Fragment: "answered a Marshal decision"},
	"POST /api/marshal/watching":                                       {Fragment: "paused or resumed Marshal's watch"},
	"POST /api/marshal/commitments/{id}/drop":                          {Fragment: "stopped Marshal watching something"},
	"POST /api/coordinator/peers/assignments":                          {Fragment: "submitted a coordinator assignment"},
	"POST /api/coordinator/peers/assignments/{task}/{assignment}/stop": {Fragment: "stopped a coordinator assignment"},
	"POST /api/coordinator/peers/grants":                               {Fragment: "issued a coordinator peer grant"},
	"DELETE /api/coordinator/peers/grants/{id}":                        {Fragment: "revoked a coordinator peer grant"},
	"POST /api/coordinator/peers/credentials":                          {Fragment: "stored a coordinator peer credential"},
	"DELETE /api/coordinator/peers/credentials/{host}/{project}":       {Fragment: "removed a coordinator peer credential"},
	// The factory family of the peer interface (multi-host factory design
	// H4): one fragment per factoryHost operation the family serves, under
	// the same socket-only prefix as the assignment family.
	"POST /api/coordinator/peers/factory/spawn":                 {Fragment: "started a factory worker on a peer host"},
	"POST /api/coordinator/peers/factory/observe":               {Fragment: "read a peer host's factory workers"},
	"POST /api/coordinator/peers/factory/observe-workers":       {Fragment: "read a peer host's factory workers"},
	"POST /api/coordinator/peers/factory/execute-turn":          {Fragment: "ran a factory turn on a peer host"},
	"POST /api/coordinator/peers/factory/continue-turn":         {Fragment: "continued a factory turn on a peer host"},
	"POST /api/coordinator/peers/factory/collect-turn":          {Fragment: "collected a factory turn on a peer host"},
	"POST /api/coordinator/peers/factory/observe-children":      {Fragment: "read a peer worker's children"},
	"POST /api/coordinator/peers/factory/cancel-children":       {Fragment: "stopped a peer worker's children"},
	"POST /api/coordinator/peers/factory/pending-question":      {Fragment: "read a peer worker's pending question"},
	"POST /api/coordinator/peers/factory/answer-question":       {Fragment: "answered a peer worker's question"},
	"POST /api/coordinator/peers/factory/continuation-evidence": {Fragment: "read a peer worker's continuation evidence"},
	"POST /api/coordinator/peers/factory/park":                  {Fragment: "parked a factory worker on a peer host"},
	"POST /api/coordinator/peers/factory/resume":                {Fragment: "resumed a factory worker on a peer host"},
	"POST /api/coordinator/peers/factory/resume-fresh":          {Fragment: "resumed a factory worker fresh on a peer host"},
	"POST /api/coordinator/peers/factory/stop":                  {Fragment: "stopped a factory worker on a peer host"},
	"POST /api/coordinator/peers/factory/live-worker-runtimes":  {Fragment: "read a peer host's live factory workers"},
	"POST /api/coordinator/peers/factory/cancel":                {Fragment: "cancelled a peer host's factory work"},
	"POST /api/coordinator/peers/factory/settle-lost":           {Fragment: "settled a lost factory worker on a peer host"},
	"POST /api/coordinator/peers/factory/reattach":              {Fragment: "reattached a factory worker on a peer host"},
	"POST /api/coordinator/peers/factory/worker-live":           {Fragment: "read whether a peer factory worker is live"},
	"POST /api/coordinator/peers/factory/capacity":              {Fragment: "read a peer host's factory capacity"},
	"POST /api/coordinator/peers/factory/seed":                  {Fragment: "seeded a peer host's factory checkout"},
	"POST /api/coordinator/peers/factory/commit-session":        {Fragment: "committed a peer factory worker's session"},
	"POST /api/coordinator/peers/factory/checkout-state":        {Fragment: "read a peer factory checkout's state"},
	"POST /api/coordinator/peers/factory/pre-push":              {Fragment: "ran a peer factory checkout's pre-push check"},
	"POST /api/coordinator/peers/factory/restack":               {Fragment: "restacked a peer factory checkout"},
	"POST /api/coordinator/peers/factory/review-carried":        {Fragment: "checked a peer factory restack's patches"},
	"POST /api/coordinator/peers/factory/merge-target":          {Fragment: "merged a target into a peer factory checkout"},
	"POST /api/coordinator/peers/factory/undo-target-merge":     {Fragment: "undid a target merge in a peer factory checkout"},
	"POST /api/coordinator/peers/factory/mirror-tips":           {Fragment: "read a peer host's mirror tips"},
	"POST /api/coordinator/peers/factory/release":               {Fragment: "released a peer host's factory checkout"},
	"POST /api/coordinator/peers/factory/receive-bundle":        {Fragment: "uploaded a repository bundle to a peer host"},
	"POST /api/coordinator/peers/factory/produce-result":        {Fragment: "downloaded a worker's result bundle from a peer host"},

	// Workspaces.
	"POST /api/workspaces":                           {Fragment: "added a workspace"},
	"DELETE /api/workspaces/{name}":                  {Fragment: "removed a workspace"},
	"POST /api/workspaces/{name}/builds":             {Fragment: "started a workspace build"},
	"POST /api/workspaces/{name}/ca/rotate":          {Fragment: "rotated a workspace's CA"},
	"POST /api/workspaces/{name}/patch":              {Fragment: "patched a workspace"},
	"POST /api/workspaces/{name}/publish":            {Fragment: "published a workspace"},
	"PUT /api/workspaces/{name}/draft":               {Fragment: "saved a workspace draft"},
	"PUT /api/workspaces/{name}/pool":                {Fragment: "changed a workspace's pool"},
	"POST /api/workspaces/{name}/shell":              {Fragment: "opened a shell in a workspace"},
	"POST /api/workspaces/{name}/shell/{tid}/input":  {Fragment: "wrote to a shell"},
	"POST /api/workspaces/{name}/shell/{tid}/resize": {Fragment: "resized a shell"},
	"DELETE /api/workspaces/{name}/shell/{tid}":      {Fragment: "closed a shell"},

	// Runs and automations.
	"POST /api/runs":                                          {Fragment: "started a run"},
	"POST /api/runs/{agentId}/answer":                         {Fragment: "answered a question for a run"},
	"POST /api/automations/review/run":                        {Fragment: "ran a review"},
	"PUT /api/automations/review/drafts/{id}":                 {Fragment: "edited a review draft"},
	"POST /api/automations/review/drafts/{id}/discard":        {Fragment: "discarded a review draft"},
	"POST /api/automations/review/drafts/{id}/post":           {Fragment: "posted a review"},
	"POST /api/automations/review/drafts/{id}/send-to-author": {Fragment: "sent a review to the author"},

	// The socket's own routes, served before the shared mux (P4 D3, P6 B5,
	// D9, plan 5, plan 7). Each names its fragment here, so a record of one
	// says what changed rather than "changed something".
	"POST /api/projects/attach":        {Fragment: "attached to a project"},
	"POST /api/agents/{id}/attach":     {Fragment: "attached to an agent"},
	"POST /api/projects/pin":           {Fragment: "changed a project's pin"},
	"POST /api/daemon/restart":         {Fragment: "restarted the daemon"},
	"POST /api/daemon/drain/start":     {Fragment: "started a daemon drain"},
	"POST /api/daemon/drain/withdraw":  {Fragment: "withdrew a daemon drain"},
	"POST /api/daemon/drain/supersede": {Fragment: "retargeted a daemon drain"},
	"POST /api/daemon/drain/yield":     {Fragment: "yielded a daemon drain"},
	"PUT /api/daemon/hosts":            {Fragment: "reported the hosts it reaches"},
	"POST /api/marshal/enroll":         {Fragment: "enrolled a Marshal client"},
}

// auditFragmentFor is the fragment a record's summary carries: an MCP tool's by
// its tool, a factory command's by its kind, and every other route's own. A
// route the table does not name has no fragment.
func auditFragmentFor(route, kind, tool string) string {
	frag, ok := auditFragments[route]
	if !ok {
		return ""
	}
	if tool != "" {
		return frag.ByTool[tool]
	}
	if kind != "" {
		if word, ok := frag.ByKind[kind]; ok {
			return word
		}
	}
	return frag.Fragment
}
