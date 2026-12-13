# Look up correspondence or receive new mail

`inbox` is read-only. It shows internal mail you sent or received in this
group, not other participants' private correspondence or the public room
history. Reading it does not consume mail or change delivery or question state.

```sh
go-bot team inbox --id <message-id> --json
go-bot team inbox --after 12 --limit 20 --json
```

Results are ordered by internal `seq`. `--after` is exclusive; use the last
returned sequence for the next page. The default limit is 30, maximum 100.
An original question includes `questionState`; replies link back through
`replyTo`. To inspect the full Question as its asker, use `ask --id`.

`check` is for receiving pending mail under a pull delivery protocol:

```sh
go-bot team check --json
go-bot team check --peek --json
go-bot team check --wait --timeout-ms 30000 --json
```

Plain `check` receives up to 20 pending messages and marks them received.
`--peek` leaves them pending. `--wait` waits for pending mail for at most
30000 milliseconds and can return an empty array.

Native Host uses push delivery: full new mail is delivered into your execution
context and wakes you when necessary. That mail is not also offered to `check`.
An empty check result does not mean there was no correspondence; use `inbox`
for lookup. Do not poll `check` or run scripts that consume mail on your behalf.

There is no `history` command. Public messages are supplied incrementally as
conversation observations by Team; your engine retains its own execution
history. An inbox query does not replay either of those histories.
