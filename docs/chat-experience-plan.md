# Chat experience plan

Status: in progress, 24 December 2026. The Host and Web part of step 0 and the
first speed fixes are done. The rest is agreed; its tasks are CHAT 0 to 8 in the
[build plan](superpowers/plans/2026-12-25-kami-build-plan.md), which joins it with the CLI, memory and
Apps plans under the [shared model](conversations-and-agents.md).

Goal: talking to Kami should feel like messaging a quick, capable friend. The
reference is a review of a two-week conversation with Meta's Muse app. Facts
about Kami below come from reading the code, except where a measurement is given.

## What makes the reference good

1. It answers fast, keeps working, and comes back when it finds something better.
2. It behaves like a messenger: short bubbles, reactions both ways, quoted replies.
3. Choices and data are touchable parts of the conversation.
4. The screen is nearly empty: attach, text, microphone.
5. Connecting a service is one tap, offered at the moment it is needed.
6. Speech input is good enough to use by default.

## Where Kami stands

| Area | Today | Gap |
| --- | --- | --- |
| One-tap replies | `replies` fenced block, parsed by both clients, 2–4 options | Buttons vanish after the next message; no chosen state; a set of one is not allowed by the prompt |
| Goals, Ideas, Feed, personality | Implemented in `internal/board` | Polish only |
| Background Agent | `internal/proactive`: arrangements, plugin events, `send_to_main` | Conversation changes wait for 10 quiet minutes and 30 minutes between runs, so it cannot check an answer just given |
| In-chat cards | App, browser, image, video and file cards | No small data cards |
| Reactions, quoted replies in chat | None found | New |
| Speech | Device recogniser on mobile, browser recogniser on Web, none on Desktop. Stops at the first pause | New recogniser |
| Google | Plugin works, but each user creates a Google Cloud project and supplies an OAuth client file | Main obstacle to "easy" |
| Spotify | None | New plugin |
| Composer | Attach, model picker, permission shield, stop, dictate, send | Too much for the main chat |

## Decisions

### 1. Fast answer first, checker behind it

Two roles for each main-chat message:

- **Front**: the main Agent on a fast model with low reasoning effort. It answers
  directly, and hands anything long to a [CLI task](superpowers/plans/2026-12-24-cli-agents.md)
  with "On it" plus the constraints it understood. The chat stays free for the next message.
- **Checker**: a separate run after the turn ends, on a stronger model. It gets
  the question, the answer, the tool evidence and any newer messages, and may
  only read and search. It returns one of: nothing, correction, or addition.

Rules that keep the checker useful:

- Run it only when the answer contains checkable claims: prices, times, rules,
  availability, routes, or a completed action. Skip small talk.
- Speak only if the change would alter what the user does. Silence is the norm.
- At most one follow-up per answer. Drop it if the user has moved on or already
  acted, unless the mistake is costly.
- Wait for a pause; never post into a running exchange.
- Mark the original bubble "Updated" and link it to the correction, so nobody
  acts on the old text later.
- The front must say when a figure is an estimate. A checker is not a licence to
  guess confidently.

This needs its own runner. The existing proactive service is one serial driver
with long quiet windows. Delivery can reuse the durable, deduplicated
`DeliverProactive` path, which the memory plan extends to topics, and posts in the chat
it checked. That path currently makes the main Agent write the final
message, which keeps one voice but costs one more model call.

### 2. Reactions

- **Kami to user**: the reply may start with a one-line reaction marker, parsed
  and hidden like the `replies` block. It appears before the text streams and
  needs no extra model step, which a tool call would normally add. Push notices,
  copied text and speech must strip it.
- **User to Kami**: long-press a bubble. Store a log-only, ignorable session
  event, which the v4 journal already permits, and give it to the model as context on
  the next turn. A reaction does not start a turn.
- **Prompt**: about one message in ten, one specific emoji, for mood, good news
  or a vivid topic. Never instead of an answer. No generic thumbs-up.

### 3. Cards: our own small catalog, shaped like A2UI

A2UI did not disappear. Version 1.0, its first stable release, came out on
11 November 2026 under Apache 2.0. It has an official React renderer, but no
official React Native one. The community React Native project is small and uses
older message names. The specification itself expects production apps to define
their own catalog.

So: adopt its ideas and component format, not a dependency yet.

- A `show_card` tool takes a card type and data. Each type is a JSON Schema on
  the Host and one native component per client.
- Use A2UI 1.0's flat component objects, data paths and named actions, so a real
  renderer can be added later without changing stored messages.
- Keep the card in the tool result's metadata, as App cards do. A2UI does not
  define saving or replaying, and our history must.
- The model fills in data; the app owns layout. This is what keeps cards quick,
  consistent and free of bloat. Free-form interfaces remain the job of Apps.
