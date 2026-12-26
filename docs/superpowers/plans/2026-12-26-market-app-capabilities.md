# Capability-Based Permissions for Marketplace Apps Implementation Plan

**Goal:** Replace the binary `market == true` refusal gates on `app.ask`, scheduled jobs, connected data sources (`kami.tools`), and LAN/custom `app.fetch` origins with per-app owner-controlled capability grants editable in Web and Mobile.
**Architecture:** Store per-app grants in a new `app_grants` SQLite table in `apps.sqlite`, expose `GET/PUT /v1/apps/{id}/grants` behind existing Host authentication, thread those grants into `FetchService`, `AskService`, `JobService`, and scoped connector/MCP tool provisioning on the Host, and surface compact owner controls in the existing Web and Mobile app action menus.
**Tech Stack:** Go (`internal/apps`, `internal/host`, `internal/connectors`, `internal/mcpclient`), SQLite (`modernc.org/sqlite`), React/TypeScript (`frontend/src/apps`), React Native/Expo (`mobile/src/apps`).
**Current Milestone:** End-to-end owner-controlled capability grants for installed App Market apps (AI, background jobs, extra/LAN network origins, and scoped connected accounts) with zero regressions for user-built apps.
**Spec:** [docs/apps.md](../../apps.md), [docs/kami-apps-plan.md](../../kami-apps-plan.md)

---

## Design Principles (`no-refusals` Applied)

1. **Zero new friction on user-built ("own") apps:** Own apps keep their exact existing behavior. No new permission prompts, toggles, or gates are added for apps the owner built with Kami.
2. **Safe zero-ambient defaults for market apps, with opt-in grants:** A newly installed App Market app starts with `allowAsk=false`, `allowJobs=false`, `networkOrigins=[]`, `connections=[]`, `allowConnectionWrites=false`. It never receives silent access to other apps' `records.sqlite`, private chats, Host files, memory, session search, channels, plugins, or unapproved accounts.
3. **Real security boundaries kept; slop guardrails cut:**
   - **Kept:** Cross-app isolation, Host/container/loopback/cloud-metadata SSRF blocking in `FetchService.checkIP`, strict per-hop DNS-rebinding protection (public `kami.json` origins cannot resolve to LAN IPs; only owner-approved `networkOrigins` may reach LAN IPs), `executor.Access` sandboxing of job processes, strict MCP server filtering for market scopes, and owner approval in chat (`AskFirst: true`, held via `approvals`) for writes to granted connections.
   - **Cut (no slop):**
     - No hardcoded daily token/call refusal caps on `app.ask` (when enabled, calls log into the existing `ask_usage` table shown in `ModelUse`, and the owner can toggle AI off anytime).
     - No fail-closed manifest ceremony (grants never fail because `kami.json` omitted a hint, and unknown/deleted connection IDs in `grants.Connections` degrade silently).
     - No separate browser-SDK `app.tools` RPC in this milestone (`kami.tools` stays in the existing job runtime so pages remain offline-first and zero native iOS/Android WebView bridge changes are required).

---

## Verified Codebase Invariants

- `apps.sqlite` enables `PRAGMA foreign_keys=ON` on open (`internal/apps/store.go:111`), so `ON DELETE CASCADE` on `app_grants` cleans up rows automatically when an app is deleted.
- `exactOrigin` (`internal/apps/network_settings.go:42`) normalizes through `fetchOrigin(u)`, matching `FetchService`'s origin comparison (lowercased host, default ports `:80`/`:443` stripped).
- `FetchService.execute` (`internal/apps/fetch.go:205`) constructs a fresh per-call `http.Transport` with `DisableKeepAlives: true` and handles redirect hops sequentially via `CheckRedirect: ErrUseLastResponse`. No connections are pooled across calls or apps.
- `connectors.Service` registers `SignIn` (MCP) connections with `mcpclient.Manager` under `c.ID` (`internal/connectors/service.go:291`), and `GET /v1/connectors` returns `c.ID` for both API and `SignIn` connections (`internal/connectors/http.go:53`).
- `connectors.Service.Guard` (`internal/connectors/held.go:189`) calls `permit(c, scope, false)` for non-read-only `SignIn` tools, which already rejects writes when `scope.ReadOnly` is `true` (`internal/connectors/tool.go:484`).
- When `scope.Origin.Chat != ""` (here `apps.ChatOf(appID)` from `internal/apps/chat.go:17`) and `Approvals != nil`, `connectors.Service.holds(scope)` is `true` (`internal/connectors/held.go:48`): mutating API and `SignIn` calls immediately persist an approval card in `approvals` and return `approvals.WaitText` without blocking the job. When the owner approves later—even after the job process exits—`approvals` executes `sendHeld` or `callHeld` directly on `connectors.Service`.

