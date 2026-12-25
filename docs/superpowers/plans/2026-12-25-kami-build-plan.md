# Kami Build Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use ultrapowers:subagent-driven-development (recommended) or ultrapowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

Status: ready to build, 25 December 2026. This is the one place for **order, shared parts
and what is left to decide**. The details stay in the plans it joins:

| Short name | Plan |
| --- | --- |
| Model | [Conversations, topics, apps and agents](../../conversations-and-agents.md): what the product is; it wins if a plan disagrees |
| CLI 1–17 | [CLI agents](2026-12-24-cli-agents.md) |
| MEM 1–22 | [Memory, topics and simulator](2026-12-24-memory-and-topics.md) |
| APP 0–7 | Tasks below; design in [Kami Apps](../../kami-apps-plan.md) |
| CHAT 0–8 | Tasks below; design in [Chat experience](../../chat-experience-plan.md) |

All four are released together.

## Rules that hold everywhere

1. **Accuracy and completeness come before speed.** A change that makes answers faster and
   worse is not accepted. Speed decides only between equals.
2. **Something shows at once.** The typing bubble with a fitting emoji covers the wait
   (CHAT 1), so nothing is cut short to win time.
3. **What cannot be undone and can do harm needs the owner's tap.** The Host enforces it.
   No model, worker, app or plugin tool can give the approval (CLI 9A).
4. **New connections can only read.**
5. **Time comes from `harness/clock`** (MEM 1) in every new timer, date and expiry, or the
   simulator cannot test it.
6. **Work on `main`**, in small commits of your own files only: `git commit -- <paths>`.

## Order

If a plan gives another order, this one applies. A task starts when everything it needs is
done. Tasks in one wave can run side by side unless a need is named.

### Wave 0: measure today's Kami

| Task | Needs |
| --- | --- |
| MEM 1 clock, then MEM 2 drive a Host, MEM 2A inbox as it was, MEM 3 cases | In this order |
| CLI 1 lasting home, then CLI 2 store and driver contract, CLI 3 installs | In this order |
| APP 0 trial of the native view | |
| CHAT 0 test set and timings | |

**Gate:** the `memory-baseline` tag exists. Until then nothing lands that changes what Kami
says: no CHAT 1–8, no MEM 4 onward. Otherwise "today's Kami" can no longer be measured.
MEM 2B runs from the tag, so it can finish during wave 1.

### Wave 1: foundations

| Task | Needs |
| --- | --- |
| CLI 4, then 5 and 6 together, then 7, then 8 | CLI 3 |
| CLI 9A approvals: Host, connections and Kami's own chats | MEM 1, CLI 2 (sandbox) |
| MEM 4, 5, 6 in order | The gate |
| APP 1 builds, then APP 2 phone storage and APP 3 records | APP 0 for APP 2 |
| CHAT 1 first sign, CHAT 2 messenger feel, CHAT 3 cards | The gate |

Until the bell and approval card arrive in wave 3, approvals from Kami's own chats keep using
today's question card with its **Allow once** button.

### Wave 2: join them

| Task | Needs |
| --- | --- |
| CLI 9, 10, 11, 12, 13 in order; CLI 14 after 10 | CLI 8, 9A; 10 also needs MEM 8 for the topic's notes |
| MEM 7, 8, 9, 10, 11, 12 | MEM 6. 7 needs CLI 8 and 9A; 9 needs 8 and CLI 9A; 11 needs 9 and 10; 12 needs 11 |
| APP 4 live information | APP 3, CLI 9, CLI 9A |
| APP 5 native feel | APP 2, MEM 8 |
| APP 6 change and undo | APP 1, APP 3, CLI 9A, CLI 10, MEM 8 |
| CHAT 4 fast front and checker | CLI 10, MEM 11 |
| CHAT 5 connect card, CHAT 6 Spotify, CHAT 7 speech | CHAT 3 for 5; CHAT 5 for 6 |
| MEM 16, 17, 18 simulated lives | MEM 2B, 3 |

### Wave 3: screens

These share the sidebar, the chat screen and the translations, so each client is edited by
**one lane at a time**, in this order. Web and phone run side by side.

| Client | Order |
| --- | --- |
| Web and desktop | CLI 15, MEM 13, MEM 14, CHAT 8 |
| Phone | CLI 16, MEM 15, CHAT 8 |

