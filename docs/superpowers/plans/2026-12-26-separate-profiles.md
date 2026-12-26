# Separate Profiles Implementation Plan

**Goal:** Support multiple fully isolated Kami profiles (e.g., Personal and Work) under a single user login and a single Host container, running concurrently in parallel with zero cross-profile memory, file, credential, session, app, connector, or channel leakage.
**Architecture:** Logical multi-profile Host inside the user's existing Host container, paired with stateless profile-aware Controller routing (`X-Kami-Profile` header and `/v1/p/{profileId}/...` URL prefix), Linux Landlock filesystem sealing between profiles, and profile-scoped client state across Web, Desktop (Electron), and Mobile (React Native / Expo).
**Tech Stack:** Go 1.26 (Host, Landlock executor, Controller), React + TypeScript + Vite (Web & Desktop), Electron (`desktop/electron/gateway.cjs`), React Native / Expo (Mobile), OpenAPI 3.
**Current Milestone:** Complete end-to-end delivery of separate profiles across Host runtime & isolation, Controller proxy & OAuth callbacks, Desktop gateway, Web UI, Mobile UI, i18n, OpenAPI/docs, and automated isolation verification.

---

## Architecture & Design Decisions

### 1. Filesystem Layout on the Single Volume (`/root/harness`)

Existing accounts upgrade with **zero data migration** by keeping the existing root as the `default` profile:

