# Kami Apps plan

Status: agreed, 24 December 2026; its tasks are APP 0 to 7 in the
[build plan](superpowers/plans/2026-12-25-kami-build-plan.md). APP 0 to 6 are built;
paragraphs that start with "Built" say what differs from the design. "Where the apps stand today" describes the
time before them. For APP 7 the public apps are rebuilt with the new SDK, but not published. How apps relate to topics, conversations and
agents is in [Conversations, topics, apps and agents](conversations-and-agents.md).

Decided by the owner: one conversation per app; Apps have their own tab and can be
pinned to the main chat; there are no users or data to carry over; the first
release includes everything below, live dashboards too.

Goal: ask Kami for an app and get one that feels like part of Kami. It opens at
once, works without a connection, keeps its data for good on the machine that
runs the Kami server, and changes when the person says what they want changed.
Dashboards, trackers, visualisations, small games and tools all use the same
machinery.

Spaces already does part of this. Kami Apps is Spaces renamed and finished, not
a second system beside it.

## Where the apps stand today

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

### 1. Rename everything, keep nothing old

People see **Apps** and **App market**. The Agent gets `app` and `show_app`
tools and an `app-builder` skill. Code, routes and folders follow: `/v1/apps`,
`internal/apps`, `workspaces/apps`, `window.kami`, `@kami/apps`.

There are no users and no data to carry over. So there are no aliases, no data move and no support
for older clients. About 180 files mention Spaces, so the rename is its own step
with no behaviour change. The apps in the public `kami-spaces` catalog are rebuilt
with the new SDK, and that repository is renamed.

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
- **Kami** can run read-only SQL over the records and write in batches, so
  "how much did I spend on food in March?" works from chat.
- **One way to store data.** The single JSON object and `data.read()` /
  `data.write()` are removed.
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

Built, 26 December 2026: `kami.json` without `orientation`, the injected theme and settings, `kami.ui`, error
reporting, `@kami/apps/ui`, and the last three apps in memory on the phone. How to use them is in the
[platform reference](../internal/host/skills/app-builder/references/platform.md). Orientation needs a native part that is not there yet.

**Shared controls.** `@kami/apps/ui` provides lists, rows, fields, buttons, tabs,
sheets, empty states and charts that match Kami in light and dark. The builder
skill uses them by default. Games and anything with its own look can ignore them.

**Finding apps.** An Apps tab with an icon grid, pinned first, plus search, a topic
filter, "Ask Kami for an app" and the market. On the phone it replaces the Bots tab.
An app has an optional `topic`, and its conversation starts with that topic's notes and
rules. App conversations sit in a folded Apps group in the chat list. Typing `@` and an
app's name in any chat gives Kami that app and its records for the next turns.

**Pinned to the main chat.** Pinned apps appear in one row at the top of the main
chat, or of their topic. An app can set a short live line under its icon with
`kami.tile.set('€420 left')`. Kami draws it, so the row costs no web views.

