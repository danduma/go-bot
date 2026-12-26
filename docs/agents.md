# Agents

Kami's tasks are done by coding CLIs: programs that their makers also sell for use
in a terminal. Kami installs them, keeps them up to date and starts them within
bounds. This page covers how they are installed, how accounts are signed in, how tasks
run, what they may use, and how all of it is tested. The HTTP routes are in the
[API reference](api.md).

| CLI | From | Tasks from channels |
| --- | --- | --- |
| Codex | OpenAI | Yes |
| Claude Code | Anthropic | Yes |
| Antigravity (`agy`) | Google | No: it runs its commands in terminals, which cannot be closed off from each other |
| OpenCode | OpenCode, for API keys and other providers | Yes |

## Installing and updating

Kami installs a CLI when its first account is added. A CLI that nobody uses is not
downloaded.

Kami looks for new versions one minute after the Host starts and every 6 hours after
that. There is nothing to press and no setting to turn it off. The CLIs' own updaters
are off, because they would replace a program while a task runs on it.

A new version goes through these steps, and the one in use stays as it is until the
last of them:

1. Ask the vendor for the latest version, the address of the program and its sha512.
   Usually that version is newer. If the vendor takes a version back and offers an older
   one again, Kami goes back with it.
2. Download it into a staging folder and compare the sha512 before unpacking. Only
   https addresses count, also when one leads to another.
3. Give the files to root and write them to the disk.
4. Start it with `--version`, which has to name the announced version. Then start it the
   way a task does and check that it answers as Kami needs. It runs signed out, as the
   owner's user and, except for Antigravity, as the user for channels. It can read the
   system and its own files, but no accounts, tasks or homes. It can write one temporary
   folder and, as the owner's user, shared memory. Kami empties both afterwards.
5. Rename the folder to its version, then put that version into `agents.json`.

If the power fails at any of these steps, the version in `agents.json` still works,
and the next look for updates clears up the rest.

A task keeps the version it was started with. Kami keeps the version in use, the one
before it, the last one that completed a task, and any other that a process still runs
from. It deletes the rest. The check in step 4 cannot tell everything, so after several
bad releases the one that completed a task is the one to go back to.

Each CLI is updated by itself. A slow download holds up no other.

After a switch, Kami reads the models of every account of that CLI and sends
`agent.models.changed` on the Host stream, with the account, version, complete list,
and models added and removed. A failed read leaves the last good list alone. These
queries do not start a model turn.

A late result from an older release cannot replace a newer release that has already
completed a task. Active versions have shared file locks, so another Host sharing the
data folder during replacement cannot prune them. The lock ends when the process's
lease is returned or its Host exits; no saved lease records need cleaning up.

### What a new version may use

A new version can be broken in ways that would harm the Host, so step 4 has limits. Kami
ends the version when it goes beyond one of them:

| Limit | | Most used by the four CLIs |
| --- | --- | --- |
| Processes and threads at once | 100 | 28 |
| Memory, all processes together | 1 GB | 124 MB |
| Output | 16 MB | |
| Time for each start | 1 minute | 1.2 seconds |
| Free disk that has to be left | 256 MB | |

Linux has no limit on processes for root. The Host therefore decides about each new
process of a version on trial.

Before step 4, Kami saves that it is trying this version. If the Host ends during the
trial, it waits 6 hours before it tries that version again, and holds it after the third
time.

### When an update fails

| What happened | What Kami does |
| --- | --- |
| No network, or the vendor does not answer | Tries again every 15 minutes |
| The download breaks off or brings less than 1 MB in a minute, or the disk is full | Tries again after 15 minutes, then after twice as long each time, up to 6 hours |
| The download is whole but has the wrong sha512 or cannot be unpacked | The same; holds it after the third time |
| The new version does not pass step 4, but the version in use does at the same moment | Holds it: that version is not tried again, a newer one is |
| Neither of them passes | Takes the computer for the reason and tries again later |
| It took over a minute, or the system ended it | Tries again; holds it after the third time |
| It was installed but fails in a task | Holds it and goes back to the last version that completed a task or, if there is none, to the one before |
| The version in use is missing, or is for another kind of computer | Goes back in the same way, or installs it again |

