# HTTP API

Controller serves the API at `127.0.0.1:8080` by default. Account-scoped
requests use the account name in the `X-User-ID` header. Opening an account
by name starts or reconnects its Host. Direct Host requests use the internal
Host bearer token. See [OpenAPI](../api/openapi.yaml).

The browser test client uses this public Controller API. Custom web, mobile,
and desktop clients can use the same HTTP endpoints and SSE streams. Keep
access to Controller within a trusted network because account names identify
users without password authentication.

Serve a custom browser UI from the same origin as the Controller API, or use the loopback development origin described in the [frontend guide](../frontend/README.md). Remote clients can use an HTTPS gateway such as Tailscale Serve. [Controller configuration](configuration.md#runtime-storage-and-entry)

Team endpoints store public requests and final replies under each Team's own
directory. Team-managed execution sessions are excluded from the personal chat
list and its event stream. Engine calls use the in-process
[Engine Bridge Go contract](../enginebridge/engine.go); there is no internal
HTTP hop to NativeHost. Each `(Team, conversation, Bot)` has its own execution queue;
one Bot's waiting or unknown admission state does not block another Bot. Only
published public messages enter incremental delivery. Binding views expose
`resetAllowed` so clients can distinguish local queued inputs from already
admitted engine work without seeing engine handles. See the [Team implementation and usage guide](team-cli-coordination-plan.zh-CN.md).

| Method/path | Purpose |
|---|---|
| GET /healthz | Process liveness |
| GET /readyz | Application readiness |
| GET /v1/clients | Clients reported by this account, with connection status and lastSeenAt |
| GET /v1/capabilities | Current model protocol/search capabilities |
| GET/POST /v1/teams | List or create file-backed Teams |
| GET/PATCH /v1/teams/{team} | Read Team members, conversations and run states; rename or archive |
| POST /v1/teams/{team}/bots | Add a Bot and its group membership without creating a private chat |
| PUT /v1/teams/{team}/bots/{bot} | Edit its name, plain identity string and execution engine |
| POST /v1/teams/{team}/conversations | Create an independent private conversation with `{botId}` |
| POST /v1/teams/{team}/conversations/{conversation}/stop | Stop current group execution and pending questions (no group UI entry) |
| POST /v1/teams/{team}/questions/{question}/answer | Answer a user-facing question with `{text}` |
| POST /v1/teams/{team}/questions/{question}/cancel | Cancel a pending question |
| GET/POST /v1/teams/{team}/conversations/{conversation}/messages | Page public dialogue or send a message with selected responder IDs |
| POST /v1/sessions | Create, returning sessionId |
| GET /v1/sessions?limit=&cursor= | Page through unarchived top-level sessions with an optional derived title |
| GET /v1/sessions?latest=true | Return only the newest unarchived top-level session by creation time, or an empty list |
| GET /v1/sessions/{id} | Active session state |
| PUT /v1/sessions/{id}/title | Rename an ordinary chat with `{"title":"…"}`; returns the normalized title |
| DELETE /v1/sessions/{id} | Archive a top-level session and retain its data on disk |
| POST /v1/sessions/{id}/messages?id= | JSON content or multipart content/files/images. The optional `id` is a lowercase UUID chosen by the client; repeating it does not add a second message |
| GET /v1/sessions/{id}/events?after=&limit= | Durable events and nextCursor for active or cold sessions |
| GET /v1/sessions/{id}/transcript?before=&limit= | Web transcript, paged by whole turns for active and cold sessions |
| GET /v1/host/stream?cursors= | One account Host SSE per client, multiplexing session chat events, Team events, task catalog changes and transient plugin UI streams |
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
| POST /v1/accounts | Create an account by name. A duplicate name returns 409 |
| GET /v1/host | Runtime state for the selected account |
| GET /v1/host/files?path=&offset= | Read-only directory listing under the selected account's Host data root |
| GET /v1/host/schedules | Host task catalog with timing, destination, status, revision and execution activity |
| POST /v1/host/schedules | Create a task with a typed time rule and optional destination |
| GET /v1/host/schedules/list | Page and filter by activity |
| GET, PATCH /v1/host/schedules/{scheduleId} | Read one task or edit it with a PATCH action (`update`, `pause`, `resume` or `delete`) |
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

Team events share the existing account Host SSE: `event: host` carries `{ "type": "team.event", "data": { "type": "changed|live|resync|deleted", "teamId": "…", ... } }`. All Teams share that connection, including while their pages are closed. Reconnect starts with resync; clients reload public messages/state. No per-Team event connection is created.

The Team view also includes `flow`: the latest 120 group communication directions with actor IDs, kind, time, delivery state and optional question state. This projection excludes private-chat activity, internal message bodies and engine handles. Web/Desktop use it in the group-only collaboration panel; updates reuse the same account Host SSE.

Team run states include `blocked` for accepted work waiting on engine configuration. Runs expose an optional safe `failure` (`code`, `message`, `retryable`, `action`, `rejected`) and `failureStage` (`prepare`, `submit`, `execute`, `inspect`, `result`). `retryable` never triggers automatic resubmission; `rejected` certifies that Submit did not admit an input. Read failures remain unconfirmed, while engine terminal failures are reported as failed.

For multipart messages, send the `content` form field first, followed by mixed
`images` / `files` parts in upload order. The admitted user message contains the
image/file blocks in that same order, followed by the text block. This is also
the order stored in the session log and passed to the model. Both clients show
user attachments above the text; assistant block order is preserved.

For `POST /v1/accounts`, send `{"userId":"alice"}`. Account creation returns
the name with HTTP 201. User settings are owned by the Host and require it to be running.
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
`inline=1` to request an inline media response. Browser media elements may pass
`userId` in the query instead of `X-User-ID`, only on this inline GET/HEAD route;
other API calls still require the account header. Downloads retain attachment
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
| PATCH /v1/channels/{id} | Change `instructions`, `status`, `reply` or `grants` of one chat |
| DELETE /v1/channels/{id} | Delete one chat's messages, instructions and files |
| GET /v1/channels/{id}/messages?before= | Up to 50 stored messages before a sequence number |
| GET /v1/connectors | Available services, the OAuth redirect address and connected accounts |
| POST /v1/connectors | Connect an account with `{service, method, values, access}`; `service: "custom"` takes `name` and `url` of an MCP server |
| PATCH /v1/connectors/{id} | Change `name`, `values`, `access`, `index` or `shell` |
| DELETE /v1/connectors/{id} | Remove the sign-in and the searchable copy |
| POST /v1/connectors/{id}/sync | Start reading the account now |

A connection with `method: "app"` signs in through
`/v1/host/extensions/authorization` with the key `connector/{id}`. One with
`method: "signin"` signs in through `/v1/host/mcp/servers/{id}/authorize`. A
rejected change returns 400 with a readable `message`.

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
| GET /assets/plugins/{pluginId}/{file}?userId={account} | Route to the running Host and serve a declared latest icon/tutorial from the Host temporary assets cache; supports HEAD and video Range |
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
retains the last valid snapshot; before the first successful fetch, the market
returns `plugin_catalog_unavailable`. The market and its resources require a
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

The response has catalog, settings and status. status.packages describes real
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

Open the plugin market from the Web sidebar or the mobile Chat workspace menu.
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
own `sessionId`; `sessions.changed`, `schedule/changed` and `extensions.changed`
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

`GET /v1/clients` uses `X-User-ID`, does not start Host, and returns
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
uses `background_progress` to manage future work. When it calls `send_to_main`,
a durable `user/message` with source `agent-message` is admitted to the main
chat's next-turn Inbox and hidden by the public projection. The main Agent's
ordinary assistant reply then streams through the existing protocol.

## Feed, ideas, goals, library and memory

`/v1/board` holds the pages that the assistant keeps for the account. `GET
/v1/board` returns goals, ideas, feed posts, created pictures, the feed brief,
personality and check-in level, and whether background work is `running`. Goals,
ideas and posts have their own routes for changes. `GET
/v1/board/media/{id}?size=thumb` returns a small copy of a picture.

`GET /v1/board/memory` returns `user`, `notes` and a `revision`. Send that
revision with `PATCH /v1/board/memory` and only the texts that changed. A `409
memory_changed` means the assistant saved something since; read the memory again.

`GET /v1/board/notices?after=<seq>` lists messages that the assistant sent on its
own. Without `after` it returns only the latest sequence. Fields and responses
are in [OpenAPI](../api/openapi.yaml).

## Model endpoint protocols

`POST /v1/settings/models/endpoints` and `PATCH /v1/settings/models/endpoints/{endpointId}`
accept `protocol: "responses" | "anthropic_messages"` alongside `name`, `baseUrl`,
`apiKey` and `models`. Omitted protocol defaults to Responses for a new endpoint
and stays unchanged on an existing endpoint. GET settings returns protocol and
`hasApiKey`, never the stored key. A session continues to select only
`{ "endpointId": "...", "modelId": "..." }` through its `/model` endpoint.
Base URLs include the API prefix, such as `/v1`, but exclude `/messages` or
`/responses`. See [model provider configuration](providers.md#language-models).

## Spaces

Space metadata includes a display `title` and business `type`: dashboard, travel, shopping, reading, work, finance, health, game or other (default). Create/update accept `type`; clients map it to navigation icons without backend icon-library dependencies. Names retain their original language, and renaming does not infer a new type.

Personal web applications are built by the Agent's ordinary project tooling and published as complete static directories through the native space tool. The Host stores application files on disk; SQLite retains platform metadata, business JSON and SDK-upload processing state. Web/desktop render isolated frames and mobile uses WebView. Application-owned assets follow normal relative URLs, while SDK uploads remain independent runtime resources. Projects live under workspaces/spaces with shared node_modules and no chat binding. There are no candidate builds, release versions, rollback, backup subsystem, Agent actions, timed refresh or management page. The Host preinstalls React 19.3.1, Three.js 0.187.0 and ordinary development tools. See [implementation](spaces-implementation.zh-CN.md) and [developer reference](../internal/host/skills/space-builder/references/platform.md).

Live plugin observations use Host SSE `plugin.event` envelopes, separate from chat
history and cursors. See [live browser previews](browser-streaming.md) for the
browser protocol and card lifecycle.


### Team attachments and coordinator presentations

Team clients keep selected attachments locally until Send. They submit one multipart request to `POST /v1/teams/{team}/conversations/{conversation}/messages`: the first `content` field contains the JSON message object (`content` blocks and `targets`), followed by mixed `images` and `files` parts in selection order. The HTTP boundary reuses ordinary chat upload admission and the existing Host native image/file stores, then persists their opaque `resource` references with the message. Limits match ordinary chat: 20 images (50 MiB each), 8 other files (32 MiB each), 200 MiB total. Attachments precede text in the saved message. Text-only JSON requests remain supported. Failed sends retain the client draft and pending attachments. `GET /v1/attachments/{reference}?name=...` reads the existing stored file. There is no Team assets API or directory.

`GET /v1/teams/{team}/conversations/{conversation}/presentations` returns native present events for the selected conversation using the ordinary chat projection (`sessionId` plus projected `event`). It never activates a session or returns internal coordinator dialogue. The existing account Host SSE emits `team.presentation` with `{type:"presentation",teamId}` when a selected native conversation presents files; clients reload this read-only projection, including after reconnect. Presentations are not Team messages or group-context inputs.

`GET /v1/teams/{team}/conversations/{conversation}/sessions/{session}/files/content?path=...` reuses ordinary workspace-file reads, including video `inline=1`, Range and final-symlink restrictions. Files stay in the coordinator workspace. Member engine present events are not collected by Team.

The same presentation routes resolve private conversations to their own recorded native session references, including pre-reset runs, and group conversations exclusively to the coordinator. Native private execution uses the generic `team-direct` owner scope. Private invalidations contain a native `sessionId` and no `teamId`; group views ignore them. They never include file contents or execution text. Private file reads validate the conversation-to-session binding before applying the same workspace restrictions.


### Agent-facing standalone CLI

The Host image builds `cmd/kami` separately and installs it as `/usr/local/bin/kami`; `/usr/local/bin/host` remains the backend entrypoint and does not dispatch Team commands. CLI clients and the Host IPC server share only `internal/team/protocol` and use a local Unix socket. The default socket is `/root/harness/.dsh/team.sock`; custom layouts can supply `--socket`.

The only Team environment value is `KAMI_ID`, a public sender identifier (member Bot ID, or `coordinator:<teamId>`). Requests contain `botId`, `command` and command parameters. There are no CLI tokens, issued credentials, Socket environment variable or custom PATH injection. `kami team send --to coordinator --text '...'` and the other existing commands keep their form. Host resolves the ID to its current group binding. Generic `SessionOptions.Environment` settings are persisted by the engine with the execution session; standalone skills/help work without them.


Team execution sessions share `/root/harness/workspaces/teams/<teamId>/`, including the coordinator, group members and private chats. Team supplies the generic `SessionOptions.Workspace` creation parameter; the native adapter uses Host's existing workspace activation and restores CWD from the session header. Session IDs and contexts remain independent. Coordinator journals are stored under `.dsh/teams/<teamId>/coordinator/sessions/`; native member journals retain the regular `.dsh/sessions/` layout. Native `present` and file download use this shared workspace without collecting or copying products.

Team `execution.notice` events on the existing Host SSE carry `runId`, `conversationId`, `botId`, `status` and an optional safe `failure`. They are emitted only on a new failure/block/unknown/cancellation transition, never replayed from stored runs. Clients display the notification for three seconds; loading Team state does not create notifications.


### Team definitions and instance ownership

`GET /v1/teams/definitions` merges read-only embedded definitions with account-owned
`.dsh/team-definitions/library.json`. `POST/PUT /v1/teams/definitions/bots[/<id>]`
saves `{name,title,identity,avatarId?}`. Team definitions are saved through
`POST/PUT /v1/teams/definitions/teams[/<id>]` with
`{team:{name,instructions,botDefinitionIds},newBots?:[...]}`. Nested new Bots have
client-generated `user:<uuid>` IDs, so the references and new definitions commit
in one atomic file replacement. DELETE uses `/v1/teams/definitions/{kind}/{id}`;
referenced Bot definitions cannot be removed until user Team definitions replace
or remove their references. Built-in IDs start with `builtin:` and cannot be edited.

Clients resolve definitions once into the ordinary Team/Bot creation payload.
The new instance copies identity fields and has new member IDs. Definitions never
create conversations, execution sessions or workspaces. Later edits and deletions
of definitions do not alter running instances; `originDefinitionId` records only
provenance. `name` remains the mention label; `title` is a separate role label.
Conversation labels are derived from the current Team/Bot, not persisted a second time.
Messages retain the author's publication-time name and title. Team shared
`instructions`, individual identity and the typed member roster are assembled by
Team into a single standing context and actively pushed through `UpdateContext`.
Engine references, revisions and definition IDs are not part of the roster.

`DELETE /v1/teams/{id}?deleteWorkspace=false` durably withdraws Team admission,
stops/removes owned engine sessions (including reset sessions), deletes Team
records and coordinator journals, and emits `deleted` over the existing Host SSE.
Cleanup failures leave a non-executable Team that can be deleted again. Workspace
files are preserved unless `deleteWorkspace=true`; shared account uploads and
reusable definitions are retained. Exact application scope deletion belongs to
the engine adapter through generic `enginebridge.ScopeDeleter`; Team never
calculates native session journal paths.

The built-in roles and combinations were informed by OpenMausBot's Ready Bots and
community Engineering, Marketing, SEO, Competitor Watch, Inbox Follow-up and Video
teams. Their identity descriptions were rewritten for our existing Team CLI;
OpenMausBot-specific tools, Chief and default-responder protocols are not imported.
See [Ready Bots](https://github.com/milind-soni/OpenMausBot/blob/0674580efe916bd6853dcaa52ec452f4b052f10b/src/lib/ready-bots.ts)
and [community teams](https://github.com/milind-soni/openmausbot-teams/tree/39aa6538882af63c85448447ef29ef9657d406f9/teams).


Definition cards expose use actions separately from definition editing. Both built-in
and user Team cards create a running Team directly through `POST /v1/teams`.
Bot cards add a member to an explicitly selected existing Team through its ordinary
Bot endpoint. Neither action writes the definition library. Built-in cards have no
edit, delete or copy-as-custom action. Users create custom definitions from an empty
editor; only custom definitions have edit/delete controls. Custom Team definitions
can reference both built-in and user Bot definitions.


Team workspace views are retained per signed-in account after the first visit.
Navigation hides the page while preserving the selected Team/conversation, draft,
input attachments, loaded messages, reading position and definition-library controls.
Returning reconciles the cached view with fresh messages through the existing Host
SSE; this creates no second stream. Signing out discards the account-owned UI state.
Unreadable Team directories remain detectable in the internal file-store scan, but
are omitted from the public Team list and filtered by clients talking to older Hosts.
The unavailable marker means a read failed; it is not a deletion record.

Ordinary-chat clients retain `turn/end` events as execution facts, but never turn failures or interruptions into transcript messages. New live failure/interruption events produce local feedback for three seconds; HTTP history, older pages and SSE reconnect replay are silent. Local send/queue/stop failures use the same transient duration. No notification is written back to the Session log.