---

## File Map

| Action | File | Responsibility |
| --- | --- | --- |
| Modify | `internal/apps/schema.go` | Add `app_grants` table (`ON DELETE CASCADE` on `apps(id)`). |
| Modify | `internal/apps/store.go` | Add `Market bool` (`json:"market,omitempty"`) on `App`, join `market_apps` in `selectApps`, add pure in-memory `LegacyMarket func(id string) bool` and `OnGrantsChanged func()` callbacks on `Store`. |
| Create | `internal/apps/grants.go` | `Grants` and `GrantsView` structs (with camelCase JSON tags), `Store.Grants`, `Store.GrantsView`, `Store.SaveGrants`, manifest `hasJobs` helper, and `GET/PUT /v1/apps/{id}/grants` routes. |
| Create | `internal/apps/grants_test.go` | Unit + HTTP tests for default grants, persistence, origin validation/normalization, cascade delete, `OnGrantsChanged`, and `App.Market` JSON serialization. |
| Modify | `internal/apps/http.go` | Wire `s.grantRoutes(mux)` into `Store.Handler()`. |
| Modify | `internal/apps/fetch.go` | Add `GrantedOrigins []string` to `FetchApp`; carry a per-`execute` local `allowPrivate bool` updated on each redirect hop from `checkURL` and read by `execute`'s per-call `dial` closure. |
| Modify | `internal/apps/fetch_network.go` | Change `checkURL` to return `(allowPrivate bool, err error)` and `checkIP` to accept `allowPrivate bool` so only owner-approved `GrantedOrigins` may reach LAN IPs while still blocking loopback, cloud metadata, Host IPs, and container networks. |
| Modify | `internal/apps/fetch_test.go` | Add tests for granted LAN origins, public `kami.json` origins still blocked from LAN (including redirects and concurrent requests), and metadata/Host/container IPs staying blocked even when granted. |
| Modify | `internal/apps/ask.go` | Replace `Market` in `AskOptions` with `Allow func(context.Context, string) (bool, error)`. |
| Modify | `internal/apps/ask_test.go` | Update callers and test market apps refused by default and allowed (recording `ask_usage`) once granted. |
| Modify | `internal/apps/jobs.go` | Replace `Market` in `JobOptions` with `Allow func(context.Context, string) (bool, error)`; add `JobService.Replan()`; cancel any running job whose app is deleted or no longer allowed. |
| Modify | `internal/apps/jobs_store.go` | Rename `planJobs` parameter from `market bool` to `allowed bool`. |
| Modify | `internal/apps/jobs_test.go` | Update callers and test market app jobs dormant by default, starting immediately on grant + `Replan()`, and cancelled + unplanned on revoke. |
| Modify | `internal/host/app_fetch.go` | Populate `FetchApp.GrantedOrigins` from `store.Grants(ctx, id)` for market apps. |
| Modify | `internal/host/app_ask.go` | Set `AskOptions.Allow` to `!market || grants.AllowAsk`. |
| Modify | `internal/host/app_jobs.go` | Set `JobOptions.Allow` to `!market || grants.AllowJobs`; scope `kamiTools` for market apps to granted connectors + filtered MCP `SignIn` servers; cache and close per-job MCP scopes on run exit. |
| Modify | `internal/host/host.go` | Wire `appStore.LegacyMarket`, `appStore.OnGrantsChanged = jobs.Replan`, and pass `account`, `connectorService`, and `mcpManager` into `jobHost`. |
| Modify | `internal/mcpclient/scope.go` | Add `NewFilteredGuardedScope(allowServer func(string) bool, guard Guard)` that exposes only tools and MCP resource operations for allowed servers and rejects ungranted servers in both tool execution and resource calls. |
| Modify | `internal/mcpclient/held_test.go` | Test filtered MCP scope hides ungranted servers, rejects ungranted tool/resource calls, and reacts to live revocation via `allowServer`. |
| Modify | `internal/connectors/held_test.go` | Add focused test confirming `Service.Guard(scope)` rejects non-read-only `SignIn` tool calls when `scope.ReadOnly` is `true` and holds them when `ReadOnly` is `false` and `AskFirst` is `true`. |
| Create | `internal/host/app_grants_test.go` | Host integration tests for market app `fetch`, `ask`, `jobs`, scoped `kami.tools` (API and `SignIn` MCP connectors, read-only vs. held write approved after job exit, isolation from memory/history/channels/other apps), and zero regressions for own apps. |
| Create | `frontend/src/apps/grants.ts` | Shared TypeScript client (`appGrants`, `saveAppGrants`, `listAppConnectors`) and localized copy for all 9 locales. |
| Create | `frontend/src/apps/AppPermissions.tsx` | Web owner menu section for market app grants. |
| Modify | `frontend/src/apps/bridge.ts` | Add optional `market?: boolean` to `AppRow`. |
| Modify | `frontend/src/apps/Apps.tsx` | Mount `<AppPermissions>` in open-app and row menus when `app.market` is true. |
| Create | `mobile/src/apps/AppPermissions.tsx` | React Native owner menu section using shared `frontend/src/apps/grants.ts`. |
| Modify | `mobile/src/AppActionsSheet.tsx` | Mount `<AppPermissions>` when `live.market` is true. |
| Modify | `docs/apps.md` & `internal/host/skills/app-builder/references/platform.md` | Document opt-in grants for marketplace apps. |