A first installation has nothing to go back to and no other version to compare with. It
fails with the CLI's own message, and Kami tries that version three times before it waits
for a newer one. Adding an account tries it once more.

### Versions and sizes

Checked on 25 December 2026. Sizes are in MB of 1,048,576 bytes.

| CLI | Version | Download, arm64 | On disk, arm64 | Download, amd64 | On disk, amd64 |
| --- | --- | --- | --- | --- | --- |
| Codex | 0.180.0 | 158 | 417 | 155 | 416 |
| Claude Code | 2.1.358 | 162 | 335 | 158 | 311 |
| Antigravity | 1.6.4 | 117 | 339 | 127 | 359 |
| OpenCode | 2.6.7 | 121 | 253 | 123 | 258 |

All four together take 1.3 GB, 2.7 GB once each has a previous version, and 4 GB if the
last one that completed a task is older still. Kami
starts an installation only if 1 GB is free.

On arm64 the installer put all four into the Host image, and each then worked through
a scripted task. On amd64 the downloads, their sha512 and the programs were checked.
There they ran only under emulation, outside the Host image: `--version` worked for all four
and the first answer came from all but OpenCode. OpenCode's server and some starts of
OpenCode and Claude Code crashed in Bun, the runtime both are built on. Whether that is due to the
emulation has to be checked on a real amd64 computer.

### Where the programs come from

Codex, Claude Code and OpenCode are on npm. Each has a small main package and one
package per kind of computer with the program in it. Kami downloads the second kind
itself and does not run npm:

- npm reports success when that package is missing, for example because it is not
  published yet. The CLI then does not start, and Kami would hold a good version.
- The install script of OpenCode's main package fails within the bounds above.
- No script from the internet runs, and no `npm` or `node` that a task may have put
  into the lasting home.

The packages with the programs have no scripts and no dependencies. Antigravity has a
manifest of its own with the version, address and sha512.

If a vendor moves its program, the update fails, the installed version stays in use
and the log says what is missing. `parts` and `program` in
`internal/cliagents/spec.go` then need the new place.

## Accounts

A CLI can have several accounts. Each has a folder of its own with its login and its
conversations. Kami does not store logins. `agents.json` has the name of whoever signed
in, their plan, and a digest of each login that tells whether two accounts have the same
one. OpenCode can have several, one for each service.

### When something is forgotten

A CLI keeps its own copy of a conversation. When the owner lets Kami forget something that
a task has, Kami cuts it out of its own record of the task and gives up the CLI's
conversation. An answer that is being written may end; a turn that comes to a tool stops
there. The task then goes on in a new conversation, which begins with what is left of the
record. The CLI's old conversation is deleted, and nothing else in the account's folder:

| CLI | How |
| --- | --- |
| Codex | `thread/delete` |
| Claude Code | Kami removes the files that have the name of the session |
| Antigravity | `agy conversations clean --yes <id>`, and Kami removes its folder in `brain` |
| OpenCode | `DELETE /api/session/{id}` |

Kami shows only the start of a long command or result. Its record of the task has all of it,
so a fact further on is found too.

If that fails, Kami tries again every 15 minutes and after a restart. Files in the task's
folder and attachments stay.

### Signing in

Kami starts the CLI's own sign-in and shows the link. An attempt lives in the Host, so an
app can be closed meanwhile. It ends after 15 minutes, not counting the installation.

| CLI | How | Bring back |
| --- | --- | --- |
| Codex | `account/login/start` with a device code | Nothing; the code is typed on the page |
| Claude Code | `claude auth login --claudeai` | The code from the page |
| Antigravity | `agy login --no-browser` | The code, or the whole address the page led to |
| OpenCode | Its server's `/connect/oauth`, or `/connect/key` for an API key | Depends on the service |

- **Again:** a new sign-in uses the same folder, so earlier conversations go on. If it is
  cancelled, expires or gets a wrong code, the earlier login stays. All four CLIs leave it
  in place themselves until the new one is complete. A process that works with the login
  before is replaced when it has nothing to do, or after its turn.
