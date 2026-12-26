# Conversations, topics, apps and agents

Status: agreed direction, 24 December 2026, with the owner's corrections of 25 December; not built yet. It sets one model for four plans:
[CLI agents](superpowers/plans/2026-12-24-cli-agents.md),
[memory and topics](superpowers/plans/2026-12-24-memory-and-topics.md),
[Kami Apps](kami-apps-plan.md) and [chat experience](chat-experience-plan.md).

## The model

**You talk to Kami, in a place, and Kami gets work done.** Three ideas, each
answering one question:

| Idea | Question | What it is |
| --- | --- | --- |
| Kami | Who am I talking to? | One assistant with one identity and one memory, everywhere |
| Place | What is this about? | The main chat, a topic, a chat inside a topic, a side chat, or an app's chat. None of them disappears by itself |
| Task | What is being done? | One job, led by a CLI agent that can start helpers. A small animated bot stands for each while it runs |

A topic can also have **duties**: work Kami does there without being asked each
time. That is what "a marketing team" or "someone in charge of support" becomes.

## Places

| Place | Made by | Its conversation | What it knows from the start |
| --- | --- | --- | --- |
| Main chat | Always there | Anything | About you, and one line per topic |
| Topic: Personal, Work, Travel, Development | Some are there from the start; you add others, or Kami offers one when a subject keeps returning | That part of life, for good | About you, plus the topic's notes and rules |
| Chat in a topic: "Night trains" in Travel | You, with "New chat" in that topic | One specific thing within the topic | The same as its topic |
| Side chat | You, with "New chat" | Anything that belongs to no topic | About you, and one line per topic |
| App | Asking for one | Using and changing that app | About you, the app's own rules and, if it belongs to a topic, that topic's notes and rules |

- **A topic is a project and a chat at once.** Travel is a lasting conversation of its own,
  which `@Travel` brings into any other chat. It also holds chats about specific things,
  listed under it. All of them share the topic's notes and rules.
- **A few topics are there from the start:** Personal, Work, Travel and Development. They can be
  renamed or archived like any other, and an empty one costs nothing.
- **Topics are few and flat.** There are no topics inside topics. Several coding
  projects share Development; each is a folder that tasks work in.
- **Topics organise, they do not wall off.** Kami can look anywhere when leaving
  something out would make the answer wrong. The memory plan defines that test.
- **An app may belong to one topic.** A trip budget made in Travel belongs to
  Travel. Goals and schedules carry the same label, and goals have no
  other category, so a topic's header shows its
  apps, goals and tasks together.
- **App conversations stay out of the way.** They open from the app and are not in
  the chat list; unread messages show on the app. An app is not a topic.
- **An app's chat holds its whole history.** Every change to an app is worked on and reported in
  that app's chat, with its Undo, wherever it was asked for. In the chat where you asked, Kami
  answers in one line with a link to the app's chat.
- **Side chats are a group of their own.** "New chat" outside a topic makes one: an empty
  conversation with the same Kami and the same memory. It belongs to no topic. It can be moved
  into one, or become one.
- **No chat disappears by itself.** Side chats and chats in a topic stay in the list until the
  owner deletes them. The newest come first, and a long list loads more as you scroll.
- **What is said in the wrong place still lands right.** A flight mentioned in
  Work is saved under Travel.

Telegram, Slack and Discord chats stay as they are and are managed in Settings.
They involve other people, so they keep their separate access rules.

## Kami evolves with its owner

The owner's wish of 25 December 2026. It is a note, not a design yet.

**Wanted:** the owner names Kami, designs it and picks a personality in the first setup step.
From there Kami evolves with them, through some built-in self-improvement.

**What the plans already have:** Kami learns rules and preferences from the conversation (Task 7
of the [memory plan](superpowers/plans/2026-12-24-memory-and-topics.md)), and an offline loop improves
its prompts for everyone (Task 20). Neither changes how one owner's Kami is as a character.

**To decide before building:**

- What may evolve: tone, how much it says, when it speaks up, its routines, skills it writes for
  itself, its look?
- Does it change by itself and say so, or does it ask first?
- Where does the owner see what changed, and how do they undo it?

**Suggested limits, not yet agreed:** the personality text the owner chose or wrote stays theirs,
and what Kami learned is kept beside it. Every change can be seen and undone. Kami never widens
its own permissions, approvals or connections.

## Functions: marketing, support, finance

A business owner does not want a topic called Marketing for its own sake. They want
marketing handled. Three different needs hide in that:

