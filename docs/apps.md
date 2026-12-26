# Kami Apps Architecture and History

Kami Apps are interactive mini-applications that run inside Kami on Web, Desktop,
and Mobile. Each app is a **static frontend bundle** with **no custom backend
server of its own**, backed by **its own dedicated SQLite database** and managed
backend capabilities provided by the user's Kami Host.

Kami Apps evolved directly from the original GoBot **Spaces** feature, keeping
its static-bundle and marketplace foundation while replacing its storage,
offline runtime, security model, live-data capabilities, and editing workflow.

---

## Where it came from vs. what we added

### 1. Original GoBot Spaces (pre-rename `134ea18`)

The upstream GoBot codebase introduced **Spaces** (`internal/spaces` and
`internal/spacemarket`, commits `e906067`, `77018cc`, and `dff2d3b`) with the
initial foundation:

- **Static bundles served by the Host:** Spaces had no per-app server; the Host
  stored each Space's built web directory (`index.html` and assets) and served
  it inside a sandboxed `<iframe>` or mobile WebView.
- **Isolated per-Space storage and media:** Each Space had its own isolated
  state and file/media upload store, separate from other Spaces.
- **Public marketplace:** Users could install and update third-party packages
  from a catalog (`internal/spacemarket`).

Original Spaces had major limitations (documented in
[kami-apps-plan.md](kami-apps-plan.md)):

- **Single JSON document storage:** All data for a Space lived in one JSON blob
  (2 MiB max) via `data.read()` / `data.write()`, overwritten whole on every
  save — no per-app SQLite files, no collections, no conflict merging, and no
  SQL queries.
- **No true offline runtime on mobile:** Phones only cached `index.html` and
  the JSON blob; scripts, styles, fonts, and images required a network
  connection, pages lacked a stable origin (`localStorage` / IndexedDB / module
  workers failed), and clients polled the Host every 5–10 seconds.
- **No live backend capabilities:** Pages could not make Host-proxied HTTP
  requests, run scheduled background jobs, call Kami's connected tools, or make
  structured LLM calls.
- **No build safety or native integration:** Publishing immediately overwrote
  the live files without automated checks or Undo, and apps rendered as bare
  white WebViews with no theme integration, native controls, or dedicated app
  chats.

### 2. What we designed and added for Kami Apps

Starting with the design plan in `773fe98` ([kami-apps-plan.md](kami-apps-plan.md))
and the rename in `3204316` (`feat(apps)!: rename Spaces to Apps`), Kami Apps
implemented steps **APP 0–6** on top of that foundation:

- **Per-app SQLite databases and offline sync (`53d793c`):** Replaced the
  single JSON blob with a dedicated `records.sqlite` per app (up to 100 MiB),
  named collections, field-level merge, an offline write outbox, SSE
  `apps.changed` push updates (removing polling), and read-only SQL queries from
  chat.
- **Immutable numbered builds and native offline mobile WebView (`f13a21e`,
  `72c43f8`, `d2b8715`):** Added content-addressed immutable builds and a native
  Expo module (`mobile/modules/app-view`) that serves verified local files under
  a per-app origin (`kami-app://<id>` on iOS, `https://app-<id>.invalid` on
  Android) with no local HTTP server and hostile-app hardening.
- **Managed backend capabilities and market-app isolation (`7c9ca07`, `eedaf41`,
  `c89df87`):**
  - `app.fetch`: Host-proxied HTTP requests (including LAN devices for a user's
    own apps), stored API keys that never reach the browser, and chat approvals
    for state-changing requests with keys.
  - Scheduled Node.js jobs declared in `kami.json`, with access to
    `kami.records`, `kami.fetch`, `kami.ask`, `kami.tile`, and `kami.tools`
    (connected accounts such as calendars or mail).
  - `app.ask`: One-off structured-output LLM calls through the Host.
  - Persistent market provenance (`market_apps`) and per-app owner grants
    (`app_grants`). Installed third-party apps start with declared public
    `"network"` addresses only; the owner can enable AI, jobs, extra/LAN
    origins, and selected connected accounts from the app’s Permissions menu.
