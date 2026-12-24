# CLI Agents Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use ultrapowers:subagent-driven-development (recommended) or ultrapowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Every worker Kami delegates to is a real coding CLI (Codex, Claude Code, `agy`, OpenCode) running in the Host container, on any of several signed-in accounts. Kami keeps the CLIs up to date and gives its orchestrator tools to run them.

**Architecture:** Kami's own harness stays only as the orchestrator: main chat, team coordinator, channels and proactive work. One `cliagent` engine implements the existing `enginebridge` contract and talks to each CLI through a small driver, using the protocol that CLI handles best. A `cliagents` manager owns installs, updates, accounts, sign-in, model lists and quota. The orchestrator, HTTP API, `kami` command and UI all call that manager.

**Tech Stack:** Go 1.26, `enginebridge`, `modelcontextprotocol/go-sdk` (already a dependency), React/TypeScript, Expo/React Native, Docker (Debian trixie, Node 24).

**North Star Product:** One assistant that knows every coding agent and subscription its owner has, picks among them, steers them while they work, and stays current with new CLI and model releases without the owner doing anything.

**Current Milestone:** All four CLIs with several accounts each, automatic updates, live models and quota, mid-task messages, Kami's tools inside the CLIs, orchestrator tools, Teams and `workflow` running on CLIs, native workers removed, and web, desktop and mobile screens.

**Future Product Direction (context only):** The orchestrator itself might later run on a CLI too. The driver contract does not prevent that.

**Final Functionality Standard:** A user signs in to two Codex accounts and one Claude account from the browser or phone. They ask Kami for work, watch it run on both CLIs at once, redirect one mid-task, and get both results in chat. The accounts, sessions and installed tools survive a Host image update.

---

## Decisions

| Topic | Decision |
| --- | --- |
| Native worker | Removed. There is no fallback to it. |
| API-key users | OpenCode, set up automatically from the keys already saved in Kami's model settings. |
| Google | `agy`, not Gemini CLI. |
| Claude Code | Scarlet's way: run the real, unmodified `claude -p` with `stream-json`. No Agent SDK and no ACP adapter. |
| Codex | Scarlet's way: `codex app-server` (JSON lines over stdio). |
| `agy` | ACP: `agy acp`. |
| OpenCode | Its own local server: `opencode serve`. Its ACP mode refuses messages while a task runs; the server accepts them. |
| Other ACP agents | The ACP driver takes any command, so one more agent is a settings entry. |
| Anything else | Installed and run from the shell. Its files now survive image updates (Task 13). |
| Updates | Automatic. No setting and no button needed. |
| Permissions inside workers | No approval prompts. The process starts through the same executor as Kami's shell, so a restricted session stays restricted. |

## Verified facts

Checked on 2026-12-24 with codex 0.180.0, Claude Code 2.1.357, agy 1.6.4 and OpenCode 2.0.32 on macOS. Sending a second message during a running `sleep`:

| CLI | How | Result |
| --- | --- | --- |
| Codex | `turn/steer {threadId, expectedTurnId, input}` | Joined the same turn and was obeyed. |
| Claude | another `user` line on stdin | Joined after the current tool finished and was obeyed. |
| `agy` | second `session/prompt` | First request ended at once with `end_turn`; the second carried the rest of the turn and was obeyed. |
| OpenCode ACP | second `session/prompt` | Refused: "Session already has an active ACP prompt". |
| OpenCode server | `POST /api/session/{id}/prompt {"delivery":"steer"}` | `session.inbox.delivered` fired at the next step and it was obeyed. |

Also confirmed:

- Claude keeps the `uuid` we put on a `user` line and echoes it with `--replay-user-messages` at the moment the message enters the conversation. A message that misses the turn starts a new one in the same process: `result`, replay, `result`.
- Claude's `control_request {"subtype":"interrupt"}` stops the turn and the process stays usable.
- Claude's `control_request {"subtype":"initialize"}` returns `models` with effort levels, without a model call.
- Quota reads worked live for Codex, Claude and `agy` (commands in Task 6).
- `claude auth login --claudeai`, `agy login --no-browser` and `codex login --device-auth` work over plain pipes. They print a link and wait. No terminal emulation is needed. Codex also offers the same flow as `account/login/start {"type":"chatgptDeviceCode"}`, returning `verificationUrl` and `userCode`.
- Sources of new versions: npm for `@openai/codex` and `@anthropic-ai/claude-code`; `https://opencode.ai/update/api/latest/cli/npm` names OpenCode's package and version (now `@opencode/cli` 2.6.7, **not** `opencode-ai`, which is the old 1.x line); `https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/linux_{amd64,arm64}.json` gives `agy`'s version, URL and sha512.

Not yet checked, so the named task starts by checking it: the four CLIs on Linux as root (Task 2), OpenCode 2.6.7's server API (Task 5), completed sign-ins inside the container (Task 6).

