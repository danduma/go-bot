# CLI Agents Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use ultrapowers:subagent-driven-development (recommended) or ultrapowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Every worker Kami delegates to is a real coding CLI (Codex, Claude Code, `agy`, OpenCode) running in the Host container, on any of several signed-in accounts. Kami starts a task, a CLI orchestrator leads it, and its helpers can message each other. Kami keeps the CLIs up to date.

**Architecture:** Kami's own harness stays only for talking to the user and starting work: chats, channels and proactive work. Each task is led by its own CLI orchestrator, which may start helper CLIs. One `cli` engine implements the existing `enginebridge` contract and talks to each CLI through a small driver, using the protocol that CLI handles best. A `cliagents` manager owns installs, updates, accounts, sign-in, model lists and quota. Kami's chats, the HTTP API, the `kami` command and the UI all call that manager.

**Order across all plans:** [Kami build plan](2026-12-25-kami-build-plan.md).

**Tech Stack:** Go 1.26, `enginebridge`, `modelcontextprotocol/go-sdk` (already a dependency), React/TypeScript, Expo/React Native, Docker (Debian trixie, Node 24).

**North Star Product:** One assistant that knows every coding agent and subscription its owner has, picks among them, steers them while they work, and stays current with new CLI and model releases without the owner doing anything.

**Current Milestone:** All four CLIs with several accounts each, automatic updates, live models and quota, mid-task messages, Kami's tools inside the CLIs, task orchestrators with helpers that message each other, bounded file access, `workflow` running on CLIs, native workers removed, and web, desktop and mobile screens.

**Future Product Direction (context only):** Kami's own chats might later run on a CLI too. The driver contract does not prevent that.

**Final Functionality Standard:** A user signs in to two Codex accounts and one Claude account from the browser or phone. They ask Kami for work, watch it run on both CLIs at once, redirect one mid-task, and get both results in chat. The accounts, sessions and installed tools survive a Host image update.

---

## Decisions

