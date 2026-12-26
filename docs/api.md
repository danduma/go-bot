# HTTP API

Controller serves the API at `127.0.0.1:8080` by default. Account-scoped
requests need a session. Direct Host requests use the internal Host bearer token. See [OpenAPI](../api/openapi.yaml).

The browser test client uses this public Controller API. Custom web, mobile,
and desktop clients can use the same HTTP endpoints and SSE streams.

## Signing in

`POST /v1/accounts` creates an account and `POST /v1/session` signs in. Both take
`{"userId":"alice","password":"…"}`. Browsers receive an HttpOnly `kami_session`
cookie. Native clients send `X-Kami-Session: token`, keep the returned `token` in
secure storage and send it as `Authorization: Bearer <token>`.

Accounts are created only on the server's web page, hosted or self-hosted. The
desktop and mobile apps connect to existing accounts. `POST /v1/accounts` with
`X-Kami-Session: token` returns `403 create_account_on_web`.

Sessions do not expire. They end with `DELETE /v1/session` or when the account
gets a new password. Stopping the Host or restarting the server keeps them. The
server stores only a hash of each token. After ten failed attempts, an account
refuses sign-ins for 15 minutes.

A signed-in client can let one more device in without the password.
`POST /v1/pairings` with `{}` returns `{"code":"…","expiresAt":"…"}`. The code works
once, for five minutes, and ends early when the client that made it signs out or the
account gets a new password. The new device sends `{"code":"…"}` to
`POST /v1/pairings/redeem` with `X-Kami-Session: token` and receives the same reply as
from `POST /v1/session`, with a session of its own. A malformed request returns `400`;
a wrong, used or expired code returns `410 pairing_code_invalid`.

**Settings → General → Connect phone** shows the code as a QR code and as text. Both contain
`kami-pair:v1:` followed by the unpadded base64url form of the UTF-8 JSON
`{"server":"https://kami.example.com","code":"…"}`. `server` is an origin that the phone
can reach. [Test vectors](../api/pairing-vectors.json) are shared by the clients. Whoever
has the text can sign in, so do not log it or put it in a URL.

Requests without a valid session return `401 sign_in_required`. Clients may name
the account they show in `X-User-ID`; a mismatch returns the same error.

App frames cannot send the session. The `appAccess` key from the sign-in reply
opens published App files, in the path or as `access` in the query, and nothing else.

Plain HTTP sends the password and session unencrypted. Use HTTPS or a VPN such as
Tailscale outside a network you trust. Anyone who can reach the server can create
an account on it.