---

## Tasks

### Task 1: Persist Per-App Grants and Expose `/v1/apps/{id}/grants`

**Files:** `internal/apps/schema.go`, `internal/apps/store.go`, `internal/apps/grants.go`, `internal/apps/http.go`, `internal/apps/grants_test.go`

- [ ] Add `app_grants` table in `internal/apps/schema.go`:
  ```sql
  CREATE TABLE IF NOT EXISTS app_grants(
    app_id TEXT PRIMARY KEY REFERENCES apps(id) ON DELETE CASCADE,
    allow_ask INTEGER NOT NULL DEFAULT 0,
    allow_jobs INTEGER NOT NULL DEFAULT 0,
    network_origins TEXT NOT NULL DEFAULT '[]',
    connections TEXT NOT NULL DEFAULT '[]',
    allow_connection_writes INTEGER NOT NULL DEFAULT 0
  );
  ```
- [ ] Update `internal/apps/store.go`:
  - Add `Market bool` (`json:"market,omitempty"`) to `App`.
  - Add `LegacyMarket func(id string) bool` (pure in-memory lookup against `accountsettings.Data.Apps`, never calling `Store.Get` to prevent recursion and N+1 queries) and `OnGrantsChanged func()` callbacks on `Store`.
  - Update `selectApps` to `LEFT JOIN market_apps m ON m.app_id=a.id` and scan `m.app_id IS NOT NULL` into `v.Market`, then set `v.Market = v.Market || (s.LegacyMarket != nil && s.LegacyMarket(v.ID))` inside `scan` (cannot fail `List` or recurse).
- [ ] Create `internal/apps/grants.go`:
  - Define structs with explicit JSON tags:
    ```go
    type Grants struct {
        AllowAsk              bool     `json:"allowAsk"`
        AllowJobs             bool     `json:"allowJobs"`
        NetworkOrigins        []string `json:"networkOrigins"`
        Connections           []string `json:"connections"`
        AllowConnectionWrites bool     `json:"allowConnectionWrites"`
    }
    type GrantsView struct {
        Market          bool     `json:"market"`
        DeclaredNetwork []string `json:"declaredNetwork"`
        HasJobs         bool     `json:"hasJobs"`
        Grants
    }
    ```
  - Implement `Store.Grants(ctx, id) (Grants, error)`: verifies app exists, returns default zero-value `Grants` (with empty non-nil slices `[]string{}`) when no row exists in `app_grants`.
  - Implement `Store.GrantsView(ctx, id) (GrantsView, error)`: combines `app.Market`, `NetworkAddresses(ctx, id)`, a lightweight manifest check `hasJobs(id)` (non-fatal if `kami.json` is absent or malformed), and `Store.Grants(ctx, id)`.
  - Implement `Store.SaveGrants(ctx, id, Grants) (GrantsView, error)`: verifies app exists, validates and normalizes every entry in `NetworkOrigins` with `exactOrigin` (rejecting paths/queries/invalid schemes with `ErrInvalid`), trims/deduplicates `NetworkOrigins` and `Connections`, upserts into `app_grants`, invokes `s.OnGrantsChanged()` if non-nil (without emitting a noisy `apps.changed` SSE frame to clients), and returns `GrantsView`.
  - Implement `Store.grantRoutes(mux)`: `GET /v1/apps/{id}/grants` and `PUT /v1/apps/{id}/grants` (owner-client routes; not exposed on the page bridge).
