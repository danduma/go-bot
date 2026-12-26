# Configuration

The [Quickstart installer](../README.md#quickstart) downloads the same Compose,
`.env.example` and `configs/default.yaml` used in the repository, creates only
`.env`, and pulls the images. Start with `docker compose up -d`.

In a source checkout, run `./scripts/start.sh --init-env` to create `.env` for Docker and
`.env.eci` for ECI from [.env.example](../.env.example). Use
`--docker-env-file PATH` and `--eci-env-file PATH` to customize the output
paths. Initialization leaves existing files in place.

Startup defaults to `.env`, and `buildeci.sh` defaults to `.env.eci`. Both
accept `--env-file PATH` and require the selected file to exist. The launcher
applies explicitly set shared deployment variables, validates the runtime
configuration, and forwards the overrides only to that process. Neither loading
nor validating configuration writes overrides back to the profile.
Compose mounts the profile into Controller. Controller connects to Redis over
the internal Compose network at `redis:6379`. Compose publishes Controller on
port 8080 on the Docker host's network interfaces, and Redis on
`127.0.0.1:6379` for programs on the Docker host itself.
The source launcher runs configuration tools in the existing local Controller
image. It never pulls or builds images and is independent of install.sh.
Controller also validates configuration on `serve`, so starting Compose directly
does not skip checks. `controller check` validates
the profile offline. `controller doctor` also performs a read-only runtime
preflight. In ECI mode, `check` validates the cache ID format and `doctor`
queries Alibaba Cloud for a usable cache. `buildeci` validates its own
image-cache inputs before an ECI cache ID exists.

Use one literal `KEY=value` per line. Blank lines and full-line comments are
allowed. Values can contain spaces, `#`, `$` and `=`. Private profiles use
mode 0600. Git and Docker exclude `.env`, `.env.*`, `*.env` and `*.env.*`
files, except for the root `.env.example` template. For other names, keep
private profiles outside the checkout or under the ignored `.local/` directory.
Create the directory first if passing a new path to `--init-env`.

Compose mounts only the selected env file read-only at `/config/deployment.env`,
and mounts `configs/default.yaml` read-only at `/runtime.yaml`. The repository or
installation directory is not mounted into Controller. Missing files fail startup.
Controller reads the original profile directly; Compose does not pass the entire
profile as container environment variables. `REDIS_ADDR` and `CONTROLLER_CONTAINER`
are fixed container wiring. Compose's automatic `.env` interpolation is not used
to reconstruct application secrets.

Configuration precedence is built-in defaults, tuning/profile files, then explicit
process deployment variables. Overrides affect only the current process. They do
not rewrite the profile, change its permissions or clear saved values. An explicit
empty override clears the effective value in memory. Account model and search
settings remain managed through the UI.

For ordinary Compose deployments, edit `.env` and recreate Controller to apply
changes. Use a Compose override to explicitly supply container environment values.
The repository `start.sh` forwards explicitly set shell values for that launch,
using a temporary Compose override that contains variable names only and is deleted
on exit. The installer prepares files and images; it does not persist shell
configuration. `buildeci` saving a successfully created `ECI_IMAGE_CACHE_ID` remains
an explicit preparation operation, separate from startup.

## Runtime, storage and entry

| Variable | Meaning | Default or requirement |
|---|---|---|
| `HARNESS_RUNTIME` | Runtime provider | `docker` or `eci`, default `docker` |
| `HOST_IMAGE` | Host image reference | `ghcr.io/danduma/kami-host:latest`; Docker requires it locally. ECI cache creation and instance startup pass this same reference |
| `HARNESS_STORAGE` | Host filesystem | `container` by default. Docker automatically mounts an account volume. ECI uses the instance filesystem or can be set to `nas` |
| `NAS_MOUNT_TARGET` | Existing NAS mount target | Required for ECI with `nas` |
| `CONTROLLER_LISTEN` | Loopback address for a native Controller | `127.0.0.1:8080` |
| `ECI_REGION` | Alibaba region | `cn-hangzhou` |
| `ECI_VSWITCH_ID` | Existing vSwitch ID | Required for ECI |
| `ECI_SECURITY_GROUP_ID` | Existing security group ID | Required for ECI |
| `ECI_IMAGE_CACHE_ID` | Ready image cache ID | Required for ECI startup |

NAS uses the account-specific `/kami/<userId>`
subdirectory. The mount target is the deployment-specific input.

An HTTPS gateway handles TLS and forwards to the Controller's HTTP listener. Preserve the original `Host`, `Cookie`, `Authorization` and `X-User-ID` headers, set `X-Forwarded-Proto` to `https` for HTTPS requests so that the session cookie is marked secure, and forward SSE without buffering. Controller compares the page's origin with the request `Host` or `X-Forwarded-Host`; see [Browser origins](#browser-origins). Tailscale Serve supplies the host and scheme automatically. Restrict access at the gateway or through your private network.

Schedule uses the upstream defaults of 30 days and 200 records per task for
delivery history, and 60 seconds between deliveries. The optional tuning YAML
fields `schedule.delivery_history_days`, `schedule.delivery_history_records`
and `schedule.new_session_interval_seconds` change history retention and the
minimum interval for tasks that create a new session on every delivery.
Apply tuning when creating or replacing the Host.

## Model, search and image generation

Add one or more OpenAI Responses or Anthropic Messages compatible endpoints in Model settings.
Each endpoint has its own API key and ordered model IDs. New sessions use the
first model of the default endpoint. An individual session can switch models
during the lifetime of its Host. Coding agents have
their own accounts and models; see [agents](agents.md).
The Host uses a 1,000,000-token context budget.

In **Settings → AI → Web search**, save a key for DeepSeek, Zhipu, Doubao, Tavily, Brave, Firecrawl or SpecStream,
then choose **Use provider** on your preferred service. Keenable needs no key. Chat and page fetching
work without a search key. For image generation, install and enable **Gemini API CLI**
in the plugin market and configure its API key in **Accounts and authorization**.
The built-in image-generation tool and settings UI are currently disabled; their
implementations and saved settings remain available for future integration.
See the [provider guide](providers.md) for account and key requirements.

### Proactive assistance

Proactive assistance is off by default for new accounts and accounts without a
saved preference. Enable it in **Settings → Assistant → Proactive assistance** on the Web,
or **Me → Proactive assistance** on mobile. Enabling requires a usable model
configuration; otherwise the switch stays off and the client offers to open
model settings. This configuration check does not call the model service.
The Web also displays the next background progress time and current status;
mobile shows those diagnostic details only in Debug builds. Release builds keep
the switch and actionable configuration/error messages. No new
deployment environment variable or extra model profile is needed. This feature
uses the main chat's valid model selection, or the account default if the main
chat has no selection yet. A broken explicit selection waits for correction.
Model and connected-service calls can consume the user's API credits.

Host manages an independent persistent background personal Agent using the existing
Go AgentLoop. It can research opportunities, advance work, and maintain Apps and
other content. It finishes normally; ordinary output stays in its own history.
`message_owner` delivers a message through the durable inbox of a topic's chat or the main
chat. An important message in a topic also gets one line in the main chat. Before it is
sent, the connected accounts that the run used are read again, and the Agent gets what is
new instead of sending. No message joins a chat while an answer is being written there, and one
that is not important also waits until two minutes after the user's last exchange. `stay_quiet` records what it looked at and left out. `background_progress` creates, lists, updates, or cancels multiple future
arrangements for this same Agent. Each has a time and a purpose, and tool changes
persist even if later work fails. A successful run retires its due arrangements
unless rescheduled. With no arrangements it waits for external information.

The main chat can have duties, such as a morning message, as topics do. Their notes are in
`me/duties/` of the memory folder. They need no background work to be on. When one is due, it
waits for the same pause, the connected accounts are read again, and the turn gets the
preferences of every topic, so a muted subject stays out. With nothing left to say it ends
without a message. In the first week, the background Agent also gets a list of what the user has not
used yet, for at most one tip a day; there is none with fewer check-ins.

An account that nobody has used gets one phone notice, in the language of its welcome, 24 hours
after its main chat was made. No model is called and background work need not be on. An account
counts as used once its owner wrote in any chat or connected an account or a messaging service.
With fewer check-ins there is no notice. This is decided once, and saved in `board.json`. A Host that
was off at that time decides at its next start; while the Host is off, no notice can be fetched.
Only the Android app announces notices while it is closed. The web and desktop show the same text in
the main chat, in the language of the app and in place of the greeting, with the first actions below
it. They look when the empty main chat is opened or returned to. The greeting is back once the account
is used or fewer check-ins are chosen.

New dialogue, memory and authorization changes use a 10-minute quiet window and a
30-minute minimum interval from the latest run. Plugin events and AI-arranged
progress bypass these gates. A successful collection consumes earlier change markers;
later changes remain pending. Turning the service off and back on requests an
immediate run. Repeated synchronization does not trigger a turn; normal Host restart
restores the existing Session and arrangements.

Once a day, at 4:00 in the Host's time zone, the Host marks commitments that are over as done and
looks whether notes in the memory folder have changed since the last upkeep. Only then does the
background Agent get a run that files loose notes, merges duplicates, shortens `me/core.md` and
rewrites the `topic.md` of changed topics. In that run the `memory` tool refuses a save that would drop
a fact, and a merged note keeps the sources of both. A Host that was off at that hour catches up once.

The Host stores private scheduling state in
`/root/harness/.dsh/storages/proactive.json`; work lives in its ordinary v4 Session
journal. Its internal preset excludes the journal from public chat lists and session
search. Existing nextCheck values migrate into progress arrangements, and pending
legacy notifications retain their original delivery IDs. New messages use the main
chat journal directly, with no separate message store. Stopping the Host stops work;
Controller does not start a Host just because an arrangement is due. Disabling
assistance leaves user Schedules and published replies intact. See
[background personal Agent](proactive-discovery-plan.zh-CN.md) for details.

## Credentials

| Variable | Scope |
|---|---|
| `ALIBABA_CLOUD_ACCESS_KEY_ID` | Controller and buildeci, required for ECI |
| `ALIBABA_CLOUD_ACCESS_KEY_SECRET` | Controller and buildeci, required for ECI. The same pair is used with optional NAS |

`buildeci` passes the public `HOST_IMAGE` reference to Alibaba Cloud ECI without
registry credentials. It creates a cloud image cache, not a local image build or
registry push. Project image publication is a separate maintainer script;
its registry login is not a deployment credential.
When creating an ECI Host, Controller passes `HOST_IMAGE` and `ECI_IMAGE_CACHE_ID`
directly, without querying the cache to discover its image. Rebuild the cache and
update its ID when changing the image version. The explicit `doctor` command can
still inspect cache readiness as a diagnostic.
The template defaults to `latest`. A ready cache retains the image it was made
from even if that tag later moves. Use a new `buildeci --operation` name for an
intentional cache refresh; repeating the same operation resumes the old request.

### Browser origins

Browser pages can use `/v1` when they are served from the Controller's own
address, or from a loopback address while the Controller is also opened through
one. To let a web page on another address use the API, list its origin in the
deployment profile or in the Controller's process environment, then restart
Controller:

```dotenv
CONTROLLER_ALLOWED_ORIGINS=https://app.example.com,http://192.168.1.20:3000
```

Requests without an `Origin` header, such as those from mobile apps and command
line tools, need no entry. Published App files and App uploads can be read
from any page, because Apps run in sandboxed frames.

### Redis account storage

Each account has one Redis Hash at `user:<userId>` with no expiration.

| Hash field | Format | Contents |
| --- | --- | --- |
| `desiredState` | String | `stopped` or `running` |
| `hostId` | String | Current Host instance ID |
| `hostToken` | String | Internal credential used by Controller to call the Host |
| `hostEndpoint` | String | Ready Host URL including its port |
| `clients` | JSON | Native device groups by type/platform/name, lastSeenAt and per-SSE connection leases; Controller computes status from unexpired leases. Web history is removed on device reads or updates. |

Host instance fields can be empty. Compose persists Redis in a named volume.
Protect that volume and its backups as credentials, because it holds the Host
tokens.

### Host account storage

The Host keeps the account's settings with its other data, in the `.dsh`
directory of the account volume, NAS directory or instance storage:

| File | Contents |
| --- | --- |
| `.dsh/storages/account.json` | Profile, main chat ID, model endpoints and per-session selections, web search and image providers, plugin selections, installed Apps and the proactive preference |
| `.dsh/.credentials.yaml` | API keys, OAuth tokens and other service secrets |

Back up both files with the account's data. `controller migrate-user-settings`
moves settings that an older version stored in Redis into these files.

Controller supplies `HOST_ACCOUNT_ID`, `HOST_ID`, `HOST_API_TOKEN` and
`HOST_DATA_MOUNTED` when it starts the Host. The Host reads its settings from the
files above. Accounts of the coding agents are under `.dsh/agents`; see
[agents](agents.md#folders). Saved plugin intent is applied by the separate plugin preparation request so first-time downloads do not block the main chat or settings. Open an account to start or reconnect its
Host. Use the stop request to stop it. Host-created scheduled sessions
store their model selections in the Host data directory.

## Optional YAML

[configs/default.yaml](../configs/default.yaml) lists runtime tuning defaults.
[configs/buildeci.yaml](../configs/buildeci.yaml) lists optional cache sizing,
retention and wait settings.

Public App catalogs follow the plugin-market ownership model. `controller --app-catalog URL` passes the URL to account Hosts as `KAMI_APP_CATALOG_URL`; only Hosts fetch the catalog and install packages. See [Public Apps](public-spaces.zh-CN.md).