| Path | Owner | Notes |
| --- | --- | --- |
| `/root/harness/` | Profile `default` | Existing layout preserved verbatim: `.dsh/`, `memory/`, `workspaces/`, `home/`, `home-restricted/`, `.agents/`, `speech.json`. |
| `/root/harness/.dsh/profiles.json` | Host profile registry | Durable atomic JSON registry inside default `.dsh/` (sealed from all profiles' shells/tools). |
| `/root/harness/profiles/<id>/` | Profile `<id>` | Exact mirror of `/root/harness/`: `.dsh/`, `memory/`, `workspaces/`, `home/`, `home-restricted/`, `.agents/`, `speech.json`. |
| `/var/lib/kami/session-search.sqlite` | Profile `default` search index | Existing path preserved. |
| `/var/lib/kami/profiles/<id>/session-search.sqlite` | Profile `<id>` search index | Separate SQLite FTS DB per profile; `session_search` never sees sibling chats. |
| `/var/lib/kami/tmp/<id>/` | Profile `<id>` private `TMPDIR` | Per-profile temp root on container disk (outside `/tmp` so Landlock sealing never breaks `/tmp`); passed as `TMPDIR` to shells, CLI agents, app jobs, plugins, and MCP children. |
| `/run/kami-browser/p-<id>/` | Profile `<id>` browser sockets | Separate `Builder.BrowserRoot` outside `/tmp` (so Landlock can seal `/run/kami-browser` without breaking top-level `/tmp` writes) so Chromium sockets never cross profiles. |
| `/tmp/kami/assets/` | Container-shared (read-only) | Public remote plugin catalog icons/videos; user-agnostic, safe to share. |

**Profile ID rules & Linux `AF_UNIX` `sun_path` budget (max 108 bytes):**
- Reserved ID `"default"` for the primary/existing profile (cannot be deleted; display name is editable).
- Additional profiles receive an immutable short ID matching `^[a-z0-9][a-z0-9-]{0,15}$` (max 16 chars; derived from slugifying the display name when ASCII, deduplicated against both active and retired IDs with `-2`/`-3`, or `p-<8hex>` for non-ASCII names). Display `name` (up to 64 runes, any Unicode) is freely editable without renaming directories or breaking URLs.
- **Never reissue deleted IDs:** Deleted profile IDs are appended to `retiredIds` in `profiles.json` so deleting `"Work"` and creating a new `"Work"` produces `work-2`, preventing stale client caches (drafts, IndexedDB thumbnails, ChiefStore, mobile app caches) on any device from surfacing under the new profile.
- Verified worst-case socket paths at `len(id) == 16` (all well under 108 bytes):
  - CLI agent tool socket: `/root/harness/profiles/<16>/.dsh/agents/socket/kami.sock` = **68 bytes**.
  - App jobs socket: `/root/harness/profiles/<16>/.dsh/apps/socket/jobs.sock` = **66 bytes**.
  - Cordis plugin RPC socket: `/root/harness/profiles/<16>/.dsh/plugins/rpc.sock` = **61 bytes**.
  - Browser socket dir + filename: `/run/kami-browser/p-<16>/<16-hex>` (**53 bytes** dir; e.g. `/default.sock` → **66 bytes** total).
  - CLI agent temp dir: `cliagents.Environments.temporary()` places hashed session temp dirs under the profile's private `TMPDIR` (`/var/lib/kami/tmp/<16>/kami-agent-<12-hex>` = **60 bytes**).

### 2. Zero-Leak Isolation Model Inside One Container

Every profile gets its own `profileRuntime` instance with dedicated instances of:
- `accountsettings.Store` (`.dsh/storages/account.json` — model endpoints, search, image, proactive, plugins, `mainSessionId`)
- `credentials.Store` (`.dsh/.credentials.yaml`) & `authorization.Manager` & `modelauth.Manager`
- `memory.Folder` (`<profileRoot>/memory` & `.dsh/storages/clashes.json`)
- `sessionsearch.Index` (separate SQLite DB)
- `hostruntime.NativeHost`, `sessionformat.ProcessClaims`, `sessionmeta.Store`, `topics.Service`, `topics.Duties`, `schedule.HostService`, `readState`, `forgotten`
- `board.Store` (`.dsh/storages/board.json` — includes Kami's look, color, name, personality, feed/ideas/goals/library)
- `backgroundService` (proactive agent loop & research journal)
- `apps.Store`, `appmarket`, `appFetch`, `appAsk`, `appJobs` (own `jobs.sock`)
- `mcpclient.Manager`, `connectors.Service` (`connectors.sqlite`), `channels.Service` (`channels.sqlite`)
- `plugins.Manager` (dedicated Cordis Node process & `rpc.sock`, own `.dsh/plugins/profile`)
- `hostCLIAgents` (own `Folders{Root: profileRoot}`, `agents.sqlite`/`.json`, accounts, sessions, `kami.sock`)
- `approvals` desk (`approvals.sqlite`), `speech` handler (`speech.json`)
- `persistentHomes` (`<profileRoot>/home` and `<profileRoot>/home-restricted` — separate Python venv, npm globals, `~/.config`, `~/.local/bin`)

**Critical Process-Global Fixes:**
1. **Remove per-profile `os.Setenv("HOME", ...)`:** `persistentHomes.adopt()` currently mutates the Go process's global `HOME` and `PATH`. In a multi-profile Host, clean the Host process `PATH` once at container boot (keeping `HOME=/root`) and pass each profile's `HOME` and `PATH` exclusively through child process `Env` (already wired in `builder.HomeEnvironment`, `plugins.RuntimeConfig.Environment`, `mcpclient.ConnectionOptions.Environment`, `cliagents.Environments.Home`, and `homeWork`).
2. **Serialize container-level `apt` restores:** Share a single `*sync.Mutex` across all profiles' `persistentHomes` so concurrent Debian package restores never contend on `/var/lib/dpkg/lock-frontend`.
3. **Remove hardcoded `skills.UserDSHHome` / `skills.UserAgentsHome` in `executor.Builder`:** `NewVerifiedBuilder` currently hardcodes `/root/harness/.dsh` and `/root/harness/.agents` in both `Skills` and `privateData`. Parameterize `Builder` with `ProfileRoot`, `ContainerRoot`, `DSHHome`, `AgentsHome`, `TempDir`, and `BrowserRoot` so every profile uses its own roots.
4. **Linux Landlock + `privateData.limit` Sealing:**
   - **Important Landlock rule:** Landlock grants are additive (`mounts.around` cannot hide a child inside `/tmp` without blocking new top-level entries in `/tmp`). Therefore, all sealed per-profile runtime roots live outside `/tmp`: `/root/harness`, `/var/lib/kami`, and `/run/kami-browser`.
   - **Default profile (`root = /root/harness`):**
     - `privateData.limit` blocks `/root/harness/profiles` (entire subtree), `/var/lib/kami` (outside own `/var/lib/kami/tmp/default`), `/run/kami-browser` (outside own `/run/kami-browser/p-default`), and `/root/harness/.dsh` (outside `privateEditable`/`privateReadable`).
     - Landlock `confinement.Hidden` includes `/root/harness/.dsh`, `/root/harness/profiles`, `/var/lib/kami`, and `/run/kami-browser` (with `Own` re-granting `/var/lib/kami/tmp/default`, `/run/kami-browser/p-default`, and standard `.dsh` editable/readable/socket subpaths). `/tmp` remains unrestricted for ordinary tool compatibility while `TMPDIR` routes normal temp files into `/var/lib/kami/tmp/default`.
   - **Non-default profile P (`root = /root/harness/profiles/<id>`):**
     - `privateData.limit` blocks ALL paths under `/root/harness` that are NOT inside `<profileRoot>`, plus `/var/lib/kami` (outside own `/var/lib/kami/tmp/<id>`), `/run/kami-browser` (outside own `/run/kami-browser/p-<id>`), and `<profileRoot>/.dsh` (outside `privateEditable`/`privateReadable`).
     - Landlock `confinement` adds `AllowRoot string` (set to `<profileRoot>`) and `AllowHidden []string` (set to `[<profileRoot>/.dsh]`) alongside `Hidden` (`[/root/harness, /var/lib/kami, /run/kami-browser]`):
       1. `open("/", everywhere)` walks around `/root/harness`, `/var/lib/kami`, and `/run/kami-browser` — sealing off the default profile AND all current and future sibling profiles automatically with zero dynamic enumeration races while leaving `/tmp` writable.
       2. When `AllowRoot != ""`, `shellRules` then runs `open(AllowRoot, everywhere)` against `AllowHidden` (`[<profileRoot>/.dsh]`), and applies `Own`/`Read`/`Connect` for `<profileRoot>/.dsh`'s allowed subpaths, `/var/lib/kami/tmp/<id>`, and `/run/kami-browser/p-<id>`.
     - Propagate the same sealed `Hidden` list and per-profile `TMPDIR` into `cliagents.Environments`, `appJobs`, and `homeWork` (`home_bounds.go`).
   - **Honest threat-model boundaries (documented in `docs/architecture.md` and surfaced clearly):**
     - Strong kernel Landlock isolation protects `/root/harness` (all memories, chats, files, workspaces, credentials, homes), search indexes, browser sockets, and `TMPDIR` temp files against cross-profile access, and Kami's existing `closeChosenPorts` Landlock rule (`sandbox_linux.go:154`) blocks confined processes from connecting to ephemeral loopback ports (e.g., Chromium DevTools) on kernels with Landlock TCP support (ABI >= 4).
     - Because all profiles share one Linux container, literal hardcoded `/tmp` writes (by tools ignoring `TMPDIR`), container-wide Debian OS packages, kernel/network namespace, and non-ephemeral loopback ports (or ephemeral ports on kernels below Landlock ABI 4) remain container-shared. This fits the same-user Personal/Work threat model rather than adversarial multi-tenancy.

### 3. Profile Lifecycle & Concurrency

- Registry schema at `/root/harness/.dsh/profiles.json`:
  ```json
  {
    "version": 1,
    "profiles": [
      { "id": "default", "name": "Personal", "createdAt": "2026-12-26T00:00:00Z", "desiredState": "running" },
      { "id": "work", "name": "Work", "createdAt": "2026-12-26T01:00:00Z", "desiredState": "running" }
    ],
    "retiredIds": []
  }
  ```
- **Zero-migration bootstrap:** If `profiles.json` does not exist on boot, seed `[{ id: "default", name: "", desiredState: "running", createdAt: now }]` (empty `name` lets clients display localized `"Personal"` / `"Default"` until renamed).
- **Parallel startup & independent control:**
  - On container boot, start `default` (if `desiredState == "running"`) and all other profiles with `desiredState == "running"` concurrently so channels, schedules, and proactive agents resume without waiting for the user to open every tab.
  - Per-profile lifecycle lock (`sync.Mutex` per profile ID) ensures starting, stopping, or deleting `work` never stalls requests to `default`.
  - Stopping a profile gracefully drains its sessions, proactive service, schedules, channels, connectors, Cordis Node process, CLI agents, and app jobs, marks `desiredState: "stopped"`, and frees its RAM/CPU.
  - Deleting a non-default profile requires stopping it first (or stopping inline under its lock), refuses `default` with `409 default_profile_cannot_delete`, removes `/root/harness/profiles/<id>`, `/var/lib/kami/profiles/<id>`, `/var/lib/kami/tmp/<id>`, and `/run/kami-browser/p-<id>`, removes its active entry, and appends `<id>` to `retiredIds` so the ID is never reissued.
  - `GET /internal/host/activity` aggregates across all running profiles (`Idle = true` only when every running profile is idle).
  - `POST /internal/host/shutdown` stops all running profiles concurrently within the shutdown timeout before closing the listener.
- **Host Profile HTTP Endpoints:**
  - `GET /v1/profiles` → `{ profiles: ProfileSummary[] }` where each summary carries `{ id, name, isDefault, state, createdAt, mainSessionId?, assistant: { name, look }, unread, waiting }`. `assistant` is read from `<profileRoot>/.dsh/storages/board.json` even while stopped so the switcher always renders each Kami's face and name.
  - `POST /v1/profiles` (`{ name, welcomeLocale?, start? }`, `start` defaults `true`) → creates profile, starts it if requested, returns `201 { profile, mainSessionId? }`.
  - `PATCH /v1/profiles/{id}` (`{ name }`) → renames profile (allowed on `default` too), returns `200 { profile }`.
  - `POST /v1/profiles/{id}/start` (`{ welcomeLocale? }`) → starts profile, prepares `mainSessionId`, returns `200 { mainSessionId, profile }`.
  - `POST /v1/profiles/{id}/stop` → stops profile, returns `204`.
  - `DELETE /v1/profiles/{id}` → stops and permanently deletes non-default profile, returns `204`.

### 4. Controller Routing, Media URLs & OAuth Callbacks

Controller stays stateless about profiles (no Redis schema changes):
1. **Canonical Profile Resolution (`internal/controller/profile.go`):**
   - Header: `X-Kami-Profile: <profileId>`.
   - Path prefix: `/v1/p/{profileId}/<rest>` (needed for browser-native requests that cannot set custom headers: `<video>`, `<audio>`, `<img>`, published Kami App iframes where relative `./asset.js` inherits the path prefix, and inline app asset URLs).
   - Resolution order:
     1. If path starts with `/v1/p/{profileId}/`: validate `{profileId}`; if `X-Kami-Profile` is also present and differs, return `400 profile_mismatch`; rewrite upstream path to `/v1/<rest>`.
     2. Else if `X-Kami-Profile` is present: validate it.
     3. Else: `"default"` (100% backwards compatible).
   - Controller strips `/p/{profileId}` and always sets the trusted upstream header `X-Kami-Profile: <profileId>` on every proxied request, `requestHost`, `requestExtension`, and `requestPlugins` call.
2. **Cold Host Start on Profile Start & Create:**
   - `POST /v1/profiles` (create) and `POST /v1/profiles/{id}/start` (and `POST /v1/host/start` with `X-Kami-Profile`) call `m.Ensure(ctx, userId)` first if the container is stopped, then forward to the Host.
   - `GET /v1/profiles` does **not** wake a stopped container (returns `503` when the Host is stopped); clients cache the last known profile list per account so opening the switcher while stopped shows known profiles with a **Start** action without waking compute unexpectedly.
   - `POST /v1/host/start` continues to work for any profile (defaulting to `"default"`), returning `{ mainSessionId }` for the targeted profile.
3. **OAuth Callback Routing (`mcp_oauth.go`, `authorization_callback.go`):**
   - For `default`: preserve exact existing callback paths `/v1/mcp/oauth/callback/{userId}` and `/v1/plugins/authorization/callback/{userId}/{token}` (zero breakage for existing OAuth apps).
   - For non-default `<profileId>`:
     - MCP OAuth: `/v1/mcp/oauth/callback/{userId}/{profileId}`
     - Plugin OAuth: `/v1/plugins/authorization/callback/{userId}/{profileId}/{token}`
   - Callback handlers parse the optional `{profileId}` segment and pass `X-Kami-Profile: <profileId>` when forwarding to Host.
4. **Web SPA & Desktop Gateway Routing:**
   - Web client routes support optional `/p/{profileId}` prefix: default profile stays at `/`, `/chat/{id}`, `/memory`, etc.; non-default profiles use `/p/{profileId}`, `/p/{profileId}/chat/{id}`, `/p/{profileId}/memory`, etc.
   - `internal/controller/web.go` and `desktop/electron/gateway.cjs` serve `index.html` for `/p/{profileId}` and `/p/{profileId}/<any existing route>`.
   - `desktop/electron/gateway.cjs` adds `x-kami-profile` to `requestHeaders` and updates `appResource`/`appFile` regexes to allow optional `/p/{profileId}` before `/apps/`.

### 5. Product Pass: UX, Journeys, Trust & Client State

- **Primary Job:** Sign in once, maintain strictly separate Personal and Work Kamis (and any additional profiles), switch between them in two taps/clicks, and keep background duties/channels/proactive work running independently.
- **Anti-Confusion / Trust Cues:**
  - Every profile renders its own Kami avatar (`ChiefBit` with that profile's `look`) and profile label in the switcher.
  - When a user has >1 profile, show a compact profile indicator pill (Kami color dot + profile name) in the Web/Desktop workspace/chat header and Mobile sidebar header so the user always knows which Kami they are addressing.
  - Switcher rows show live status (`Running` / `Stopped`) plus unread/waiting dots for background profiles so the user notices when Work Kami has a message or approval waiting while browsing Personal.
- **Key Journeys:**
  - *Create profile:* Click switcher → **New profile** → enter name (e.g., `"Work"`) → creates and starts profile → navigates to `/p/work` → opens new profile's welcome chat + Kami introduction / look picker (`Introduction` + `DesignKami`) and prompts model setup cleanly without touching Personal's config.
  - *Switch profile:* Pick another profile in switcher → if stopped, starts it cleanly with a loading state → remounts `AccountChat` (`key={userId + ':' + profileId}`) → closes old SSE stream, opens new profile's SSE stream, swaps Kami look/name/chats/memory/apps/settings immediately.
  - *Multi-tab (Web):* Open `/p/work` in Tab 2 while Tab 1 stays on `/` (default). Because routing uses URL + `X-Kami-Profile` (and `/v1/p/{id}/...` for media/apps), both tabs run concurrently without fighting over cookies or `localStorage`.
  - *Stop profile:* From Manage Profiles, stop `Work` → immediately stops `Work`'s runtime (schedules/channels/proactive paused) while `Personal` keeps running; if the user stopped the currently viewed profile, show a clean stopped-profile resume state with **Start profile** and **Switch profile** buttons (not a full sign-out!).
  - *Delete profile:* From Manage Profiles, delete a non-default profile → requires typing the profile name to confirm permanent removal of all chats, memories, files, apps, and connections → switches back to `default` if deleting the active profile.
  - *Error / recovery:* If a tab points to `/p/deleted-id` (`404 profile_not_found`), show a clear inline recovery view offering to open `default`; if a profile is stopped (`409 profile_stopped`), offer one-click **Start profile**; if Host container is stopped, `POST /v1/profiles/{id}/start` transparently brings the container up first.
- **Client Cache Isolation (`scopeKey`) & Unambiguous Routing:**
  - **Web/Desktop URL rule (zero multi-tab ambiguity):** Unprefixed URLs (`/`, `/chat/{id}`, `/memory`, etc.) ALWAYS resolve to `default`. Never consult `lastProfileId` during route parsing (so Tab 2 opening `/p/work` can never hijack Tab 1 reloading `/chat/x`). If Desktop wants to reopen the last-used profile on app launch, perform a one-time redirect from bare `/` to `/p/{lastProfileId}` at launch only.
  - **Web/Desktop `scopeKey`:** `scopeKey = profileId === 'default' ? userId : userId + '/' + profileId`. Apply to React `key`, `browserAppStorage`, `BrowserAppMedia` (IndexedDB key + URL prefix), `drafts`, `ChiefContext` (`kami.chief` for default, `kami.chief:<scopeKey>` for non-default — always including `userId` so multiple accounts in one browser never share cached Kami looks), `chatVideoURL`, `voice.ts`, `listHostFiles`, `fetchChatFile`, and all API clients. Cache the last known profile list per `userId` in `localStorage` for cold-Host display.
  - **Mobile `scopeKey` & notifications:** `scopeKey = account + (profileId === 'default' ? '' : ':' + profileId)`. Apply to `Controller.profileId`, `Controller.headers`, `Controller.apiPrefix`, `MobileAppMedia`, `mobileAppCache` folder/key, `useChiefAccount`, `Workspace` React `key`, and `controller-profile.json` (`lastProfileId` + cached profile list). Include `profileId` in `BackgroundWork` / `KamiTurnNotifier` notification data so tapping a notification (warm or cold launch) switches to the notification's `profileId` before opening its chat; note explicitly that mobile streams only the active profile's SSE (inactive profiles still run schedules/channels/proactive on the Host and show unread/waiting badges in the switcher).

---

## File Map

### Create
- `internal/host/profiles.go` — Durable `profiles.json` registry, ID generation/validation, per-profile lifecycle locking, concurrent start/stop/delete, and profile summary/avatar inspection.
- `internal/host/profile_runtime.go` — Extracted per-profile Host runtime (`profileRuntime`) owning all isolated subsystems, HTTP mux, and graceful `Close(ctx)`.
- `internal/host/profiles_test.go` — TDD unit tests for registry persistence, zero-migration bootstrap, ID validation, rename, start/stop/delete, and `default` protection.
- `internal/host/profile_isolation_test.go` — Multi-profile Host integration tests proving zero cross-profile leakage across memory, session search, chats, topics, apps, schedules, credentials, and file tools.
- `internal/executor/profile_isolation_linux_test.go` — Linux Landlock tests proving shell commands, CLI agents, and app jobs cannot read or write sibling profiles or default profile data.
- `internal/controller/profile.go` — `ProfileHeader`, profile ID validation, `/v1/p/{id}/...` parsing/rewriting, and context helpers.
- `internal/controller/profiles_test.go` — Controller tests for header/path routing, mismatch rejection, backwards compatibility, `/v1/p/{id}/apps/...`, OAuth callbacks, CORS expose headers, and SPA fallback.
- `frontend/src/profiles/ProfilesManager.ts` — Single-source-of-truth client manager for profile list, active profile, create/rename/start/stop/delete actions, and polling/refresh.
- `frontend/src/profiles/ProfileSwitcher.tsx` — Profile switcher UI (switcher popover list with Kami avatars, status dots, unread/waiting badges, quick switch, and Manage Profiles dialog).
- `frontend/src/profiles/profiles.css` — Styles for the switcher popover, profile header pill, and Manage Profiles dialog matching Kami's existing design system.
- `frontend/tests/profiles.test.ts` — Unit tests for `ProfilesManager`, profile switching/caching, and cold-Host cached list behavior (placed in `frontend/tests/` where `npm --prefix frontend test` discovers `tests/*.test.ts`).
- `mobile/src/profiles/ProfileSwitcherSheet.tsx` — React Native sheet for switching, creating, renaming, starting/stopping, and deleting profiles.
- `mobile/tests/profiles.test.ts` — Unit tests for `Controller` profile headers/URLs and notification `profileId` routing (warm and cold open).

### Modify
- `internal/executor/private.go` — Add profile-scope boundaries (`containerRoot`, `profileRoot`, `extraHidden`, `allowSubpaths`) to `privateData.limit`.
- `internal/executor/access.go` & `internal/executor/sandbox_linux.go` — Add `AllowRoot` / `AllowHidden` to `confinement`/`Access` so Landlock seals `/root/harness` while opening only the active profile's root (minus its `.dsh`).
- `internal/executor/builder.go` — Parameterize `Builder` with `ContainerRoot`, `ProfileRoot`, `DSHHome`, `AgentsHome`, `BrowserRoot` instead of global `skills.UserDSHHome`/`skills.UserAgentsHome`.
- `internal/cliagents/environment.go` & `internal/host/cli_agents.go` — Pass profile-sealed `Hidden` paths into `cliagents.Environments` and always pass `folders.ToolSocket()` explicitly.
- `internal/host/persistent_home.go` & `internal/host/home_bounds.go` — Remove per-profile `os.Setenv("HOME", ...)`; accept container-shared `aptMu` and profile-sealed `Hidden` paths.
- `internal/host/app_jobs.go` — Pass profile-sealed `Hidden` paths into app job `executor.Access`.
- `internal/host/host.go` & `internal/host/sim.go` & `internal/host/sim_off.go` — Slim `host.go` into container-level `HostManager` + router delegating per-profile work to `profileRuntime` and `profileRegistry`, keeping `sim` builds working cleanly against `default`.
- `internal/controller/http.go`, `internal/controller/origin.go`, `internal/controller/web.go`, `internal/controller/plugins.go`, `internal/controller/authorization.go`, `internal/controller/authorization_callback.go`, `internal/controller/mcp.go`, `internal/controller/mcp_oauth.go` — Profile routing, `/v1/profiles*` proxying + cold-start `Ensure`, `/v1/p/{id}/...` rewrite & app-access matching, OAuth callback routing, SPA fallback.
- `desktop/electron/gateway.cjs` & `desktop/electron/gateway.test.cjs` — Forward `x-kami-profile`, allow `/v1/p/{id}/apps/...` app resources, and support `/p/{id}/...` SPA routes.
- `frontend/src/navigation/routes.ts` — Parse and format `/p/{profileId}/...` routes (plus unit tests).
- `frontend/src/api/controller.ts`, `frontend/src/api/extensions.ts`, `frontend/src/api/agents.ts`, `frontend/src/board/client.ts`, `frontend/src/apps/browserMedia.ts`, `frontend/src/chat/voice.ts`, `frontend/src/savedAccount.ts`, `frontend/src/bots/chiefStore.ts`, `frontend/src/bots/ChiefContext.tsx`, `frontend/src/layout/NavigationRail.tsx`, `frontend/src/layout/WorkspaceHeader.tsx`, `frontend/src/App.tsx` — Thread `profileId`, isolate caches/localStorage/IndexedDB by `scopeKey`, wire `ProfilesManager` & `ProfileSwitcher`, show active profile pill and stopped/missing-profile recovery views.
- `mobile/src/api.ts`, `mobile/src/appMedia.tsx`, `mobile/src/apps/mobile.ts`, `mobile/src/WorkspaceSidebar.tsx`, `mobile/src/Me.tsx`, `mobile/App.tsx` — Thread `profileId`, scope caches & media URLs, wire `ProfileSwitcherSheet` and `lastProfileId` persistence.
- `frontend/src/i18n/{en,de,es,fr,ja,ko,pt-BR,zh-TW}.json`, `frontend/src/i18n/chinese.ts`, `frontend/src/i18n/mobile-aliases.json` — Localize all new profile strings across all 9 supported languages.
- `api/openapi.yaml`, `docs/api.md`, `docs/architecture.md` — Document profile endpoints, headers, URL prefix, OAuth callback format, and container Landlock isolation model.

---

## Prerequisites & Git Hygiene

> [!IMPORTANT]
> There is currently uncommitted phone-pairing work on `main` touching overlapping files (`internal/controller/http.go`, `web.go`, `desktop/electron/gateway.cjs`, `frontend/src/App.tsx`, `controller.ts`, `routes.ts`, `mobile/App.tsx`, `mobile/src/api.ts`, i18n files, and `api/openapi.yaml`). Before executing this plan, commit or coordinate that pairing work first (or stage strictly by hunk). Commit in small task-sized groups directly on `main` (`git commit -- <paths>`) per `AGENTS.md`, without touching unrelated files or client version numbers.

---

## Implementation Tasks

### Task 1: Parameterize Executor & Landlock Isolation for Multi-Profile Roots

**Files:** `internal/executor/private.go`, `internal/executor/access.go`, `internal/executor/sandbox_linux.go`, `internal/executor/builder.go`, `internal/executor/browser.go`, `internal/executor/profile_isolation_linux_test.go`, `internal/cliagents/environment.go`, `internal/host/home_bounds.go`, `internal/host/app_jobs.go`

- [ ] Write failing unit tests in `internal/executor/private_test.go` covering `privateData.limit` for both `default` (`/root/harness` blocking `/root/harness/profiles/*`, `/var/lib/kami` outside own `tmp/default`, `/run/kami-browser` outside own `p-default`, and `/root/harness/.dsh`) and a non-default profile (`/root/harness/profiles/work` blocking `/root/harness/memory`, `/root/harness/.dsh`, `/root/harness/workspaces`, `/root/harness/home`, `/root/harness/profiles/other`, `/var/lib/kami` outside own `tmp/work`, and `/run/kami-browser` outside own `p-work`).
- [ ] Extend `privateData` in `internal/executor/private.go` with `containerRoot`, `profileRoot`, `extraHidden`, and `allowPaths` (for own `TMPDIR` and own browser socket dir); update `limit()` to enforce strict profile-root containment inside `containerRoot`.
- [ ] Extend `Access` (`internal/executor/access.go`) and `confinement.shellRules` (`internal/executor/sandbox_linux.go`) with `AllowRoot` and `AllowHidden` so `open("/", everywhere)` walks around `containerRoot`, `/var/lib/kami`, and `/run/kami-browser` (never hiding a child of `/tmp`) while opening `AllowRoot` around `AllowHidden`, plus re-granting own `privateEditable`, `privateReadable`, `privateSocket`, own `TMPDIR`, and own browser socket dir.
- [ ] Parameterize `executor.Builder` (`internal/executor/builder.go`) with `ContainerRoot`, `ProfileRoot`, `DSHHome`, `AgentsHome`, `TempDir`, and `BrowserRoot` (defaulting cleanly to `config.DataRoot`/`skills.UserDSHHome`/`skills.UserAgentsHome` when unset for backwards compatibility with existing callers/tests). Pass `TMPDIR=<profileTempDir>` in shell, CLI agent, app job, plugin, and MCP environments.
- [ ] Update `cliagents.Environments.temporary()` (`internal/cliagents/environment.go`) to place session temp dirs under the profile's private `TempDir` when configured (falling back to `os.TempDir()`), and thread profile-sealed `Hidden` paths into `cliagents.Environments`, `homeWork` (`internal/host/home_bounds.go`), and `appJobs` (`internal/host/app_jobs.go`).
- [ ] Add `internal/executor/profile_isolation_linux_test.go` verifying real Landlock enforcement on Linux for shell commands (including `danger-full-access`), CLI agent environments, and app jobs across `default` and sibling profiles — including verifying that `mktemp` / creating new files in `/tmp` STILL succeeds while sibling profiles, `/var/lib/kami/tmp/<other>`, and `/run/kami-browser/p-<other>` return `EACCES`/`EPERM`.
- [ ] Commit Task 1 changes cleanly on `main`.

**Verification:** `go test -race ./internal/executor ./internal/cliagents` (and Linux Landlock test suite in Docker/Linux CI).

---

### Task 2: Remove Process-Global `HOME` Mutation & Serialize Container `apt` Restore

**Files:** `internal/host/persistent_home.go`, `internal/host/host.go`, `internal/host/sim_off.go`, `internal/host/sim.go`

- [ ] Audit `internal/host/` and `internal/` for any remaining reads of `os.UserHomeDir()` or `os.Getenv("HOME")` inside per-profile paths; ensure every child process receives explicit `HOME` via its profile's `homes.environment(...)`.
- [ ] Replace `homes.adopt()` process-global `os.Setenv("HOME", ...)` with a one-time container-level `cleanHostProcessEnvironment(dataRoot)` at Host startup (cleans owner home entries from process `PATH`, leaves `HOME=/root`).
- [ ] Pass a container-shared `aptMu *sync.Mutex` into `openPersistentHomes` so concurrent profile restores serialize `apt-get` while running per-profile Python venv restores in parallel.
- [ ] Update `internal/host/persistent_home_test.go` to verify two `persistentHomes` instances under different profile roots prepare independent Python venvs, `HOME` env vars, and serialized `apt` runs without mutating process `HOME`.
- [ ] Commit Task 2 changes cleanly on `main`.

**Verification:** `go test -race ./internal/host -run 'TestPersistentHome|TestHome'`

---

### Task 3: Extract `profileRuntime` & Build Durable `profileRegistry`

**Files:** `internal/host/profiles.go`, `internal/host/profile_runtime.go`, `internal/host/host.go`, `internal/host/place.go`, `internal/host/sim.go`, `internal/host/sim_off.go`, `internal/host/profiles_test.go`

- [ ] Write failing TDD tests in `internal/host/profiles_test.go` covering:
  - Auto-bootstrapping an existing data volume with no `profiles.json` into `default` (`running`).
  - Creating profiles (ASCII slugging, collision suffix `-2`, non-ASCII `p-<8hex>` fallback, max 16-char ID, display name validation).
  - Atomic persistence and reload of `/root/harness/.dsh/profiles.json`.
  - Renaming profiles (including `default`).
  - Starting and stopping individual profiles concurrently without blocking sibling profiles.
  - Refusing to delete `default` (`409 default_profile_cannot_delete`).
  - Deleting a non-default profile stops its runtime, deletes `/root/harness/profiles/<id>`, `/var/lib/kami/profiles/<id>`, `/var/lib/kami/tmp/<id>`, and `/run/kami-browser/p-<id>`, and records `<id>` in `retiredIds` so recreating a profile with the same name produces a fresh ID (`work-2`).
  - Reading each profile's Kami `assistant` (`name`, `look`) from `<profileRoot>/.dsh/storages/board.json` even when stopped.
- [ ] Implement `profileRegistry` in `internal/host/profiles.go` with per-profile lifecycle locks, `durablefs` atomic writes, ID generation/validation, and `GET/POST/PATCH/DELETE` + `/start` + `/stop` HTTP handlers.
- [ ] Extract single-profile runtime assembly out of `internal/host/host.go` into `internal/host/profile_runtime.go` (`openProfileRuntime(ctx, shared, spec) (*profileRuntime, error)` and `(*profileRuntime).Close(ctx)`):
  - Shares read-only `catalog.Remote`, `containerNetwork`, `aptMu`, and verified executor mode from `sharedHostServices`.
  - Instantiates every per-profile subsystem rooted at `spec.Root`, `spec.DSHHome`, `spec.AgentsHome`, `spec.SearchIndex`, `spec.BrowserRoot`, and `spec.Isolation`.
  - Wraps each profile's HTTP handler with its own `mcpManager.ControllerOAuth(...)`.
  - Uses `harness/clock` for any timestamps (`createdAt`) so simulator compatibility is preserved.
- [ ] Refactor `internal/host/host.go` into the container-level `HostManager`:
  - Boots `profileRegistry`, starts all profiles with `desiredState == "running"` in parallel (default first, then siblings).
  - Routes `/readyz`, `/internal/host/shutdown`, `/internal/host/activity` (aggregated across all running profiles), `/v1/profiles*`, and `/assets/plugins/*` at container level.
  - Routes all other requests by `X-Kami-Profile` (defaulting to `"default"`): returns `404 profile_not_found` if unknown, `409 profile_stopped` if stopped, `503 profile_starting` if starting.
  - Keep `sim` build (`internal/host/sim.go`) working seamlessly against the `default` profile's `driven` struct.
- [ ] Commit Task 3 changes cleanly on `main`.

**Verification:** `go test -race ./internal/host && go test -tags sim ./internal/host`

---

### Task 4: Multi-Profile Zero-Leak Integration Tests (Host)

**Files:** `internal/host/profile_isolation_test.go`

- [ ] Add comprehensive integration tests spinning up one multi-profile Host with `default` and `work` running concurrently:
  - Create sessions, send/record messages, write memory notes, create topics/duties, save model endpoints & credentials, create schedules, register apps, and write board items in both profiles.
  - Verify `GET /v1/sessions`, `GET /v1/topics`, `GET /v1/memory/*`, `session_search`, `GET /v1/apps`, `GET /v1/host/schedules`, `GET /v1/board/*`, `GET /v1/settings/models`, and `GET /v1/host/files` return strictly profile-local data with zero cross-contamination.
  - Verify `read_file`/`glob`/`grep` path limits reject cross-profile paths in both directions (`default` → `work` and `work` → `default`).
  - Verify `POST /v1/profiles/work/stop` cleanly stops `work` (`409 profile_stopped` on subsequent `work` requests) while `default` continues serving chat, SSE stream, and schedules uninterrupted.
  - Verify restarting the Host container auto-starts profiles whose `desiredState == "running"` and leaves `desiredState == "stopped"` profiles stopped.
  - Verify `DELETE /v1/profiles/work` removes `work`'s directory and search index while preserving `default` intact.
- [ ] Commit Task 4 changes cleanly on `main`.

**Verification:** `go test -race -v ./internal/host -run TestProfileIsolation`

---

### Task 5: Controller Profile Routing, Cold-Start & OAuth Callbacks

**Files:** `internal/controller/profile.go`, `internal/controller/http.go`, `internal/controller/origin.go`, `internal/controller/web.go`, `internal/controller/plugins.go`, `internal/controller/authorization.go`, `internal/controller/authorization_callback.go`, `internal/controller/mcp.go`, `internal/controller/mcp_oauth.go`, `internal/controller/profiles_test.go`

- [ ] Write failing TDD tests in `internal/controller/profiles_test.go` covering:
  - Default routing when neither `X-Kami-Profile` nor `/v1/p/{id}/` is provided (`X-Kami-Profile: default` sent to Host).
  - Header routing (`X-Kami-Profile: work`) and path-prefix routing (`/v1/p/work/sessions/...` rewritten to `/v1/sessions/...` with `X-Kami-Profile: work`).
  - Rejecting invalid profile IDs (`400 invalid_profile`) and mismatched path vs header (`400 profile_mismatch`).
  - `GET/POST/PATCH/DELETE /v1/profiles*` routing, including `POST /v1/profiles` and `POST /v1/profiles/{id}/start` auto-calling `Ensure()` when the Host container is stopped, while `GET /v1/profiles` does not wake a stopped container.
  - Published App file access (`/v1/p/work/apps/{id}/app/{access}/builds/{n}/files/...`) and inline asset access (`/v1/p/work/apps/{id}/assets/{assetId}/content?inline=1&access=...`) authenticating with `appAccess` and forwarding `X-Kami-Profile: work`.
  - CORS preflight (`OPTIONS` with `Access-Control-Request-Headers: X-Kami-Profile`) and `Access-Control-Expose-Headers` on `/v1/p/work/host/files`.
  - MCP OAuth redirect generation & callback routing for `default` (`/v1/mcp/oauth/callback/{user}`) and non-default (`/v1/mcp/oauth/callback/{user}/{profileId}`).
  - Plugin authorization callback routing for `default` (`/v1/plugins/authorization/callback/{user}/{token}`) and non-default (`/v1/plugins/authorization/callback/{user}/{profileId}/{token}`).
  - SPA fallback serving `index.html` for `/p/work`, `/p/work/chat/{uuid}`, `/p/work/memory`, `/p/work/settings/models`, etc.
- [ ] Implement `internal/controller/profile.go` (`ProfileHeader`, `DefaultProfile`, `ValidProfileID`, `extractProfileRoute`, context attach/read).
- [ ] Wire profile extraction, path stripping, and upstream `X-Kami-Profile` injection into `HandlerWithWeb`, `hostHTTP`, `forward`, `requestHost`, `requestExtension`, `requestPlugins`, `authorizationHTTP`, and `mcpHTTP`.
- [ ] Update `isBuildFile`, `isInlineAppFile`, `applicationFileAccess` (`http.go`) and `allowOrigin` (`origin.go`) to operate on the profile-stripped path.
- [ ] Update `mcpOAuthRedirect`, `mcpOAuthCallbackHTTP`, `pluginCallbackBase`, and `pluginAuthorizationCallbackHTTP` to carry and extract optional `{profileId}` without changing `default` URLs.
- [ ] Update `serveWeb` (`web.go`) to strip valid `/p/{profileId}` prefix before checking `webPages` / `/chat/{uuid}` / `/apps/{uuid}`.
- [ ] Commit Task 5 changes cleanly on `main`.

**Verification:** `go test -race ./internal/controller`

---

### Task 6: Desktop Electron Gateway Support

**Files:** `desktop/electron/gateway.cjs`, `desktop/electron/gateway.test.cjs` (or existing desktop test suite)

- [ ] Add `'x-kami-profile'` to `requestHeaders` in `desktop/electron/gateway.cjs`.
- [ ] Update `appResource` and `appFile` regexes to match optional `(?:/p/[a-z0-9][a-z0-9-]{0,15})?` before `/apps/`.
- [ ] Update the SPA route fallback regex (line 110) to allow optional `/p/{profileId}` prefix (including bare `/p/{profileId}`).
- [ ] Add unit tests verifying `x-kami-profile` forwarding, `/v1/p/work/apps/{id}/app/{access}/...` credential omission (`credentials: 'omit'`), and `/p/work/chat/{uuid}` SPA fallback.
- [ ] Commit Task 6 changes cleanly on `main`.

**Verification:** `npm --prefix desktop test`

---

### Task 7: Web/Desktop Profile API, Routing & Cache Isolation

**Files:** `frontend/src/navigation/routes.ts`, `frontend/tests/navigation.test.ts`, `frontend/src/api/controller.ts`, `frontend/src/api/extensions.ts`, `frontend/src/api/agents.ts`, `frontend/src/board/client.ts`, `frontend/src/apps/browserMedia.ts`, `frontend/src/chat/voice.ts`, `frontend/src/savedAccount.ts`, `frontend/src/bots/chiefStore.ts`, `frontend/src/bots/ChiefContext.tsx`, `frontend/tests/chiefStore.test.ts`, `frontend/src/profiles/ProfilesManager.ts`, `frontend/tests/profiles.test.ts`

- [ ] Extend `AppRoute` (`frontend/src/navigation/routes.ts`) with `profileId` parsing/formatting (`parseProfileRoute` / `profileRoutePath`):
  - Default profile keeps clean `/` paths; unprefixed URLs ALWAYS parse as `default`; non-default profiles prefix `/p/{profileId}`.
  - Extend `frontend/tests/navigation.test.ts` to verify round-trip parsing for default and non-default profiles across all sections and query params.
- [ ] Add profile API types and functions to `frontend/src/api/controller.ts`:
  - `KamiProfile`, `listProfiles`, `createProfile`, `renameProfile`, `startProfile`, `stopProfile`, `deleteProfile`.
  - Introduce a clean profile-scoped request option (e.g., `profileId` parameter or `ProfileScope = { userId: string; profileId?: string }`) across `controllerHeaders`, `request`, `openAccount`, `readHostStream`, `listHostFiles`, `fetchChatFile`, `chatVideoURL`, `voice.ts`, `extensions.ts`, `agents.ts`, `board/client.ts`, and `BrowserAppMedia` (`baseURL` uses `/v1/p/{profileId}/apps/...` when non-default, and sets `X-Kami-Profile` on `fetch` and `XHR`).
- [ ] Scope client persistence by `scopeKey = profileId === 'default' ? userId : userId + '/' + profileId`:
  - Update `savedAccount.ts` to cache last known profiles per account (for cold-Host switcher display) and optional `lastProfileId` (used ONLY for one-time Desktop launch redirect from bare `/`, never during route parsing).
  - Update `ChiefContext.tsx` / `ChiefStore` so each profile caches its Kami look/name/personality under `kami.chief` (for `default`) or `kami.chief:<scopeKey>` (for non-default, always including `userId`), and extend `frontend/tests/chiefStore.test.ts` to verify multi-profile and multi-account isolation.
  - Scope `browserAppStorage`, `BrowserAppMedia`, and `drafts` by `scopeKey`.
- [ ] Implement `ProfilesManager` (`frontend/src/profiles/ProfilesManager.ts`) as the single source of truth for the profile list, loading/error states, active profile metadata, cold-Host cached list fallback, and create/rename/start/stop/delete operations; write unit tests in `frontend/tests/profiles.test.ts`.
- [ ] Commit Task 7 changes cleanly on `main`.

**Verification:** `npm --prefix frontend test`

---

### Task 8: Web/Desktop Profile Switcher & Management UI

**Files:** `frontend/src/profiles/ProfileSwitcher.tsx`, `frontend/src/profiles/profiles.css`, `frontend/src/layout/NavigationRail.tsx`, `frontend/src/layout/WorkspaceHeader.tsx`, `frontend/src/App.tsx`

- [ ] Build `ProfileSwitcher.tsx` & `profiles.css` using Kami's existing design tokens and iconography (`lucide-react` + `ChiefBit`):
  - **Switcher list** inside `NavigationRail`'s account/profile popover (and accessible via keyboard + Escape): lists every profile with its rendered `ChiefBit` avatar (using that profile's `look`), display name, active checkmark, status indicator (`Running` / `Stopped`), and unread/waiting dot.
  - Quick actions: **Switch** (starts if stopped, navigates to profile's route), **New profile…**, and **Manage profiles**.
  - **Manage Profiles dialog** (modal): create new profile (name input + create & open), inline rename (works on `default` too), per-profile **Start / Stop** toggle, and **Delete** (non-default only, requires typing profile name to confirm permanent removal).
- [ ] Add a subtle **Profile Pill** (Kami color dot + profile name) in `WorkspaceHeader.tsx` and chat header whenever the user has >1 profile, clicking opens the profile switcher — ensuring clear visual distinction between Personal and Work.
- [ ] Wire `App.tsx`:
  - Resolve active `profileId` strictly from the URL (`/p/{profileId}` → `<profileId>`, any unprefixed route → `'default'`). On Desktop cold launch at bare `/`, optionally perform a single explicit `replaceState` redirect to `/p/{lastProfileId}` if saved and still valid.
  - Key `AccountChat` by `key={account.userId + ':' + profileId}` so switching profiles tears down old SSE streams, managers, and caches cleanly.
  - Handle `409 profile_stopped` (inline **Start profile** / **Switch profile** recovery view without signing out) and `404 profile_not_found` (recovery view offering to return to `default`).
  - Keep **Stop Host** clearly labeled as stopping the whole container (all profiles), separate from stopping an individual profile.
- [ ] Add tests in `frontend/tests/profiles.test.ts` covering switching, creating, renaming, stopping, deleting, and multi-profile badge visibility.
- [ ] Commit Task 8 changes cleanly on `main`.

**Verification:** `npm --prefix frontend test && npm --prefix frontend run build`

---

### Task 9: Mobile App Multi-Profile Support

**Files:** `mobile/src/api.ts`, `mobile/src/appMedia.tsx`, `mobile/src/apps/mobile.ts`, `mobile/src/backgroundWork.ts`, `mobile/src/turnNotifier.ts`, `mobile/src/profiles/ProfileSwitcherSheet.tsx`, `mobile/src/WorkspaceSidebar.tsx`, `mobile/src/Me.tsx`, `mobile/App.tsx`, `mobile/tests/profiles.test.ts`

- [ ] Update `Controller` in `mobile/src/api.ts`:
  - Add `profileId` (default `'default'`), include `'X-Kami-Profile': this.profileId` in `headers`, expose `apiPrefix` (`'/v1'` for default, `'/v1/p/' + encodeURIComponent(this.profileId)` for non-default), and add `listProfiles`, `createProfile`, `renameProfile`, `startProfile`, `stopProfile`, `deleteProfile`.
  - Update `connect(welcomeLocale)` to call `/v1/profiles/{id}/start` (when non-default) or `/v1/host/start`, returning `{ mainSessionId }`.
- [ ] Update `mobile/src/appMedia.tsx` and `mobile/src/apps/mobile.ts` (and `<Video>` URLs) to use `api.apiPrefix` and scope cached app files by `account + profileId`.
- [ ] Update `mobile/src/backgroundWork.ts`, `mobile/src/turnNotifier.ts`, and notification tap handling in `mobile/App.tsx` to include `profileId` in notification payloads and switch to the notification's `profileId` before opening its chat (both warm and cold launch).
- [ ] Build `mobile/src/profiles/ProfileSwitcherSheet.tsx` using Kami's existing `Sheet`, `SheetScroll`, `Button`, `Field`, `Hint`, and `ChiefBit` components:
  - Lists all profiles with Kami avatar, name, running/stopped status, and unread/waiting dots (using cached profile list when the Host is stopped).
  - Supports switching, creating, renaming, starting/stopping, and deleting (with `Alert.alert` confirmation for non-default profiles).
- [ ] Wire `ProfileSwitcherSheet` into `WorkspaceSidebar.tsx` (tappable profile header showing active profile name + chevron) and `Me.tsx` (Profiles row), and update `mobile/App.tsx`:
  - Persist `lastProfileId` and cached profile list in `controller-profile.json`.
  - Key workspace subtree & `ChiefStore` by `scopeKey`, cleanly resetting `TranscriptCache`, `TopicsManager`, `AppCache`, `HostConnection`, and `turnNotifier` on switch.
- [ ] Add unit tests in `mobile/tests/profiles.test.ts` for `Controller` profile headers/URLs, profile switching, and warm/cold notification tap routing across profiles.
- [ ] Commit Task 9 changes cleanly on `main`.

**Verification:** `npm --prefix mobile test`

---

### Task 10: Internationalization (All 9 Languages)

**Files:** `frontend/src/i18n/en.json`, `frontend/src/i18n/chinese.ts`, `frontend/src/i18n/zh-TW.json`, `frontend/src/i18n/es.json`, `frontend/src/i18n/ja.json`, `frontend/src/i18n/pt-BR.json`, `frontend/src/i18n/fr.json`, `frontend/src/i18n/de.json`, `frontend/src/i18n/ko.json`, `frontend/src/i18n/mobile-aliases.json`

- [ ] Add complete, natural translations for all new profile UI strings (switcher labels, Personal/Default fallback label, New profile, Manage profiles, Rename, Start profile, Stop profile, Delete profile, Running/Stopped statuses, permanent deletion warning, stopped/missing profile recovery messages, and API error messages) across all 9 locale files and mobile aliases.
- [ ] Run the repository's i18n completeness/consistency check.
- [ ] Commit Task 10 changes cleanly on `main`.

**Verification:** `npm --prefix frontend test` (including i18n check script if present in `scripts/ci.sh`).

---

### Task 11: OpenAPI Spec & Documentation

**Files:** `api/openapi.yaml`, `docs/api.md`, `docs/architecture.md`

- [ ] Document `/v1/profiles`, `/v1/profiles/{id}`, `/v1/profiles/{id}/start`, `/v1/profiles/{id}/stop`, `X-Kami-Profile` header, and `/v1/p/{profileId}/...` URL prefix in `api/openapi.yaml` and `docs/api.md`.
- [ ] Document the multi-profile Host architecture, filesystem layout, Landlock sealing boundaries (and container-level shared OS/kernel caveat), and OAuth callback routing in `docs/architecture.md`.
- [ ] Commit Task 11 changes cleanly on `main`.

**Verification:** Validate `api/openapi.yaml` and run repo doc/lint checks.

---

### Task 12: Full CI & End-to-End Verification

**Files:** `tests/integration/` (add multi-profile Docker Host acceptance test if applicable)

- [ ] Add an integration test under `tests/integration/` (guarded like existing Docker acceptance tests) verifying a real Docker Host container with two profiles (`default` and `work`), confirming Landlock blocks cross-profile shell reads inside the real Linux container and that memory/sessions/apps remain strictly separated across container restart.
- [ ] Run full local CI: `make ci-fast` (and `make ci` with Docker when available), plus `make race` and `make vet`.
- [ ] Commit Task 12 changes cleanly on `main`.

**Verification:** `make race && make vet && make ci-fast` (and `make ci` with Docker).