- **Native shell, controls, and discovery (`db6fb4d`, `6c20fcc`):** Added live
  light/dark CSS theme injection, safe-area insets, `app.ui` shell APIs,
  `@kami/apps/ui` shared React components, the Apps tab, topic-scoped pins,
  `app.tile` live subtitles, and `@app` chat mentions.
- **Pre-publish checks, per-app chats, and Undo (`c00a959`, `445ced4`,
  `3bc7675`, `9b0defc`):** Added headless Chromium verification in light and
  dark modes before any build goes live, a dedicated conversation per app, and
  10-build history with source Undo and confirmed record restore.

### Comparison: Original GoBot Spaces vs. Kami Apps

| Area | Original GoBot Spaces | Kami Apps (current) |
| --- | --- | --- |
| **App server** | None (static bundle on Host) | None (static bundle on Host) |
| **Database** | Single 2 MiB JSON blob replaced whole | Dedicated `records.sqlite` per app (100 MiB, collections, field merge, SQL queries) |
| **Offline mobile** | `index.html` + JSON only; assets broke offline | Full verified build stored locally; native `app-view` module with per-app origin |
| **Sync & updates** | 5–10 s polling | Host SSE stream (`apps.changed`) + local client outbox |
| **Live data / backend** | None | `app.fetch` proxy + keys/approvals, scheduled jobs + `kami.tools`, `app.ask` |
| **Market security** | Sandboxed origin only | Host-enforced isolation; public `"network"` addresses by default, with owner grants for AI, jobs, extra/LAN origins and selected accounts |
| **Publishing & safety** | Direct overwrite, no checks or Undo | Numbered immutable builds, headless Chromium light/dark check, 10-build Undo & record restore |
| **UI & integration** | Bare WebView | Native shell (`app.ui`), live themes, `@kami/apps/ui`, Apps tab, topic pins, `kami.tile`, per-app chats |

---

## How Kami Apps work today

### 1. Execution and serving (no per-app server)

- **Source & publishing:** Each app's source project lives on the Host under
  `/root/harness/workspaces/apps/<app-id>`, with shared dependencies (React,
  Three.js, Vite, TypeScript, `@kami/apps`) available from
  `/usr/share/kami/apps/node_modules`. Publishing copies the built output
  directory (must contain `index.html`, up to 512 MiB and 4,096 files), verifies
  it in headless Chromium at phone size in light and dark modes, and records an
  immutable content-addressed build. The Host retains the last 10 builds along
  with source and record snapshots for Undo.
- **Web and Desktop:** Served by the Host through the Controller under
  `/v1/apps/...` and rendered inside a sandboxed `<iframe>`.
- **Mobile (iOS and Android):** Downloads each build's files to local disk,
  verifies file hashes, and renders them through `mobile/modules/app-view` using
  a per-app origin (`kami-app://<id>` on iOS, `https://app-<id>.invalid` on
  Android). No local HTTP server runs on the phone; installed apps open
  immediately offline.
- **Injected runtime:** Before app code runs, Kami injects `window.kami` /
  `@kami/apps`, live theme CSS variables, safe-area insets, `app.ui`,
  `app.tile`, and automatic error reporting.

### 2. Databases and storage (one SQLite file per app)

The Host maintains two SQLite layers:

1. **Account-wide catalogue (`$DSH_HOME/apps/apps.sqlite`):** Stores app
   metadata (ID, title, type, pinned state, topic, tile text), market
   provenance (`market_apps`), capability grants (`app_grants`), and
   fetch-key/permission metadata.
