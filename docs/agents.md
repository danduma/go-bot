# Agents

Kami's tasks are done by coding CLIs: programs that their makers also sell for use
in a terminal. Kami installs them, keeps them up to date and starts them within
bounds. This page covers how they are installed and what they may use. Accounts,
quota and the tools for workers are added as they are built; see the
[plan](superpowers/plans/2026-12-24-cli-agents.md).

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

## Folders

```text
/root/harness/.dsh/agents/
  agents.json                 accounts, versions in use, held versions
  installs/<cli>/<version>/   never changed after installation
  installs/<cli>/current      link to the version in use, for people who look
  staging/<cli>/              an installation that is under way
  leases/<cli>/               empty files for active-version kernel locks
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

## Testing with the real CLIs

The usual tests use stand-ins and a local registry. To install the real CLIs and run a
scripted task with each, build the test for Linux and start it in a Host image. It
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
