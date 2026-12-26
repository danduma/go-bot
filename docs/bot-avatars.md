# Bot avatars

Kami is a small animated bot: one body, one eye and one antenna. The body tells
what kind of work it does, and the antenna tip does the work. Agents that run tasks
will use the same drawings; see [the shared model](conversations-and-agents.md).

| Who | Default look | Where the choice is kept |
| --- | --- | --- |
| Kami | `bit:square.dot.sort.amethyst` | In the account (`/v1/board/settings`), with a copy on each device (`kami.chief`, `chief.txt` on mobile) |

Users change its name, colour, shape, antenna tip and signature move in **Settings → Assistant →
Name and look**. A saved value that is not a known `bit:` look gives the default.

`CAST` in `bits.ts` has 32 designed looks for kinds of work, and `makeBot` makes one
from a job title. The introduction uses them now.

## Its name

The app is always called Kami. The name the user gives belongs to who they talk to: the main
chat, replies, the message field, voice calls, notifications and what the model is told.
Without a name, all of these say Kami and the model is told nothing extra. The greeting stored
at the start of the main chat says "Kami"; clients show it with the chosen name (`chat/welcome.ts`).

`ChiefStore` (`frontend/src/bots/chiefStore.ts`) serves Web, Desktop and mobile. It draws the
device's copy at once, saves only what changed and keeps a choice made offline until the
account has it. Another account on the same device starts with its own.

## In a chat

- **One bot answers:** messages carry no picture and no name. The header on the phone, and the
  line with the typing bubble on Web and Desktop, show the bot at work. This is every chat today.
- **Several bots answer:** each message has the picture and the name of its bot above it. The picture
  is still. No such chat exists yet, and messages do not record which bot wrote them.

## Looks for jobs

Decided on 25 December 2026; built with the task card (Tasks 10, 12 and 15 of the
[CLI plan](superpowers/plans/2026-12-24-cli-agents.md)).

- **The job decides the shape, antenna tip and movement.** The same job always gets the same
  ones: from `CAST` if it is one of the 32, otherwise from its title.
- **The color varies.** It comes from the task's ID, so it stays the same after a reload and on
  every device. Bots in one task get different colors, and none gets the color of the owner's Kami.
- **The name is the job**, such as "Researcher". The personal names in `CAST` are not shown.
- `makeBot` applies these rules to one bot and `teamLooks` (`looks.ts`) to the bots of one task,
  with its orchestrator first.

## Code

- `frontend/src/bots/bits.ts` draws everything as numbers and path strings, so
  Web, Desktop (`Bit.tsx`) and mobile (`mobile/src/Bit.tsx`) share it.
- `frontend/src/bots/looks.ts` has the defaults, names and state rules.

## Morphing

Each outline is 72 radii, so any shape can turn into any other. `Actor` blends
the outline, eye and colours whenever a look changes, starting from what is on
screen. While it works, Kami also takes the shapes of its
specialists and returns to its own afterwards; a switch in its settings turns
this off. This is to happen in the main chat only (Tasks 13 and 15 of the
[memory plan](superpowers/plans/2026-12-24-memory-and-topics.md)); today it happens in every chat. Reduced-motion settings show resting poses without morphing.

## Introduction

`frontend/src/onboarding/steps.ts` holds the screens newcomers see, for Web
(`Introduction.tsx`) and mobile (`mobile/src/Introduction.tsx`). They first name Kami,
pick its color and shape, and choose how it talks. Then Kami shows what it can do: it keeps
its colour and takes the shape of each job. Skipping keeps the defaults. It opens once per
account (`introduced`), when the main chat has nothing but its greeting, and again
from Name and look.

The ways to talk (`manners`) are ready-made texts for the personality in **Settings →
Assistant → Personality**, where the user can edit them. Balanced is no text at all. The first request becomes a draft; nothing is sent.
On the web and desktop a request for an app is drafted in the Development topic, also from the
first actions and from Apps; other requests are drafted in the main chat.

## Checks

`frontend/tests/bots.test.ts` covers looks, states and morphing, `chiefStore.test.ts` the name
and look across devices.
`node desktop/scripts/bots-smoke.cjs` and `introduction-smoke.cjs` check the built
Web client in Chrome.
