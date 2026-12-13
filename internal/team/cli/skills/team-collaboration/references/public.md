# Speak publicly or hand off in a final reply

Internal `send`, `ask` between agents, and `reply` are not public group posts.
Publish deliberately when the user should see something:

```sh
go-bot team post --text-file ./answer.txt
go-bot team post --text 'The review is complete.' --reply-to <public-message-id>
```

Incoming group messages retain their original text, author and mention facts.
An `@Name` is accompanied by the mentioned member's stable ID and current name;
it does not turn that member into a model role or change your engine preset.
Use your current `self` identity and the conversation to interpret the messages.

`post` saves a public message under your current identity. `--reply-to` refers
to a public message in this group, not an internal mail ID. It provides a
reply relationship; it does not wake the author. Posting does not itself
dispatch any member, even if the posted text contains `@Name`.

## Final replies depend on your role

- Coordinator: your ordinary final assistant text is private. Use `post` for
  the user-facing answer. To wake a member, use `send` or `ask`.
- Member: your final assistant response is published in the group. A final
  `@Name` of a current group member asks that member to continue. It takes
  effect even if you already contacted that member with CLI in this turn.

Use a final mention only when you intend a handoff. A mention used merely to
talk about someone still wakes them. For internal peer communication with an
explicit reply relationship or tracked answer, use CLI instead. Avoid posting
the same public text with both `post` and your final response.

No public reply automatically answers an internal ask. Use `reply --id` for
that. Only a coordinator's `ask --to user` publishes a tracked user question
card. Group background is delivered incrementally; you do not need to fetch
and reconstruct the whole room on each turn.
