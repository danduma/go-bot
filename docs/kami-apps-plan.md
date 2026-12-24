# Kami Apps plan

Status: proposal, 24 December 2026. Nothing here is built yet. Facts about the
current code come from reading it; choices still to confirm are listed under
[Open decisions](#open-decisions).

Goal: ask Kami for an app and get one that feels like part of Kami. It opens at
once, works without a connection, keeps its data for good on the machine that
runs the Kami server, and changes when the person says what they want changed.
Dashboards, trackers, visualisations, small games and tools all use the same
machinery.

Spaces already does part of this. Kami Apps is Spaces renamed and finished, not
a second system beside it.

## Where Spaces stands

| Need | Today | Gap |
| --- | --- | --- |
| Hosted with the server | The Host stores and serves each app from its own disk | None |
| Permanent data | One JSON object per app in SQLite, 2 MiB at most, replaced whole on every save | Too small for years of records; two devices conflict on unrelated edits; no search |
| Fast and offline on the phone | Only `index.html` and the data are stored on the phone. Scripts, styles, fonts and images are requested from the server on every open | With no connection a normal app opens blank |
| Updates only when needed | The list is polled every 10 s, an open app can poll its state every 5 s, and opening an app downloads its page and data again | No build number, so nothing can tell what changed |
| Feels native | A bare WebView with a white background under a title bar | No dark mode, theme, safe areas, back handling or shared controls. The app's origin is empty, so `localStorage` and module workers fail |
| Changed by asking | Works from chat: the Agent edits the source and publishes | No way to ask from inside the app, and no undo. A page left open loses files it has not loaded yet, because publishing deletes the old build at once |
| Live information | The page cannot reach the internet or run while closed. The background Agent can update data | A dashboard is only as fresh as the last Agent run |

## Decisions

### 1. Rename everything, keep old things working

People see **Apps** and **App market**. The Agent gets `app` and `show_app`
tools and an `app-builder` skill. Code, routes and folders follow: `/v1/apps`,
`internal/apps`, `workspaces/apps`, `window.kami`, `@kami/apps`.

About 180 files mention Spaces, so the rename is its own step with no behaviour
change. It must preserve:

- **Existing data.** On first start the Host moves the Spaces folders once. An
  interrupted move finishes on the next start. A link stays at
  `workspaces/spaces`, because old conversations contain those paths.
- **Phones already installed.** `/v1/spaces` keeps answering for mobile 0.0.13
  and earlier.
- **Published apps.** `window.kamiSpace` and `@kami/spaces` remain as aliases.
- **Old chats.** Saved `showspace` results still show their card.
- **The builder skill.** It is copied into each account once and never updated,
  so existing accounts would keep the old instructions. Replace unedited copies;
  leave edited ones alone and report them.

The public `kami-spaces` repository can be renamed separately. The catalog
address stays configurable.

### 2. Numbered builds, stored on the phone

Publishing creates a **build**: a fixed set of files named by a hash of their
content. The Host lists each build's files with size and hash, and serves them
from an address containing the build, which can be cached forever.

- **Phone.** Downloads a complete build, checks every hash, then switches to it.
  Files unchanged since the last build are not downloaded again. A failed
  download leaves the working build in place. Opening an app makes no request.
- **Web and desktop.** The same permanent addresses let the browser cache do the
  work. Offline use is promised on the phone only.
- **When to download.** Pinned and opened apps update in the background. Builds
  over 25 MB wait until the app is opened, and show progress.
- **How clients learn of changes.** The existing Host event stream gains
  `apps.changed`, carrying the app, build and data position. Polling goes away.
- **While an app is open.** A new build never interrupts. If the person asked
  for the change from inside this app, it switches when ready. Otherwise a small
  "Update ready" button appears, and the next open uses the new build.

**A native app view.** `react-native-webview` 14.0.1 has no way to serve
local files under a proper address. A small Expo module in `mobile/modules` will:
a custom scheme handler on iOS and request interception on Android. Each app gets
its own stable origin, which also makes `localStorage`, IndexedDB and module
workers available on the phone. This is the riskiest piece, so it is tried first.

### 3. Records in a database, with a copy on the phone

Each app gets its own SQLite file on the Host, holding named collections of
JSON records:

```js
const meals = kami.db.collection('meals')
await meals.put({ name: 'Ramen', at: Date.now(), kcal: 640 })
const recent = await meals.list({ where: { at: { gte: monday } }, orderBy: '-at', limit: 50 })
meals.watch({ limit: 20 }, render) // runs again on any change, from any device
```

- **The Host owns the truth.** The phone keeps a copy for instant reads and a
  queue of unsent changes, which survives closing the app.
- **Conflicts.** Changes merge by field; the last one to reach the Host wins and
  a deletion beats an edit. Each change has an ID, so a retry is not applied twice.
- **Honest status.** Kami shows "Saved on this phone, waiting to sync" when that
  is the case. A change the Host refuses is shown, never dropped silently.
- **The Agent** can run read-only SQL over the records and write in batches, so
  "how much did I spend on food in March?" works from chat.
- **Existing apps** keep `data.read()` and `data.write()` unchanged.
- **Starting limits:** 256 KB per record and 100 MB per app. Uploaded photos and
  files stay in the existing file store.
- **Export:** one ZIP with the source, records and uploads.

Records rather than raw SQL for pages, because records can be copied, merged and
watched offline. Raw SQL from the page would need the server for every read.

### 4. A native shell and shared controls

An app may include `kami.json`: name, icon, accent colour, title bar style,
orientation, and the outside addresses it needs. Everything has a default.

**Around the app**, Kami draws the title bar, back button, "…" menu, launch
screen and any error screen. On the phone the app fills the screen and the tab
bar is hidden. The last three apps stay in memory, so returning is immediate.

**Injected into the page** before its own code runs:

- the current theme as CSS variables, updated live when it changes;
- safe areas, text size, language and reduced-motion settings;
- small fixes that make a page stop feeling like a page: no tap flash, no
  accidental zoom, no page bounce;
- `kami.ui`: title and title-bar buttons, back handling, messages, confirmations,
  sheets and opening links;
- error reporting, described below.

**Shared controls.** `@kami/apps/ui` provides lists, rows, fields, buttons, tabs,
sheets, empty states and charts that match Kami in light and dark. The builder
skill uses them by default. Games and anything with its own look can ignore them.

**Finding apps.** An Apps screen with an icon grid, pinned first, plus search,
"Ask Kami for an app" and the market. On the phone it needs a place in the tab
bar, which already has five tabs; see the open decisions.

### 5. Change it by telling Kami

"…" → **Change this app** opens a message box over the running app. Kami receives
the request, the app, its current screen and recent errors. The app stays usable
while Kami works, with one line of progress, then switches to the new build.

- **One conversation per app**, created on the first request and opened from the
  "…" menu. It keeps the history of what was asked. The main chat can still
  change any app.
- **Undo.** The Host keeps the last 10 builds, each with its source and a copy of
  the records. Undo restores the build *and* its source, so the next request does
  not build on the change just rejected. Records stay as they are; restoring old
  records is a separate, confirmed action.
- **Checks before publishing.** The Host opens the build in the Chromium already
  in its image, at phone size in light and dark. A page that throws on load, is
  blank or asks for missing files is refused, with the reason returned to the
  Agent. The working build stays.
- **When an app breaks**, Kami shows what failed with **Fix it** and **Undo last
  change**. Errors are kept on the Host, where the Agent can read them.

### 6. Live information

This is what makes dashboards real. All of it runs on the Host.

- **`kami.fetch(url)`**: the Host makes the request, only to addresses listed in
  `kami.json` and approved once by the person. Private network addresses are
  refused. Keys are stored on the Host and never reach the page.
- **Jobs**: a script in the app that runs on a schedule and updates records, with
  no model involved, so refreshing every 15 minutes costs no tokens. Last run and
  last error are visible in the "…" menu.
- **`kami.ask(prompt, schema)`**: a model call returning data in a given shape,
  with a daily limit per app and its use shown to the person.

Apps from the market get no jobs at first. A job is a script running next to the
person's files, so other people's code needs stronger isolation before then.

## Limits to know about

- **There are no passwords yet.** The [API guide](api.md) says account names
  identify people without authentication and asks for a trusted network. Anyone
  who can reach the server and knows an account name can read that account's
  apps. That is acceptable at home or on Tailscale. It must be fixed before a
  cloud-hosted Kami holds people's finances or health records.
- **Apple's rules for mini apps.** Guideline 4.7 allows HTML5 mini apps, but 4.7.2
  forbids giving them native features without Apple's permission, and 4.7.4 asks
  for an index with links to everything offered. The market falls under this. Whether apps a
  person makes for themselves do is unclear. So `kami.ui` covers only Kami's own
  interface; vibration, sharing and similar features wait for an answer from
  Apple.

## Order of work

| Step | Deliver | Done when |
| --- | --- | --- |
| 0. Trial | The native app view on iOS and Android, tried with a React app, a WebAssembly app and a 3D game | All three open in airplane mode on both systems, or the approach changes |
| 1. Rename | Apps everywhere, one-time move, old names kept working | An account with existing Spaces opens with every app, record and old chat card intact; mobile 0.0.13 still works |
| 2. Builds | Numbered builds, phone storage, change events | Second open makes no request; airplane mode works; a build cut off halfway leaves the old one running |
| 3. Records | Per-app database, phone copy, sync, Agent queries | Two devices edit offline and both sets of changes survive; a killed app loses nothing |
| 4. Native feel | Shell, theme, controls, Apps screen, icons | The same app looks right in light and dark on phone, web and desktop |
| 5. Change and undo | In-app requests, per-app conversation, checks, undo, error screen | A deliberately broken change never replaces a working app; undo followed by another change keeps the undone part out |
| 6. Live information | Fetch, jobs, model calls | A weather or price dashboard stays current for a week with no Agent runs |

Each step is useful by itself. Steps 1 and 2 come first because every later step
touches the same files. Step 5 depends on 2; step 6 depends on 3.

**Speed target**, to be measured on a real phone: a stored app shows its first
screen within 300 ms of the tap, and an app still in memory within 100 ms.

## Not included

Sharing an app with another person, several people using one app, payments, and
arbitrary server programs. The design leaves room for sharing: builds, records
and source are already separate.

## Open decisions

1. **Where do change requests go?** Proposed: one conversation per app.
   Alternative: the main chat, which is simpler but mixes "make the button
   bigger" into everything else.
2. **Where do Apps sit on the phone?** Proposed: Apps takes a tab and Ideas and
   Goals share one. Alternative: keep Apps in the side menu.
3. **When do live dashboards arrive?** Proposed: last, once the base is solid.
   They can move ahead of steps 4 and 5 if they matter most.

## Sources

- Current design: [implementation](spaces-implementation.zh-CN.md),
  [runtime limits](space-runtime-compatibility.zh-CN.md),
  [market](public-spaces.zh-CN.md), [chat cards](space-chat-cards.zh-CN.md)
- Apple: [App Review Guidelines, section 4.7](https://developer.apple.com/app-store/review/guidelines/#mini-apps-mini-games-streaming-games-chatbots-plug-ins-and-game-emulators)
