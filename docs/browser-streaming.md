# Live browser previews

Each Agent Session has its own `AGENT_BROWSER_SOCKET_DIR`. The executor derives
a stable short directory under `/tmp/agent-browser/` and writes `owner.json` with
its full `agentSessionId`. The shortened directory keeps named Unix sockets
within Linux's path limit; ownership is checked before reuse. Different Agents,
including children and the background Agent, do not share their default browser
directories. Ordinary Shell commands inherit the directory automatically.
Restricted Shell commands retain their existing sandbox override.

The agent-browser plugin owns discovery, upstream daemon WebSockets, reconnection,
and browser cleanup. It scans the owned directories for `.stream`/`.pid`, attaches
the directory's Agent identity to observations and configures the daemon's native
30 minute idle timeout. Agent CLI commands can close browsers explicitly. Plugin
disposal closes browsers in each known directory. Small owner records remain so
still-running Agent environments continue to work after plugin reactivation.
The Host does not poll or connect to browser daemons.

## Transport

Plugin notifications use the existing Unix socket JSON-RPC and `/v1/host/stream`
SSE, forwarded by the Controller. The RPC limit is 16 MiB including the envelope.
A `plugin.event` contains `plugin`, `instanceId`, `channel: "browser"` and a
plugin-owned `message`:

```json
{
  "type": "session.event",
  "agentSessionId": "harness-session-id",
  "browserSession": "default",
  "event": { "type": "command", "id": "operation-id", "action": "navigate" }
}
```

The plugin forwards daemon events unchanged. `agentSessionId` is the owning
Harness Session, `browserSession` is the CLI name inside its isolated directory,
and `event.id` pairs an operation with its result. No chat/turn data is added to
the upstream browser protocol.

There is no browser `sessions` snapshot or `initial()` registration. Opening an
SSE connection never asks the browser plugin for a list. `session.added` is still
pushed when a daemon is discovered or reconnected, and is idempotent. A real
operation can create state before `session.added`; no business ordering or replay
is required. Pending frames may be coalesced, queues are bounded and discovery
can miss the first command.

## Frontend state and timeline

The existing SSE receiver forwards messages to mounted chat listeners. Each chat
has its own `SessionBrowserState` and only processes its own `agentSessionId`.
The receiver holds no global browser registry. Browser data and page placements
are transient presentation state and never enter journals or model context.

| Incoming message | State and card behavior |
| --- | --- |
| `session.added` | Create missing state only; existing state is preserved; do not insert a card |
| Actual browsing `command` / `result` | Create state if needed; insert a missing card on the visible owning page, otherwise update its latest operation |
| `frame`, `frame_clear` | Update the existing state's image; never insert a card |
| `tabs`, `url`, `status`, connection changes | Update existing state; never insert a card |
| Stream configuration, credentials and daemon introspection commands | Do not create cards or replace the latest browsing operation |
| `session.removed` / `stream.closed` | Remove matching state and cards |

The first real operation inserts a browser card at the current content-block
boundary in the chat timeline. Display-block grouping respects that boundary while keeping a single Assistant
reply and avatar; later steps render after the inline card. The card stays at that position;
new messages follow it. There is no separate browser region. Hidden pages do not
create cards. Returning to a page or reconnecting does not restore cards from
live instances or old history. Dismissal suppresses that operation's late result;
a new operation can show the card again.

State keeps only `latestOperation`; there is no operation history list. Results
update their matching current operation and cannot overwrite a newer command.
A result received as the first observed operation can still create a card.
The tested upstream CLI 0.45.0 misreports `result.success` for successful actions,
so cards show running/finished rather than inferring failure from that flag.
Original Shell tool records remain unchanged.

## Card and browser detail

The chat card follows the App card: rounded gray shell, 8:5 live preview and
bottom icon/title/status row. Its preferred width is 352px (App uses 304px),
clamped to the conversation width. It shows the currently browsed page and only
the latest operation. Browser identifiers, tab lists and histories do not occupy
the conversation card.

Clicking opens a browser detail view with every tab, the active URL and full live
page. Selecting a tab really switches that browser, including pages that have
not been previewed yet. Web/Desktop support zoom controls and scrolling; native
supports zoom controls, pinch/pan and dismissal. There is no operation history
in the detail view either.

Tab selection uses the generic plugin stream request capability:

```json
POST /v1/host/plugins/streams/request
{"instanceId":"agent-browser","channel":"browser","message":{"action":"select-tab","agentSessionId":"harness-session-id","browserSession":"default","tabId":"t1"}}
```

Host/Controller forward this to the channel's optional SDK `request` callback.
Only the browser plugin understands the action: it validates the known owned
browser and live tab, then calls the CLI with that directory. This does not
create an Agent tool call or conversation event. It can change the active tab,
so a person viewing tabs and an Agent operating the same browser see the same
page. It does not expose arbitrary CLI execution.