| Need | Example | In Kami |
| --- | --- | --- |
| Somewhere to think about it | "What should we post for the launch?" | The Marketing topic |
| Someone responsible for it | Draft three posts every Monday, watch two competitors, warn me if sign-ups drop | Duties on the Marketing topic |
| Someone other people talk to | Customers asking about an order | Kami on a channel, with its own instructions and access |

**Duties.** A duty says when to act, what to do, and what needs the owner's approval
first. It is set by telling Kami, and listed in the topic's header with its last
result and a pause switch. Schedules, mail wake-ups and skills already do the work;
a duty is the one place where they are seen together.

**No other face.** In every topic you talk to Kami, with the name and look the owner gave it.

**Tagging.** Typing `@Marketing` in any chat brings that topic's notes and rules into
the conversation. `@` works for apps too. This gives the feel of calling in the right
person, without separate people to keep informed.

**When separate really means separate.** Only when other people talk to it. Then it
needs its own access, its own voice, and no view of the owner's private life.
[Channels](channels.md) already works this way: each has its own instructions, and
memory, files and accounts are off until switched on. A Support channel can belong to
the Support topic, where Kami brings questions that need the owner.

### What others do

| Pattern | Who | What separates the agents |
| --- | --- | --- |
| One assistant, main chat and side chats | Muse; OpenAI's dots, which are also the same dot in every channel | Nothing; one memory |
| One agent, set up per channel | Claude Tag in Slack | Memory, tools and access per channel |
| One agent per recurring job | Notion Custom Agents | Triggers, instructions and access |
| A cast of named employees | Sintra, Marblism | Role and prompt; Sintra's helpers share one business profile |
| Several isolated agents, each bound to a channel | OpenClaw, as an option; one agent is the default | Everything |

- For a person's own assistant, the pattern is one agent. For companies it is
  agents with a defined job and their own access. OpenAI separates the two the same
  way: "your dot works on your behalf; specialist dots take on dedicated
  responsibilities within your organization". It also expects people to have several
  dots later, so this may move.
- In one small study, a single interface that picked the right agent scored 86 for
  usability, against 56 when people chose the agent themselves, and finished more
  tasks (71% against 57%). It dates from 2024 and did not test named AI employees.
- Named employees clearly sell. No evidence was found that they work better than one
  assistant with the same knowledge.

If owners turn out to want named employees, a topic with duties is already most of one. Separate access could be added to a topic later without
changing the model.

## Agents doing the work

Work is done by real CLIs (Codex, Claude Code, `agy`, OpenCode). The bots you see
are drawings of them.

```text
You  ->  Kami, in a chat  ->  Task  ->  Orchestrator, a CLI
                                          |-- helper, a CLI --.
                                          '-- helper, a CLI --'  message each other
```

- **One orchestrator per task.** Kami starts it with the request and the topic's
  notes. It plans, does the work, and checks the result before Kami reports it.
- **It works alone by default.** It starts helpers only for parts that can really run
  at the same time or need a different CLI. Most tasks are one agent.
- **Why not one per topic.** A topic lasts for years and holds unrelated work. Its
  orchestrator would carry all of that into every task and could do one thing at a
  time. The topic's lasting knowledge is in its notes, which every task gets. An
  orchestrator starts clean, and ends with its task.
- **Apps are the one long case.** An app keeps its session, so the same agent makes
  the next change to it.

**Agents can talk to each other, and see what the others are doing.** This is
OmniHarness's agent messaging, brought into Kami:

- `list_peers` shows each agent's job, current step, folder, branch and changed files.
  Kami reads these from the CLI's own events, so keeping them current costs no tokens.
- `send_message` reaches one agent. A busy one gets it after its current turn, and an
  idle one wakes up. The answer arrives later as a message; nobody waits or polls.
- Agents see the others in their own task, and any other task working in the same
  folder or repository, so two tasks do not undo each other's work.
- It is for coordination: "I changed that function's name", "is the schema final?".
  There is no shared room, no round of introductions and no turn-taking. An agent
  that has nothing to say costs nothing.

**What they can touch.** An agent reads what it needs and writes only in its task's
folder, its temporary folder, and the shared folder of installed tools. Helpers get the
task's folder, or their own Git worktree. Work outside that folder is given to
the task when Kami starts it.

**What you see:**

- **A bot is a running agent.** Its look says what kind of work it does and its state
  shows progress. A task shows its orchestrator, with any helpers beside it.
  Messages between them appear in the task's log.