## File map

**Create**

| Path | Responsibility |
| --- | --- |
| `internal/cliagents/spec.go` | The four CLI definitions: binary, version source, install method, home variables, driver, sign-in. |
| `internal/cliagents/store.go` | `agents.json`: accounts, order, notes, custom ACP agents, installed versions. Atomic writes. |
| `internal/cliagents/install.go`, `update.go` | Staged installs, switch, pruning; the update loop. |
| `internal/cliagents/environment.go` | Private home and environment per account. |
| `internal/cliagents/signin.go` | Sign-in attempts: link, code, result. |
| `internal/cliagents/status.go`, `quota.go`, `models.go` | Cached models and quota per account. |
| `internal/cliagents/pick.go` | Chooses an account. |
| `internal/cliagents/manager.go` | The one service everything else calls. |
| `internal/cliagents/driver/driver.go` | Driver contract and event types. |
| `internal/cliagents/driver/{process,claude,codex,acp,opencode}.go` | Process handling and one file per protocol. |
| `internal/engineadapters/cliagent/{engine,session,journal,recovery}.go` | `enginebridge` engine over the drivers. |
| `internal/cliagents/tasks/{service,tools,worktree}.go` | Delegated tasks and the orchestrator's tools. |
| `internal/kamitools/{server,socket,catalog}.go`, `internal/cli/mcp.go`, `internal/cli/agents.go` | Kami's tools for the CLIs; `kami mcp`; `kami agents`. |
| `internal/host/cli_agents.go`, `internal/host/persistent_home.go` | Wiring (keeps `host.go`, 814 lines, from growing) and the persistent home. |
| `internal/httpapi/agents_http.go` | `/v1/agents/*`. |
| `internal/testsupport/clifixture/` | Test program that replays recorded CLI conversations. |
| `frontend/src/api/agentCalls.ts`, `agents.ts` | Shared calls and types, as with `connectionCalls.ts`. |
| `frontend/src/settings/Agents.tsx`, `AgentSignIn.tsx`, `agents.css`; `frontend/src/agents/AgentsManager.ts`, `TaskCard.tsx` | Settings page, sign-in dialog, shared state, card in chat. |
| `mobile/src/agents/{Agents,AgentSignIn,TaskCard}.tsx` | The same on the phone. |
| `docs/agents.md` | User and developer guide. |

**Modify:** `enginebridge/engine.go`; `internal/team/{domain,service}`; `internal/host/{host,team_coordinator,agent_presets}.go`; `harness/tools/{subagent,workflow}.go`; `harness/workflow/script.go`; `harness/assembly/native_runtime.go`; `internal/hostruntime/native_runtime.go`; `internal/executor/{shell_env,builder,executor_linux}.go`; `build/Dockerfile.host`; `api/openapi.yaml`; `frontend/src/team/TeamSetup.tsx`; `frontend/src/App.tsx`; `mobile/src/Me.tsx`; `frontend/src/i18n/*`; `docs/{architecture,configuration,providers,README}.md`; `THIRD_PARTY_NOTICES.md` (Scarlet, MIT, for ported code).

**Delete:** `internal/hostruntime/native_subagents.go`, `native_child_recovery.go`, `harness/tools/subagent_preset.go`, their tests, and the child constructors in `harness/assembly/native_runtime.go`. Old child sessions on disk stay readable.

No file passes 1,200 lines. `native_runtime.go` (1,356) shrinks when the child methods go; Task 9 checks it ends below 1,200 and splits it if not.

`.gitignore` already covers `.cache/`. Recorded fixtures are committed after removing emails, account ids and tokens.

## Data on the volume

```text
/root/harness/.dsh/agents/
  agents.json                     accounts, order, notes, custom agents, versions
  installs/<cli>/<version>/       never changed after install
  installs/<cli>/current          link to the version in use
  bin/{codex,claude,agy,opencode} links through `current`; on every shell's PATH
  accounts/<cli>/<accountId>/     the CLI's own login, sessions and config
  sessions/<sessionId>/           session.json and journal.jsonl, written by Kami
/root/harness/home/               HOME for shells and CLIs (Task 13)
```

Kami never reads or copies login tokens. Each CLI keeps its own files in its own folder.

| CLI | Private folder through | Also set |
| --- | --- | --- |
| Codex | `CODEX_HOME` | `-c cli_auth_credentials_store="file"` |
| Claude | `CLAUDE_CONFIG_DIR` | `IS_SANDBOX=1` (the Host runs as root), `DISABLE_AUTOUPDATER=1` |
| `agy` | `HOME` and `XDG_*` | `AGY_CLI_DISABLE_AUTO_UPDATE=1` |
| OpenCode | `XDG_CONFIG_HOME`, `XDG_DATA_HOME`, `XDG_STATE_HOME`, `XDG_CACHE_HOME` | `OPENCODE_DISABLE_AUTOUPDATE=1`, a random server password |