| Topic | Decision |
| --- | --- |
| Native worker | Removed. There is no fallback to it. |
| API-key users | OpenCode, set up automatically from the keys already saved in Kami's model settings. |
| Google | `agy`, not Gemini CLI. |
| Claude Code | Scarlet's way: run the real, unmodified `claude -p` with `stream-json`. No Agent SDK and no ACP adapter. One difference: the process stays open between turns, because that is what mid-task messages and background commands need. |
| Codex | Scarlet's way: `codex app-server` (JSON lines over stdio). |
| `agy` | ACP: `agy acp`. |
| OpenCode | Its own local server: `opencode serve`. Its ACP mode refuses messages while a task runs; the server accepts them. |
| Anything else | Installed and run from the shell. Its files now survive image updates (Task 1). |
| Updates | Automatic. No setting and no button needed. |
| Who leads a task | One orchestrator per task, itself a CLI. It works alone unless parts can run at the same time or need another CLI. Not one per topic: a topic's lasting knowledge is in its notes, and tasks in it must run side by side. |
| Agents talking to each other | OmniHarness's agent messaging, ported to Go: `list_peers` and `send_message` (Task 12). Messages are for coordination only. No rooms and no broadcasts. |
| Teams | Removed first, before this plan starts. Topics replace them; see [the shared model](../../conversations-and-agents.md). |
| Saved data | None to migrate. Kami has not been used yet. |
| Changes in connected accounts | What cannot be undone waits for the owner to press a button in the chat that started the task, and is listed under the bell. The Host enforces it; no agent can approve. See [Approvals and the bell](../../conversations-and-agents.md#approvals-and-the-bell) and Task 9A. |
| Permissions inside workers | No approval prompts for files and commands. Bounded files: an agent reads what it needs, except Kami's own secrets and other sessions, and writes only in its task folder, its session and account folders, its temporary folder and the shared home. This uses the Landlock sandbox Kami already has, around the CLI's whole process. |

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
- A Claude turn can end while a background command still runs. The process reports `background_tasks_changed`, and when the command ends it starts another turn by itself, whose `result` has `origin.kind: "task-notification"`. Closing the process earlier would lose both.
- OpenCode takes per-process settings from `OPENCODE_CONFIG_CONTENT`.
- Codex keeps our `clientUserMessageId` for both `turn/start` and `turn/steer`; `thread/read` returns it as `clientId`. `agy`'s `session/load` replays the text of user messages, but no ids.
- Claude's `control_request {"subtype":"initialize"}` returns `models` with effort levels, without a model call.
- Quota reads worked live for Codex, Claude and `agy` (commands in Task 6).
- `claude auth login --claudeai`, `agy login --no-browser` and `codex login --device-auth` work over plain pipes. They print a link and wait. No terminal emulation is needed. Codex also offers the same flow as `account/login/start {"type":"chatgptDeviceCode"}`, returning `verificationUrl` and `userCode`.
- Sources of new versions: npm for `@openai/codex` and `@anthropic-ai/claude-code`; `https://opencode.ai/update/api/latest/cli/npm` names OpenCode's package and version (now `@opencode/cli` 2.6.7, **not** `opencode-ai`, which is the old 1.x line); `https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/linux_{amd64,arm64}.json` gives `agy`'s version, URL and sha512.

Not yet checked, so the named task starts by checking it: the four CLIs on Linux as root (Tasks 3–6), OpenCode 2.6.7's server API (Task 6), completed sign-ins inside the container (Task 7).

## File map

**Create**

| Path | Responsibility |
| --- | --- |
| `internal/cliagents/spec.go` | The four CLI definitions: binary, version source, install method, home variables, driver, sign-in. |
| `internal/cliagents/store.go` | `agents.json`: accounts, order, notes, installed versions. Atomic writes. |
| `internal/cliagents/install.go`, `update.go` | Staged installs, switch, pruning; the update loop. |
| `internal/cliagents/environment.go` | Private home and environment per account. |
| `internal/cliagents/signin.go` | Sign-in attempts: link, code, result. |
| `internal/cliagents/status.go`, `quota.go`, `models.go` | Cached models and quota per account. |
| `internal/cliagents/pick.go` | Chooses CLI, account and model for tasks, helpers and workflows. |
| `internal/cliagents/manager.go` | The one service everything else calls. |
| `internal/cliagents/driver/driver.go` | Driver contract and event types. |
| `internal/cliagents/driver/{process,claude,codex,acp,opencode}.go` | Process handling and one file per protocol. |
| `internal/engineadapters/cliagent/{engine,session,journal,recovery}.go` | The `cli` engine. `session.go` holds the one event loop per session. |
| `internal/cliagents/tasks/{service,tools,worktree}.go` | Tasks, their agents, and Kami's tools to run them. |
| `internal/cliagents/peers/{service,envelope,activity}.go` | Messages between agents, and what each one is working on. |
| `cmd/kami/main.go`, `internal/cli/command.go` | The `kami` command, removed with Teams. Also add it back to `build/Dockerfile.host`, the `Makefile` and `scripts/check-dependencies.sh`. |
| `internal/kamitools/{server,socket,catalog}.go`, `internal/cli/mcp.go`, `internal/cli/agents.go` | Kami's tools for the CLIs; `kami mcp`; `kami agents`. |
| `internal/host/cli_agents.go`, `internal/host/persistent_home.go` | Wiring (keeps `host.go`, 814 lines, from growing) and the persistent home. |
| `internal/httpapi/agents_http.go` | `/v1/agents/*`. |
| `internal/testsupport/clifixture/` | Test program that replays recorded CLI conversations. |
| `frontend/src/api/agentCalls.ts`, `agents.ts` | Shared calls and types, as with `connectionCalls.ts`. |
| `frontend/src/settings/Agents.tsx`, `AgentSignIn.tsx`, `agents.css`; `frontend/src/agents/AgentsManager.ts`, `TaskCard.tsx` | Settings page, sign-in dialog, shared state, card in chat. |
| `mobile/src/agents/{Agents,AgentSignIn,TaskCard}.tsx` | The same on the phone. |
| `docs/agents.md` | User and developer guide. |

**Modify:** `enginebridge/engine.go`; `internal/host/{host,agent_presets}.go`; `harness/tools/{subagent,workflow}.go`; `harness/workflow/script.go`; `harness/assembly/native_runtime.go`; `internal/hostruntime/native_runtime.go`; `internal/executor/{shell_env,builder,executor_linux,sandbox_linux}.go`; `build/Dockerfile.host`; `api/openapi.yaml`; `frontend/src/App.tsx`; `mobile/src/Me.tsx`; `frontend/src/i18n/*`; `docs/{architecture,configuration,providers,README}.md`; `THIRD_PARTY_NOTICES.md` (Scarlet, MIT, for ported code).

**Delete:** `internal/hostruntime/native_subagents.go`, `native_child_recovery.go`, `harness/tools/subagent_preset.go`, their tests, and the child constructors in `harness/assembly/native_runtime.go`.

No file passes 1,200 lines. `native_runtime.go` (1,356) shrinks when the child methods go; Task 13 splits it if it is still above.

`.gitignore` already covers `.cache/`. Recorded fixtures are committed after removing emails, account ids and tokens.

## Data on the volume

```text
/root/harness/.dsh/agents/
  agents.json                     accounts, order, notes, versions
  installs/<cli>/<version>/       never changed after install
  installs/<cli>/current          link to the version in use
  bin/{codex,claude,agy,opencode} small wrappers for shells: `exec kami agents shell --default codex -- "$@"`
  accounts/<cli>/<accountId>/     the CLI's own login, sessions and config
  sessions/<sessionId>/           session.json and journal.jsonl, written by Kami
/root/harness/home/               HOME for shells and CLIs (Task 1)
```

Kami never reads or copies login tokens. Each CLI keeps its own files in its own folder.

| CLI | Private folder through | Also set |
| --- | --- | --- |
| Codex | `CODEX_HOME` | `-c cli_auth_credentials_store="file"` |
| Claude | `CLAUDE_CONFIG_DIR` | `IS_SANDBOX=1` (the Host runs as root), `DISABLE_AUTOUPDATER=1` |
| `agy` | `HOME` and `XDG_*`, applied after the shared shell variables | `AGY_CLI_DISABLE_AUTO_UPDATE=1` |
| OpenCode | `XDG_CONFIG_HOME`, `XDG_DATA_HOME`, `XDG_STATE_HOME`, `XDG_CACHE_HOME` | `OPENCODE_DISABLE_AUTOUPDATE=1`, a random server password |

For every CLI, remove `OPENAI_API_KEY`, `CODEX_API_KEY`, `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `CLAUDE_CODE_OAUTH_TOKEN`, `GEMINI_API_KEY`, `GOOGLE_API_KEY`, `OPENAI_BASE_URL` and `ANTHROPIC_BASE_URL` from the inherited environment, because they silently replace the subscription login. Remove `HOST_API_TOKEN` too.

The private homes of `agy` and OpenCode are filled with links to the entries of the shared home (`.gitconfig`, `.ssh`, `.config/gh` and the rest), except the CLI's own folders. Otherwise those two could not push to Git while Codex and Claude can. The view is built per session kind and refreshed whenever a process starts: `sessions/<id>/home/` links to the shared home, or to `home-restricted` for restricted sessions, and to the CLI's own folders in the account.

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
// Send and Steer return once the message is written; proof and refusals arrive as
// events. Each driver reads its process in its own goroutine into an unbounded
// queue, so a slow session never blocks the CLI. One goroutine per session calls
// Conn, reads Events and writes the journal.
type Conn interface {
	SessionID() string
	Send(ctx context.Context, m Message) error  // starts a turn
	Steer(ctx context.Context, m Message) error // joins the running turn
	Interrupt(ctx context.Context) error
	History(ctx context.Context) ([]Turn, error) // what the CLI itself recorded; used by recovery
	Events() <-chan Event
	Close() error
}
type Message struct{ ID, Text string; Images, Files []string } // ID is a UUID; drivers map it to the CLI's own format
type Turn struct{ ID string; Messages []HistoryMessage; Final string; Outcome string }
type HistoryMessage struct{ ID, Text string; Queued bool } // agy has no ID; match its text, which contains Kami's message reference
type Event struct {
	Kind      string // session, applied, refused, text, message, reasoning, tool.started, tool.ended, background, usage, quota, turn.started, turn.ended, exited
	TurnID    string // on every turn event; an event for an older turn never ends the current one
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
	CLI     string `json:"cli,omitempty"`     // codex, claude, agy, opencode; empty: Kami picks
	Account string `json:"account,omitempty"` // empty: Kami picks
	Model   string `json:"model,omitempty"`   // empty: the CLI's default
	Effort  string `json:"effort,omitempty"`
}
```

One engine is registered, with id `cli`. `AgentChoice` names the CLI, so "Kami chooses" needs no special engine. Features: resume, inspect, live, context, resources, boundary delivery. `Interactions` is false: workers ask through Kami's tools (Task 9), so questions reach Kami in one way.

## State rules

**What proves a message was applied**

| CLI | First message of a turn | Mid-turn message | Turn ends |
| --- | --- | --- | --- |
| Codex | `turn/start` reply | `turn/steer` reply (error: refused) | `turn/completed` with that turn id |
| Claude | replay with our `uuid` | replay with our `uuid` | `result` |
| `agy` | first model or tool update after our request | the older request returns `end_turn`; only one unproven message is sent at a time | no request is outstanding |
| OpenCode | `session.inbox.delivered` | `session.inbox.delivered` | `session.execution.*` |

**Messages**

- A message is `written` (in the journal), then `applied` or `refused`. While the process lives, each message is sent once, and only a `refused` one is sent again, as a new turn.
- After a crash or lost process, every message that is not `applied` is looked up in the CLI's own `History` before anything is sent. Found in the conversation means applied. Found in the CLI's own queue (OpenCode) means wait for it. Not found means it never arrived, so it is sent.
- If the CLI itself starts a turn with a late message, as Claude and OpenCode do, that turn is linked to the message already sent. Kami does not send it again. Only a refused steer (Codex, or no running turn) is sent as a new turn.
- `Submit` and `Deliver` write the message to the journal, sync it and return. An error before that has `Rejected: true`. Everything after it, such as a CLI that will not start or no usable account, ends the run as `failed` with a reason, never as `unknown`.

**Runs**

- `journal.jsonl` is the truth about a run; the process is only a source of events. An in-memory projection serves the 200 ms `Inspect` polls. The journal holds whole messages, tool starts and ends, and state changes, not text deltas. Only messages, `applied` and `turn.ended` are synced to disk at once.
- `FinalOutput.ID` is the turn id, so runs that share a turn publish one reply.
- A run is `waiting`, not finished, when its turn ended with an unanswered `ask_kami` question, with helpers still working, or with background commands still running. An orchestrator with nothing to do until its helpers report ends its turn; each helper's result starts the next one. So a waiting orchestrator never holds a slot its helpers need. The next turn continues it. It uses no slot. `enginebridge` callers see it as running; the task service and the UI see `waiting`.
- A question can wait for days. It is in the journal and does not keep the Host awake.
- With only background work left, the run completes after 10 quiet minutes and says what is still running. The process stays open while that work lives. It is closed only if the process limit is reached and no idle process is left; then the oldest such process goes, and the parent is told which command was stopped. A turn the CLI starts later opens a new run of the same task, with its own notice or reply.
- Standing context is given when the session is created. When it changes, the new text goes at the front of the next message as "Updated instructions from Kami". This is the same for all CLIs, and it matters for Claude, whose system prompt is recorded once per conversation.

**Results to the parent**

- Completion and its notice are written together. The notice id is `task:<runId>:result`, or `task:<runId>:question:<questionId>`. It is retried until the parent accepted it, and the parent ignores an id it already has.
- A task started by a workflow reports to the workflow only. The parent chat gets the workflow's result, not one message per item.

**Clients**

- Snapshots carry the Host's random `bootId` and a `revision` that rises within that boot. The client drops an older revision of the same boot and always accepts a snapshot from a new boot. After a reconnect the client reloads the snapshot.

## Named events

Written to the Host log as JSON lines and sent on the existing Host event stream:
`agent.install.started|completed|failed`, `agent.update.found|started|completed|failed|held`, `agent.models.changed`, `agent.signin.started|link|completed|failed|expired|needed|restored`, `agent.account.signed_out|removed`, `agent.quota.changed|exhausted|reset`, `agent.task.queued|started|steered|waiting|moved|completed|failed|cancelled|recovered`, `agent.helper.started|completed|failed|stopped`, `agent.peer.message_sent|delivered|refused|delivery_failed`.

Failures carry the CLI's own error text, exit code and the last 40 lines of stderr through to the UI.

---

### Task 1: A home that survives image updates

First, because it changes `HOME` and `PATH` for everything after it.

**Files:** `internal/host/persistent_home.go`, `internal/executor/{shell_env,builder,executor_linux}.go`, `build/Dockerfile.host`, tests.

- [x] Set `HOME=/root/harness/home` for shells, plugins and CLIs. Restricted sessions, which can belong to other people in a channel, get `/root/harness/home-restricted`, so they do not see the owner's keys.
- [x] `PATH` starts with `$HOME/.local/bin` and the agents' `bin`. `NPM_CONFIG_PREFIX=$HOME/.local`.
- [x] Python: create `$HOME/.local/venv-<python version>`, first on `PATH`, with a `.pth` file naming the `site-packages` folder of `/opt/agent-venv`. `pip install` then lands on the volume and the image's packages still import. On a new Python version, create a new one and reinstall from the old one's package list.
- [x] Debian packages: save the image's own `apt-mark showmanual` list at build time. An apt hook adds newly installed packages to `$HOME/.packages/apt.txt` and removes only those the user removed by command, so a half-finished restore cannot shorten the list. A new container installs what is missing in the background. `DPkg::Lock::Timeout "300"` is in the image's apt configuration, so every `apt` waits its turn. Kami is told while this runs.
- [x] Start the Host under `tini`, so processes left behind by CLIs are cleaned up.
- [x] Docker test: install one npm, one pip and one apt package, replace the container with a newer image and the same volume, let the first restore fail once, and run all three.
- [x] Commit `feat(host): keep installed tools across image updates`.

### Task 2: Definitions, store, environments and driver contract

**Files:** `internal/cliagents/{spec,store,environment}.go`, `internal/cliagents/driver/{driver,process}.go`, `internal/testsupport/clifixture/`, tests.

- [x] Write failing tests: the store survives a reopen; two writers do not lose an account; a crash before the rename keeps the old file; an unknown newer field is preserved on rewrite; two Codex accounts get different `CODEX_HOME` values; every variable listed above is absent from a CLI's environment; `agy` gets its private `HOME` even though the shell sets another, and sees the shared `.gitconfig`.
- [x] Implement `Spec`, `Store` and `Environment(cli, account)`. An account has `id`, `cli`, `name`, `note` ("when to use it"), `enabled`, `source` (`signed-in` or `kami-settings`), `createdAt`. Ids are short random strings, never an email.
- [x] Link `skills` (Claude) or `.agents/skills` (others) in each account folder to `/root/harness/.agents/skills`, so skills installed in Kami appear in every CLI. Test each path against the installed CLI and record it in `spec.go`.
- [x] `process.go`: start through the executor `Builder` in `workspace-write` mode with the task's folder as its root, or `read-only` when the parent session is. Extend `restrictThread` from one writable folder to a list: the task folder, any extra folder named when the task was started, the Git directory behind a worktree, the account and session folders, the temporary folder, and the shared home (or `home-restricted`). `installs` is readable, and Kami's socket and the network are reachable. The sandbox needs Landlock ABI 6 today, but Ubuntu 24.04 and colima have ABI 4 (Linux 6.8). Work from ABI 3 up: file limits and the protection of other processes' memory are the same there, and the limits on signals, abstract sockets and devices are added where the kernel has them. Below ABI 3 a worker does not start, and Settings says which Linux version it needs. Test with each real CLI on Linux: it edits, commits, and installs a package, and a write to another task's folder is refused. Landlock can only allow, so the readable folders are listed when a process starts. For every task they leave out `/root/harness/.dsh` except the session, account and `installs` folders it uses, so saved sign-ins, `account.json`, approvals and other sessions cannot be read. The sandbox also keeps a process from reading the Host's memory and variables under `/proc`; test both. A task started from a channel with other people is bounded further: only system files, `installs`, its task folder, its own session folder, the account it runs on, `home-restricted` and the temporary folder. Test that it cannot read the memory folder, other sessions or other accounts' logins. Own process group; drain stderr into a ring buffer; read lines without a length limit (events can be many megabytes).
- [x] Stopping: interrupt the turn, wait up to 5 seconds, then SIGTERM, then SIGKILL. Then stop any process that still has this session's `KAMI_SESSION` value in its environment, because tools can leave the process group.
- [x] Build `clifixture`: a program that reads a recorded conversation, checks what it receives and replays the answers with their timing.
- [x] Commit `feat(agents): store CLI accounts and define the driver contract`.

### Task 3: Install and automatic updates

**Files:** `internal/cliagents/{install,update}.go`, tests, `internal/testsupport/clifixture/registry.go`.

- [ ] Check first, in the built Host image on amd64 and arm64: install each CLI and run `--version` as root. Record the sizes in `docs/agents.md`.
- [ ] Write failing tests against a local registry and manifest server: install, same version is a no-op, a bad sha512 is refused, a failed download or failed `Check` leaves `current` alone, a failed `Check` marks the version `held`, a newer version is tried after a held one, a version in use is not pruned, two callers share one install, an old process that fails cannot roll back a newer version.
- [ ] Install npm CLIs with `npm install --prefix <staging> --no-audit --no-fund <package>@<version>` and install scripts on (Claude's package needs its script). Install `agy` from its manifest with the sha512 check. Then run `--version` and `Driver.Check`, rename staging to `installs/<cli>/<version>`, and swap `current` by rename.
- [ ] `Driver.Check` works signed out, since the first install comes before the first sign-in: Codex `initialize`; Claude `control_request initialize`; `agy` ACP `initialize`; OpenCode `/api/info` and the presence of the operations Task 6 uses in `/openapi.json`.
- [ ] Install a CLI when its first account is added or Kami asks. Nothing is downloaded for a CLI nobody uses.
- [ ] Update loop: one minute after Host start, then every 6 hours, for each installed CLI; after a network failure retry in 15 minutes. After a switch, reload the models of every account of that CLI and emit `agent.models.changed` with what was added and removed.
- [ ] Start processes from their versioned path, not through `current`. A process on an older version is closed and reopened on the new one before its next turn, unless a background command is running in it. Keep the current version, the previous one, the last one that completed a real run, and any in use; prune the rest. Until a version has completed a run, only its check speaks for it, so the newest version that has completed one stays on disk.
- [ ] If a run fails with a protocol error on the current version (not quota, sign-in or network), hold that version, switch back to the last version that completed a real run (or, if there is none, to the previous one), and continue the run on that version through the recovery path in Task 8. A crash that cuts a line short is not a protocol error. Do this once per run: if that version fails the same way, release the hold and fail the run. On a first install there is no previous version, so fail with the CLI's error and keep looking for a newer one.
- [ ] Commit `feat(agents): install CLIs and keep them up to date`.

### Task 4: Claude driver

**Files:** `internal/cliagents/driver/claude.go`, fixtures, tests.

- [ ] Record real runs: a plain turn, a tool call, a mid-turn message, a late one, an interrupt, a quota failure, a signed-out failure, a resume, and a turn that ends with a background command running.
- [ ] Write failing tests for each, plus: a late message runs exactly once; an interrupt is `cancelled`, not `failed`; a partial last line on exit is handled; an update of the CLI while the process is idle reopens it.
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
- [ ] Keep the process for the session. Close it after 5 idle minutes, but not while a turn, an unapplied message or a background command exists. The next message reopens it with `--resume`.
- [ ] Read `rate_limit_event` into `Quota` and `initialize` into `Models`.
- [ ] In the Host image, through the production executor and a real account: one turn that edits a file, one mid-turn message, one resume.
- [ ] Commit `feat(agents): run Claude Code as a worker`.

### Task 5: Codex and `agy` drivers

**Files:** `internal/cliagents/driver/{codex,acp}.go`, fixtures, tests.

- [ ] Codex tests: events that arrive before the `turn/start` reply; a steer with the right `expectedTurnId`; a refused steer is sent once as the next turn; a delayed event of an older turn does not end the current one; `error` with `willRetry` does not end the turn; `turn/interrupt`; `thread/resume`; an unknown server request gets a JSON-RPC error instead of silence.
- [ ] Implement Codex from Scarlet's `codexAppServer.ts`: `initialize` with `experimentalApi`, `initialized`, `thread/start` or `thread/resume` with `developerInstructions`, `approvalPolicy: "never"` and `sandbox: "danger-full-access"`, then `turn/start` with `effort`. Pass Kami's tools with `-c mcp_servers.kami.*`. One process per session, closed after 5 idle minutes.
- [ ] `agy` tests over ACP: new and resumed sessions; model and effort through `configOptions`; permission requests answered with the first `allow` option; cancel; history replayed by `session/load` is not taken as new output; a second prompt makes the first request return `end_turn` without ending the run; the second request fails after the first returned, which fails the run.
- [ ] Implement ACP v1 over stdio with only the methods used.
- [ ] In the Host image, the same real turn, mid-turn message and resume for both.
- [ ] Commit `feat(agents): run Codex and agy as workers`.

### Task 6: OpenCode driver

**Files:** `internal/cliagents/driver/opencode.go`, fixtures, tests.

- [ ] Check first: start the current OpenCode release, save its `/openapi.json`, compare the operations below with the 2.0.32 behaviour, and find out how it reports its port when started with `--port 0`. Record fixtures from the current release.
- [ ] Tests: start with a password; a prompt with our message id; a mid-turn message applied on `session.inbox.delivered`, also when that event comes late; ends on `session.execution.succeeded`, `failed` and `interrupted`; the event stream drops and reconnects without losing the end of the turn (reread `/message`); two sessions on one account at the same time each reach their own Kami tools; the server is killed between accepting a mid-turn message and delivering it. If its inbox survives, `History` lists the message as queued: Kami does not send it again, resumes the inbox, and marks it applied only on delivery.
- [ ] Implement: one `opencode serve --hostname 127.0.0.1` per session. Login and conversations are shared by the account; Kami's MCP server, allowed permissions and the disabled question tool go in `OPENCODE_CONFIG_CONTENT` for that process only. Use `POST /api/session`, `/prompt` with `delivery: "steer"`, `/interrupt`, `/model`, and `GET /api/event`. Close after 5 idle minutes.
- [ ] In the Host image, the same real turn, mid-turn message and resume.
- [ ] Commit `feat(agents): run OpenCode as a worker`.

### Task 7: Sign-in, models and quota

**Files:** `internal/cliagents/{signin,models,quota,status}.go`, tests.

- [ ] One sign-in attempt has `id`, `cli`, `accountId`, `state` (`installing`, `waiting`, `checking`, `done`, `failed`, `expired`), `url`, `userCode`, `needsCode`, `error`. It ends after 15 minutes. A new attempt for the same account cancels the old one.
- [ ] Commands: Codex `account/login/start {"type":"chatgptDeviceCode"}`; Claude `claude auth login --claudeai`, paste the code to stdin; `agy login --no-browser`, paste the code or full callback URL; OpenCode `/api/integration/{id}/connect/oauth` and `/complete`, or `/connect/key`.
- [ ] After success, read who it is: Codex `account/read`, `claude auth status`, `agy login --status`, OpenCode `/api/credential`. If that login already exists under another account of the same CLI, say so and keep the older one.
- [ ] Signing in again uses the same account folder, because it also holds the conversations. First check for each CLI that a cancelled sign-in leaves the old login working; where it does not, save the login file and put it back. Sign-in, sign-out and key changes for one account run one at a time, and the previous sign-in process must have exited first. After success, idle processes are reopened at once and busy ones after their turn. Test: sign in again, then resume an old conversation.
- [ ] OpenCode account "From your model settings": when Kami has an API key saved in model settings, create it at Host start and whenever those settings change. Known services use `/connect/key`; custom addresses are written as a provider in the account's config. An API-key user therefore has a working agent without doing anything.
- [ ] Quota reads, 15-second limit each, ported from longevidence-challenge `worker.py`:
  - Codex: `account/rateLimits/read`; keep stdin open until it answers; accept a single window (one plan returned only `weekly`).
  - Claude: `control_request` `{"subtype":"get_usage","detached":true,"skip_behaviors":true}` on `claude -p … --no-session-persistence`.
  - `agy usage --json`.
  - OpenCode: `GET /api/experimental/usage/limits`; API keys have no limit to show, so `Known: false`, displayed as "Pay as you go".
- [ ] Refresh quota from the live events during runs, after every run, when a reset time passes, and on request if older than 60 seconds.
- [ ] Models: Claude `initialize`; Codex `model/list` with `nextCursor`; `agy` from `configOptions`; OpenCode `/api/model`. Refresh after sign-in, after an update, daily, and once on `model_unavailable`. Keep the last good list when a refresh fails.
- [ ] Commit `feat(agents): sign in to several accounts and read their models and quota`.

### Task 8: Engine, journal, recovery and choice

**Files:** `internal/engineadapters/cliagent/*`, `internal/cliagents/{pick,manager}.go`, `enginebridge/engine.go`, tests.

- [ ] Run the engine contract tests used for `nativehost` against `cliagent` with `clifixture`, plus every rule in "State rules". `CancelDelivery` works only before sending. `DeleteScope` stops processes and removes sessions. `Result` works after a restart.
- [ ] Render inputs as text in the same form as `nativehost.encodeInput`. Attachments are copied into `sessions/<id>/files/` and named by path; images also go through the protocol where the CLI takes them.
- [ ] Final output is the last assistant message of the run. If a completed turn has no text, use a short list of what the tools did. Never report an empty success.
- [ ] Map failures to the existing codes: `authentication_required`, `quota_exceeded` (with the reset time), `rate_limited`, `model_unavailable`, `context_limit`, `network_error`, `engine_unavailable`, `execution_failed`.
- [ ] One resolver for tasks, helpers and workflows. Explicit choices first: an account implies its CLI, and a model limits the choice to accounts that offer it. Then take the first usable account in the user's order, skipping signed-out, disabled and used-up ones. Used up means blocked, or 95% or more of a window that applies to the chosen model: a full weekly Opus window does not rule out Sonnet. New subscriptions are placed before API-key accounts.
- [ ] Moving accounts: if quota runs out mid-task and the account was Kami's choice, mark it used up until its reset time, then start a session on the next account in the same folder. Its first message has the original task, all later messages, the assistant's messages and tool names so far, and a note that earlier file changes are already in the folder. The run and the agent keep their ids, and the parent sees only progress, not a result. An account that failed this way is not tried again for this run. If the user named the account or none is left, fail with the reset time and the other agents available.
- [ ] At most 6 turns run at once in one Host (8 GiB shared with Chromium). Others wait as `queued`, first in first out. A steer or stop never waits. At most 10 CLI processes stay open; idle ones are closed first when a new one needs room, and the process of a one-off task closes when the task ends, unless a background command still runs in it.
- [ ] Recovery at Host start: queued runs go back in the queue in order, open questions and unsent notices are sent again, and turns interrupted by a shutdown are marked as such, so they are not taken for a user's stop. For each run that was running or waiting on background work: open the CLI session, read `History`, and settle messages by the rules above. Background commands died with the container, and the message to the CLI says so. If the CLI had already finished the turn, take its result and do not ask it to continue. If only a background command was lost, tell the CLI that. Otherwise send "Kami restarted. Check what is already done, then continue.". In every case, a message that never arrived is sent as well, also when the turn before it had finished. If the CLI session cannot be found, use the handover text from moving accounts. Fail the run after two recoveries in a row without any progress in between.
- [ ] When a run completes, call `Use.Completed()` for the version it ran on. That version is then the one to go back to, and stays on disk until a newer one has completed a run.
- [ ] Crash tests: stop the Host right after the message is written, after it is sent, after the turn ends, and after the parent is told. Each gives exactly one execution and one result.
- [ ] Report running and queued runs, background work of `waiting` runs and open sign-ins through `ExtraActivity`. After a run completes, a dev server it left running does not keep the Host awake. Nothing in the Controller stops an idle Host today; this keeps the activity report true for whatever reads it. On shutdown stop taking new work, interrupt the turns and leave the runs for recovery.
- [ ] Commit `feat(agents): run CLI sessions through the engine bridge`.

### Task 9: Kami's tools inside the CLIs

**Files:** `internal/kamitools/*`, `internal/cli/mcp.go`, `internal/host/cli_agents.go`, tests, skill `internal/cli/skills/kami/SKILL.md`.

- [ ] `kami mcp --session <token>` is a stdio MCP server that forwards to the Host over `/root/harness/.dsh/agents/socket/kami.sock`. The containing directory is the worker's narrow socket connection grant. The random value is an argument because Codex does not pass its environment on to MCP servers. The engine also sets it as `KAMI_SESSION` in the CLI's environment, and every `kami` command in a worker's shell uses it with the socket. The name must not contain TOKEN, KEY or SECRET, because Codex removes such variables from the commands it runs.
- [ ] Offer the existing Go tools through their own `Spec` and `Execute`, with no second implementation: `connected_search`, `connected_read`, `connected_api`, `memory`, `session_search`, `web_search`, `web_fetch`, `present`, `app`, `show_app`, `schedule_*`, and tools from active plugins. A tool turned off in Kami is not listed.
- [ ] Raise each CLI's MCP tool time limit to 10 minutes (Codex stops at 60 seconds by default). Results over 100 KB are saved in the session's `files/` folder and the tool returns the path and the beginning, because the CLIs cut long results themselves.
- [ ] Add `ask_kami(question)` for a task's orchestrator. It saves the question with an id, wakes the parent at once and returns "The answer will arrive as a message". The run becomes `waiting` if its turn ends first. Workflow workers do not get this tool; they put what they need to know in their result, because their parent is busy waiting. Kami answers with `send_message` and the `question_id`, which joins the running turn or continues the waiting run. Stopping the task closes the question. Helpers do not get it either: they ask their orchestrator with `send_message` (Task 12), which can ask Kami.
- [ ] The same operations work from any shell as `kami tools list` and `kami tools call <name> --json '…'`. The skill explains both, and `kami skills get kami` prints it.
- [ ] Tests: list and call through a real MCP client and once from each real CLI; the caller's scope is respected (a channel worker cannot read the owner's private connectors); a large result arrives as a file; the socket restarts and the next call works; an answer arrives before, during and after the end of the turn; two questions in one run both reach the parent.
- [ ] Commit `feat(agents): offer Kami's tools to CLI workers`.

### Task 9A: Approvals and the bell

Today `approve` in `internal/connectors/tool.go` needs a live chat turn, so a worker or a job is always refused. This task can start as soon as Task 2 is done; its worker cases are tested in Task 10 and its job cases in APP 4.

**Files:** `internal/approvals/{service,http}.go`, `internal/connectors/{tool,approval,service}.go`, `internal/channels/tool.go`, `thirdparty/accounts/catalog.go`, `internal/executor/*`, `internal/host/approvals.go`, `api/openapi.yaml`, tests.

- [ ] The catalogue marks which requests of each service can be undone, by method and path, and by the request itself where that decides it, such as a calendar change that emails its guests. Anything not marked needs approval, including tools of MCP servers that are not marked read-only. A post to a channel through Kami's tool needs it too; an ordinary reply in a channel does not.
- [ ] Other parts of Kami register their own actions with the same service: deleting an app or many records (APP 3, 6), and forgetting (Task 7 of the memory plan).
- [ ] A saved request holds id, chat, task, job or duty, connection, exact request, reason and state: `waiting`, `allowed`, `refused`, `done`, `failed` or `unclear`. The caller gets "Waiting for the owner; the outcome will arrive as a message" at once, so no tool time limit applies. A run whose turn ends first is `waiting`.
- [ ] The Host carries out an allowed request itself, once. After a restart in the middle, the state is `unclear` and the owner is told.
- [ ] Only `POST /v1/approvals/{id}` with the owner's own client session approves. It is not on the tool socket, in `kami tools`, or open to plugins, channels or app pages. The request carries a hash of what the card showed, and an answer to an older version is refused.
- [ ] Kami's own commands, in every permission mode including full access, run in a sandbox that hides the folders and variables listed in Task 2. Otherwise a command could read a saved sign-in and go around the lock.
- [ ] Setting "Typing yes is enough", off by default. When on, a message that is only "yes" (or the same word in the app's nine languages) counts if the owner typed it in that chat in a Kami app, after the request, with exactly one waiting. The Host compares the text; no model reads it. No tool can change this setting or the access of a connection.
- [ ] Stopping a task or deleting a chat withdraws its requests. Switching a connection back to "Only read" does too.
- [ ] `GET /v1/waiting` lists approvals, open questions and sign-ins that need the owner; `POST /v1/approvals/{id}` answers one. Changes go out on the Host event stream, and a new item gives one phone notification.
- [ ] Tests: a worker, a job, a `news` duty and Kami's own turn each ask in the right chat; a label is changed without asking; an unknown request asks; two devices answer at once and one change is made; a restart while waiting. With the setting off, a typed "yes" approves nothing. With it on, a "yes" with two requests waiting, in a quoted text, from a channel or written by Kami approves nothing. A command in each permission mode tries to read a saved sign-in, the Host's variables and the approval route, and fails.
- [ ] Commit `feat(approvals): hold what cannot be undone for the owner's tap`.

### Task 10: Kami's tools for running tasks

**Files:** `internal/cliagents/tasks/*`, `harness/tools/subagent.go`, `internal/host/{agent_presets,host}.go`, tests.

- [ ] Tools for Kami's chats:

| Tool | What it does |
| --- | --- |
| `agents_status` | CLIs and versions, accounts, notes, models with efforts, quota left and reset times, running tasks. |
| `subagent` | Starts a task and its orchestrator: `description`, `job`, `prompt`, optional `agent`, `account`, `model`, `effort`, `cwd`, `also_write` (more folders), `worktree`, `include_conversation`. Returns the id and what was chosen. |
| `send_message` | To a task's orchestrator. To a working one: joins the running turn. To an idle or waiting one: continues the same session. Optional `question_id`. |
| `interrupt_agent`, `list_agents` | As now, with agent, account, model, current step and time running. |
| `read_agent` | Progress, last messages, helpers, changed files, final result. |
| `agent_account` | `add`, `submit_code`, `cancel`, `rename`, `note`, `reorder`, `enable`, `disable`, `remove`. `add` shows the sign-in card in chat. |
| `agent_cli` | `install`, `check_updates`, `previous_version`. |

- [ ] `job` is what the bot is called and what decides its look: one of the 32 jobs in `CAST`, or a short title of Kami's own. The tool description lists the 32 and says to prefer them. The task saves it, so a restart shows the same bot. An app's worker is always "App builder".
- [ ] A finished or failed task, and a question, reach the parent session as a message that wakes it, using the notice rules above. Results over 32 KB are cut in the message; the rest is available through `read_agent`.
- [ ] A task records the place that asked (main chat, topic or app) and, for app work, the app. The topic's notes and rules go in the orchestrator's standing context. An app keeps one session, so its next change continues it.
- [ ] `include_conversation` writes the parent transcript to a file in the task folder and names it in the prompt. It uses the same view of the chat as the model, so forgotten facts and notes recalled for earlier turns are not in it. It replaces `subagent_fork`.
- [ ] The background Agent gets `subagent`, `send_message`, `interrupt_agent`, `list_agents` and `read_agent`, which `internal/proactive/composition.go` denies today, so a duty can have work done. A result wakes it, and it decides what to tell the owner.
- [ ] `worktree: true` runs `git worktree add /root/harness/workspaces/worktrees/<taskId> -b kami/<taskId>` from the current commit, and the result names the branch. Remove the worktree when the task is deleted only if it is clean and merged. Without `worktree`, tasks share the folder as today.
- [ ] Runtime context gets a short "Agents you can use" section: each account's CLI, name, note and main models, and "used up until 14:00" when that applies. Exact quota is in `agents_status`, so the prompt cache stays valid.
- [ ] Tests: two tasks on two accounts run together; a message to a task that finished a moment earlier continues it; a second result from a continued task also reaches the parent; stopping the parent chat's turn does not stop its tasks; deleting the chat does.
- [ ] Commit `feat(agents): let Kami delegate to CLI agents`.

### Task 11: `workflow` on CLI agents

**Files:** `harness/tools/workflow.go`, `harness/workflow/script.go`, tests.

- [ ] `agent(prompt, opts)` accepts `agent`, `account`, `model`, `effort`, `cwd` and `worktree`, and runs through the task service. Update the tool description, which now says models cannot be chosen.
- [ ] Results with a schema: ask for JSON only, validate, and send up to two correction messages with the validation error. The same code serves every CLI. A `waiting` run is not a result yet.
- [ ] Tests: 20 parallel items wait their turn without deadlock and leave no processes behind; cancelling the workflow stops its agents; a schema failure after two corrections returns the validation error.
- [ ] Commit `feat(workflow): run workflow agents on CLIs`.

### Task 12: Helpers and messages between agents

Port the design of OmniHarness's agent messaging: `src/server/agent-peers/service.ts`, `src/lib/agent-communication.ts` and `scripts/omni-peers-mcp.mjs`. Same tool names, message envelope and delivery rules. OmniHarness is TypeScript on its own database, so this is a Go version on Kami's tool server, not a shared package.

**Files:** `internal/cliagents/peers/*`, `internal/cliagents/tasks/*`, `internal/kamitools/catalog.go`, tests.

- [ ] An agent is `{id, taskId, role, name, job, cli, account, model, folder, branch, state, step}`. `role` is `orchestrator` or `helper`. A task has exactly one orchestrator. Helpers do not start helpers.
- [ ] The orchestrator also gets `start_helper` (`name`, `job`, `prompt`, optional `agent`, `account`, `model`, `effort`, `worktree`), `read_agent` and `stop_helper`. Its standing context says: do the work yourself; start a helper only for a part that can run at the same time or needs another CLI; give each one a separate set of files; check their work before reporting.
- [ ] A helper's result reaches the orchestrator as a message, with the notice rules above. Only the orchestrator's result goes to Kami.
- [ ] `list_peers`: every live agent in the same task, and agents of other tasks whose folder is in the same repository or the same folder. Each line has id, name, role, CLI and model, state, current step, folder, branch and files changed. These come from the driver's `tool.started` events and `git status`, never from asking the agent.
- [ ] `send_message(to, message)`: the sender is known from the `KAMI_SESSION` value, never from what the agent writes. The text arrives as `<peer-message from_agent_id="…" from_name="…" task="…">…</peer-message>`. A busy agent gets it as its next turn, an idle one wakes. A message from the orchestrator to its own helper joins the running turn instead, since it may be a correction. The call returns once the message is in the journal.
- [ ] A message to an agent that has finished continues its session while its task is open, and is refused with a clear reason after that.
- [ ] Agents of a channel task, which works for other people, see only their own task.
- [ ] Stopping a task stops its helpers. A task is done when the orchestrator says so and no helper is working. Finishing with helpers still running stops them.
- [ ] Messages are shown in the task's log with sender and receiver. They never appear in the user's chat or count as something the user said.
- [ ] Recovery: an undelivered message is delivered once after a restart, by the same rules as Kami's own messages.
- [ ] Tests: an orchestrator with two helpers on two CLIs, where one tells the other about a renamed function; two tasks in one repository see each other, and two in different ones do not; a forged sender is impossible; six orchestrators each waiting for a helper do not deadlock; a restart between sending and delivery; stopping a task leaves no process behind.
- [ ] Commit `feat(agents): let agents in a task work together`.

### Task 13: Remove native workers

Only now, when nothing uses them.

**Files:** the "Delete" list, `internal/hostruntime/native_runtime.go`, `harness/assembly/native_runtime.go`, `internal/host/agent_presets.go`, tests.

- [x] Remove the native child manager, `subagent_fork`, `agent_preset` and the child constructors. `rg 'nativeChildManager|SpawnChild|ForkChildAt|subagent_fork'` then finds nothing.
- [ ] Commit `refactor(harness): remove native child agents`.

### Task 14: API and `kami agents`

**Files:** `internal/httpapi/agents_http.go`, `internal/cli/agents.go`, `api/openapi.yaml`, `docs/api.md`, tests.

- [ ] Endpoints under `/v1/agents`: `GET /` (snapshot with `bootId` and `revision`), `POST /accounts`, `PATCH` and `DELETE /accounts/{id}`, `PUT /order`, `POST /accounts/{id}/sign-in`, `POST /sign-ins/{id}/code`, `DELETE /sign-ins/{id}`, `POST /accounts/{id}/refresh`, `POST /clis/{cli}/install`, `/update` and `/previous-version`, `GET` and `POST /tasks`, `GET /tasks/{id}`, `POST /tasks/{id}/messages`, `POST /tasks/{id}/stop`.
- [ ] Changes go out on the existing Host event stream. No second stream.
- [ ] `kami agents status|add|code|run|send|stop|read|update --json` covers the same operations. `run` returns the task id at once and never blocks, so a worker that uses it cannot hold a slot while waiting. `kami agents shell <account> -- <command>` runs a CLI by hand on a chosen account; `--default <cli>` takes the first account in the user's order.
- [ ] Removing an account with running tasks asks for confirmation in the UI, then stops them.
- [ ] Commit `feat(api): manage CLI agents`.

### Task 15: Web and desktop screens

**Files:** `frontend/src/settings/{Agents,AgentSignIn}.tsx`, `agents.css`, `frontend/src/agents/*`, `frontend/src/api/{agentCalls,agents}.ts`, `frontend/src/App.tsx`, i18n files, tests.

The web app has its own components and no shadcn/ui, so these follow the existing `Connections` rows, steps and dialogs. Desktop shows the same page.

- [ ] Settings → Agents lists accounts grouped by CLI: name, plan, state, a bar per quota window with "resets 14:00", and the number of running tasks. Opening a row shows the note, models, version, and rename, sign in again, turn off and remove. Accounts can be reordered.
- [ ] "Add account": choose the CLI → "Installing…" → "Open sign-in page" and a code field, or for Codex a code to copy → done. Closing the dialog keeps the attempt; reopening returns to it. An expired attempt offers a new one.
- [ ] Empty state: "Kami needs at least one agent to do bigger work", with the four choices, and "OpenCode is ready with your API key" when that is true.
- [ ] Task card in chat: the orchestrator's bot with its helpers beside it, each named after its job ("Researcher") and drawn as [Looks for jobs](../../bot-avatars.md#looks-for-jobs) says, current step, time running, Stop, and agent, account and model in small print. The result and the log, with messages between agents, open in place. There is no message field: the user tells Kami in the chat, and Kami passes it on. A running-task count in the chat header lists the tasks of every place. The card is the chat plan's Progress card, and the sign-in card is its Connect card: one implementation each.
- [ ] Bell in the header with the number waiting; its list opens the chat at the request. Chats with something waiting have a mark in the list. The approval card shows the exact request, **Allow once** and **Don't allow**.
- [ ] `AgentsManager` owns snapshot, sign-ins and tasks. Components subscribe to one account or task, so a text update does not redraw the page.
- [ ] Persistence: accounts, order, names, notes and on/off are saved in `agents.json` through the API as they change. Open rows are not saved.
- [ ] Unit tests: an older snapshot is ignored; an event for a removed account does not bring it back; a sign-in result for a cancelled attempt is ignored; reconnect reloads.
- [ ] Browser journey (Playwright, from the existing `desktop` dependency, against a Host using `clifixture`): add a Codex account, close and reopen the dialog mid-sign-in, finish, add a second, start two tasks from chat, redirect one by telling Kami, answer a question from the other, switch to another chat and back, reload, see both still running, stop one, see the other's result. Run at 1280 and 390 px.
- [ ] Commit `feat(web): manage agents and follow their work`.

### Task 16: Mobile screens

**Files:** `mobile/src/agents/*`, `mobile/src/Me.tsx`, tests.

- [ ] The same account list, sign-in, task cards, approval cards, chat marks and bell, using the shared `agentCalls.ts`. A notification opens the waiting request. Sign-in opens the system browser; on return to the app the code field is focused and offers to paste. Codex's code can be copied before leaving.
- [ ] Coming back after the system closed the app returns to the open attempt, because it lives on the Host.
- [ ] Tests as for Connections; check once on an iOS simulator and an Android emulator.
- [ ] Commit `feat(mobile): manage agents and follow their work`.

### Task 17: Documentation and full check

- [ ] Write `docs/agents.md`: the four CLIs, several accounts, updates, quota, tools for workers, folder layout, and how to record a fixture for a new CLI version.
- [ ] Update `docs/architecture.md`, `configuration.md`, `providers.md`, `README.md`, `README.zh-CN.md` and `docs/how-kami-runs.html`. In the same files correct the statements that Redis stores model, search and plugin settings; `account.json` does.
- [ ] Add a live test, `RUN_LIVE_AGENTS=1 go test ./tests/live -run Agents`, that uses the accounts on the machine. For each CLI, in parallel: a turn, a steer, an interrupt, a resume after killing the process, quota and models. Each step has its own time limit and a failure names the step.
- [ ] Docker test in `tests/integration/cli_agents_docker_test.go`: fresh Host, install all four, update from an older version, replace the container during a task and see it finish.
- [ ] Run `make ci`, then the live test. Record both results in the commit message.
- [ ] Walk the Final Functionality Standard by hand on the running product with two Codex accounts and one Claude account.
- [ ] Commit `docs(agents): explain CLI agents`.

## Order and dependencies

Tasks 1 → 2 → 3 → 4 come first. Tasks 5 and 6 can then run in parallel. Task 7 needs 4–6, and Task 8 needs 7. Task 9A needs only Task 2 and can run beside 3 to 8. Tasks 9 → 10 → 11 → 12 → 13 follow in that order, after 8 and 9A. Task 14 needs 10. Tasks 15 and 16 need 14 and can run in parallel. Task 17 is last.

Native workers go only in Task 13, after `subagent` and `workflow` have moved, so `main` always has working delegation.

The checks in the Host image need a running Docker and one signed-in account per CLI, kept on a test volume.

## Out of scope

- Running Kami's own chats on a CLI.
- Registering further ACP agents. They can be installed and run from the shell.
- Replacing the `cmd/codex-images` service.
- Reusing Kami's own ChatGPT login for Codex. Two programs refreshing one login can sign each other out, so Codex signs in separately.
- Client version and build numbers.