Serve a custom browser UI from the same origin as the Controller API, or use the loopback development origin described in the [frontend guide](../frontend/README.md). Remote clients can use an HTTPS gateway such as Tailscale Serve. [Controller configuration](configuration.md#runtime-storage-and-entry)

| Method/path | Purpose |
|---|---|
| GET /healthz | Process liveness |
| GET /readyz | Application readiness |
| GET /v1/clients | Clients reported by this account, with connection status and lastSeenAt |
| GET /v1/capabilities | Current model protocol/search capabilities |
| POST /v1/sessions | Create, returning sessionId |
| GET /v1/sessions?limit=&cursor= | Page through unarchived top-level sessions, newest first by creation time, with an optional derived title. Chats of archived topics are left out. `unread` counts Kami's messages that no device has read |
| GET /v1/sessions?latest=true | Return only the newest unarchived top-level session by creation time, or an empty list |
| GET /v1/topics?archived=true | List topics with their `duties` and the `unread` count of their lasting chat; archived ones only with `archived=true` |
| POST /v1/topics | Create a topic from `{"title":"…"}`; add `sessionId` to turn that chat into the topic |
| GET /v1/topics/{slug} | One topic |
| PATCH /v1/topics/{slug} | Rename with `{"title":"…"}`, or archive or restore with `{"archived":true}` or `false`. The slug never changes |
| DELETE /v1/topics/{slug} | Archive: the topic and its chats leave the lists, the notes and messages stay |
| PATCH /v1/topics/{slug}/duties/{duty} | Pause a duty with `{"paused":true}` or resume it with `false`. Its note and schedule follow. The slug `main` stands for the main chat |
| DELETE /v1/topics/{slug}/duties/{duty} | Remove a duty: its note and schedule go, the chats stay |
| PATCH /v1/sessions/{id} | Move a chat into a topic with `{"topic":"slug"}`, or out of it with an empty string |
| GET /v1/sessions/{id} | Active session state |
| PUT /v1/sessions/{id}/title | Rename an ordinary chat with `{"title":"…"}`; returns the normalized title |
| PUT /v1/sessions/{id}/read | Report reading up to an event with `{"seq":12}`. The highest of all devices counts; `chat.read` on the Host stream tells the others |
| DELETE /v1/sessions/{id} | Archive a top-level session and retain its data on disk. A topic's main chat returns `409 topic_chat_fixed`; archive the topic instead |
| POST /v1/sessions/{id}/messages?id= | JSON content or multipart content/files/images. The optional `id` is a lowercase UUID chosen by the client; repeating it does not add a second message |
| GET /v1/sessions/{id}/events?after=&limit= | Durable events and nextCursor for active or cold sessions |
| GET /v1/sessions/{id}/transcript?before=&limit= | Web transcript, paged by whole turns for active and cold sessions |
| GET /v1/host/stream?cursors= | One account Host SSE per client, multiplexing session chat events, task catalog changes and transient plugin UI streams |
| GET /v1/sessions/{id}/stream?view=chat | Optional single-session chat projection for specialized clients; bundled clients use the Host stream |
| GET /v1/sessions/{id}/stream | Native SSE, with `Last-Event-ID` or `after` for both views |
| POST /v1/sessions/{id}/queue/{messageId}/steer | Move one queued user message into the current turn's next step |
| DELETE /v1/sessions/{id}/queue/{messageId} | Remove one queued user message |
| POST /v1/sessions/{id}/turns/{turnId}/cancel | Cancel queued/running turn |
| POST /v1/sessions/{id}/commands/compact | Request compaction |
| GET /v1/sessions/{id}/files?path=&offset= | Workspace directory listing |
| GET /v1/sessions/{id}/files/content?path= | Download a regular file using a workspace-relative path or an absolute Host path within the session workspace |
| GET /v1/sessions/{id}/attachments/{attachmentId}?name= | Download a verified attachment referenced by that Session. The optional name disambiguates display aliases |
| GET /v1/sessions/{id}/usage | Model usage |
| GET /v1/sessions/{id}/goal | Current goal |
| POST /v1/sessions/{id}/goal/resume | Resume by goalId/revision |
| GET/POST /v1/sessions/{id}/plan | Read or set active plan mode |
| GET/POST /v1/sessions/{id}/permissions | Read or set the current chat permission with `{"mode":"workspace-write"}` |
| GET /v1/sessions/{id}/questions | Pending/continued questions |
| POST /v1/sessions/{id}/questions/{callId}/answer | Answer (answers array) |
| POST /v1/sessions/{id}/questions/{callId}/cancel | Cancel pending question |
| GET /v1/sessions/{id}/schedules/{scheduleId}/history?limit=&before= | Delivery receipts |
| POST /v1/accounts | Create an account from the web page. A duplicate name returns 409, a request for a token 403 |
| GET /v1/host | Runtime state for the selected account |
| GET /v1/host/files?path=&offset= | Read-only directory listing under the selected account's Host data root |
| GET /v1/host/schedules | Host task catalog with timing, destination, status, revision and execution activity |
| POST /v1/host/schedules | Create a task with a typed time rule and optional destination. With a `topic` slug it is delivered in that topic's chat |
| GET /v1/host/schedules/list | Page and filter by activity |
| GET, PATCH /v1/host/schedules/{scheduleId} | Read one task, or change it with a PATCH action (`update` or `delete`; `active` in the patch pauses or resumes). For a task with `duty` this changes or deletes the duty's note |
| POST /v1/host/schedules/{scheduleId}/run | Deliver now without advancing the planned occurrence |
| GET /v1/host/schedules/{scheduleId}/history | Cursor page of delivered instructions and target sessions |
| DELETE /v1/host/schedules/ended | Remove ended tasks and their histories |
| GET /v1/host/schedules/stream | Stream task catalog invalidation events |
| GET /v1/host/schedules/limits | Read the configured minimum interval for a fresh session on each run |
| GET /v1/hosts/{hostId} | Runtime state for a matching instance of the selected account |
| POST /v1/host/start | Start/reconnect Host and prepare its stable main chat; returns `{mainSessionId}` |
| POST /v1/host/plugins/prepare | Install missing selected plugins and apply enabled state; synchronous, independent of core startup |
| POST /v1/host/stop | Stop Docker or release ECI for the selected account |
| DELETE /v1/host/instance | Delete compute and retain the account and external storage |

For multipart messages, send the `content` form field first, followed by mixed
`images` / `files` parts in upload order. The admitted user message contains the
image/file blocks in that same order, followed by the text block. This is also
the order stored in the session log and passed to the model. Both clients show
user attachments above the text; assistant block order is preserved.

For `POST /v1/accounts`, send `{"userId":"alice","password":"…"}`. Account creation
returns HTTP 201 and signs the browser in. User settings are owned by the Host and require it to be running.
Controller keeps Host lifecycle/routing and client presence in Redis. The Host stores
configuration in `.dsh/storages/account.json` and service secrets in the shared
`.dsh/.credentials.yaml`; public responses expose key presence only.

Controller and its Web UI start even when Redis contains legacy account settings.
Only opening or proxying to the affected account returns HTTP 409 with
`{"error":"legacy_account_settings"}`. No automatic migration, cleanup or settings
reset occurs. Account/Host status remains available through `GET /v1/host`,
including while the Host is stopped; clients use it to check an account before
starting its Host, rather than reading Host-owned model settings.

The Host initializes one stable `mainSessionId` and selects OfficeCLI and agent-browser
for automatic installation when a new account volume is first opened. `POST /v1/host/start` accepts an optional
`{"welcomeLocale":"zh-CN"}` (`en` is the default). Supported welcome locales are
`en`, `zh-CN`, `zh-TW`, `es`, `ja`, `pt-BR`, `fr`, `de` and `ko`.
It returns HTTP 200 with
`{"mainSessionId":"<uuid>"}`. The main chat is created without a model call;
its initial system and assistant greeting are persisted exactly once.
This parameter chooses only the initial greeting; it does not set the chat's
language or rewrite an existing greeting when the user changes UI language.
Clients can open it immediately, then automatically call
`POST /v1/host/plugins/prepare` while keeping navigation and settings available.
Preparation reuses matching installed releases and never re-adds a removed default.

Bundled clients pin the main chat and open it at login. Explicit Web chat links
and in-app navigation still open the requested conversation. Session list rows
include `isMain: true` for the main chat; archiving it returns
`409 main_session_cannot_archive`. Ordinary chats require a valid default model
at creation. Sending checks the session's selection before accepting the message
or storing attachments. A main chat without a selection binds the account's
valid default on its first send; a previously selected model that becomes
unavailable is never silently replaced. Search and media credentials do not gate chat.


New chats start with `danger-full-access`. The other modes are
`workspace-write` and `read-only`. A selection persists in the Host's session
journal. A running turn, child, or managed Job can make a change return 409.
A Host that cannot establish the restricted Linux policy returns an error.

The chat SSE stream emits `permissions.state` with `mode` and `approval`.
Pending approvals appear in `questions.state` with an `approval` object showing
the tool, original tool call ID, reason, operation detail and optional target
mode. The pending item's top-level `callId` identifies the decision.
POST an answer like `{"answers":[{"id":"approval","selected":["Allow once"]}]}`
to allow the pending operation. Use `"Deny"` to reject it. An approval never
changes the saved mode. A Host stream provides an interactive audience for all
its sessions, including scheduled work in newly created or unopened chats.
Without any interactive answerer, an approval returns unavailable and the
action does not run. Pending approvals have no fixed timeout. Disconnecting
after a request was created does not cancel it; reconnecting restores the
pending state. Turn cancellation or Host shutdown ends the wait. The bundled
clients show approvals inside their owning chat, with pending indicators in
the chat list; they never present a global approval dialog.

The chat stream and transcript expose successful `present` calls as
`assistant/message` events with `delivery: true` and `file` blocks. A block
with `file.source: "presented"` carries `file.path`, the absolute Host path
of the file. URL-encode it as the `path` query parameter to that session's
`/files/content` endpoint. The Host serves the current file and checks that
the path stays within the session workspace. The chat renders the card as
soon as the event arrives. Attachments use the separate attachment endpoint.

Presented MP4, WebM, MOV and M4V files use inline video players in the bundled
clients. `GET` and `HEAD` on the same file endpoint support byte ranges. Add
`inline=1` to request an inline media response. Downloads retain attachment
responses. Unsupported codecs fall back to a download option.


| Model settings endpoint | Behavior |
| --- | --- |
| GET /v1/settings/models | Returns `defaultEndpointId` and endpoints keyed by ID, with `hasApiKey` |
| POST /v1/settings/models/endpoints | Accepts `name`, `baseUrl`, `apiKey`, and ordered `models` |
| PATCH /v1/settings/models/endpoints/{endpointId} | Updates supplied fields. Omitted Key is retained |
| DELETE /v1/settings/models/endpoints/{endpointId} | Removes the endpoint and clears it if it was the default |
| PUT /v1/settings/models/default | Accepts `{"endpointId":"…"}`. An empty ID clears the default |
| GET /v1/sessions/{id}/model | Returns `selection` and `status` |
| PUT /v1/sessions/{id}/model | Accepts `{"endpointId":"…","modelId":"…"}` |

The first configured endpoint becomes the account default. Its first model
is used when creating a session. A missing or invalid default produces
`409 model_default_required` before the Host creates a session. A session
selection applies at the next turn boundary. The Host commits configuration and
credential references before acknowledging writes. An in-progress turn retains
its resolved route and credentials. Controller does not push model snapshots or
check a synchronization revision. A stopped Host returns unavailable; clients
retain unsaved form input and can reconnect before retrying. Public model settings
responses omit API keys.

The account endpoints `/v1/settings/web-search` and
`/v1/settings/image-generation` share a settings contract.

| Request | Behavior |
| --- | --- |
| `GET` | Returns the active selection in `provider`, the available providers, and per-provider `entries` with `hasApiKey` and an optional image model. |
| `PUT {"provider":"zhipu","apiKey":"…","activate":false}` | Saves the key without changing the selection. Provide `model` when first saving an image provider. Omit the key to retain it. |
| `PUT {"provider":"zhipu","activate":true}` | Selects a provider using its saved settings. An unconfigured provider cannot be selected explicitly. |
| `DELETE ?provider=zhipu` | Removes that key. If it was in use, the tool is unavailable until a key is added or another provider is selected. |

For existing API clients, omitting `activate` keeps the original save-and-select
behavior. The Host stores the selected provider and models in account.json and
API keys as credentials records for each capability and account. It rebuilds the
selected provider when settings or referenced credentials change. Controller
proxies requests without persisting keys. Public responses omit keys.

## Channels and connections

[Channels](channels.md) are chats on other services. [Connections](connections.md)
are the owner's accounts. Both belong to the running Host. Responses never contain
tokens or other secrets.

| Method/path | Purpose |
| --- | --- |
| GET /v1/channels | Available services with setup steps, connected bots and known chats |
| POST /v1/channels/connections | Connect a bot with `{service, tokens}` |
| PATCH /v1/channels/connections/{id} | Change `name`, `persona`, `enabled`, `guests` or `tokens`; `{"unpair":true}` issues a new pairing code |
| DELETE /v1/channels/connections/{id} | Remove a bot with its chats and files |
| PATCH /v1/channels/{id} | Change `instructions`, `status`, `reply`, `grants` or `topic` of one chat. A topic is only a label and opens nothing |
| DELETE /v1/channels/{id} | Delete one chat's messages, instructions and files |
| GET /v1/channels/{id}/messages?before= | Up to 50 stored messages before a sequence number |
| GET /v1/connectors | Available services, the OAuth redirect address and connected accounts |
| POST /v1/connectors | Connect an account with `{service, method, values, access, parts}`; `service: "custom"` takes `name` and `url` of an MCP server |
| PATCH /v1/connectors/{id} | Change `name`, `values`, `access`, `parts`, `index` or `shell` |
| DELETE /v1/connectors/{id} | Remove the sign-in and the searchable copy |
| POST /v1/connectors/{id}/sync | Start reading the account now |

Connect cards use `GET /v1/connectors/chat/{sessionId}/{callId}` to read the
owner's saved flow and `POST` to start it. For Google and Microsoft 365 the body can
be `{permissions: ["mail", "calendar", "files"]}` with the parts that the owner
ticked; `{}` takes what the card asks for. `POST` to the same path plus
`/check` takes `{step, values}`. No client prompt or access setting is accepted.

The flow, a connection and a service list `permissions` as
`{id, name, chosen, allowed, changes, missing}`: `chosen` in Kami, `allowed` by the
service at the last sign-in, `changes` when the service also allows changes there,
and `missing` when a new sign-in is needed for what was chosen. Kami uses only what
is both chosen and allowed. `parts` replaces the choice; it needs at least one
known part. Leaving `parts` out keeps the present choice.

Google setup checks run in order and survive Host restart. An owner who already has
a Desktop client sends only its downloaded `desktopJSON` in the `project` step and
goes straight to sign-in, without a Cloud token or project checks. Otherwise:

- `project`: `projectId` and a temporary `cloudAccessToken` from Google Cloud Shell
  (`gcloud auth print-access-token`). The Host checks an active project using
  [Resource Manager](https://docs.cloud.google.com/resource-manager/reference/rest/v3/projects/get)
  and, for the ticked parts only, their enabled APIs using
  [Service Usage](https://docs.cloud.google.com/service-usage/docs/reference/rest/v1/services/get).
- `personal`: `confirmation: "true"` records the owner's explicit confirmation
  after the [Personal-mode Console setup](https://support.google.com/cloud/answer/15544987).
  This is owner-confirmed, not API-verified.
- `credentials`: `desktopJSON` (downloaded Desktop app client JSON). The Host reads
  the client ID and secret from its `installed` configuration and validates the
  checked project. This validates supplied configuration;
  [Google OAuth sign-in](https://developers.google.com/identity/protocols/oauth2/native-app)
  remains the authority on whether the credentials work.

The Cloud token and JSON document are discarded. Only the project and next step
are saved, plus the ordinary connector credentials when setup succeeds. A failed
check returns 400 with a readable message and keeps the current step. Both clients
clear submitted values after success. The first sign-in can only read, and shell
sharing is off. Authorization resumes the saved original work through the Host's
existing durable delivery; `completed` means delivered, not merely signed in.
State changes publish `extensions.changed`; clients reread after reconnect or
Refresh. No approval is granted by setup or sign-in.

A connection with `method: "app"` signs in through
`/v1/host/extensions/authorization` with the key `connector/{id}`. One with
`method: "signin"` signs in through `/v1/host/mcp/servers/{id}/authorize`. A
rejected change returns 400 with a readable `message`.

## Coding agents

[Agents](agents.md) are the CLIs that do Kami's tasks. The Host serves these routes; the
Controller only passes them on. Responses never contain a login or an API key.

| Method/path | Purpose |
| --- | --- |
| GET /v1/agents | Versions, and accounts in the owner's order with sign-in, quota and models |
| POST /v1/agents/accounts | Add an account with `{cli, name, note, forChannels}` and sign in. OpenCode also takes `service`, `method`, `apiKey` and `answer` |
| PATCH /v1/agents/accounts/{id} | Change `name`, `note` or `enabled` |
| DELETE /v1/agents/accounts/{id} | Sign out and remove. `409 account_in_use` lists the tasks on it; ask the owner, then repeat with `?stopActivity=true` |
| PUT /v1/agents/order | `{accounts: [id, …]}`, the first choice first |
| POST /v1/agents/accounts/{id}/sign-in | Sign in again |
| POST /v1/agents/accounts/{id}/refresh | Read the quota again |
| POST /v1/agents/sign-ins/{id}/code | `{code}` from the sign-in page |
| DELETE /v1/agents/sign-ins/{id} | Cancel a sign-in |
| POST /v1/agents/clis/{cli}/install, /update, /previous-version | Install, look for a newer version now, or go back and stay there. `202` after 20 seconds: it goes on by itself |
| GET /v1/agents/tasks?sessionId=&active=true | Tasks with their helpers |
| POST /v1/agents/tasks | Start one with `{description, prompt}` and optionally `sessionId`, `job`, `cli`, `account`, `model`, `effort`, `cwd`, `alsoWrite`, `worktree`, `includeConversation` |
| GET /v1/agents/tasks/{id} | Messages, changed files and result |
| POST /v1/agents/tasks/{id}/messages | `{text, questionId}` |
| POST /v1/agents/tasks/{id}/stop | Stop a task or a helper |

Failures are `{error, message}`. If no account can work, `resetsAt` says when one can, as
far as that is known.

Changes arrive on `GET /v1/host/stream` as events whose name begins with `agent.`:
`agent.account.*`, `agent.signin.*`, `agent.quota.*`, `agent.models.changed`,
`agent.install.*`, `agent.update.*`, `agent.task.*` and `agent.helper.*`. There is no
second stream. After an event or a reconnect, read the snapshot, the list or the task
again. Each of these has a `bootId` and a `revision`. Drop an answer with the same
`bootId` and a lower `revision` than the one you show. Take any answer with a new
`bootId`, because the Host has started again.

## Plugins

The Host account.json `plugins` field contains only per-package selections:

```json
{"packages":{"@kami/plugin-officecli":{"catalogId":"officecli","version":"0.1.0","enabled":false}}}
```

The Host resolves reviewed sources against the public catalog before applying its saved selection.
Go owns installation and the core Harness; Cordis owns plugin loading and
resource lifetimes. No Host Redis client, local plugins.json, public multi-instance
configuration or background retry is used.

| Method/path | Purpose |
| --- | --- |
| GET /assets/plugins/{pluginId}/{file} | Route to the running Host and serve a declared latest icon/tutorial from the Host temporary assets cache; supports HEAD and video Range |
| GET /v1/settings/plugins | Host-cached reviewed catalog, user package selections, actual Host state |
| POST /v1/settings/plugins/packages | Install `{pluginId}`, including declared CLI dependencies; disabled initially |
| PUT /v1/settings/plugins/packages/{name} | Set `{enabled}` for one installed plugin |
| POST /v1/settings/plugins/packages/{name}/update | Explicit update or reinstall from the reviewed `{pluginId}` |
| DELETE /v1/settings/plugins/packages/{name} | Withdraw contributions and remove package; retain credentials, files and globally installed CLI dependencies |
| POST /v1/host/plugins/runtime/restart | Restart Cordis and apply saved selections |

The public catalog and first-party business packages are published independently in
[kami-plugins](https://github.com/danduma/kami-plugins). No business package is
shipped with the Host. Each Host fetches the directory immediately on startup and
revalidates every five minutes with ETag. Controller only routes requests. Client
refresh (including legacy `refresh=true`) reads the current Host snapshot and
runtime state; it never fetches the upstream directory. A failed scheduled fetch
retains the last valid snapshot. Before the first successful fetch, installed
plugins can still be listed, disabled, removed, and enabled when their local files
are healthy. The view then has an empty `catalog` and
`catalogError: "plugin_catalog_unavailable"`, also when nothing is installed.
Installing, updating, and repairing a broken package on enable return 503
`plugin_catalog_unavailable`. A repair that cannot start for this reason keeps the
saved selection. The market and its resources require a
running Host. New releases appear after a scheduled fetch and client reload.
Reviewed sources may be exact npm versions, pinned Git commits or versioned HTTPS archives. Clients cannot submit source URLs, directories or arbitrary
business config. The directory comes from the latest Release and contains current
market entries. Healthy installed packages remain unchanged until explicit update;
missing or broken installations recover the latest reviewed package. Display
resources always follow the latest catalog, with no version query.

Installation checks metadata without executing business setup, saves user intent,
installs the wrapper and dependencies through pnpm, including native lifecycle
scripts allowed by the reviewed build policy. pnpmfile hooks remain disabled. Only success of all steps
completes installation. Activation only checks local readiness and registers
capabilities. A failed setup requires explicit reinstall; no automatic background
retry is scheduled. Enabled plugins are reloaded after a successful update.

The response has catalog, settings and status, plus catalogError while the catalog is unavailable. status.packages describes real
package files; status.instances is diagnostic information from native Cordis
entries, not user-editable instances. A package file being present alone does
not certify successful dependency setup. A failure after saving returns
502 settings_saved_host_apply_failed with actual status. Plugin install methods
are synchronous requests and may take several minutes.

Package mutations serialize separately from account operations. Installation does
not block chat, model settings or read-only plugin views, and adding a new package
keeps existing Cordis contributions available during dependency preparation. Web
and mobile retain the pending request when navigating away from the plugin screen;
returning shows its progress or result without submitting it again. Other package
mutations remain disabled while that client's request is pending. This does not
turn installation into a detached server job: closing/reloading the browser or
terminating the app can still cancel its request.

### Developing a plugin

Use the [local SDK](../extensions/sdk/README.md) and [examples](../examples/plugins/README.md).
A compiled JavaScript package registers business capabilities through `ctx.host`:

```ts
export const inject = ['host']
export async function apply(ctx) {
  await ctx.host.tools.register({
    name: 'lookup', description: 'Look up information in an external service.',
    inputSchema: { type: 'object', properties: { query: { type: 'string' } }, required: ['query'] },
    async execute(args, call) {
      call.signal.throwIfAborted()
      return { content: [{ type: 'text', text: 'Service result' }], data: { found: true } }
    },
  })
}
```

All Go-facing SDK methods return Promises. Cordis owns dependencies, fibers and
cleanup. Registration becomes visible after Go confirms it, and native disposal
retracts it. Tools are named `<instanceId>__<toolName>` and execute through the same
Go stages as built-ins. Only their business callback crosses RPC; no tool-stage
middleware, `next`, global guard or Agent/Session proxy is exposed. Plugin results
contain ordered text blocks and optional JSON data. Existing Go tools handle
images and `present` file delivery; plugins cannot invent attachment/log facts.

The SDK also exposes Skills, appended prompts, credentials, authorization, MCP,
and active-tool approval/question requests. See [the full type contract](../extensions/sdk/index.d.ts).
Native `ctx.on` subscribes to the documented `host/*` state notifications; their
return values do not change execution. Local Cordis services/events keep their
native semantics. Plugins are trusted container code, not sandboxed subprocesses.

### Credentials and authorization

Plugin records are stored in `$DSH_HOME/.credentials.yaml`, keyed by instance
and the plugin's local credential key. API keys and OAuth grants share the Go
Store. A plugin can register an acquisition flow that prompts for a key, opens
an OAuth/device flow, exchanges tokens and commits a validated record. The Go
authorization service controls admission, cancellation, prompts and persistence.
The plugin validates the supplier protocol; successful persistence is not proof
that an arbitrary supplier token is valid.

The self-owned Web/Mobile plugin pages expose this management surface:

| Request | Purpose |
| --- | --- |
| GET /v1/host/extensions/authorization | Flow labels/methods, configured/in-flight state and the latest resumable attempt handle; no tokens or answers |
| POST /v1/host/extensions/authorization | Start `{key,method?}`; return the attempt and pending interaction |
| GET /v1/host/extensions/authorization/{id} | Current attempt state, notices and prompts |
| POST /v1/host/extensions/authorization/{id}/answer | Answer `{promptId,answer?,decline?}` |
| DELETE /v1/host/extensions/authorization/{id} | Cancel the attempt |
| DELETE /v1/host/extensions/authorization | Cancel `{key}` |
| POST /v1/host/extensions/authorization/disconnect | Disconnect the native account for `{key}`; available when `canDisconnect` is true |

Open the plugin market from **Settings → Accounts → Plugins** on any client.
Each installed plugin shows only its registered authorization methods. A single
method has a direct entry; multiple methods offer a choice. A plugin without
authentication has no authorization entry. Ordinary flows and declared MCP
OAuth connections appear within the owning plugin, not in a separate MCP page.

The list includes optional `accountLabel` and `canDisconnect`. For native CLI
flows, `configured` is queried through the plugin's `inspect` callback, not a
placeholder Go credential record. A successful `run` is confirmed with `inspect`.
Ordinary flows keep their credential commit requirement. Explicit disconnect is
separate from cancelling a pending attempt: it calls the integration's native
logout and confirms that it no longer reports an authorized account.

Closing a panel or disconnecting a client does not cancel an authorization.
The flow listing exposes transient `attemptId`/`attemptStatus`; another view can
retrieve that attempt and its still-pending prompts. The flow ends on completion,
failure, explicit cancellation, plugin disposal or Host shutdown. Attempts stay in Host memory, not
browser storage or Redis. `configured` means a credential record exists, not
that a third-party service is currently reachable.

For an OAuth authorization-code flow, `session.callback({state})` returns
`{url,wait()}`. The provider library supplies its generated state; Go allocates a
single-use callback for the current attempt. `await callback.wait()` returns the
query as `Record<string,string[]>` to the plugin only. The plugin must validate
the provider response/issuer, exchange the code using its PKCE/client settings,
and then call `session.commit(record)`. A callback receipt is not authorization.

The browser callback is
`GET /v1/plugins/authorization/callback/{userId}/{token}`. Controller forwards it
to that account's authenticated Host, which checks the active attempt, token
and expected state and rejects replay. The callback does not start a Host or
expose arbitrary plugin HTTP routes. Its public base comes from the verified
Controller origin (HTTPS or localhost HTTP). API-key and device-code flows use
normal prompts/notices without this callback. Callback query/code data never
enter frontend attempt views or Redis configuration.

Credential authorization is separate from tool execution approval. A tool can
await `ctx.host.approvals.request(call, request)` before its business side effect;
only `allowed` means it should proceed. `questions.ask` waits for a real answer
within the active call. Neither adds a short RPC timeout to the human wait.

## MCP

MCP Client is a built-in Go service. Plugins register connections with
`await ctx.host.mcp.register({name,connection,toolLoading?})`. `stdio` accepts a
command/args/env/cwd and `streamable-http` accepts a URL/headers. Transport fields
are mutually exclusive. No independent end-user MCP configuration page is needed.

The Go client resolves explicit `${credential:NAME}` references, connects,
initializes, discovers and executes tools directly. It also owns MCP protocol
OAuth: discovery, PKCE, token exchange/refresh and grant persistence in the same
credential Store. Its grant addresses are separate from business OAuth records.
Missing credentials/authorization and connection failures are distinct states.
Disposing the owning Cordis instance releases the Go connection and tools.

`register` returns a Registration after initial handling; it does not promise
`connected`. Plugins can await `list`/`inspect`/`restart`, start protocol OAuth with
`authorize`, cancel a specific attempt, or `signOut`. These are SDK operations,
not a second Node MCP client. A declared `toolLoading` defaults to `eager`; the
existing Go on-demand discovery mode remains available.

The project's low-level `/v1/host/mcp` diagnostics and explicit restart/probe/OAuth
operations remain for specialized clients. They do not create servers. The
browser OAuth callback is `GET /v1/mcp/oauth/callback/{userId}`; the running Host
validates state, PKCE and issuer and is never started by a callback. The callback
uses a verified HTTPS or loopback HTTP Controller origin. Ordinary HTTP Host/chat
access keeps its existing behavior. Full request shapes are in [OpenAPI](../api/openapi.yaml).

## Files and streams

The Host file listing starts at `/root/harness`. Pass a relative directory
path and use `nextOffset` to read the rest of a directory. The response includes
`rootPath`, `path`, `files` and `truncated`. Entries contain `name`, `path`,
`isDir` and `size` in bytes. The Controller provides the storage kind in
`X-Harness-Storage` and the Docker volume name or NAS subdirectory in
`X-Harness-Storage-Source` when applicable. The endpoint lists metadata and
works even when none of the account's sessions are active.

History and workspace file reads work for cold sessions. The chat stream can
stay open while a session is cold and follows it when the Host activates it.
Unknown and archived IDs return 404 for session operations. The events cursor
advances over filtered rows, so continue until `nextCursor` is null, even
when an intermediate page contains no public events. Durable inbox admission
returns messageId before a turn is assigned. Persisted event sequence numbers are
the reconnect cursor; live attempt chunks have a separate transient sequence.

Bundled Web, Desktop and Mobile clients open one `GET /v1/host/stream` for the signed-in
workspace, independently of the selected chat or tab. Each SSE record uses
`event: host` and JSON `{sessionId?, type, data}`. Session records carry their
own `sessionId`; `sessions.changed`, `schedule/changed`, `topics.changed` and `extensions.changed`
invalidate their Host-level lists or settings. Session switches do not reconnect.
No separate task or plugin stream is needed.

Native clients attach `X-Kami-Client` to the existing Host-stream request. Its
value is `encodeURIComponent(JSON.stringify({type, platform, model}))`.
`type` is `mobile` or `desktop`; `platform` is limited to 32 bytes and `model`
to 120 characters. Mobile uses the actual model name (for example `iPhone 13 mini`),
falling back to iPhone/iPad/Android when unavailable. Desktop uses the system
computer name without a Kami prefix; macOS prefers ComputerName, and Windows,
Linux or a failed macOS lookup use the OS hostname. Platform labels are the
fallback when a name cannot be read. No random installation ID is generated or
persisted. Missing metadata leaves the stream unchanged. Malformed metadata returns HTTP 400.
The header is consumed by Controller and never forwarded to Host or the model.

Controller registers a native client only after a successful SSE handshake and
groups records within the account by `(type, platform, model)`. Two phones of
the same model share a record; changing a computer name creates a new record
after the desktop app restarts. Multiple connections share the name group but
maintain independent connection leases.
Leases renew every 30 seconds and expire after 90 seconds; a normal disconnect
ends only that stream's lease. Status describes the application's event
connection, rather than the device's power or network state.

`GET /v1/clients` does not start Host, and returns
`{"clients":[{"id":"device-<hash>","type":"mobile","platform":"ios","model":"iPhone 13 mini","status":"connected","lastSeenAt":1795640000000}]}`.
The server derives the stable record ID from the grouping fields; clients match
“this device” by those fields rather than an installation ID. Status is `connected` or
`disconnected`; `lastSeenAt` is a Unix millisecond timestamp. Internal connection
IDs and leases are not exposed. At most 50 device records are retained,
evicting the oldest disconnected record when necessary. Unreported clients do
not appear. The mobile Devices tab refreshes every five seconds while visible
and in the foreground, with a manual refresh action.

Web opens the same chat event stream without device metadata and creates no
device record or presence lease. Older Web clients' headers are also ignored.
Existing Web records are removed transactionally on device-list reads or presence
updates; only the account's `clients` field is changed. Named native records from
older installations are merged without losing their live connection leases.
Legacy native records without a model remain as history because their hardware
cannot be inferred. There is no device deletion or remote logout endpoint.
Upgrade Controller before installing the new native clients: an older Controller
requires an installation ID and rejects the new name-only header with HTTP 400.

The first transcript page includes `events`, `throughSeq`, `before`, `queue`,
`questions`, optional live `baseline`, and `permission`. Pass `before` for older
pages. On connection/reconnection, URL-encode `cursors` as a JSON map from each
cached session ID to its last processed durable sequence (or null for an empty
journal). At most 20 entries are accepted. Omitted cursors overlap the same
bounded recent 20-turn page used for initial history, covering messages that
arrive while a session is being discovered. Clients deduplicate by session ID
and sequence, and buffer events while fetching history. Unopened chats keep
only in-memory activity/pending summaries, not whole transcripts.

Titles are derived from `session/title` journal records, never separate title
files. Ordinary chats get a deterministic first-human-prompt fallback and one
asynchronous title request using their selected model. Failure keeps the fallback.
`PUT /v1/sessions/{id}/title` pins a user title and cancels automatic naming;
empty titles return `400 invalid_session_title`. Titles are terminal-safe,
normalized single lines limited to 80 UTF-8 bytes. The main chat retains
`Kami` and rejects renaming with `409 main_session_title_fixed`. Title changes
are projected as `{sessionId, type:"session", data:{seq,type:"session/title",data:{title,messageSeqs,source}}}`
on the same Host stream, including for unopened chats. They do not become chat
messages or model-context content. Auxiliary request details stay private.

The projected `session` events carry ordered user and assistant blocks, tool
outcomes and turn boundaries. `assistant-stream-baseline` and
`assistant-stream` cover provisional model output. `session.state` carries the
current `activeTurn`; `queue.state`, `permissions.state` and `questions.state`
synchronize controls. `session.cursor` advances over filtered private records
without revealing them. `session.unavailable` invalidates an unavailable cached
chat. Per-session durable sequences remain the recovery authority; no global
journal, Redis event queue or client receipt acknowledgement is introduced.

A successful message POST returns 202 with a `messageId`. Queue operations
use that ID and return 204 on success. A queue entry that is no longer
pending returns 404. An attempt to steer while there is no active turn
returns 409. The stream stays open after a turn ends.

Session execution is one turn at a time with a durable inbox for later inputs.
Question timeout can let the current turn continue; late answers are new user
events. Cancellation does not undo filesystem side effects. No message POST is
automatically replayed by controller after a connection failure.

Archiving returns 204, including repeated deletion of the same archived ID.
It hides the session after restart while retaining the log, workspace, and
shared attachments. A busy session or a pending Schedule target returns 409.

The Controller answers browser API requests from its own origin, from loopback
pages when it is opened through a loopback address, and from the origins in
`CONTROLLER_ALLOWED_ORIGINS`. It answers their CORS preflights, including
requested headers, and returns 403 to pages on other origins. Clients that send
no `Origin` header are unaffected. See
[Browser origins](configuration.md#browser-origins). The bundled Web UI uses the Controller's own origin; Vite can proxy
`/v1` during development. See the [frontend README](../frontend/README.md).

## Proactive assistance

`GET /v1/settings/proactive` reads the account preference and, when the Host is
running, its current status. It does not start a Host. `PUT` accepts exactly
`{"enabled": true}` or `{"enabled": false}`, saves the preference in Host
account.json and applies it to the local proactive service. A stopped Host
returns unavailable. `503
settings_saved_host_apply_failed` means the preference was saved but not applied;
the same PUT can be retried. `POST /v1/board/refresh` starts a run now.

The default is off. Enabling validates the main chat's explicit model selection,
or the account default when no selection exists, before saving the preference.
`409 model_not_configured` or `409 model_selection_unavailable` rejects enabling
without changing the saved preference or starting a Host. Disabling does not
require a model. Validation checks configuration, without a model API request.

The JSON response contains `enabled`, `phase`, `progressCount`, optional
`nextRunAt`, `nextRunPurpose`, `lastRunStartedAt`, `lastCompletedAt`, and a safe
`error` code. `nextCheckAt` and `nextCheckReason` remain compatibility aliases.
All timestamps are Unix milliseconds. Phases are `waiting`, `running`,
`waiting-for-model`, `waiting-for-main`, `disabled`, `host-stopped`, `unavailable`,
or `error`. Missing next-run fields mean no future progress arrangement is
currently scheduled; the Agent can wait for new information. An explicit invalid
main-chat selection is not replaced silently. Internal background Session IDs
and credential values are not returned.

There is still one Host-wide SSE connection per client. Background work does not
appear as a separate public chat. The background Agent finishes normally and
uses `background_progress` to manage future work. When it calls `message_owner`,
a durable `user/message` with source `agent-message` is admitted to the next-turn
Inbox of a chat and hidden by the public projection. That chat's
ordinary assistant reply then streams through the existing protocol.

While background work is on, Kami also checks its answers after they are sent. It writes only
if one has to be corrected, in the chat of that answer and in a pause. The answer's mark then
has `updated`, with the `messageId` and `seq` of the correction.

| Message | Goes to | Phone notices |
| --- | --- | --- |
| Without a topic | Main chat | One |
| With a topic | The topic's chat, where it is unread | None |
| With a topic, and important | The topic's chat, then one line in the main chat | One, for the line |

The mark (`ChatMark`) of that line has a `link` with the topic, its chat and the
message there, set by the Host. A message that is still on its way when the Host stops
arrives after the next start, once. While background work is off, it waits.

## Feed, ideas, goals, library and memory

`/v1/board` holds the pages that the assistant keeps for the account. `GET
/v1/board` returns goals, ideas, feed posts, created pictures, the feed brief,
personality and check-in level, and whether background work is `running`. Goals,
ideas and posts have their own routes for changes. A goal can carry the slug of a `topic`. `GET
/v1/board/media/{id}?size=thumb` returns a small copy of a picture.

`GET` and `PATCH /v1/board/settings` hold what the user chose for the assistant: `name`,
`look`, `shifts`, `personality`, `checkIns`, `feedBrief` and `introduced`. PATCH accepts any of
them. An empty name or look is the default. The name appears in the main chat's title, in
`/v1/board/notices` and in the model's context; the app itself is always Kami.

What Kami remembers are the notes of the account's memory folder. `me/preferences.md` holds
what the user wants and `me/core.md` what Kami knows about them:

| Route | Purpose |
| --- | --- |
| `GET /v1/memory` | All notes by folder, each with its `revision` |
| `GET /v1/memory/search?q=` | Notes that hold any of the words, best first |
| `GET /v1/memory/notes?path=` | One note, with its `text` in Markdown |
| `PUT /v1/memory/notes?path=` | Save `text` and `description` with the `revision` that was read |
| `DELETE /v1/memory/notes?path=&revision=` | Delete the note and the links to it |

`409 memory_changed` means that the note is another one by now, and nothing was saved. Read
it again and show both. A PUT without `revision` makes a note that is not there. A `fixed`
note can be emptied but not deleted. Deleting a note leaves the chats as they are.

`GET /v1/sessions/{id}/recall?turn=` tells what entered a reply: `result.notes`, chosen
before it, and `read`, which Kami looked up while it answered.

`GET /v1/board/notices?after=<seq>` lists messages that the assistant sent on its
own. Without `after` it returns only the latest sequence. Fetching a notice does not
mean that the user has seen it. A client says that with `PUT
/v1/sessions/{id}/messages/{messageId}/outcome` and `opened`, once the message was on the
screen, or `dismissed`, when its notification was swiped away. Kami learns from this which
messages are welcome. Fields and responses are in [OpenAPI](../api/openapi.yaml).

`GET /v1/board/reminder` returns `{"due": true}` while an account that got the
[first reminder](configuration.md) is still unused. The web then shows the reminder in place
of the greeting in the main chat.

## Model endpoint protocols

`POST /v1/settings/models/endpoints` and `PATCH /v1/settings/models/endpoints/{endpointId}`
accept `protocol: "responses" | "anthropic_messages"` alongside `name`, `baseUrl`,
`apiKey` and `models`. Omitted protocol defaults to Responses for a new endpoint
and stays unchanged on an existing endpoint. GET settings returns protocol and
`hasApiKey`, never the stored key. A session continues to select only
`{ "endpointId": "...", "modelId": "..." }` through its `/model` endpoint.
Base URLs include the API prefix, such as `/v1`, but exclude `/messages` or
`/responses`. See [model provider configuration](providers.md#language-models).

## Apps

App metadata includes a display `title` and business `type`: dashboard, travel, shopping, reading, work, finance, health, game or other (default). Create/update accept `type`; clients map it to navigation icons without backend icon-library dependencies. Names retain their original language, and renaming does not infer a new type.

Personal web applications are built by the Agent's ordinary project tooling and published as complete static directories through the native app tool. The Host stores application files on disk; the catalogue SQLite retains platform metadata and SDK-upload processing state; each app has a separate records.sqlite for its collections. Web/desktop render isolated frames and mobile uses WebView. Application-owned assets follow normal relative URLs, while SDK uploads remain independent runtime resources. Projects live under workspaces/apps with shared node_modules, and each app has one chat of its own. The Host keeps the last 10 builds of each app with their source and a copy of the records, for undo. The Host preinstalls React 19.3.1, Three.js 0.187.0 and ordinary development tools. See [Kami Apps](kami-apps-plan.md) and [developer reference](../internal/host/skills/app-builder/references/platform.md).

Records use `GET /v1/apps/{id}/records/collections`, `GET /v1/apps/{id}/records/{collection}` (where, orderBy, limit and offset query parameters), `GET /v1/apps/{id}/records/{collection}/{record}` and `POST /v1/apps/{id}/records` with `{changes:[{changeId,operation,collection,id,value}]}`. Operations are put, patch and delete; delete omits value. Changes merge supplied fields; deletion wins and a repeated changeId applies once. `GET /v1/apps/{id}/records/changes?after=N` returns numbered changes and a position cursor; follow `more` for the next page. Clients persist an offline outbox outside the page and show pending sync or refusal. A batch deleting more than 20 records waits for the owner's approval in chat. The app tool uses query (one read-only SQL statement, 5 seconds, 1,000 rows) and write (a batch). `GET /v1/apps/{id}/export` returns one ZIP with source, records and uploads. The old single-object data endpoint is removed.

Apps read live information with `POST /v1/apps/{id}/fetch` (`{url,method,headers,body,key}`; header values are arrays, bodies are base64). The Host makes the request and answers `{url,status,headers,body}`. It refuses itself, its container network and cloud metadata, also after a redirect or a changed DNS answer. The owner's own apps may reach home-network devices. Apps from the market start with access only to public addresses in the `network` list of `kami.json`, for example `{"network":["https://api.example.com/v1"]}`; the Host reads that list from the published build, or from the project saved with it, so an edit counts only after publishing. The owner can grant extra exact origins, including LAN addresses, through `networkOrigins`; loopback, the Host, container networks and cloud metadata remain blocked, with DNS and redirects checked on every hop. `key` names a stored key. The owner's client stores one with `PUT /v1/apps/{id}/fetch-keys/{name}` (`{address,header,value}`) and removes it with `DELETE`; values stay in the Host's credential store and are never returned. A request with a key that is not GET or HEAD returns `202 {pending:true,approval}` and waits in the main chat. `GET /v1/apps/{id}/fetch-permissions` lists the addresses with a stored key, and `PUT` (`{address,allowChanges}`) lets that app change things at that one address without asking.

Apps ask Kami's model with `POST /v1/apps/{id}/ask` (`{prompt,schema}`), which answers `{value,usage}`. It is one question to the model chosen for the main chat, with no memory, conversation or tools. `schema` is a JSON Schema for any kind of value; the Host checks the answer against it and asks once more if it does not fit. Apps from the market get 403 until the owner grants `allowAsk`. If there is no model or its service fails, the answer is `503 app_ask_unavailable`, and `503 app_ask_no_answer` if no answer fits; the reason is in the Host log. `GET /v1/apps/{id}/ask-usage` returns `{last30Days,total}`, each with `calls`, `inputTokens`, `outputTokens` and `totalTokens` as reported by the model's service. Repeated and unusable answers count too. The owner sees this in the app's "…" menu; app pages cannot read it.

Authenticated owner clients use `GET /v1/apps/{id}/grants` and `PUT /v1/apps/{id}/grants` to read and save per-app grants. PUT accepts `{allowAsk,allowJobs,networkOrigins,connections,allowConnectionWrites}`; both return those fields plus `{market,declaredNetwork,hasJobs}`. New market installs default to `false` for all three booleans and `[]` for both lists. The Web and Mobile **… → Permissions** menu edits these grants; app pages cannot. Own apps keep their existing behavior without grants.

`GET /v1/apps/{id}/view` returns `{app,html,presentation}`. `presentation` comes from the published `kami.json`: `name`, `icon`, `accent` (`#rrggbb`) and `titleBar` (`standard`, `accent` or `floating`). A value that cannot be used is left out. The page gets Kami's theme, safe areas and `kami.ui` from the client that shows it. Titles, buttons, questions and links go to that client only. It draws them itself, with the app's name on every question, and the page channel has no approval operation: approvals are answered on Kami's own cards.

An app can belong to one topic. `POST /v1/apps` accepts its slug as `topic`; `PATCH /v1/apps/{id}` with `{topic}` changes it, and an empty one removes it. An unknown or archived topic gets 400. `PUT /v1/apps/{id}` ignores `topic` and `tile`, so a client with an older copy moves nothing. `PUT /v1/apps/{id}/tile` with `{text}` sets the live line under the app's icon, at most 40 characters; a page reaches it through `kami.tile.set` and a job through its own socket, each only for its own app. Both routes announce `apps.changed`, and the list of apps carries `topic`, `tile` and `presentation`.

`@` and an app's name in a message from the owner gives Kami that app, its ID, project and collections for that message and the next five. Tags are read by the Host: capitals do not matter, and the longest name of an app or topic wins.

An app's page reports its uncaught errors through the client with `POST /v1/apps/{id}/errors` (`{build,message,detail}`). `GET` on the same address returns `{errors:[{build,message,detail,count,firstAt,lastAt}]}`, newest first. The Host keeps the last 20 per app and counts repeats. Kami sees them with `inspect` of the `app` tool. A phone without a connection shows the error but does not send it later.

The owner's own apps can run scripts at set times, without a model. `kami.json` lists them: `{"jobs":[{"name":"refresh","script":"jobs/refresh.mjs","everyMinutes":15},{"name":"morning","script":"jobs/morning.mjs","cron":"0 7 * * *","timeZone":"Europe/Lisbon"}]}`. They count once the app is published, and run from a copy of the project as it was then. `node_modules` is not part of that copy, so bundle what a script needs. A job with `everyMinutes` first runs right after it is published. Node runs the script in the sandbox: it reads the app's files, writes only to its temporary folder (`os.tmpdir()`) and is stopped after 5 minutes. A time that was missed while Kami was off runs once afterwards, and so does a run that a restart cut off. The script has a global `kami` with `records`, `fetch` and `ask` as in a page, without `watch`, and `kami.tools.list()` and `kami.tools.call(name, args)` for Kami's own tools, such as the connected calendar. `kami tools call` works there too. Give records an ID of your own: a change that changes nothing is then not saved again. A failing job is reported once in the main chat, until it has worked again. `GET /v1/apps/{id}/jobs` returns `{jobs:[{name,nextRunAt,lastRunAt,lastError}]}` for the owner's client. Market-app jobs stay dormant until the owner grants `allowJobs`; revoking it cancels running jobs and removes their schedule. Their `kami.tools` exposes only accounts selected in `connections`, read-only by default. With `allowConnectionWrites`, each write waits for owner approval in the app's chat, which can be given after the job exits. These grants never expose other apps, private chats, Host files, memory, channels or plugins.

Live plugin observations use Host SSE `plugin.event` envelopes, separate from chat
history and cursors. See [live browser previews](browser-streaming.md) for the
browser protocol and card lifecycle.


Ordinary-chat clients retain `turn/end` events as execution facts, but never turn failures or interruptions into transcript messages. New live failure/interruption events produce local feedback for three seconds; HTTP history, older pages and SSE reconnect replay are silent. Local send/queue/stop failures use the same transient duration. No notification is written back to the Session log.