- [ ] Register `s.grantRoutes(mux)` in `Store.Handler()` (`internal/apps/http.go`).
- [ ] Write TDD tests in `internal/apps/grants_test.go` covering defaults, save/reload round-trip, origin normalization (case and default ports `:80`/`:443`) and invalid-origin rejection, cascade delete cleanup, `OnGrantsChanged` firing without emitting `apps.changed`, and `App.Market` JSON (`omitempty` on own apps, `true` on market apps).

**Verification:** `go test -race ./internal/apps -run TestGrants`

---

### Task 2: Wire Grants into `FetchService`, `AskService`, `JobService`, and Host

**Files:** `internal/apps/fetch.go`, `internal/apps/fetch_network.go`, `internal/apps/fetch_test.go`, `internal/apps/ask.go`, `internal/apps/ask_test.go`, `internal/apps/jobs.go`, `internal/apps/jobs_store.go`, `internal/apps/jobs_test.go`, `internal/host/app_fetch.go`, `internal/host/app_ask.go`, `internal/host/app_jobs.go`, `internal/host/host.go`

- [ ] **Fetch (`internal/apps/fetch.go`, `internal/apps/fetch_network.go`):**
  - Add `GrantedOrigins []string` to `FetchApp`.
  - Update `checkURL(app FetchApp, u *url.URL) (allowPrivate bool, err error)`:
    - If `!app.Market`: validate literal IP with `checkIP(app, addr, true)` and return `(true, nil)`.
    - If `app.Market`: check if `fetchOrigin(u)` matches any normalized origin in `app.GrantedOrigins`. If matched, validate literal IP with `checkIP(app, addr, true)` and return `(true, nil)`.
    - Otherwise check `app.Addresses` (`kami.json` prefix match, unchanged), validate literal IP with `checkIP(app, addr, false)`, and return `(false, nil)`.
  - Update `checkIP(app FetchApp, address netip.Addr, allowPrivate bool) error`:
    - Enforce `if app.Market && !allowPrivate && !publicnet.IsPublicIP(address) { return ErrFetchAddress }`.
    - Keep loopback, unspecified, multicast, cloud metadata IPs, `hostIPs`, `options.HostIPs`, and `options.ContainerNetworks` unconditionally blocked regardless of `allowPrivate`.
  - In `FetchService.execute` (which already allocates a fresh per-call `http.Transport` with `DisableKeepAlives: true` and runs redirect hops sequentially in its `for` loop): keep a local `allowPrivate := false` variable inside `execute`, set `allowPrivate, err = s.checkURL(app, u)` before each `client.Do(request)`, and pass `allowPrivate` into `s.dial(ctx, app, allowPrivate, network, target)` from `execute`'s local `dial` closure.
- [ ] **Ask (`internal/apps/ask.go`):**
  - Replace `Market` in `AskOptions` with `Allow func(context.Context, string) (bool, error)`.
  - In `AskService.Ask`, refuse with `ErrAskRefused` when `Allow` returns `false`.
- [ ] **Jobs (`internal/apps/jobs.go`, `internal/apps/jobs_store.go`):**
  - Replace `Market` in `JobOptions` with `Allow func(context.Context, string) (bool, error)`.
  - Add `JobService.Replan()` that wakes the scheduler loop (`s.wake`, respecting `clock.Hold()`).
  - In `JobService.plan(ctx)`: call `s.options.Allow(ctx, app.ID)`, pass `allowed` into `s.store.planJobs(ctx, app.ID, allowed, clock.Now())`, and cancel `s.running[id]` for any app that is either deleted or has `!allowed`.
  - Update `planJobs(ctx, id, allowed, at)` in `jobs_store.go` to schedule `publishedJobs` when `allowed` is `true` and clear rows when `allowed` is `false`.
- [ ] **Keep `main` buildable immediately (`internal/host/app_fetch.go`, `app_ask.go`, `app_jobs.go`, `host.go`):**
  - `host.go`: set `appStore.LegacyMarket` (in-memory check over `account.Snapshot().Apps`), wire `appStore.OnGrantsChanged = jobs.Replan`.
  - `app_fetch.go`: when `app.Market` is true, read `store.Grants(ctx, id)` and set `app.GrantedOrigins = grants.NetworkOrigins`.
  - `app_ask.go`: set `Allow` to return `!market || grants.AllowAsk`.
  - `app_jobs.go`: set `Allow` to return `!market || grants.AllowJobs`.