### Wave 4: prove it

MEM 19, 20, 21 → APP 7 → CLI 17 → MEM 22 → the journey below → release.
MEM 19 also needs CHAT 4, because the race must measure the model that really answers.

**Final journey**, on the running product, web and phone:

> In Travel, ask for a budget app for Lisbon. A worker builds it, it opens in airplane mode,
> and "group it by day" changes it from inside. In Work, ask for a client meeting on a
> travel date and get the one-line warning. Ask Kami to email the client: the request waits
> in that chat and under the bell, on both devices, and nothing is sent until the button is
> pressed. Replace the Host's container while a task runs, and it still finishes.

## Shared parts: one owner each

| Part | Built in | Used by |
| --- | --- | --- |
| Clock | MEM 1 | Everything with a time |
| Test CLI `clifixture` | CLI 2 | CLI tests; the simulator's stand-in worker |
| Folders a command may read or write | CLI 2 | CLI 9A, APP 4 jobs |
| Approvals and `GET /v1/waiting` | CLI 9A | Kami's chats, workers, duties, app jobs, forgetting |
| Card frame and `show_card` | CHAT 3 | Approval, task, sign-in and connect cards |
| Live events on the Host stream | Whoever comes first, in `internal/httpapi/host_events.go` | `apps.changed`, `agent.*`, `topic.*`, `approval.*`, `chat.sign` |
| Topics, and the place a chat belongs to | MEM 8 | APP 5 and 6, CLI 10, duties |
| `message_owner` | MEM 11 | Background Agent, duties, checker |

**Files many tasks touch:** `internal/host/host.go`, `api/openapi.yaml`,
`frontend/src/App.tsx`, `frontend/src/sessions/Sidebar.tsx`, `mobile/App.tsx`,
`harness/assembly/native_runtime.go` and the translations. Each feature wires itself in its
own file, such as `internal/host/approvals.go`, and adds one call to the shared one. Read the
file again right before editing it, and commit right after.

---

## Apps

### APP 0: Trial of the native view

**Files:** `mobile/modules/app-view/{ios,android}`, a test screen that is removed afterwards.

- [ ] Serve a folder on the phone at `https://<app id>.apps.kami.invalid/`-style addresses: a custom scheme handler on iOS, request interception on Android. Each app gets its own origin.
- [ ] Try a React app, a WebAssembly app and a 3D game in airplane mode on a real iPhone and Android phone. Check module workers, `localStorage`, IndexedDB, video seeking and the back gesture.
- [ ] Write down what works in `docs/kami-apps-plan.md`. If an origin cannot be had on iOS, the fallback is a small server on the phone's own loopback address, with a random port and secret path. Records do not depend on the origin, because they live outside the page.
- [ ] Commit `feat(mobile): show apps from the phone's own storage`.

### APP 1: Numbered builds

**Files:** `internal/apps/{builds,builds_http}.go`, `internal/apps/{application,assets_http,view}.go`, `internal/httpapi/host_events.go`, `api/openapi.yaml`, tests.

- [ ] Tests: publishing the same files gives the same build; a page left open still loads files of its own build after two more publishes; a publish cut off halfway leaves the old build live; the eleventh build removes the first, but never one that is live.
- [ ] A build is a list of paths, sizes and SHA-256 values, plus its source and a copy of the records. Files are stored once by hash.
- [ ] `GET /v1/apps/{id}/builds/current`, `/builds/{build}` and `/builds/{build}/files/{path}`; the last is cached forever.
- [ ] `apps.changed` with app, build and data position on the Host stream. Remove the 10-second and 5-second polling in both clients.
- [ ] Commit `feat(apps): publish numbered builds`.

### APP 2: Builds on the phone

**Files:** `mobile/src/apps/{library,download}.ts`, `mobile/src/{Apps,AppDocument,appStorage}.*`, tests.

- [ ] Tests: a wrong hash is refused; a download stopped at any file leaves the old build open; unchanged files are not fetched again; a deleted app frees its space.
- [ ] Pinned and opened apps update in the background. Over 25 MB waits until the app is opened, and shows progress.
- [ ] An open app is not interrupted: "Update ready", or an automatic switch when the change was asked for from inside it.
- [ ] Done when a second open makes no request and airplane mode works on both systems.
- [ ] Commit `feat(mobile): keep apps on the phone`.

### APP 3: Records