- **The same login twice:** Kami keeps the older account and says which one it is. An
  account that was only just added is removed. One that had another login gets that back;
  for this Kami keeps the login files in memory during a sign-in.
- **One at a time:** signing in, signing out and changing keys wait for each other, for
  each account. A new attempt ends the one before and starts when that CLI has ended. A
  new account whose first sign-in is cancelled goes, unless another attempt has begun.

### API keys from the model settings

API keys saved in Kami's model settings go into an OpenCode account called "From your
model settings". Kami makes it by itself at the start of the Host and when the settings
change. Services that OpenCode knows get the key under their name. All other addresses
become providers in the account's `opencode.json`, which belongs to Kami and is replaced
as a whole. New subscriptions are placed before this account, because a key costs money
for each use. A ChatGPT sign-in in the model settings is not shared: two programs that
renew one login can sign each other out.

### Quota and models

| CLI | Quota | Models |
| --- | --- | --- |
| Codex | `account/rateLimits/read` | `model/list` |
| Claude Code | `get_usage` | `initialize` |
| Antigravity | `agy usage --json` | The choices of a new ACP session |
| OpenCode | `/api/experimental/usage/limits`; an API key has none | `/api/model` |

None of these calls a model. Each may take 15 seconds, and the last good answer stays if
one fails. Quota is read after signing in, after each run, when a limit begins again, and
when somebody asks and the answer is older than a minute; during a run the CLI's own
events update it. Models are read after signing in, after an update, once a day, and when
a run says that its model is not available.

The format of `agy usage --json` is not documented by its maker. Kami reads the form that
OmniHarness has met. In any other form the quota counts as unknown.

A new OpenCode server first says that it has no services and no models, and then adds
them in steps, also those of its own settings. Kami waits until the list has stayed the
same for a second.

## Tasks

A chat starts a task with the tool `subagent` and gets its id at once. The result and any
question come back to the chat as messages. If the chat names no CLI, account or model, Kami
takes the first account in the owner's order that is signed in, offers the model and has less
than 95% of its quota used.

| In a chat | Does |
| --- | --- |
| `subagent` | Starts a task, on request in a Git worktree and branch of its own |
| `send_message` | Reaches a working agent during its turn; one that has finished goes on in the same conversation |
| `interrupt_agent`, `list_agents`, `read_agent` | Stop, list and read the chat's tasks |
| `agents_status`, `agent_account`, `agent_cli` | Accounts, quota and versions |
| `workflow` | Runs a script whose steps are done by CLIs |

At most 6 turns run at once and 10 processes are open; further messages wait in order. A
process with nothing to do is closed after 5 minutes, and the next message starts another
one in the same conversation.

### Kami's tools inside a CLI

Each CLI gets Kami's tools over MCP, from `kami mcp` and a socket that only knows the
sessions Kami started. A task has the tools that its chat may use, such as web search,
connected accounts, plugins and `present` for files. Actions that need the owner's approval
wait for it as they do in a chat. In addition:

| Tool | Who has it |
| --- | --- |
| `ask_kami` | The agent of a task. It works on, and the answer arrives as a message |
| `start_helper`, `read_agent`, `stop_helper` | The agent of a task, for helpers on any CLI |
| `list_peers`, `send_message` | Every agent, to coordinate with others in its task, repository or folder |

Helpers cannot start helpers, and they ask the agent that started them.

### After a crash or restart

Kami writes each message to its own record of the task before it gives it to the CLI. After
a crash or a restart of the Host it resumes the CLI's conversation and compares the two, so a
message that the CLI already has is not sent again.

## From a shell: `kami agents`

`kami agents` does in a shell what Kami's own tools do. It works in the shells of chats that
have full access, and in those of agents.

```sh
kami agents status
kami agents run --agent codex "Fix the failing test in internal/board"
kami agents read <task>
kami agents send <task> "Also update the docs"
kami agents stop <task>
kami agents add claude --name Work
kami agents code <sign-in> <code>
kami agents update codex
```