- [ ] Update and expand tests in `fetch_test.go`, `ask_test.go`, and `jobs_test.go`:
  - Fetch: granted LAN origin succeeds; concurrent requests to a granted LAN origin and a public `kami.json` origin resolving to LAN keep the public request blocked; redirect from granted origin to disallowed origin fails; cloud metadata and container network IPs fail even if explicitly granted.
  - Ask: market app refused when `Allow` is false, succeeds and increments `ask_usage` when `Allow` is true.
  - Jobs: market app jobs stay dormant when `Allow` is false, start immediately when `Allow` flips to true + `Replan()`, and an in-flight job is cancelled and rows removed when `Allow` flips back to false + `Replan()`.

**Verification:** `go build ./... && go test -race ./internal/apps ./internal/host`

---

### Task 3: Scope Connector and MCP Tools for Market App Jobs

**Files:** `internal/mcpclient/scope.go`, `internal/mcpclient/held_test.go`, `internal/connectors/held_test.go`, `internal/host/app_jobs.go`, `internal/host/host.go`, `internal/host/app_grants_test.go`

- [ ] **Filtered MCP scope (`internal/mcpclient/scope.go`):**
  - Leave `connectors.Service.Guard` untouched so existing callers (channels, own apps, user-configured MCP servers) have zero behavior change.
  - Add an optional `allowServer func(string) bool` field on `mcpclient.Scope` and constructor `NewFilteredGuardedScope(allowServer func(string) bool, guard Guard) *Scope`:
    - When `s.allowServer != nil`, `Scope.Tools` only includes `views` where `s.allowServer(view.name)` is true, wraps `guard` to reject calls if `!s.allowServer(server)` (handling live revocation mid-run without rebuilding the scope), and passes `s.allowServer` to `resourceTool` so `list_mcp_resources`, `list_mcp_resource_templates`, and `read_mcp_resource` filter out / reject ungranted servers.
    - Omit `resourceTool`s completely when zero allowed views match.
  - Add unit tests in `internal/mcpclient/held_test.go` verifying ungranted servers are hidden from `Tools`, ungranted tool calls and resource reads are rejected, and revoking a server mid-session via `allowServer` blocks subsequent calls.
  - Add a unit test in `internal/connectors/held_test.go` verifying `Service.Guard(scope)` rejects non-read-only `SignIn` tool calls when `scope.ReadOnly` is `true` and holds them via `approvals` when `ReadOnly` is `false`, `AskFirst` is `true`, and `Origin.Chat` is set.
- [ ] **Market-app tool scoping on Host (`internal/host/app_jobs.go`, `internal/host/host.go`):**
  - Pass `account`, `connectors: connectorService`, and `mcp: mcpManager` into `jobHost` in `host.go`.
  - Add a mutex-protected `mcpScopes map[string]*mcpclient.Scope` on `appJobs`, and close/delete `job.Session` in a `defer` inside `appJobs.run` after the process exits.
  - In `appJobs.kamiTools(ctx, job)`:
    - If `!market`: keep exact existing own-app path unchanged.
    - If `market`: load `grants, err := j.store.Grants(ctx, job.App)`. If `len(grants.Connections) == 0`, return `nil, nil`.
    - Build:
      ```go
      scope := connectors.Scope{
          All:         false,
          Connections: grants.Connections,
          ReadOnly:    !grants.AllowConnectionWrites,
          Unattended:  true,
          AskFirst:    true,
          Origin:      approvals.Origin{Chat: apps.ChatOf(job.App), Task: "app-" + job.App},
          Workspace:   job.Temporary,
      }
      ```
    - Collect `j.connectors.Tools(scope)` (API/OAuth/Token connections in `grants.Connections`).
    - If `j.mcp != nil`, get-or-create the session's `j.mcp.NewFilteredGuardedScope(allowServer, j.mcp.Guard(scope.Origin, j.connectors.Guard(scope)))` where `allowServer` checks current `j.store.Grants(ctx, job.App)` for `slices.Contains(current.Connections, server)` and append its `Tools(ctx, job.Session)` (exposing granted `SignIn` MCP servers registered under `c.ID`).
    - Never expose `memory`, `session_search`, `channels`, `plugins`, `schedule`, `web_search`, `web_fetch`, `app`, or `show_app` to market apps.