Built, 26 December 2026: the grid with search and topic filter, asking for an app in the Development topic (on the phone still in the chosen topic's chat), `topic`
and `kami.tile`, the pinned row, the folded Apps group and `@`. An app with a topic is pinned above that topic's chats,
one without above the main chat. The Apps group opens apps and their chats, and marks a chat that waits for an answer. Every app
has one chat, in its topic and with its `AGENTS.md`. A change asked for in any chat goes to the lasting coding session of that app,
and the chat that asked gets one line with a link. The
`icon` of `kami.json` is not drawn yet: apps show the icon of their type in their own accent colour.

### 5. Change it by telling Kami

"…" → **Change this app** opens the app's conversation over the running app.
Kami receives the request, the current screen and recent errors. The app stays
usable while the work runs, then switches to the new build.

- **One conversation per app**, for using it as well as changing it. Any other
  place can still change or question any app.
- **Changes always show in the app's chat.** Its chat is made together with the app. The request, the
  worker, the result and its Undo appear there, also when the owner asked somewhere else. The
  chat that asked gets one line from Kami with a link to the app's chat. A new app also comes back as a card to
  the chat that asked for it.
- **Who does the work.** Kami changes records itself. Code changes go to a CLI
  worker in the app's folder, and each app keeps one CLI session, so the worker
  remembers the code. A second request joins the running one. Until CLI workers
  exist, Kami builds apps itself, as it builds Spaces today.
- **The app's own rules**, such as "always dark", are kept in `AGENTS.md` in its
  source folder, which every CLI reads. Kami adds that file to the app's conversation.
- **Undo.** The Host keeps the last 10 builds, each with its source and a copy of
  the records. Undo restores the build *and* its source, so the next request does
  not build on the change just rejected. The app's CLI session is told which build was
  undone and to read the files again. Records stay as they are; restoring old
  records is a separate, confirmed action.

  Built on the Host, 26 December 2026, for the API and the `app` tool. Web and phone have Undo in the app's menu, in its chat and
  in the notice of an app that broke; Versions in the menu lists the kept builds and asks to restore their records. The files change in place,
  and `node_modules` and `.git` stay. Edits that were not published are kept with the undone build. An agent at work is
  told at once. One that rests is told with its next work, which costs nothing until then. A later undo passes over
  builds that were undone. Restored records reach every device as ordinary changes. That, and deleting an app that holds records or
  uploads, waits for the owner's tap whoever asks. When Kami asks to delete an app, it always waits.
- **Checks before publishing.** The Host opens the build in the Chromium already
  in its image, at phone size in light and dark. A page that throws on load, is
  blank or asks for missing files is refused, with the reason returned to the
  worker. The working build stays.

  Built, 26 December 2026, for publishing and for updates from the market. The build is opened as the web client opens
  it, on a copy of its records, by a confined Chromium. Pictures are in `.kami-check/` in the project. A build is not
  published when Chromium cannot start. A first installation from the market is not checked, as it replaces nothing.
- **When an app breaks**, Kami shows what failed with **Fix it** and **Undo last
  change**. Errors are kept on the Host, where Kami and the worker can read them.

### 6. Live information

This is what makes dashboards real. All of it runs on the Host.

- **`kami.fetch(url)`**: the Host makes the request, so any web address works,
  including devices on the home network. Keys are stored on the Host and never
  reach the page.
- **Jobs**: a script in the app that runs on a schedule and updates records, with
  no model involved, so refreshing every 15 minutes costs no tokens. Last run and
  last error are in the "…" menu, and a failing job is reported in the app's
  conversation once.
- **Kami's tools inside jobs.** Jobs use the same `kami tools call` command that
  the CLI plan gives its workers. A dashboard can therefore show the calendar, mail
  or any other connected account without a second integration.
- **Changes in accounts.** A job may change a connected account only as far as that
  connection allows. What cannot be undone waits for approval in the app's conversation and
  under the bell: see [Approvals](conversations-and-agents.md#approvals-and-the-bell).
- **`kami.ask(prompt, schema)`**: a model call returning data in a given shape. Its
  use is shown per app.

Apps from the market are other people's code. They start with access only to
public addresses listed in their `kami.json`, shown before installing. In
**… → Permissions** on Web or Mobile, the owner can grant AI (`allowAsk`),
background jobs (`allowJobs`), extra exact network origins including LAN
(`networkOrigins`), and selected connected accounts (`connections`). Account
tools are available only inside jobs and start read-only; `allowConnectionWrites`
still asks for approval in the app's conversation for each write. Grants never
give access to other apps, private chats, Host files, memory, channels or plugins.
Loopback, the Host, container networks and cloud metadata stay blocked, with DNS
and redirects checked on every hop. See [app isolation and grants](apps.md#data-access-privacy-and-app-market-isolation).

## Limits to know about

- **Apple's rules for mini apps.** Guideline 4.7 allows HTML5 mini apps, but 4.7.2
  forbids giving them native features without Apple's permission, and 4.7.4 asks
  for an index with links to everything offered. The market falls under this. Whether apps a
  person makes for themselves do is unclear. So `kami.ui` covers only Kami's own
  interface; vibration, sharing and similar features wait for an answer from
  Apple.

## Order of work

Everything ships in the first release. The order only keeps `main` working.

| Step | Deliver | Done when |
| --- | --- | --- |
| 0. Trial (done on simulated phones, see below) | The native app view on iOS and Android, tried with a React app, a WebAssembly app and a 3D game | All three open in airplane mode on both systems, or the approach changes |
| 1. Rename (done, except the public catalog) | Apps everywhere, no old names left | A search for the old names finds only history; `make ci` passes |
| 2. Builds | Numbered builds, phone storage, change events | Second open makes no request; airplane mode works; a build cut off halfway leaves the old one running |
| 3. Records | Per-app database, phone copy, sync, queries from chat | Two devices edit offline and both sets of changes survive; a killed app loses nothing |
| 4. Live information | Fetch, jobs, Kami's tools, model calls | A dashboard with weather and today's calendar stays current for a day with no Agent runs |
| 5. Native feel | Shell, theme, controls, Apps tab, pinned row, `topic` on apps, Apps group, `@` for apps | The same app looks right in light and dark on phone, web and desktop |
| 6. Change and undo | App conversation, CLI worker, checks, undo, error screen | A deliberately broken change never replaces a working app; undo followed by another change keeps the undone part out |

Files, tests and order are in the build plan.

**Speed target**, to be measured on a real phone: a stored app shows its first
screen within 300 ms of the tap, and an app still in memory within 100 ms.

## What the trial found

25 December 2026. The view is `mobile/modules/app-view`. It was tried in release builds with
three small apps (React with a lazy chunk, a module worker and a video; a Go program as
WebAssembly; a three.js scene) and one hostile app, on an iPhone 17 simulator with iOS 26.2 and
an Android 15 emulator with WebView 124. **The approach holds. No real phone has run it yet.**

| Check | iPhone simulator | Android emulator |
| --- | --- | --- |
| Address of an app | `kami-app://<id>` | `https://app-<id>.invalid` |
| Opens with no network | Yes: no development server, and nothing reached a listener on the Mac | Yes: airplane mode, all network interfaces off |
| React, WebAssembly, 3D scene | All three run | All three run |
| Lazy chunk, module worker | Yes | Yes |
| `localStorage`, IndexedDB, private files | Survive a restart, separate per app | The same, but see APP 3 below |
| Secure-context features (`crypto.subtle` and so on) | Yes | Yes |
| Video seeking | Yes, right picture after each jump | Yes |
| Back | Kami's button works. **Edge swipe not proven:** test swipes do not trigger any iOS edge swipe, not even Apple's own | Back key and edge gesture work, and at the first screen Kami gets the press |
| Dark mode | Follows, also while the app is open, without a restart | The same |
| Page crashes | Kami is told and stays open (checked in the Mac's WebKit) | The same, and Reload brings the app back |
| App that is open but hidden | Pictures and sound stop, and timers slow down (Mac's WebKit). An iPhone should stop scripts as well | Sound is off, and scripts stand still if no other app is running |
| Not available | Service workers, the Cache API, cookies, shared memory for WebAssembly threads | Service workers, shared memory for WebAssembly threads |

**Why a custom scheme on iOS, not a server on the phone.** Both gave workers, storage, video and a
secure context. The server lost on storage: the port is part of the origin, so a random port
loses everything at each start, and on a fixed port all apps share one store.
`<app>.localhost` did not load. A server can also be reached by other apps on the phone, and
only a secret path protects it. The scheme handler is a public WebKit interface. Apple does not
let it serve `https`, which costs what the last row of the table lists. The fallback is not needed.

**What a hostile app could not do:** read another app's files or storage, `file://`, `content://`,
or anything outside its folder (`..`, encoded paths, links in the build); open a window; leave its own address by link,
script, form or refresh; use the message channel from a frame; use the camera, location or
dialogs; or reach an address that is not on its list, also after a redirect, by the usual ways. A review found
one way out of the folder on iPhone, a slash followed by an accent. It is closed and tested on both systems.

**What it still can do.** A web view cannot promise that nothing gets out:

- **WebRTC** can reach any server. The page policy and the network rules do not cover it. The view removes it from the
  page, but a page written to do so gets it back through a frame. This was measured on both systems.
- **iPhone: Lockdown Mode closes that hole.** WebKit can turn it on for one web view (`lockdown`), and in the
  Mac's WebKit WebRTC was then gone, frame tricks included. Also gone are WebAssembly, WebGL, IndexedDB,
  the private file system, Web Audio, `FileReader`, gamepads, speech, Web Locks and notifications, and a simple loop ran
  four times slower. The second review also found that an app's own web fonts do not load, so icons made with a font
  disappear, and that work on number arrays is about eight times slower.
- **Android has no such setting.** There `<link rel="preconnect">` also opens an empty connection and
  `<link rel="dns-prefetch">` asks for a host name, and a host name can carry data. In the
  Mac's WebKit neither asked for a name: the network rules stop the first, and WebKit does not act on the second.
- Android gives motion sensor events without asking.
- **Android: close Kami.** Two ways are left, because Android puts these into Kami's memory before any code of ours runs:
  one message of about 200 MB sent through a frame, and some 300,000 file requests at once (1.2 GB when it ended).
  On iPhone a message's size is checked inside the page's own process, and the requests took 40 MB.

**What the owner sees then.** Kami disappears without a message and does not start again by itself. At the next start it works
as before; the trial app kept what it had stored more than five seconds earlier. The app that was in front is not
opened again by itself: the view reports `closedKami` until `reload` is called, so Kami can say what happened and offer "Open
anyway" and "Remove". Removing it with its data works right away. The same rule holds on iPhone.

This is a help, not proof. Only an app that is on the screen and not paused, while Kami is in front, is
remembered. If two such apps are open, both are asked about. A fault in Kami itself or an empty battery looks the same and costs one
extra tap, so the text must not blame the app: "Kami closed while this app was open." An app that means harm can avoid the
question: it sends its requests when Kami goes to the background, where Kami being ended is normal.

So the list of addresses in `kami.json` stops honest mistakes, not an author who means harm. What such an app can
send is what it holds itself: its own records, what is typed into it, and any photo or file it is given. With WebRTC it can also
try to reach devices on the home network. Searching a build for `RTCPeerConnection` or
`preconnect` finds honest mistakes only, because a page can put the names together while it runs.

**Limits on messages.** Above 20,000 messages or 32 MB at once, or for long 1,000 messages or 8 MB a second, a message is
refused: `kamiNative.postMessage` returns `false`, and the page can send it again a little later. Only a page that goes on
regardless, for 50,000 refused messages, is closed with `flood`. One message may have 3 MB. Three honest apps that an earlier limit
closed are now tests on both systems: a drawing saved whole after each of 400 strokes, a 250 KB record saved 60 times a
second, and 12,000 small records at the first start. @FLOOD@

**For the next steps:**

- **APP 2.** Give a build's folder its final name before opening it: after a rename a running app no longer finds its files.
  The view takes the app's ID and a folder; another folder restarts the app. Links inside a build
  are refused, so copy unchanged files into the new build or hard-link them. It needs Android's
  WebView from about 2024 and otherwise reports `unsupported`. If iOS cannot set up the network rules, as on a full
  phone, the app does not open and `unprotected` is reported. Offer a choice after `closedKami`. Set `paused` for an app that is open but hidden. What a page
  stored is deleted with `deleteAppData`, which can refuse until Kami's next start, so remember the ID
  and try again. On iOS 16 it cannot be deleted.
- **APP 3, messages.** Every event carries the app's ID and a start number, new for each page that loads. A reply needs both
  and is dropped if that page is gone. The app speaks first: what is sent before it listens is lost.
  A reply to a paused app is refused (`postMessage` gives `false`), so Kami keeps it until the app resumes.
- **APP 3, saving.** `kami.records` must look at what `postMessage` returns and send a refused message again after about a
  tenth of a second. It combines quick saves of one record and sends only the newest, for example at most a few a second,
  and it sends a large import in batches of many records per message.
- **APP 3, storage.** Page storage is a convenience, not a safe place: on Android what an app stores in its first seconds can be
  lost if Kami is killed. Records must not depend on it.
- **APP 3, photos.** There is no way yet for an app to show an uploaded photo or video. Today the page gets the Host's address
  and an access token and loads them itself. The new view must not do that: the token would be in a stranger's
  hands, and a home server on `http` cannot be on the list of addresses at all. What is needed: Kami picks and uploads the
  file and gives the page only its ID; Kami downloads it with its own sign-in into a folder for that app, next to the
  builds; and the view gets that folder as a second one and serves it under the app's own address, for example `/kami-files/<id>`.
  Then ranges, and so video, work as for the build's own files, also offline, and the page sees neither Host nor token.
- **APP 5.** `alert`, `confirm` and `prompt` do nothing and answer "no", so `kami.ui` must offer them. Outside links are
  reported, not opened; ask first, because a script can press a link itself, and open only `https`. File pickers on Android
  and full-screen video are not built. Pages may not contain frames, as on the web today.
- **APP 7, proposal.** On iPhone, open market apps with `lockdown` unless their `kami.json` says that they need
  WebAssembly, 3D, sound effects or IndexedDB, and show that need before installing. The install screen says for every
  market app: "This app was made by someone else. It can send what you type into it, its own records, and any photo or file
  you give it to its author. It can also try to reach devices on your home network. Kami can't prevent that. It can't
  see your other apps, chats or accounts."
- **APP 7, Android, the real remedy for closing Kami.** Not built. Open each market app in an Android activity
  that runs in a process of its own (`android:process`). The large message and the many requests then fill that
  process's memory, and when Android ends it only the app closes; Kami stays and can say which app it was. It needs a small native
  screen without React Native, a way to pass records between the two processes, and one web view data folder for each process
  (`WebView.setDataDirectorySuffix`).

**Still needs a real phone.** iPhone, first of all: open an app, swipe Kami away in the app switcher, and start it again. The app
must open without a question. The switcher should make Kami inactive before the swipe, which removes the mark, and
`applicationWillTerminate` removes it too, but no iPhone has shown this yet. Then: the edge swipe, 3D speed and memory, silent and
background behaviour of video, that `paused` stops scripts, `lockdown`, and the 300 ms target. Android: 3D speed, a phone whose
WebView is old, and the 300 ms target. Both: pages can see `webkitSpeechRecognition`, and Kami itself may use the
microphone, so check that an app cannot listen with it.

The simulator stopped opening any app, Apple's own included, before the last changes to the iPhone view, and
a second attempt two hours later was no better. Everything since then ran only in the Mac's WebKit: a store per app and deleting it, crash
and reload, start numbers, limits, `paused`, `lockdown` and `closedKami`. The Expo half of the iPhone view was since only checked by the
compiler against copied Expo signatures.

**To repeat it**, with the hostile app and two small ones in `mobile/tests/appView/pages`:

- Apple: `node --test mobile/tests/iosAppView.test.cjs`, about a minute in the Mac's WebKit. Also part of `npm test`.
- Android: `node mobile/tests/appView/android.cjs`, about ten minutes. It builds a trial app and starts an emulator of its own.

## Not included

Sharing an app with another person, several people using one app, payments, and
arbitrary server programs. The design leaves room for sharing: builds, records
and source are already separate.

## Sources

- Current design: [implementation](spaces-implementation.zh-CN.md),
  [runtime limits](space-runtime-compatibility.zh-CN.md),
  [market](public-spaces.zh-CN.md), [chat cards](space-chat-cards.zh-CN.md)
- Apple: [App Review Guidelines, section 4.7](https://developer.apple.com/app-store/review/guidelines/#mini-apps-mini-games-streaming-games-chatbots-plug-ins-and-game-emulators)