2. **Per-app database (`$DSH_HOME/apps/apps/<app-id>/records.sqlite`):**
   - Stores named collections of JSON records (`records` table) plus an
     append-only `changes` log with monotonic positions for sync.
   - Limits: **256 KiB per record** and **100 MiB per app** (enforced via SQLite
     `max_page_count`).
   - **Offline sync:** The Host is the source of truth. Mobile stores a local
     snapshot and write outbox on disk; Web/Desktop caches in IndexedDB.
     Top-level fields merge by arrival order, deletions win over edits, and
     clients receive updates over SSE (`apps.changed`).
   - **Agent access:** From chat, Kami can run read-only SQL queries against an
     app's `records` table and apply atomic batch writes (batches deleting more
     than 20 records require owner approval).
   - **Uploads and media:** Images, videos, and files picked through
     `app.assets` are stored in the Host's asset store outside SQLite and
     referenced by asset ID in records.

### 3. Managed backend capabilities

Sandboxed app pages cannot directly access the internet or run while closed.
Instead, the Host executes managed capabilities on their behalf:

- **`app.fetch(url, options)`:** The Host performs the HTTP request and injects
  stored API keys from the credential store so secrets never enter the browser
  or WebView. Non-`GET`/`HEAD` calls using a stored key pause and ask for owner
  approval in chat unless the owner has explicitly allowed changes for that
  origin.
- **Scheduled jobs:** Apps can declare scheduled Node.js scripts
  in `kami.json` (`everyMinutes` or `cron`, 5-minute timeout). Jobs run on the
  Host without a model unless the script calls `kami.ask`, and receive
  `kami.records`, `kami.fetch`, `kami.ask`, `kami.tile`, and `kami.tools`
  (`list` / `call` for connected accounts). Market apps need `allowJobs`
  before their jobs run, and those jobs have no direct network access: Node's
  own `fetch`, `http`, `net` and DNS calls fail, also in programs the job
  starts. They use `kami.fetch`, which reaches the addresses declared in
  `"network"` and the origins the owner approved.
- **`app.ask(prompt, schema)`:** Runs a single stateless structured-output LLM
  call through the Host's active model and returns JSON matching the supplied
  JSON Schema.

---

## Data access, privacy, and App Market isolation

An app installed from the **App Market** starts without access to the user’s
connected accounts or other personal data. Capability grants never give it
access to other apps, private chats, Host files, memory, channels, plugins, or
native phone health/device stores (such as Apple Health or Google Health Connect).

For example, if an author publishes a health-tracking app to the App Market and
a user downloads it:

- **Starts empty and isolated:** The app can only read and write its own
  `records.sqlite` and its own uploaded assets. It cannot inspect other apps,
  chats, Host workspace files, or connected accounts.
- **Restricted defaults, owner-controlled grants:** The Host tracks market
  provenance (`market_apps`). New installs have `allowAsk=false`,
  `allowJobs=false`, `networkOrigins=[]`, `connections=[]`, and
  `allowConnectionWrites=false`. Until granted, jobs stay dormant, AI calls
  are refused, no connected tools are exposed, and `app.fetch` reaches only
  public addresses declared in `kami.json`’s `"network"` array. The owner can
  change these grants in **… → Permissions** on Web or Mobile at any time.
- **How user data enters a store app:**
  1. **Direct user input/uploads:** Data the user types in or files they pick
     inside the app.
  2. **Explicit chat bridging via Kami:** The user can ask Kami in chat (for
     example, referencing `@HealthTracker`) to extract data from a document or
     conversation and write it into that app's records. The app cannot pull
     user data on its own.
  3. **External public APIs:** If the app declares a public API in `kami.json`
     and the user explicitly saves an API key for it, the app can call that API
     through `app.fetch`.
  4. **Granted connected accounts:** The owner can select individual accounts
     for the app’s jobs. Tools start read-only; allowing changes still requires
     owner approval in the app’s chat for each one, including changes that can
     be undone.

> **Trust boundary for third-party code:** While a market app cannot reach other
> apps or chats, it can read accounts explicitly granted by the owner. Anything
> a user *does* enter or upload into that app is accessible to its frontend
> code. Because WebViews cannot
> completely prevent exfiltration by a hostile script (see the WebRTC and
> network notes in [kami-apps-plan.md](kami-apps-plan.md)), users should only
> enter sensitive data into market apps whose author they trust.