For every CLI, remove `OPENAI_API_KEY`, `CODEX_API_KEY`, `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `CLAUDE_CODE_OAUTH_TOKEN`, `GEMINI_API_KEY` and `GOOGLE_API_KEY` from the inherited environment, because a key there silently replaces the subscription login. Remove `HOST_API_TOKEN` too.

## Core contracts

```go
// internal/cliagents/driver
type Driver interface {
	// Open starts the CLI and opens or resumes a session. It does not start a turn.
	Open(ctx context.Context, o Options) (Conn, error)
	// Check runs the opening handshake only. The updater uses it on a new version.
	Check(ctx context.Context, env Environment) error
	Models(ctx context.Context, env Environment) ([]Model, error)
	Quota(ctx context.Context, env Environment) (Quota, error)
}
type Options struct {
	Environment Environment // binary, variables, private folder, process starter
	SessionID   string      // the CLI's own id; empty for a new session
	Workspace   string
	Model, Effort string
	Context     string      // standing instructions, used when the session is created
	Tools       ToolServer  // the `kami mcp` command and variables
}
type Conn interface {
	SessionID() string
	Send(ctx context.Context, m Message) error  // starts a turn
	Steer(ctx context.Context, m Message) error // joins the running turn; ErrNoTurn if there is none
	Interrupt(ctx context.Context) error
	Events() <-chan Event
	Close() error
}
type Message struct{ ID, Text string; Images, Files []string }
type Event struct {
	Kind      string // session, applied, text, reasoning, tool.started, tool.ended, usage, quota, turn.started, turn.ended, exited
	MessageID string // applied: this message is now in the conversation
	Text, Label string
	Outcome   string // turn.ended: completed, cancelled, failed
	Failure   *enginebridge.Error
	Usage     *Usage
	Quota     *Quota
}
type Model struct{ ID, Name, Description string; Efforts []string; Default bool }
type Window struct{ Name string; UsedPercent float64; ResetsAt time.Time } // "5h", "weekly", "weekly opus"
type Quota struct{ Known bool; Plan string; Windows []Window; Blocked bool; CheckedAt time.Time }
```

```go
// enginebridge: SessionOptions gains
Agent AgentChoice `json:"agent"`
type AgentChoice struct {
	Account string `json:"account,omitempty"` // empty: Kami picks
	Model   string `json:"model,omitempty"`   // empty: the CLI's default
	Effort  string `json:"effort,omitempty"`
}
```

One engine is registered per CLI, with ids `codex`, `claude`, `agy` and `opencode`, plus one per custom ACP agent. Features: resume, inspect, live, context, resources, boundary delivery. `Interactions` is false: workers ask through Kami's tools (Task 8), so questions reach the orchestrator or the user in one way.

## State rules

- `journal.jsonl` is the truth about a run. The live process is only a source of events. `Inspect` and `Result` read a projection of the journal and work with no process running.
- Every message has an id made by Kami before it is sent. The order on disk is `input` → `sent` → `applied` → `turn.ended`.
- A steer becomes `applied` only when the CLI confirms it. Until then it is `pending`. It is never sent twice within one process.
- If the turn ends before a pending steer is applied, that message starts the next run and `DeliveryState.Run` points to it.
- Standing context is given when the session is created. When it changes, the new text goes at the front of the next message as "Updated instructions from Kami". This is the same for all CLIs, and it matters for Claude, whose system prompt is recorded once per conversation and reused on resume.
- UI snapshots carry a `revision` that only rises. The client drops an older one. Events carry the task id and revision; after a reconnect the client reloads the snapshot.

## Named events

Written to the Host log as JSON lines and sent on the existing Host event stream:
`agent.install.started|completed|failed`, `agent.update.found|started|completed|failed|held`, `agent.models.changed`, `agent.signin.started|link|completed|failed|expired`, `agent.account.signed_out|removed`, `agent.quota.changed|exhausted|reset`, `agent.task.queued|started|steered|moved|quiet|completed|failed|cancelled|recovered`.

Failures carry the CLI's own error text, exit code and the last 40 lines of stderr through to the UI.

---

### Task 1: Definitions, store and environments

**Files:** `internal/cliagents/{spec,store,environment}.go` and tests.

- [ ] Write failing tests: the store survives a reopen; two writers do not lose an account; a crash between the temporary file and the rename keeps the old file; an unknown newer field is preserved on rewrite; two Codex accounts get different `CODEX_HOME` values; every key listed above is absent from a CLI's environment; `agy` gets a private `HOME`.
- [ ] Implement `Spec`, `Store` and `Environment(cli, account)`. An account has `id`, `cli`, `name`, `note` ("when to use it"), `enabled`, `source` (`signed-in` or `kami-settings`), `createdAt`. Ids are short random strings, never an email.
- [ ] In each account folder link `skills` (Claude) or `.agents/skills` (others) to `/root/harness/.agents/skills`, so skills installed in Kami appear in every CLI. Test each link path against the installed CLI and record it in `spec.go`.
- [ ] Run `go test ./internal/cliagents/...`. Commit `feat(agents): store CLI accounts and their environments`.

### Task 2: Install and automatic updates

**Files:** `internal/cliagents/{install,update}.go`, tests, `internal/testsupport/clifixture/registry.go`.

- [ ] Check first, in the built Host image on amd64 and arm64: install each CLI, run `--version` as root, and run Claude with `--permission-mode bypassPermissions` and `IS_SANDBOX=1`. Record the installed sizes in `docs/agents.md`.
- [ ] Write failing tests against a local registry and manifest server: install, same version is a no-op, a bad sha512 is refused, a failed download leaves `current` alone, a failed `Check` leaves `current` alone and marks that version `held`, a newer version is tried after a held one, a version used by a running process is not pruned, two callers share one install.
- [ ] Install npm CLIs with `npm install --prefix <staging> --no-audit --no-fund <package>@<version>` and install scripts on (Claude's package needs its script). Install `agy` from its manifest with the sha512 check. Then run `--version` and `Driver.Check`, rename staging to `installs/<cli>/<version>`, and swap the `current` link by rename.
- [ ] Install a CLI when its first account is added or the orchestrator asks. Nothing is downloaded for a CLI nobody uses.
- [ ] Update loop: one minute after Host start, then every 6 hours, for each installed CLI; after a network failure retry in 15 minutes. After a switch, reload the model list of every account of that CLI and emit `agent.models.changed` with what was added and removed.
- [ ] Running processes keep the version they started with, because their folder is not touched. New turns use the new one. Keep the current version, the previous one and any in use; prune the rest.
- [ ] If a new version fails its first three real turns with a protocol error (not a quota, sign-in or network error), switch `current` back, mark the version `held` and tell the orchestrator.
- [ ] Commit `feat(agents): install CLIs and keep them up to date`.

### Task 3: Driver contract and Claude

**Files:** `internal/cliagents/driver/{driver,process,claude}.go`, tests, `internal/testsupport/clifixture/`.

- [ ] Build `clifixture`: a program that reads a recorded conversation, checks what it receives and replays the answers with timing. Record real runs for: a plain turn, a tool call, a steer, a late steer, an interrupt, a quota failure, a signed-out failure and a resume.
- [ ] `process.go`: start through the executor `Builder` with the parent session's permission mode; own process group; drain stderr into a ring buffer; read lines with `bufio.Reader`, without a length limit (events can be many megabytes); stop with SIGTERM, then SIGKILL after 5 seconds; always reap.
- [ ] Write failing Claude tests: arguments, resume, a steer marked applied on replay, a late steer reported as a new turn, an interrupt reported as `cancelled` and not `failed`, a partial last line on exit, and `error_during_execution` with a quota reason.
- [ ] Implement with Scarlet's `runners/claude.ts` as the reference and these arguments:

```text
claude -p --input-format stream-json --output-format stream-json --verbose
  --include-partial-messages --replay-user-messages
  --mcp-config <file> --strict-mcp-config
  --append-system-prompt-file <file> --exclude-dynamic-system-prompt-sections
  --permission-mode bypassPermissions --disallowedTools AskUserQuestion
  [--resume <id>] [--model <id>] [--effort <level>]
