# Conversations, topics, apps and agents

Status: proposal, 24 December 2026. It sets one model for three plans:
[CLI agents](superpowers/plans/2026-12-24-cli-agents.md),
[memory and topics](superpowers/plans/2026-12-24-memory-and-topics.md) and
[Kami Apps](kami-apps-plan.md).

## The model

**You talk to Kami, in a place, and Kami gets work done.** Three ideas, each
answering one question:

| Idea | Question | What it is |
| --- | --- | --- |
| Kami | Who am I talking to? | One assistant with one identity and one memory, everywhere |
| Place | What is this about? | The main chat, a topic, or an app. Each has exactly one lasting conversation |
| Task | What is being done? | One job run by a CLI worker. A small animated bot stands for it while it exists |

Nothing else has a conversation of its own.

## Places

| Place | Made by | Its conversation | What it knows from the start |
| --- | --- | --- | --- |
| Main chat | Always there | Anything | About you, and one line per topic |
| Topic: Personal, Work, Travel, Development | You, or offered by Kami when a subject keeps returning | That part of life | About you, plus the topic's notes and rules |
| App | Asking for one | Using and changing that app | About you, the app's own rules and, if it belongs to a topic, that topic's notes and rules |

- **Topics are few and flat.** There are no topics inside topics. Several coding
  projects share Development; each is a folder that tasks work in.
- **Topics organise, they do not wall off.** Kami can look anywhere when leaving
  something out would make the answer wrong. The memory plan defines that test.
- **An app may belong to one topic.** A trip budget made in Travel belongs to
  Travel. Goals and schedules carry the same label, so a topic's header shows its
  apps, goals and tasks together.
- **App conversations stay out of the way.** They open from the app, and sit in
  one folded "Apps" group in the chat list. An app is not a topic.
- **"New chat" goes away.** A passing question goes to the main chat. This is
  what prevents one conversation per thing.
- **What is said in the wrong place still lands right.** A flight mentioned in
  Work is saved under Travel.

Telegram, Slack and Discord chats stay as they are and are managed in Settings.
They involve other people, so they keep their separate access rules.

## Agents

Your guess is right: they are drawings of CLI workers doing a job, and nothing more.

- **A bot is a running task.** Its look says what kind of work it does and its
  state shows progress. Tapping it opens the task: current step, Stop, and the result.
- **You do not talk to bots.** They have no name to manage, no memory, no settings
  and no chat. To redirect one, tell Kami in the same conversation; Kami passes it
  on mid-task.
- **It reports to Kami**, and Kami answers you in the place where you asked.
- **Which CLI, account and model** is Kami's choice, or yours when you say so.
  The task shows it in small print.
- **Specialists become skills.** "Review this like a security expert" is a set
  of instructions Kami gives a worker, not a person who has to exist.
- **Several workers at once** is the CLI plan's `workflow` and parallel tasks.

### What this removes

**Teams**: group chats with a coordinator, permanent Bots with identities, and
private chats with each Bot. It is a second way to delegate the same work, with
a second set of conversations, and it is where the confusion comes from. It is
about 9,000 lines of code and 5,600 of tests across the Host and clients, and
the CLI plan would otherwise spend a task moving it to CLIs.

Kept from it: the built-in role descriptions, as skills, and the bot drawings
and animation, as the faces of tasks.

The loss is real but narrow: workers cannot talk to each other in a room you
watch. They ask Kami, who passes it on.

## Screens

**Phone tabs:** Chat, Apps, Feed, Ideas, Goals. Apps takes the place of Bots, so
nothing has to be merged.

- **Chat** opens on the main chat. Pinned apps sit in one row at its top, as
  icons with a short live line such as "€420 left" or "3 due". The row folds away
  while scrolling. A topic shows its own pinned apps the same way.
- **Chat list:** Kami, then Topics, then the folded Apps group. Unread marks on each.
- **Running work:** a bot in the chat that asked, and one "2 working" button in the
  header that lists everything running, from any place.
- **Apps:** grid, search, filter by topic, "Ask Kami for an app", market.

Web and desktop have the same parts, with Apps replacing both Spaces and Teams in
the side rail.

## One example

> In **Travel**: "Make me a budget app for Lisbon."
>
> Kami starts a task. A builder bot appears under the message. It is Claude Code,
> working in the app's folder.
>
> The app arrives in the chat as a card, belongs to Travel, and gets pinned to the
> main chat.
>
> Inside the app, you say "group it by day". The **app's conversation** opens
> over it, Kami sends the change to the same worker, and the app updates.
>
> In the **main chat** a week later: "How much have we spent?" Kami reads the
> app's records and answers there.

## How it is stored

A place is an ordinary Kami session with a label. No new conversation system:

- the main session, as today;
- a topic's session, named in its `topic.md`, as the memory plan says;
- an app's session, saved with the app, and an optional `topic` on the app.

An app's design rules ("always dark", "amounts in euros") live in `AGENTS.md` in
its source folder, which every CLI reads by itself. Kami adds that file to the
app's conversation. Facts about your life go to the memory folder, under their
subject, so apps need no folder there.

Each app keeps one CLI session for its changes, so the worker remembers the code.
A second request while one is running joins it, using the mid-task messages the CLI
plan already has.

## What changes in the other plans

Neither plan is edited yet; both are still under review.

**CLI agents**

| Where | Change |
| --- | --- |
| Goal, milestone | Teams are removed instead of moved to CLIs |
| Task 9 | Offer `app` and `show_app` instead of `space` and `showspace`. Drop `kami team` |
| Task 10 | A task records the place that asked and, for app work, the app |
| Task 12 | Replace "Teams on CLI agents" with "Remove Teams". Do it first, not twelfth |
| Task 13 | Preserving old child sessions depends on the same question |
| Tasks 14 to 16 | Drop the Bot editor. The task card gets a bot and loses its message field, since redirecting goes through Kami. The header button lists all running tasks |

**Memory and topics**

| Where | Change |
| --- | --- |
| Decisions | "Helper Bots are outside this plan" becomes "Bots are tasks; see this document" |
| Memory folder | No folder per app; its rules are in its source. An app's topic decides which notes its chat starts with |
| Recall | `Turn` also carries the app, so its chat gets the topic's rules |
| Tasks 8, 9 | `topic` on apps as well as goals and schedules |
| Tasks 13, 15 | Sidebar is Kami, Topics, Apps. No "New chat" and no "Make this a topic" |
| Tasks 4, 21, 22 | No change unless the owner has no chats or memory worth keeping; see "To confirm" |

## Order across the three plans

1. **Clear the ground.** Remove Teams, rename Spaces to Apps, remove "New chat".
   This goes first because every later step edits the same files.
2. **Side by side.** The app view, builds and records; the CLI drivers and tasks;
   the memory baseline and folder. They barely overlap.
3. **Join them.** Topics, app conversations, apps built by CLI workers, live
   data through Kami's tools, bots as tasks.
4. **Release once**, with all of it working.

Apps can be built by Kami itself, as Spaces are today, until step 3. So no plan
waits for another before then.

## To confirm

1. Remove Teams entirely.
2. Remove "New chat", leaving the main chat, topics and apps. The memory plan
   currently keeps ordinary chats and "Make this a topic".
3. Whether the owner's own Host holds anything to keep. The Apps plan assumes no
   data; the memory plan tests on, and migrates, the owner's chats and memory.