- [ ] Add Host integration tests in `internal/host/app_grants_test.go`:
  - Market app with default grants is refused on `ask`, runs no jobs, cannot reach LAN, and sees zero tools.
  - Granting `allowAsk` enables `POST /v1/apps/{id}/ask`; revoking refuses again.
  - Granting `networkOrigins` enables `POST /v1/apps/{id}/fetch` to that origin while keeping ungranted origins and metadata IPs blocked.
  - Granting `allowJobs` + one connection ID exposes only that connection's tools (for both API and `SignIn` MCP connectors), hides other connections and owner tools (`memory`, `session_search`, `app`, etc.), rejects writes when `allowConnectionWrites` is `false`, and holds writes in `approvals` under `apps.ChatOf(app.ID)` when `allowConnectionWrites` is `true` — verifying approval succeeds even after the job process exits and its MCP scope closes.
  - Own apps retain full existing behavior without any `app_grants` row.

**Verification:** `go test -race ./internal/connectors ./internal/mcpclient ./internal/host`

---

### Task 4: Web and Mobile Owner Permission Controls

**Files:** `frontend/src/apps/grants.ts`, `frontend/src/apps/AppPermissions.tsx`, `frontend/src/apps/bridge.ts`, `frontend/src/apps/Apps.tsx`, `mobile/src/apps/AppPermissions.tsx`, `mobile/src/AppActionsSheet.tsx`

- [ ] Add `market?: boolean` to `AppRow` in `frontend/src/apps/bridge.ts`.
- [ ] Create `frontend/src/apps/grants.ts` following `frontend/src/apps/fetchPermissions.ts`:
  - Types: `AppGrants`, `AppGrantsView`, `ConnectorSummary` (`id`, `name`, `service`, `account?`).
  - API helpers: `appGrants(request, appId)`, `saveAppGrants(request, appId, grants)`, `listAppConnectors(request)` (calls `GET /v1/connectors`, gracefully returning `[]` if unavailable so the rest of the panel stays usable).
  - Localized copy dictionary covering all 9 locales (`en`, `zh-CN`, `zh-TW`, `es`, `ja`, `pt-BR`, `fr`, `de`, `ko`).
- [ ] Create `frontend/src/apps/AppPermissions.tsx` (matching the compact expandable menu pattern of `StoredKeyPermissions.tsx`, `JobRuns.tsx`, and `ModelUse.tsx`):
  - Expandable `"Permissions"` button in the app's `"…"` menu.
  - Controls (auto-saving via `PUT /v1/apps/{id}/grants`, disabling controls while saving, showing inline error alert on failure):
    - Checkbox: **Allow AI (`app.ask`)**
    - Checkbox: **Allow background jobs** (with muted note when `hasJobs` is false)
    - **Network access:** read-only list of `declaredNetwork` origins from `kami.json` (if any), plus owner-added `networkOrigins` with a Remove button and a compact origin input + Add button (placeholder `http://192.168.1.50:8123`).
    - **Connected accounts:** checkbox per connection from `GET /v1/connectors` (`name` + `service`/`account`), plus a separate checkbox **"Allow changes (asks in chat first)"** (`allowConnectionWrites`, disabled when no connections are checked).
- [ ] Mount `<AppPermissions>` in `frontend/src/apps/Apps.tsx` (both open-app and row menus) when `app.market` is true, next to `<FetchPermissions>`.
- [ ] Create `mobile/src/apps/AppPermissions.tsx` matching `mobile/src/apps/StoredKeyPermissions.tsx` (`Pressable`, `Switch`, `TextInput`, `Hint`, `useAppCache`, `useLocale`) and mount it in `mobile/src/AppActionsSheet.tsx` when `live.market` is true.

**Verification:**
- `npm --prefix frontend test`
- `npm --prefix frontend run build`
- `npm --prefix mobile run typecheck`
- `npm --prefix mobile test`

---

### Task 5: Update Documentation and Run Full Verification

**Files:** `docs/apps.md`, `internal/host/skills/app-builder/references/platform.md`

- [ ] Update `docs/apps.md` capability matrix and isolation section to reflect opt-in per-app grants (`allowAsk`, `allowJobs`, `networkOrigins`, `connections`, `allowConnectionWrites`) instead of permanent market bans.
- [ ] Update `internal/host/skills/app-builder/references/platform.md` ("Live information" section) so app authors know market apps start with restricted defaults and can use `app.ask`, jobs, `kami.tools`, and extra/LAN origins once granted by the owner.
- [ ] Run local verification: `make ci-fast`.

**Verification:** `make ci-fast` exits 0; review `git diff`.