`--json` prints the whole answer for programs. `run` prints the id of the task and ends at
once, so an agent that uses it does not hold a place while it waits. The result goes to the
chat. A single `-` reads the prompt or the message from the input.

`KAMI_SESSION` says whose shell it is, and what it may do follows from that:

- A chat sees and directs its own tasks. An agent sees and directs those that it started.
- A command is off where the owner has turned off the tool that does the same.
- A task that an agent starts has the agent's folder and access, its duties and its approval
  rules. Helpers and steps of a workflow cannot start tasks.
- There is no command that removes an account. Kami asks the owner for that in the chat.

`kami agents shell <account> -- <arguments>` runs a CLI by hand, and
`kami agents shell --default codex -- <arguments>` runs it on the first account in the
owner's order that can work. The CLI runs in the current folder, and its exit code is that of
the command. It has no terminal, so use the forms that need none, such as `codex exec` or
`claude -p`. `agents/bin` has a small program for each CLI that does the same as
`--default`, so `codex exec "…"` works in those shells as well.

## Folders

```text
/root/harness/.dsh/agents/
  agents.json                 accounts, versions in use, held versions
  installs/<cli>/<version>/   never changed after installation
  installs/<cli>/current      link to the version in use, for people who look
  staging/<cli>/              an installation that is under way
  leases/<cli>/               empty files for active-version kernel locks
  bin/<cli>                   runs the CLI on the default account, for shells
  accounts/<cli>/<account>/   the CLI's own login, conversations and settings
  sessions/<session>/         Kami's record of a task, and the task's own files
  socket/kami.sock            Kami's tools for the CLIs
```

`agents.json` decides which version is used, and Kami starts programs from their
version's folder. The files belong to root, with modes 0755 and 0644. Tasks can read
and run them, but no task can write, replace or remove them. The owner's tasks run as
root and can change a file's mode and dates. If one takes away the right to run a
program, Kami gives it back before the next start.

## Processes, memory and processor time

Tasks from channels all run as one user, `kami-shared` (60600). That user may have 576
processes and threads at once, in all its tasks together. The limit is set when a program
starts, and the program cannot raise it. The owner's tasks run as root, for which Linux
has no such limit.

The Controller gives the container 1,024 processes and threads. Without a limit of their
own, tasks from channels could use all of them, and then the Host could not start
anything. The most counted at once on arm64:

| Program | Processes and threads |
| --- | --- |
| Codex on a task, for a channel and for the owner | 50 and 65 |
| Claude Code on one, for a channel | 24 |
| OpenCode on one, for a channel | 28 |
| Chromium with no page, one page, five pages | 112, 129, 182 |
| Chromium in another count, the most seen | 212 |
| `npm install` | 11 |
| `vite build` | 37 |
| `vitest` with 40 test files | 56 |
| `next build` | 50 |
| The Host with its helpers, just started | 70 |

The 1,024 are divided so that all of this fits at the same moment:

| For | Processes and threads |
| --- | --- |
| Two tasks from channels, each with Codex and a full browser: 2 × (50 + 212) = 524, and 52 for a build | 576 |
| One task of the owner's with a browser: 65 + 212 | 277 |
| The Host | 70 |
| A new version on trial, which has this room beside the 576 | 100 |

A third browser in channels does not fit. Over the limit a program cannot start another
one, and Kami's message says why. Two tasks of the owner's with a browser fit while the
channels are quiet. To allow more, raise the Controller's limit first.

Linux counts per user, not per container. Several Hosts on one computer share the 576
unless their containers have user namespaces.

If the container runs out of memory, Linux ends the programs of tasks before the Host.

Programs also give way to the Host when the processor is busy: tasks from channels run at
nice 19 and the owner's at nice 5. Measured on two processors, with a small piece of work
every 5 ms in place of the Host:

| Busy processes | At nice 0 | At nice 5 | At nice 19 |
| --- | --- | --- | --- |
| None | 6.9 ms | | |
| 60 | 20 ms | 11 ms | 5.6 ms |
| 400 | 58 ms | 29 ms | 5.6 ms |

