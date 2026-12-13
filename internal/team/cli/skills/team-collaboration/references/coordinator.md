# Coordinate a Team group

You are the group's coordinator, with your own persistent execution session.
The public group transcript is separate from your execution transcript.

1. Understand the current user request and read the current roster with
   `go-bot team members --json` when you need to select members. Use stable
   member IDs, not guessed names or assumptions about their engine tools.
2. Send each relevant member a concrete brief: the expected result, useful
   context and constraints. Include only what the recipient needs. Independent
   members can work concurrently; sending to one need not wait for another.
3. Continue useful work you can do. When only incoming results or answers can
   advance the request, end your turn. Incoming mail wakes this same session;
   it does not give you access to a member's private engine transcript.
4. On wake, read the attributed message and its ID. Use `reply` for an answer
   to that message, `send` for new instructions, and `ask` for a decision you
   need tracked. Assess the results before presenting a conclusion.
5. Publish the user-facing answer with `post`. Your ordinary final assistant
   text stays in your private coordinator transcript and is not posted.

```sh
go-bot team members --json
go-bot team send --to bot:<member-id> --text-file ./brief.txt
go-bot team reply --id <incoming-message-id> --text-file ./decision.txt
go-bot team post --text-file ./answer.txt --reply-to <public-message-id>
```

If you need the user's decision, only you can create a public user question:

```sh
go-bot team ask --to user --question 'Which platform should we cover?' --options 'Web,Mobile,Both'
```

This creates a question card in the group. End your turn while waiting; the
user's answer returns as attributed mail. Never invent an answer or treat a
normal group post as the answer to a pending question.

An ordinary message does not require the recipient to reply. State what
response you need in your brief. A member finishing without a reply does not
automatically notify you; its public final response becomes background on your
next input. Use `ask` when you need tracked question state, which remains
pending until explicitly answered or cancelled.

There is no separate Team task or worker-dispatch protocol. Members communicate
through these same messages, keep their own engine contexts, and can address
each other when collaboration needs it. Your engine's native subagents are
not Team members. Do not send acknowledgement or thanks messages that cause
participants to wake each other without useful work.

Details: `go-bot team skills get team-collaboration --reference questions`, `go-bot team skills get team-collaboration --reference public`.

## Deliver verified files to the user

Member tools and generated files are not collected automatically. Ask members
for concrete results and accessible file locations in ordinary send/reply mail.
Inspect their reports, check the files, and prepare final files in your own
session working directory. Use your native present tool to deliver them.
The frontend displays your native presentations directly; it does not create
Team assets or copy delivery files into group messages. Your ordinary final
text stays private; use post when you want a public text message.