- An action either sends a visible user message or calls a named Host operation.
  A change in an outside account follows [Approvals](conversations-and-agents.md#approvals-and-the-bell).
- Unknown types and versions show their plain-text fallback.

| Card | Interactions |
| --- | --- |
| Choice | Pick one or several; chosen state persists |
| Day or week | Open event, accept or decline, remove |
| Connect service | Connect, then continue the task |
| Scheduled task | Pause, change time, run now |
| Options list (places, flights, products) | Open, shortlist, compare |
| Draft (email or message) | Edit in place, save as draft, send |
| Progress | Live steps for a long task, stop |
| Tracks | Open, add to playlist |
| Link preview | Open |

Build the first four, then add others when a real conversation needs them. Progress is the
CLI plan's task card, and its sign-in card is a Connect card: one implementation each.

### 4. Connectors

A connect card appears when a task needs a service, runs authorization in a
native sheet, then **resumes the original task by itself**. The authorization
flow and native loopback receiver already exist; the card and resume are new.

**Google** has a policy cost as well as an engineering one.

- Reading, modifying or composing Gmail uses restricted scopes. `gmail.send` is
  sensitive only.
- An app that handles restricted data on servers needs verification and a
  security assessment at least every 12 months. Google states no price.
- In Testing status, users are capped at 100 and access expires after 7 days.
- Google now has a *Personal* mode: no verification and no 7-day expiry, but only
  for the Google account that created the app.

| Route | Best for | Catch |
| --- | --- | --- |
| Personal mode with a guided setup | The owner, now | Still a one-time Google Cloud setup |
| Verified shared Kami app | Other people, one tap | Verification and yearly assessment |
| Third-party connector service | Many services quickly | Mail passes through another company; not yet researched |

Decided: Kami is for other people too. Until a shared app is worth verifying,
each person creates their own Google app in Personal mode, led by in-app steps
with direct links and a check after each one. A service account is not an
alternative: it cannot open a personal Gmail inbox. The shared, verified app
replaces these steps later without changing the connect card.

**Spotify** suits a personal app: OAuth with PKCE needs no secret, and reading
the library, top tracks, search and creating playlists remain available. The
Personal tier allows the owner, who needs Premium, plus five other people. A
public app needs the Business tier, which requires a registered business. So
other people also bring their own Spotify client ID for now. The
recommendations endpoint could not be confirmed, so the model should choose the
songs and use search to find them.

### 5. Speech

Record audio in the client and stream it through the Host to a transcriber,
showing words as they arrive. Decided: the person chooses between an outside
service and a local one wherever a local one can run. The device recogniser
stays as the fallback. Both options use the same recording and streaming path.

- Pick the outside service and the local model by testing 30–50 real recordings, including
  place names, street noise and mixed languages. Published benchmarks disagree
  and many come from vendors. Shortlist: ElevenLabs Scribe realtime, AssemblyAI,
  Deepgram, OpenAI.
- Supply hint words from the calendar, contacts and recent chat.
- Do not stop at a pause. Tap to stop, or hold to talk.
- Tell the model that a message was dictated so it can read through mistakes.
- State plainly in settings where audio goes. Nothing is sent outside until the
  person picks an outside service. Keys stay on the Host.

### 6. Speed and simplicity

Found by reading; measure before changing:

- Done: saved events, question cards and newly opened chats were polled every
  500 ms. They now wake the stream.
- Done: the clients typed replies out at up to 360 characters a second, so a
  300-character reply finished about 2 seconds after it had arrived. It now
  finishes in about 0.3 seconds.
- Before each first model call the loop refreshes tools, skills, instructions,
  runtime context and time, flushes to disk, and may compact history. Prepare
  these ahead and compact after a reply, not before one.
- Anthropic prompt caching is on for the official endpoint, for requests with
  tools. Still to check with a real key: how much of each prompt is read from the
  cache, and that the prompt prefix stays stable for the other providers.
- The mobile conversation uses a plain `ScrollView`. Check long histories on a
  real phone, and virtualise if frames drop.

**Baseline.** Time the Host adds, with a scripted model whose own time is
subtracted. Median / slowest in ms, from two alternating rounds of 20 samples
on a busy 16 GB Mac; the first figure is the better round's.

| What the person waits for | Before | After |
| --- | --- | --- |
| Own message confirmed, short chat | 217 / 566 | 55 / 248 |
| Own message confirmed, 200 earlier turns | 394 / 668 | 132 / 446 |
| Own message confirmed, new chat | 231 / 606 | 125 / 453 |
| Tool result shown | 235 / 501 | 29 / 61 |
| Question card shown | 287 / 532 | 17 / 79 |
| Turn marked finished, short chat | 324 / 501 | 18 / 64 |
| First text, after the model sends it | 0.5 / 13 | 0.5 / 21 |

A later pass stopped rereading history and tools before every turn. Between
accepting a message and asking the model, the Host now spends about 15 ms in a
short chat (55 ms before) and about 20 ms after 200 turns (130 ms before).
Accepting a message in an unloaded 200-turn chat still takes about 220 ms, down
from roughly half a second, because its journal is read and checked again.
Repeat with
`KAMI_CHAT_LATENCY=1 go test ./internal/host -run '^TestChatLatency$' -v -count=1`.
Its scripted model now takes no time of its own, so every figure from the tap on is the Host's.

**On the screen.** Web, desktop and the phone time every message that is sent by hand, from
the tap to the frame that shows its bubble, the first sign that Kami is working, the first
text and the finished answer. **Seen** has one meaning everywhere: the part is in the visible
end of the chat, more than a tenth opaque with every fade around it, in a frame that is on the
screen. So a bubble does not count while it is still transparent, or hidden behind the welcome
page of a new chat. A mark that something else than Kami held up is left out: after a question
to the owner, a lost connection, or leaving the chat. The last 200 stay on the device, and each
is one line in the Host log, without text or IDs:

    chat timing client=ios kind=plain end=finished bubble=31 sign=31 emoji=610 text=840 finished=2100

`kind` is `queued` when an earlier answer came first or was still being typed out, and `files`
when an upload did; compare only `plain`. `end` says why there is no later mark; `left` also
means that the page was closed, which keeps what was measured until then. In a browser console,
`kamiTimings()` shows the median and the slowest, and `kamiTimings.clear()` starts again. From a
log:

    grep 'chat timing client=ios kind=plain' LOG | grep -o ' text=[0-9]*' | cut -d= -f2 |
      sort -n | awk '{v[NR]=$1} END {print NR, v[int((NR+1)/2)], v[NR]}'

Chat timings do not include the time a phone needs to notice the tap, or a screen to light up.
Not measured yet: a real phone and a real model.

**First sign.** The typing dots appear at once and turn into an emoji that fits what
Kami is thinking about, as the dot does. A very small side call picks it, so it never delays
the reply. While a tool runs, the emoji shows that instead.

Targets, at the median on a warm Host: sent bubble and dots visible within 100 ms, emoji
within 700 ms, tap feedback within 50 ms. First text comes as soon as it can without losing
accuracy: it is measured, and has no limit that memories could be cut for.

Main chat screen: attach, text and microphone; send replaces the microphone when
there is text. Move model and permission controls into the menu. Replace
"3 tool calls" with one plain line such as "Checking trains…", expandable.

## Order of work

| Step | Deliver | Done when |
| --- | --- | --- |
| 0. Baseline | Timing marks from tap to first text; a scripted set of about 20 conversations | Median and slowest cases are known for a phone and Web |
| 1. Messenger feel | Reactions both ways, persistent choices, quoted reply, clean composer, plain activity line | Works on mobile and Web, survives restart, push and speech show no markers |
| 2. Fast front, checker | Speed fixes, fast default for the main chat, checker runner, "Updated" link | Targets met; in the test set the checker catches planted errors and stays silent on correct answers |
| 3. Cards | `show_card` and the first four cards | Same card works on both clients, after restart and on an older client |
| 4. Connectors | Connect card with resume, guided Google Personal mode, Spotify plugin | From "connect Spotify" to a playlist without leaving the chat, apart from sign-in |
| 5. Speech | Recorded test, chosen service, streaming dictation, then calls | Clearly fewer corrections than the device recogniser on the same recordings |
| 6. Good manners | Morning and evening rhythm as duties, muting through the memory plan's learned rules, "already handled" replies, first-week tips that skip known features | A dismissed topic does not return; no message lands mid-exchange |

Files, tests and order are in the build plan.

## What not to copy

- Repeated reminders and advice nobody asked for, such as telling the user to sleep.
- Treating every calendar entry as a real commitment.
- Long answers to someone on the move.
- Frequent corrections. Track the rate: a rise means the first answer is too hasty.

## Sources

- A2UI: [1.0 announcement](https://developers.googleblog.com/en/a2ui-10-build-delightful-fast-reliable-agentic-experiences/), [specification](https://github.com/a2ui-project/a2ui/blob/main/specification/v1_0/docs/a2ui_protocol.md), [community React Native renderer](https://github.com/sivamrudram-eng/a2ui-react-native)
- Google: [restricted scopes](https://developers.google.com/identity/protocols/oauth2/production-readiness/restricted-scope-verification), [Gmail scopes](https://developers.google.com/workspace/gmail/api/auth/scopes), [publishing status and Personal mode](https://support.google.com/cloud/answer/15549945)
- Spotify: [access tiers](https://developer.spotify.com/documentation/web-api/concepts/access-tiers), [February 2026 changes](https://developer.spotify.com/documentation/web-api/tutorials/february-2026-migration-guide), [PKCE](https://developer.spotify.com/documentation/web-api/concepts/authorization-code-pkce-flow)
