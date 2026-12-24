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

## Code

- `frontend/src/bots/bits.ts` draws everything as numbers and path strings, so
  Web, Desktop (`Bit.tsx`) and mobile (`mobile/src/Bit.tsx`) share it.
- `frontend/src/bots/looks.ts` has the defaults, names and state rules.

## Morphing

Each outline is 72 radii, so any shape can turn into any other. `Actor` blends
the outline, eye and colours whenever a look changes, starting from what is on
screen. While it works, Kami also takes the shapes of its
specialists and returns to its own afterwards; a switch in its settings turns
this off. Reduced-motion settings show resting poses without morphing.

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