**Files:** `internal/apps/{records,records_http,query}.go`, `internal/host/app_tool.go`, `build/apps/sdk/*`, `frontend/src/apps/{bridge,cache}.ts`, `mobile/src/apps/records.ts`, tests.

- [ ] Tests: two devices edit different fields offline and both survive; a deletion beats an edit; a repeated change is applied once; a killed app loses nothing; a refused change is shown; an app cannot read another app's records.
- [ ] One SQLite file per app. Collections, `put`, `patch`, `get`, `list`, `delete` and `watch` as designed. The Host gives each change a number; clients ask for "everything after N".
- [ ] Kami's `app` tool gets `query` (read-only SQL, one statement, 5 seconds, 1,000 rows) and `write` (a batch). Deleting more than 20 records in one batch counts as something that cannot be undone.
- [ ] Remove `data.read()` and `data.write()` and the single JSON object. Export gives one ZIP.
- [ ] Commit `feat(apps): keep records that sync`.

### APP 4: Live information

**Files:** `internal/apps/{fetch,jobs,ask}.go`, `internal/host/app_jobs.go`, `build/apps/sdk/*`, tests.

- [ ] `kami.fetch`: the Host makes the request. It refuses the Host itself, its container network and cloud metadata addresses, also after a redirect or a changed DNS answer. Home-network devices are allowed for the owner's own apps.
- [ ] A request that carries a stored key and is not a plain read goes through CLI 9A, unless the owner has allowed changes for that app and address in its "…" menu.
- [ ] Jobs: a script run by Node in the sandbox of CLI 2. It reads only its app's files, writes only its temporary folder and is stopped after 5 minutes. A missed time runs once after a restart. A failing job is reported once in the app's conversation.
- [ ] Jobs call Kami's tools through CLI 9 with the app's own session. `kami.ask(prompt, schema)` uses Kami's model, and its use is shown per app.
- [ ] Market apps reach only the addresses in their `kami.json` and get no jobs or tools. Test this from page code that tries.
- [ ] Done when a dashboard with weather and today's calendar stays right for a simulated day with no Agent run.
- [ ] Commit `feat(apps): live data without a model`.

### APP 5: Native feel

**Files:** `internal/apps/manifest.go`, `internal/apps/store.go` (`topic`), `build/apps/sdk/ui/*`, `frontend/src/apps/*`, `mobile/src/apps/*`, `frontend/src/sessions/Sidebar.tsx`, `mobile/src/WorkspaceSidebar.tsx`, tests.

- [ ] `kami.json`, injected theme, safe areas, `kami.ui`, error reporting and `@kami/apps/ui`, as designed.
- [ ] Pinned row with live lines, in the main chat and in topics. Apps grid with search, topic filter and "Ask Kami for an app".
- [ ] `topic` on an app, the folded Apps group in the chat list, and `@` for apps in the message field.
- [ ] Approval and permission questions are drawn by Kami outside the page, so an app cannot imitate or press them. Test with an app that tries.
- [ ] Done when one app looks right in light and dark at 390 and 1280 px and on both phones, opens within 300 ms from storage and 100 ms from memory.
- [ ] Commit `feat(apps): make apps feel part of Kami`.

### APP 6: Change and undo

**Files:** `internal/apps/{check,undo}.go`, `internal/host/{app_tool,app_skill}.go`, `internal/host/skills/app-builder/*`, `frontend/src/apps/*`, `mobile/src/apps/*`, tests.

- [ ] Each app has one conversation, made with the app: a chat with `app` and the app's topic. Kami adds the app's `AGENTS.md` to it.
- [ ] A change asked for anywhere else runs in the app's chat, with its worker, result and Undo. The chat that asked gets one line with a link. Test it from the main chat, a topic and another app's chat, and with a second request while the first is running.
- [ ] Code changes go to a CLI task in the app's folder, on the app's lasting session. A second request joins the running one.
- [ ] Before publishing, open the build in Chromium at phone size, light and dark. A page that throws, is blank or misses files is refused, and the worker gets the reason and a picture.
- [ ] Undo restores a build and its source. The app's CLI session is told, and reads the files again. Restoring old records replaces the current ones, so it needs the owner's tap.
- [ ] Deleting an app with its records needs a tap too, whoever asks for it.
- [ ] Tests: a broken change never replaces a working app; undo followed by another change keeps the undone part out; two changes at once end in one build with both.
- [ ] Commit `feat(apps): change an app by asking, and undo it`.