```

- [ ] Leave out Scarlet's `--restricted`, `--disable-slash-commands`, `--tools` list and sandbox settings. Scarlet uses them because its agent only edits video; Kami's workers need the full tool set and skills.
- [ ] Keep stdin open for the whole turn. Close it only when a `result` has arrived and every sent `uuid` has been replayed. The next turn starts a new process with `--resume`.
- [ ] Read `rate_limit_event` into `Quota`, and `initialize` into `Models`.
- [ ] Commit `feat(agents): run Claude Code as a worker`.

### Task 4: Codex and ACP drivers

**Files:** `internal/cliagents/driver/{codex,acp}.go` and tests.

- [ ] Codex tests: events that arrive before the `turn/start` reply; a steer with the right `expectedTurnId`; a steer refused because the turn just ended becomes the next turn; `error` with `willRetry` does not end the turn; `turn/interrupt`; `thread/resume`; an unknown server request gets a JSON-RPC error instead of silence.
- [ ] Implement Codex from Scarlet's `codexAppServer.ts`: `initialize` with `experimentalApi`, `initialized`, `thread/start` or `thread/resume` with `developerInstructions`, `approvalPolicy: "never"` and `sandbox: "danger-full-access"`, then `turn/start` with `effort`. Pass Kami's tools with `-c mcp_servers.kami.*`. One process per session, closed after 5 idle minutes.
- [ ] ACP tests: session new and resume, model and effort through `configOptions`, permission requests answered with the first `allow` option, cancel, and the `agy` steer. In that steer the first request's `end_turn` must **not** end the run; the run ends with the newest request.
- [ ] Implement ACP v1 over stdio in `acp.go` with only the methods used. Take the command from the spec, so custom ACP agents use the same code. An agent that refuses a second prompt gets the message as its next turn.
- [ ] Commit `feat(agents): run Codex and ACP agents as workers`.

### Task 5: OpenCode driver

**Files:** `internal/cliagents/driver/opencode.go` and tests.

- [ ] Check first: start the current OpenCode release, save its `/openapi.json`, and compare the operations below with the 2.0.32 behaviour. Record fixtures from the current release.
- [ ] Tests: the server starts on a free port with a password; a prompt with our message id; a steer applied on `session.inbox.delivered`; ends on `session.execution.succeeded`, `failed` and `interrupted`; the event stream drops and reconnects without losing the end of the turn (reread `/message`); a permission request is answered.
- [ ] Implement: one `opencode serve --hostname 127.0.0.1` per session, because the Kami tool settings belong to the server and not the session. Use `POST /api/session`, `/prompt` with `delivery: "steer"`, `/interrupt`, `/model`, and `GET /api/event`. Close after 5 idle minutes.
- [ ] Write the account's config with Kami's MCP server, all permissions allowed and the question tool off.
- [ ] Commit `feat(agents): run OpenCode as a worker`.

### Task 6: Sign-in, models and quota

**Files:** `internal/cliagents/{signin,models,quota,status}.go` and tests.

- [ ] One sign-in attempt has `id`, `cli`, `accountId`, `state` (`installing`, `waiting`, `checking`, `done`, `failed`, `expired`), `url`, `userCode`, `needsCode`, `error`. It ends after 15 minutes. A new attempt for the same account cancels the old one.
- [ ] Commands: Codex `account/login/start {"type":"chatgptDeviceCode"}`; Claude `claude auth login --claudeai`, paste the code to stdin; `agy login --no-browser`, paste the code or full callback URL; OpenCode `/api/integration/{id}/connect/oauth` and `/complete`, or `/connect/key`.
- [ ] After success, read who it is: Codex `account/read`, `claude auth status`, `agy login --status`, OpenCode `/api/credential`. If that login already exists under another account of the same CLI, say so and keep the older one.
- [ ] A failed sign-in for a new account removes its folder. A failed sign-in for an existing account leaves its old login working: sign in into a temporary folder and swap it in on success.
- [ ] OpenCode account "From your model settings": when Kami has an API key saved in model settings, create it automatically and refresh it when those settings change. Known services use `/connect/key`; custom addresses are written as a provider in its config.
- [ ] Quota reads, 15-second limit each, ported from longevidence-challenge `worker.py`:
  - Codex: `account/rateLimits/read`; keep stdin open until it answers; accept a single window (one plan returned only `weekly`).
  - Claude: `control_request` `{"subtype":"get_usage","detached":true,"skip_behaviors":true}` on `claude -p … --no-session-persistence`.
  - `agy usage --json`.
  - OpenCode: `GET /api/experimental/usage/limits`; API keys have no limit to show, so `Known: false`, displayed as "Pay as you go".
- [ ] Refresh quota from the live events during runs, after every run, when a reset time passes, and on request if older than 60 seconds. Accounts used in the last day also refresh every 15 minutes.
- [ ] Models: Claude `initialize`; Codex `model/list` with `nextCursor`; `agy` from `configOptions`; OpenCode `/api/model`. Refresh after sign-in, after an update, and daily. Keep the last good list when a refresh fails.
- [ ] Commit `feat(agents): sign in to several accounts and read their models and quota`.

### Task 7: Engine, journal, recovery and account choice

**Files:** `internal/engineadapters/cliagent/*`, `internal/cliagents/{pick,manager}.go`, `enginebridge/engine.go`, tests.

- [ ] Run the engine contract tests used for `nativehost` against `cliagent` with `clifixture`, plus: `Submit` while a turn runs waits for its own turn; `Deliver` joins; `InspectDelivery` for a late steer returns the next run; `CancelDelivery` works only before sending; `DeleteScope` stops processes and removes sessions; `Result` works after a restart.
- [ ] Render inputs as text in the same form as `nativehost.encodeInput`. Attachments are copied into `sessions/<id>/files/` and named by path; images also go through the protocol where the CLI takes them.
- [ ] Final output is the last assistant message of the run. If a completed turn has no text, use a short list of what the tools did. Never report an empty success.
- [ ] Map failures to the existing codes: `authentication_required`, `quota_exceeded` (with the reset time), `rate_limited`, `model_unavailable`, `context_limit`, `network_error`, `engine_unavailable`, `execution_failed`.
- [ ] Picker, when no account is named: skip signed-out, disabled and used-up accounts; prefer the most quota left in the tightest window; break ties by fewest running tasks, then the user's order. Unknown quota counts as half.
- [ ] Moving accounts: if quota runs out mid-task and the account was Kami's choice, start a session on another account of the same CLI in the same folder. Its first message has the original task, all later messages, the assistant's messages and tool names so far, and a note that earlier file changes are already in the folder. The run keeps its id; the journal records `moved`. If the user named the account or none is left, fail with the reset time and the other agents available.
- [ ] At most 6 turns run at once in one Host (8 GiB shared with Chromium). Others wait as `queued`, first in first out. A steer or stop never waits.
- [ ] Recovery at Host start: each run that was running resumes its CLI session with "Kami restarted. Check what is already done, then continue." If the CLI session cannot be found, use the same handover text as when moving accounts. After two recoveries of one run, mark it failed. A run that was only queued starts normally.
- [ ] Report running tasks, waiting tasks and open sign-ins through `ExtraActivity`. Without this the Controller sees an idle Host and stops it while workers are busy. On shutdown stop taking new work, stop the processes and leave the runs for recovery.
- [ ] Commit `feat(agents): run CLI sessions through the engine bridge`.

### Task 8: Kami's tools inside the CLIs

**Files:** `internal/kamitools/*`, `internal/cli/mcp.go`, `internal/host/cli_agents.go`, tests, skill `internal/cli/skills/kami/SKILL.md`.

- [ ] `kami mcp` is a stdio MCP server that forwards to the Host over `/root/harness/.dsh/agents.sock`. The session id comes from `KAMI_AGENT_SESSION`, which the engine sets.
- [ ] Offer the existing Go tools through their own `Spec` and `Execute`, with no second implementation: `connected_search`, `connected_read`, `connected_api`, `memory`, `session_search`, `web_search`, `web_fetch`, `present`, `space`, `showspace`, `schedule_*`, and tools from active plugins. A tool turned off in Kami is not listed.
- [ ] Add for workers: `ask_orchestrator(question)`, which returns at once and whose answer arrives as a mid-task message; `report_progress(text)`; and for team members the existing `kami team` actions.
- [ ] The same operations work from any shell as `kami tools list` and `kami tools call <name> --json '…'`. The skill explains both, and `kami skills get kami` prints it.
- [ ] Tests: list and call through a real MCP client; the caller's scope is respected (a channel worker cannot read the owner's private connectors); a long result is returned whole; the Host socket restarts and the next call works.
- [ ] Commit `feat(agents): offer Kami's tools to CLI workers`.

### Task 9: Orchestrator tools; native children removed

**Files:** `internal/cliagents/tasks/*`, `harness/tools/subagent.go`, `internal/hostruntime/native_runtime.go`, `harness/assembly/native_runtime.go`, `internal/host/{agent_presets,host}.go`, tests.

- [ ] Tools for the orchestrator:

| Tool | What it does |
| --- | --- |
| `agents_status` | CLIs and versions, accounts, notes, models with efforts, quota left and reset times, running tasks. |
| `subagent` | Starts a task: `description`, `prompt`, optional `agent`, `account`, `model`, `effort`, `cwd`, `worktree`, `include_conversation`. Returns the id and what was chosen. |
| `send_message` | To a working agent: joins the running turn. To an idle one: starts a new turn in the same session. Says which happened. |
| `interrupt_agent`, `list_agents` | As now, with agent, account, model, current step and time running. |
| `read_agent` | Progress, last messages, changed files, final result. |
| `agent_account` | `add`, `submit_code`, `cancel`, `rename`, `note`, `reorder`, `enable`, `disable`, `remove`. `add` shows the sign-in card in chat. |
| `agent_cli` | `install`, `check_updates`, `previous_version`, and `add_acp` for a custom ACP command. |

- [ ] A finished, failed or moved task sends its result to the parent session as a message and wakes it, using the same path as today's child notices. Results over 32 KB are cut in the message; the rest is available through `read_agent`.
- [ ] `include_conversation` writes the parent transcript to a file in the task folder and names it in the prompt. It replaces `subagent_fork`.
- [ ] `worktree: true` runs `git worktree add /root/harness/workspaces/worktrees/<taskId> -b kami/<taskId>` from the current commit, and the result names the branch. Remove the worktree when the task is deleted only if it is clean and merged. Without `worktree`, tasks share the folder as today.
- [ ] Runtime context gets a short "Agents you can use" section: each account's CLI, name, note, main models, and quota as "plenty", "under a quarter" or "used up until 14:00". Steps instead of percentages keep the prompt cache valid.
- [ ] Remove the native child manager, `subagent_fork`, `agent_preset` and `ForkChildAt`/`ActivateChild*`. Then `rg 'nativeChildManager|SpawnChild|ForkChildAt|subagent_fork'` finds only the reader for old sessions. Old saved calls to removed tools still display.
- [ ] Tests: the parent receives a result exactly once across a Host restart; a steer to a task that finished a moment earlier starts a new turn; two tasks on two accounts run together; stopping the parent chat's turn does not stop its tasks; deleting the chat does.
- [ ] Commit `feat(agents): let Kami delegate to CLI agents` and `refactor(harness): remove native child agents`.

### Task 10: `workflow` on CLI agents

**Files:** `harness/tools/workflow.go`, `harness/workflow/script.go`, tests.

- [ ] `agent(prompt, opts)` accepts `agent`, `account`, `model`, `effort`, `cwd` and `worktree`, and runs through the task service. Update the tool description, which now says models cannot be chosen.
- [ ] Results with a schema: ask for JSON only, validate, and send up to two correction messages with the validation error. The same code serves every CLI.
- [ ] Tests: 20 parallel items wait their turn without deadlock; cancelling the workflow stops its agents; a schema failure after two corrections returns the validation error.
- [ ] Commit `feat(workflow): run workflow agents on CLIs`.

### Task 11: Teams on CLI agents

**Files:** `internal/team/domain/types.go`, `internal/team/service/{service,worker,lifecycle,context}.go`, `internal/host/{host,team_coordinator}.go`, `internal/testsupport/teamfixture/main.go`, tests.

- [ ] `Bot` and `BotInput` gain `agent` (`AgentChoice`). `engineRef` can be a CLI id or `auto`; the picker resolves `auto` when a session is created, and the binding stores the real one.
- [ ] Stored bots with `native-default` load as `auto`. Their next message starts a new session through the existing context-reset path, with the conversation history. Test with a saved team from the current version.
- [ ] The coordinator stays native. `native-default` leaves the registry; deleting a team also calls `DeleteScope` on the native engine so old bot sessions are removed.
- [ ] Changing a bot's agent, account, model or effort applies from its next session; the UI says so and offers "Start fresh now", which uses the existing reset.
- [ ] With no CLI ready, a message to a bot fails with `configuration_required` and an action that opens Settings → Agents.
- [ ] Tests: `kami team` from inside a CLI worker posts as that member; a second message during a run is a steer; the final reply is published once after recovery.
- [ ] Commit `feat(team): run team members on CLI agents`.

### Task 12: API and `kami agents`

**Files:** `internal/httpapi/agents_http.go`, `internal/cli/agents.go`, `api/openapi.yaml`, `docs/api.md`, tests.

- [ ] Endpoints under `/v1/agents`: `GET /` (snapshot with `revision`), `POST /accounts`, `PATCH` and `DELETE /accounts/{id}`, `PUT /order`, `POST /accounts/{id}/sign-in`, `POST /sign-ins/{id}/code`, `DELETE /sign-ins/{id}`, `POST /accounts/{id}/refresh`, `GET /tasks`, `GET /tasks/{id}`, `POST /tasks/{id}/messages`, `POST /tasks/{id}/stop`.
- [ ] Changes go out on the existing Host event stream. No second stream.
- [ ] `kami agents status|add|code|run|send|stop|read|update --json` covers the same operations. `kami agents shell <account> -- <command>` runs a CLI by hand on a chosen account.
- [ ] Removing an account with running tasks asks for confirmation in the UI, then stops them.
- [ ] Commit `feat(api): manage CLI agents`.

### Task 13: A home that survives image updates

**Files:** `internal/host/persistent_home.go`, `internal/executor/{shell_env,builder,executor_linux}.go`, `build/Dockerfile.host`, tests.

- [ ] Set `HOME=/root/harness/home` for shells, plugins and CLIs, including restricted mode, which sets `/root` today. On first start copy existing files from `/root` that are not part of the image.
- [ ] `PATH` starts with `$HOME/.local/bin` and the agents' `bin`. `NPM_CONFIG_PREFIX=$HOME/.local`. A shell's `codex` or `claude` uses the first account in the user's order.
- [ ] Python: create `$HOME/.local/venv-<python version>` with a `.pth` file pointing at `/opt/agent-venv`, first on `PATH`, so `pip install` lands on the volume and the image's packages still import. On a new Python version, create the new one and reinstall from the old one's package list.
- [ ] Debian packages: an apt hook saves `apt-mark showmanual` to `$HOME/.packages/apt.txt` after each change. A new container installs what is missing in the background and logs the result.
- [ ] Docker test: install one npm, one pip and one apt package, replace the container with the same volume, and run all three.
- [ ] Commit `feat(host): keep installed tools across image updates`.

### Task 14: Web and desktop screens

**Files:** `frontend/src/settings/{Agents,AgentSignIn}.tsx`, `agents.css`, `frontend/src/agents/*`, `frontend/src/api/{agentCalls,agents}.ts`, `frontend/src/team/TeamSetup.tsx`, `frontend/src/App.tsx`, i18n files, tests.

The web app has its own components and no shadcn/ui, so these follow the existing `Connections` rows, steps and dialogs. Desktop shows the same page.

- [ ] Settings → Agents lists accounts grouped by CLI: name, plan, state, a bar per quota window with "resets 14:00", and the number of running tasks. Opening a row shows the note, models, version, and rename, sign in again, turn off and remove. Accounts can be reordered.
- [ ] "Add account": choose the CLI → "Installing…" → "Open sign-in page" and a code field, or for Codex a code to copy → done. Closing the dialog keeps the attempt; reopening returns to it. An expired attempt offers a new one.
- [ ] Empty state: "Kami needs at least one agent to do bigger work", with the four choices, and "OpenCode is ready with your API key" when that is true.
- [ ] Bot editor: replace "Execution engine" with Agent ("Kami chooses" or a CLI), Account, Model and Effort. The lists come from the chosen account.
- [ ] Task card in chat: agent, account, model, current step, time running, a field to send a message, and Stop. The result opens in place. A running-task count in the chat header opens the list.
- [ ] `AgentsManager` owns snapshot, sign-ins and tasks. Components subscribe to one account or task, so a text update does not redraw the page.
- [ ] Persistence: accounts, order, names, notes and on/off are saved in `agents.json` through the API as they change. Bot choices are saved with the team. Unsent text in a task card uses the existing drafts store. Open rows are not saved.
- [ ] Unit tests: an older snapshot is ignored; an event for a removed account does not bring it back; a sign-in result for a cancelled attempt is ignored; reconnect reloads.
- [ ] Browser journey (Playwright, from the existing `desktop` dependency, against a Host using `clifixture`): add a Codex account, close and reopen the dialog mid-sign-in, finish, add a second, start two tasks from chat, message one, switch to a team and back, reload, see both still running, stop one, see the other's result. Run at 1280 and 390 px.
- [ ] Commit `feat(web): manage agents and follow their work`.

### Task 15: Mobile screens

**Files:** `mobile/src/agents/*`, `mobile/src/Me.tsx`, tests.

- [ ] The same account list, sign-in and task cards, using the shared `agentCalls.ts`. Sign-in opens the system browser; on return to the app the code field is focused and offers to paste. Codex's code can be copied before leaving.
- [ ] Coming back after the system closed the app returns to the open attempt, because it lives on the Host.
- [ ] Tests as for Connections; check once on an iOS simulator and an Android emulator.
- [ ] Commit `feat(mobile): manage agents and follow their work`.

### Task 16: Documentation and full check

- [ ] Write `docs/agents.md`: the four CLIs, several accounts, updates, quota, tools for workers, adding an ACP agent, folder layout, and how to record a fixture for a new CLI version.
- [ ] Update `docs/architecture.md`, `configuration.md`, `providers.md`, `README.md`, `README.zh-CN.md` and `docs/how-kami-runs.html`. In the same files correct the statements that Redis stores model, search and plugin settings; `account.json` does.
- [ ] Add a live test, `RUN_LIVE_AGENTS=1 go test ./tests/live -run Agents`, that uses the accounts on the machine. For each CLI, in parallel: a turn, a steer, an interrupt, a resume after killing the process, quota and models. It must finish in about a minute.
- [ ] Docker test in `tests/integration/cli_agents_docker_test.go`: fresh Host, install all four, update from an older version, replace the container during a task and see it finish.
- [ ] Run `make ci`, then the live test. Record both results in the commit message.
- [ ] Walk the Final Functionality Standard by hand on the running product with two Codex accounts and one Claude account.
- [ ] Commit `docs(agents): explain CLI agents`.

## Order and dependencies

Tasks 1 → 2 → 3 come first. Tasks 4, 5 and 6 can then run in parallel. Task 7 needs 3–6. Tasks 8, 9 and 13 follow 7 and can run in parallel, except that 8 and 9 both edit `internal/host/cli_agents.go`. Tasks 10, 11 and 12 follow 9. Tasks 14 and 15 follow 12. Task 16 is last.

Native children are removed only in Task 9, in the same change that makes `subagent` start CLIs, so `main` always has working delegation.

## Out of scope

- Running the orchestrator itself on a CLI.
- Replacing the `cmd/codex-images` service.
- Reusing Kami's own ChatGPT login for Codex. Two programs refreshing one login can sign each other out, so Codex signs in separately.
- Client version and build numbers.