### Capability matrix: User's own app vs. App Market app

| Capability | User's own app (built with Kami) | Installed from App Market |
| --- | :---: | :---: |
| Own `records.sqlite` and uploads | Yes | Yes |
| Access to other apps, chats, or Host files | No | No |
| Native OS stores (e.g. Apple Health / Health Connect) | No | No |
| Kami agent can read/write its records on user request (`@app`) | Yes | Yes |
| `app.fetch` to declared public APIs | Yes | Yes (`kami.json` `"network"`) |
| Extra `app.fetch` origins / home network / LAN | Yes | With owner-approved `networkOrigins` |
| Scheduled jobs | Yes | With `allowJobs` |
| Direct Node.js networking in jobs | Yes | No; use `kami.fetch` |
| `kami.tools` in jobs (connected accounts) | Yes | Only accounts in `connections`; read-only by default |
| Changes through granted accounts | Existing connection approval rules | With `allowConnectionWrites`; every change asks in app chat first |
| `app.ask` (structured LLM calls) | Yes | With `allowAsk` |

Grants are saved per app in `apps.sqlite` through authenticated owner-client
`GET /v1/apps/{id}/grants` and `PUT /v1/apps/{id}/grants` routes. Pages cannot
edit them. The menu shows declared network addresses alongside removable extra
origins; an origin grant applies to that exact scheme, host and port. Grants
need no manifest hints, and deleted or unknown connection IDs are ignored.
Enabling AI records usage in the existing per-app Model use view, without a
separate daily call or token cap. Enabling jobs wakes the scheduler; revoking
that grant cancels running jobs and removes their schedule.

Network grants still block loopback, cloud metadata, the Host and container
networks. DNS and redirects are checked on every hop: a declared public address
cannot resolve to a LAN address unless its origin was approved by the owner.
Connected-account grants expose only the selected API or SignIn MCP connections
to `kami.tools` inside jobs, including scoped MCP resource access. Every
change, including one that can be undone, waits for an approval card in the
app’s chat and can be approved after the job exits.
There is no browser `app.tools` API. Own apps retain their existing behavior
without capability grants.

---

## Key source files and related documents

- **Host core:**
  [`internal/apps/store.go`](../internal/apps/store.go),
  [`internal/apps/records.go`](../internal/apps/records.go),
  [`internal/apps/application.go`](../internal/apps/application.go),
  [`internal/apps/builds.go`](../internal/apps/builds.go),
  [`internal/apps/query.go`](../internal/apps/query.go),
  [`internal/apps/http.go`](../internal/apps/http.go)
- **Live capabilities & security:**
  [`internal/apps/fetch.go`](../internal/apps/fetch.go),
  [`internal/apps/fetch_network.go`](../internal/apps/fetch_network.go),
  [`internal/apps/network_settings.go`](../internal/apps/network_settings.go),
  [`internal/apps/jobs.go`](../internal/apps/jobs.go),
  [`internal/apps/ask.go`](../internal/apps/ask.go),
  [`internal/host/app_fetch.go`](../internal/host/app_fetch.go),
  [`internal/appmarket/service.go`](../internal/appmarket/service.go)
- **Client runtimes:**
  [`mobile/modules/app-view`](../mobile/modules/app-view),
  [`mobile/src/appStorage.ts`](../mobile/src/appStorage.ts),
  [`mobile/src/apps/records.ts`](../mobile/src/apps/records.ts),
  [`frontend/src/apps/browserStorage.ts`](../frontend/src/apps/browserStorage.ts)
- **Related docs:**
  [Kami Apps plan](kami-apps-plan.md),
  [Platform reference](../internal/host/skills/app-builder/references/platform.md),
  [Architecture](architecture.md),
  [Conversations, topics, apps and agents](conversations-and-agents.md)