### APP 7: Catalogue and guides

- [ ] Rebuild the public apps with the new SDK. Ask the owner before renaming or pushing the public `kami-spaces` repository.
- [ ] Update the app guides and the `app-builder` skill. Remove the old Spaces plans that no longer describe anything.
- [ ] Commit `docs(apps): describe Kami Apps as built`.

---

## Chat

### CHAT 0: Test set and timings

**Files:** `sim/cases/chat/*.yaml`, `internal/host/chat_latency_test.go`, `frontend/src/chat/timing.ts`, `mobile/src/timing.ts`.

- [x] 20 scripted conversations: quick facts, plans with several limits, a long task, small talk, dictated text and two languages. Each lists the claims a right answer must contain. 10 also have a planted mistake for the checker.
- [x] Time four marks on phone and Web: tap to own bubble, to first sign, to first text, to finished. They stay on the device and in the Host log, without message text.
- [x] Commit `test(chat): measure answers and waiting`.

### CHAT 1: First sign

What the owner sees while Kami thinks: three dots, then a fitting emoji in their place.

**Files:** `internal/host/chat_sign.go`, `internal/httpapi/host_events.go`, `frontend/src/chat/TypingBubble.tsx`, `mobile/src/TypingBubble.tsx`, tests.

- [ ] The client shows the dots as soon as the Host has the message, without waiting for a model.
- [ ] Side by side with choosing memories, one very small call to the fastest model of the same provider gets the message and the last two turns, and returns one emoji or nothing. It uses no memory and no tools.
- [ ] The Host sends it as `chat.sign`. The bubble swaps the dots for the emoji with a gentle pulse. While a tool runs, a fixed emoji for that tool takes over, such as 📅 for the calendar, with no model call.
- [ ] A serious message, such as illness, death or a dispute, gets plain dots. So does any answer that is not exactly one emoji from the allowed list, and any call slower than 2 seconds.
- [ ] It never delays or changes the reply, is not saved, and is not sent in notifications, speech or channels. Screen readers hear "Kami is writing". With reduced motion it does not pulse.
- [ ] Tests: text that arrives first wins; a late sign for an earlier message is ignored; the call fails and nothing else changes; a reconnect does not leave a bubble behind.
- [ ] Target: dots within 100 ms and an emoji within 700 ms, at the median.
- [ ] Commit `feat(chat): show what Kami is thinking about`.

### CHAT 2: Messenger feel

**Files:** `internal/hostruntime/reactions.go`, `harness/session/*`, `internal/board/tools.go` (prompt), `frontend/src/chat/{Composer,ChatContent,replies}.*`, `mobile/src/{ChatComposer,Message,Replies}.tsx`, tests.

- [ ] Reactions both ways, quoted replies, choices that stay chosen, the clean composer and one plain activity line, as designed.
- [ ] The owner's reaction counts as an answer in MEM 7's record of what happened to a message.
- [ ] Tests: all of it survives a restart; notifications, copied text and speech show no markers; an older client shows plain text.
- [ ] Commit `feat(chat): reactions, quotes and choices that stay`.

### CHAT 3: Cards

**Files:** `harness/tools/show_card.go`, `internal/cards/{catalog.go,schemas/*.json}`, `frontend/src/chat/cards/*`, `mobile/src/cards/*`, tests.

- [ ] The card frame, stored in the tool result, with text for clients that do not know the type.
- [ ] First cards: choice, day or week, scheduled task, connect service. The approval, task and sign-in cards use the same frame and are built with their own tasks.
- [ ] A button on a card made by the model can send a message or open something. It can never approve: only the Host makes approval cards. Test with a card that imitates one.
- [ ] On a draft card, **Send** is the approval, because the owner sees and can edit exactly what goes out. The Host makes that card from the saved request.
- [ ] Commit `feat(chat): cards in the conversation`.

### CHAT 4: Fast front and checker

**Files:** `internal/host/{front,checker}.go`, `internal/host/checker_prompt.md`, tests.

