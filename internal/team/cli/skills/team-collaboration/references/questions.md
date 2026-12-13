# Ask a question and resume with its answer

Use `ask` when you need the service to track an answer, rather than ordinary
instructions or a report. To answer an incoming question, use `reply` with
its exact message ID. Ending a turn without answering leaves it pending; the
service does not fabricate an answer or send an automatic no-reply notice.

```sh
go-bot team ask --to coordinator --question 'Should this include Mobile?'
go-bot team ask --to bot:<member-id> --question-file ./question.txt
go-bot team reply --id <question-id> --text 'Yes, include Mobile.'
```

An ask returns a Question whose `id` is the original question message ID and
whose `state` starts as `pending`. This is a successful result, not an error.
Save that ID. End your turn when waiting; incoming answers wake the same
session. A member may omit `--to` to ask the coordinator. A coordinator must
name a recipient explicitly.

Only the coordinator can ask the user:

```sh
go-bot team ask --to user --question 'Which platform?' --options 'Web,Mobile,Both'
```

This publishes a question card. The user answers through that card. `--options`
is a comma-separated list of up to 16 distinct, nonempty answers; a reply must
match one exactly when options are supplied. Members needing a user decision
ask the coordinator instead.

## Inspect or wait for an existing question

```sh
# Read current state; this does not send another question.
go-bot team ask --id <question-id>

# Bounded wait for the same question; it also does not send again.
go-bot team ask --resume <question-id> --timeout-ms 30000
```

Only the asker can inspect or resume a Question with these commands. `--wait`
can also be added to the initial ask, or to `ask --id`. Prefer ending your
turn and letting the host deliver the answer over holding a shell waiting.

Nonwaiting ask returns the Question directly. A waiting call returns
`{ "question": ..., "waitOutcome": ... }`. Read `question.state`:

- `answered`: use its `answer`; the matching reply was saved and sent to you.
- `cancelled`: no answer was supplied; read `reason` and adjust your next step.
- `pending` with `waitOutcome: timedOut`: the wait ended, but the question
  remains open. Do not resend it as a new question.
- `pending` with `waitOutcome: interruptedByMail`: handle the new incoming
  mail before deciding whether to keep waiting.

The wait limit is 1–30000 milliseconds. Ending an execution turn or timing out
does not cancel a question. A user cancellation, membership change or reset
may cancel it. Neither an ordinary public post nor a final assistant response
counts as an answer to a pending ask.
