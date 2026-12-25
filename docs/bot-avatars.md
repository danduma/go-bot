# Bot avatars

Kami is a small animated bot: one body, one eye and one antenna. The body tells
what kind of work it does, and the antenna tip does the work. Agents that run tasks
will use the same drawings; see [the shared model](conversations-and-agents.md).

| Who | Default look | Where the choice is kept |
| --- | --- | --- |
| Kami | `bit:square.dot.sort.amethyst` | On the device (`kami.chief`, `chief.txt` on mobile) |

Users change colour, shape, antenna tip and signature move in **Settings → Design your
Kami**. A saved value that is not a known `bit:` look gives the default.

`CAST` in `bits.ts` has 32 designed looks for kinds of work, and `makeBot` makes one
from a job title. The introduction uses them now.

## Looks for jobs

Decided on 25 December 2026; built with the task card (Tasks 10, 12 and 15 of the
[CLI plan](superpowers/plans/2026-12-24-cli-agents.md)).

- **The job decides the shape, antenna tip and movement.** The same job always gets the same
  ones: from `CAST` if it is one of the 32, otherwise from its title.
- **The color varies.** It comes from the task's ID, so it stays the same after a reload and on
  every device. Bots in one task get different colors, and none gets the color of the owner's Kami.
- **The name is the job**, such as "Researcher". The personal names in `CAST` are not shown.
- `makeBot` does not do this yet: it takes body and color both from the `id`.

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
(`Introduction.tsx`) and mobile (`mobile/src/Introduction.tsx`). Kami keeps its
colour and takes the shape of each job. It opens once per device, when the main
chat has nothing but its greeting (`kami.introduced`, `introduced.txt`), and again
from Design your Kami. The first request becomes a draft; nothing is sent.

## Checks

`frontend/tests/bots.test.ts` covers looks, states and morphing.
`node desktop/scripts/bots-smoke.cjs` and `introduction-smoke.cjs` check the built
Web client in Chrome.
