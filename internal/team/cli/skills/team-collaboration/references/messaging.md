# Address participants and exchange internal messages

```sh
go-bot team members --json
go-bot team send --to coordinator --text 'The interface does not support pagination.'
go-bot team send --to bot:<member-id> --text-file ./brief.txt
go-bot team reply --id <incoming-message-id> --text-file ./result.txt
```

`members` returns `self`, `coordinator`, current `members`, `teamId`
and `conversationId`. Look up stable member IDs there. Names
and role descriptions can change; they do not grant or prove capabilities.

`send` creates internal mail and wakes the chosen recipient. Address the
coordinator as `coordinator`, or a current group member as `bot:<id>`.
You cannot message yourself, another group or the user through `send`.
Your own sender and group are determined by your host-issued connection,
not a flag or an author claimed in the message body.

The returned mail includes `id`, `seq`, `from`, `to`, `kind`, `text` and
`delivery`. A `queued` receipt confirms storage and scheduled delivery, not
that the recipient has read or completed the request. Keep the ID when you
need to inspect the correspondence later.

`reply` uses the incoming message ID. The service determines the recipient
from that original message; do not supply `--to`. Only the original recipient
can reply. A reply to ordinary mail can provide an initial substantive answer
and later results. A reply to an ask records its answer and closes that
question; a second answer to that question returns `already_answered`.

Use `ask` when you need tracked question state; see `go-bot team skills get team-collaboration --reference questions`.
Neither `send` nor `reply` publishes its body in the public group. Use `post`
for public speech. A final response cannot substitute for an internal reply.

Text must be nonempty and at most 512 KiB. Use one of `--text` or `--text-file`.
For text containing quotes, newlines or shell syntax, write a UTF-8 file and
use the file flag so the shell does not interpret the body as commands.