- **A bot is named after its job**, such as "Researcher" or "App builder", not after a person.
  The job decides its shape, antenna tip and movement, so they are always the same. Its color
  varies from task to task. See [Bot avatars](bot-avatars.md#looks-for-jobs).
- **Kami looks like Kami.** Only in the main chat does it take other shapes while it works. In
  topics, side chats and app chats it keeps the look and name the owner gave it.
- **You do not talk to task bots.** To redirect one, tell Kami in the same
  conversation; Kami passes it to the orchestrator mid-task.
- **The orchestrator reports to Kami**, and Kami answers in the place where you asked. Changes to
  an app are reported in the app's chat, and the place where you asked gets a link.
- **Which CLI, account and model** is Kami's choice, or yours when you say so.
  The task shows it in small print.
- **Specialists become skills.** "Review this like a security expert" is a set
  of instructions given to an agent, not a person who has to exist.

### What happens to Teams

Teams were group chats with a coordinator and permanent Bots with identities. Each
message could set off several bots, which spent tokens keeping one another informed.
They are removed. What was useful in them has a better home:

| In Teams | Now |
| --- | --- |
| The room and its instructions | A topic with duties |
| Bot roles and built-in teams | Skills, and topic starters such as "Marketing" and "Competitor watch" |
| The coordinator | One orchestrator per task, a real CLI |
| Bots writing to each other | Agent messages, only when the work needs them |

The texts of the built-in teams and roles are in Git history, in
`internal/team/definitions/builtin` before the commit that removed Teams.

## Approvals and the bell

**What cannot be undone and can do harm waits for the owner to press a button.** The
Host enforces this outside the model. Nothing Kami or a worker writes or calls can
approve it.

| Waits for the button | Goes ahead, once the connection allows changes |
| --- | --- |
| Send an email or message, invite people, publish, pay, delete something in an account | Label, archive, write a draft, edit something that keeps its earlier version |
| Delete an app with its records, or many records at once; forget something for good | Undo an app's last change; correct a note |

- **The Host decides which kind it is**, from a fixed list per service. The model does
  not. What the list does not know waits for the button.
- **The button sends exactly what the card shows.** Kami draws the card itself; neither the
  model nor an app can make one that counts. The answer must come from the owner's
  signed-in app.
- **"Typing yes is enough"** is a setting, off by default. When it is on, the Host itself
  looks for a plain "yes" typed by the owner in that chat after the request, when it is the
  only one waiting there. Only the owner can change this setting, or the access of a connection.
- A connection added in Settings starts on "Only read". One added from a chat reads first
  and asks once more before its first change. "Make changes without asking" stays
  as a choice per connection that only the owner can make.
- **Where it appears:** in the chat that started the work, whoever does it: Kami, a CLI
  worker, a duty or an app's job. In the owner's Telegram, Slack or Discord, a line
  says that something is waiting in Kami.
- **The chat gets a mark, and a bell lists everything waiting for the owner**, from
  every chat: approvals, questions, and sign-ins that need them. An item opens its chat
  at that point. Answering on one device clears it on all.
- **It can wait for days.** The request is saved on the Host and survives a restart.
  The work goes on with other things or waits, and the outcome arrives as a message.
- **It happens once.** The Host makes the approved change itself. If it stops in the
  middle and cannot tell whether the change was made, it says so and does not try again.
- Channels used by other people stay read-only.

**What this lock does not cover.** The Host sees requests that go through Kami. It cannot
judge a button pressed on a website where the owner signed Kami's browser in, a command
that uses a login the owner put in the shared home (such as `git push` or `gh`), a token
shared through "Share with command-line tools", or files on the Host's own disk. Kami's
instructions say to ask first there, but that is a request to a model, not a lock.
Settings says so beside each of these.

## Screens

**Four places, on every device:** Chats, Today, Plans, Apps. Today holds ideas and the
feed. Plans holds goals and scheduled tasks. Everything else is in Settings, in five
groups: Assistant, Memory, Accounts, AI and General.

- **Chat** opens on the main chat. Pinned apps sit in one row at its top, as
  icons with a short live line such as "€420 left" or "3 due". The row folds away
  while scrolling. A topic shows its own pinned apps the same way.
- **Chat list:** the main chat under the name the owner gave the bot, then Topics, then
  Side chats. Unread marks on each. A topic's chats are listed under it, with "+" on the
  topic for one more.
- **Running work:** a bot in the chat that asked, and one "2 working" button in the
  header that lists everything running, from any place.
- **Bell:** in the header of every screen, with the number of things waiting.
- **Apps:** grid, search, filter by topic, "Ask Kami for an app", market.

Web and desktop have the same parts, with Apps replacing both Spaces and Teams in
the side rail.

## One example

> In **Travel**: "Make me a budget app for Lisbon."
>
> Kami makes the app's chat and answers in Travel with one line and a link to it. There, an app
> builder bot is at work. It is Claude Code, working in the app's folder.
>
> When the app is ready, Travel gets it as a card. It belongs to Travel, and gets pinned to
> the main chat.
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
- a chat in a topic: a session with that `topic`; a side chat: a session without one;
- an app's session, saved with the app, and an optional `topic` on the app.

An app's design rules ("always dark", "amounts in euros") live in `AGENTS.md` in
its source folder, which every CLI reads by itself. Kami adds that file to the
app's conversation. Facts about your life go to the memory folder, under their
subject, so apps need no folder there.

Each app keeps one CLI session for its changes, so the worker remembers the code.
A second request while one is running joins it, using the mid-task messages the CLI
plan already has.

## What changes in the other plans

**CLI agents**: updated to match this document.

**Memory and topics**

| Where | Change |
| --- | --- |
| Decisions | "Helper Bots are outside this plan" becomes "Bots are tasks; see this document" |
| Memory folder | No folder per app; its rules are in its source. An app's topic decides which notes its chat starts with |
| Recall | `Turn` also carries the app, so its chat gets the topic's rules |
| Tasks 8, 9 | `topic` on chats and channels as well as goals and schedules; the Apps plan adds it to apps. Duties and topic starters. `@` brings in a topic |
| Tasks 13, 15 | Sidebar is the main chat, Topics with their chats, Side chats. "New chat", "Move to a topic" and "Make this a topic". No chat leaves the list by itself |
| Tasks 4, 22 | No migration: the owner has never used Kami |
| Task 21 | There are no real Kami chats to test on. Gmail still works; chats need another source |

**Chat experience**: long work goes to a CLI task, approvals follow this document, and
its cards share one implementation with the task and sign-in cards.

## Order

The [build plan](superpowers/plans/2026-12-25-kami-build-plan.md) puts all tasks of the four plans in one
order, and names who builds each shared part. All four are released together.

## Decided by the owner

- No data to carry over: the owner has never used Kami.
- One main chat, for good.
- Topics are projects that are also chats. Some are there from the start, the owner makes others, each can be tagged, and each holds chats about specific things.
- Side chats are a group of their own and never disappear by themselves (25 December).
- Changes to an app show in that app's chat; elsewhere Kami gives a link to it (25 December).
- Bots have a fixed look for their job, with a color that varies, and are named after the job (25 December).
- Kami takes other shapes only in the main chat. Elsewhere it looks as the owner designed and named it (25 December).
- Messages show a bot's picture only in chats with several bots: a still picture, with its name at the top (25 December).
- The introduction keeps "I bring a whole team" for now. How much people care about the team will show in use (25 December).
- Topics with duties replace Teams entirely. No tokens spent on bots chatting in rooms.
- Work is done by CLIs, led by an orchestrator that is also a CLI. One per task, not per topic, is the working choice.
- Agents can message each other and see each other's work, using OmniHarness's mechanism.
- Agents have bounded access to files.
- `@` brings a topic into any chat.
- What cannot be undone and can do harm needs a button press, enforced outside the model. It is asked in the same chat, which gets a mark, and a bell lists everything waiting.
- Typing "yes" can be allowed as an option, off by default.
- Accuracy and completeness of memory come before speed. A fitting emoji in the typing bubble covers the wait.
- All four plans are built and released together.
- Customer support is separate: Kami on its own channel, with its own access.

## Sources

- Muse: [how it was designed](https://muse.ai/blog/how-we-designed-muse)
- OpenAI: [introducing dots](https://openai.com/index/introducing-dots/),
  [dots guide](https://learn.chatgpt.com/docs/dots)
- [Claude Tag](https://claude.com/tag),
  [Notion Custom Agents](https://www.notion.com/help/custom-agent),
  [OpenClaw multi-agent](https://docs.openclaw.ai/concepts/multi-agent)
- Sintra: [review quoting its documentation](https://www.positioniseverything.net/sintra-ai-review-features-pricing-credits-and-limitations/)
- Study: [One Agent Too Many](https://arxiv.org/abs/2401.07123)