Nice 5 takes nothing from the owner's tasks while a processor is free. Beside 60 busy
processes of channels, a task of 2 seconds took 5.7 seconds at nice 5 and 11.4 at nice 10,
which is why it is not more than 5.

## Testing

The usual tests need no account and no network. They replay recordings of the real CLIs
through the real drivers. Two of them cover the whole way:

```bash
go test ./tests/live                          # the steps of the live test, on a recorded Codex
node frontend/tests/agentsHostJourney.cjs     # the web app against the Host's own code
```

The second needs the packages of `frontend` and `desktop`. `CHROME_PATH` names a browser if
Playwright has none.

### With your own accounts

This works with each CLI on `PATH`, on the account that it is signed in to. **It uses quota,
and money where the CLI has an API key**, so nothing runs without the variable:

```bash
RUN_LIVE_AGENTS=1 go test ./tests/live -run Agents -v
RUN_LIVE_AGENTS=1 KAMI_LIVE_AGENTS=codex,claude go test ./tests/live -run Agents -v
```

A CLI that is not installed is skipped, unless `KAMI_LIVE_AGENTS` names it. For each CLI, in
parallel, the test reads models and quota, does a turn, steers and interrupts one, kills the
CLI while it works and resumes the conversation. Each step has its own time limit, and a
failure names the step. The CLI runs in a temporary folder but, unlike in the Host, without
Kami's sandbox. Its conversation is deleted at the end; if that fails, the output says which
one is left.

### Recording a new version of a CLI

When a new version speaks differently, record it again. The real program runs in an empty
home against a played model on this computer, so this needs no account:

| CLI | Command | Recordings |
| --- | --- | --- |
| Codex, Antigravity | `KAMI_RECORD_RPC=/tmp/rpc go test ./internal/cliagents/driver -run TestRecordRPC`, with both on `PATH` | Copy `codex` and `agy` to `internal/cliagents/driver/testdata` |
| Claude Code | `KAMI_RECORD_CLAUDE=/tmp/claude KAMI_REAL_CLIS=claude=<version> cliagents.test -test.run TestRecordClaude`, in an arm64 Host image prepared as below | Copy the files to `testdata/claude` |
| OpenCode | `KAMI_RECORD_OPENCODE=/path/to/opencode go test ./internal/cliagents/driver -run TestOpenCode` | Written to `testdata/opencode` directly |

Read the difference before committing it, and see that it has no address, name or token. Then
run `go test ./internal/cliagents/driver`. The format is described in
`internal/testsupport/clifixture/fixture.go`, and that of OpenCode in
`internal/cliagents/driver/opencode_fixture_test.go`.

### With the real CLIs in the Host image

To install the real CLIs and run a scripted task with each, build the test for Linux and start it in a Host image. It
downloads about 600 MB and needs no account:

```bash
GOOS=linux CGO_ENABLED=0 go test -c -o /tmp/kami-agents/cliagents.test ./internal/cliagents
docker run --rm --init --pids-limit 1024 -v /tmp/kami-agents:/t:ro --entrypoint "" \
  -e KAMI_INSTALL_CLIS=codex,claude,agy,opencode \
  -e KAMI_REAL_CLIS=codex=0.180.0,claude=2.1.358,agy=1.6.4,opencode=2.6.7 \
  <host-image> /t/cliagents.test -test.v -test.timeout 40m -test.run 'InstallTheReal|RealCLIs'
```

`KAMI_REAL_CLIS` has to name the versions that were installed, which the first test
prints. For the test with a full disk, add
`--tmpfs /root/small:exec,size=8m,mode=755 -e KAMI_SMALL_DISK=/root/small`.

Signing in can be checked without an account. This begins with invented logins, stops in
the middle and with a wrong code, and compares the login files. It asks the vendors for
links and calls no model:

```bash
KAMI_REAL_SIGN_INS=codex=/path/codex,claude=/path/claude,agy=/path/agy,opencode=/path/opencode \
  go test ./internal/cliagents/driver -run RealSignIns -v
KAMI_REAL_OPENCODE=/path/opencode go test ./internal/cliagents -run RealOpenCode -v
```

A complete sign-in needs a person and has not been checked in the Host image yet.
