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
2. Download it into a staging folder and compare the sha512 before unpacking.
3. Give the files to root and write them to the disk.
4. Start it with `--version`, then start it the way a task does and wait for its first
   answer. It runs signed out, as the owner's user and as the user for channels. It
   can read the system and its own files and write one temporary folder. It cannot
   read accounts, tasks or either home.
5. Rename the folder to its version, then put that version into `agents.json`.

If the power fails at any of these steps, the version in `agents.json` still works,
and the next look for updates clears up the rest.

A task keeps the version it was started with. Kami keeps the version in use, the one
before it, and any other that a process still runs from. It deletes the rest.

### When an update fails

| What happened | What Kami does |
| --- | --- |
| No network, or the vendor does not answer | Tries again every 15 minutes |
| The download breaks off, has the wrong sha512, or the disk is full | Tries again after 15 minutes, then after twice as long each time, up to 6 hours |
| The new version does not start, or answers wrongly | Holds it: that version is not tried again, a newer one is |
| It took over a minute, or the system ended it | Tries again; holds it after the third time |
| It was installed but fails in a task | Holds it and goes back to the version before |
| The version in use is damaged or missing | Goes back to the version before, or installs it again |

A first installation has nothing to go back to. It fails with the CLI's own message,
and Kami keeps looking for a newer version. Adding an account tries a held version
once more.

### Versions and sizes

Checked on 25 December 2026. Sizes are in MB of 1,048,576 bytes.

| CLI | Version | Download, arm64 | On disk, arm64 | Download, amd64 | On disk, amd64 |
| --- | --- | --- | --- | --- | --- |
| Codex | 0.180.0 | 158 | 417 | 155 | 416 |
| Claude Code | 2.1.358 | 162 | 335 | 158 | 311 |
| Antigravity | 1.6.4 | 117 | 339 | 127 | 359 |
| OpenCode | 2.6.7 | 121 | 253 | 123 | 258 |

All four together take 1.3 GB, and 2.7 GB once each has a previous version. Kami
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
```

`agents.json` decides which version is used, and Kami starts programs from their
version's folder. The files belong to root, with modes 0755 and 0644. Tasks can read
and run them, but no task can change them, not even one of the owner's.

## Limits on processes

Tasks from channels all run as one user, `kami-shared` (60600). That user may have
512 processes and threads at once, in all its tasks together. The limit is set when a
program starts, and the program cannot raise it. The owner's tasks run as root, for
which Linux has no such limit.

The Controller gives the container 1,024 processes and threads. Without a limit of
their own, tasks from channels could use all of them, and then the Host could not
start anything. 512 leaves the other half. The most counted at once on arm64:

| Program | Processes and threads |
| --- | --- |
| Codex on a task from a channel | 49 |
| Claude Code on one | 23 |
| OpenCode on one | 27 |
| `npm install` | 11 |
| `vite build` | 37 |
| `vitest` with 40 test files | 56 |
| `next build` | 50 |

The largest CLI with the largest of these builds is about 105, so four such tasks fit
at once. Over the limit, a program cannot start another one, and Kami's message says
why.

Linux counts per user, not per container. Several Hosts on one computer share the 512
unless their containers have user namespaces.

If the container runs out of memory, Linux ends the programs of tasks before the Host.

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
