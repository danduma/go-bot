# Kami plugin SDK

The SDK defines `ctx.host`, the asynchronous interface to the Go Host. Plugins
run as trusted JavaScript modules in the Host's shared Cordis process. Go owns
AgentLoop, Sessions, tool execution, permissions, sandboxing and persistence;
Cordis owns dependency injection and plugin lifetimes.

```ts
import type { Context } from '@kami/plugin-sdk'
export const inject = ['host']
export async function apply(ctx: Context) {
  await ctx.host.tools.register({
    name: 'ping', description: 'Contact an external integration.',
    inputSchema: { type: 'object', additionalProperties: false },
    async execute(args, call) {
      call.signal.throwIfAborted()
      return { content: [{ type: 'text', text: 'Hello' }] }
    },
  })
}
```

Declare `"kami": { "api": "1" }` in package.json. Compile TypeScript to JavaScript
before installing the package. For TypeScript development, use the repository-local SDK dependency shown in the
example project. The Host ships this package and its installer pins
`@kami/plugin-sdk` to that local copy, including when a business package declares
it as a peer dependency. No published npm SDK is required. Type-only imports are
removed during compilation; runtime exports such as `HostError` also resolve to
the Host-supplied SDK. The SDK itself is not a market plugin. Declare Cordis as an optional peer (and a
development dependency when compiling types), rather than a production dependency.
The Host supplies the shared Cordis module; user profiles use `autoInstallPeers: false`.

Normal users install reviewed releases from the project's reviewed remote plugin
market. See [catalog maintenance](../catalog/README.md) for publishing a real
business plugin to that list. Development examples are not market products;
arbitrary source inspection and full settings application are Host-private.

Go requests return Promises, including registration and queries. Live stream
`publish()` is a fire-and-forget notification and returns `void`. Await required
registrations during `apply`. Registrations are accepted individually; Cordis
withdraws their resources on disposal or initialization failure. This is not an
atomic batch activation or a rollback of external side effects.

Registration cancellation waits for Go to settle so a late accepted resource can
still be removed. Non-JSON values such as `Date`, `BigInt` or functions are
rejected instead of silently converted. Return explicit `null` for missing
records. Among callbacks invoked by Go, only authorization `run` may omit a
return value; ordinary Cordis `apply` functions retain their native semantics.

`ctx.host` exposes tools, Skills, appended prompts, credentials, authorization,
MCP, tool-bound approval requests and questions. See `index.d.ts` for signatures.
Tools return ordered text blocks and optional JSON data. Image attachments and
file presentation remain internal Go tools. There are no actions/storage APIs,
Agent/Session proxies, global guards, tool-stage middleware or cross-process next.

Use native Cordis `ctx.on` for the typed `host/*` state notifications. Their return
values do not affect execution. Native local business services and events retain
Cordis semantics. Plugin code can use its own libraries; the Go shell sandbox does
not isolate Node plugins from the container operating system.

## New external information

An enabled plugin can submit structured facts from its upstream native event
receiver:

```ts
const receipt = await ctx.host.proactive.notify({
  type: 'pull_request.review_submitted',
  occurredAt: '2026-12-03T10:00:00Z', // optional RFC3339 time
  data: { pullRequestUrl: 'https://github.com/owner/repo/pull/123' },
})
```

The Host supplies `source: {kind:'plugin', pluginId, instanceId}` and its receipt
time. Plugins cannot select an account, session or source. Events must contain
an object `data` and fit within 32 KiB; no generated summary is needed. An
accepted event offers a background research run immediately, bypassing the
conversation quiet window and minimum interval. The single driver processes
events serially, through the ordinary next-turn inbox and `user/message` with
the plugin source; it never interrupts a running turn. The same source is in
the model-visible JSON. Events are background facts, not user authorization.

The receipt is `{accepted:true}` or `{accepted:false,reason}` (`disabled`,
`not-ready`, `queue-full`). Acceptance does not mean research or user delivery
has finished. The runtime handoff is bounded at 64 pending events, with no
separate event store or restart replay guarantee. Disabled research is never
implicitly enabled. Actual details remain queryable through normal tools/Skills.

The legacy `changed()` method still signals a windowed, payload-free check;
new external event integrations should use `notify()`. Installation alone does
not subscribe to third-party events. Event reception is optional: the initial
native integrations are selected GitHub PR events and Gmail new inbox mail.
No dynamic prompt/context contribution or common webhook receiver is needed.

## Plugin display metadata

Ship plugin.json with the package. It declares name (original product name),
bilingual description (`en`, `zh-CN`), icon, version, maintainer and license.
The independent plugin release workflow reads this file and checks version/license against
package.json. Clients render those fields rather than maintaining capability
lists or product copy in components. Host package inspection supplies actual
installed versions; Controller reports availableVersion only for a newer reviewed
SemVer release. Updating reuses the package installation pipeline and preserves
the enabled flag.

## Package installation and activation

Users select one version and enabled flag per reviewed catalog package. Redis
stores that selection only. Go Host serializes operations and waits for pnpm to
install each package and its dependencies. Custom dependency setup belongs in
standard package.json lifecycle scripts, for example:

```json
{"scripts":{"postinstall":"node ./scripts/install.mjs"},"kami":{"api":"1"}}
```

The reviewed catalog's private builds list grants exact pnpm allowBuilds entries
for that package or explicitly versioned dependency scripts. Public clients
cannot grant script permissions. Unapproved required builds fail installation;
inspection always disables scripts. pnpmfile hooks remain disabled. Side-effect
caching is disabled because first-party CLI installers change global locations.