- [ ] Choose the front model on the CHAT 0 set. Drop every candidate that gets more claims wrong than the best one, beyond ordinary variation. Of the rest, take the one with the fastest first text. The checker is the most accurate one on the planted mistakes.
- [ ] Do not write text before memories are chosen. Prepare tools, skills and instructions ahead, and compact after a reply.
- [ ] The checker runs in Kami's own harness, with read and search tools only and the same recalled notes as the answer. It posts through `message_owner` in the chat it checked and marks the first bubble "Updated".
- [ ] Tests: planted mistakes are caught, right answers get silence, a correction is dropped when the owner has moved on, and nothing lands in the middle of an exchange.
- [ ] Commit `feat(chat): answer at once and check afterwards`.

### CHAT 5: Connect in the chat

**Files:** `frontend/src/connections/*`, `mobile/src/connections/*`, `internal/connectors/{service,http}.go`, tests.

- [ ] A connect card where a task needs a service. After sign-in the task goes on by itself, also when the app was closed in between.
- [ ] Google: in-app steps for a Personal-mode app, each checked before the next.
- [ ] The card says that Kami will only be able to read. More access is a choice in Settings.
- [ ] Commit `feat(connections): connect where it is needed`.

### CHAT 6: Spotify

**Files:** `thirdparty/accounts/{catalog,spotify}.go`, tests.

- [ ] OAuth with PKCE and the owner's own client ID. Read the library and top tracks, search, make a playlist. Making one can be undone, so it does not ask once changes are allowed.
- [ ] Commit `feat(connections): add Spotify`.

### CHAT 7: Speech

**Files:** `internal/speech/{service,http}.go`, `internal/speech/{outside,local}/*`, `frontend/src/chat/voice.ts`, `mobile/src/voice.ts`, desktop microphone permission, tests.

- [ ] Record in the client and stream through the Host, with words appearing as they come. It does not stop at a pause. The device recogniser stays as the fallback.
- [ ] Test the shortlist and one local model on the owner's 30–50 recordings, and pick by fewest corrections needed. Until those exist, build against one outside and one local service behind the same interface.
- [ ] Nothing leaves the Host until the owner has picked an outside service.
- [ ] Commit `feat(voice): dictation that keeps listening`.

### CHAT 8: Good manners

- [ ] Morning and evening messages are duties of the main chat. Muting is a learned rule of MEM 7. "Already handled" uses MEM 11's check before sending. First-week tips skip what the owner has already used.
- [ ] Tests: a dismissed subject does not come back; no message lands in the middle of an exchange.
- [ ] Commit `feat(chat): know when to stay quiet`.

---

## Settled, so nobody asks again

| Question | Answer |
| --- | --- |
| How long may choosing memories take? | As long as it needs to be right, with no limit in the race. The emoji covers the wait. Speed breaks ties only |
| Which model answers first, and which checks? | CHAT 4 decides by test |
| Is a typed "yes" enough? | Not by default. The owner can turn it on in Settings; Kami cannot |
| May app jobs change accounts? | As far as the connection allows, with the same tap for what cannot be undone |
| What happens in the owner's Telegram, Slack or Discord? | A line says something is waiting in Kami. It cannot be approved there |
| Vibration and sharing for apps | Not in this release. They wait for Apple's answer on its rule 4.7.2 |

## Noted, not planned yet

**Kami evolves with its owner** (25 December 2026): some self-improvement will be built in. It
starts from the name, look and personality chosen in the first setup step, and joins MEM 7 and
MEM 20. [What is wanted and still open](../../conversations-and-agents.md#kami-evolves-with-its-owner).

## What the owner provides

| What | For | When |
| --- | --- | --- |
| One read-only Google sign-in | MEM 2A | Done, 25 December 2026 |
| A model for the simulated Kami: a ChatGPT sign-in or an API key with a spending limit | Scores of MEM 3 and every later comparison | Wave 1. The `memory-baseline` tag does not wait for it, because the scores are measured from the tag |
| Marks: which events they wanted to hear about | MEM 2B | During wave 1 |
| Sign-ins for Codex (two), Claude, `agy` and one OpenCode key on the test Host | CLI 4–7 | Wave 1 |
| An iPhone and an Android phone for an hour | APP 0 | Wave 0 |
| 30–50 short recordings; a key for each speech service to compare | CHAT 7 | Wave 2 |
| A Spotify client ID, with Premium | CHAT 6 | Wave 2 |
| Reading two simulated lives; marking reply pairs | MEM 17, 20, 21 | Waves 2 and 4 |

A missing item holds up only its own task.
