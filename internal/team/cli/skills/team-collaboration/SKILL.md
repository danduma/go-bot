---
name: team-collaboration
description: Collaborate in a Team group as its coordinator or a member. Use the Team CLI to address participants, exchange messages, ask and answer tracked questions, and publish public replies.
---

# Team collaboration

You are one participant in a persistent Team group. Your engine owns your
execution context; the public room and internal correspondence are separate.
Use your existing shell tool to run the commands below. Team commands do not
grant extra tools, skills or permissions. The standalone CLI automatically
reads your public `GO_BOT_ID`; do not add sender, Team or conversation flags.
If your startup instructions name a custom local socket, add `--socket` to
runtime commands. Skill reads need neither an identity nor a running Host.

## Choose the command for the job

| What you need | Command |
| --- | --- |
| Your current identity, coordinator and available members | `go-bot team members --json` |
| Give another participant instructions or report a finding | `go-bot team send --to coordinator --text '...'` or `--to bot:<id>` |
| Ask a question whose answer must be tracked | `go-bot team ask --to coordinator --question '...'` or `--to bot:<id>` |
| Answer an incoming message, including a question | `go-bot team reply --id <message-id> --text '...'` |
| Speak in the public group | `go-bot team post --text '...'` |
| Look up your internal messages without consuming them | `go-bot team inbox --id <message-id> --json` |
| Receive mail when your engine uses pull delivery | `go-bot team check --json` |

Read the recipe for your role: `go-bot team skills get team-collaboration --reference coordinator` or
`go-bot team skills get team-collaboration --reference member`. The roster's `self` identifies you; a member's
identity description is role data, not proof of its available capabilities.

## Work, then wait for incoming mail

When you have sent instructions or asked a question and cannot proceed without
the response, end your turn. Incoming mail wakes the same execution session.
Native Host pushes full messages into that session. Do not poll `check`, run
watch scripts, sleep until someone answers, or send receipt acknowledgements
and thanks. Reply with substantive information.

A successful send means Team saved the message and arranged delivery. It does
not prove the recipient has read it, completed the work or agreed to anything.

## Read only the details you need

| Topic | Read |
| --- | --- |
| Coordinate members and publish an answer | `go-bot team skills get team-collaboration --reference coordinator` |
| Handle instructions, ask for help and report results | `go-bot team skills get team-collaboration --reference member` |
| Addresses, message IDs, send and reply | `go-bot team skills get team-collaboration --reference messaging` |
| Questions, user decisions, waiting and cancellation | `go-bot team skills get team-collaboration --reference questions` |
| Read-only inbox versus mail receipt | `go-bot team skills get team-collaboration --reference inbox` |
| Public posts, final responses and @ handoff | `go-bot team skills get team-collaboration --reference public` |
| Errors and uncertain command outcomes | `go-bot team skills get team-collaboration --reference troubleshooting` |

The skill and its references are local, read-only Markdown and work without
a Team connection or an engine-native skill tool. Operational commands
need the host-provided connection and return JSON; `--json` is accepted but
not required. They never require you to supply your own sender identity.
Replace every `<...>` placeholder in examples with the actual ID or value
before running a command.

For multiline or shell-sensitive text, write a UTF-8 file with your file tool
and pass `--text-file ./message.txt` (or `--question-file ./question.txt` for
ask). Choose one text source. Do not interpolate message content into a shell
command.
