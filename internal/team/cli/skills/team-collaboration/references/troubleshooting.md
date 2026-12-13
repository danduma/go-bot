# Handle Team CLI errors and uncertain outcomes

Read stdout, stderr and the exit code of every command. Operational commands
return JSON on stdout when successful; service failures return a JSON error
on stderr and a nonzero exit code. Argument and connection errors can be
plain text. Skill retrieval prints local Markdown and needs no connection.

- Missing identity: group commands read `GO_BOT_ID` from their shell. It is a
  plain sender identifier, not a token. Run from the group's execution session.
- The standalone CLI is installed on the system PATH. It connects to the local
  Host's default socket; use `--socket` only if your session instructions give
  a custom address. No extra PATH or Socket environment variable is needed.
- Connection refused: the CLI cannot reach its local Team host. Report that
  actual failure; do not claim a message was sent.
- `permission_denied`: the group or member may be unavailable, or the action
  may be outside your role. Read
  the error. A member needing a user decision must ask the coordinator.
- `invalid_input`: correct the address, text, question option or flag based
  on the error and current roster. Do not guess a member ID.
- `already_answered`: the question is no longer pending. Inspect the existing
  correspondence; do not create another question to simulate an answer.
- `submission_unconfirmed`: the connection ended before the result could be
  confirmed. A write may already have happened. Do not automatically resend
  it: inspect your `inbox`, or `ask --id` if the question ID is known. If those
  do not establish the outcome, report that it is uncertain.

Repeated `send`, new `ask`, `reply` or `post` calls are new operations; do not
assume they return an old result. Use `ask --resume <id>` to wait on an existing
question. `pending` and `waitOutcome: timedOut` are not command failures and
do not mean you should send the question again.

To read the relevant instructions without contacting the host:

```sh
go-bot team skills get team-collaboration
go-bot team skills get team-collaboration --reference questions
go-bot team skills get team-collaboration --reference messaging
```