A package's postinstall must be idempotent and verify its dependencies before
exiting successfully. Go waits for the same pnpm operation; there is no custom
kami.install API or second installer callback. Native scripts run as trusted
container processes and are cancelled with the package operation. They must not
wait for credential prompts; service authorization happens after activation.

Cordis apply only checks local prerequisites and registers capabilities. Disposal
withdraws registrations without uninstalling software. Uninstall withdraws the
Cordis entry and removes the wrapper with pnpm; credentials, workspaces and
shared/global CLI dependencies are retained. See the first-party packages in the [plugin repository](https://github.com/danduma/kami-plugins).

## Authorization interactions

A plugin registers only the authorization methods its integration implements.
The built-in clients show those methods in that plugin's detail page; they do
not infer OAuth support or display a fixed API-key form for every plugin.
After the user chooses a method, the plugin's `run(session)` requests any inputs
with `await session.prompt(...)` (`text`, `secret` or `select`). The answer
resumes that Promise. Validate it with the service before `session.commit(...)`;
ordinary flows complete only after a committed credential. Native CLI integrations
can instead register `inspect({signal})` and `disconnect({signal})`: after `run`,
Go requires `inspect` to report `{configured:true,accountLabel?}`. Do not create a
fake grant to satisfy completion. `disconnect` performs the CLI logout; Go checks
that `configured` is false. Both callbacks return Promises and stay in the plugin. These inputs are not chat
messages and are not added to model context. Closing the client panel preserves
an active attempt; cancelling explicitly withdraws it. Attempts are transient
Host state and do not survive a Host restart.

Business OAuth implementations can request a controlled browser callback:

```ts
const callback = await session.callback({ state })
// Use callback.url as the provider redirect_uri and session.notify({ message,
// url }) to show the provider's authorization URL.
const query = await callback.wait()
```

Generate `state` and the PKCE verifier with the provider's library. The Host
matches state and accepts a callback once; the plugin remains responsible for
issuer and provider-error validation, PKCE/token exchange, scope checks, refresh
and credential format. Receiving a callback does not save a token or mark the
attempt authorized. Do not put tokens or secrets in notices. Browser callbacks
require HTTPS or localhost HTTP. MCP wrappers use Go's existing MCP OAuth client
rather than implementing this provider flow again.

X and Google Workspace collect each user's own developer application configuration
during authorization. Google requires a downloaded Desktop OAuth client JSON on
first connection and reuses it from the native gws directory thereafter. A text/secret
prompt may set `webInput: "json-file"`: Web offers a JSON file chooser, parses the
file locally and sends the JSON as the same prompt answer; mobile retains the
normal text/secret input. The file is not stored as a chat attachment. The
[connection guide](../../docs/plugin-account-setup.md) explains both. Account tokens
remain in the native CLI store. `ctx.host.info().instanceId` identifies the caller's
existing Cordis instance when filtering Host state notifications; it does not add
another plugin lifecycle manager.

Plugin display metadata can include `tutorials`, an array of
`{language: "en" | "zh-CN", title, video, poster?}`. Media paths refer to backend
plugin assets, for example `/assets/plugins/x/account-setup.zh-CN.mp4`. Only
publish a tutorial entry once its video exists and has been reviewed for exposed
credentials. Web and mobile choose the local interface language, then English,
then the first supplied tutorial. The clients do not hardcode provider media.

### Native loopback authorization callbacks

A `text` prompt can include `loopback: { authorizationUrl, redirectUri, state }`,
using the values from the CLI's current login URL. Desktop and Mobile bind a
temporary loopback receiver before opening the browser, validate the path/state,
and submit the complete callback URL through the normal attempt/prompt answer
API. Web retains the ordinary text prompt. The CLI still owns token exchange, refresh and persistence, including its
existing PKCE implementation where provided. The receiver expires after five minutes and closes on
cancel or panel disposal. Failed or cancelled attempts can be restarted with a
fresh login URL. Do not put codes, callback answers or tokens in notices or logs.

## Live client streams

Plugins can publish transient UI observations through the existing RPC and Host
SSE connection. These messages do not enter Agent context or conversation history.

```ts
const stream = await ctx.host.streams.register({
  name: 'browser',
})
stream.publish({ type: 'session.added', agentSessionId: 'chat-id', browserSession: 'travel' })
stream.publish(frame, { replaceKey: 'frame/travel' })
```

Registration is asynchronous; `publish()` returns `void` and sends a JSON-RPC
notification without a response. Clients receive live pushes without initialization
queries or snapshots. The Host attaches the plugin package,
instance ID and channel to `plugin.event` data and forwards the JSON unchanged.
Disposal emits `{type:'stream.closed'}`. Plugins own upstream connections and
resource cleanup; clients own interpretation and presentation.

Messages, including the RPC envelope, must fit within 16 MiB. Pending sends and
SSE readers have bounded queues; slow consumers may miss observations. A
`replaceKey` replaces a pending observation with the latest one for that key.
There is no durable replay or delivery acknowledgement. Use ordinary tool
results or the appropriate persistent service when that guarantee is needed.

A stream may also provide `request(message, {signal})` for explicit client
interactions. The existing Controller forwards
`POST /v1/host/plugins/streams/request` with `{instanceId, channel, message}` to
that live callback. Input is bounded to 64 KiB and callbacks have a 15 second
request deadline. The plugin validates its own actions and resource ownership;
the generic Host transport does not interpret UI commands. Browser tab selection
uses this callback, while its real-time messages remain response-free pushes.
